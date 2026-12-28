package api

import (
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

// known remembers the principals of the people who called, so that the store is asked
// only about a token that is newer than those before it.
type known struct {
	mu     sync.Mutex
	people map[store.Identity]knownPerson
}

type knownPerson struct {
	store.Principal
	// latest is when the latest token of the person was issued, as personOf tells it.
	latest time.Time
}

// personOf returns the principal of the person whose token it is, with the name that
// the person's latest token has.
func (a *api) personOf(ctx context.Context, token auth.Caller) (store.Principal, error) {
	who := store.Identity{Issuer: token.Issuer, Subject: token.Subject}
	issued := token.Issued
	if issued.IsZero() {
		// Of the tokens of a provider that does not tell, the later one ends later.
		issued = token.Expiry
	}
	a.known.mu.Lock()
	last, found := a.known.people[who]
	a.known.mu.Unlock()
	// Each window of a person has a token of its own, which can be older.
	if found && !issued.After(last.latest) {
		return last.Principal, nil
	}
	// Whose share the question takes is not known yet.
	person, err := a.store.Person(store.ByPrincipal(ctx, uuid.Nil, time.Now), store.SignIn{
		Identity: who, Username: token.Username, Name: token.Name, Groups: token.Groups, Issued: issued,
		Member: v1.Users + token.User(), Replaces: token.Replaces(),
	})
	if err != nil {
		return store.Principal{}, err
	}
	a.known.mu.Lock()
	defer a.known.mu.Unlock()
	if a.known.people == nil || len(a.known.people) >= maxKnown {
		a.known.people = map[store.Identity]knownPerson{}
	}
	if !a.known.people[who].latest.After(issued) {
		a.known.people[who] = knownPerson{person, issued}
	}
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
