package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
	"aviary/supervisor/internal/turnrecord"
)

func TestSessionOwnerAtAdmission(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent := st.agentOf("opencode")
	owner, other := st.person("ada"), store.Principal{ID: st.person("bob")}
	session, root, _, err := st.CreateSession(ctx, agent.ID, uuid.New(), nil, 0, nil, owner)
	if err != nil {
		t.Fatal(err)
	}
	st.dispatch()
	st.authorize(root.ID)
	for _, in := range []store.Submission{
		{SessionID: session.ID, Sender: other},
		{SessionID: session.ID},
		{AgentID: agent.ID, Sender: other, ParentSession: &session, Delegation: root.Delegate()},
		{AgentID: agent.ID, Sender: other, Delegation: root.Delegate()},
	} {
		want := store.ErrNotOwner
		if in.Delegation.Parent != uuid.Nil && in.ParentSession == nil {
			want = store.ErrDelegation
		}
		if _, _, _, err := st.Submit(ctx, uuid.New(), in, store.Limits{Queued: 10}); !errors.Is(err, want) {
			t.Errorf("submission %+v: %v, want %v", in, err, want)
		}
	}
	if got, err := st.Session(ctx, session.ID); err != nil || !got.ActiveAt.Equal(session.ActiveAt) {
		t.Errorf("activity after refusal: %v, %v", got.ActiveAt, err)
	}
	if got := rows(t, st.database, "select (select count(*) from sessions), (select count(*) from turns), (select count(*) from storage_accounts)"); !slices.Equal(got, []string{"1 1 1"}) {
		t.Errorf("sessions, turns and charges: %v", got)
	}
}

func TestCreateTurn(t *testing.T) {
	t.Parallel()
	st := open(t)
	bob := st.person("bob")
	opened, first, _, err := st.CreateSession(ctx, st.agentOf("opencode").ID, uuid.New(), nil, 0, nil, bob)
	if err != nil {
		t.Fatal(err)
	}
	session, id := opened.ID, uuid.New()
	// The session's first turn has not ended.
	second, queued, err := st.CreateTurn(ctx, id, session, nil, bob, 0)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != id || second.Seq != first.Seq+1 || second.State != store.TurnQueued || second.EndedAt != nil || second.Sender != bob || queued != 2 {
		t.Errorf("second turn = %+v, queued = %d", second, queued)
	}
	if kept := st.turn(id); kept.ID != id || kept.SessionID != session || kept.Sender != bob {
		t.Errorf("Turn = %+v", kept)
	}
	if _, _, err := st.CreateTurn(ctx, uuid.New(), uuid.New(), nil, store.Admin.ID, 0); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("CreateTurn in no session: %v, want ErrNotFound", err)
	}
	if _, err := st.Turn(ctx, uuid.New()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Turn of none: %v, want ErrNotFound", err)
	}
}

