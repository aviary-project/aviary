package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/metrics"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/sandbox/runnertest"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

const gib = 1 << 30

// A small sandbox and a large one, which takes as much room as four small ones.
var small, large = sandbox.Size{CPU: 1000, Memory: gib}, sandbox.Size{CPU: 4000, Memory: 4 * gib}

// sized gives the space another sandbox, large, and the sandboxes their sizes. It returns
// an agent for each.
func (i *installation) sized() (smaller, larger store.Agent) {
	i.t.Helper()
	smaller, err := i.store.Agent(ctx, i.session(store.Agent{}).AgentID)
	if err != nil {
		i.t.Fatal(err)
	}
	i.resize("opencode", small)
	i.resize("large", large)
	larger = storetest.Put(i.t, i.store, store.LockedSpace.PutAgent, store.Agent{Space: i.space, Name: "large", Sandbox: "large", Provider: smaller.Provider, Model: smaller.Model})
	return smaller, larger
}

// resize gives the sandbox of the name the size.
func (i *installation) resize(name string, size sandbox.Size) {
	i.t.Helper()
	i.define(store.Definition{Name: name, Image: opencode.Image, Size: store.Size(size)})
}

// idleOf returns a session of the agent that has no sandbox and nothing to do.
func (i *installation) idleOf(agent store.Agent) store.Session {
	i.t.Helper()
	session, turn, _, err := i.store.CreateSession(ctx, agent.ID, uuid.New(), nil, 0, nil, store.Admin.ID)
	if err != nil {
		i.t.Fatal(err)
	}
	if _, _, err := i.store.CancelTurn(ctx, turn.ID, uuid.Nil); err != nil {
		i.t.Fatal(err)
	}
	return session
}

// awakeAndIdle returns a session of the agent with an awake sandbox and nothing to do.
func (i *installation) awakeAndIdle(d *Driver, agent store.Agent) store.Session {
	i.t.Helper()
	session := i.idleOf(agent)
	name, uid, err := d.create(ctx, session.ID, atespace, sandbox.Egress{})
	if err != nil {
		i.t.Fatal(err)
	}
	if err := d.wakeUp(ctx, session.ID, name, uid); err != nil {
		i.t.Fatal(err)
	}
	// What woke it goes on for a little after that.
	d.inflight.Wait()
	return i.sessionOf(session.ID)
}

func TestWorkerRoomForDifferentSandboxes(t *testing.T) {
	t.Parallel()
	i := install(t)
	small, large := i.sized()
	i.service.Pool(sandbox.Size{CPU: 2000, Memory: 2 * gib})
	d := i.driverWithLog(i.log)
	alice := i.principal("alice")
	send := func(agent, session uuid.UUID) store.Turn {
		t.Helper()
		turn, err := d.Accept(ctx, store.Submission{AgentID: agent, SessionID: session, Message: sent("hello"), Sender: alice})
		if err != nil {
			t.Fatal(err)
		}
		return turn
	}
	complete := func(turn store.Turn) {
		t.Helper()
		r := i.service.Turn(t)
		if r.ID != turn.ID.String() {
			t.Fatalf("started %s, want %s", r.ID, turn.ID)
		}
		r.Tell("started", started)
		r.Tell("finished", finished)
		if i.ended(turn.ID).State != store.TurnCompleted {
			t.Fatal("turn did not complete")
		}
	}
	first := send(large.ID, uuid.Nil)
	second := send(small.ID, uuid.Nil)
	i.start(d)
	complete(second)
	if i.turn(first.ID).State != store.TurnQueued {
		t.Fatal("dispatched an oversized sandbox before a suitable worker arrived")
	}
	i.service.Pool(sandbox.Size{CPU: 4000, Memory: 4 * gib})
	d.Wake()
	complete(first)
}

// A turn whose sandbox finds no room lets those of smaller sandboxes go ahead, and
// puts none to sleep until that makes enough room. So does one whose sandbox is defined
// smaller by now, but has to wake as it was, and one whose session has a larger size of its
// own.
func TestNoRoomForALargeSandbox(t *testing.T) {
	t.Parallel()
	t.Run("as it is defined", func(t *testing.T) { noRoomForALargeSandbox(t, false, false) })
	t.Run("that has to stay large", func(t *testing.T) { noRoomForALargeSandbox(t, true, false) })
	t.Run("of the session's own size", func(t *testing.T) { noRoomForALargeSandbox(t, false, true) })
}

func noRoomForALargeSandbox(t *testing.T, stays, own bool) {
	t.Parallel()
	i := install(t, func(c *Config) { c.Sweep = Sweep })
	smaller, larger := i.sized()
	i.service.Pool(sandbox.Size{CPU: 4000, Memory: 4 * gib})
	d := i.driverWithLog(i.log)
	send := func(agent store.Agent, session uuid.UUID) store.Turn {
		return i.send(d, &store.Session{ID: session, AgentID: agent.ID, Owner: store.Admin.ID}, "hello")
	}
	of := larger
	if own {
		of = smaller
	}
	asleep := i.awakeAndIdle(d, of)
	if err := d.suspend(ctx, asleep.ID, asleep.Sandbox, asleep.SandboxUID); err != nil {
		t.Fatal(err)
	}
	if own {
		if err := i.store.ResizeSession(ctx, asleep.ID, store.Size(large)); err != nil {
			t.Fatal(err)
		}
	}
	if stays {
		storetest.Exec(t, i.database, `insert into session_receivers (session_id, turn_id, stream_id, harness_id, busy)
			values ($1, gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), true)`, asleep.ID)
		i.resize("large", small)
	}
	busy, idle := send(smaller, uuid.Nil), i.awakeAndIdle(d, smaller)
	complete := func(turn store.Turn, given *runnertest.Turn) {
		t.Helper()
		given.Tell("finished", finished)
		i.ended(turn.ID)
		i.left(d, turn.ID)
	}
	d.dispatch(ctx)
	works := i.given(busy)

	without, next := send(of, asleep.ID), send(smaller, uuid.Nil)
	if queued, err := i.store.NextTurns(ctx, 1, 0); err != nil || len(queued) != 1 || !stays && queued[0].Defined.Size != store.Size(large) {
		t.Errorf("the queue has %+v first, %v, want a turn with a large sandbox", queued, err)
	}
	d.dispatch(ctx)
	if state := i.turn(without.ID).State; state != store.TurnQueued {
		t.Fatal("the turn without room is", state)
	}
	if state := i.service.State(idle.Sandbox); state != sandbox.Running {
		t.Error("an idle sandbox was put to sleep in vain, and is", state)
	}
	if state := i.turn(next.ID).State; state == store.TurnQueued {
		t.Fatal("a turn that has room stays behind one that has none")
	}
	complete(next, i.given(next))
	complete(busy, works)
	if stays {
		return
	}
	d.dispatch(ctx)
	complete(without, i.given(without))
}

