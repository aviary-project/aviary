package api

import (
	"cmp"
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
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// holdings reads what spaces hold. It is implemented by *store.Store and by
// store.LockedSpace.
type holdings interface {
	SpaceFor(ctx context.Context, name string, caller store.Caller) (store.Space, store.Access, error)
	Member(ctx context.Context, space uuid.UUID, name string) (store.Member, error)
	Members(ctx context.Context, space uuid.UUID) ([]store.Member, error)
	Key(ctx context.Context, space uuid.UUID, name string) (store.Key, error)
	Keys(ctx context.Context, space uuid.UUID) ([]store.Key, error)
	PersonKnownAs(ctx context.Context, any []store.Username) (store.Principal, error)
	SecretStore(ctx context.Context, space uuid.UUID, name string) (store.SecretStore, error)
	SecretStores(ctx context.Context, space uuid.UUID) ([]store.SecretStore, error)
	Provider(ctx context.Context, space uuid.UUID, name string) (store.Provider, error)
	Providers(ctx context.Context, space uuid.UUID) ([]store.Provider, error)
	McpServer(ctx context.Context, space uuid.UUID, name string) (store.McpServer, error)
	McpServers(ctx context.Context, space uuid.UUID) ([]store.McpServer, error)
	Sandbox(ctx context.Context, space uuid.UUID, name string) (store.Sandbox, error)
	Sandboxes(ctx context.Context, space uuid.UUID) ([]store.Sandbox, error)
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
	// byHand is set for a kind that no resource declares, of which one can always be
	// deleted.
	byHand bool
	// reads and changes are what those do who read and change the kind.
	reads, changes act
	// seen reports whether whoever has the access sees the one, unless it is nil: they
	// do if they read the kind.
	seen func(access store.Access, one T) bool
	// named is the rest of the path of one, "{name}" unless it is set, and nameOf
	// returns the name that a path has there, "name" unless it is set, or why none
	// can have it.
	named  string
	nameOf func(r *http.Request) (string, error)
	// names returns why none can have the name, or nil.
	names func(name string) error
	one   func(from holdings, ctx context.Context, space store.Space, name string) (T, error)
	all   func(from holdings, ctx context.Context, space store.Space) ([]T, error)
	// facts returns when one was updated, and whether a resource declares it.
	facts func(T) (updated time.Time, declared bool)
	// given returns what the request gives for the name in the space: to create
	// one, or to replace had.
	given func(a *api, request S, space store.Space, name string, had *T) (T, error)
	// settle completes what is given with what the store knows, or refuses to change
	// one so, unless it is nil. had is nil to create one, and given to delete it.
	settle func(a *api, ctx context.Context, from holdings, had, given *T) error
	// check returns why no space can have it, if none can, and lacks why it cannot be
	// used as things are, if it cannot, such as that its values cannot be read. The second
	// is nil for a kind that needs nothing.
	check func(rules spaces.Rules, given T) error
	lacks func(a *api, ctx context.Context, space store.Space, given T) error
	put   func(locked store.LockedSpace, ctx context.Context, given T) (T, error)
	drop  func(locked store.LockedSpace, ctx context.Context, space uuid.UUID, name string) error
	// shown returns the ones of the space as responses show them, and listed the
	// response that lists them.
	shown  func(a *api, ctx context.Context, space store.Space, all []T) ([]S, error)
	listed func([]S) any
	// lists lists them in place of the above, unless it is nil.
	lists func(a *api, ctx context.Context, space store.Space, all []T) (any, error)
	// builtins returns the ones that the installation has for every space, by name, unless
	// it is nil. A space's own one takes the place of one of these.
	builtins func(a *api, space store.Space) map[string]S
	// dropped is called after one is deleted, unless it is nil.
	dropped func(a *api, ctx context.Context, had T)
}

// serveHeld registers the requests that read and change what spaces hold of the
// kind.
func serveHeld[T, S any](mux *http.ServeMux, a *api, kind held[T, S]) {
	at := "/v1/spaces/{space}/" + kind.at
	one := at + "/" + cmp.Or(kind.named, "{name}")
	mux.Handle("GET "+at, handler(func(w http.ResponseWriter, r *http.Request) error { return kind.list(a, w, r) }))
	mux.Handle("GET "+one, handler(func(w http.ResponseWriter, r *http.Request) error { return kind.get(a, w, r) }))
	mux.Handle("PUT "+one, handler(func(w http.ResponseWriter, r *http.Request) error { return kind.change(a, w, r) }))
	mux.Handle("DELETE "+one, handler(func(w http.ResponseWriter, r *http.Request) error { return kind.delete(a, w, r) }))
}

// nameIn returns the name of the one that the path names.
func (k held[T, S]) nameIn(r *http.Request) (string, error) {
	if k.nameOf != nil {
		return k.nameOf(r)
	}
	return r.PathValue("name"), nil
}

// find returns the one of the name in the space, or nil if there is none.
func (k held[T, S]) find(ctx context.Context, from holdings, space store.Space, name string) (*T, error) {
	found, err := k.one(from, ctx, space, name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return &found, err
}

// builtin returns the one of the name that the installation has for every space, if it
// has one.
func (k held[T, S]) builtin(a *api, space store.Space, name string) (builtin S, found bool) {
	if k.builtins != nil {
		builtin, found = k.builtins(a, space)[name]
	}
	return builtin, found
}

// list lists the ones of the space, in the order of their names.
func (k held[T, S]) list(a *api, w http.ResponseWriter, r *http.Request) error {
	space, access, err := a.spaceFor(r.Context(), a.store, r.PathValue("space"), k.reads)
	if err != nil {
		return err
	}
	all, err := k.all(a.store, r.Context(), space)
	if err != nil {
		return err
	}
	if k.seen != nil {
		all = slices.DeleteFunc(all, func(one T) bool { return !k.seen(access, one) })
	}
	if k.lists != nil {
		listed, err := k.lists(a, r.Context(), space, all)
		if err != nil {
			return err
		}
		respond(w, http.StatusOK, listed)
		return nil
	}
	shown, err := k.shown(a, r.Context(), space, all)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, k.listed(shown))
	return nil
}

func (k held[T, S]) get(a *api, w http.ResponseWriter, r *http.Request) error {
	space, access, err := a.spaceFor(r.Context(), a.store, r.PathValue("space"), k.reads)
	if err != nil {
		return err
	}
	name, err := k.nameIn(r)
	if err != nil {
		return err
	}
	one, err := k.one(a.store, r.Context(), space, name)
	if err == nil && k.seen != nil && !k.seen(access, one) {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		if builtin, found := k.builtin(a, space, name); found {
			respond(w, http.StatusOK, builtin)
			return nil
		}
	}
	if err != nil {
		return err
	}
	shown, err := k.shown(a, r.Context(), space, []T{one})
	if err != nil {
		return err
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
	case errors.Is(why, sandbox.ErrRegistry):
		return refusal(http.StatusBadRequest, "image_not_allowed", why.Error())
	}
	return invalid(why.Error())
}

// change creates the one that the path names, or replaces it.
func (k held[T, S]) change(a *api, w http.ResponseWriter, r *http.Request) error {
	space, err := a.spaceAs(r, k.changes)
	if err != nil {
		return err
	}
	name, err := k.nameIn(r)
	if err != nil {
		return err
	}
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
		if err := k.refuses(a, space, had); err != nil {
			return given, had, err
		}
		if given, err = k.read(a, request, space, name, had); err == nil && k.settle != nil {
			err = k.settle(a, ctx, from, had, &given)
		}
		return given, had, err
	}
	given, _, err := read(r.Context(), a.store, space)
	if err != nil {
		return err
	}
	// That may take a while to tell, during which nothing waits for the space.
	if k.lacks != nil {
		if err := cannotHold(k.lacks(a, r.Context(), space, given)); err != nil {
			return err
		}
	}
	status := http.StatusOK
	if err := a.changeSpace(r, k.changes, func(ctx context.Context, now store.Space, locked store.LockedSpace) error {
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
	name, err := k.nameIn(r)
	if err != nil {
		return err
	}
	var had T
	if err := a.changeSpace(r, k.changes, func(ctx context.Context, space store.Space, locked store.LockedSpace) error {
		if had, err = k.one(locked, ctx, space, name); err != nil {
			if _, found := k.builtin(a, space, name); found && errors.Is(err, store.ErrNotFound) {
				return errBuiltin
			}
			return err
		}
		if err := k.refuses(a, space, &had); err != nil && !k.byHand {
			return err
		}
		if updated, _ := k.facts(had); ifMatch(r, updated) != nil {
			return errChanged
		}
		if k.settle != nil {
			if err := k.settle(a, ctx, locked, &had, nil); err != nil {
				return err
			}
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
// had is nil: because a resource declares it, or because only resources change the
// kind there.
func (k held[T, S]) refuses(a *api, space store.Space, had *T) error {
	if had != nil {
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
	case k.byHand:
		return refusal(http.StatusConflict, "declared", "the space's "+k.at+" are locked, since spec.editable of its Space does not name "+k.resource)
	}
	return refusal(http.StatusConflict, "declared", fmt.Sprintf("only %s resources change this, since spec.editable of the space's Space does not name the kind", k.resource))
}

// spaceAs returns the space that the path names, if the caller may do that there.
func (a *api) spaceAs(r *http.Request, do act) (store.Space, error) {
	space, _, err := a.spaceFor(r.Context(), a.store, r.PathValue("space"), do)
	return space, err
}

// spaceFor returns the named space and what it gives the caller, if the caller may do
// that there.
func (a *api) spaceFor(ctx context.Context, from holdings, name string, do act) (store.Space, store.Access, error) {
	space, access, err := from.SpaceFor(ctx, name, callerOf(ctx).asMember())
	access = callerOf(ctx).lets(access)
	if err == nil {
		err = a.allow(ctx, access, decision{space: space.ID, do: do})
	}
	if errors.Is(err, store.ErrNotFound) || err == errNotFound {
		err = noSpace(name)
	}
	return space, access, err
}

// changeSpace calls change with the space that the path names, where the caller must
// be let do that, while nothing else changes the space. change must use what it is
// given in place of the store.
func (a *api) changeSpace(r *http.Request, do act, change func(context.Context, store.Space, store.LockedSpace) error) error {
	// Who may not change the space does not wait for it.
	if _, err := a.spaceAs(r, do); err != nil {
		return err
	}
	name := r.PathValue("space")
	return a.store.LockSpace(r.Context(), name, func(ctx context.Context, locked store.LockedSpace) error {
		space, _, err := a.spaceFor(ctx, locked, name, do)
		if err != nil {
			return err
		}
		return change(ctx, space, locked)
	})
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