// A request can hand out any number of turns, 64 at a time. Those that have
// not ended count even once the root and its session are gone.
func TestDelegatedAtOnce(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent := st.agentOf("opencode")
	root := st.running(st.sessionOf(agent.ID))
	by := root.Delegate()
	begin := func(st supervisor) (store.Turn, error) {
		_, turn, _, err := st.Submit(ctx, uuid.New(), store.Submission{AgentID: agent.ID, Sender: store.Admin, Delegation: by}, store.Limits{})
		return turn, err
	}
	begun := func() store.Turn {
		t.Helper()
		turn, err := begin(st)
		if err != nil {
			t.Fatal(err)
		}
		return turn
	}
	cancel := func(turn store.Turn) {
		t.Helper()
		if _, changed, err := st.CancelTurn(ctx, turn.ID, uuid.Nil); err != nil || !changed {
			t.Fatal(changed, err)
		}
	}
	for range 8 {
		cancel(begun())
	}
	child := begun()
	st.dispatch()
	st.authorize(child.ID)
	for range 58 {
		begun()
	}
	// Neither Supervisor limits the queue, and each opens another session.
	writers := st.supervisors(12)
	won := make(chan store.Turn, len(writers))
	atOnce(len(writers), func(i int) {
		turn, err := begin(writers[i])
		if err == nil {
			won <- turn
		} else if !errors.Is(err, store.ErrDelegated) {
			t.Error(err)
		}
	})
	if len(won) != 5 {
		t.Fatalf("began %d more, want 5", len(won))
	}
	cancel(<-won)
	begun()

	st.finishRecord(root.ID, st.writer, store.Outcome{StopReason: "end_turn"})
	if _, err := begin(st); !errors.Is(err, store.ErrDelegation) {
		t.Fatal("stale caller", err)
	}
	if _, err := st.EndSession(ctx, root.SessionID, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSession(ctx, root.SessionID); err != nil {
		t.Fatal(err)
	}
	by = child.Delegate()
	if _, err := begin(st); !errors.Is(err, store.ErrDelegated) {
		t.Fatal("the root took the count with it", err)
	}
	cancel(<-won)
	begun()
}

// Two agents that hand the same request back and forth, each ending its turn
// first, are stopped after 64 calls in a row.
func TestDelegationDepth(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent := st.agentOf("opencode")
	caller, called := st.sessionOf(agent.ID), st.sessionOf(agent.ID)
	turn := st.running(caller).Turn
	root := turn.ID
	call := func() (store.Turn, error) {
		_, next, _, err := st.Submit(ctx, uuid.New(), store.Submission{SessionID: called, Sender: store.Admin, Delegation: turn.Delegate()}, store.Limits{})
		return next, err
	}
	pass := func(depth string) {
		t.Helper()
		// Several calls by one turn are all as deep.
		for range 2 {
			next, err := call()
			if err != nil {
				t.Fatal(depth, err)
			}
			if got := rows(t, st.database, "select depth from turns where id = '"+next.ID.String()+"'"); got[0] != depth || next.Delegation.Root != root {
				t.Fatalf("depth %s of root %s, want %s of %s", got, next.Delegation.Root, depth, root)
			}
			if _, _, err := st.CancelTurn(ctx, next.ID, uuid.Nil); err != nil {
				t.Fatal(err)
			}
		}
		next, err := call()
		if err != nil {
			t.Fatal(err)
		}
		st.finishRecord(turn.ID, st.writer, store.Outcome{StopReason: "end_turn"})
		st.dispatch()
		st.authorize(next.ID)
		turn, caller, called = next, called, caller
	}
	pass("1")
	pass("2")
	storetest.Exec(t, st.database, "update turns set depth = 63 where id = $1", turn.ID)
	pass("64")
	if _, err := call(); !errors.Is(err, store.ErrDelegationDepth) {
		t.Fatal("no end to the calls", err)
	}
}

// roomFor has the workers hold so many sandboxes, whatever their size.
func roomFor(sandboxes int) func(store.Occupant, []store.Occupant) bool {
	return func(_ store.Occupant, others []store.Occupant) bool { return len(others) < sandboxes }
}

// A call that waits is refused only if nothing would be left to free a place.
func TestDelegationThatWaits(t *testing.T) {
	t.Parallel()
	delegate := func(st supervisor, turn store.FollowedTurn, waits bool, limits store.Limits) (store.Turn, error) {
		in := store.Submission{AgentID: turn.AgentID, Sender: store.Principal{ID: turn.Sender}, Delegation: turn.Delegate()}
		if waits {
			in.Waiter = turn.SessionID
		}
		_, begun, _, err := st.Submit(ctx, uuid.New(), in, limits)
		return begun, err
	}
	// beside has two turns run, and the first begin a task in the queue.
	beside := func(st supervisor, other, caller uuid.UUID, limits store.Limits) (store.FollowedTurn, store.FollowedTurn, store.Turn) {
		first, second := st.running(other), st.running(caller)
		task, err := delegate(st, first, limits.Room != nil, limits)
		if err != nil {
			st.t.Fatal(err)
		}
		return second, first, task
	}
	for _, c := range []struct {
		name   string
		limits store.Limits
		// arrange returns who asks whether it may wait.
		arrange func(supervisor) store.FollowedTurn
		refused bool
	}{
		{"alone", store.Limits{Room: roomFor(2), PlacesPerSender: 2}, func(st supervisor) store.FollowedTurn {
			return st.running(st.sessionAs(st.person("alice")))
		}, false},
		{"one place of its own", store.Limits{Room: roomFor(2), PlacesPerSender: 1}, func(st supervisor) store.FollowedTurn {
			return st.running(st.sessionAs(st.person("alice")))
		}, true},
		{"one place in all", store.Limits{Room: roomFor(1)}, func(st supervisor) store.FollowedTurn {
			return st.running(st.sessionAs(st.person("alice")))
		}, true},
		{"one place for everyone", store.Limits{Room: roomFor(2), Places: 1}, func(st supervisor) store.FollowedTurn {
			return st.running(st.session())
		}, true},
		{"beside someone's turn that ends", store.Limits{Room: roomFor(3), Places: 2}, func(st supervisor) store.FollowedTurn {
			st.running(st.sessionAs(st.person("bob")))
			return st.running(st.session())
		}, false},
		{"beside someone's turn that can be waiting", store.Limits{Room: roomFor(3), Places: 2}, func(st supervisor) store.FollowedTurn {
			caller, _, _ := beside(st, st.sessionAs(st.person("bob")), st.session(), store.Limits{})
			return caller
		}, true},
		{"beside a turn that ends", store.Limits{Room: roomFor(2), PlacesPerSender: 2}, func(st supervisor) store.FollowedTurn {
			st.running(st.sessionAs(st.person("alice")))
			return st.running(st.sessionAs(st.person("alice")))
		}, false},
		{"beside a turn that waits", store.Limits{Room: roomFor(3), PlacesPerSender: 2}, func(st supervisor) store.FollowedTurn {
			caller, _, _ := beside(st, st.sessionAs(st.person("alice")), st.sessionAs(st.person("alice")), store.Limits{Room: roomFor(3), PlacesPerSender: 2})
			return caller
		}, true},
		{"beside a turn that can be waiting", store.Limits{Room: roomFor(3), PlacesPerSender: 2}, func(st supervisor) store.FollowedTurn {
			caller, _, _ := beside(st, st.sessionAs(st.person("alice")), st.sessionAs(st.person("alice")), store.Limits{})
			return caller
		}, true},
		{"beside a turn whose task has ended", store.Limits{Room: roomFor(3), PlacesPerSender: 2}, func(st supervisor) store.FollowedTurn {
			caller, _, task := beside(st, st.sessionAs(st.person("alice")), st.sessionAs(st.person("alice")), store.Limits{})
			if _, _, err := st.CancelTurn(ctx, task.ID, st.person("alice")); err != nil {
				st.t.Fatal(err)
			}
			return caller
		}, false},
		{"beside another sender who waits", store.Limits{Room: roomFor(3), PlacesPerSender: 2}, func(st supervisor) store.FollowedTurn {
			caller, _, _ := beside(st, st.sessionAs(st.person("bob")), st.sessionAs(st.person("alice")), store.Limits{})
			return caller
		}, false},
		{"with all others waiting", store.Limits{Room: roomFor(2), PlacesPerSender: 2}, func(st supervisor) store.FollowedTurn {
			caller, _, _ := beside(st, st.sessionAs(st.person("bob")), st.sessionAs(st.person("alice")), store.Limits{})
			return caller
		}, true},
		{"without sign-in", store.Limits{Room: roomFor(2)}, func(st supervisor) store.FollowedTurn {
			caller, _, _ := beside(st, st.session(), st.session(), store.Limits{Room: roomFor(2)})
			return caller
		}, true},
		{"beside background work", store.Limits{Room: roomFor(3), PlacesPerSender: 2}, func(st supervisor) store.FollowedTurn {
			st.worksOn(st.sessionAs(st.person("alice")))
			return st.running(st.sessionAs(st.person("alice")))
		}, true},
		{"beside someone's background work", store.Limits{Room: roomFor(2), PlacesPerSender: 2}, func(st supervisor) store.FollowedTurn {
			st.worksOn(st.sessionAs(st.person("bob")))
			return st.running(st.sessionAs(st.person("alice")))
		}, true},
		{"beside a terminal", store.Limits{Room: roomFor(2)}, func(st supervisor) store.FollowedTurn {
			open := st.sessionAs(st.person("bob"))
			st.sandbox(open, "terminal", store.SandboxAwake)
			session, err := st.Session(ctx, open)
			if err != nil {
				st.t.Fatal(err)
			}
			if token, err := st.ReserveWorkspace(ctx, st.person("bob"), open, session.SandboxUID, store.Places{}, time.Minute); err != nil || token == uuid.Nil {
				st.t.Fatal(token, err)
			}
			return st.running(st.sessionAs(st.person("alice")))
		}, true},
		{"beside a turn whose stop is unconfirmed", store.Limits{Room: roomFor(2)}, func(st supervisor) store.FollowedTurn {
			stuck := st.running(st.sessionAs(st.person("bob")))
			storetest.Exec(st.t, st.database, "update turns set failure_reason = 'timed_out', control_deadline = now() - interval '1 second', stop_control_seq = 1 where id = $1", stuck.ID)
			return st.running(st.sessionAs(st.person("alice")))
		}, true},
		{"beside a turn whose sandbox moves", store.Limits{Room: roomFor(2), PlacesPerSender: 2}, func(st supervisor) store.FollowedTurn {
			caller, waits, _ := beside(st, st.sessionAs(st.person("alice")), st.sessionAs(st.person("alice")), store.Limits{})
			storetest.Exec(st.t, st.database, "update sessions set sandbox_state = 'asleep' where id = $1", waits.SessionID)
			return caller
		}, true},
		{"beside a turn that waits for a person asleep", store.Limits{Room: roomFor(2), PlacesPerSender: 2}, func(st supervisor) store.FollowedTurn {
			caller, waits, _ := beside(st, st.sessionAs(st.person("alice")), st.sessionAs(st.person("alice")), store.Limits{})
			storetest.Exec(st.t, st.database, "update sessions set sandbox_state = 'asleep' where id = $1", waits.SessionID)
			storetest.Exec(st.t, st.database, "update turns set waiting_since = now() where id = $1", waits.ID)
			return caller
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := open(t)
			caller := c.arrange(st)
			_, err := delegate(st, caller, true, c.limits)
			if c.refused != errors.Is(err, store.ErrDeadlock) || !c.refused && err != nil {
				t.Fatalf("a call that waits: %v, want it refused: %t", err, c.refused)
			}
			if got := rows(t, st.database, "select count(*) from turns where parent_turn_id = '"+caller.ID.String()+"'"); (got[0] == "0") != c.refused {
				t.Fatal("begun", got)
			}
			// The same call is taken if its turn does not wait.
			if _, err := delegate(st, caller, false, c.limits); err != nil {
				t.Fatal("a call that does not wait", err)
			}
		})
	}
}

// A session that has a place runs its next turn there. A call to it may wait
// although nothing else is left, unless what runs there is held up itself.
func TestDelegationToSessionWithPlace(t *testing.T) {
	t.Parallel()
	limits := store.Limits{Room: roomFor(10), PlacesPerSender: 2}
	for _, c := range []struct {
		name string
		// arrange takes a place for the target.
		arrange func(st supervisor, target uuid.UUID)
		// starts tells whether a turn of the target can run, and now whether
		// nothing is before it.
		starts, now bool
	}{
		{"background work", supervisor.worksOn, true, true},
		{"a terminal", func(st supervisor, target uuid.UUID) {
			st.sandbox(target, "terminal", store.SandboxAwake)
			session, err := st.Session(ctx, target)
			if err != nil {
				st.t.Fatal(err)
			}
			if token, err := st.ReserveWorkspace(ctx, session.Owner, target, session.SandboxUID, store.Places{}, time.Minute); err != nil || token == uuid.Nil {
				st.t.Fatal(token, err)
			}
		}, true, true},
		{"a turn beside background work", func(st supervisor, target uuid.UUID) {
			st.worksOn(target)
			st.running(target)
		}, true, false},
		{"a turn that waits beside background work", func(st supervisor, target uuid.UUID) {
			st.worksOn(target)
			waits := st.running(target)
			storetest.Exec(st.t, st.database, `insert into turns(id, session_id, seq, state, sender_id, parent_turn_id, root_turn_id, depth)
				select gen_random_uuid(), session_id, seq + 1, 'queued', sender_id, id, id, 1 from turns where id = $1`, waits.ID)
		}, false, false},
		{"a turn whose stop is unconfirmed", func(st supervisor, target uuid.UUID) {
			stuck := st.running(target)
			storetest.Exec(st.t, st.database, "update turns set failure_reason = 'timed_out', control_deadline = now() - interval '1 second', stop_control_seq = 1 where id = $1", stuck.ID)
		}, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := open(t)
			alice := storetest.Person(t, st.Store, "alice")
			target := st.sessionAs(alice.ID)
			caller := st.running(st.sessionAs(alice.ID))
			c.arrange(st, target)
			_, task, _, err := st.Submit(ctx, uuid.New(), store.Submission{
				SessionID: target, Sender: alice, Delegation: caller.Delegate(), Waiter: caller.SessionID,
			}, limits)
			if c.starts != (err == nil) || !c.starts && !errors.Is(err, store.ErrDeadlock) {
				t.Fatalf("a call that waits: %v, want it taken: %t", err, c.starts)
			}
			next, err := st.NextTurns(ctx, 10, limits.PlacesPerSender)
			if err != nil || c.now != (len(next) == 1 && next[0].TurnID == task.ID) {
				t.Fatalf("%+v can be dispatched, %v, want the task: %t", next, err, c.now)
			}
			// Another session needs a place of its own.
			if _, _, _, err := st.Submit(ctx, uuid.New(), store.Submission{
				AgentID: caller.AgentID, Sender: alice, Delegation: caller.Delegate(), Waiter: caller.SessionID,
			}, limits); !errors.Is(err, store.ErrDeadlock) {
				t.Fatal("a call that waits for another session", err)
			}
		})
	}
}

