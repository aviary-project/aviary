package driver

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aviary/supervisor/internal/metrics"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// bootedAt returns when the session's sandbox booted, as it is recorded.
func (i *installation) bootedAt(session *store.Session) time.Time {
	i.t.Helper()
	made, err := i.store.SandboxMade(ctx, session.ID)
	if err != nil {
		i.t.Fatal(err)
	}
	return made.BootedAt
}

// A sandbox that restarts boots anew as what it is defined as by now, also if that is what
// it was, and is awake then. A command of a person in it does not keep it from that.
func TestRestart(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, _ := i.supervisor()
	session, name := i.used(d)
	booted := i.bootedAt(session)
	if booted.IsZero() {
		t.Fatal("nobody recorded when the sandbox booted")
	}
	restart := func(when string, want store.Definition) {
		t.Helper()
		workspace, err := d.Workspace(ctx, session.ID, store.Admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer workspace.Close()
		if err := d.Restart(ctx, session.ID, store.Admin.ID); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		seen, err := i.service.Sandbox(ctx, name)
		if err != nil || seen.State != sandbox.Running || !i.service.Follows(seen, sandbox.Definition{Image: want.Image, Size: sandbox.Size(want.Size)}) {
			t.Errorf("%s: %+v, %v, want it awake as %+v", when, seen, err, want)
		}
		if at := i.bootedAt(session); !at.After(booted) {
			t.Errorf("%s: it booted at %v, and before at %v", when, at, booted)
		} else {
			booted = at
		}
		i.goesOn(i.send(d, session, when), name)
	}
	restart("as it was", opencode)
	larger := store.Definition{Name: "opencode", Image: opencode.Image, Size: store.Size(large)}
	i.define(larger)
	restart("in another size", larger)
	i.sleeps(d, session)
	restart("while it sleeps", larger)

	// Without room it has restarted all the same, and boots once it wakes.
	i.service.Pool()
	i.define(opencode)
	if err := d.Restart(ctx, session.ID, store.Admin.ID); err != nil {
		t.Fatal("without room:", err)
	}
	if made, err := i.store.SandboxMade(ctx, session.ID); err != nil || !made.BootedAt.IsZero() || made.Size != opencode.Size || i.service.State(name) != sandbox.Asleep {
		t.Errorf("without room: made as %+v, %v, want it to have the size of its definition, and no boot yet", made, err)
	}
	i.service.Pool(large)
	i.goesOn(i.send(d, session, "with room"), name)
	if at := i.bootedAt(session); !at.After(booted) {
		t.Errorf("with room again: it booted at %v, and before at %v", at, booted)
	}
	if made := i.service.Made(); len(made) != 1 {
		t.Errorf("made %d sandboxes, want one", len(made))
	}
}

// unsteady tells nothing of the first time that a sandbox sleeps, nor of the first time that
// it goes to another template, as if the connection broke then, and does not wake it the first
// time after that.
type unsteady struct {
	Sandboxes
	slept, moved, woken atomic.Bool
}

func (s *unsteady) Resume(ctx context.Context, name string) (sandbox.Sandbox, error) {
	if s.moved.Load() && !s.woken.Swap(true) {
		return sandbox.Sandbox{}, errors.New("unavailable")
	}
	return s.Sandboxes.Resume(ctx, name)
}

func (s *unsteady) Suspend(ctx context.Context, name string, durable bool) (sandbox.Sandbox, error) {
	seen, err := s.Sandboxes.Suspend(ctx, name, durable)
	if !s.slept.Swap(true) {
		return sandbox.Sandbox{}, errors.New("unavailable")
	}
	return seen, err
}

func (s *unsteady) Retemplate(ctx context.Context, seen sandbox.Sandbox, of sandbox.Definition, anew bool) (sandbox.Sandbox, error) {
	seen, err := s.Sandboxes.Retemplate(ctx, seen, of, anew)
	if !s.moved.Swap(true) {
		return sandbox.Sandbox{}, errors.New("unavailable")
	}
	return seen, err
}

// A step that fails is taken again, and one that crashed is reverted: people restart just
// what does not go on.
func TestRestartGoesOn(t *testing.T) {
	t.Parallel()
	i := install(t)
	service := &unsteady{Sandboxes: i.service}
	d := New(i.config, service, i.store, i.events, metrics.New(nil))
	leave := i.start(d)
	session, name := i.used(d)
	if err := d.Restart(ctx, session.ID, store.Admin.ID); err != nil || !service.woken.Load() || !i.bootedAt(session).IsZero() {
		t.Fatalf("over an unsteady connection: %v, want it restarted and asleep", err)
	}
	// So does one that is asked for as the Supervisor stops.
	leave()
	if err := d.Restart(ctx, session.ID, store.Admin.ID); err != nil || i.service.State(name) != sandbox.Running {
		t.Fatalf("as the Supervisor stops: %v", err)
	}
	d, _ = i.supervisor()
	i.service.Crash(name, "out of memory")
	if err := d.Restart(ctx, session.ID, store.Admin.ID); err != nil {
		t.Fatal("after a crash:", err)
	}
	i.goesOn(i.send(d, session, "two"), name)
	if _, err := i.service.Suspend(ctx, name, false); err != nil {
		t.Fatal(err)
	}
	if err := i.service.Delete(ctx, name, ""); err != nil {
		t.Fatal(err)
	}
	if err := d.Restart(ctx, session.ID, store.Admin.ID); !errors.Is(err, ErrNoSandbox) {
		t.Errorf("of a sandbox that is gone: %v", err)
	}
}

// One that wakes from a snapshot that only its node has does not lose it: it wakes, and
// sleeps again until its next snapshot is stored. It restarts then even if whoever asked for
// that does not wait any more.
func TestRestartKeepsTheSnapshot(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, _ := i.supervisor()
	session, name := i.used(d)
	booted := i.bootedAt(session)
	i.service.HoldUploads()
	i.leftWaking(d, session, name)
	restarted := make(chan error, 1)
	asks, leave := context.WithCancel(ctx)
	defer leave()
	go func() { restarted <- d.Restart(asks, session.ID, store.Admin.ID) }()
	i.becomes(name, sandbox.Asleep)
	select {
	case err := <-restarted:
		t.Fatalf("restarted before the snapshot was stored: %v", err)
	case <-time.After(3 * d.config.Sweep):
	}
	leave()
	if err := <-restarted; !errors.Is(err, context.Canceled) {
		t.Fatal("the request ended with", err)
	}
	i.service.Upload(name)
	i.eventually("the sandbox boots anew", func() bool { return i.bootedAt(session).After(booted) })
	i.goesOn(i.send(d, session, "two"), name)

	// It is left asleep to be stored if that takes too long, and the reason tells of it.
	short, done := context.WithTimeout(ctx, 100*time.Millisecond)
	defer done()
	err := d.bootAnew(short, i.sessionOf(session.ID), store.MadeOf{}, sandbox.Definition{Image: opencode.Image, Size: sandbox.Size(opencode.Size)})
	if !errors.Is(err, ErrNotRestarted) || !errors.Is(err, errStoring) || i.service.State(name) != sandbox.Asleep {
		t.Errorf("while its snapshot is not stored: %v", err)
	}
}

// What cannot be moved goes on as it was, with its background work, and what can loses it
// only then. Nobody wakes the sandbox meanwhile.
func TestRestartWithBackgroundWork(t *testing.T) {
	t.Parallel()
	b := install(t).background()
	d, _ := b.supervisor()
	b.prompt(d, func() { b.emit(1, "terminal.update", `{"terminalId":"job"}`) })
	name, booted := b.sandbox(b.session), b.bootedAt(b.session)
	open, err := b.store.OpenWork(ctx, b.session.ID)
	if err != nil || len(open) != 1 {
		t.Fatalf("%d pieces of work go on, %v, want one", len(open), err)
	}
	work := func() store.Work {
		t.Helper()
		read, err := b.store.Work(ctx, b.session.ID, open[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return read
	}

	b.service.Refuse(true)
	if err := d.Restart(ctx, b.session.ID, store.Admin.ID); !errors.Is(err, ErrNotRestarted) {
		t.Fatal("a template that is refused:", err)
	}
	// The stream of its events has closed as it fell asleep.
	b.events <- ""
	b.becomes(name, sandbox.Running)
	b.emit(1, "terminal.update", `{"terminalId":"job","command":"make"}`)
	b.eventually("its work goes on", func() bool { return work().Title == "make" })
	if at := b.bootedAt(b.session); !at.Equal(booted) {
		t.Errorf("it booted at %v, want %v as before", at, booted)
	}
	b.service.Refuse(false)

	b.service.HoldUploads()
	restarted := make(chan error, 1)
	go func() { restarted <- d.Restart(ctx, b.session.ID, store.Admin.ID) }()
	b.becomes(name, sandbox.Asleep)
	b.events <- ""
	woken := b.service.Woken(name)
	time.Sleep(3 * d.config.Sweep)
	if b.service.State(name) != sandbox.Asleep || b.service.Woken(name) != woken {
		t.Error("something woke the sandbox before its snapshot was stored")
	}
	if goesOn := work(); goesOn.EndedAt != nil {
		t.Errorf("the work ended before the sandbox could go: %+v", goesOn)
	}
	b.service.Upload(name)
	if err := <-restarted; err != nil {
		t.Fatal(err)
	}
	b.settled()
	if ended := work(); ended.EndedAt == nil || ended.StopReason != store.StopRestarted {
		t.Errorf("the work is %+v, want it ended by the restart", ended)
	}
	if !b.bootedAt(b.session).After(booted) || b.service.State(name) != sandbox.Running {
		t.Error("the sandbox did not boot anew")
	}
}

// A turn keeps its sandbox, and a session without one has none to restart.
func TestRestartRefused(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(d, session, "one")
	given := i.service.Turn(t)
	given.Tell("started", started)
	was := i.template(given.Sandbox)
	if err := d.Restart(ctx, session.ID, store.Admin.ID); !errors.Is(err, store.ErrSessionBusy) || i.service.State(given.Sandbox) != sandbox.Running {
		t.Errorf("while a turn runs: %v", err)
	}
	given.Tell("finished", finished)
	i.ended(turn.ID)
	agent, err := i.store.Agent(ctx, session.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	// Refused as it was about to go, it is awake again.
	i.service.Refuse(true)
	if err := d.Restart(ctx, session.ID, store.Admin.ID); !errors.Is(err, ErrNotRestarted) || i.service.State(given.Sandbox) != sandbox.Running {
		t.Errorf("as a template that is refused: %v, and it is %s", err, i.service.State(given.Sandbox))
	}
	i.service.Refuse(false)
	agent.Sandbox = "mine"
	storetest.Put(t, i.store, store.LockedSpace.PutAgent, agent)
	if err := d.Restart(ctx, session.ID, store.Admin.ID); !errors.Is(err, ErrNotRestarted) || !errors.Is(err, errNoSandbox) || i.template(given.Sandbox) != was {
		t.Errorf("as what the space does not have: %v", err)
	}
	if err := d.Restart(ctx, i.idle().ID, store.Admin.ID); !errors.Is(err, ErrNoSandbox) {
		t.Errorf("without a sandbox: %v", err)
	}
}

// One that does not start is put right with its definition: it restarts from wherever it
// got stuck, and says when it still does not start.
func TestRestartOfOneThatDoesNotStart(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, _ := i.supervisor()
	session, name := i.used(d)
	i.sleeps(d, session)
	i.service.Break(renewed.Image, "the image has no manifest")
	i.define(renewed)
	if ended := i.ended(i.send(d, session, "two").ID); !failed(ended, store.FailureSandbox) {
		t.Fatalf("ended turn = %+v, %+v", ended, ended.Failure)
	}
	if err := d.Restart(ctx, session.ID, store.Admin.ID); !errors.Is(err, sandbox.ErrCrashed) || !strings.Contains(err.Error(), "the image has no manifest") {
		t.Errorf("with an image that is not there: %v, want why", err)
	}
	i.define(opencode)
	if err := d.Restart(ctx, session.ID, store.Admin.ID); err != nil {
		t.Fatal(err)
	}
	i.goesOn(i.send(d, session, "three"), name)

	// Nothing answers for the image, so the wake never ends.
	i.leftWaking(d, session, name)
	i.service.Slow(false)
	if err := d.Restart(ctx, session.ID, store.Admin.ID); err != nil {
		t.Fatal("from a wake that nobody waits for:", err)
	}
	i.goesOn(i.send(d, session, "four"), name)
}

// A session has its own size in place of its agent's from the next time that its sandbox
// wakes, whichever sandbox the agent names, until it has none again.
func TestSizeOfASession(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, _ := i.supervisor()
	session, name := i.used(d)
	another := i.session(store.Agent{})
	wakesIn := func(when string, want store.Definition) {
		t.Helper()
		_, next, err := d.SandboxOf(ctx, session.ID)
		if err != nil || *next != (store.MadeOf{Name: want.Name, Size: want.Size}) {
			t.Errorf("%s: it is to be %+v, %v, want %+v", when, next, err, want)
		}
		i.sleeps(d, session)
		i.goesOn(i.send(d, session, when), name)
		if got := i.template(name); got != i.of(want) {
			t.Errorf("%s: the turn runs in %s, want %s", when, got, i.of(want))
		}
	}
	resize := func(own store.Size) {
		t.Helper()
		if err := i.store.ResizeSession(ctx, session.ID, own); err != nil {
			t.Fatal(err)
		}
	}
	mine := opencode
	mine.Size.Memory = large.Memory
	resize(store.Size{Memory: large.Memory})
	wakesIn("with more memory than the built-in one", mine)
	mine = renewed
	mine.Size = store.Size(large)
	i.define(renewed)
	resize(store.Size(large))
	wakesIn("with a size in place of the space's", mine)
	resize(store.Size{})
	wakesIn("as its agent has it", renewed)
	turn := i.send(d, another, "one")
	i.goesOn(turn, sandboxOf(another.ID))
	if got := i.template(sandboxOf(another.ID)); got != i.of(renewed) {
		t.Errorf("another session of the space runs in %s, want %s", got, i.of(renewed))
	}
}
