package spaces

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	"aviary/supervisor/internal/store"
)

// status is the status of a resource. Only that of a Space has an atespace.
type status struct {
	Atespace string `json:"atespace,omitempty"`
	// ObservedGeneration is that of the resource that the conditions are of. Helm and
	// others that wait for a resource to be ready go by it.
	ObservedGeneration int64              `json:"observedGeneration"`
	Conditions         []metav1.Condition `json:"conditions"`
}

// Why a resource is not Ready.
const (
	// The declaration cannot be. What the space holds for the resource stays as it
	// was.
	reasonInvalid = "Invalid"
	// The space holds what is declared, but something is missing for it to be used.
	reasonDependency = "DependencyNotReady"
	reasonNoSpace    = "NoSpace"
	// Something failed, and is tried again.
	reasonFailed = "Failed"
	// The space holds something that no resource declares, of a kind that only
	// resources change.
	reasonUndeclared = "Undeclared"
)

// errNoSpace means that a resource is in a namespace without a Space, which
// declares nothing.
var errNoSpace = errors.New("the namespace has no Space, so it declares no space")

// ready is the condition of a resource that the space is as it declares.
func ready() metav1.Condition {
	return metav1.Condition{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Ready"}
}

// unready is the condition of a resource that the space is not as it declares.
func unready(reason string, why error) metav1.Condition {
	return metav1.Condition{Type: "Ready", Status: metav1.ConditionFalse, Reason: reason, Message: why.Error()}
}

// contentReady is the condition of a Space that the space holds what the other
// resources of its namespace declare, and of the kinds that only resources change
// nothing else. lacking are the resources that are not Ready, and undeclared what
// else the space holds.
func contentReady(lacking, undeclared []string) metav1.Condition {
	condition := metav1.Condition{Type: "ContentReady", Status: metav1.ConditionFalse, Reason: reasonDependency}
	switch {
	case len(lacking) > 0:
		condition.Message = "not ready: " + listed(lacking)
	case len(undeclared) > 0:
		condition.Reason = reasonUndeclared
	default:
		condition.Status, condition.Reason = metav1.ConditionTrue, "Ready"
	}
	if len(undeclared) > 0 {
		condition.Message = strings.TrimPrefix(condition.Message+"; no resource declares: "+listed(undeclared), "; ")
	}
	return condition
}

// listed names the first few of the things.
func listed(things []string) string {
	const most = 20
	if more := len(things) - most; more > 0 {
		things = append(slices.Clone(things[:most]), fmt.Sprintf("%d more", more))
	}
	return strings.Join(things, ", ")
}

// outcome is what came of making a space what the resources of its namespace
// declare: both, how they differed, and why the space is not that, if something
// failed.
type outcome struct {
	declared declaration
	space    store.Space
	differs  differences
	failure  error
}

// ended has the outcome told to the resources of the namespace, if it has any, in
// place of one that is still to be told.
func (r *Reconciler) ended(name string, with outcome) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(with.declared) == 0 {
		delete(r.outcomes, name)
		return
	}
	r.outcomes[name] = with
	r.telling.Add(name)
}

// tell records the last outcome of the named space on the resources. It creates
// the space's atespace unless it exists, without which the Space is not Ready.
func (r *Reconciler) tell(ctx context.Context, name string) error {
	r.mu.Lock()
	last, found := r.outcomes[name]
	r.mu.Unlock()
	declares := last.declared.space()
	switch {
	case !found, declares != nil && going(declares):
		return nil
	case declares == nil:
		// The copy of a Space that was made with the rest may come after theirs.
		_, err := r.client.Resource(Resource).Namespace(name).Get(ctx, Name, metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			return err
		}
		_, err = r.report(ctx, last)
		return err
	case last.failure != nil:
		_, err := r.record(ctx, Resource, declares, last.space.Atespace, unready(reasonFailed, last.failure))
		return err
	}
	if err := r.registry.atespaces.CreateAtespace(ctx, last.space.Atespace); err != nil {
		_, told := r.record(ctx, Resource, declares, last.space.Atespace, unready(reasonFailed, err))
		return errors.Join(err, told)
	}
	// What the space needs may take long to answer.
	declares, err := r.record(ctx, Resource, declares, last.space.Atespace, ready())
	if err != nil {
		return err
	}
	lacking, err := r.report(ctx, last)
	if err != nil {
		return err
	}
	undeclared := last.undeclared()
	if last.space.Editable != nil && !slices.Contains(last.space.Editable, keys.Listed) {
		left, err := r.registry.store.Keys(ctx, last.space.ID)
		if err != nil {
			return err
		}
		for _, key := range left {
			undeclared = append(undeclared, keys.Resource+" "+key.Name)
		}
	}
	_, err = r.record(ctx, Resource, declares, last.space.Atespace, contentReady(lacking, undeclared))
	return err
}

