package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/capacity"
	"aviary/supervisor/internal/credentials"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// holdings reads what spaces hold. It is implemented by *store.Store and by
// store.LockedSpace.
type holdings interface {
	SecretStore(ctx context.Context, space uuid.UUID, name string) (store.SecretStore, error)
	SecretStores(ctx context.Context, space uuid.UUID) ([]store.SecretStore, error)
	Provider(ctx context.Context, space uuid.UUID, name string) (store.Provider, error)
	Providers(ctx context.Context, space uuid.UUID) ([]store.Provider, error)
	McpServer(ctx context.Context, space uuid.UUID, name string) (store.McpServer, error)
	McpServers(ctx context.Context, space uuid.UUID) ([]store.McpServer, error)
	AgentNamed(ctx context.Context, space uuid.UUID, name string) (store.Agent, error)
	Agents(ctx context.Context, space uuid.UUID) ([]store.Agent, error)
}

// held is a kind of what spaces hold, which requests read and change by its name
// in a space: T is one in the store, and S one as a request gives it and a
// response shows it.
type held[T, S any] struct {
	// at is the kind's part of the paths, such as "agents", and resource the kind
	// of the resources that declare one, such as "Agent".
	at, resource string
	// reads is the role that reads the kind. Editors change it.
	reads role
	// names returns why none can have the name, or nil.
	names func(name string) error
	one   func(from holdings, ctx context.Context, space store.Space, name string) (T, error)
	all   func(from holdings, ctx context.Context, space store.Space) ([]T, error)
	// facts returns when one was updated, and whether a resource declares it.
	facts func(T) (updated time.Time, declared bool)
	// given returns what the request gives for the name in the space: to create
	// one, or to replace had.
	given func(a *api, request S, space store.Space, name string, had *T) (T, error)
	// check returns why no space can have it, if none can, and opens why its values
	// cannot be read, if they cannot. The second is nil for a kind without values.
	check func(rules spaces.Rules, given T) error
	opens func(values *credentials.Opener, ctx context.Context, space store.Space, given T) error
	// may refuses to create, change or delete one for a caller who may not. Every
	// editor may if it is nil.
	may  func(a *api, ctx context.Context, one T) error
	put  func(locked store.LockedSpace, ctx context.Context, given T) (T, error)
	drop func(locked store.LockedSpace, ctx context.Context, space uuid.UUID, name string) error
	// shown returns the ones of the space as a list shows them, listed the
	// response with them, and alone what a response that shows only one has
	// besides, if that is not nil.
	shown  func(a *api, ctx context.Context, space store.Space, all []T) ([]S, error)
	listed func([]S) any
	alone  func(a *api, ctx context.Context, one T, shown *S) error
	// dropped is called after one is deleted, unless it is nil.
	dropped func(a *api, ctx context.Context, had T)
}

// serveHeld registers the requests that read and change what spaces hold of the
// kind.
func serveHeld[T, S any](mux *http.ServeMux, a *api, kind held[T, S]) {
	at := "/v1/spaces/{space}/" + kind.at
	mux.Handle("GET "+at, handler(func(w http.ResponseWriter, r *http.Request) error { return kind.list(a, w, r) }))
	mux.Handle("GET "+at+"/{name}", handler(func(w http.ResponseWriter, r *http.Request) error { return kind.get(a, w, r) }))
	mux.Handle("PUT "+at+"/{name}", handler(func(w http.ResponseWriter, r *http.Request) error { return kind.change(a, w, r) }))
	mux.Handle("DELETE "+at+"/{name}", handler(func(w http.ResponseWriter, r *http.Request) error { return kind.delete(a, w, r) }))
}

// find returns the one of the name in the space, or nil if there is none.
func (k held[T, S]) find(ctx context.Context, from holdings, space store.Space, name string) (*T, error) {
	found, err := k.one(from, ctx, space, name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return &found, err
}

// list lists the ones of the space, in the order of their names.
func (k held[T, S]) list(a *api, w http.ResponseWriter, r *http.Request) error {
	space, err := a.spaceAs(r, k.reads)
	if err != nil {
		return err
	}
	all, err := k.all(a.store, r.Context(), space)
	if err != nil {
		return err
	}
	shown, err := k.shown(a, r.Context(), space, all)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, k.listed(shown))
	return nil
}

func (k held[T, S]) get(a *api, w http.ResponseWriter, r *http.Request) error {
	space, err := a.spaceAs(r, k.reads)
	if err != nil {
		return err
	}
	one, err := k.one(a.store, r.Context(), space, r.PathValue("name"))
	if err != nil {
		return err
	}
	shown, err := k.shown(a, r.Context(), space, []T{one})
	if err != nil {
		return err
	}
	if k.alone != nil {
		if err := k.alone(a, r.Context(), one, &shown[0]); err != nil {
			return err
		}
	}
	updated, _ := k.facts(one)
	w.Header().Set("ETag", v1.ETag(updated))
	respond(w, http.StatusOK, shown[0])
	return nil
}

