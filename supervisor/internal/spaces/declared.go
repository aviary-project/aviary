package spaces

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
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
	"aviary/supervisor/internal/credentials"
	"aviary/supervisor/internal/store"
)

// Resource is the resource that declares the space of its namespace's name.
var Resource = declaring("spaces")

// Name is the name of every Space, so that a namespace has at most one.
const Name = "space"

// Finalizer keeps a Space or an Agent that is deleted until a Supervisor has
// deleted its space or its agent, with the conversations. Only that deletes one,
// and not that nothing declares it any more: the cluster may be a new one with the
// database of another, or a Supervisor's copy of the resources may be behind.
const Finalizer = "aviary.io/registry"

// applying limits how long a Supervisor holds a space to read what is declared
// and to write that, and how long it takes then to let go what is deleted.
const applying = 10 * time.Second

// tellers is how many spaces have their resources told at once.
const tellers = 4

// Reconciler makes the spaces, and what they hold, what the resources of the
// cluster declare: those of a namespace declare the space of its name. Every
// Supervisor runs one.
type Reconciler struct {
	registry *Registry
	rules    Rules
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
	// values opens the values that the resources name, to report whether they can
	// be read.
	values *credentials.Opener
}

// Follow returns the reconciler of the resources of the cluster that client
// reaches, which declare what the rules allow. values opens the values that they
// name.
func Follow(registry *Registry, rules Rules, client dynamic.Interface, values *credentials.Opener) *Reconciler {
	r := &Reconciler{
		registry: registry, rules: rules, client: client, copies: map[schema.GroupVersionResource]cache.SharedIndexInformer{},
		queue:   workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]()),
		telling: workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]()),
		values:  values.Strictly(), outcomes: map[string]outcome{},
	}
	factory := dynamicinformer.NewDynamicSharedInformerFactory(client, 0)
	resources := []schema.GroupVersionResource{Resource}
	for _, kind := range kinds {
		resources = append(resources, kind.resource())
	}
	changed := func(object any) {
		if of, err := cache.DeletionHandlingObjectToName(object); err == nil {
			r.queue.Add(of.Namespace)
		}
	}
	for _, resource := range resources {
		r.copies[resource] = factory.ForResource(resource).Informer()
		_, _ = r.copies[resource].AddEventHandler(cache.ResourceEventHandlerFuncs{
			AddFunc: changed,
			UpdateFunc: func(before, after any) {
				if !sameButStatus(before.(*unstructured.Unstructured), after.(*unstructured.Unstructured)) {
					changed(after)
				}
			},
			DeleteFunc: changed,
		})
	}
	return r
}

// sameButStatus reports whether the resource declares the same as before.
func sameButStatus(before, after *unstructured.Unstructured) bool {
	return before.GetUID() == after.GetUID() && before.GetGeneration() == after.GetGeneration() &&
		before.GetDeletionTimestamp().Equal(after.GetDeletionTimestamp()) && slices.Equal(before.GetFinalizers(), after.GetFinalizers())
}

