// Package spaces makes an installation's spaces those that its Space
// resources declare: a space for each Space, with an atespace of its own,
// and nothing left of a space whose Space is deleted.
package spaces

import (
	"context"
	"crypto/rand"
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
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"

	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/vault"
)

// Resource is the resource that declares a space.
var Resource = schema.GroupVersionResource{Group: "aviary.io", Version: "v1alpha1", Resource: "spaces"}

// DefaultName is the name of the default space, which every installation
// has. A Space of that name does not create it, and deleting the Space does
// not delete it.
const DefaultName = "default"

// maxName limits the name of a space, which its atespace's name extends.
const maxName = 56

// Finalizer keeps a Space that is deleted until a Supervisor has deleted its
// space. Only that deletes a space, and not that no Space declares it: the
// cluster may be a new one with the database of another, or a Supervisor's copy
// of the Spaces may be behind.
const Finalizer = "aviary.io/registry"

// changing limits how long a Supervisor holds a space to create or delete it.
const changing = 10 * time.Second

// Atespaces creates and deletes the atespaces of spaces. It is implemented
// by *sandbox.Client.
type Atespaces interface {
	CreateAtespace(ctx context.Context, atespace string) error
	DeleteAtespace(ctx context.Context, atespace string) error
}

// Agents stops the turns of the deleted agents and ends their sessions. It is
// implemented by *driver.Driver, which also does so by itself, only later.
type Agents interface {
	EmptyAgents(ctx context.Context)
}

// Reconciler follows the Space resources of a namespace. Every Supervisor
// runs one: a lock in the database lets one of them at a time change a space,
// and every step can be taken again.
type Reconciler struct {
	store     *store.Store
	atespaces Atespaces
	agents    Agents
	declared  dynamic.ResourceInterface
	informer  cache.SharedIndexInformer
	queue     workqueue.TypedRateLimitingInterface[string]
	namespace string
	// installation is the installation's atespace, which holds the sandboxes
	// of the default space.
	installation string
	// every is how often every space is looked at again, and what is left of
	// deleted spaces deleted.
	every time.Duration
	// stores reads the secret stores that the Spaces declare, to report
	// whether they can be read.
	stores *vault.Reader
}

// New returns the reconciler of the Spaces in the namespace. installation is
// the installation's atespace, and stores reads the secret stores that the
// Spaces declare.
func New(st *store.Store, atespaces Atespaces, agents Agents, client dynamic.Interface, namespace, installation string, every time.Duration, stores *vault.Reader) *Reconciler {
	factory := dynamicinformer.NewFilteredDynamicSharedInformerFactory(client, 0, namespace, nil)
	r := &Reconciler{
		store: st, atespaces: atespaces, agents: agents,
		declared:  client.Resource(Resource).Namespace(namespace),
		informer:  factory.ForResource(Resource).Informer(),
		queue:     workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]()),
		namespace: namespace, installation: installation, every: every, stores: stores,
	}
	_, _ = r.informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    r.enqueue,
		UpdateFunc: func(_, changed any) { r.enqueue(changed) },
		DeleteFunc: r.enqueue,
	})
	return r
}

// HasSynced reports whether the initial list of Space declarations
// is available for role and secret store lookups.
func (r *Reconciler) HasSynced() bool { return r.informer.HasSynced() }

// Watch calls changed with the name of each Space as it is declared,
// changes or goes.
func (r *Reconciler) Watch(changed func(name string)) {
	named := func(object any) {
		key, err := cache.DeletionHandlingMetaNamespaceKeyFunc(object)
		if err != nil {
			return
		}
		if _, name, err := cache.SplitMetaNamespaceKey(key); err == nil {
			changed(name)
		}
	}
	_, _ = r.informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    named,
		UpdateFunc: func(_, object any) { named(object) },
		DeleteFunc: named,
	})
}