// read returns what the request gives for the name in the space, if the space can
// have it: to create one, or to replace had.
func (k held[T, S]) read(a *api, request S, space store.Space, name string, had *T) (T, error) {
	given, err := k.given(a, request, space, name, had)
	if err == nil {
		err = cannotHold(k.check(a.spaces.Rules, given))
	}
	return given, err
}

// cannotHold refuses a request to have a space hold what it cannot, for the
// reason, if there is one.
func cannotHold(why error) error {
	switch {
	case why == nil, errors.Is(why, capacity.ErrBusy):
		return why
	case errors.Is(why, spaces.ErrHost):
		return refusal(http.StatusBadRequest, "host_not_allowed", why.Error())
	}
	return invalid(why.Error())
}

// change creates the one that the path names, or replaces it.
func (k held[T, S]) change(a *api, w http.ResponseWriter, r *http.Request) error {
	space, err := a.spaceAs(r, editorRole)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if err := k.names(name); err != nil {
		return invalid(err.Error())
	}
	var request S
	if err := decode(w, r, &request); err != nil {
		return err
	}
	read := func(ctx context.Context, from holdings, space store.Space) (given T, had *T, err error) {
		if had, err = k.find(ctx, from, space, name); err != nil {
			return given, had, err
		}
		if err := k.mayReplace(r, had); err != nil {
			return given, had, err
		}
		// Before the request's values: the caller may not know those that a resource
		// gave.
		if err := k.refuses(a, ctx, space, had); err != nil {
			return given, had, err
		}
		if given, err = k.read(a, request, space, name, had); err == nil && k.may != nil {
			err = k.may(a, ctx, given)
		}
		return given, had, err
	}
	given, _, err := read(r.Context(), a.store, space)
	if err != nil {
		return err
	}
	// The values may take a while to be read, during which nothing waits for the
	// space.
	if k.opens != nil {
		if err := cannotHold(k.opens(a.secrets.Values, r.Context(), space, given)); err != nil {
			return err
		}
	}
	status := http.StatusOK
	if err := a.changeSpace(r, func(ctx context.Context, now store.Space, locked store.LockedSpace) error {
		// What the space has now decides, whatever it had before.
		space = now
		var had *T
		if given, had, err = read(ctx, locked, space); err != nil {
			return err
		}
		if had == nil {
			status = http.StatusCreated
		}
		given, err = k.put(locked, ctx, given)
		return err
	}); err != nil {
		return err
	}
	shown, err := k.shown(a, r.Context(), space, []T{given})
	if err != nil {
		return err
	}
	respond(w, status, shown[0])
	return nil
}

// mayReplace refuses a PUT request whose If-None-Match: * is for no resource of
// the name, if there is one, or whose If-Match is for another version than that
// of the one that there is.
func (k held[T, S]) mayReplace(r *http.Request, had *T) error {
	if had == nil {
		if len(r.Header.Values("If-Match")) > 0 {
			return errChanged
		}
		return nil
	}
	if r.Header.Get("If-None-Match") == "*" {
		return errExists
	}
	updated, _ := k.facts(*had)
	return ifMatch(r, updated)
}

