package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store"
)

// act is something that members of a space do there.
type act int

const (
	// talk is to see the space and its agents, to talk to them, and everything in one's
	// own sessions but what build is.
	talk act = iota
	// build is to change its agents, sandboxes, model providers, MCP servers and secret
	// stores, to see all but the agents, to read who changed them, to read the sessions of
	// everyone, and to give one's own another size and other MCP servers than their agents
	// have.
	build
	// run is to change its members and its keys, to read all of its audit log, to stop,
	// end and delete the sessions of others, and to answer in those of keys.
	run
)

// needs are the least roles that may do each. Administrators may do everything.
var needs = [...]store.Role{talk: store.RoleUser, build: store.RoleEditor, run: store.RoleOwner}

var (
	errOnlyEditors = refusal(http.StatusForbidden, "forbidden", "only the editors and owners of the space may do this")
	errOnlyOwners  = refusal(http.StatusForbidden, "forbidden", "only the owners of the space may do this")
	// errNotOwner refuses to act in a session to a caller who may only read it, and
	// errNotManaged to stop it.
	errNotOwner   = refusal(http.StatusForbidden, "forbidden", "only the session's owner may do this")
	errNotManaged = refusal(http.StatusForbidden, "forbidden", "only the session's owner and the owners of its space may do this")
	// errNoAnswer refuses an agent the answer to what another asks a person.
	errNoAnswer = refusal(http.StatusForbidden, "forbidden", "only a person may answer what the task asks, not an agent")
)

// signingIn reports whether people sign in with an identity provider.
func (a *api) signingIn() bool {
	return a.callers.People != nil
}

// may refuses what the caller may not do in a space that gives it the access. Without
// a role, the caller is not told that there is such a space.
func (a *api) may(ctx context.Context, access store.Access, do act) error {
	switch {
	case callerOf(ctx).admin, access.Role >= needs[do]:
		return nil
	case access.Role == store.NoRole:
		return errNotFound
	case needs[do] == store.RoleOwner:
		return errOnlyOwners
	}
	return errOnlyEditors
}

// viewerWith returns as whom the caller looks at the sessions of a space that gives it the
// access: whoever builds the agents reads those of everyone, and others their own.
// Whatever the API tells of sessions, it tells as this decides.
//
// An agent sees no more than its own conversation of what its owner does, so that nobody
// who gets a word into the conversation has it read the others.
func viewerWith(ctx context.Context, access store.Access) store.Viewer {
	who := callerOf(ctx)
	if who.session != nil {
		return store.Viewer{Owner: who.principal.ID, Agents: access.Agents, Agent: who.session}
	}
	return store.Viewer{Owner: who.principal.ID, Everyone: who.admin || access.Role >= needs[build], Agents: access.Agents}
}

// decision is what lets a request go on: that the caller may do something in a space,
// and sees the session there, if the request is about one.
type decision struct {
	space   uuid.UUID
	do      act
	session *store.Session
	// gave is set for what goes on telling of the whole space: what the caller saw there
	// at first, which must stay the same.
	gave *store.Access
}

// allows refuses what the caller, to whom the space gives the access, may not do. Of a
// session that the caller does not see, it does not tell that there is one.
func (a *api) allows(ctx context.Context, access store.Access, asked decision) error {
	if asked.session != nil && (a.may(ctx, access, talk) != nil || !viewerWith(ctx, access).Sees(*asked.session)) {
		return errNotFound
	}
	err := a.may(ctx, access, asked.do)
	switch {
	case err != nil:
		return err
	case asked.gave != nil && !asked.gave.Is(access) && !callerOf(ctx).admin:
		return errChanged
	}
	return nil
}

// allow has the request go on if allows does not refuse it, and remembers why.
func (a *api) allow(ctx context.Context, access store.Access, asked decision) error {
	if err := a.allows(ctx, access, asked); err != nil {
		return err
	}
	if of := asked.session; of != nil && !a.owns(ctx, *of) {
		callerOf(ctx).reads.Store(&of.Owner)
	}
	placeOf(ctx).remember(asked)
	return nil
}

