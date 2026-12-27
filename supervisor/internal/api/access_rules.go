package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

var errEditorsAccess = refusal(http.StatusForbidden, "forbidden", "only administrators decide who is an editor")

// accessRuleShown returns the access rule of the space as a response shows it.
func accessRuleShown(rule store.AccessRule, space store.Space) v1.AccessRule {
	return v1.AccessRule{
		Name: rule.Name, Role: rule.Role, Claim: rule.Claim, Values: rule.Values, Declared: rule.Declared && space.Declared,
		CreatedAt: rule.CreatedAt, UpdatedAt: rule.UpdatedAt,
	}
}

// accessRuleNamed returns the access rule of the name in the space, or nil if
// there is none.
func accessRuleNamed(space store.Space, name string) *store.AccessRule {
	i := slices.IndexFunc(space.Access, func(rule store.AccessRule) bool { return rule.Name == name })
	if i < 0 {
		return nil
	}
	return &space.Access[i]
}

// listAccessRules lists the access rules of the space, in the order of their
// names. Only its editors read them, since they can name people.
func (a *api) listAccessRules(w http.ResponseWriter, r *http.Request) error {
	space, err := a.spaceAs(r, editorRole)
	if err != nil {
		return err
	}
	listed := v1.AccessRules{AccessRules: make([]v1.AccessRule, len(space.Access))}
	for i, rule := range space.Access {
		listed.AccessRules[i] = accessRuleShown(rule, space)
	}
	respond(w, http.StatusOK, listed)
	return nil
}

func (a *api) getAccessRule(w http.ResponseWriter, r *http.Request) error {
	space, err := a.spaceAs(r, editorRole)
	if err != nil {
		return err
	}
	rule := accessRuleNamed(space, r.PathValue("name"))
	if rule == nil {
		return errNotFound
	}
	w.Header().Set("ETag", v1.ETag(rule.UpdatedAt))
	respond(w, http.StatusOK, accessRuleShown(*rule, space))
	return nil
}

// putAccessRule creates the access rule that the path names, or replaces it.
// The space's editors decide who its members are, and only administrators who
// its editors are.
func (a *api) putAccessRule(w http.ResponseWriter, r *http.Request) error {
	var request v1.AccessRule
	if err := decode(w, r, &request); err != nil {
		return err
	}
	name := r.PathValue("name")
	if request.Name != "" && request.Name != name {
		return invalid("name cannot change: it is the one in the path")
	}
	rule := store.AccessRule{Name: name, Role: request.Role, Claim: request.Claim, Values: request.Values}
	if err := spaces.CheckAccessRule(rule); err != nil {
		return invalid(err.Error())
	}
	status := http.StatusCreated
	var shown v1.AccessRule
	if err := a.changeSpace(r, func(ctx context.Context, space store.Space, locked store.LockedSpace) error {
		had := accessRuleNamed(space, name)
		if had != nil {
			status = http.StatusOK
		}
		if err := a.mayChangeAccess(ctx, space, had, &rule); err != nil {
			return err
		}
		if err := mayReplace(r, had != nil, updatedAt(had)); err != nil {
			return err
		}
		put, err := locked.PutAccessRule(ctx, space.ID, rule)
		shown = accessRuleShown(put, space)
		return err
	}); err != nil {
		return err
	}
	respond(w, status, shown)
	return nil
}

func (a *api) deleteAccessRule(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	if err := a.changeSpace(r, func(ctx context.Context, space store.Space, locked store.LockedSpace) error {
		had := accessRuleNamed(space, name)
		if had == nil {
			return errNotFound
		}
		if err := a.mayChangeAccess(ctx, space, had, nil); err != nil {
			return err
		}
		return locked.DeleteAccessRule(ctx, space.ID, name)
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// updatedAt returns when the rule was updated last, or the zero time for none.
func updatedAt(rule *store.AccessRule) time.Time {
	if rule == nil {
		return time.Time{}
	}
	return rule.UpdatedAt
}

// mayChangeAccess refuses to change an access rule of the space from one to the
// other, of which one can be nil, for a caller that may not, or because an
// AccessRule declares the first.
func (a *api) mayChangeAccess(ctx context.Context, space store.Space, from, to *store.AccessRule) error {
	for _, rule := range []*store.AccessRule{from, to} {
		if rule != nil && rule.Role == store.RoleEditor && !a.allSpaces(ctx) {
			return errEditorsAccess
		}
	}
	if from != nil && from.Declared && space.Declared {
		return errDeclaredThere
	}
	return nil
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

// mayReplace refuses a PUT request whose If-None-Match: * is for no resource of
// the name, if there is one, or whose If-Match is for another version than the
// one that was updated then.
func mayReplace(r *http.Request, exists bool, updated time.Time) error {
	if exists && r.Header.Get("If-None-Match") == "*" {
		return errExists
	}
	if !exists && len(r.Header.Values("If-Match")) > 0 {
		return errChanged
	}
	_, err := ifMatch(r, updated)
	return err
}