// delete deletes the one that the path names.
func (k held[T, S]) delete(a *api, w http.ResponseWriter, r *http.Request) error {
	var had T
	if err := a.changeSpace(r, func(ctx context.Context, space store.Space, locked store.LockedSpace) (err error) {
		name := r.PathValue("name")
		if had, err = k.one(locked, ctx, space, name); err != nil {
			return err
		}
		if err := k.refuses(a, ctx, space, &had); err != nil {
			return err
		}
		if updated, _ := k.facts(had); ifMatch(r, updated) != nil {
			return errChanged
		}
		return k.drop(locked, ctx, space.ID, name)
	}); err != nil {
		return err
	}
	if k.dropped != nil {
		k.dropped(a, r.Context(), had)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// refuses refuses to change by hand what the space has of a name, which is nothing if
// had is nil: for a caller who may not, because a resource declares it, or because
// only resources change the kind there.
func (k held[T, S]) refuses(a *api, ctx context.Context, space store.Space, had *T) error {
	if had != nil {
		if k.may != nil {
			if err := k.may(a, ctx, *had); err != nil {
				return err
			}
		}
		if _, declared := k.facts(*had); declared && space.Declared {
			return refusal(http.StatusConflict, "declared", "its "+k.resource+" resource declares it: change that instead")
		}
	}
	return k.locked(a, space)
}

// locked refuses to change the kind by hand in a space where only resources do.
func (k held[T, S]) locked(a *api, space store.Space) error {
	switch {
	case slices.Contains(a.spaces.editable(space), strings.ReplaceAll(k.at, "-", "_")):
		return nil
	case !space.Declared:
		return refusal(http.StatusConflict, "declared", "only resources change what this installation's spaces hold: declare the space with them")
	}
	return refusal(http.StatusConflict, "declared", fmt.Sprintf("only %s resources change this, since spec.editable of the space's Space does not name the kind", k.resource))
}

// spaceAs returns the space that the path names, in which the caller must have
// the role.
func (a *api) spaceAs(r *http.Request, need role) (store.Space, error) {
	space, err := a.store.SpaceNamed(r.Context(), r.PathValue("space"))
	return space, a.sees(r.Context(), r.PathValue("space"), space, err, need)
}

// changeSpace calls change with the space that the path names, of which the
// caller must be an editor, while nothing else changes the space. change must
// use what it is given in place of the store.
func (a *api) changeSpace(r *http.Request, change func(context.Context, store.Space, store.LockedSpace) error) error {
	// Who may not change the space does not wait for it.
	if _, err := a.spaceAs(r, editorRole); err != nil {
		return err
	}
	name := r.PathValue("space")
	return a.store.LockSpace(r.Context(), name, func(ctx context.Context, locked store.LockedSpace) error {
		space, err := locked.Space(ctx)
		if err := a.sees(ctx, name, space, err, editorRole); err != nil {
			return err
		}
		return change(ctx, space, locked)
	})
}

// sees refuses the named space, or the error of reading it, to a caller without
// the role in it.
func (a *api) sees(ctx context.Context, name string, space store.Space, err error, need role) error {
	if err == nil {
		err = a.mayAs(ctx, space, need)
	}
	if errors.Is(err, store.ErrNotFound) || err == errNotFound {
		return noSpace(name)
	}
	return err
}

// sameNames refuses a request that names another than its path does. A request may
// leave the names out.
func sameNames(space, name string, in store.Space, path string) error {
	switch {
	case space != "" && space != in.Name:
		return invalid("space cannot change: it is the one in the path")
	case name != "" && name != path:
		return invalid("name cannot change: it is the one in the path")
	}
	return nil
}

// each returns the items as show makes them of each.
func each[T, S any](items []T, show func(T) S) []S {
	shown := make([]S, len(items))
	for i, item := range items {
		shown[i] = show(item)
	}
	return shown
}

// accessRules are the rules that give callers their roles. Only a space's
// editors read them, since they can name people, and only administrators change
// those of editors.
var accessRules = held[store.AccessRule, v1.AccessRule]{
	at: "access-rules", resource: "AccessRule", reads: editorRole, names: spaces.CheckHeldName,
	one: func(_ holdings, _ context.Context, space store.Space, name string) (store.AccessRule, error) {
		i := slices.IndexFunc(space.Access, func(rule store.AccessRule) bool { return rule.Name == name })
		if i < 0 {
			return store.AccessRule{}, store.ErrNotFound
		}
		return space.Access[i], nil
	},
	all: func(_ holdings, _ context.Context, space store.Space) ([]store.AccessRule, error) {
		return space.Access, nil
	},
	facts: func(rule store.AccessRule) (time.Time, bool) { return rule.UpdatedAt, rule.Declared },
	given: func(_ *api, request v1.AccessRule, space store.Space, name string, _ *store.AccessRule) (store.AccessRule, error) {
		return store.AccessRule{Space: space.ID, Name: name, Role: request.Role, Claim: request.Claim, Values: request.Values},
			sameNames("", request.Name, space, name)
	},
	check: spaces.Rules.CheckAccessRule,
	may: func(a *api, ctx context.Context, rule store.AccessRule) error {
		if rule.Role == store.RoleEditor && !a.allSpaces(ctx) {
			return errEditorsAccess
		}
		return nil
	},
	put: store.LockedSpace.PutAccessRule, drop: store.LockedSpace.DeleteAccessRule,
	shown: func(_ *api, _ context.Context, space store.Space, all []store.AccessRule) ([]v1.AccessRule, error) {
		return each(all, func(rule store.AccessRule) v1.AccessRule {
			return v1.AccessRule{
				Name: rule.Name, Role: rule.Role, Claim: rule.Claim, Values: rule.Values, Declared: rule.Declared && space.Declared,
				CreatedAt: rule.CreatedAt, UpdatedAt: rule.UpdatedAt,
			}
		}), nil
	},
	listed: func(all []v1.AccessRule) any { return v1.AccessRules{AccessRules: all} },
}

var errEditorsAccess = refusal(http.StatusForbidden, "forbidden", "only administrators decide who is an editor")
