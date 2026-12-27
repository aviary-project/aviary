package spaces

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/net/http/httpguts"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	"aviary/supervisor/internal/credentials"
	"aviary/supervisor/internal/store"
)

// kinds are the kinds of what spaces hold.
var kinds = []kind{accessRules, secretStores}

// kind is a kind of what spaces hold, which resources of a kind declare. It is
// implemented by kindOf.
type kind interface {
	resource() schema.GroupVersionResource
	// compare compares what the resources declare with what the space holds of
	// the kind. It returns what to write so that the space holds the first, and
	// why some of the resources cannot be, by their names. What the space holds
	// for a resource that cannot be stays as it is, and so does what was made by
	// hand.
	compare(ctx context.Context, holds holder, space store.Space, resources []*unstructured.Unstructured) ([]change, map[string]error, error)
	// lacks returns what is missing for what the resource declares to be used, or
	// nil if nothing is.
	lacks(ctx context.Context, values *credentials.Opener, space store.Space, resource *unstructured.Unstructured) error
}

// change writes one of the differences between what a space holds and what its
// resources declare.
type change func(ctx context.Context, locked store.LockedSpace) error

// holder tells what spaces hold. It is implemented by *store.Store and by
// store.LockedSpace.
type holder interface {
	SecretStores(ctx context.Context, space uuid.UUID) ([]store.SecretStore, error)
}

// kindOf is the kind of what is a T in the store.
type kindOf[T any] struct {
	of schema.GroupVersionResource
	// declares returns what the resource declares in the space, or why it
	// declares nothing.
	declares func(space store.Space, resource *unstructured.Unstructured) (T, error)
	// holds returns what the space holds of the kind.
	holds func(ctx context.Context, holds holder, space store.Space) ([]T, error)
	// about returns the name of a T, whether a resource declared it, and all of
	// it that a resource declares.
	about func(T) (name string, declared bool, all T)
	put   func(locked store.LockedSpace, ctx context.Context, held T) (T, error)
	drop  func(locked store.LockedSpace, ctx context.Context, space uuid.UUID, name string) error
	// needs is lacks for what a resource declares, or nil if the kind needs
	// nothing.
	needs func(ctx context.Context, values *credentials.Opener, space store.Space, declared T) error
}

func (k kindOf[T]) resource() schema.GroupVersionResource { return k.of }

func (k kindOf[T]) compare(ctx context.Context, holds holder, space store.Space, resources []*unstructured.Unstructured) ([]change, map[string]error, error) {
	held, err := k.holds(ctx, holds, space)
	if err != nil {
		return nil, nil, err
	}
	had := make(map[string]T, len(held))
	for _, each := range held {
		name, _, all := k.about(each)
		had[name] = all
	}
	var changes []change
	declared, refused := map[string]bool{}, map[string]error{}
	for _, resource := range resources {
		if resource.GetDeletionTimestamp() != nil {
			continue
		}
		given, err := k.declares(space, resource)
		if declared[resource.GetName()] = true; err != nil {
			refused[resource.GetName()] = err
			continue
		}
		if before, found := had[resource.GetName()]; found && reflect.DeepEqual(before, given) {
			continue
		}
		changes = append(changes, func(ctx context.Context, locked store.LockedSpace) error {
			_, err := k.put(locked, ctx, given)
			return err
		})
	}
	for _, each := range held {
		if name, was, _ := k.about(each); was && !declared[name] {
			changes = append(changes, func(ctx context.Context, locked store.LockedSpace) error { return k.drop(locked, ctx, space.ID, name) })
		}
	}
	return changes, refused, nil
}

func (k kindOf[T]) lacks(ctx context.Context, values *credentials.Opener, space store.Space, resource *unstructured.Unstructured) error {
	if k.needs == nil {
		return nil
	}
	given, err := k.declares(space, resource)
	if err != nil {
		return err
	}
	return k.needs(ctx, values, space, given)
}

// ErrHeldName means that nothing in a space can have the name.
var ErrHeldName = fmt.Errorf("a name has only lowercase letters, digits and hyphens, begins and ends with a letter or a digit, and has at most %d characters",
	validation.DNS1123LabelMaxLength)

// CheckHeldName returns ErrHeldName if nothing in a space can have the name.
func CheckHeldName(name string) error {
	if len(validation.IsDNS1123Label(name)) > 0 {
		return ErrHeldName
	}
	return nil
}

// maxServerName is the most characters of the name of an MCP server, which begins
// the names of its tools, and OwnServer the name of the one that the runner has
// itself.
const (
	maxServerName = 32
	OwnServer     = "aviary"
)

// CheckServerName returns why no MCP server in a space can have the name, if none
// can.
func CheckServerName(name string) error {
	switch {
	case name == OwnServer:
		return fmt.Errorf("no MCP server is named %s: every agent has one of its own of that name", name)
	case len(name) > maxServerName:
		return fmt.Errorf("the name of an MCP server has at most %d characters", maxServerName)
	}
	return CheckHeldName(name)
}

// AccessRules is the resource that declares the access rule of its name.
var AccessRules = schema.GroupVersionResource{Group: "aviary.io", Version: "v1alpha1", Resource: "accessrules"}

