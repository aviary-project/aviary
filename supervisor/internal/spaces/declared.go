package spaces

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"

	"aviary/supervisor/internal/capacity"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/vault"
)

// Resource is the resource that declares the space of its namespace's name.
var Resource = schema.GroupVersionResource{Group: "aviary.io", Version: "v1alpha1", Resource: "spaces"}

// Name is the name of every Space, so that a namespace has at most one.
const Name = "space"

// Finalizer keeps a Space that is deleted until a Supervisor has deleted its
// space. Only that deletes a space, and not that no Space declares it any more:
// the cluster may be a new one with the database of another, or a Supervisor's
// copy of the Spaces may be behind.
const Finalizer = "aviary.io/registry"

// applying limits how long a Supervisor holds a space to read what is declared
// and to write that.
const applying = 10 * time.Second

// tellers is how many spaces have their resources told at once.
const tellers = 4

// Reconciler makes the spaces, and what they hold, what the resources of the
// cluster declare: those of a namespace declare the space of its name. Every
// Supervisor runs one.
type Reconciler struct {
	registry *Registry
	client   dynamic.Interface
	// copies are this Supervisor's copies of the resources: of the Spaces, and
	// of each of kinds.
	copies map[schema.GroupVersionResource]cache.SharedIndexInformer
	// queue holds the names of the spaces to look at, and telling those whose
	// outcomes are to be told to their resources. That is apart, since what a
	// space needs may take long to answer.
	queue, telling workqueue.TypedRateLimitingInterface[string]
	// outcomes are the last outcomes of the spaces, by their names.
	mu       sync.Mutex
	outcomes map[string]outcome
	// stores reads the secret stores that the Spaces declare, to report
	// whether they can be read.
	stores *vault.Reader
}

// Follow returns the reconciler of the resources of the cluster that client
// reaches. stores reads the secret stores that the Spaces declare.
func Follow(registry *Registry, client dynamic.Interface, stores *vault.Reader) *Reconciler {
	r := &Reconciler{
		registry: registry, client: client, copies: map[schema.GroupVersionResource]cache.SharedIndexInformer{},
		queue:   workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]()),
		telling: workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]()),
		stores:  stores, outcomes: map[string]outcome{},
	}
	factory := dynamicinformer.NewDynamicSharedInformerFactory(client, 0)
	resources := []schema.GroupVersionResource{Resource}
	for _, kind := range kinds {
		resources = append(resources, kind.resource)
	}
	for _, resource := range resources {
		r.copies[resource] = factory.ForResource(resource).Informer()
		r.watch(resource, r.queue.Add)
	}
	return r
}

// watch calls changed with the namespace of each of the resources as it is made,
// changes or goes, but not as only its status changes.
func (r *Reconciler) watch(resource schema.GroupVersionResource, changed func(namespace string)) {
	tell := func(object any) {
		if of, err := cache.DeletionHandlingObjectToName(object); err == nil {
			changed(of.Namespace)
		}
	}
	_, _ = r.copies[resource].AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: tell,
		UpdateFunc: func(before, after any) {
			if !sameButStatus(before.(*unstructured.Unstructured), after.(*unstructured.Unstructured)) {
				tell(after)
			}
		},
		DeleteFunc: tell,
	})
}

// sameButStatus reports whether the resource declares the same as before.
func sameButStatus(before, after *unstructured.Unstructured) bool {
	return before.GetUID() == after.GetUID() && before.GetGeneration() == after.GetGeneration() &&
		before.GetDeletionTimestamp().Equal(after.GetDeletionTimestamp()) && slices.Equal(before.GetFinalizers(), after.GetFinalizers())
}

// HasSynced reports whether this Supervisor has its first copy of the
// resources, without which it does not know the secret stores of the spaces.
func (r *Reconciler) HasSynced() bool {
	for _, informer := range r.copies {
		if !informer.HasSynced() {
			return false
		}
	}
	return true
}

// Watch calls changed with the name of the space of each Space as the Space is
// made, changes or goes.
func (r *Reconciler) Watch(changed func(name string)) { r.watch(Resource, changed) }

