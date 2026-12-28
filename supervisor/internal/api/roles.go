package api

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"aviary/supervisor/internal/store"
)

// act is something that members of a space do there.
type act int

const (
	// talk is to see the space and what it holds, to talk to its agents, and
	// everything in one's own sessions.
	talk act = iota
	// readSessions is to read the sessions of everyone.
	readSessions
	// build is to change its agents, model providers, MCP servers and secret stores,
	// and to read who changed them.
	build
	// run is to change its members, and to read all of its audit log.
	run
)

// needs are the least roles that may do each. Administrators may do everything.
var needs = [...]store.Role{talk: store.RoleUser, readSessions: store.RoleUser, build: store.RoleEditor, run: store.RoleOwner}

var (
	errOnlyEditors = refusal(http.StatusForbidden, "forbidden", "only the editors and owners of the space may do this")
	errOnlyOwners  = refusal(http.StatusForbidden, "forbidden", "only the owners of the space may do this")
)

// signingIn reports whether people sign in with an identity provider.
func (a *api) signingIn() bool {
	return a.callers.People != nil
}

// may refuses what the caller may not do in a space where it has the role. Without
// a role, the caller is not told that there is such a space.
func (a *api) may(ctx context.Context, has store.Role, do act) error {
	switch {
	case callerOf(ctx).admin, has >= needs[do]:
		return nil
	case has == store.NoRole:
		return errNotFound
	case needs[do] == store.RoleOwner:
		return errOnlyOwners
	}
	return errOnlyEditors
}

// mayIn refuses what the caller may not do in the space.
func (a *api) mayIn(ctx context.Context, space uuid.UUID, do act) error {
	if callerOf(ctx).admin {
		return nil
	}
	role, err := a.store.RoleIn(ctx, space, callerOf(ctx).asMember())
	if err != nil {
		return err
	}
	return a.may(ctx, role, do)
}

// spacesTo returns the spaces, in the order of their names, in which the caller may
// do that, with the caller's roles in them.
func (a *api) spacesTo(ctx context.Context, do act) ([]store.Space, map[uuid.UUID]store.Role, error) {
	roles, err := a.store.RolesOf(ctx, callerOf(ctx).asMember())
	if err != nil {
		return nil, nil, err
	}
	all, err := a.store.Spaces(ctx)
	if err != nil {
		return nil, nil, err
	}
	var among []store.Space
	for _, space := range all {
		if a.may(ctx, roles[space.ID], do) == nil {
			among = append(among, space)
		}
	}
	return among, roles, nil
}

func (a *api) owns(ctx context.Context, session store.Session) bool {
	return session.Owner == principalOf(ctx).ID
}

// An agent calling on behalf of an administrator cannot stop other owners' work.
func (a *api) mayManage(ctx context.Context, session store.Session) bool {
	who := callerOf(ctx)
	return a.owns(ctx, session) || (who.admin && who.session == nil)
}
