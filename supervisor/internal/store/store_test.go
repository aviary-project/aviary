package store_test

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

var ctx = context.Background()

// supervisor is the Store of one Supervisor, with what the tests arrange in
// its database.
type supervisor struct {
	*store.Store
	t        *testing.T
	database string
	writer   uuid.UUID
	// space is the space of what the tests put, unless they say otherwise. It
	// has the model provider "models".
	space uuid.UUID
}

// open returns a Supervisor on a database of the test's own.
func open(t *testing.T) supervisor {
	t.Helper()
	database := storetest.New(t)
	st := storetest.Open(t, database)
	s := supervisor{Store: st, t: t, database: database, writer: uuid.New(), space: storetest.Space(t, st, "default").ID}
	s.provider("models")
	return s
}

// another returns one more Supervisor on the same database.
func (s supervisor) another() supervisor {
	s.t.Helper()
	s.Store, s.writer = storetest.Open(s.t, s.database), uuid.New()
	return s
}

// supervisors returns count Supervisors on the same database.
func (s supervisor) supervisors(count int) []supervisor {
	s.t.Helper()
	all := make([]supervisor, count)
	for i := range all {
		all[i] = s.another()
	}
	return all
}

// person returns the ID of the person of the name.
func (s supervisor) person(name string) uuid.UUID {
	s.t.Helper()
	return storetest.Person(s.t, s.Store, name).ID
}

// provider puts a model provider of the name.
func (s supervisor) provider(name string) store.Provider {
	s.t.Helper()
	return storetest.Put(s.t, s.Store, store.LockedSpace.PutProvider, store.Provider{Space: s.space, Name: name, URL: "https://" + name + ".example.com/v1"})
}

// agentOf returns a new agent in the sandbox.
func (s supervisor) agentOf(sandbox string) store.Agent {
	s.t.Helper()
	return storetest.Put(s.t, s.Store, store.LockedSpace.PutAgent, store.Agent{
		Space: s.space, Name: "agent-" + strings.ToLower(rand.Text()), Sandbox: sandbox, Provider: "models", Model: "a-model",
	})
}

// elsewhere has another space define sandboxes of the names, which agents of the tests' space
// do not get.
func elsewhere(t *testing.T, st *store.Store, names ...string) {
	t.Helper()
	another := storetest.Space(t, st, "another")
	for _, name := range names {
		storetest.Put(t, st, store.LockedSpace.PutSandbox, store.Sandbox{Space: another.ID, Definition: store.Definition{
			Name: name, Image: "another@sha256:0123", Size: store.Size{CPU: 1, Memory: 1},
		}})
	}
}

// begin returns a new session of a new agent in the sandbox, with its first
// turn, which is queued.
func (s supervisor) begin(sandbox string) (uuid.UUID, store.Turn) {
	s.t.Helper()
	session, turn, _, err := s.CreateSession(ctx, s.agentOf(sandbox).ID, uuid.New(), nil, 0, nil, store.Admin.ID)
	if err != nil {
		s.t.Fatal(err)
	}
	return session.ID, turn
}

// session returns a new session without an unfinished turn: its first turn
// was cancelled in the queue.
func (s supervisor) session() uuid.UUID {
	s.t.Helper()
	return s.sessionOf(s.agentOf("opencode").ID)
}

func (s supervisor) sessionOf(agent uuid.UUID) uuid.UUID {
	s.t.Helper()
	return s.ownedSession(agent, store.Admin.ID)
}

func (s supervisor) sessionAs(owner uuid.UUID) uuid.UUID {
	s.t.Helper()
	return s.ownedSession(s.agentOf("opencode").ID, owner)
}

func (s supervisor) ownedSession(agent uuid.UUID, owner uuid.UUID) uuid.UUID {
	s.t.Helper()
	session, turn, _, err := s.CreateSession(ctx, agent, uuid.New(), nil, 0, nil, owner)
	if err != nil {
		s.t.Fatal(err)
	}
	if _, _, err := s.CancelTurn(ctx, turn.ID, uuid.Nil); err != nil {
		s.t.Fatal(err)
	}
	return session.ID
}

