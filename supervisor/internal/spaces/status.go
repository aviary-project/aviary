package spaces

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	"aviary/supervisor/internal/store"
)

// status is the status of a resource. Only that of a Space has an atespace.
type status struct {
	Atespace   string             `json:"atespace,omitempty"`
	Conditions []metav1.Condition `json:"conditions"`
}

// ready is the condition of a resource that the space is as it declares.
func ready() metav1.Condition {
	return metav1.Condition{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Ready"}
}

// failed is the condition of a resource that the space is not as it declares.
func failed(why error) metav1.Condition {
	return metav1.Condition{Type: "Ready", Status: metav1.ConditionFalse, Reason: "Failed", Message: why.Error()}
}

// errNoSpace means that a resource is in a namespace without a Space, which
// declares nothing.
var errNoSpace = errors.New("the namespace has no Space, so it declares no space")

// outcome is what came of making a space what the resources of its namespace
// declare: both, and why it is not, if something failed.
type outcome struct {
	declared declaration
	space    store.Space
	failure  error
}

// ended has the outcome told to the resources of the namespace, if it has any, in
// place of one that is still to be told.
func (r *Reconciler) ended(name string, with outcome) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if with.declared.space == nil && !with.declared.holds() {
		delete(r.outcomes, name)
		return
	}
	r.outcomes[name] = with
	r.telling.Add(name)
}

// tell records the last outcome of the named space on the resources.
func (r *Reconciler) tell(ctx context.Context, name string) error {
	r.mu.Lock()
	last, found := r.outcomes[name]
	r.mu.Unlock()
	switch declared := last.declared; {
	case !found, declared.going():
		return nil
	case declared.space == nil:
		// The copy of a Space that was made with the rest may come after theirs.
		_, err := r.client.Resource(Resource).Namespace(name).Get(ctx, Name, metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			return err
		}
	case last.failure != nil:
		return r.reportSpace(ctx, declared.space, last.space.Atespace, failed(last.failure))
	}
	return r.report(ctx, last.declared, last.space)
}

// report records on the resources that the space is as they declare, or why it
// is not. It creates the space's atespace unless it exists, without which the
// Space is not ready.
func (r *Reconciler) report(ctx context.Context, declared declaration, space store.Space) error {
	refused := make([]map[string]error, len(kinds))
	if declared.space != nil {
		if err := r.registry.atespaces.CreateAtespace(ctx, space.Atespace); err != nil {
			return errors.Join(err, r.reportSpace(ctx, declared.space, space.Atespace, failed(err)))
		}
		conditions := []metav1.Condition{ready()}
		if store, found := storeOf(declared.space); found {
			read := metav1.Condition{Type: "SecretProviderReady", Status: metav1.ConditionTrue, Reason: "Read"}
			if _, err := r.stores.Values(ctx, store); err != nil {
				read.Status, read.Reason, read.Message = metav1.ConditionFalse, "Failed", err.Error()
			}
			conditions = append(conditions, read)
		}
		if err := r.reportSpace(ctx, declared.space, space.Atespace, conditions...); err != nil {
			return err
		}
		_, refused = declared.changes(space)
	}
	for i, kind := range kinds {
		for _, resource := range declared.held[i] {
			condition := ready()
			if declared.space == nil {
				condition = failed(errNoSpace)
			} else if why := refused[i][resource.GetName()]; why != nil {
				condition = failed(why)
			}
			if err := r.record(ctx, kind.resource, resource, status{Conditions: []metav1.Condition{condition}}); err != nil {
				return err
			}
		}
	}
	return nil
}

// reportSpace records on the Space its space's atespace, and the conditions.
func (r *Reconciler) reportSpace(ctx context.Context, space *unstructured.Unstructured, atespace string, conditions ...metav1.Condition) error {
	return r.record(ctx, Resource, space, status{Atespace: atespace, Conditions: conditions})
}

// record patches the resource's status, unless it already says the same.
func (r *Reconciler) record(ctx context.Context, of schema.GroupVersionResource, resource *unstructured.Unstructured, told status) error {
	var current status
	if raw, found, _ := unstructured.NestedMap(resource.Object, "status"); found {
		if encoded, err := json.Marshal(raw); err == nil {
			_ = json.Unmarshal(encoded, &current)
		}
	}
	same := current.Atespace == told.Atespace && len(current.Conditions) == len(told.Conditions)
	for i := range told.Conditions {
		condition := &told.Conditions[i]
		condition.ObservedGeneration, condition.LastTransitionTime = resource.GetGeneration(), metav1.Now()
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
	patch, err := json.Marshal(map[string]any{"status": told})
	if err != nil {
		return err
	}
	_, err = r.client.Resource(of).Namespace(resource.GetNamespace()).
		Patch(ctx, resource.GetName(), types.MergePatchType, patch, metav1.PatchOptions{}, "status")
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