// A turn that finds too little CPU holds back none that needs less of that, although it
// needs more memory.
func TestNoRoomForWantOfCPU(t *testing.T) {
	t.Parallel()
	i := install(t, func(c *Config) { c.Sweep = Sweep })
	smaller, _ := i.sized()
	i.service.Pool(large)
	d := i.driverWithLog(i.log)
	send := func(size sandbox.Size) store.Turn {
		name := fmt.Sprint("cpu-", size.CPU)
		i.resize(name, size)
		agent := storetest.Put(t, i.store, store.LockedSpace.PutAgent, store.Agent{Space: i.space, Name: name, Sandbox: name, Provider: smaller.Provider, Model: smaller.Model})
		return i.send(d, &store.Session{AgentID: agent.ID, Owner: store.Admin.ID}, "hello")
	}
	busy := send(small)
	d.dispatch(ctx)
	works := i.given(busy)
	without, next := send(sandbox.Size{CPU: 4000, Memory: gib}), send(sandbox.Size{CPU: 2000, Memory: 3 * gib})
	d.dispatch(ctx)
	if first, second := i.turn(without.ID).State, i.turn(next.ID).State; first != store.TurnQueued || second == store.TurnQueued {
		t.Errorf("the turn that needs all of the CPU is %s, and the one that needs most of the memory %s", first, second)
	}
	for turn, given := range map[uuid.UUID]*runnertest.Turn{next.ID: i.given(next), busy.ID: works} {
		given.Tell("finished", finished)
		i.ended(turn)
		i.left(d, turn)
	}
}

// lagging stands for a scheduler that learns only after the next attempt that a
// sandbox has left its worker.
type lagging struct {
	Sandboxes
	behind atomic.Bool
}

func (s *lagging) Suspend(ctx context.Context, name string, durable bool) (sandbox.Sandbox, error) {
	defer s.behind.Store(true)
	return s.Sandboxes.Suspend(ctx, name, durable)
}

func (s *lagging) Resume(ctx context.Context, name string) (sandbox.Sandbox, error) {
	if s.behind.Swap(false) {
		return sandbox.Sandbox{}, sandbox.ErrNoWorker
	}
	return s.Sandboxes.Resume(ctx, name)
}

// A large sandbox gets in once as many small ones sleep as have to, and no more do.
func TestRoomForALargeSandbox(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		pool []sandbox.Size
		// busy is the one of the six small ones that does not go to sleep.
		busy int
		want []int
	}{
		"on the worker with fewer":          {[]sandbox.Size{large, large}, -1, []int{4, 5}},
		"although one does not go to sleep": {[]sandbox.Size{{CPU: 6000, Memory: 6 * gib}}, 1, []int{0, 2, 3, 4}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			i := install(t)
			smaller, larger := i.sized()
			i.service.Pool(c.pool...)
			d := i.driverWithLog(i.log)
			var idle []store.Session
			for range 6 {
				idle = append(idle, i.awakeAndIdle(d, smaller))
			}
			if c.busy >= 0 {
				i.service.Operate(idle[c.busy].Sandbox, 100)
			}
			d.sandboxes = &lagging{Sandboxes: i.service}
			turn := i.send(d, &store.Session{AgentID: larger.ID, Owner: store.Admin.ID}, "hello")
			d.dispatch(ctx)
			if i.turn(turn.ID).State == store.TurnQueued {
				t.Error("found no room")
			}
			var asleep []int
			for n, each := range idle {
				if i.service.State(each.Sandbox) == sandbox.Asleep {
					asleep = append(asleep, n)
				}
			}
			if !slices.Equal(asleep, c.want) {
				t.Errorf("%v were put to sleep, want %v", asleep, c.want)
			}
			i.left(d, turn.ID)
		})
	}
}

// Only one Supervisor makes room for a turn, also for one that needs no place of
// its sender's.
func TestOneSupervisorMakesRoomForATurn(t *testing.T) {
	t.Parallel()
	i, first, oldest := runningSandbox(t)
	other := i.awakeAndIdle(first, store.Agent{ID: oldest.AgentID})
	i.service.Room(2)
	turn := i.send(first, i.session(store.Agent{}), "needs a worker")
	i.service.Slow(true)
	placed := make(chan struct{})
	go func() {
		first.dispatch(ctx)
		close(placed)
	}()
	i.becomes(oldest.Sandbox, sandbox.FallingAsleep)
	New(i.config, i.service, storetest.Open(t, i.database), i.events, metrics.New(nil)).dispatch(ctx)
	if state := i.service.State(other.Sandbox); state != sandbox.Running {
		t.Error("another Supervisor makes room for the turn as well, by a sandbox that is", state)
	}
	i.service.Slow(false)
	<-placed
	i.given(turn).Tell("finished", finished)
	i.ended(turn.ID)
	i.left(first, turn.ID)
}