// Run follows the resources until ctx is done.
func (r *Reconciler) Run(ctx context.Context) {
	var workers sync.WaitGroup
	defer workers.Wait()
	// Wake a worker blocked in Get before waiting for it.
	defer r.queue.ShutDown()
	defer r.telling.ShutDown()
	for _, informer := range r.copies {
		workers.Go(func() { informer.RunWithContext(ctx) })
	}
	if !cache.WaitForCacheSync(ctx.Done(), r.HasSynced) {
		return
	}
	workers.Go(func() { work(ctx, r.queue, "make a space what is declared", r.reconcile) })
	for range tellers {
		workers.Go(func() { work(ctx, r.telling, "tell the resources of a space", r.tell) })
	}
	ticker := time.NewTicker(r.registry.every)
	defer ticker.Stop()
	for {
		r.lookAgain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// lookAgain queues every namespace with resources, and every space that was
// declared.
func (r *Reconciler) lookAgain(ctx context.Context) {
	names := map[string]bool{}
	for _, informer := range r.copies {
		for _, name := range informer.GetIndexer().ListIndexFuncValues(cache.NamespaceIndex) {
			names[name] = true
		}
	}
	spaces, err := r.registry.store.Spaces(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list spaces", "error", err)
	}
	for _, space := range spaces {
		if space.Declared {
			names[space.Name] = true
		}
	}
	for name := range names {
		r.queue.Add(name)
	}
}

// work does what the queue is for with each of its names, until it shuts down.
func work(ctx context.Context, queue workqueue.TypedRateLimitingInterface[string], what string, do func(context.Context, string) error) {
	for ctx.Err() == nil {
		name, shutdown := queue.Get()
		if shutdown {
			return
		}
		if err := do(ctx, name); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, what, "space", name, "error", err)
			queue.AddRateLimited(name)
		} else {
			queue.Forget(name)
		}
		queue.Done(name)
	}
}

// declaration is what the resources of a namespace declare.
type declaration struct {
	// space is the Space, or nil if there is none.
	space *unstructured.Unstructured
	// held are the resources of each of kinds, in its order.
	held [][]*unstructured.Unstructured
}

// copied returns the declaration of the named space in this Supervisor's copies.
func (r *Reconciler) copied(name string) declaration {
	of := func(resource schema.GroupVersionResource) []*unstructured.Unstructured {
		// The index is there, and the store of an informer has no errors.
		objects, _ := r.copies[resource].GetIndexer().ByIndex(cache.NamespaceIndex, name)
		resources := make([]*unstructured.Unstructured, len(objects))
		for i, object := range objects {
			resources[i], _ = object.(*unstructured.Unstructured)
		}
		return resources
	}
	var copied declaration
	for _, space := range of(Resource) {
		if space.GetName() == Name {
			copied.space = space
		}
	}
	for _, kind := range kinds {
		copied.held = append(copied.held, of(kind.resource))
	}
	return copied
}

// read returns the declaration of the named space as it is in the cluster now.
// Without a Space, and with one that goes, the rest declares nothing, and is not
// read.
func (r *Reconciler) read(ctx context.Context, name string) (declaration, error) {
	now := declaration{held: make([][]*unstructured.Unstructured, len(kinds))}
	space, err := r.client.Resource(Resource).Namespace(name).Get(ctx, Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return now, nil
	}
	if err != nil {
		return now, err
	}
	if now.space = space; now.going() {
		return now, nil
	}
	for i, kind := range kinds {
		listed, err := r.client.Resource(kind.resource).Namespace(name).List(ctx, metav1.ListOptions{})
		if err != nil {
			return now, err
		}
		for at := range listed.Items {
			now.held[i] = append(now.held[i], &listed.Items[at])
		}
	}
	return now, nil
}

// holds reports whether there are resources besides the Space.
func (d declaration) holds() bool {
	return slices.ContainsFunc(d.held, func(of []*unstructured.Unstructured) bool { return len(of) > 0 })
}

// going reports whether the Space is being deleted.
func (d declaration) going() bool {
	return d.space != nil && d.space.GetDeletionTimestamp() != nil
}

// waits reports whether the Space, once deleted, waits for a Supervisor.
func (d declaration) waits() bool {
	return d.space != nil && slices.Contains(d.space.GetFinalizers(), Finalizer)
}

// changes returns what to write so that the space holds what the declaration has
// of it, and why some of the resources cannot be, by each of kinds.
func (d declaration) changes(space store.Space) (changes []change, refused []map[string]error) {
	for i, kind := range kinds {
		of, why := kind.changes(space, d.held[i])
		changes, refused = append(changes, of...), append(refused, why)
	}
	return changes, refused
}

// matches reports whether the space, if found, is what the declaration makes of
// it.
func (d declaration) matches(space store.Space, found bool) bool {
	switch {
	case d.space == nil:
		return !found || !space.Declared
	case d.going():
		return !d.waits()
	case !found || !space.Declared || !d.waits():
		return false
	}
	changes, _ := d.changes(space)
	return len(changes) == 0
}

// errNamespace is ErrName for a Space, whose space would have the name of its
// namespace.
var errNamespace = fmt.Errorf("no space can have the name of this namespace: %w", ErrName)