func (r *Reconciler) enqueue(object any) {
	key, err := cache.DeletionHandlingMetaNamespaceKeyFunc(object)
	if err != nil {
		return
	}
	if _, name, err := cache.SplitMetaNamespaceKey(key); err == nil {
		r.queue.Add(name)
	}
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
	r.warnUndeclared(ctx)
	workers.Go(func() { r.work(ctx) })
	ticker := time.NewTicker(r.every)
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

// warnUndeclared logs the spaces that no Space declares, as in a new cluster
// with the database of another.
func (r *Reconciler) warnUndeclared(ctx context.Context) {
	spaces, err := r.store.Spaces(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list spaces", "error", err)
		return
	}
	for _, space := range spaces {
		if space.Name != DefaultName && r.seen(space.Name) == nil {
			slog.WarnContext(ctx, "no Space declares the space", "space", space.Name, "atespace", space.Atespace)
		}
	}
}

// lookAgain queues every declared space, and deletes what is left of deleted
// spaces.
func (r *Reconciler) lookAgain(ctx context.Context) {
	for _, key := range r.informer.GetStore().ListKeys() {
		if _, name, err := cache.SplitMetaNamespaceKey(key); err == nil {
			r.queue.Add(name)
		}
	}
	r.emptySpaces(ctx)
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

// Spec is what a Space declares, and the chart's values for the space
// default.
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
	return spec, json.Unmarshal(encoded, &spec)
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

// seen returns the Space of the name in this Supervisor's copy of the
// cluster, or nil if there is none.
func (r *Reconciler) seen(name string) *unstructured.Unstructured {
	// The store of an informer has no errors.
	object, _, _ := r.informer.GetStore().GetByKey(r.namespace + "/" + name)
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

// reconcile makes the named space match its Space: there once there is one,
// and deleted once that is being deleted.
func (r *Reconciler) reconcile(ctx context.Context, name string) error {
	declared := r.seen(name)
	if declared == nil {
		return nil
	}
	if declared.GetDeletionTimestamp() != nil {
		return r.delete(ctx, name)
	}
	if name == DefaultName {
		return r.ready(ctx, declared, r.installation)
	}
	if len(name) > maxName || len(validation.IsDNS1123Label(name)) > 0 {
		return r.failed(ctx, declared, fmt.Errorf("the name must be a DNS label of at most %d characters", maxName))
	}
	space, err := r.store.SpaceNamed(ctx, name)
	if errors.Is(err, store.ErrNotFound) || err == nil && !held(declared) {
		space, err = r.create(ctx, name)
	}
	if err != nil {
		return r.failed(ctx, declared, err)
	}
	if err := r.atespaces.CreateAtespace(ctx, space.Atespace); err != nil {
		return r.failed(ctx, declared, err)
	}
	return r.ready(ctx, declared, space.Atespace)
}

// held reports whether the Space, once deleted, waits for a Supervisor.
func held(declared *unstructured.Unstructured) bool {
	return slices.Contains(declared.GetFinalizers(), Finalizer)
}

// change calls do with the named Space as it is now, while no other
// Supervisor changes the space. Going by this Supervisor's copy, which may be
// behind, could make a space again that another has just deleted.
func (r *Reconciler) change(ctx context.Context, name string, do func(context.Context, *unstructured.Unstructured, store.LockedSpace) error) error {
	ctx, done := context.WithTimeout(ctx, changing)
	defer done()
	return r.store.LockSpace(ctx, name, func(ctx context.Context, locked store.LockedSpace) error {
		declared, err := r.declared.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		return do(ctx, declared, locked)
	})
}

// create creates the named space, unless there is one, and has its Space wait
// for a Supervisor once it is deleted.
func (r *Reconciler) create(ctx context.Context, name string) (store.Space, error) {
	var space store.Space
	created := false
	err := r.change(ctx, name, func(ctx context.Context, declared *unstructured.Unstructured, locked store.LockedSpace) error {
		if declared.GetDeletionTimestamp() != nil {
			return errors.New("the Space is being deleted")
		}
		// Before there is a space, so that no Space goes with its space left.
		if !held(declared) {
			if err := r.setFinalizers(ctx, declared, append(declared.GetFinalizers(), Finalizer)); err != nil {
				return err
			}
		}
		var err error
		if space, err = locked.Space(ctx); errors.Is(err, store.ErrNotFound) {
			// A space's atespace is never used again, since a request that
			// Substrate authorized for an atespace that was deleted could act on
			// a new one of the same name.
			space, err = locked.Create(ctx, name+"-"+suffix())
			created = true
		}
		return err
	})
	if err == nil && created {
		slog.InfoContext(ctx, "space created", "space", name, "atespace", space.Atespace)
	}
	return space, err
}

// delete deletes the named space, whose Space is being deleted, and lets the
// Space go. What is left of the space does not keep the Space.
func (r *Reconciler) delete(ctx context.Context, name string) error {
	var waiting *unstructured.Unstructured
	err := r.change(ctx, name, func(ctx context.Context, declared *unstructured.Unstructured, locked store.LockedSpace) error {
		if declared.GetDeletionTimestamp() == nil || !held(declared) {
			return nil
		}
		waiting = declared
		space, err := locked.Space(ctx)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return locked.Delete(ctx, space.ID)
	})
	if apierrors.IsNotFound(err) || err == nil && waiting == nil {
		// Another Supervisor was first.
		return nil
	}
	if err != nil {
		return err
	}
	slog.InfoContext(ctx, "space deleted", "space", name)
	others := slices.DeleteFunc(waiting.GetFinalizers(), func(finalizer string) bool { return finalizer == Finalizer })
	if err := r.setFinalizers(ctx, waiting, others); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	r.agents.EmptyAgents(ctx)
	r.emptySpaces(ctx)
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
	_, err = r.declared.Patch(ctx, declared.GetName(), types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// suffix returns six random lowercase letters and digits.
func suffix() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	random := make([]byte, 6)
	_, _ = rand.Read(random)
	for i, b := range random {
		random[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(random)
}

// emptySpaces deletes what is left of the deleted spaces.
func (r *Reconciler) emptySpaces(ctx context.Context) {
	deleted, err := r.store.DeletedSpaces(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list deleted spaces", "error", err)
		return
	}
	for _, space := range deleted {
		if err := r.empty(ctx, space); err != nil {
			slog.InfoContext(ctx, "deleting what is left of a space", "space", space.Name, "atespace", space.Atespace, "left", err)
		}
	}
}

// errLeft means that a deleted space still has something to delete, which a
// later look deletes.
var errLeft = errors.New("something is left")

// empty deletes what is left of a deleted space once the sessions of its
// agents have ended and their sandboxes are gone: its MCP servers and model
// providers, and last its atespace. It returns errLeft until then.
func (r *Reconciler) empty(ctx context.Context, space store.Space) error {
	// One may have been registered while the space was being deleted.
	if err := r.store.DeleteAgentsOf(ctx, space.ID); err != nil {
		return err
	}
	if used, err := r.store.SpaceInUse(ctx, space.ID); err != nil {
		return err
	} else if used {
		return errLeft
	}
	servers, err := r.store.McpServers(ctx, space.ID)
	if err != nil {
		return err
	}
	for _, server := range servers {
		if err := r.store.DeleteMcpServer(ctx, server.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	providers, err := r.store.Providers(ctx, space.ID)
	if err != nil {
		return err
	}
	for _, provider := range providers {
		if err := r.store.DeleteProvider(ctx, provider.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	if err := r.atespaces.DeleteAtespace(ctx, space.Atespace); errors.Is(err, sandbox.ErrNotEmpty) {
		return errLeft
	} else if err != nil {
		return err
	}
	if err := r.store.EmptySpace(ctx, space.ID); err != nil {
		return err
	}
	slog.InfoContext(ctx, "space emptied", "space", space.Name, "atespace", space.Atespace)
	return nil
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
	if store, found := storeOf(declared); found && declared.GetName() != DefaultName {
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
		slog.WarnContext(ctx, "report the status of a space", "space", declared.GetName(), "error", reported)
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
	_, err = r.declared.Patch(ctx, declared.GetName(), types.MergePatchType, patch, metav1.PatchOptions{}, "status")
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
