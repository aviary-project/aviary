package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// Spaces says how the installation's spaces are made, and what they can hold.
type Spaces struct {
	// Registry creates and deletes spaces for administrators, if Editable is
	// set.
	Registry *spaces.Registry
	Editable bool
	Rules    spaces.Rules
}

var (
	errOnlyDeclared = refusal(http.StatusConflict, "declared", "only Space resources make and delete this installation's spaces")
	errDeclared     = refusal(http.StatusConflict, "declared", "a Space resource declares the space: delete that instead")
)

// editable returns the kinds of what the space holds that can be changed by hand,
// as the API lists them: all, unless its Space or the installation has only
// resources change some.
func (s Spaces) editable(space store.Space) []string {
	if space.Declared && space.Editable != nil {
		return space.Editable
	}
	kinds := []string{}
	if space.Declared || s.Editable {
		for _, kind := range spaces.Kinds() {
			kinds = append(kinds, kind.Listed)
		}
	}
	return kinds
}

// noSpace refuses a request that names a space which does not exist, or in
// which the caller has no role.
func noSpace(name string) error {
	return refusal(http.StatusNotFound, "not_found", fmt.Sprintf("no space named %q that you may use", name))
}

// listSpaces lists the spaces that the caller sees: those in which it has a
// role, or every space for administrators.
func (a *api) listSpaces(w http.ResponseWriter, r *http.Request) error {
	spaces, access, err := a.spacesTo(r.Context(), talk)
	if err != nil {
		return err
	}
	shown, err := a.spacesShown(r.Context(), access, spaces...)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, v1.Spaces{Spaces: shown, Editable: a.mayMakeSpaces(r.Context()) == nil})
	return nil
}

// spacesShown returns the spaces as responses show them to a caller to whom they give
// the access.
func (a *api) spacesShown(ctx context.Context, access map[uuid.UUID]store.Access, spaces ...store.Space) ([]v1.Space, error) {
	var owners map[uuid.UUID][]store.Member
	if a.signingIn() {
		var err error
		if owners, err = a.store.Owners(ctx, each(spaces, func(space store.Space) uuid.UUID { return space.ID })...); err != nil {
			return nil, err
		}
	}
	return each(spaces, func(space store.Space) v1.Space {
		return v1.Space{
			Name: space.Name, CreatedAt: space.CreatedAt, Declared: space.Declared, Editable: a.spaces.editable(space), Role: access[space.ID].Role.String(),
			Owners: each(owners[space.ID], func(owner store.Member) v1.Who { return whoIs(owner.Name, owner.Person) }),
		}
	}), nil
}

// mayMakeSpaces refuses to create or delete a space by hand for a caller that
// does not administer the installation, and in one whose spaces are only
// declared.
func (a *api) mayMakeSpaces(ctx context.Context) error {
	switch {
	case !callerOf(ctx).admin:
		return errOnlyAdmins
	case !a.spaces.Editable:
		return errOnlyDeclared
	}
	return nil
}

// createSpace creates the space that the path names, or returns the one that
// there is, which a request with If-None-Match: * refuses.
func (a *api) createSpace(w http.ResponseWriter, r *http.Request) error {
	if err := a.mayMakeSpaces(r.Context()); err != nil {
		return err
	}
	space, created, err := a.spaces.Registry.Create(r.Context(), r.PathValue("space"))
	switch {
	case errors.Is(err, spaces.ErrName):
		return invalid(err.Error())
	case err != nil:
		return err
	case !created && r.Header.Get("If-None-Match") == "*":
		return errExists
	}
	access, err := a.givenIn(r.Context(), space.ID)
	if err != nil {
		return err
	}
	shown, err := a.spacesShown(r.Context(), map[uuid.UUID]store.Access{space.ID: access}, space)
	if err != nil {
		return err
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	respond(w, status, shown[0])
	return nil
}

// deleteSpace deletes the space, which no Space declares, with all that is in
// it.
func (a *api) deleteSpace(w http.ResponseWriter, r *http.Request) error {
	if err := a.mayMakeSpaces(r.Context()); err != nil {
		return err
	}
	err := a.spaces.Registry.Delete(r.Context(), r.PathValue("space"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return noSpace(r.PathValue("space"))
	case errors.Is(err, spaces.ErrDeclared):
		return errDeclared
	case err != nil:
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// spaceEvents streams what changes in the space, as server-sent events, each
// as it is now: the space as the caller sees it, its agents, its providers, MCP
// servers and sandboxes to those who may read them, the sessions of its agents
// that the caller sees, and what of them is deleted. The stream tells only what changes
// after it opens, so a client reads what it shows after the stream opens, and
// again whenever it opens another. The stream ends when the space is deleted or
// gives the caller another access, when its life is over, when the client falls
// behind or changes may have been missed, and when the Supervisor stops.
func (a *api) spaceEvents(w http.ResponseWriter, r *http.Request) error {
	space, access, err := a.spaceFor(r.Context(), a.store, r.PathValue("space"), talk)
	if err == nil {
		gave := access
		if callerOf(r.Context()).admin {
			// They see what its owners do, whatever it gives them.
			gave = store.Access{Role: store.RoleOwner}
		}
		err = a.allow(r.Context(), access, decision{space: space.ID, do: talk, gave: &gave})
	}
	if err != nil {
		return err
	}
	ctx, stop := a.untilStopping(r.Context())
	defer stop()
	// The watch begins before the response, once the store listens for
	// changes, so that it has every change after what the client reads next.
	watch := a.watching.addSpace(space.ID, viewerWith(ctx, access), a.may(ctx, access, build) == nil)
	defer a.watching.remove(watch)
	if err := a.watching.untilListening(ctx); err != nil {
		return err
	}
	if err := a.stayOpen(ctx); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	ends := time.NewTimer(lifeOfAStream())
	defer ends.Stop()
	idle := time.NewTicker(keepalive)
	defer idle.Stop()
	// The status is sent, so errors only end the stream.
	for {
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case event, open := <-watch.events:
			if !open {
				return nil
			}
			if event.space != nil {
				now, err := a.givenIn(ctx, space.ID)
				if err != nil || a.may(ctx, now, talk) != nil {
					return nil
				}
				shown := *event.space
				shown.Role = now.Role.String()
				if event.data, err = json.Marshal(shown); err != nil {
					return nil
				}
				// What the client has read so far can be too much, or too little.
				event.last = !now.Is(access)
			}
			if writeEvent(w, "", event) != nil || event.last {
				return nil
			}
			idle.Reset(keepalive)
		case <-idle.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return nil
			}
		case <-ends.C:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}
