package spaces

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/conversion"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"aviary/supervisor/internal/credentials"
	"aviary/supervisor/internal/store"
)

// The resources that declare what the space of their namespace holds, each what
// has its name.
var (
	AccessRules    = declaring("accessrules")
	SecretStores   = declaring("secretstores")
	ModelProviders = declaring("modelproviders")
	McpServers     = declaring("mcpservers")
	Agents         = declaring("agents")
)

func declaring(plural string) schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: "aviary.io", Version: "v1alpha1", Resource: plural}
}

// kinds are the kinds of what spaces hold.
var kinds = []kind{accessRules, secretStores, modelProviders, mcpServers, agents}

// Kind names a kind of what spaces hold: by the kind of its resources, as in
// "ModelProvider", and as the API lists it, as in "model_providers".
type Kind struct {
	Resource, Listed string
}

// Kinds are the kinds of what spaces hold.
func Kinds() []Kind {
	named := make([]Kind, len(kinds))
	for i, kind := range kinds {
		named[i] = kind.named()
	}
	return named
}

// editableOf returns the kinds that the Space lets be changed by hand too, as the
// API lists them, or nil for all.
func editableOf(space *unstructured.Unstructured) []string {
	named, found, _ := unstructured.NestedStringSlice(space.Object, "spec", "editable")
	if !found {
		return nil
	}
	editable := []string{}
	for _, kind := range Kinds() {
		if slices.Contains(named, kind.Resource) {
			editable = append(editable, kind.Listed)
		}
	}
	return editable
}

// kind is a kind of what spaces hold, which resources of a kind declare. It is
// implemented by kindOf.
type kind interface {
	named() Kind
	resource() schema.GroupVersionResource
	// compare compares what the resources declare with what the space holds of the
	// kind.
	compare(ctx context.Context, rules Rules, holds holder, space store.Space, resources []*unstructured.Unstructured) (difference, error)
	// lacks returns what tells what is missing for what a resource declares to be
	// used, if anything is.
	lacks(ctx context.Context, rules Rules, values *credentials.Opener, holds holder, space store.Space) (func(*unstructured.Unstructured) error, error)
}

// difference is how what a space holds of a kind differs from what the resources
// declare.
type difference struct {
	// changes make the space hold it. What was made by hand stays as it is, unless a
	// resource declares it.
	changes []change
	// unmarked are the resources that get the finalizer before that.
	unmarked []*unstructured.Unstructured
	// refused says why some of the resources cannot be, by their names. What the
	// space holds for them stays as it is.
	refused map[string]error
	// others are the names of what the space holds that no resource declares.
	others []string
}

// change is a change of what a space holds of the name, with what it does for the
// log.
type change struct {
	of, does string
	do       func(ctx context.Context, locked store.LockedSpace) error
}

// holder tells what spaces hold. It is implemented by *store.Store and by
// store.LockedSpace.
type holder interface {
	SecretStores(ctx context.Context, space uuid.UUID) ([]store.SecretStore, error)
	Providers(ctx context.Context, space uuid.UUID) ([]store.Provider, error)
	McpServers(ctx context.Context, space uuid.UUID) ([]store.McpServer, error)
	Agents(ctx context.Context, space uuid.UUID) ([]store.Agent, error)
}

// kindOf is the kind of what is a T in the store.
type kindOf[T any] struct {
	of   schema.GroupVersionResource
	kind Kind
	// names returns why none can have the name, if none can.
	names func(name string) error
	// declares returns what the resource declares in the space, or why it cannot be
	// read.
	declares func(space store.Space, resource *unstructured.Unstructured) (T, error)
	// check returns why no space can have it, if none can, and fits why the space
	// cannot, which has had of its name or nothing. Any can that fits is nil for.
	check func(rules Rules, declared T) error
	fits  func(rules Rules, had *T, declared T) error
	// holds returns what the space holds of the kind.
	holds func(holds holder, ctx context.Context, space store.Space) ([]T, error)
	// facts returns the name of a T, and whether a resource declared it.
	facts func(T) (name string, declared bool)
	put   func(locked store.LockedSpace, ctx context.Context, declared T) (T, error)
	// drop is what becomes of what a resource declared, once none does. If it
	// could not be made again as it was, that is not to delete it, which deletes
	// does then, but only for a resource that is being deleted. The resources of
	// such a kind have the finalizer, so that no Supervisor misses that.
	drop    func(locked store.LockedSpace, ctx context.Context, space uuid.UUID, name string) error
	deletes func(locked store.LockedSpace, ctx context.Context, space uuid.UUID, name string) error
	// needs returns what tells why what a resource declares cannot be used, if it
	// cannot. It is nil for a kind that needs nothing.
	needs func(ctx context.Context, rules Rules, values *credentials.Opener, holds holder, space store.Space) (func(T) error, error)
}