// Run follows the resources until ctx is done.
func (r *Reconciler) Run(ctx context.Context) {
	var workers sync.WaitGroup
	defer workers.Wait()
	// Wake a worker blocked in Get before waiting for it.
	defer r.queue.ShutDown()
	defer r.telling.ShutDown()
	var synced []cache.InformerSynced
	for _, informer := range r.copies {
		workers.Go(func() { informer.RunWithContext(ctx) })
		synced = append(synced, informer.HasSynced)
	}
	if !cache.WaitForCacheSync(ctx.Done(), synced...) {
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

// declaration is what the resources of a namespace declare, by their kinds.
type declaration map[schema.GroupVersionResource][]*unstructured.Unstructured

// copied returns the declaration of the named space in this Supervisor's copies.
func (r *Reconciler) copied(name string) declaration {
	copied := declaration{}
	for of, informer := range r.copies {
		// The index is there, and the store of an informer has no errors.
		objects, _ := informer.GetIndexer().ByIndex(cache.NamespaceIndex, name)
		for _, object := range objects {
			copied[of] = append(copied[of], object.(*unstructured.Unstructured))
		}
	}
	return copied
}

// read returns the declaration of the named space as it is in the cluster now.
func (r *Reconciler) read(ctx context.Context, name string) (declaration, error) {
	now := declaration{}
	space, err := r.client.Resource(Resource).Namespace(name).Get(ctx, Name, metav1.GetOptions{})
	switch {
	case err == nil:
		now[Resource] = append(now[Resource], space)
	case !apierrors.IsNotFound(err):
		return nil, err
	}
	for _, kind := range kinds {
		of := kind.resource()
		listed, err := r.client.Resource(of).Namespace(name).List(ctx, metav1.ListOptions{})
		if declares := now.space(); apierrors.IsNotFound(err) && (declares == nil || going(declares)) {
			// The definition of the kind is deleted, and maybe that of Space next.
			continue
		}
		if err != nil {
			return nil, err
		}
		for i := range listed.Items {
			now[of] = append(now[of], &listed.Items[i])
		}
	}
	return now, nil
}

// space returns the Space, or nil if there is none.
func (d declaration) space() *unstructured.Unstructured {
	for _, space := range d[Resource] {
		if space.GetName() == Name {
			return space
		}
	}
	return nil
}

// going reports whether the resource is being deleted.
func going(resource *unstructured.Unstructured) bool {
	return resource.GetDeletionTimestamp() != nil
}

// marked reports whether the resource has the finalizer.
func marked(resource *unstructured.Unstructured) bool {
	return slices.Contains(resource.GetFinalizers(), Finalizer)
}

// waiting returns the resources that are being deleted and wait for a Supervisor.
func (d declaration) waiting() iter.Seq2[schema.GroupVersionResource, *unstructured.Unstructured] {
	return func(yield func(schema.GroupVersionResource, *unstructured.Unstructured) bool) {
		for of, resources := range d {
			for _, resource := range resources {
				if going(resource) && marked(resource) && !yield(of, resource) {
					return
				}
			}
		}
	}
}

// matches reports whether the space, if found, is there as the Space has it,
// whatever it holds, and no resource waits for a Supervisor.
func (d declaration) matches(space store.Space, found bool) bool {
	for range d.waiting() {
		return false
	}
	switch declares := d.space(); {
	case declares == nil:
		return !found || !space.Declared
	case going(declares):
		return true
	default:
		return found && space.Declared && marked(declares) && lockedAs(space, editableOf(declares))
	}
}

// lockedAs reports whether the kinds that can be changed by hand in the space are
// these.
func lockedAs(space store.Space, editable []string) bool {
	return (space.Editable == nil) == (editable == nil) && slices.Equal(space.Editable, editable)
}

// differences are how what a space holds differs from what the resources declare,
// by their kinds.
type differences map[schema.GroupVersionResource]difference

// compare returns how what the space holds, which the Space declares, differs
// from the declaration.
func (r *Reconciler) compare(ctx context.Context, declared declaration, holds holder, space store.Space) (differences, error) {
	differs := differences{}
	for _, kind := range kinds {
		of, err := kind.compare(ctx, r.rules, holds, space, declared[kind.resource()])
		if err != nil {
			return nil, err
		}
		differs[kind.resource()] = of
	}
	return differs, nil
}

// none reports whether there is nothing to write.
func (d differences) none() bool {
	for _, of := range d {
		if len(of.changes) > 0 || len(of.unmarked) > 0 {
			return false
		}
	}
	return true
}

// errNamespace is ErrName for a Space, whose space would have the name of its
// namespace.
var errNamespace = fmt.Errorf("no space can have the name of this namespace: %w", ErrName)

// reconcile makes the named space what its namespace declares, and has the
// resources told how that went.
func (r *Reconciler) reconcile(ctx context.Context, name string) error {
	declared := r.copied(name)
	declares := declared.space()
	if declares != nil && !named(name) {
		// To try again does not help.
		err := r.release(ctx, declared)
		r.ended(name, outcome{declared: declared, failure: errNamespace})
		return err
	}
	space, err := r.registry.store.SpaceNamed(ctx, name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	matches := declared.matches(space, err == nil)
	var differs differences
	if matches && declares != nil && !going(declares) {
		if differs, err = r.compare(ctx, declared, r.registry.store, space); err != nil {
			return err
		}
	}
	if !matches || !differs.none() {
		now, applied, still, err := r.apply(ctx, name)
		if errors.Is(err, capacity.ErrBusy) || apierrors.IsConflict(err) {
			// Whoever changes the space or a resource meanwhile has nothing to do with
			// what is declared.
			return err
		}
		if err != nil {
			r.ended(name, outcome{declared: declared, space: space, failure: err})
			return err
		}
		declared, space, differs = now, applied, still
	}
	err = r.release(ctx, declared)
	// Those who tell the resources have the declaration from now on.
	r.ended(name, outcome{declared: declared, space: space, differs: differs})
	return err
}

// apply makes the named space what its namespace declares now, while no other
// Supervisor changes the space, and returns both, and how they differed. Going by
// this Supervisor's copies, which may be behind, could make a space again that
// another has just deleted.
func (r *Reconciler) apply(ctx context.Context, name string) (now declaration, space store.Space, differed differences, err error) {
	ctx, done := context.WithTimeout(ctx, applying)
	defer done()
	const (
		created  = "space created"
		taken    = "a Space declares the space from now on"
		released = "no Space declares the space any more: it is managed by hand from now on"
		deleted  = "space deleted"
	)
	var did string
	var changed []string
	err = r.registry.store.LockSpace(ctx, name, func(ctx context.Context, locked store.LockedSpace) error {
		if now, err = r.read(ctx, name); err != nil {
			return err
		}
		declares := now.space()
		space, err = locked.Space(ctx)
		found := !errors.Is(err, store.ErrNotFound)
		switch {
		case err != nil && found:
			return err
		case declares == nil && found && space.Declared:
			did, space.Declared = released, false
			return locked.Declare(ctx, space.ID, false, nil)
		case declares == nil:
			// What has the name was made by hand, if anything has.
			return nil
		case going(declares) && marked(declares) && found && space.Declared:
			did = deleted
			return locked.Delete(ctx, space.ID)
		case going(declares):
			// Its own space is deleted already, or it never took one over.
			return nil
		}
		// Before the space is the Space's, so that no Space goes with its space
		// left. The same goes for the agents.
		if !marked(declares) {
			if err := r.setFinalizers(ctx, Resource, declares, append(declares.GetFinalizers(), Finalizer)); err != nil {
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
			did = taken
		}
		if editable := editableOf(declares); !space.Declared || !lockedAs(space, editable) {
			space.Declared, space.Editable = true, editable
			if err := locked.Declare(ctx, space.ID, true, editable); err != nil {
				return err
			}
		}
		if differed, err = r.compare(ctx, now, locked, space); err != nil {
			return err
		}
		for of, differs := range differed {
			for _, resource := range differs.unmarked {
				err := r.setFinalizers(ctx, of, resource, append(resource.GetFinalizers(), Finalizer))
				if refuses(err) {
					// The rest of the space does not wait for that.
					differs.refused[resource.GetName()] = fmt.Errorf("the cluster does not let the finalizer %s be added: %w", Finalizer, err)
				} else if err != nil {
					return err
				}
			}
			for _, change := range differs.changes {
				if differs.refused[change.of] != nil {
					continue
				}
				if err := change.do(ctx, locked); err != nil {
					return err
				}
				changed = append(changed, change.does+" "+of.Resource+"/"+change.of)
			}
		}
		return nil
	})
	if err != nil {
		return nil, space, nil, err
	}
	if did != "" {
		slog.InfoContext(ctx, did, "space", name, "atespace", space.Atespace)
	}
	if len(changed) > 0 {
		slices.Sort(changed)
		slog.InfoContext(ctx, "resources changed what a space holds", "space", name, "changes", changed)
	}
	return now, space, differed, nil
}

// release lets the resources go that are being deleted, once the space and what it
// holds are as the declaration has them.
func (r *Reconciler) release(ctx context.Context, declared declaration) error {
	// The other spaces wait for it.
	ctx, done := context.WithTimeout(ctx, applying)
	defer done()
	var failed []error
	for of, resource := range declared.waiting() {
		// What is left of the space or the agent does not keep the resource.
		r.registry.wake()
		others := slices.DeleteFunc(resource.GetFinalizers(), func(finalizer string) bool { return finalizer == Finalizer })
		if err := r.setFinalizers(ctx, of, resource, others); err != nil && !apierrors.IsNotFound(err) {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// refuses reports whether the error is the cluster's refusal of a change, such as by
// a policy, rather than a failure.
func refuses(err error) bool {
	return apierrors.IsForbidden(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err)
}

// setFinalizers replaces the finalizers of the resource, unless it has changed
// since it was read.
func (r *Reconciler) setFinalizers(ctx context.Context, of schema.GroupVersionResource, resource *unstructured.Unstructured, finalizers []string) error {
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{
		"resourceVersion": resource.GetResourceVersion(), "finalizers": finalizers,
	}})
	if err != nil {
		return err
	}
	_, err = r.client.Resource(of).Namespace(resource.GetNamespace()).
		Patch(ctx, resource.GetName(), types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}