// Room is made for the sandbox that takes the place of a lost one, which has the
// size that is defined by then.
func TestRoomForAnotherSandboxOfTheSession(t *testing.T) {
	t.Parallel()
	i := install(t)
	smaller, _ := i.sized()
	i.service.Pool(large)
	d := i.driverWithLog(i.log)
	session := i.awakeAndIdle(d, smaller)
	for range 2 {
		i.awakeAndIdle(d, smaller)
	}
	i.service.Lose(session.Sandbox)
	i.resize("opencode", large)
	turn := i.send(d, &session, "hello")
	i.start(d)
	i.given(turn).Tell("finished", finished)
	i.ended(turn.ID)
}

// A call may wait for another agent if a worker has room for that one's sandbox
// beside those of all who wait, and for those of whoever that one waits for.
func TestWhoMayWaitForALargeSandbox(t *testing.T) {
	t.Parallel()
	i := install(t)
	smaller, larger := i.sized()
	// What another space has by the name is not what the agent runs in.
	another := storetest.Space(t, i.store, "another")
	storetest.Put(t, i.store, store.LockedSpace.PutSandbox, store.Sandbox{
		Space: another.ID, Definition: store.Definition{Name: "opencode", Image: opencode.Image, Size: store.Size(large)},
	})
	i.service.Pool(large)
	d, _ := i.supervisor()
	works := func() store.Turn {
		turn := i.send(d, &store.Session{AgentID: smaller.ID, Owner: store.Admin.ID}, "hello")
		i.given(turn)
		i.eventually("the turn runs", func() bool { return i.turn(turn.ID).StartedAt != nil })
		return turn
	}
	caller, asked := works(), works()
	toSmall, toLarge := i.idleOf(smaller).ID, i.idleOf(larger).ID
	check := func(when string, target uuid.UUID, want bool) {
		t.Helper()
		if may, err := d.CanStart(ctx, store.Admin.ID, caller.SessionID, target); err != nil || may != want {
			t.Errorf("%s may wait %t, %v; want %t", when, may, err, want)
		}
	}
	check("for a small one", toSmall, true)
	check("for a large one", toLarge, false)
	resized := i.idleOf(smaller).ID
	if err := i.store.ResizeSession(ctx, resized, store.Size(large)); err != nil {
		t.Fatal(err)
	}
	check("for one whose session has a large size of its own", resized, false)
	check("for one that works", asked.SessionID, true)
	if _, err := d.Accept(ctx, store.Submission{AgentID: larger.ID, Message: sent("help"), Sender: store.Admin, Delegation: asked.Delegate()}); err != nil {
		t.Fatal(err)
	}
	check("for one that can be waiting for a large one", asked.SessionID, false)
	// That one has no room either while a Supervisor looks for some.
	var place uuid.UUID
	i.eventually("the large one is being placed", func() bool {
		next, err := i.store.NextTurns(ctx, 1, 0)
		if err == nil && len(next) == 1 {
			place, err = i.store.ReserveWorkerPlace(ctx, next[0].Sender, next[0].SessionID, &next[0], store.Places{}, time.Minute)
		}
		return err == nil && place != uuid.Nil
	})
	check("for one that can be waiting for a large one, which is being placed", asked.SessionID, false)
	if err := i.store.ReleaseWorkerPlace(ctx, place); err != nil {
		t.Fatal(err)
	}
	i.service.Pool(large, large)
	check("for a large one that has another worker", toLarge, true)
	check("for one that waits for that", asked.SessionID, true)
}

// Only sandboxes of one worker go to sleep to make room, and only those that have
// to.
func TestWhoSleepsToMakeRoom(t *testing.T) {
	t.Parallel()
	worker := func(name string, free int64) sandbox.Worker {
		return sandbox.Worker{Name: name, Free: sandbox.Room{Sandboxes: 10, CPU: 1000 * free, Memory: gib * free}}
	}
	// Each is named after its worker, and has been idle for so many minutes.
	idle := func(size sandbox.Size, worker string, minutes int) store.IdleSandbox {
		return store.IdleSandbox{Sandbox: fmt.Sprint(worker, "-", minutes), Worker: worker, Size: store.Size(size), Idle: time.Duration(minutes) * time.Minute}
	}
	for _, c := range []struct {
		name    string
		workers []sandbox.Worker
		idle    []store.IdleSandbox
		size    sandbox.Size
		want    []string
		enough  bool
	}{
		{"the longest idle, if all are alike", []sandbox.Worker{worker("a", 0), worker("b", 0)},
			[]store.IdleSandbox{idle(small, "b", 9), idle(small, "a", 8), idle(small, "b", 7)}, small, []string{"b-9"}, true},
		{"on one worker", []sandbox.Worker{worker("a", 1), worker("b", 0)},
			[]store.IdleSandbox{idle(small, "a", 9), idle(small, "b", 8), idle(small, "b", 7), idle(small, "b", 6), idle(small, "b", 5)}, large, []string{"b-8", "b-7", "b-6", "b-5"}, true},
		{"where they are the fewest", []sandbox.Worker{worker("a", 0), worker("b", 2)},
			[]store.IdleSandbox{idle(small, "a", 9), idle(small, "a", 8), idle(small, "a", 7), idle(small, "a", 6), idle(small, "b", 5), idle(small, "b", 4)}, large, []string{"b-5", "b-4"}, true},
		{"without those that a larger one makes up for", []sandbox.Worker{worker("a", 0)},
			[]store.IdleSandbox{idle(small, "a", 9), idle(large, "a", 8)}, large, []string{"a-8"}, true},
		{"those idle for longer, if one can stay awake", []sandbox.Worker{worker("a", 0)},
			[]store.IdleSandbox{idle(small, "a", 9), idle(small, "a", 8), idle(sandbox.Size{CPU: 3000, Memory: 3 * gib}, "a", 7)}, large, []string{"a-9", "a-7"}, true},
		{"nobody, if one has room by now", []sandbox.Worker{worker("a", 0), worker("b", 1)}, []store.IdleSandbox{idle(small, "a", 9)}, small, nil, true},
		{"none, if that is not enough", []sandbox.Worker{worker("a", 0), worker("b", 0)},
			[]store.IdleSandbox{idle(small, "a", 9), idle(small, "a", 8), idle(small, "b", 7), idle(small, "b", 6)}, large, nil, false},
		{"none of a worker that goes away", []sandbox.Worker{worker("a", 0)}, []store.IdleSandbox{idle(small, "gone", 9)}, small, nil, false},
	} {
		some, enough := inTheWay(c.workers, c.idle, c.size)
		var got []string
		for _, each := range some {
			got = append(got, each.Sandbox)
		}
		if !slices.Equal(got, c.want) || enough != c.enough {
			t.Errorf("%s: %v go to sleep, enough %t; want %v, %t", c.name, got, enough, c.want, c.enough)
		}
	}
}