func (k kindOf[T]) named() Kind { return k.kind }

func (k kindOf[T]) resource() schema.GroupVersionResource { return k.of }

// same compares what a resource declares with what a space holds, without what
// the store adds: IDs and times. It takes an empty list for none.
var same = conversion.EqualitiesOrDie(
	func(_, _ uuid.UUID) bool { return true },
	func(_, _ time.Time) bool { return true },
)

func (k kindOf[T]) compare(ctx context.Context, rules Rules, holds holder, space store.Space, resources []*unstructured.Unstructured) (difference, error) {
	held, err := k.holds(holds, ctx, space)
	if err != nil {
		return difference{}, err
	}
	had := make(map[string]T, len(held))
	for _, each := range held {
		name, _ := k.facts(each)
		had[name] = each
	}
	differs, kept := difference{refused: map[string]error{}}, map[string]bool{}
	changes := func(does, name string, do func(ctx context.Context, locked store.LockedSpace) error) {
		differs.changes = append(differs.changes, change{of: name, does: does, do: do})
	}
	for _, resource := range resources {
		name := resource.GetName()
		before, found := had[name]
		_, declared := k.facts(before)
		if going(resource) {
			if k.deletes != nil && marked(resource) && declared {
				kept[name] = true
				changes("deleted", name, func(ctx context.Context, locked store.LockedSpace) error {
					return k.deletes(locked, ctx, space.ID, name)
				})
			}
			continue
		}
		kept[name] = true
		given, err := k.given(rules, space, resource)
		if err == nil && k.fits != nil {
			var replaced *T
			if found {
				replaced = &before
			}
			err = k.fits(rules, replaced, given)
		}
		// What an earlier declaration of the resource made goes with it, too.
		if k.deletes != nil && !marked(resource) && (err == nil || declared) {
			differs.unmarked = append(differs.unmarked, resource)
		}
		if err != nil {
			differs.refused[name] = err
			continue
		}
		if !found || !same.DeepEqual(before, given) {
			changes("put", name, func(ctx context.Context, locked store.LockedSpace) error {
				_, err := k.put(locked, ctx, given)
				return err
			})
		}
	}
	dropped := "deleted"
	if k.deletes != nil {
		dropped = "released"
	}
	for _, each := range held {
		name, declared := k.facts(each)
		if kept[name] {
			continue
		}
		if declared {
			changes(dropped, name, func(ctx context.Context, locked store.LockedSpace) error { return k.drop(locked, ctx, space.ID, name) })
		}
		if !declared || k.deletes != nil {
			differs.others = append(differs.others, name)
		}
	}
	return differs, nil
}

// given returns what the resource declares in the space, or why the space cannot
// have it.
func (k kindOf[T]) given(rules Rules, space store.Space, resource *unstructured.Unstructured) (T, error) {
	declared, err := k.declares(space, resource)
	if err == nil {
		err = k.names(resource.GetName())
	}
	if err == nil {
		err = k.check(rules, declared)
	}
	return declared, err
}

func (k kindOf[T]) lacks(ctx context.Context, rules Rules, values *credentials.Opener, holds holder, space store.Space) (func(*unstructured.Unstructured) error, error) {
	if k.needs == nil {
		return func(*unstructured.Unstructured) error { return nil }, nil
	}
	needs, err := k.needs(ctx, rules, values, holds, space)
	return func(resource *unstructured.Unstructured) error {
		declared, err := k.declares(space, resource)
		if err != nil {
			return err
		}
		return needs(declared)
	}, err
}

// specOf reads the resource's spec.
func specOf(resource *unstructured.Unstructured, into any) error {
	fields, _, _ := unstructured.NestedMap(resource.Object, "spec")
	encoded, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	if store.HasNUL(encoded) {
		return errors.New("a text has a NUL character")
	}
	return json.Unmarshal(encoded, into)
}

// value is a value as resources give it: in plain text, or by the name of a key
// in a Kubernetes Secret of the namespace or in a secret store of the space.
type value struct {
	Value     string        `json:"value"`
	SecretRef *store.KeyRef `json:"secretRef"`
	StoreRef  *store.KeyRef `json:"storeRef"`
}

func (v value) kept() store.Credential {
	return store.Credential{Plain: v.Value, Secret: v.SecretRef, Store: v.StoreRef}
}