// Whoever asks last leaves a place, whichever Supervisor each one asks, and
// whether the turns are one person's or everyone's.
func TestConcurrentDelegationsThatWait(t *testing.T) {
	t.Parallel()
	const places = 6
	for name, c := range map[string]struct {
		limits store.Limits
		people int
	}{
		"one person":   {store.Limits{Room: roomFor(20), PlacesPerSender: places}, 1},
		"six of them":  {store.Limits{Room: roomFor(places), PlacesPerSender: 10}, places},
		"no one known": {store.Limits{Room: roomFor(places)}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			st := open(t)
			others := st.supervisors(places)
			callers := make([]store.FollowedTurn, places)
			for i := range callers {
				who := store.Admin.ID
				if c.people > 0 {
					who = st.person(fmt.Sprint("person ", i%c.people))
				}
				callers[i] = st.running(st.sessionAs(who))
			}
			var waiting atomic.Int32
			atOnce(places, func(i int) {
				_, _, _, err := others[i].Submit(ctx, uuid.New(), store.Submission{
					AgentID: callers[i].AgentID, Sender: store.Principal{ID: callers[i].Sender}, Delegation: callers[i].Delegate(), Waiter: callers[i].SessionID,
				}, c.limits)
				if err == nil {
					waiting.Add(1)
				} else if !errors.Is(err, store.ErrDeadlock) {
					t.Error(err)
				}
			})
			if got := int(waiting.Load()); got != places-1 {
				t.Fatalf("%d turns wait in %d places", got, places)
			}
		})
	}
}