// still refuses a request that has gone on for a while if it would be refused by now:
// it decides again all that allow did, for whoever the caller is by then.
func (a *api) still(ctx context.Context) error {
	who, err := a.again(ctx)
	if err != nil {
		return err
	}
	ctx = context.WithValue(ctx, callerKey{}, who)
	for _, asked := range placeOf(ctx).remembered() {
		access, err := a.accessIn(ctx, asked.space)
		if err == nil {
			err = a.allows(ctx, access, asked)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// MayStart returns what tells the driver whether whoever sent a queued turn may still talk to
// its agent: they can have lost that while the turn waited, unless it did only for a moment.
func MayStart(st *store.Store, callers Callers) func(context.Context, store.QueuedTurn) (bool, error) {
	a := &api{store: st, callers: callers}
	return func(ctx context.Context, turn store.QueuedTurn) (bool, error) {
		if time.Since(turn.SentAt) < callers.lookAgain() {
			return true, nil
		}
		err := a.stillTalks(ctx, turn)
		var refused *apiError
		if errors.As(err, &refused) {
			return false, nil
		}
		return err == nil, err
	}
}

// stillTalks refuses the turn if whoever sent it may no longer talk to its agent. How long ago
// they signed in was asked as the message came: some tokens last for longer than agents act
// for a person.
func (a *api) stillTalks(ctx context.Context, turn store.QueuedTurn) error {
	who := &caller{}
	if err := a.asLast(ctx, who, turn.Sender); err != nil {
		return err
	}
	ctx = context.WithValue(ctx, callerKey{}, who)
	access, err := a.accessIn(ctx, turn.Space)
	switch {
	case err != nil:
		return err
	case !access.Uses(turn.Agent):
		return errNotFound
	}
	return a.may(ctx, access, talk)
}

// accessIn returns what the space gives the caller, which is not looked up for an
// administrator, who needs nothing of it.
func (a *api) accessIn(ctx context.Context, space uuid.UUID) (store.Access, error) {
	if callerOf(ctx).admin {
		return store.Access{}, nil
	}
	return a.givenIn(ctx, space)
}

// givenIn returns what the space gives the caller, as far as what they call with lets them
// have it.
func (a *api) givenIn(ctx context.Context, space uuid.UUID) (store.Access, error) {
	who := callerOf(ctx)
	access, err := a.store.AccessIn(ctx, space, who.asMember())
	return who.lets(access), err
}

// spacesTo returns the spaces, in the order of their names, in which the caller may do
// that, and what the spaces give the caller.
func (a *api) spacesTo(ctx context.Context, do act) ([]store.Space, map[uuid.UUID]store.Access, error) {
	who := callerOf(ctx)
	access, err := a.store.AccessOf(ctx, who.asMember())
	if err != nil {
		return nil, nil, err
	}
	all, err := a.store.Spaces(ctx)
	if err != nil {
		return nil, nil, err
	}
	var among []store.Space
	for _, space := range all {
		access[space.ID] = who.lets(access[space.ID])
		if a.may(ctx, access[space.ID], do) == nil {
			among = append(among, space)
		}
	}
	return among, access, nil
}

func (a *api) owns(ctx context.Context, session store.Session) bool {
	return session.Owner == principalOf(ctx).ID
}

// mayManage reports whether the caller, to whom the session's space gives the access, may
// stop, end and delete the session. An agent only does so with those of its owner.
func (a *api) mayManage(ctx context.Context, access store.Access, session store.Session) bool {
	return a.owns(ctx, session) || callerOf(ctx).session == nil && a.may(ctx, access, run) == nil
}

// mayAnswer refuses the answer to what the session asks, unless its owner gives it, or the
// owners of its space in place of a key: whoever has that may have nowhere to answer. An
// agent answers nothing.
func (a *api) mayAnswer(ctx context.Context, access store.Access, session store.Session) error {
	switch {
	case callerOf(ctx).session != nil:
		return errNoAnswer
	case a.owns(ctx, session):
		return nil
	case a.may(ctx, access, run) != nil:
		return errNotOwner
	}
	owners, err := a.store.Principals(ctx, session.Owner)
	if err == nil && owners[session.Owner].Kind != v1.KindKey {
		err = errNotOwner
	}
	return err
}