// headers are the headers of an endpoint as resources give them.
type headers []struct {
	Name string `json:"name"`
	value
}

func (h headers) kept() []store.Header {
	kept := make([]store.Header, len(h))
	for i, header := range h {
		kept[i] = store.Header{Name: strings.ToLower(header.Name), Credential: header.value.kept()}
	}
	return kept
}

// auth is how the requests to an endpoint are authorized, as resources give it.
type auth string

func (a auth) kept() string {
	if a == "UserToken" {
		return store.AuthUserToken
	}
	return store.AuthFixed
}

var accessRules = kindOf[store.AccessRule]{
	of: AccessRules, kind: Kind{"AccessRule", "access_rules"}, names: CheckHeldName, check: Rules.CheckAccessRule,
	declares: func(space store.Space, resource *unstructured.Unstructured) (store.AccessRule, error) {
		var spec struct {
			Role   string   `json:"role"`
			Claim  string   `json:"claim"`
			Values []string `json:"values"`
		}
		err := specOf(resource, &spec)
		return store.AccessRule{
			Space: space.ID, Name: resource.GetName(), Role: strings.ToLower(spec.Role), Claim: spec.Claim, Values: spec.Values, Declared: true,
		}, err
	},
	holds: func(_ holder, _ context.Context, space store.Space) ([]store.AccessRule, error) {
		return space.Access, nil
	},
	facts: func(rule store.AccessRule) (string, bool) { return rule.Name, rule.Declared },
	put:   store.LockedSpace.PutAccessRule, drop: store.LockedSpace.DeleteAccessRule,
}

// DefaultMount is the mount path of the secrets engine of a secret store that
// names none.
const DefaultMount = "secret"

var secretStores = kindOf[store.SecretStore]{
	of: SecretStores, kind: Kind{"SecretStore", "secret_stores"}, names: CheckHeldName, check: Rules.CheckSecretStore,
	declares: func(space store.Space, resource *unstructured.Unstructured) (store.SecretStore, error) {
		var spec struct {
			Vault struct {
				Address string `json:"address"`
				Mount   string `json:"mount"`
				Path    string `json:"path"`
				Token   value  `json:"token"`
			} `json:"vault"`
		}
		err := specOf(resource, &spec)
		return store.SecretStore{
			Space: space.ID, Name: resource.GetName(), Address: spec.Vault.Address, Mount: cmp.Or(spec.Vault.Mount, DefaultMount),
			Path: spec.Vault.Path, Token: spec.Vault.Token.kept(), Declared: true,
		}, err
	},
	holds: func(holds holder, ctx context.Context, space store.Space) ([]store.SecretStore, error) {
		return holds.SecretStores(ctx, space.ID)
	},
	facts: func(from store.SecretStore) (string, bool) { return from.Name, from.Declared },
	put:   store.LockedSpace.PutSecretStore, drop: store.LockedSpace.DeleteSecretStore,
	needs: func(ctx context.Context, _ Rules, values *credentials.Opener, _ holder, space store.Space) (func(store.SecretStore) error, error) {
		return func(from store.SecretStore) error { return values.CheckStore(ctx, space, from) }, nil
	},
}

var modelProviders = kindOf[store.Provider]{
	of: ModelProviders, kind: Kind{"ModelProvider", "model_providers"}, names: CheckHeldName, check: Rules.CheckProvider,
	declares: func(space store.Space, resource *unstructured.Unstructured) (store.Provider, error) {
		var spec struct {
			URL     string  `json:"url"`
			APIKey  value   `json:"apiKey"`
			Headers headers `json:"headers"`
			Auth    auth    `json:"auth"`
		}
		err := specOf(resource, &spec)
		return store.Provider{
			Space: space.ID, Name: resource.GetName(), URL: spec.URL, APIKey: spec.APIKey.kept(), Headers: spec.Headers.kept(),
			Auth: spec.Auth.kept(), Declared: true,
		}, err
	},
	holds: func(holds holder, ctx context.Context, space store.Space) ([]store.Provider, error) {
		return holds.Providers(ctx, space.ID)
	},
	facts: func(provider store.Provider) (string, bool) { return provider.Name, provider.Declared },
	put:   store.LockedSpace.PutProvider, drop: store.LockedSpace.DeleteProvider,
	needs: func(ctx context.Context, _ Rules, values *credentials.Opener, _ holder, space store.Space) (func(store.Provider) error, error) {
		return func(provider store.Provider) error {
			_, _, err := values.Provider(ctx, space, provider)
			return err
		}, nil
	},
}