// queue queues the session's next turn.
func (s supervisor) queue(session uuid.UUID) store.Turn {
	s.t.Helper()
	current, err := s.Session(ctx, session)
	if err != nil {
		s.t.Fatal(err)
	}
	turn, _, err := s.CreateTurn(ctx, uuid.New(), session, nil, current.Owner, 0)
	if err != nil {
		s.t.Fatal(err)
	}
	return turn
}

func (s supervisor) dispatch() store.QueuedTurn {
	s.t.Helper()
	return storetest.Dispatch(s.t, s.Store)
}

func (s supervisor) grant(id uuid.UUID) store.Grant {
	s.t.Helper()
	turn, err := s.FollowTurn(ctx, id)
	if err != nil {
		s.t.Fatal(err)
	}
	if turn.Sandbox == "" {
		s.sandbox(turn.SessionID, "session-"+turn.SessionID.String(), store.SandboxAwake)
		turn, err = s.FollowTurn(ctx, id)
		if err != nil {
			s.t.Fatal(err)
		}
	}
	return store.Grant{SessionID: turn.SessionID, Sandbox: turn.Sandbox, SandboxUID: turn.SandboxUID, ExecutionID: uuid.New()}
}

// setUp prepares the session of the dispatched turn for a harness that has the
// setup, with the agent's model provider in it.
func (s supervisor) setUp(id uuid.UUID, sandboxUID, setup string) (ready, fresh bool) {
	s.t.Helper()
	turn, err := s.FollowTurn(ctx, id)
	if err != nil {
		s.t.Fatal(err)
	}
	agent, err := s.Agent(ctx, turn.AgentID)
	if err != nil {
		s.t.Fatal(err)
	}
	if ready, fresh, err = s.PrepareSession(ctx, id, s.writer, sandboxUID, agent.Provider, []byte(setup)); err != nil {
		s.t.Fatal(err)
	}
	return ready, fresh
}

// authorize claims the dispatched turn and commits the decision to start it.
func (s supervisor) authorize(id uuid.UUID) {
	s.t.Helper()
	from, grant := s.claim(id, s.writer), s.grant(id)
	if ready, _ := s.setUp(id, grant.SandboxUID, "same"); !ready {
		s.t.Fatal("the session is not ready for the turn")
	}
	if _, err := s.GrantTurn(ctx, s.writer, from, grant, time.Minute); err != nil {
		s.t.Fatal(err)
	}
}

func (s supervisor) running(session uuid.UUID) store.FollowedTurn {
	s.t.Helper()
	s.queue(session)
	id := s.dispatch().TurnID
	s.authorize(id)
	followed, err := s.FollowTurn(ctx, id)
	if err != nil {
		s.t.Fatal(err)
	}
	return followed
}

func (s supervisor) turn(id uuid.UUID) store.Turn {
	s.t.Helper()
	turn, err := s.Turn(ctx, id)
	if err != nil {
		s.t.Fatal(err)
	}
	return turn
}

// end ends the turn, which has not ended.
func (s supervisor) end(id uuid.UUID, outcome store.Outcome) store.Turn {
	s.t.Helper()
	return s.finishRecord(id, s.writer, outcome)
}

// sandbox gives the session a sandbox in the state.
func (s supervisor) sandbox(session uuid.UUID, name, state string) {
	s.t.Helper()
	uid := uuid.NewString()
	if set, err := s.SetSandbox(ctx, session, name, uid, store.MadeOf{Name: "opencode"}); err != nil || !set {
		s.t.Fatalf("SetSandbox = %t, %v", set, err)
	}
	if err := s.SetSandboxState(ctx, session, uid, 1, state, ""); err != nil {
		s.t.Fatal(err)
	}
}

// HasWorkerRoom reports whether the sender's work leaves one of the places
// to the session, which can also hold one of them already.
func (s supervisor) HasWorkerRoom(ctx context.Context, sender uuid.UUID, session uuid.UUID, places int) (bool, error) {
	holders, err := s.PlaceHolders(ctx, sender)
	return len(holders) < places || slices.ContainsFunc(holders, func(h store.PlaceHolder) bool { return h.ID == session }), err
}

// atOnce makes the calls at the same time and waits for them.
func atOnce(times int, call func(i int)) {
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	for i := range times {
		ready.Add(1)
		done.Add(1)
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			call(i)
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()
}
