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

	"aviary/supervisor/internal/auth"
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

// Reconciler makes the spaces that the Space resources of the cluster declare,
// and deletes them with their Spaces. Every Supervisor runs one.
type Reconciler struct {
	registry *Registry
	declared dynamic.NamespaceableResourceInterface
	informer cache.SharedIndexInformer
	// queue holds the names of spaces, which are those of the Spaces'
	// namespaces.
	queue workqueue.TypedRateLimitingInterface[string]
	// stores reads the secret stores that the Spaces declare, to report
	// whether they can be read.
	stores *vault.Reader
}

// Follow returns the reconciler of the Spaces of the cluster. stores reads the
// secret stores that they declare.
func Follow(registry *Registry, client dynamic.Interface, stores *vault.Reader) *Reconciler {
	r := &Reconciler{
		registry: registry,
		declared: client.Resource(Resource),
		informer: dynamicinformer.NewDynamicSharedInformerFactory(client, 0).ForResource(Resource).Informer(),
		queue:    workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]()),
		stores:   stores,
	}
	r.Watch(r.queue.Add)
	return r
}

// HasSynced reports whether the initial list of Space declarations
// is available for role and secret store lookups.
func (r *Reconciler) HasSynced() bool { return r.informer.HasSynced() }

// Watch calls changed with the name of the space of each Space as the Space is
// made, changes or goes.
func (r *Reconciler) Watch(changed func(name string)) {
	tell := func(object any) {
		if space, err := cache.DeletionHandlingObjectToName(object); err == nil {
			changed(space.Namespace)
		}
	}
	_, _ = r.informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    tell,
		UpdateFunc: func(_, object any) { tell(object) },
		DeleteFunc: tell,
	})
}

// Run follows the Spaces until ctx is done.
func (r *Reconciler) Run(ctx context.Context) {
	var workers sync.WaitGroup
	defer workers.Wait()
	// Wake a worker blocked in Get before waiting for it.
	defer r.queue.ShutDown()
	workers.Go(func() { r.informer.RunWithContext(ctx) })
	if !cache.WaitForCacheSync(ctx.Done(), r.informer.HasSynced) {
		return
	}
	workers.Go(func() { r.work(ctx) })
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

// lookAgain queues every Space, and every space whose Space is gone.
func (r *Reconciler) lookAgain(ctx context.Context) {
	for _, name := range r.informer.GetIndexer().ListIndexFuncValues(cache.NamespaceIndex) {
		r.queue.Add(name)
	}
	spaces, err := r.registry.store.Spaces(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list spaces", "error", err)
		return
	}
	for _, space := range spaces {
		if space.Declared && r.seen(space.Name) == nil {
			r.queue.Add(space.Name)
		}
	}
}

func (r *Reconciler) work(ctx context.Context) {
	for ctx.Err() == nil {
		name, shutdown := r.queue.Get()
		if shutdown {
			return
		}
		if err := r.reconcile(ctx, name); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "reconcile space", "space", name, "error", err)
			r.queue.AddRateLimited(name)
		} else {
			r.queue.Forget(name)
		}
		r.queue.Done(name)
	}
}

// Spec is what a Space declares.
type Spec struct {
	auth.Roles
	SecretProvider *SecretProvider `json:"secretProvider,omitempty"`
}

// SecretProvider is the secret store of a space.
type SecretProvider struct {
	Vault *vault.Store `json:"vault,omitempty"`
}

// Store returns the space's secret store, if it declares one.
func (s Spec) Store() (vault.Store, bool) {
	if s.SecretProvider == nil || s.SecretProvider.Vault == nil {
		return vault.Store{}, false
	}
	return *s.SecretProvider.Vault, true
}

// specOf returns what the Space declares.
func specOf(declared *unstructured.Unstructured) (Spec, error) {
	fields, _, _ := unstructured.NestedMap(declared.Object, "spec")
	encoded, err := json.Marshal(fields)
	if err != nil {
		return Spec{}, err
	}
	var spec Spec
	if err := json.Unmarshal(encoded, &spec); err != nil {
		return Spec{}, err
	}
	if store, found := spec.Store(); found && store.Token.SecretRef != nil {
		store.Token.SecretRef.Namespace = declared.GetNamespace()
	}
	return spec, nil
}

// storeOf returns the secret store that the Space declares, if it declares
// one.
func storeOf(declared *unstructured.Unstructured) (vault.Store, bool) {
	spec, err := specOf(declared)
	if err != nil {
		return vault.Store{}, false
	}
	return spec.Store()
}

// seen returns the Space of the named space in this Supervisor's copy of the
// cluster, or nil if there is none.
func (r *Reconciler) seen(name string) *unstructured.Unstructured {
	// The store of an informer has no errors.
	object, _, _ := r.informer.GetStore().GetByKey(name + "/" + Name)
	declared, _ := object.(*unstructured.Unstructured)
	return declared
}