var mcpServers = kindOf[store.McpServer]{
	of: McpServers, kind: Kind{"MCPServer", "mcp_servers"}, names: CheckServerName, check: Rules.CheckMcpServer,
	declares: func(space store.Space, resource *unstructured.Unstructured) (store.McpServer, error) {
		var spec struct {
			HTTP *struct {
				URL     string  `json:"url"`
				Headers headers `json:"headers"`
				Auth    auth    `json:"auth"`
			} `json:"http"`
			Stdio *struct {
				Command string            `json:"command"`
				Args    []string          `json:"args"`
				Env     map[string]string `json:"env"`
			} `json:"stdio"`
		}
		err := specOf(resource, &spec)
		server := store.McpServer{Space: space.ID, Name: resource.GetName(), Auth: store.AuthFixed, Declared: true}
		switch at, run := spec.HTTP, spec.Stdio; {
		case at != nil && run != nil:
			err = cmp.Or(err, errors.New("a server is over http or over stdio"))
		case at != nil:
			server.Transport, server.URL, server.Headers, server.Auth = store.TransportHTTP, at.URL, at.Headers.kept(), at.Auth.kept()
		case run != nil:
			server.Transport, server.Command, server.Args, server.Env = store.TransportStdio, run.Command, run.Args, run.Env
		}
		return server, err
	},
	holds: func(holds holder, ctx context.Context, space store.Space) ([]store.McpServer, error) {
		return holds.McpServers(ctx, space.ID)
	},
	facts: func(server store.McpServer) (string, bool) { return server.Name, server.Declared },
	put:   store.LockedSpace.PutMcpServer, drop: store.LockedSpace.DeleteMcpServer,
	needs: func(ctx context.Context, _ Rules, values *credentials.Opener, _ holder, space store.Space) (func(store.McpServer) error, error) {
		return func(server store.McpServer) error {
			_, err := values.McpServer(ctx, space, server)
			return err
		}, nil
	},
}

var agents = kindOf[store.Agent]{
	of: Agents, kind: Kind{"Agent", "agents"}, names: CheckHeldName, check: Rules.CheckAgent, fits: Rules.CheckHarness,
	declares: func(space store.Space, resource *unstructured.Unstructured) (store.Agent, error) {
		var spec struct {
			DisplayName  string   `json:"displayName"`
			Description  string   `json:"description"`
			Harness      string   `json:"harness"`
			Instructions string   `json:"instructions"`
			Provider     string   `json:"provider"`
			Model        string   `json:"model"`
			McpServers   []string `json:"mcpServers"`
			A2UI         bool     `json:"a2ui"`
			Examples     []string `json:"examples"`
			Look         string   `json:"look"`
		}
		err := specOf(resource, &spec)
		return store.Agent{
			Space: space.ID, Name: resource.GetName(), DisplayName: strings.TrimSpace(spec.DisplayName), Description: spec.Description,
			Harness: spec.Harness, Instructions: spec.Instructions, Provider: spec.Provider, Model: spec.Model, McpServers: spec.McpServers,
			A2UI: spec.A2UI, Examples: spec.Examples, Look: spec.Look, Declared: true,
		}, err
	},
	holds: func(holds holder, ctx context.Context, space store.Space) ([]store.Agent, error) {
		return holds.Agents(ctx, space.ID)
	},
	facts: func(agent store.Agent) (string, bool) { return agent.Name, agent.Declared },
	put:   store.LockedSpace.PutAgent, drop: store.LockedSpace.ReleaseAgent, deletes: store.LockedSpace.DeleteAgent,
	needs: func(ctx context.Context, rules Rules, _ *credentials.Opener, holds holder, space store.Space) (func(store.Agent) error, error) {
		providers, err := holds.Providers(ctx, space.ID)
		if err != nil {
			return nil, err
		}
		servers, err := holds.McpServers(ctx, space.ID)
		if err != nil {
			return nil, err
		}
		return func(agent store.Agent) error {
			// It had it once, since no new agent can have one that is not there.
			if !slices.Contains(rules.Harnesses, agent.Harness) {
				return errors.New("the installation has no harness " + agent.Harness)
			}
			var missing []string
			if !slices.ContainsFunc(providers, func(provider store.Provider) bool { return provider.Name == agent.Provider }) {
				missing = append(missing, "model provider "+agent.Provider)
			}
			for _, name := range agent.McpServers {
				if !slices.ContainsFunc(servers, func(server store.McpServer) bool { return server.Name == name }) {
					missing = append(missing, "MCP server "+name)
				}
			}
			if len(missing) > 0 {
				return errors.New("the space has no " + strings.Join(missing, ", no "))
			}
			return nil
		}, nil
	},
}
