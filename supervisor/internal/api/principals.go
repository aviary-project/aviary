package api

import (
	"cmp"
	"context"
	"sync"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/store"
)

// maxKnown is how many people a Supervisor remembers at once.
const maxKnown = 10_000

// known remembers the principals of the people who called, so that only the
// first request of each asks the store, and one whose token has another name.
type known struct {
	mu     sync.Mutex
	people map[store.Identity]knownPerson
}

type knownPerson struct {
	store.Principal
	// token tells when the token with the name was issued.
	token auth.Caller
}

// personOf returns the principal of the person whose token it is. Its name is
// the one that the token has, or else the person's ID at the identity provider.
func (a *api) personOf(ctx context.Context, token auth.Caller) (store.Principal, error) {
	who := store.Identity{Issuer: token.Issuer, Subject: token.Subject}
	name := token.Subject
	if a.callers.NameClaim != "" {
		name = cmp.Or(token.Name(a.callers.NameClaim), name)
	}
	a.known.mu.Lock()
	last, found := a.known.people[who]
	a.known.mu.Unlock()
	// Each window of a person has a token of its own, which can be older.
	if found && (last.Name == name || token.IssuedBefore(last.token)) {
		return last.Principal, nil
	}
	// Whose share the question takes is not known yet.
	person, err := a.store.Person(store.ByPrincipal(ctx, uuid.Nil, time.Now), who, name)
	if err != nil {
		return store.Principal{}, err
	}
	a.known.mu.Lock()
	defer a.known.mu.Unlock()
	if a.known.people == nil || len(a.known.people) >= maxKnown {
		a.known.people = map[store.Identity]knownPerson{}
	}
	a.known.people[who] = knownPerson{person, auth.Caller{Issued: token.Issued}}
	return person, nil
}

// principalOf returns who sends the request, or for whom an agent does.
func principalOf(ctx context.Context) store.Principal {
	return callerOf(ctx).principal
}

// shareOf returns whose share the request counts toward, or uuid.Nil if there is
// no one to share with.
func shareOf(ctx context.Context) uuid.UUID {
	if id := principalOf(ctx).ID; store.Limited(id) {
		return id
	}
	return uuid.Nil
}

// principalsShown returns the principals with the IDs as responses show them, by
// ID. uuid.Nil has none.
func (a *api) principalsShown(ctx context.Context, ids ...uuid.UUID) (map[uuid.UUID]*v1.Principal, error) {
	principals, err := a.store.Principals(ctx, ids...)
	if err != nil {
		return nil, err
	}
	shown := make(map[uuid.UUID]*v1.Principal, len(principals))
	for id, principal := range principals {
		shown[id] = principal.Shown()
	}
	return shown, nil
}

// cancellerOf returns who cancelled the turn, or uuid.Nil unless it ended
// cancelled at someone's request.
func cancellerOf(turn store.Turn) uuid.UUID {
	if turn.State != store.TurnCancelled {
		return uuid.Nil
	}
	return turn.CancelledBy
}