// undeclared returns what the space holds of the kinds that only resources change,
// and that none declares.
func (o outcome) undeclared() []string {
	var undeclared []string
	for _, kind := range kinds {
		if o.space.Editable == nil || slices.Contains(o.space.Editable, kind.named().Listed) {
			continue
		}
		for _, name := range o.differs[kind.resource()].others {
			undeclared = append(undeclared, kind.named().Resource+" "+name)
		}
	}
	return undeclared
}

// report records on the resources that declare what the space holds whether they
// are Ready, and returns those that are not.
func (r *Reconciler) report(ctx context.Context, last outcome) (lacking []string, err error) {
	for _, kind := range kinds {
		resources := last.declared[kind.resource()]
		if len(resources) == 0 {
			continue
		}
		slices.SortFunc(resources, func(a, b *unstructured.Unstructured) int { return strings.Compare(a.GetName(), b.GetName()) })
		tells := func(*unstructured.Unstructured) metav1.Condition { return unready(reasonNoSpace, errNoSpace) }
		if last.declared.space() != nil {
			lacks, err := kind.lacks(ctx, r.rules, r.values, r.registry.store, last.space)
			if err != nil {
				return nil, err
			}
			refused := last.differs[kind.resource()].refused
			tells = func(resource *unstructured.Unstructured) metav1.Condition {
				switch why := refused[resource.GetName()]; {
				case refuses(why):
					return unready(reasonFailed, why)
				case why != nil:
					return unready(reasonInvalid, why)
				}
				if why := lacks(resource); why != nil {
					return unready(reasonDependency, why)
				}
				return ready()
			}
		}
		for _, resource := range resources {
			if going(resource) {
				continue
			}
			condition := tells(resource)
			if condition.Status != metav1.ConditionTrue {
				lacking = append(lacking, resource.GetKind()+" "+resource.GetName())
			}
			if _, err := r.record(ctx, kind.resource(), resource, "", condition); err != nil {
				return nil, err
			}
		}
	}
	return lacking, nil
}

// record sets the condition in the resource's status, and the atespace in that of
// a Space, unless the status has them, and returns the resource as it is then.
func (r *Reconciler) record(ctx context.Context, of schema.GroupVersionResource, resource *unstructured.Unstructured, atespace string,
	condition metav1.Condition) (*unstructured.Unstructured, error) {
	var told status
	if raw, found, _ := unstructured.NestedMap(resource.Object, "status"); found {
		if encoded, err := json.Marshal(raw); err == nil {
			_ = json.Unmarshal(encoded, &told)
		}
	}
	condition.ObservedGeneration = resource.GetGeneration()
	if !meta.SetStatusCondition(&told.Conditions, condition) && told.Atespace == atespace && told.ObservedGeneration == condition.ObservedGeneration {
		return resource, nil
	}
	told.Atespace, told.ObservedGeneration = atespace, condition.ObservedGeneration
	patch, err := json.Marshal(map[string]any{"status": told})
	if err != nil {
		return nil, err
	}
	patched, err := r.client.Resource(of).Namespace(resource.GetNamespace()).
		Patch(ctx, resource.GetName(), types.MergePatchType, patch, metav1.PatchOptions{}, "status")
	if apierrors.IsNotFound(err) {
		return resource, nil
	}
	return patched, err
}
