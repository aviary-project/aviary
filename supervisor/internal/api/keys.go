package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// keys are the keys of a space, which its owners make. Revoking one stops its turns, ends
// its sessions and deletes their sandboxes.
var keys = held[store.Key, v1.Key]{
	at: "keys", resource: "Key", byHand: true, reads: run, changes: run, names: spaces.CheckHeldName,
	one: func(from holdings, ctx context.Context, space store.Space, name string) (store.Key, error) {
		return from.Key(ctx, space.ID, name)
	},
	all: func(from holdings, ctx context.Context, space store.Space) ([]store.Key, error) {
		return from.Keys(ctx, space.ID)
	},
	facts: func(key store.Key) (time.Time, bool) { return key.UpdatedAt, false },
	given: keyOf, check: spaces.Rules.CheckKey, settle: settleKey,
	put: store.LockedSpace.PutKey, drop: store.LockedSpace.RevokeKey,
	shown: func(_ *api, _ context.Context, space store.Space, all []store.Key) ([]v1.Key, error) {
		return each(all, func(key store.Key) v1.Key { return keyShown(space, key) }), nil
	},
	lists: func(a *api, _ context.Context, space store.Space, all []store.Key) (any, error) {
		return v1.Keys{
			Keys: each(all, func(key store.Key) v1.Key { return keyShown(space, key) }), MaxActiveSessions: a.driver.MaxActiveSessionsPerSender(),
		}, nil
	},
	dropped: func(a *api, ctx context.Context, key store.Key) { a.driver.EmptyKey(ctx, key.ID) },
}

func keyShown(space store.Space, key store.Key) v1.Key {
	key.SpaceName = space.Name
	return key.Shown()
}

// keyOf returns the key that a request gives for the name in the space, with a secret if
// it makes one.
func keyOf(_ *api, request v1.Key, space store.Space, name string, had *store.Key) (store.Key, error) {
	given := store.Key{
		Space: space.ID, Name: name, Role: store.RoleNamed(request.Role), Agents: slices.Compact(slices.Sorted(slices.Values(request.Agents))),
		MaxActiveSessions: request.MaxActiveSessions,
	}
	switch err := sameNames(request.Space, request.Name, space, name); {
	case err != nil:
		return given, err
	case request.Agents != nil && len(request.Agents) == 0:
		return given, invalid("agents names one at least: leave it out for a key that may use all")
	case had == nil:
		secret, err := newSecret(auth.KeyPrefix, request.ExpiresAt)
		given.Secrets = []store.Secret{secret}
		return given, err
	}
	if at, has := request.ExpiresAt, had.Secrets[0].ExpiresAt; at != nil && (has == nil || !at.Equal(*has)) {
		return given, invalid("expires_at does not change: rotate the key for a secret that expires at another time")
	}
	return given, nil
}

// newSecret returns a secret that begins with the prefix and expires at the time, or never
// if there is none.
func newSecret(prefix string, expires *time.Time) (store.Secret, error) {
	if expires != nil && !expires.After(time.Now()) {
		return store.Secret{}, invalid("expires_at is in the past")
	}
	secret := auth.NewSecret(prefix)
	return store.Secret{Hash: auth.HashOf(secret), Text: secret, Begins: auth.Begins(secret), ExpiresAt: expires}, nil
}

// settleKey refuses to narrow a key to an agent that the space does not have, unless it was
// before: one that is deleted since can come back.
func settleKey(_ *api, ctx context.Context, from holdings, had, given *store.Key) error {
	if given == nil || given.Agents == nil {
		return nil
	}
	agents, err := from.Agents(ctx, given.Space)
	if err != nil {
		return err
	}
	for _, name := range given.Agents {
		if !slices.ContainsFunc(agents, func(agent store.Agent) bool { return agent.Name == name }) && (had == nil || !slices.Contains(had.Agents, name)) {
			return invalid("the space has no agent " + name)
		}
	}
	return nil
}

// rotateKey gives the key that the path names another secret, which only the response
// tells, if it is at the version of If-Match.
func (a *api) rotateKey(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.spaceAs(r, run); err != nil {
		return err
	}
	var rotation v1.KeyRotation
	if err := decode(w, r, &rotation); err != nil {
		return err
	}
	secret, err := newSecret(auth.KeyPrefix, rotation.ExpiresAt)
	if err != nil {
		return err
	}
	var shown v1.Key
	if err := a.changeSpace(r, run, func(ctx context.Context, space store.Space, locked store.LockedSpace) error {
		if err := keys.locked(a, space); err != nil {
			return err
		}
		key, err := locked.Key(ctx, space.ID, r.PathValue("name"))
		if err != nil {
			return err
		}
		if ifMatch(r, key.UpdatedAt) != nil {
			return errChanged
		}
		key, err = locked.RotateKey(ctx, space.ID, key.Name, secret, rotation.EndNow)
		shown = keyShown(space, key)
		return err
	}); err != nil {
		return err
	}
	respond(w, http.StatusOK, shown)
	return nil
}

// finds reads which page of the keys or the tokens of everyone an administrator asks for:
// limit after the one that before names, with the text q.
func finds(r *http.Request) (limit int, before uuid.UUID, search string, err error) {
	if !callerOf(r.Context()).admin {
		return 0, uuid.Nil, "", errOnlyAdmins
	}
	if limit, err = queryNumber(r, "limit", defaultListed, maxListed); err != nil {
		return 0, uuid.Nil, "", err
	}
	if before, err = queryID(r, "before", uuid.Max); err != nil {
		return 0, uuid.Nil, "", err
	}
	search = strings.TrimSpace(r.URL.Query().Get("q"))
	if !utf8.ValidString(search) || strings.ContainsRune(search, 0) {
		err = invalid("q must be UTF-8 text without a null character")
	}
	return limit, before, search, err
}

// findKeys lists the keys of every space to administrators, newest first, a page at a time:
// limit keys after the one that before names. q narrows them to those with the text in
// their names, or whose secrets begin with it, such as one that has leaked.
func (a *api) findKeys(w http.ResponseWriter, r *http.Request) error {
	limit, before, search, err := finds(r)
	if err != nil {
		return err
	}
	found, err := a.store.FindKeys(r.Context(), search, before, limit+1)
	if err != nil {
		return err
	}
	more := len(found) > limit
	respond(w, http.StatusOK, v1.Keys{
		Keys: each(found[:min(limit, len(found))], store.Key.Shown), MaxActiveSessions: a.driver.MaxActiveSessionsPerSender(), More: more,
	})
	return nil
}