// reconcile makes the named space what its namespace declares, and has the
// resources told how that went.
func (r *Reconciler) reconcile(ctx context.Context, name string) error {
	declared := r.copied(name)
	if declared.space != nil && !named(name) {
		// To try again does not help.
		r.ended(name, outcome{declared: declared, failure: errNamespace})
		return nil
	}
	space, err := r.registry.store.SpaceNamed(ctx, name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if !declared.matches(space, err == nil) {
		now, applied, err := r.apply(ctx, name)
		if errors.Is(err, capacity.ErrBusy) {
			// Whoever changes the space has nothing to do with what is declared.
			return err
		}
		if err != nil {
			r.ended(name, outcome{declared: declared, space: space, failure: err})
			return err
		}
		declared, space = now, applied
	}
	r.ended(name, outcome{declared: declared, space: space})
	return nil
}

// apply makes the named space what its namespace declares now, while no other
// Supervisor changes the space, and returns both. Going by this Supervisor's
// copies, which may be behind, could make a space again that another has just
// deleted.
func (r *Reconciler) apply(ctx context.Context, name string) (now declaration, space store.Space, err error) {
	ctx, done := context.WithTimeout(ctx, applying)
	defer done()
	const (
		created  = "space created"
		taken    = "a Space declares the space from now on"
		released = "no Space declares the space any more: it is managed by hand from now on"
		deleted  = "space deleted"
	)
	var did string
	err = r.registry.store.LockSpace(ctx, name, func(ctx context.Context, locked store.LockedSpace) error {
		if now, err = r.read(ctx, name); err != nil {
			return err
		}
		space, err = locked.Space(ctx)
		found := !errors.Is(err, store.ErrNotFound)
		switch {
		case err != nil && found:
			return err
		case now.space == nil && found && space.Declared:
			did, space.Declared = released, false
			return locked.Declare(ctx, space.ID, false)
		case now.going() && now.waits() && found && space.Declared:
			did = deleted
			return locked.Delete(ctx, space.ID)
		case now.space == nil, now.going():
			// What has the name was made by hand, if anything has. The own space of
			// a Space that goes is deleted already, or it never took one over.
			return nil
		}
		// Before the space is the Space's, so that no Space goes with its space
		// left.
		if !now.waits() {
			if now.space, err = r.setFinalizers(ctx, now.space, append(now.space.GetFinalizers(), Finalizer)); err != nil {
				return err
			}
		}
		var isNew bool
		if space, isNew, err = create(ctx, locked, name, true); err != nil {
			return err
		}
		switch {
		case isNew:
			did = created
		case !space.Declared:
			did, space.Declared = taken, true
			if err := locked.Declare(ctx, space.ID, true); err != nil {
				return err
			}
		}
		changes, _ := now.changes(space)
		for _, change := range changes {
			if err := change(ctx, locked); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return declaration{}, space, err
	}
	if did != "" {
		slog.InfoContext(ctx, did, "space", name, "atespace", space.Atespace)
	}
	if did == deleted {
		r.registry.wake()
	}
	if now.going() && now.waits() {
		// What is left of the space does not keep the Space.
		others := slices.DeleteFunc(now.space.GetFinalizers(), func(finalizer string) bool { return finalizer == Finalizer })
		if _, err := r.setFinalizers(ctx, now.space, others); err != nil && !apierrors.IsNotFound(err) {
			return now, space, err
		}
	}
	return now, space, nil
}

// setFinalizers replaces the finalizers of the Space, unless it has changed
// since it was read, and returns it as it is then.
func (r *Reconciler) setFinalizers(ctx context.Context, space *unstructured.Unstructured, finalizers []string) (*unstructured.Unstructured, error) {
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{
		"resourceVersion": space.GetResourceVersion(), "finalizers": finalizers,
	}})
	if err != nil {
		return nil, err
	}
	return r.client.Resource(Resource).Namespace(space.GetNamespace()).Patch(ctx, Name, types.MergePatchType, patch, metav1.PatchOptions{})
}

// Spec is what a Space declares.
type Spec struct {
	SecretProvider *SecretProvider `json:"secretProvider,omitempty"`
}

// SecretProvider is the secret store of a space.
type SecretProvider struct {
	Vault *vault.Store `json:"vault,omitempty"`
}

// storeOf returns the secret store that the Space declares, if it declares
// one.
func storeOf(space *unstructured.Unstructured) (vault.Store, bool) {
	var spec Spec
	if err := specOf(space, &spec); err != nil {
		slog.Warn("read the spec of a space", "space", space.GetNamespace(), "error", err)
		return vault.Store{}, false
	}
	if spec.SecretProvider == nil || spec.SecretProvider.Vault == nil {
		return vault.Store{}, false
	}
	declared := *spec.SecretProvider.Vault
	if declared.Token.SecretRef != nil {
		declared.Token.SecretRef.Namespace = space.GetNamespace()
	}
	return declared, true
}

// specOf reads the resource's spec.
func specOf(resource *unstructured.Unstructured, into any) error {
	fields, _, _ := unstructured.NestedMap(resource.Object, "spec")
	encoded, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, into)
}

// Store returns the secret store of the named space, as its Space declares it in
// spec.secretProvider. Each request reads it anew, so that a change applies
// within seconds.
func (r *Reconciler) Store(name string) (vault.Store, bool) {
	space := r.copied(name).space
	if space == nil {
		return vault.Store{}, false
	}
	return storeOf(space)
}