// A call may wait for another agent if a worker has room for that one's sandbox
// once only those are left that nothing ends by itself.
func TestRoomBesideThoseWhoWait(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.sized()
	d := i.driverWithLog(i.log)
	worker := func(name string) sandbox.Worker {
		return sandbox.Worker{Name: name, Total: sandbox.Room{Sandboxes: 10, CPU: 4000, Memory: 4 * gib}}
	}
	on := func(worker string, n int) []store.Occupant {
		return slices.Repeat([]store.Occupant{{Made: store.MadeOf{Size: store.Size(small)}, Worker: worker}}, n)
	}
	of := func(size sandbox.Size) store.Occupant {
		return store.Occupant{Defined: store.Definition{Image: opencode.Image, Size: store.Size(size)}}
	}
	for _, c := range []struct {
		name          string
		others        []store.Occupant
		small, larger bool
	}{
		{"nobody", nil, true, true},
		{"one on each worker", slices.Concat(on("a", 1), on("b", 1)), true, false},
		{"one worker full", on("a", 4), true, true},
		{"one place left", slices.Concat(on("a", 4), on("b", 3)), true, false},
		{"no place left", slices.Concat(on("a", 4), on("b", 4)), false, false},
		{"one that is still to be placed", slices.Concat(on("a", 4), on("b", 3), on("", 1)), false, false},
		{"one whose worker goes away", slices.Concat(on("a", 4), on("gone", 1)), true, false},
		{"a new one that is large", []store.Occupant{of(large), of(small)}, true, false},
	} {
		workers := []sandbox.Worker{worker("a"), worker("b")}
		for size, want := range map[sandbox.Size]bool{small: c.small, large: c.larger} {
			if got := d.roomBeside(workers, of(size), c.others); got != want {
				t.Errorf("beside %s: room for one of %+v %t, want %t", c.name, size, got, want)
			}
		}
	}
}

// One person can take every place, and is told by which sessions. Whoever comes then waits
// for a worker, and gets the place of whatever ends.
func TestOneSenderTakesAllPlaces(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.service.Room(2)
	d, _ := i.supervisor()
	agent := i.session(store.Agent{}).AgentID
	alice := i.principal("alice")
	i.service.TurnWith(t, i.sendAs(d, agent, alice).ID.String()).Tell("started", started)
	last := i.service.TurnWith(t, i.sendAs(d, agent, alice).ID.String())
	last.Tell("started", started)
	waits := func(sender store.Principal, holders int) store.Turn {
		t.Helper()
		turn := i.sendAs(d, agent, sender)
		if why, err := d.Waits(ctx, turn); err != nil || why.For != v1.WaitsForWorker || why.Limit != 0 || len(why.Holders) != holders {
			t.Fatalf("with both places taken: %+v, %v, want it to wait for a worker beside %d sessions of the sender's", why, err, holders)
		}
		return turn
	}
	if _, err := d.Cancel(ctx, waits(alice, 2).ID, alice.ID); err != nil {
		t.Fatal(err)
	}
	other := waits(i.principal("bob"), 0)
	last.Tell("finished", finished)
	i.service.TurnWith(t, other.ID.String()).Tell("started", started)
}

func TestSenderLimitAcrossSupervisors(t *testing.T) {
	t.Parallel()
	i := install(t, func(c *Config) { c.MaxActiveSessionsPerSender = 3 })
	i.service.Room(4)
	agent := i.session(store.Agent{}).AgentID
	first, _ := i.supervisor()
	second := New(i.config, i.service, storetest.Open(t, i.database), i.events, metrics.New(nil))
	i.start(second)
	send := func(d *Driver, subject string) store.Turn {
		t.Helper()
		turn, err := d.Accept(ctx, store.Submission{AgentID: agent, SessionID: uuid.Nil, Message: sent("hello"), Sender: i.principal(subject)})
		if err != nil {
			t.Fatal(err)
		}
		return turn
	}
	for range 3 {
		turn := send(first, "alice")
		i.service.TurnWith(t, turn.ID.String()).Tell("started", started)
	}
	extra := send(first, "alice")
	for range 3 {
		send(second, "alice")
	}
	other := send(second, "bob")
	for until := time.Now().Add(patience); i.turn(other.ID).State == store.TurnQueued; {
		if i.turn(extra.ID).State != store.TurnQueued {
			t.Fatal("Alice has a fourth session at work, and may have three")
		}
		if time.Now().After(until) {
			t.Fatal("Bob stayed queued behind Alice")
		}
		time.Sleep(5 * time.Millisecond)
	}
	r := i.service.TurnWith(t, other.ID.String())
	r.Tell("started", started)
	r.Tell("finished", finished)
	if i.ended(other.ID).State != store.TurnCompleted || i.turn(extra.ID).State != store.TurnQueued {
		t.Fatal("expected Bob to finish while Alice's fourth turn waits")
	}
}