// declaredSpec returns what the Space of the named space declares. A space
// without a Space declares nothing. Each request reads it anew, so that a
// change applies within seconds.
func (r *Reconciler) declaredSpec(name string) Spec {
	declared := r.seen(name)
	if declared == nil {
		return Spec{}
	}
	spec, err := specOf(declared)
	if err != nil {
		slog.Warn("read the spec of a space", "space", name, "error", err)
		return Spec{}
	}
	return spec
}

// Roles returns the rules of the roles in the named space, as its Space
// declares them in spec.editors and spec.members.
func (r *Reconciler) Roles(name string) auth.Roles {
	return r.declaredSpec(name).Roles
}

// Store returns the secret store of the named space, as its Space declares
// it in spec.secretProvider.
func (r *Reconciler) Store(name string) (vault.Store, bool) {
	return r.declaredSpec(name).Store()
}

// errNamespace is ErrName for a Space, whose space would have the name of its
// namespace.
var errNamespace = fmt.Errorf("no space can have the name of this namespace: %w", ErrName)

// reconcile makes the named space match its Space: there once there is one,
// deleted once that is being deleted, and managed by hand once it is gone.
func (r *Reconciler) reconcile(ctx context.Context, name string) error {
	declared := r.seen(name)
	if declared != nil && declared.GetDeletionTimestamp() != nil {
		return r.delete(ctx, name)
	}
	if declared != nil && !named(name) {
		// To try again does not help.
		_ = r.failed(ctx, declared, errNamespace)
		return nil
	}
	space, err := r.registry.store.SpaceNamed(ctx, name)
	missing := errors.Is(err, store.ErrNotFound)
	if declared == nil {
		if missing || err == nil && !space.Declared {
			return nil
		}
		return errors.Join(err, r.release(ctx, name))
	}
	if missing || err == nil && (!space.Declared || !held(declared)) {
		space, err = r.declare(ctx, name)
	}
	if err != nil {
		return r.failed(ctx, declared, err)
	}
	if err := r.registry.atespaces.CreateAtespace(ctx, space.Atespace); err != nil {
		return r.failed(ctx, declared, err)
	}
	return r.ready(ctx, declared, space.Atespace)
}

// held reports whether the Space, once deleted, waits for a Supervisor.
func held(declared *unstructured.Unstructured) bool {
	return slices.Contains(declared.GetFinalizers(), Finalizer)
}

// change calls do with the Space of the named space as it is now, or nil if
// there is none, while no other Supervisor changes the space. Going by this
// Supervisor's copy, which may be behind, could make a space again that another
// has just deleted.
func (r *Reconciler) change(ctx context.Context, name string, do func(context.Context, *unstructured.Unstructured, store.LockedSpace) error) error {
	ctx, done := context.WithTimeout(ctx, changing)
	defer done()
	return r.registry.store.LockSpace(ctx, name, func(ctx context.Context, locked store.LockedSpace) error {
		declared, err := r.declared.Namespace(name).Get(ctx, Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return do(ctx, nil, locked)
		}
		if err != nil {
			return err
		}
		return do(ctx, declared, locked)
	})
}

// errGone means that the Space is gone or being deleted, which this Supervisor's
// copy does not have yet.
var errGone = errors.New("the Space is deleted")

// declare creates the named space, or takes it over if it is managed by hand,
// and has its Space wait for a Supervisor once it is deleted.
func (r *Reconciler) declare(ctx context.Context, name string) (store.Space, error) {
	var space store.Space
	var created, taken bool
	err := r.change(ctx, name, func(ctx context.Context, declared *unstructured.Unstructured, locked store.LockedSpace) (err error) {
		if declared == nil || declared.GetDeletionTimestamp() != nil {
			return errGone
		}
		// Before the space is the Space's, so that no Space goes with its space
		// left.
		if !held(declared) {
			if err := r.setFinalizers(ctx, declared, append(declared.GetFinalizers(), Finalizer)); err != nil {
				return err
			}
		}
		if space, created, err = create(ctx, locked, name, true); err != nil || space.Declared {
			return err
		}
		space.Declared, taken = true, true
		return locked.Declare(ctx, space.ID, true)
	})
	switch {
	case err != nil:
	case created:
		slog.InfoContext(ctx, "space created", "space", name, "atespace", space.Atespace)
	case taken:
		slog.InfoContext(ctx, "a Space declares the space from now on", "space", name)
	}
	return space, err
}

// release leaves the named space, which no Space declares any more, to be
// managed by hand.
func (r *Reconciler) release(ctx context.Context, name string) error {
	released := false
	err := r.change(ctx, name, func(ctx context.Context, declared *unstructured.Unstructured, locked store.LockedSpace) error {
		space, err := locked.Space(ctx)
		if declared != nil || errors.Is(err, store.ErrNotFound) || err == nil && !space.Declared {
			return nil
		}
		if err != nil {
			return err
		}
		released = true
		return locked.Declare(ctx, space.ID, false)
	})
	if err == nil && released {
		slog.WarnContext(ctx, "no Space declares the space any more: it is managed by hand from now on", "space", name)
	}
	return err
}