func TestDelegationOutlivesItsSessions(t *testing.T) {
	t.Parallel()
	st := open(t)
	other := st.another()
	agent := st.agentOf("opencode")
	root := st.running(st.sessionOf(agent.ID))
	parent, err := st.Session(ctx, root.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	childSession, child, _, err := st.Submit(ctx, uuid.New(), store.Submission{
		AgentID: agent.ID, ParentSession: &parent, Sender: store.Admin, Delegation: root.Delegate(),
		Message: []byte(`{"parts":[{"text":"child"}]}`),
	}, store.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	done := store.Outcome{StopReason: "end_turn"}
	said := json.RawMessage(`{"type":"message","text":"done"}`)
	st.finishRecord(root.ID, st.writer, done, said)

	st.dispatch()
	st.authorize(child.ID)
	other.claim(child.ID, other.writer)
	current := other.record(child.ID)
	if current.Turn.Delegation != (store.Delegation{Parent: root.ID, Root: root.ID}) {
		t.Fatalf("delegation after handoff: %+v", current.Turn.Delegation)
	}
	_, grandchild, _, err := other.Submit(ctx, uuid.New(), store.Submission{
		AgentID: agent.ID, ParentSession: &childSession, Sender: store.Admin, Delegation: current.Turn.Delegate(),
	}, store.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	other.finishRecord(child.ID, other.writer, done, said)
	cards, err := st.Cards(ctx, childSession.ID, 2, 1, nil)
	if err != nil || len(cards) != 1 || cards[0].Delegation != current.Turn.Delegation {
		t.Fatal("delegated history", cards, err)
	}
	st.dispatch()
	st.authorize(grandchild.ID)
	st.finishRecord(grandchild.ID, st.writer, done, said)
	for _, session := range []uuid.UUID{childSession.ID, root.SessionID} {
		if _, err := st.EndSession(ctx, session, ""); err != nil {
			t.Fatal(err)
		}
		if err := st.DeleteSession(ctx, session); err != nil {
			t.Fatal(err)
		}
	}
	if got := st.turn(grandchild.ID); got.Delegation != (store.Delegation{Parent: child.ID, Root: root.ID}) {
		t.Fatal("lost delegation after deleting ancestor sessions", got)
	}
}

// The messages that reach a session at the same time are all accepted, and
// numbered one after another.
func TestConcurrentCreateTurn(t *testing.T) {
	t.Parallel()
	st := open(t)
	session := st.session()
	supervisors := st.supervisors(8)
	numbers := make([]int, len(supervisors))
	atOnce(len(supervisors), func(i int) {
		turn, _, err := supervisors[i].CreateTurn(ctx, uuid.New(), session, nil, store.Admin.ID, 0)
		if err != nil {
			t.Error(err)
		}
		numbers[i] = turn.Seq
	})
	slices.Sort(numbers)
	if want := []int{2, 3, 4, 5, 6, 7, 8, 9}; !slices.Equal(numbers, want) {
		t.Errorf("the numbers of the concurrent turns = %v, want %v", numbers, want)
	}
}

// A session runs one turn at a time: a turn leaves the queue once the turns
// before it in its session have ended, in their order.
func TestTurnsOfASessionTakeTurns(t *testing.T) {
	t.Parallel()
	st := open(t)
	session, first := st.begin("opencode")
	second, third := st.queue(session), st.queue(session)
	next := func() []uuid.UUID {
		t.Helper()
		queued, err := st.NextTurns(ctx, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		var ids []uuid.UUID
		for _, turn := range queued {
			ids = append(ids, turn.TurnID)
		}
		return ids
	}
	if ids := next(); !slices.Equal(ids, []uuid.UUID{first.ID}) {
		t.Errorf("NextTurns = %v, want only the first turn %s", ids, first.ID)
	}
	st.authorize(st.dispatch().TurnID)
	if ids := next(); len(ids) != 0 {
		t.Errorf("NextTurns while the first turn runs = %v, want none", ids)
	}
	if _, err := st.DispatchTurn(ctx, third.ID); err == nil {
		t.Error("DispatchTurn dispatched a second turn of a session")
	}
	// A turn that is cancelled in the queue holds up none.
	if _, _, err := st.CancelTurn(ctx, second.ID, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	if ids := next(); len(ids) != 0 {
		t.Errorf("NextTurns while the first turn runs = %v, want none", ids)
	}
	ended := st.end(first.ID, store.Outcome{StopReason: "end_turn"})
	if queued, err := st.NextTurns(ctx, 1, 0); err != nil || len(queued) != 1 || !queued[0].QueuedSince.Equal(*ended.EndedAt) {
		t.Errorf("next turn must wait from the end of the first: %+v, %v", queued, err)
	}
	if ids := next(); !slices.Equal(ids, []uuid.UUID{third.ID}) {
		t.Errorf("NextTurns after the first turn ended = %v, want the third turn %s", ids, third.ID)
	}
}

// The queue limit holds when messages arrive at several Supervisors at once.
func TestQueueLimit(t *testing.T) {
	t.Parallel()
	st := open(t)
	const limit = 3
	agent := st.agentOf("opencode")
	sessions := make([]uuid.UUID, 4)
	for i := range sessions {
		sessions[i] = st.sessionOf(agent.ID)
	}
	supervisors := st.supervisors(2 * len(sessions))
	positions := make([]int, len(supervisors))
	atOnce(len(supervisors), func(i int) {
		var err error
		if i%2 == 0 {
			_, _, positions[i], err = supervisors[i].CreateSession(ctx, agent.ID, uuid.New(), nil, limit, nil, store.Admin.ID)
		} else {
			_, positions[i], err = supervisors[i].CreateTurn(ctx, uuid.New(), sessions[i/2], nil, store.Admin.ID, limit)
		}
		if errors.Is(err, store.ErrQueueFull) {
			positions[i] = 0
		} else if err != nil || positions[i] == 0 {
			t.Errorf("queued %d: %v", positions[i], err)
		}
	})
	slices.Sort(positions)
	if !slices.Equal(positions, []int{0, 0, 0, 0, 0, 1, 2, 3}) {
		t.Errorf("queue lengths at admission: %v", positions)
	}
	// A turn that leaves the queue makes room for another.
	st.dispatch()
	if _, _, err := st.CreateTurn(ctx, uuid.New(), st.session(), nil, store.Admin.ID, limit); err != nil {
		t.Errorf("CreateTurn after a turn left the queue: %v", err)
	}
	if _, _, err := st.CreateTurn(ctx, uuid.New(), st.session(), nil, store.Admin.ID, limit); !errors.Is(err, store.ErrQueueFull) {
		t.Errorf("CreateTurn into a full queue: %v, want ErrQueueFull", err)
	}
}

func TestNextTurns(t *testing.T) {
	t.Parallel()
	st := open(t)
	first, _ := st.begin("codex")
	st.sandbox(first, "one", store.SandboxAwake)
	second, _ := st.begin("opencode")
	// The space has only one of the sandboxes that their agents name.
	codex := store.Definition{Name: "codex", Image: "codex@sha256:0123", Size: store.Size{CPU: 2000, Memory: 4 << 30}}
	storetest.Put(t, st.Store, store.LockedSpace.PutSandbox, store.Sandbox{Space: st.space, Definition: codex})
	elsewhere(t, st.Store, "codex", "opencode")
	next, err := st.NextTurns(ctx, 10, 0)
	if err != nil || len(next) != 2 {
		t.Fatalf("NextTurns = %+v, %v, want the two queued turns", next, err)
	}
	if next[0].SessionID != first || next[0].Defined != codex || next[0].Sandbox != "one" ||
		next[0].SandboxState != store.SandboxAwake || next[0].QueuedSince.IsZero() {
		t.Errorf("the oldest = %+v, want the first session's, with its sandbox", next[0])
	}
	if next[1].SessionID != second || next[1].Defined != (store.Definition{Name: "opencode"}) || next[1].Sandbox != "" || next[1].SandboxState != "" {
		t.Errorf("the next = %+v, want the second session's, without a sandbox", next[1])
	}
	third, _ := st.begin("codex")
	st.sandbox(third, "three", store.SandboxAwake)
	st.begin("opencode")
	limited, err := st.NextTurns(ctx, 1, 0)
	if err != nil || len(limited) != 2 || limited[0].SessionID != first || limited[1].SessionID != second {
		t.Errorf("NextTurns = %+v, %v, want the oldest of each group", limited, err)
	}
}

// Of the Supervisors that dispatch a turn at the same time, one does. A turn
// that is cancelled at the same time is either dispatched and asked to stop,
// or ends in the queue.
func TestConcurrentDispatchTurn(t *testing.T) {
	t.Parallel()
	st := open(t)
	_, turn := st.begin("opencode")
	supervisors := st.supervisors(8)
	var dispatched atomic.Int32
	atOnce(len(supervisors), func(i int) {
		if i == 0 {
			if _, _, err := supervisors[i].CancelTurn(ctx, turn.ID, uuid.Nil); err != nil {
				t.Error(err)
			}
			return
		}
		switch at, err := supervisors[i].DispatchTurn(ctx, turn.ID); {
		case err != nil:
			t.Error(err)
		case !at.IsZero():
			dispatched.Add(1)
		}
	})
	kept := st.turn(turn.ID)
	switch dispatched.Load() {
	case 0:
		if kept.State != store.TurnCancelled || kept.EndedAt == nil {
			t.Errorf("turn = %+v, want cancelled in the queue", kept)
		}
	case 1:
		if kept.State != store.TurnDispatching || kept.EndedAt != nil || kept.CancelRequestedAt == nil {
			t.Errorf("turn = %+v, want dispatched and asked to stop", kept)
		}
	default:
		t.Errorf("%d Supervisors dispatched the turn, want at most 1", dispatched.Load())
	}
}

func TestFollowTurn(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent := storetest.Put(t, st.Store, store.LockedSpace.PutAgent, store.Agent{
		Space: st.space, Name: "agent", Sandbox: "codex", Instructions: "Be brief.", Provider: "models", Model: "a-model",
	})
	message := json.RawMessage(`{"messageId": "m-1", "parts": [{"text": "hello,\nagent"}], "role": "ROLE_USER"}`)
	session, turn, _, err := st.CreateSession(ctx, agent.ID, uuid.New(), message, 0, nil, store.Admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.FollowTurn(ctx, turn.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("FollowTurn of a queued turn: %v, want ErrNotFound", err)
	}
	st.sandbox(session.ID, "one", store.SandboxAwake)
	st.dispatch()
	followed, err := st.FollowTurn(ctx, turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if followed.ID != turn.ID || followed.State != store.TurnDispatching || followed.AgentID != agent.ID ||
		followed.Sandbox != "one" || followed.SandboxState != store.SandboxAwake || followed.Dispatched < 0 {
		t.Errorf("followed = %+v", followed)
	}
	var kept struct {
		MessageID string `json:"messageId"`
		Parts     []struct{ Text string }
	}
	if err := json.Unmarshal(followed.Message, &kept); err != nil || kept.MessageID != "m-1" || len(kept.Parts) != 1 || kept.Parts[0].Text != "hello,\nagent" {
		t.Errorf("the message of the followed turn = %s, %v", followed.Message, err)
	}
	// Reading the turn on another Supervisor cannot authorize it.
	if again, err := st.another().FollowTurn(ctx, turn.ID); err != nil || again.State != store.TurnDispatching || again.Checkpoint != followed.Checkpoint {
		t.Errorf("second FollowTurn = %+v, %v", again, err)
	}
	st.authorize(turn.ID)
	st.end(turn.ID, store.Outcome{StopReason: "end_turn"})
	if _, err := st.FollowTurn(ctx, turn.ID); !errors.Is(err, store.ErrTurnEnded) {
		t.Errorf("FollowTurn of an ended turn: %v, want ErrTurnEnded", err)
	}
	if _, err := st.FollowTurn(ctx, uuid.New()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("FollowTurn of none: %v, want ErrNotFound", err)
	}
}

// A turn whose message the store does not have is followed without it.
func TestFollowTurnWithoutItsMessage(t *testing.T) {
	t.Parallel()
	st := open(t)
	session, turn := st.begin("opencode")
	storetest.Exec(t, st.database, "delete from turn_messages where turn_id = $1", turn.ID)
	st.sandbox(session, "one", store.SandboxAwake)
	st.dispatch()
	if followed, err := st.FollowTurn(ctx, turn.ID); err != nil || followed.Message != nil {
		t.Errorf("followed = %+v, %v, want no message", followed, err)
	}
}

func TestTurnItemsPreserveNUL(t *testing.T) {
	t.Parallel()
	st := open(t)
	_, turn := st.begin("opencode")
	st.dispatch()
	st.authorize(turn.ID)
	items := []json.RawMessage{
		json.RawMessage(`{"type": "tool_call", "id":"t", "output": "<\u0000h\u0000t\u0000m\u0000l\u0000>\u0000", "\u0000": "\\u0000"}`),
	}
	st.finishRecord(turn.ID, st.writer, store.Outcome{StopReason: "end_turn"}, items...)
	written, err := st.TurnItems(ctx, turn.ID)
	if err != nil || len(written) != 1 {
		t.Fatalf("TurnItems = %s, %v", written, err)
	}
	var item map[string]string
	if err := json.Unmarshal(written[0], &item); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"type": "tool_call", "id": "t", "output": "<\x00h\x00t\x00m\x00l\x00>\x00", "\x00": `\u0000`}
	if !maps.Equal(item, want) {
		t.Errorf("item = %q, want %q", item, want)
	}
}

// The messages of many turns are read at once, and the items of each.
func TestMessagesAndItemsOfTurns(t *testing.T) {
	t.Parallel()
	st := open(t)
	session := st.session()
	said := json.RawMessage(`{"role": "user", "parts": [{"text": "hello"}]}`)
	first, _, err := st.CreateTurn(ctx, uuid.New(), session, said, store.Admin.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	st.dispatch()
	st.authorize(first.ID)
	items := []json.RawMessage{json.RawMessage(`{"type": "thought", "text": "Greet back."}`), json.RawMessage(`{"type": "message", "text": "Hi!"}`)}
	st.finishRecord(first.ID, st.writer, store.Outcome{Failure: store.Failure{Reason: store.FailureHarness}}, items...)
	second := st.queue(session)
	ids := []uuid.UUID{first.ID, second.ID}

	for _, details := range []bool{false, true} {
		q := store.HistoryQuery{Before: second.Seq + 1, Limit: 2, Messages: true, Details: details}
		page, err := st.History(ctx, session, q)
		if err != nil || len(page.Turns) != 2 || page.Cards[second.ID].Message != nil || !sameJSON(page.Cards[first.ID].Message, said) {
			t.Errorf("history with details %t = %v, %v, want the first turn's message only", details, page.Cards, err)
		}
		q.Messages = false
		if page, err := st.History(ctx, session, q); err != nil || len(page.Turns) != 2 || page.Cards[first.ID].Message != nil {
			t.Errorf("history with details %t = %v, %v, want no messages", details, page.Cards, err)
		}
	}
	for n, want := range [][]json.RawMessage{items, nil} {
		read, err := st.ItemsOf(ctx, ids[n])
		if err != nil || len(read) != len(want) {
			t.Fatalf("ItemsOf = %v, %v, want %s", read, err, want)
		}
		for i := range want {
			if !sameJSON(read[i].Item, want[i]) {
				t.Errorf("item %d is %s, want %s", i+1, read[i].Item, want[i])
			}
		}
	}
}

// sameJSON reports whether the two JSON values are equal, whatever the order
// of their objects' fields.
func sameJSON(a, b json.RawMessage) bool {
	var decodedA, decodedB any
	return json.Unmarshal(a, &decodedA) == nil && json.Unmarshal(b, &decodedB) == nil && reflect.DeepEqual(decodedA, decodedB)
}

// The store records which turns of a session the agent no longer remembers,
// as the runner tells when a turn starts: those that started and that its
// harness does not have, and the part of a left turn after the approval request
// that it waited for.
func TestForget(t *testing.T) {
	t.Parallel()
	st := open(t)
	session := st.session()
	ran := func(remembered *store.Remembered) store.Turn {
		t.Helper()
		turn := st.running(session)
		if _, _, err := st.StartTurnRecord(ctx, st.writer, turn.Checkpoint, progress(1, 1, nil), remembered); err != nil {
			t.Fatal(err)
		}
		return st.end(turn.ID, store.Outcome{Failure: store.Failure{Reason: store.FailureHarness}})
	}
	// has tells of those that the harness has.
	has := func(turns ...store.Turn) *store.Remembered {
		remembered := &store.Remembered{}
		for _, turn := range turns {
			remembered.Turns = append(remembered.Turns, [2]int32{int32(turn.Seq), int32(turn.Seq)})
		}
		return remembered
	}
	first := ran(nil)
	second := ran(has(first))
	unstarted := st.end(st.running(session).ID, store.Outcome{Failure: store.Failure{Reason: store.FailureRunner}})
	third := ran(has(first, second))
	forgotten := func() map[uuid.UUID]string {
		t.Helper()
		forgotten := map[uuid.UUID]string{}
		for _, turn := range []store.Turn{first, second, unstarted, third} {
			if read := st.turn(turn.ID); read.ForgottenAt != nil {
				forgotten[turn.ID] = "all"
				if read.ForgottenAfter != nil {
					forgotten[turn.ID] = "after " + *read.ForgottenAfter
				}
			}
		}
		return forgotten
	}

	fourth := ran(has(first, second, third))
	if got := forgotten(); len(got) != 0 {
		t.Errorf("forgotten with all turns remembered = %v", got)
	}
	// One that started unseen after the harness went back.
	ran(has(first, third, fourth))
	want := map[uuid.UUID]string{second.ID: "all"}
	if got := forgotten(); !maps.Equal(got, want) {
		t.Errorf("forgotten between those remembered = %v, want %v", got, want)
	}
	left := has(first)
	left.Left, left.Waiting = true, "2"
	ran(left)
	want[first.ID], want[third.ID] = "after 2", "all"
	if got := forgotten(); !maps.Equal(got, want) {
		t.Errorf("forgotten after the first turn was left = %v, want %v", got, want)
	}
	// A harness that remembers nothing has forgotten every turn that it had.
	ran(nil)
	want[first.ID] = "all"
	if got := forgotten(); !maps.Equal(got, want) {
		t.Errorf("forgotten by a harness that remembers nothing = %v, want %v", got, want)
	}
}

// A turn that was left at its approval request is remembered up to there,
// which is all of it if it ended before the request had an outcome.
func TestForgetATurnLeftAtItsRequest(t *testing.T) {
	t.Parallel()
	for _, wentOn := range []bool{false, true} {
		st := open(t)
		session := st.session()
		turn := st.running(session)
		st.request(turn.ID, st.writer, turnrecord.ApprovalRequested, `{"id":"1","options":[{"id":"once"}]}`)
		if wentOn {
			st.request(turn.ID, st.writer, turnrecord.ApprovalResolved, `{"id":"1","outcome":"cancelled"}`)
		}
		st.end(turn.ID, store.Outcome{Failure: store.Failure{Reason: store.FailureRunner}})
		next := st.running(session)
		remembered := &store.Remembered{Turns: [][2]int32{{1, int32(turn.Seq)}}, Left: true, Waiting: "1"}
		if _, _, err := st.StartTurnRecord(ctx, st.writer, next.Checkpoint, progress(1, 1, nil), remembered); err != nil {
			t.Fatal(err)
		}
		if got := st.turn(turn.ID); (got.ForgottenAt != nil) != wentOn || wentOn && (got.ForgottenAfter == nil || *got.ForgottenAfter != "1") {
			t.Errorf("went on = %t: forgotten at %v after %v", wentOn, got.ForgottenAt, got.ForgottenAfter)
		}
	}
}

func TestStartTurn(t *testing.T) {
	t.Parallel()
	st := open(t)
	turn := st.running(st.session())
	storetest.Age(t, st.database, time.Minute, turn.ID)
	_, startup, err := st.StartTurnRecord(ctx, st.writer, turn.Checkpoint, progress(1, 1, nil), nil)
	if err != nil || startup < time.Minute || st.turn(turn.ID).StartedAt == nil {
		t.Fatalf("startup = %s, %v", startup, err)
	}
	if _, _, err := st.another().StartTurnRecord(ctx, st.writer, turn.Checkpoint, progress(1, 1, nil), nil); !errors.Is(err, store.ErrChanged) {
		t.Fatalf("repeated readiness: %v", err)
	}
}

func TestEndTurnWithUsage(t *testing.T) {
	t.Parallel()
	st := open(t)
	turn := st.running(st.session())
	usage := store.Usage{TotalTokens: 30, InputTokens: 10, OutputTokens: 20, ThoughtTokens: new(int64(7))}
	ended := st.end(turn.ID, store.Outcome{StopReason: "end_turn", Usage: &usage})
	if ended.State != store.TurnCompleted || ended.StopReason == nil || *ended.StopReason != "end_turn" || !reflect.DeepEqual(ended.Usage, &usage) {
		t.Errorf("ended turn = %+v, usage = %+v", ended, ended.Usage)
	}
	// A later report cannot change the reason or tokens that were counted.
	late := store.Outcome{StopReason: "cancelled", Usage: &store.Usage{TotalTokens: 99}}
	if _, err := st.another().FinishTurnRecord(ctx, st.writer, turn.Checkpoint, nil, late); !errors.Is(err, store.ErrChanged) {
		t.Fatal(err)
	}
	if kept := st.turn(turn.ID); kept.StopReason == nil || *kept.StopReason != "end_turn" || !reflect.DeepEqual(kept.Usage, &usage) {
		t.Errorf("turn after late report = %+v, usage = %+v", kept, kept.Usage)
	}
	if other := st.end(st.running(st.session()).ID, store.Outcome{StopReason: "end_turn"}); other.Usage != nil {
		t.Errorf("usage of a turn that reported none = %+v", other.Usage)
	}
}

func TestCancelTurn(t *testing.T) {
	t.Parallel()
	st := open(t)
	session, queued := st.begin("opencode")
	cancelled, changed, err := st.CancelTurn(ctx, queued.ID, uuid.Nil)
	if err != nil || !changed || cancelled.State != store.TurnCancelled || cancelled.EndedAt == nil || cancelled.CancelRequestedAt == nil {
		t.Errorf("CancelTurn of a queued turn = %+v, %t, %v, want it ended as cancelled", cancelled, changed, err)
	}
	if again, changed, err := st.CancelTurn(ctx, queued.ID, uuid.Nil); err != nil || changed || again.State != store.TurnCancelled {
		t.Errorf("CancelTurn of an ended turn = %+v, %t, %v, want the turn and no change", again, changed, err)
	}

	running := st.running(session)
	ada := st.person("ada")
	marked, changed, err := st.CancelTurn(ctx, running.ID, ada)
	if err != nil || !changed || marked.State != store.TurnRunning || marked.EndedAt != nil || marked.CancelRequestedAt == nil ||
		marked.CancelledBy != ada {
		t.Errorf("CancelTurn of a running turn = %+v, %t, %v, want it marked only, by ada", marked, changed, err)
	}
	// A second request leaves the first mark intact and needs no new notification.
	bob := st.person("bob")
	again, changed, err := st.another().CancelTurn(ctx, running.ID, bob)
	if err != nil || changed || !again.CancelRequestedAt.Equal(*marked.CancelRequestedAt) || again.CancelledBy != ada {
		t.Errorf("second CancelTurn = %+v, %t, %v, want the first request's time and principal", again, changed, err)
	}
	if _, _, err := st.CancelTurn(ctx, uuid.New(), uuid.Nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("CancelTurn of none: %v, want ErrNotFound", err)
	}
}

func TestExpireTurns(t *testing.T) {
	t.Parallel()
	st := open(t)
	_, old := st.begin("opencode")
	_, young := st.begin("opencode")
	_, dispatched := st.begin("opencode")
	if at, err := st.DispatchTurn(ctx, dispatched.ID); err != nil || at.IsZero() {
		t.Fatalf("DispatchTurn = %v, %v", at, err)
	}
	storetest.Age(t, st.database, time.Hour, old.ID, dispatched.ID)
	expired, err := st.ExpireTurns(ctx, time.Minute)
	if err != nil || len(expired) != 1 || expired[0].ID != old.ID || expired[0].State != store.TurnExpired || expired[0].EndedAt == nil {
		t.Errorf("ExpireTurns = %+v, %v, want only the turn queued for an hour", expired, err)
	}
	if kept := st.turn(young.ID); kept.State != store.TurnQueued {
		t.Errorf("the young turn = %+v, want queued", kept)
	}
	if kept := st.turn(dispatched.ID); kept.State != store.TurnDispatching {
		t.Errorf("the dispatched turn = %+v, want dispatching", kept)
	}

	// A turn behind another of its session waits from the other's end.
	session, ahead := st.begin("opencode")
	behind := st.queue(session)
	if at, err := st.DispatchTurn(ctx, ahead.ID); err != nil || at.IsZero() {
		t.Fatalf("DispatchTurn = %v, %v", at, err)
	}
	storetest.Age(t, st.database, time.Hour, behind.ID)
	expire := func() []store.Turn {
		t.Helper()
		expired, err := st.ExpireTurns(ctx, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return expired
	}
	if expired := expire(); len(expired) != 0 {
		t.Errorf("ExpireTurns while the turn ahead runs = %+v, want none", expired)
	}
	st.authorize(ahead.ID)
	st.end(ahead.ID, store.Outcome{StopReason: "end_turn"})
	if expired := expire(); len(expired) != 0 {
		t.Errorf("ExpireTurns as the turn ahead has just ended = %+v, want none", expired)
	}
	storetest.Age(t, st.database, time.Hour, ahead.ID)
	if expired := expire(); len(expired) != 1 || expired[0].ID != behind.ID {
		t.Errorf("ExpireTurns an hour after the turn ahead ended = %+v, want the turn behind it", expired)
	}
}

// sameFailure reports whether the failures say the same, with data that is
// the same JSON.
func sameFailure(a, b store.Failure) bool {
	var aData, bData any
	_ = json.Unmarshal(a.Data, &aData)
	_ = json.Unmarshal(b.Data, &bData)
	return a.Reason == b.Reason && a.Message == b.Message && reflect.DeepEqual(aData, bData)
}

func TestEndTurn(t *testing.T) {
	t.Parallel()
	st := open(t)
	lost := store.Failure{
		Reason: store.FailureSandboxLost, Message: "the session's sandbox is gone", Data: json.RawMessage(`{"worker": "gone"}`),
	}
	limit := store.Failure{Reason: store.FailureTimedOut, Message: "the turn ran for longer than 1h0m0s"}
	tests := []struct {
		name string
		// In this order, if both.
		cancelled, limited bool
		outcome            store.Outcome
		state              string
		failure            *store.Failure
	}{
		{name: "succeeded", outcome: store.Outcome{StopReason: "end_turn"}, state: store.TurnCompleted},
		{name: "failed", outcome: store.Outcome{Failure: lost}, state: store.TurnFailed, failure: &lost},
		{name: "cancelled and failed", cancelled: true, outcome: store.Outcome{Failure: lost}, state: store.TurnCancelled},
		{name: "cancelled and stopped by harness", cancelled: true, outcome: store.Outcome{StopReason: "cancelled"}, state: store.TurnCancelled},
		{name: "cancelled before start", cancelled: true, state: store.TurnCancelled},
		{name: "cancelled after harness ended turn", cancelled: true, outcome: store.Outcome{StopReason: "end_turn"}, state: store.TurnCompleted},
		{name: "limited and stopped by harness", limited: true, outcome: store.Outcome{StopReason: "cancelled"}, state: store.TurnFailed, failure: &limit},
		{name: "limited and failed", limited: true, outcome: store.Outcome{Failure: lost}, state: store.TurnFailed, failure: &limit},
		{name: "limited after harness ended turn", limited: true, outcome: store.Outcome{StopReason: "end_turn"}, state: store.TurnCompleted},
		{name: "cancelled, then limited", cancelled: true, limited: true, outcome: store.Outcome{StopReason: "cancelled"}, state: store.TurnCancelled},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			session := st.session()
			turn := st.running(session)
			if test.cancelled {
				if _, _, err := st.CancelTurn(ctx, turn.ID, uuid.Nil); err != nil {
					t.Fatal(err)
				}
			}
			if test.limited {
				// The first to ask the turn to stop decides how it ends.
				_, at, err := st.LimitTurn(ctx, st.record(turn.ID).Checkpoint, limit)
				if test.cancelled && !errors.Is(err, store.ErrChanged) || !test.cancelled && (err != nil || at.IsZero()) {
					t.Fatal(at, err)
				}
			}
			ended := st.end(turn.ID, test.outcome)
			if ended.State != test.state || ended.EndedAt == nil || ended.State == store.TurnFailed && ended.StopReason != nil {
				t.Errorf("state = %s, stop reason = %v, want %s", ended.State, ended.StopReason, test.state)
			}
			if (ended.Failure == nil) != (test.failure == nil) || ended.Failure != nil && !sameFailure(*ended.Failure, *test.failure) {
				t.Errorf("failure = %+v, want %+v", ended.Failure, test.failure)
			}
			// A turn ends once. Later calls change nothing.
			if _, err := st.another().FinishTurnRecord(ctx, st.writer, turn.Checkpoint, nil, test.outcome); !errors.Is(err, store.ErrChanged) {
				t.Fatal(err)
			}
			if kept := st.turn(turn.ID); kept.State != ended.State {
				t.Errorf("state after the second EndTurn = %s, want %s", kept.State, ended.State)
			}
			// The session accepts its next message.
			if next := st.queue(session); next.Seq != turn.Seq+1 {
				t.Errorf("next turn Seq = %d, want %d", next.Seq, turn.Seq+1)
			}
			st.dispatch()
		})
	}
	// What the harness gave may hold NUL characters, which the turn leaves
	// out.
	nul := store.Failure{Reason: store.FailureHarness, Message: "a\x00b", Data: json.RawMessage(`{"output": "a\u0000b"}`)}
	ended := st.end(st.running(st.session()).ID, store.Outcome{Failure: nul})
	want := store.Failure{Reason: store.FailureHarness, Message: "ab", Data: json.RawMessage(`{"output": "ab"}`)}
	if ended.Failure == nil || !sameFailure(*ended.Failure, want) {
		t.Errorf("failure with NUL characters = %+v, want %+v", ended.Failure, want)
	}
}

// Of the Supervisors that end a turn at the same time, one does.
func TestConcurrentEndTurn(t *testing.T) {
	t.Parallel()
	st := open(t)
	turn := st.running(st.session())
	supervisors := st.supervisors(8)
	winners := make(chan store.Outcome, len(supervisors))
	atOnce(len(supervisors), func(i int) {
		outcome := store.Outcome{Failure: store.Failure{Reason: store.FailureSandboxLost}}
		if i%2 == 0 {
			outcome = store.Outcome{StopReason: "end_turn", Usage: &store.Usage{TotalTokens: int64(i + 1)}}
		}
		_, err := supervisors[i].FinishTurnRecord(ctx, st.writer, turn.Checkpoint, nil, outcome)
		if err != nil && !errors.Is(err, store.ErrChanged) {
			t.Error(err)
		}
		if err == nil {
			winners <- outcome
		}
	})
	if len(winners) != 1 {
		t.Fatalf("%d of 8 concurrent EndTurn calls ended the turn, want 1", len(winners))
	}
	winner := <-winners
	kept := st.turn(turn.ID)
	session, err := st.Session(ctx, turn.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if winner.Usage != nil {
		if kept.State != store.TurnCompleted || !reflect.DeepEqual(kept.Usage, winner.Usage) || session.Usage.TotalTokens != winner.Usage.TotalTokens {
			t.Errorf("winner = %+v, turn usage = %+v, session usage = %+v", winner.Usage, kept.Usage, session.Usage)
		}
	} else if kept.State != store.TurnFailed || kept.Usage != nil || session.Usage.TotalTokens != 0 {
		t.Errorf("failed turn = %+v, session usage = %+v", kept, session.Usage)
	}
}

// As a turn with usage ends, its session's usage and its agent's add it up,
// once. A kind that a turn did not report adds nothing, and is nil until a
// turn reports it.
func TestUsage(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent := st.agentOf("opencode")
	// begin returns a new session of the agent, whose first turn runs.
	begin := func() (uuid.UUID, uuid.UUID) {
		t.Helper()
		session, turn, _, err := st.CreateSession(ctx, agent.ID, uuid.New(), nil, 0, nil, store.Admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		st.dispatch()
		st.authorize(turn.ID)
		return session.ID, turn.ID
	}
	finish := func(turn uuid.UUID, usage *store.Usage) {
		t.Helper()
		st.end(turn, store.Outcome{StopReason: "end_turn", Usage: usage})
	}
	usageOf := func(session uuid.UUID) store.Usage {
		t.Helper()
		read, err := st.Session(ctx, session)
		if err != nil {
			t.Fatal(err)
		}
		return read.Usage
	}

	session, first := begin()
	finish(first, &store.Usage{TotalTokens: 30, InputTokens: 10, OutputTokens: 20, ThoughtTokens: new(int64(3)), CachedReadTokens: new(int64(6))})
	finish(st.running(session).ID, nil)
	finish(st.running(session).ID, &store.Usage{TotalTokens: 5, InputTokens: 4, OutputTokens: 1, CachedReadTokens: new(int64(2))})
	if _, err := st.FinishTurnRecord(ctx, st.writer, st.record(first).Checkpoint, nil, store.Outcome{}); !errors.Is(err, store.ErrChanged) {
		t.Fatal(err)
	}
	want := store.Usage{TotalTokens: 35, InputTokens: 14, OutputTokens: 21, ThoughtTokens: new(int64(3)), CachedReadTokens: new(int64(8))}
	if used := usageOf(session); !reflect.DeepEqual(used, want) {
		t.Errorf("the session's usage = %+v, want %+v", used, want)
	}
	other, turn := begin()
	finish(turn, &store.Usage{TotalTokens: 100, InputTokens: 60, OutputTokens: 40, CachedWriteTokens: new(int64(9))})
	want = store.Usage{TotalTokens: 100, InputTokens: 60, OutputTokens: 40, CachedWriteTokens: new(int64(9))}
	if used := usageOf(other); !reflect.DeepEqual(used, want) {
		t.Errorf("the other session's usage = %+v, want %+v", used, want)
	}
}

func TestListedTurns(t *testing.T) {
	t.Parallel()
	st := open(t)
	session, first := st.begin("opencode")
	st.authorize(st.dispatch().TurnID)
	st.end(first.ID, store.Outcome{StopReason: "end_turn"})
	second := st.queue(session)
	other := st.session()

	turns, err := st.Turns(ctx, session, 100, 10)
	if err != nil || len(turns) != 2 || turns[0].ID != second.ID || turns[1].ID != first.ID {
		t.Errorf("Turns = %+v, %v, want the two, newest first", turns, err)
	}
	if older, err := st.Turns(ctx, session, second.Seq, 10); err != nil || len(older) != 1 || older[0].ID != first.ID {
		t.Errorf("Turns before the second = %+v, %v, want the first", older, err)
	}
	opened, err := st.Session(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	ended := st.turn(first.ID).EndedAt.Truncate(time.Millisecond)
	query := store.HistoryQuery{Limit: 10, Tasks: &store.TaskList{Viewer: everyone, AgentID: opened.AgentID, Since: &ended}}
	if both, err := st.History(ctx, session, query); err != nil || both.Total != 2 || len(both.Turns) != 2 {
		t.Errorf("History since the first ended = %+v, %v, want both", both, err)
	}
	later := second.CreatedAt.Add(time.Hour)
	query.Tasks.Since = &later
	if none, err := st.History(ctx, session, query); err != nil || none.Total != 0 || len(none.Turns) != 0 || none.More {
		t.Errorf("History after both status times = %+v, %v, want none", none, err)
	}
	last, err := st.LastTurns(ctx, []uuid.UUID{session, other, uuid.New()})
	if err != nil || len(last) != 2 || last[session].ID != second.ID || last[other].State != store.TurnCancelled {
		t.Errorf("LastTurns = %+v, %v, want the newest turn of each session that has one", last, err)
	}
}

func TestHistoryFilteredTotals(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent := st.agentOf("opencode")
	session := st.sessionOf(agent.ID) // cancelled
	cutoff := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	storetest.Exec(t, st.database, `
		insert into turns (id, session_id, seq, state, sender_id, ended_at, status_changed_at)
		select gen_random_uuid(), $1, n, case when n = 3 then 'expired' else 'completed' end,
		       $3, stamp, stamp
		from generate_series(2, 5) n cross join lateral (
		    select $2::timestamptz + case when n = 4 then interval '-1 second' else interval '0' end as stamp
		) times`, session, cutoff, store.Admin.ID)
	queued := st.queue(session)

	check := func(q store.HistoryQuery, total int, more bool, want ...int) {
		t.Helper()
		page, err := st.History(ctx, session, q)
		if err != nil {
			t.Fatal(err)
		}
		var got []int
		for _, turn := range page.Turns {
			got = append(got, turn.Seq)
		}
		if !slices.Equal(got, want) || page.Total != total || page.More != more {
			t.Fatalf("query %+v: got %v of %d, more %t, want %v of %d, more %t", q, got, page.Total, page.More, want, total, more)
		}
	}
	filter := &store.TaskList{Viewer: everyone, AgentID: agent.ID, States: []string{store.TurnCompleted}}
	q := store.HistoryQuery{Limit: 2, Tasks: filter}
	check(q, 3, true, 5, 2)
	filter.Before = &store.TaskCursor{At: cutoff, Session: session, Seq: 2}
	check(q, 3, false, 4)
	filter.Before = &store.TaskCursor{At: cutoff.Add(-time.Second), Session: session, Seq: 4}
	check(q, 3, false)
	filter.Before = nil
	filter.Since = &cutoff
	check(q, 2, false, 5, 2)
	filter.Since = nil
	filter.States = []string{store.TurnCompleted, store.TurnExpired}
	check(q, 4, true, 5, 3)
	filter.States = []string{store.TurnQueued, store.TurnExpired}
	check(q, 2, false, 6, 3)

	// The cursor keeps its original position when its task changes state.
	filter.Before = &store.TaskCursor{At: queued.StatusChangedAt, Session: session, Seq: queued.Seq}
	if _, _, err := st.CancelTurn(ctx, queued.ID, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	check(q, 1, false, 3)
	filter.States = []string{store.TurnCancelled}
	check(q, 2, false, 1)
}

func TestUnfinishedTurns(t *testing.T) {
	t.Parallel()
	st := open(t)
	st.session() // its turn has ended
	st.begin("codex")
	_, dispatched := st.begin("opencode")
	if at, err := st.DispatchTurn(ctx, dispatched.ID); err != nil || at.IsZero() {
		t.Fatalf("DispatchTurn = %v, %v", at, err)
	}
	_, running := st.begin("opencode")
	if at, err := st.DispatchTurn(ctx, running.ID); err != nil || at.IsZero() {
		t.Fatalf("DispatchTurn = %v, %v", at, err)
	}
	st.authorize(running.ID)
	if _, _, err := st.StartTurnRecord(ctx, st.writer, st.record(running.ID).Checkpoint, progress(1, 1, nil), nil); err != nil {
		t.Fatal(err)
	}
	st.request(running.ID, st.writer, "approval.requested", `{"id":"1"}`)
	if _, _, err := st.CancelTurn(ctx, dispatched.ID, uuid.Nil); err != nil {
		t.Fatal(err)
	}

	unfinished, err := st.UnfinishedTurns(ctx)
	if err != nil || len(unfinished) != 3 {
		t.Fatalf("UnfinishedTurns = %+v, %v, want three", unfinished, err)
	}
	slices.SortFunc(unfinished, func(a, b store.UnfinishedTurn) int { return len(a.State) - len(b.State) })
	if got := unfinished[0]; got.State != store.TurnQueued || got.Started || got.Waiting {
		t.Errorf("the queued turn = %+v", got)
	}
	if got := unfinished[1]; got.State != store.TurnRunning || !got.Started || !got.Waiting {
		t.Errorf("the running turn = %+v, want started and waiting", got)
	}
	if got := unfinished[2]; got.State != store.TurnDispatching || got.Started || got.Age < 0 {
		t.Errorf("the dispatching turn = %+v", got)
	}

	following, err := st.DispatchedTurns(ctx)
	if err != nil || len(following) != 2 {
		t.Fatalf("DispatchedTurns = %+v, %v, want the two that left the queue", following, err)
	}
	for _, turn := range following {
		if (turn.ID == dispatched.ID) != (turn.Cancelling > 0) {
			t.Errorf("DispatchedTurns = %+v, want only the cancelled one cancelling", following)
		}
	}
}

// The gateway asks whose requests a sandbox sends: its session's, and those
// of the turn that has left the queue and has not ended. It is given the
// provider of the running turn's harness, and the MCP servers of the turn's
// agent only.
func TestOrigins(t *testing.T) {
	t.Parallel()
	st := open(t)
	provider := st.provider("models")
	for _, name := range []string{"used", "unused"} {
		storetest.Put(t, st.Store, store.LockedSpace.PutMcpServer, store.McpServer{Space: st.space, Name: name, Transport: store.TransportHTTP, URL: "https://" + name + ".example.com"})
	}
	agent := storetest.Put(t, st.Store, store.LockedSpace.PutAgent, store.Agent{
		Space: st.space, Name: "agent", Sandbox: "opencode", Provider: "models", Model: "a-model", McpServers: []string{"used"},
	})
	alone := st.running(st.session())
	if origin, _, err := st.SandboxOrigin(ctx, alone.SessionID); err != nil || origin.TurnID != alone.ID || origin.Owner != store.Admin.ID || origin.Identity != (store.Identity{}) {
		t.Errorf("SandboxOrigin where no one signs in = %+v, %v", origin, err)
	}
	ada, known := st.person("ada"), store.Identity{Issuer: "https://idp.example.com", Subject: "ada"}
	session, first, _, err := st.CreateSession(ctx, agent.ID, uuid.New(), nil, 0, nil, ada)
	if err != nil {
		t.Fatal(err)
	}
	running := func() error {
		_, _, err := st.RunningProvider(ctx, session.ID)
		if _, other := st.SandboxCaller(ctx, session.ID); !errors.Is(other, err) {
			t.Errorf("SandboxCaller: %v, but RunningProvider: %v", other, err)
		}
		return err
	}
	if err := running(); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("RunningProvider while the turn is queued: %v, want ErrNotFound", err)
	}
	unknown := store.Origin{SessionID: session.ID, Agent: "agent", Space: "default"}
	if origin, held, err := st.SandboxOrigin(ctx, session.ID); err != nil || origin != unknown || held {
		t.Errorf("SandboxOrigin while the turn is queued = %+v, %t, %v, want %+v", origin, held, err, unknown)
	}
	st.dispatch()
	if err := running(); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("RunningProvider before the turn is followed: %v, want ErrNotFound", err)
	}
	want := store.Origin{TurnID: first.ID, SessionID: session.ID, Agent: "agent", Space: "default", Owner: ada, Identity: known}
	if origin, held, err := st.SandboxOrigin(ctx, session.ID); err != nil || origin != want || held {
		t.Errorf("SandboxOrigin = %+v, %t, %v, want %+v", origin, held, err, want)
	}
	st.authorize(first.ID)
	want.Sandbox = "session-" + session.ID.String()
	unknown.Sandbox = want.Sandbox
	if running, err := st.SandboxCaller(ctx, session.ID); err != nil || running.Parent != first.ID {
		t.Errorf("SandboxCaller = %s, %v, want %s", running.Parent, err, first.ID)
	}
	if origin, of, err := st.RunningProvider(ctx, session.ID); err != nil || origin != want || of.Name != "models" || of.URL != provider.URL {
		t.Errorf("RunningProvider = %+v, %+v, %v, want %+v and the agent's provider", origin, of, err, want)
	}
	agent.Provider = st.provider("others").Name
	storetest.Put(t, st.Store, store.LockedSpace.PutAgent, agent)
	if _, of, err := st.RunningProvider(ctx, session.ID); err != nil || of.Name != "models" {
		t.Errorf("RunningProvider once the agent has another = %+v, %v, want that of the turn", of, err)
	}
	if origin, server, err := st.RunningMcpServer(ctx, session.ID, "used"); err != nil || origin != want || server.Name != "used" {
		t.Errorf("RunningMcpServer = %+v, %+v, %v, want %+v and the agent's server", origin, server, err, want)
	}
	if _, _, err := st.RunningMcpServer(ctx, session.ID, "unused"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("RunningMcpServer of a server that the agent does not use: %v, want ErrNotFound", err)
	}
	// What the session turns on or off counts at once, in the running turn.
	if err := st.SetSessionMcpServer(ctx, session.ID, "unused", true); err != nil {
		t.Fatal(err)
	}
	if _, server, err := st.RunningMcpServer(ctx, session.ID, "unused"); err != nil || server.Name != "unused" {
		t.Errorf("RunningMcpServer of a server that the session turned on = %+v, %v", server, err)
	}
	if err := st.SetSessionMcpServer(ctx, session.ID, "used", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.RunningMcpServer(ctx, session.ID, "used"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("RunningMcpServer of a server that the session turned off: %v, want ErrNotFound", err)
	}
	if err := st.ResetSessionMcpServers(ctx, session.ID); err != nil {
		t.Fatal(err)
	}
	st.end(first.ID, store.Outcome{StopReason: "end_turn"})
	if err := running(); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("RunningProvider after the turn ended: %v, want ErrNotFound", err)
	}
	if _, _, err := st.RunningMcpServer(ctx, session.ID, "used"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("RunningMcpServer after the turn ended: %v, want ErrNotFound", err)
	}
	// Neither a turn that has ended nor a queued one is the sandbox's.
	st.queue(session.ID)
	if origin, _, err := st.SandboxOrigin(ctx, session.ID); err != nil || origin != unknown {
		t.Errorf("SandboxOrigin after the turn ended, with a turn queued = %+v, %v, want %+v", origin, err, unknown)
	}
	if _, _, err := st.SandboxOrigin(ctx, uuid.New()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SandboxOrigin of no session: %v, want ErrNotFound", err)
	}
}

// A call whose context is done fails without effect.
func TestCancelledContext(t *testing.T) {
	t.Parallel()
	st := open(t)
	session := st.session()
	done, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := st.CreateTurn(done, uuid.New(), session, nil, store.Admin.ID, 0); err == nil {
		t.Error("CreateTurn with a done context succeeded")
	}
	if turns, err := st.Turns(ctx, session, 100, 10); err != nil || len(turns) != 1 {
		t.Errorf("Turns = %+v, %v, want only the session's first", turns, err)
	}
}