var accessRules = kindOf[store.AccessRule]{
	of: AccessRules,
	declares: func(space store.Space, resource *unstructured.Unstructured) (store.AccessRule, error) {
		var spec struct {
			Role   string   `json:"role"`
			Claim  string   `json:"claim"`
			Values []string `json:"values"`
		}
		if err := specOf(resource, &spec); err != nil {
			return store.AccessRule{}, err
		}
		rule := store.AccessRule{
			Space: space.ID, Name: resource.GetName(), Role: strings.ToLower(spec.Role), Claim: spec.Claim, Values: spec.Values, Declared: true,
		}
		return rule, CheckAccessRule(rule)
	},
	holds: func(_ context.Context, _ holder, space store.Space) ([]store.AccessRule, error) {
		return space.Access, nil
	},
	about: func(rule store.AccessRule) (string, bool, store.AccessRule) {
		declared := rule
		declared.CreatedAt, declared.UpdatedAt = time.Time{}, time.Time{}
		return rule.Name, rule.Declared, declared
	},
	put: store.LockedSpace.PutAccessRule, drop: store.LockedSpace.DeleteAccessRule,
}

// CheckAccessRule returns why a space cannot have the rule, if it cannot.
func CheckAccessRule(rule store.AccessRule) error {
	switch {
	case rule.Role != store.RoleEditor && rule.Role != store.RoleMember:
		return errors.New("the role is editor or member")
	case rule.Claim == "":
		return errors.New("claim must name a claim of the callers' tokens")
	case len(rule.Values) == 0 || slices.Contains(rule.Values, ""):
		return errors.New("values must have at least one value of the claim, and none that is empty")
	case strings.ContainsRune(rule.Claim, 0) || slices.ContainsFunc(rule.Values, func(value string) bool { return strings.ContainsRune(value, 0) }):
		return errors.New("claim and values must not have a NUL character")
	}
	return CheckHeldName(rule.Name)
}

// SecretStores is the resource that declares the secret store of its name.
var SecretStores = schema.GroupVersionResource{Group: "aviary.io", Version: "v1alpha1", Resource: "secretstores"}

// DefaultMount is the mount path of the secrets engine of a secret store that
// names none.
const DefaultMount = "secret"

var secretStores = kindOf[store.SecretStore]{
	of: SecretStores,
	declares: func(space store.Space, resource *unstructured.Unstructured) (store.SecretStore, error) {
		var spec struct {
			Vault struct {
				Address string `json:"address"`
				Mount   string `json:"mount"`
				Path    string `json:"path"`
				Token   struct {
					Value     string        `json:"value"`
					SecretRef *store.KeyRef `json:"secretRef"`
				} `json:"token"`
			} `json:"vault"`
		}
		spec.Vault.Mount = DefaultMount
		if err := specOf(resource, &spec); err != nil {
			return store.SecretStore{}, err
		}
		vault := spec.Vault
		from := store.SecretStore{
			Space: space.ID, Name: resource.GetName(), Address: vault.Address, Mount: vault.Mount, Path: vault.Path,
			Token: store.Credential{Plain: vault.Token.Value, Secret: vault.Token.SecretRef}, Declared: true,
		}
		return from, CheckSecretStore(from)
	},
	holds: func(ctx context.Context, holds holder, space store.Space) ([]store.SecretStore, error) {
		return holds.SecretStores(ctx, space.ID)
	},
	about: func(from store.SecretStore) (string, bool, store.SecretStore) {
		declared := from
		declared.CreatedAt, declared.UpdatedAt = time.Time{}, time.Time{}
		return from.Name, from.Declared, declared
	},
	put: store.LockedSpace.PutSecretStore, drop: store.LockedSpace.DeleteSecretStore,
	needs: func(ctx context.Context, values *credentials.Opener, space store.Space, from store.SecretStore) error {
		return values.CheckStore(ctx, space, from)
	},
}

// CheckSecretStore returns why a space cannot have the secret store, if it
// cannot.
func CheckSecretStore(from store.SecretStore) error {
	address, err := url.Parse(from.Address)
	switch token := from.Token; {
	case err != nil || address.Scheme != "http" && address.Scheme != "https" || address.Hostname() == "" ||
		address.User != nil || address.RawQuery != "" || address.ForceQuery || address.Fragment != "":
		return errors.New("vault.address must be an http or https URL, without a user name, query or fragment")
	case !isPath(from.Mount) || !isPath(from.Path):
		return errors.New("vault.mount and vault.path must be the paths of a secrets engine and of a secret in it, without a slash at either end and without . or .. in them")
	case token.IsZero(), token.Secret != nil && token.Plain != "":
		return errors.New("vault.token must have either secretRef or value")
	case token.Secret != nil && (len(validation.IsDNS1123Subdomain(token.Secret.Name)) > 0 || len(validation.IsConfigMapKey(token.Secret.Key)) > 0):
		return errors.New("vault.token.secretRef must have the name of a Secret and a key of it")
	case !httpguts.ValidHeaderFieldValue(token.Plain):
		return errors.New("vault.token.value must be the value of an HTTP header")
	}
	return CheckHeldName(from.Name)
}

// isPath reports whether the text is a path below another, which stays there.
func isPath(text string) bool {
	for segment := range strings.SplitSeq(text, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsFunc(segment, unicode.IsControl) {
			return false
		}
	}
	return true
}