// Only so many sessions are at work at once, whoever they are for and although the
// workers have room. One whose sandbox is still awake waits like any other.
func TestSessionLimit(t *testing.T) {
	t.Parallel()
	i := install(t, func(c *Config) { c.MaxActiveSessions, c.Idle = 2, time.Hour })
	i.service.Room(8)
	d, _ := i.supervisor()
	agent := i.session(store.Agent{}).AgentID
	alice := i.principal("alice")
	warm := &store.Session{AgentID: agent, Owner: store.Admin.ID}
	r := i.service.TurnWith(t, i.send(d, warm, "warm up").ID.String())
	r.Tell("started", started)
	r.Tell("finished", finished)
	i.eventually("its place is free", func() bool { active, err := i.store.ActiveSessions(ctx); return err == nil && active == 0 })

	first := i.service.TurnWith(t, i.sendAs(d, agent, store.Admin).ID.String())
	first.Tell("started", started)
	i.service.TurnWith(t, i.sendAs(d, agent, alice).ID.String()).Tell("started", started)
	waiting := []store.Turn{i.send(d, warm, "again"), i.sendAs(d, agent, alice)}
	for _, turn := range waiting {
		if why, err := d.Waits(ctx, turn); err != nil || why.For != v1.WaitsForAnyone || why.Limit != 2 || len(why.Holders) != 1 {
			t.Fatalf("with two sessions at work: %+v, %v, want it to wait beside the one of its sender's", why, err)
		}
	}
	// Once the queue is read a second time, all that was in it has been tried.
	for range 2 {
		read := d.lastDispatch.Load()
		d.Wake()
		i.eventually("the queue is read", func() bool { return d.lastDispatch.Load() > read })
	}
	queued := func(turn store.Turn) bool { return i.turn(turn.ID).State == store.TurnQueued }
	if !queued(waiting[0]) || !queued(waiting[1]) {
		t.Fatal("a third session is at work")
	}
	// The place that one leaves is for one of them, and the other waits on.
	first.Tell("finished", finished)
	i.eventually("one of them starts", func() bool { return !queued(waiting[0]) || !queued(waiting[1]) })
	next, last := waiting[0], waiting[1]
	if queued(next) {
		next, last = last, next
	}
	r = i.service.TurnWith(t, next.ID.String())
	r.Tell("started", started)
	if active, err := i.store.ActiveSessions(ctx); err != nil || active != 2 || !queued(last) {
		t.Fatalf("%d sessions are at work, %v, and the last one waits: %t", active, err, queued(last))
	}
	r.Tell("finished", finished)
	i.service.TurnWith(t, last.ID.String()).Tell("started", started)
}

// A turn that waits for a person leaves its place to whoever waits for one.
func TestSleepingTurnLeavesItsPlaceToAnyone(t *testing.T) {
	t.Parallel()
	i := install(t, func(c *Config) { c.MaxActiveSessions, c.Idle = 1, time.Hour })
	i.service.Room(4)
	i.service.KeepProcesses()
	d, _ := i.supervisor()
	agent := i.session(store.Agent{}).AgentID
	asked := i.sendAs(d, agent, store.Admin)
	a := i.service.TurnWith(t, asked.ID.String())
	a.Tell("started", started)
	a.Tell("approval.requested", asks)
	i.eventually("the turn waits for an answer", func() bool { return i.turn(asked.ID).WaitingSince != nil })
	b := i.service.TurnWith(t, i.sendAs(d, agent, i.principal("alice")).ID.String())
	b.Tell("started", started)
	if state := i.service.State(a.Sandbox); state != sandbox.Asleep {
		t.Fatalf("the sandbox of the turn that waits is %s", state)
	}
	b.Tell("finished", finished)
	i.answer(asked.ID, "1", nil)
	i.eventually("the answer is delivered", func() bool { return a.AnswerCount() > 0 })
}

// The worker of a turn that works can go away. The turn is still active while its sandbox moves,
// so nothing from the queue gets ahead of it.
func TestMovingTurnKeepsItsPlace(t *testing.T) {
	t.Parallel()
	i := install(t, func(c *Config) { c.MaxActiveSessions, c.Idle = 1, time.Hour })
	i.service.Room(4)
	i.service.KeepProcesses()
	d, _ := i.supervisor()
	agent := i.session(store.Agent{}).AgentID
	moved := i.sendAs(d, agent, store.Admin)
	a := i.service.TurnWith(t, moved.ID.String())
	a.Tell("started", started)
	i.eventually("it runs", func() bool { return i.turn(moved.ID).StartedAt != nil })
	waits := i.sendAs(d, agent, i.principal("alice"))
	i.service.Drain(a.Sandbox)
	d.evacuate(ctx)
	if active, err := i.store.ActiveSessions(ctx); err != nil || active != 1 {
		t.Errorf("%d sessions are active while the sandbox moves, %v, want 1", active, err)
	}
	i.eventually("its sandbox is on another worker", func() bool { return i.service.State(a.Sandbox) == sandbox.Running })
	a.Tell("finished", finished)
	if ended := i.ended(moved.ID); ended.State != store.TurnCompleted || i.turn(waits.ID).StartedAt != nil {
		t.Fatalf("the turn that moved ended as %+v, and the other started at %v", ended, i.turn(waits.ID).StartedAt)
	}
	b := i.service.TurnWith(t, waits.ID.String())
	b.Tell("started", started)
	b.Tell("finished", finished)
	i.ended(waits.ID)
}

