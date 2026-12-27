package spaces

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	"aviary/supervisor/internal/store"
)

// kinds are the kinds of what spaces hold.
var kinds = []kind{accessRules}

// kind is a kind of what spaces hold, which resources of a kind declare.
type kind struct {
	resource schema.GroupVersionResource
	// changes compares what the resources declare with what the space holds of
	// the kind. It returns what to write so that the space holds the first, and
	// why some of the resources cannot be, by their names. What the space holds
	// for a resource that cannot be stays as it is, and so does what was made by
	// hand.
	changes func(space store.Space, resources []*unstructured.Unstructured) ([]change, map[string]error)
}

// change writes one of the differences between what a space holds and what its
// resources declare.
type change func(ctx context.Context, locked store.LockedSpace) error

// ErrHeldName means that nothing in a space can have the name.
var ErrHeldName = fmt.Errorf("a name has only lowercase letters, digits and hyphens, begins and ends with a letter or a digit, and has at most %d characters",
	validation.DNS1123LabelMaxLength)

// AccessRules is the resource that declares the access rule of its name.
var AccessRules = schema.GroupVersionResource{Group: "aviary.io", Version: "v1alpha1", Resource: "accessrules"}

var accessRules = kind{resource: AccessRules, changes: func(space store.Space, resources []*unstructured.Unstructured) ([]change, map[string]error) {
	var changes []change
	held, declared, refused := map[string]store.AccessRule{}, map[string]bool{}, map[string]error{}
	for _, rule := range space.Access {
		held[rule.Name] = rule
	}
	for _, resource := range resources {
		if resource.GetDeletionTimestamp() != nil {
			continue
		}
		rule, err := accessRuleOf(resource)
		if declared[rule.Name] = true; err != nil {
			refused[rule.Name] = err
			continue
		}
		had := held[rule.Name]
		if had.Declared && had.Role == rule.Role && had.Claim == rule.Claim && slices.Equal(had.Values, rule.Values) {
			continue
		}
		changes = append(changes, func(ctx context.Context, locked store.LockedSpace) error {
			_, err := locked.PutAccessRule(ctx, space.ID, rule)
			return err
		})
	}
	for _, rule := range space.Access {
		if rule.Declared && !declared[rule.Name] {
			changes = append(changes, func(ctx context.Context, locked store.LockedSpace) error {
				return locked.DeleteAccessRule(ctx, space.ID, rule.Name)
			})
		}
	}
	return changes, refused
}}

// accessRuleOf returns the rule that the AccessRule declares, or its name and why
// it declares none.
func accessRuleOf(resource *unstructured.Unstructured) (store.AccessRule, error) {
	rule := store.AccessRule{Name: resource.GetName(), Declared: true}
	var spec struct {
		Role   string   `json:"role"`
		Claim  string   `json:"claim"`
		Values []string `json:"values"`
	}
	if err := specOf(resource, &spec); err != nil {
		return rule, err
	}
	rule.Role, rule.Claim, rule.Values = strings.ToLower(spec.Role), spec.Claim, spec.Values
	return rule, CheckAccessRule(rule)
}

// CheckAccessRule returns why a space cannot have the rule, if it cannot.
func CheckAccessRule(rule store.AccessRule) error {
	switch {
	case len(validation.IsDNS1123Label(rule.Name)) > 0:
		return ErrHeldName
	case rule.Role != store.RoleEditor && rule.Role != store.RoleMember:
		return errors.New("the role is editor or member")
	case rule.Claim == "":
		return errors.New("claim must name a claim of the callers' tokens")
	case len(rule.Values) == 0 || slices.Contains(rule.Values, ""):
		return errors.New("values must have at least one value of the claim, and none that is empty")
	case strings.ContainsRune(rule.Claim, 0) || slices.ContainsFunc(rule.Values, func(value string) bool { return strings.ContainsRune(value, 0) }):
		return errors.New("claim and values must not have a NUL character")
	}
	return nil
}
