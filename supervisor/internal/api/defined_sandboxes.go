package api

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// sandboxes are what the sandboxes of sessions are made of: those that spaces define, and
// the installation's.
var sandboxes = held[store.Sandbox, v1.Sandbox]{
	at: "sandboxes", resource: "Sandbox", reads: build, changes: build, names: spaces.CheckHeldName,
	one: func(from holdings, ctx context.Context, space store.Space, name string) (store.Sandbox, error) {
		return from.Sandbox(ctx, space.ID, name)
	},
	all: func(from holdings, ctx context.Context, space store.Space) ([]store.Sandbox, error) {
		return from.Sandboxes(ctx, space.ID)
	},
	facts: func(sandbox store.Sandbox) (time.Time, bool) { return sandbox.UpdatedAt, sandbox.Declared },
	given: (*api).sandboxOf, check: spaces.Rules.CheckSandbox,
	lacks: func(a *api, ctx context.Context, _ store.Space, sandbox store.Sandbox) error {
		return a.spaces.Rules.Fits(ctx)(sandbox.Size)
	},
	put: store.LockedSpace.PutSandbox, drop: store.LockedSpace.DeleteSandbox,
	shown: func(_ *api, _ context.Context, space store.Space, all []store.Sandbox) ([]v1.Sandbox, error) {
		return each(all, func(sandbox store.Sandbox) v1.Sandbox { return sandbox.Shown(space) }), nil
	},
	lists: func(a *api, _ context.Context, space store.Space, own []store.Sandbox) (any, error) {
		all := a.builtinSandboxes(space)
		for _, sandbox := range own {
			all[sandbox.Name] = sandbox.Shown(space)
		}
		listed := slices.AppendSeq([]v1.Sandbox{}, maps.Values(all))
		slices.SortFunc(listed, func(a, b v1.Sandbox) int { return strings.Compare(a.Name, b.Name) })
		return v1.Sandboxes{Sandboxes: listed}, nil
	},
	builtins: (*api).builtinSandboxes,
}

// builtinSandboxes returns the installation's sandboxes as the space has them, by name.
func (a *api) builtinSandboxes(space store.Space) map[string]v1.Sandbox {
	builtins := map[string]v1.Sandbox{}
	for name, of := range a.driver.Builtins() {
		builtin := store.Sandbox{Definition: of}.Shown(space)
		builtin.Builtin = true
		builtins[name] = builtin
	}
	return builtins
}

// sandboxOf returns the sandbox that a request gives for the name in the space.
func (a *api) sandboxOf(request v1.Sandbox, space store.Space, name string, _ *store.Sandbox) (store.Sandbox, error) {
	limits := request.Resources.Limits
	return store.Sandbox{
		Space: space.ID, Definition: store.Definition{Name: name, Image: request.Image, Size: spaces.SizeOf(limits.CPU, limits.Memory)},
	}, sameNames(request.Space, request.Name, space, name)
}