func TestWorkspaceAndResumeShareWorkerPlaces(t *testing.T) {
	t.Parallel()
	i, d, session := runningSandbox(t)
	i.service.Room(2)
	i.config.MaxActiveSessionsPerSender, d.config.MaxActiveSessionsPerSender = 1, 1
	other := New(i.config, i.service, storetest.Open(t, i.database), i.events, metrics.New(nil))
	who := i.principal("alice")
	first, err := d.Workspace(ctx, session.ID, who.ID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := other.Workspace(ctx, session.ID, who.ID)
	if err != nil {
		first.Close()
		t.Fatal(err)
	}
	first.Close()
	next := i.sendAs(d, session.AgentID, who).SessionID
	_, _, err = other.usePlace(ctx, who.ID, next, "", true)
	second.Close()
	if !errors.Is(err, sandbox.ErrNoWorker) {
		t.Fatalf("resume beside the workspace that she may have: %v", err)
	}
	_, release, err := d.usePlace(ctx, who.ID, next, "", true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if ws, err := other.Workspace(ctx, session.ID, who.ID); !errors.Is(err, sandbox.ErrNoWorker) {
		if ws != nil {
			ws.Close()
		}
		t.Fatalf("workspace beside the session that she may have: %v", err)
	}
}

func (i *installation) sendAs(d *Driver, agent uuid.UUID, sender store.Principal) store.Turn {
	i.t.Helper()
	turn, err := d.Accept(ctx, store.Submission{AgentID: agent, Message: sent("new"), Sender: sender})
	if err != nil {
		i.t.Fatal(err)
	}
	return turn
}

func TestSleepingTurnReclaimsSenderPlace(t *testing.T) {
	t.Parallel()
	t.Run("same supervisor", func(t *testing.T) { reclaimSenderPlace(t, false) })
	t.Run("handoff", func(t *testing.T) { reclaimSenderPlace(t, true) })
}

func reclaimSenderPlace(t *testing.T, handoff bool) {
	i := install(t, func(c *Config) { c.MaxActiveSessionsPerSender = 1 })
	i.service.Room(2)
	i.service.KeepProcesses()
	d, stop := i.supervisor()
	agent := i.session(store.Agent{}).AgentID
	alice := i.principal("alice")
	first := i.sendAs(d, agent, alice)
	a := i.service.TurnWith(t, first.ID.String())
	a.Tell("started", started)
	a.Tell("approval.requested", asks)
	a.Tell("approval.requested", map[string]any{"id": "2", "options": asks["options"]})
	i.eventually("both approvals open", func() bool { return i.turn(first.ID).RecordedSeq == 3 })
	execution := i.turn(first.ID).ExecutionID
	second := i.sendAs(d, agent, alice)
	b := i.service.TurnWith(t, second.ID.String())
	b.Tell("started", started)
	b.Tell("approval.requested", asks)
	i.eventually("second turn waiting", func() bool { return i.turn(second.ID).WaitingSince != nil })
	idle, err := i.store.WaitingSandboxes(ctx, 8, alice.ID)
	if err != nil || len(idle) != 1 || idle[0].SessionID != second.SessionID || i.service.State(a.Sandbox) != sandbox.Asleep {
		t.Fatalf("expected only the second sandbox to be reclaimable: %v, %v", idle, err)
	}
	if handoff {
		stop()
		i.start(New(i.config, i.service, storetest.Open(t, i.database), i.events, metrics.New(nil)))
	}

	// The first answer needs a sandbox, while the second question is still open.
	i.answer(first.ID, "1", nil)
	i.eventually("first answer delivered", func() bool {
		if turn := i.turn(first.ID); turn.Quarantined || turn.EndedAt != nil {
			t.Fatalf("answers %d, quarantined %t, failure %v", a.AnswerCount(), turn.Quarantined, turn.Failure)
		}
		return a.AnswerCount() > 0
	})
	if id, option := a.Answered(t); id != "1" || option != "once" || i.service.State(b.Sandbox) != sandbox.Asleep {
		t.Fatalf("answer %s = %s, second sandbox %s", id, option, i.service.State(b.Sandbox))
	}
	a.Tell("approval.resolved", map[string]string{"id": "1", "outcome": "selected", "option_id": "once"})
	var s storetest.Record
	i.eventually("the answer is confirmed, and nothing is left to recover", func() bool {
		if s, err = storetest.ReadRecord(ctx, i.store, first.ID); err != nil {
			t.Fatal(err)
		}
		return s.Checkpoint.RecordedSeq == 4 && s.Clock.Deadline == nil
	})
	if s.Turn.ExecutionID != execution || i.service.Activations() != 2 ||
		s.Clock.Waiting == nil || len(s.Requests) != 2 || !s.Requests[0].Resolved || !s.Requests[1].Waiting() {
		t.Fatalf("lost the execution or its remaining question: %+v", s)
	}
}

func TestSleepingTurnReacquiresWorkerOnHandoff(t *testing.T) {
	t.Parallel()
	i := install(t, func(c *Config) { c.MaxActiveSessionsPerSender = 1 })
	i.service.Room(2)
	i.service.KeepProcesses()
	d, stop := i.supervisor()
	agent := i.session(store.Agent{}).AgentID
	alice := i.principal("alice")
	first := i.sendAs(d, agent, alice)
	g := i.service.TurnWith(t, first.ID.String())
	g.Tell("started", started)
	g.Tell("approval.requested", asks)
	i.eventually("waiting", func() bool { return i.turn(first.ID).WaitingSince != nil })
	execution := i.turn(first.ID).ExecutionID
	second := i.sendAs(d, agent, alice)
	active := i.service.TurnWith(t, second.ID.String())
	active.Tell("started", started)
	if i.sessionOf(first.SessionID).SandboxState != store.SandboxAsleep {
		t.Fatal("awake wait did not give up its place")
	}
	stop()
	d = New(i.config, i.service, storetest.Open(t, i.database), i.events, metrics.New(nil))
	i.start(d)
	i.answer(first.ID, "1", nil)
	probe := i.sendAs(d, agent, i.principal("bob"))
	other := i.service.TurnWith(t, probe.ID.String())
	other.Tell("started", started)
	if state := i.service.State(g.Sandbox); state != sandbox.Asleep {
		t.Fatalf("restored over the limit: %s", state)
	}
	active.Tell("finished", finished)
	i.ended(second.ID)
	if id, option := g.Answered(t); id != "1" || option != "once" {
		t.Fatal(id, option)
	}
	g.Tell("approval.resolved", map[string]string{"id": "1", "outcome": "selected", "option_id": "once"})
	g.Tell("finished", finished)
	other.Tell("finished", finished)
	for _, id := range []uuid.UUID{first.ID, probe.ID} {
		if ended := i.ended(id); ended.State != store.TurnCompleted {
			t.Fatal(ended.State)
		}
	}
	// A takeover may resend a command before its confirmation arrives.
	// Check the executions and committed resolution across both Supervisors.
	saved, err := storetest.ReadRecord(ctx, i.store, first.ID)
	if err != nil || execution == uuid.Nil || saved.Turn.ExecutionID != execution || len(i.service.Given()) != 3 ||
		len(saved.Requests) != 1 || !saved.Requests[0].Resolved || saved.Requests[0].AnswerMessageID == "" {
		t.Fatalf("handoff from %s: execution %s, given %v, requests %+v, error %v", execution, saved.Turn.ExecutionID, i.service.Given(), saved.Requests, err)
	}
	// Resolving a request moves the choice into the public approval item.
	var approval struct {
		Option string                     `json:"option_id"`
		Answer struct{ MessageID string } `json:"answer"`
	}
	if len(saved.Items) != 1 || json.Unmarshal(saved.Items[0].Item, &approval) != nil ||
		approval.Option != "once" || approval.Answer.MessageID != saved.Requests[0].AnswerMessageID {
		t.Fatalf("saved approval: %+v", saved.Items)
	}
}

// What a turn waits for follows from the places that its sender has left,
// also between the attempts to place it.
func TestWaitsForSenderOrWorker(t *testing.T) {
	t.Parallel()
	i := install(t, func(c *Config) { c.MaxActiveSessionsPerSender = 2 })
	i.service.Room(4)
	// Nothing dispatches by itself.
	d := New(i.config, i.service, i.store, i.events, metrics.New(nil))
	alice := i.principal("alice")
	agent := i.session(store.Agent{}).AgentID
	for n, want := range []string{v1.WaitsForWorker, v1.WaitsForWorker, v1.WaitsForSender} {
		turn, err := d.Accept(ctx, store.Submission{AgentID: agent, Message: sent("work"), Sender: alice})
		if err != nil {
			t.Fatal(err)
		}
		got, err := d.Waits(ctx, turn)
		if err != nil || got.For != want || (want == v1.WaitsForSender) != (len(got.Holders) == 2 && got.Limit == 2) {
			t.Fatalf("with %d places taken: %+v, %v", n, got, err)
		}
		if want == v1.WaitsForWorker {
			storetest.Dispatch(t, i.store)
			continue
		}
		// The limit is no reason once it is off.
		i.config.MaxActiveSessionsPerSender = 0
		unlimited := New(i.config, i.service, i.store, i.events, metrics.New(nil))
		if got, err := unlimited.Waits(ctx, turn); err != nil || got.For != v1.WaitsForWorker || got.Holders != nil {
			t.Fatalf("without a limit: %+v, %v", got, err)
		}
	}
}

func TestPlacementDoesNotHoldLocksAcrossCreate(t *testing.T) {
	t.Parallel()
	i, first, awake := runningSandboxAs(t, "bob")
	i.service.Room(2)
	blocked := blockedCreation{i.service, make(chan uuid.UUID, 1), make(chan struct{})}
	first.sandboxes = blocked
	alice, bob := i.principal("alice"), i.principal("bob")
	spare := i.idleAs(alice.ID)
	cold, err := first.Accept(ctx, store.Submission{AgentID: awake.AgentID, SessionID: uuid.Nil, Message: sent("cold"), Sender: alice})
	if err != nil {
		t.Fatal(err)
	}
	i.start(first)
	select {
	case <-blocked.called:
	case <-time.After(patience):
		t.Fatal("create did not start")
	}
	defer close(blocked.resume)
	other := New(i.config, i.service, storetest.Open(t, i.database), i.events, metrics.New(nil))
	timed, cancel := context.WithTimeout(ctx, placing/2)
	defer cancel()
	if token, err := other.store.ReserveWorkerPlace(timed, alice.ID, spare.ID, nil, store.Places{Own: 1}, time.Minute); token != uuid.Nil || !errors.Is(err, store.ErrWorkerLimit) {
		t.Fatal("reservation during create", token, err)
	}
	if _, err := other.Accept(timed, store.Submission{AgentID: awake.AgentID, SessionID: cold.SessionID, Message: sent("next"), Sender: alice}); err != nil {
		t.Fatal(err)
	}
	ready, err := first.Accept(timed, store.Submission{AgentID: awake.AgentID, SessionID: awake.ID, Message: sent("warm"), Sender: bob})
	if err != nil {
		t.Fatal(err)
	}
	r := i.service.TurnWith(t, ready.ID.String())
	r.Tell("started", started)
	r.Tell("finished", finished)
	if i.ended(ready.ID).State != store.TurnCompleted || i.turn(cold.ID).State != store.TurnQueued {
		t.Fatal("warm turn had to wait for placement")
	}
}

func TestClosedWorkspacesLeaveRoomAcrossSupervisors(t *testing.T) {
	t.Parallel()
	i := install(t, func(c *Config) { c.Sweep = Sweep })
	i.service.Room(4)
	a := i.driverWithLog(i.log)
	b := New(i.config, i.service, storetest.Open(t, i.database), i.events, metrics.New(nil))
	alice := i.principal("alice")
	bob := i.principal("bob")
	var sessions [4]uuid.UUID
	for j := range sessions {
		id := i.idle().ID
		if _, _, err := a.create(ctx, id, atespace, sandbox.Egress{}); err != nil {
			t.Fatal(err)
		}
		sessions[j] = id
	}
	agent := i.session(store.Agent{}).AgentID
	for pass := range 3 {
		for _, id := range sessions {
			ws, err := a.Workspace(ctx, id, alice.ID)
			if err != nil {
				t.Fatal(err)
			}
			ws.Close()
		}
		z, err := b.Accept(ctx, store.Submission{AgentID: agent, SessionID: uuid.Nil, Message: sent("probe"), Sender: bob})
		if err != nil {
			t.Fatal(err)
		}
		b.dispatch(t.Context())
		if i.turn(z.ID).State == store.TurnQueued {
			idle, err := b.store.IdleSandboxes(ctx, 4)
			t.Errorf("pass %d: Bob queued after Alice closed all four workspaces, reclaimable %d, error %v", pass, len(idle), err)
			if _, err := b.Cancel(ctx, z.ID, bob.ID); err != nil {
				t.Fatal(err)
			}
			continue
		}
		given := i.service.TurnWith(t, z.ID.String())
		given.Tell("started", started)
		given.Tell("finished", finished)
		if i.ended(z.ID).State != store.TurnCompleted {
			t.Fatal("probe did not complete")
		}
	}
}

// Whoever used a sandbox for a request keeps it, and gives it back at once,
// while that person's other requests wait for the database.
func TestReservationDuringBlockedRead(t *testing.T) {
	t.Parallel()
	i, d, session := runningSandbox(t)
	d.store = storetest.Open(t, i.database+"?pool_max_conns=4")
	alice := i.principal("alice")
	asked := store.ByPrincipal(ctx, alice.ID, time.Now)
	const lease = time.Second
	until := time.Now().Add(lease)
	token, err := d.store.ReserveWorkspace(asked, alice.ID, session.ID, session.SandboxUID, store.Places{Own: 4}, lease)
	if err != nil || token == uuid.Nil {
		t.Fatal(token, err)
	}
	waiting, release := storetest.Stall(t, i.database, "providers")
	read := make(chan error, 1)
	go func() {
		_, err := d.store.Providers(asked, uuid.Nil)
		read <- err
	}()
	for waiting() == 0 {
		time.Sleep(time.Millisecond)
	}
	p := keepReservation(asked, token, lease, until, d.store.RenewWorkerPlace)
	time.Sleep(lease + lease/5)
	if p.ctx.Err() != nil {
		t.Fatal("the reservation was lost")
	}
	if until, err := i.store.BeginSandboxSleep(ctx, session.ID, session.SandboxUID, time.Minute); err != nil || !until.IsZero() {
		t.Fatal("the sandbox can sleep while it is used", until, err)
	}
	start := time.Now()
	d.releasePlace(asked, p)
	if took := time.Since(start); took > time.Second {
		t.Errorf("gave it back after %v", took)
	}
	if until, err := i.store.BeginSandboxSleep(ctx, session.ID, session.SandboxUID, time.Minute); err != nil || until.IsZero() {
		t.Error("the sandbox is still in use", until, err)
	}
	release()
	if err := <-read; err != nil {
		t.Error(err)
	}
}

// Whoever needs room puts someone else's idle sandbox to sleep, and keeps it
// from its owner no longer than that takes. The database being busy with that
// person's other requests is no reason to.
func TestReclaimDuringBlockedRead(t *testing.T) {
	t.Parallel()
	i, d, session := runningSandbox(t)
	i.service.Room(1)
	d.store = storetest.Open(t, i.database+"?pool_max_conns=4")
	s := blockedSleep{i.service, make(chan string, 1), make(chan struct{})}
	d.sandboxes = s
	asked := store.ByPrincipal(ctx, i.principal("alice").ID, time.Now)
	made := make(chan bool, 1)
	go func() { made <- d.makeRoom(asked, session.ID) }()
	s.expect(t, session.Sandbox)
	waiting, release := storetest.Stall(t, i.database, "providers")
	read := make(chan error, 1)
	go func() {
		_, err := d.store.Providers(asked, uuid.Nil)
		read <- err
	}()
	for waiting() == 0 {
		time.Sleep(time.Millisecond)
	}
	close(s.reply)
	select {
	case room := <-made:
		if !room {
			t.Error("made no room")
		}
	case <-time.After(storeTimeout):
		t.Error("still puts the sandbox to sleep")
	}
	if used, err := i.store.UseSandbox(ctx, session.ID, session.SandboxUID, time.Second); err != nil || !used {
		t.Error("its owner cannot use the sandbox", err)
	}
	if state := i.sessionOf(session.ID).SandboxState; state != store.SandboxAsleep {
		t.Error("the sandbox is recorded", state)
	}
	release()
	if err := <-read; err != nil {
		t.Error(err)
	}
}