// delete deletes the named space, whose Space is being deleted, and lets the
// Space go. What is left of the space does not keep the Space.
func (r *Reconciler) delete(ctx context.Context, name string) error {
	var waiting *unstructured.Unstructured
	deleted := false
	err := r.change(ctx, name, func(ctx context.Context, declared *unstructured.Unstructured, locked store.LockedSpace) error {
		if declared == nil || declared.GetDeletionTimestamp() == nil || !held(declared) {
			// Another Supervisor was first.
			return nil
		}
		waiting = declared
		space, err := locked.Space(ctx)
		if errors.Is(err, store.ErrNotFound) || err == nil && !space.Declared {
			// What has the name was made by hand, if anything has: the Space's own
			// is deleted already, or it never took one over.
			return nil
		}
		if err != nil {
			return err
		}
		deleted = true
		return locked.Delete(ctx, space.ID)
	})
	if err != nil || waiting == nil {
		return err
	}
	if deleted {
		slog.InfoContext(ctx, "space deleted", "space", name)
		r.registry.wake()
	}
	others := slices.DeleteFunc(waiting.GetFinalizers(), func(finalizer string) bool { return finalizer == Finalizer })
	if err := r.setFinalizers(ctx, waiting, others); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// setFinalizers replaces the finalizers of the Space, unless it has changed
// since it was read.
func (r *Reconciler) setFinalizers(ctx context.Context, declared *unstructured.Unstructured, finalizers []string) error {
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{
		"resourceVersion": declared.GetResourceVersion(), "finalizers": finalizers,
	}})
	if err != nil {
		return err
	}
	_, err = r.declared.Namespace(declared.GetNamespace()).Patch(ctx, Name, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// status is the status of a Space.
type status struct {
	Atespace   string             `json:"atespace,omitempty"`
	Conditions []metav1.Condition `json:"conditions"`
}

// ready records on the Space that its space is ready, in the atespace, and
// whether the Supervisors read the secret store that it declares, if it
// declares one.
func (r *Reconciler) ready(ctx context.Context, declared *unstructured.Unstructured, atespace string) error {
	conditions := []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Ready"}}
	if store, found := storeOf(declared); found {
		read := metav1.Condition{Type: "SecretProviderReady", Status: metav1.ConditionTrue, Reason: "Read"}
		if _, err := r.stores.Values(ctx, store); err != nil {
			read.Status, read.Reason, read.Message = metav1.ConditionFalse, "Failed", err.Error()
		}
		conditions = append(conditions, read)
	}
	return r.report(ctx, declared, atespace, conditions...)
}

// failed records on the Space why its space is not ready, and returns the
// error.
func (r *Reconciler) failed(ctx context.Context, declared *unstructured.Unstructured, err error) error {
	atespace, _, _ := unstructured.NestedString(declared.Object, "status", "atespace")
	failure := metav1.Condition{Type: "Ready", Status: metav1.ConditionFalse, Reason: "Failed", Message: err.Error()}
	if reported := r.report(ctx, declared, atespace, failure); reported != nil {
		slog.WarnContext(ctx, "report the status of a space", "space", declared.GetNamespace(), "error", reported)
	}
	return err
}

// report patches the Space's status to the atespace and the conditions,
// unless it already says the same.
func (r *Reconciler) report(ctx context.Context, declared *unstructured.Unstructured, atespace string, conditions ...metav1.Condition) error {
	var current status
	if raw, found, _ := unstructured.NestedMap(declared.Object, "status"); found {
		if encoded, err := json.Marshal(raw); err == nil {
			_ = json.Unmarshal(encoded, &current)
		}
	}
	same := current.Atespace == atespace && len(current.Conditions) == len(conditions)
	for i := range conditions {
		condition := &conditions[i]
		condition.ObservedGeneration, condition.LastTransitionTime = declared.GetGeneration(), metav1.Now()
		had := slices.IndexFunc(current.Conditions, func(had metav1.Condition) bool { return had.Type == condition.Type })
		if had < 0 {
			same = false
			continue
		}
		before := current.Conditions[had]
		if before.Status == condition.Status {
			condition.LastTransitionTime = before.LastTransitionTime
		}
		if before.Status != condition.Status || before.Reason != condition.Reason || before.Message != condition.Message ||
			before.ObservedGeneration != condition.ObservedGeneration {
			same = false
		}
	}
	if same {
		return nil
	}
	patch, err := json.Marshal(map[string]any{"status": status{Atespace: atespace, Conditions: conditions}})
	if err != nil {
		return err
	}
	_, err = r.declared.Namespace(declared.GetNamespace()).Patch(ctx, Name, types.MergePatchType, patch, metav1.PatchOptions{}, "status")
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
