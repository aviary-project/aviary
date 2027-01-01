package driver

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// template returns the template that the sandbox wakes from.
func (i *installation) template(name string) string {
	i.t.Helper()
	seen, err := i.service.Sandbox(ctx, name)
	if err != nil {
		i.t.Fatal(err)
	}
	return seen.Template
}

// of returns the template of the sandboxes that are defined so.
func (i *installation) of(defined store.Definition) string {
	return i.service.Template(sandbox.Definition{Image: defined.Image, Size: sandbox.Size(defined.Size)})
}

// sleeps puts the session's sandbox to sleep.
func (i *installation) sleeps(d *Driver, session *store.Session) {
	i.t.Helper()
	i.eventually("the sandbox sleeps", func() bool {
		seen := i.sessionOf(session.ID)
		if seen.SandboxState == store.SandboxAwake {
			_ = d.suspend(ctx, seen.ID, seen.Sandbox, seen.SandboxUID)
		}
		return i.sessionOf(session.ID).SandboxState == store.SandboxAsleep
	})
}

// A sandbox becomes what it is defined as when it wakes, whatever wakes it, and room is
// made for the size that it has then. One that is awake stays as it is.
func TestSandboxChangesAsItWakes(t *testing.T) {
	t.Parallel()
	for name, wake := range map[string]func(*installation, *Driver, store.Session){
		"for a turn": func(i *installation, d *Driver, session store.Session) {
			i.goesOn(i.send(d, &session, "hello"), session.Sandbox)
		},
		"for a person": func(i *installation, d *Driver, session store.Session) {
			workspace, err := d.Workspace(ctx, session.ID, store.Admin.ID)
			if err != nil {
				i.t.Fatal(err)
			}
			workspace.Close()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			i := install(t)
			smaller, _ := i.sized()
			i.service.Pool(sandbox.Size{CPU: 5000, Memory: 5 * gib})
			d := i.driverWithLog(i.log)
			session, idle := i.awakeAndIdle(d, smaller), i.awakeAndIdle(d, smaller)
			i.sleeps(d, &session)
			more := i.awakeAndIdle(d, smaller)
			former := i.template(session.Sandbox)
			i.resize("opencode", large)
			i.start(d)
			wake(i, d, session)
			if got := i.template(session.Sandbox); got == former {
				t.Errorf("woke from %s, as before", got)
			}
			if made, err := i.store.SandboxMade(ctx, session.ID); err != nil || made.MadeOf != (store.MadeOf{Name: "opencode", Size: store.Size(large)}) {
				t.Errorf("recorded %+v, %v, want the size %+v", made, err, large)
			}
			if i.service.State(idle.Sandbox) != sandbox.Asleep {
				t.Error("no room was made for the size that it has now")
			}
			if i.service.State(more.Sandbox) != sandbox.Running || i.template(more.Sandbox) != former {
				t.Error("one that was awake did not stay as it was")
			}
		})
	}
}

// What a snapshot keeps in memory goes on, so its sandbox changes only once
// nothing does: neither a turn that waits, nor background work whose worker went
// away, nor one whose snapshot is not stored.
func TestSandboxStaysAsItIsForNow(t *testing.T) {
	t.Parallel()
	t.Run("while its turn goes on", func(t *testing.T) {
		t.Parallel()
		i := install(t)
		d, _ := i.supervisor()
		session, turn, given, busy := i.asleep(d)
		former := i.template(given.Sandbox)
		i.define(renewed)
		i.answer(turn.ID, "1", nil)
		busy.Tell("finished", finished)
		if id, option := given.Answered(t); id != "1" || option != "once" {
			t.Fatal(id, option)
		}
		if got := i.template(given.Sandbox); got != former {
			t.Errorf("the turn goes on in %s, and began in %s", got, former)
		}
		given.Tell("approval.resolved", map[string]string{"id": "1", "outcome": "selected", "option_id": "once"})
		given.Tell("finished", finished)
		if ended := i.ended(turn.ID); ended.State != store.TurnCompleted {
			t.Fatalf("ended turn = %+v, %+v", ended, ended.Failure)
		}
		i.sleeps(d, session)
		i.goesOn(i.send(d, session, "next"), given.Sandbox)
		if got := i.template(given.Sandbox); got != i.of(renewed) {
			t.Errorf("the next turn runs in %s", got)
		}
	})
	t.Run("while its background work goes on", func(t *testing.T) {
		t.Parallel()
		b := install(t).background()
		d, leave := b.supervisor()
		b.prompt(d, func() { b.emit(1, "terminal.update", `{"terminalId":"job"}`) })
		leave()
		name := b.sandbox(b.session)
		former := b.template(name)
		b.service.Drain(name)
		d.evacuate(ctx)
		if state := b.service.State(name); state != sandbox.Asleep {
			t.Fatal("the evacuated sandbox is", state)
		}
		b.define(renewed)
		b.service.Slow(true)
		_, leave = b.supervisor()
		b.becomes(name, sandbox.Waking)
		leave()
		b.service.Slow(false)
		b.supervisor()
		b.becomes(name, sandbox.Running)
		if got := b.template(name); got != former {
			t.Errorf("the work goes on in %s, and began in %s", got, former)
		}
		b.eventually("the work is followed", func() bool { r := b.receiver(); return r.Busy && r.RecoverBy == nil })
	})
	t.Run("until its snapshot is stored", func(t *testing.T) {
		t.Parallel()
		i := install(t)
		d, _ := i.supervisor()
		session, name := i.used(d)
		former := i.template(name)
		i.service.HoldUploads()
		i.sleeps(d, session)
		i.define(renewed)
		i.goesOn(i.send(d, session, "two"), name)
		if got := i.template(name); got != former {
			t.Errorf("woke from %s although only its node had the snapshot", got)
		}
		i.sleeps(d, session)
		i.service.Upload(name)
		i.goesOn(i.send(d, session, "three"), name)
		if got := i.template(name); got != i.of(renewed) {
			t.Errorf("woke from %s once the snapshot was stored", got)
		}
	})
}

// A turn whose sandbox crashes whenever it starts fails soon, and says why. The next
// message does once the sandbox is put right.
func TestSandboxThatDoesNotStart(t *testing.T) {
	t.Parallel()
	for why, want := range map[string]store.Failure{
		"the image has no manifest": {Reason: store.FailureSandbox, Message: "the image has no manifest"},
		atMemoryLimit:               {Reason: store.FailureOutOfMemory, Message: "larger sandbox"},
	} {
		t.Run(want.Reason, func(t *testing.T) {
			t.Parallel()
			i := install(t)
			d, _ := i.supervisor()
			session, name := i.used(d)
			i.sleeps(d, session)
			i.service.Break(renewed.Image, why)
			i.define(renewed)
			woken, begun := i.service.Woken(name), time.Now()
			ended := i.ended(i.send(d, session, "two").ID)
			if !failed(ended, want.Reason) || !strings.HasSuffix(ended.Failure.Message, want.Message) {
				t.Errorf("ended turn = %+v, %+v", ended, ended.Failure)
			}
			// What its follower did not wake, as when the turn is placed, does not count.
			if tries := i.service.Woken(name) - woken; tries != 1+startAttempts || time.Since(begun) > d.config.MaxStartup/2 {
				t.Errorf("gave up after %d attempts and %v", tries, time.Since(begun))
			}
			i.define(opencode)
			i.goesOn(i.send(d, session, "three"), name)
		})
	}
}

// Substrate goes on waking a sandbox whose image does not come. One that was left so
// becomes what it is defined as by now, and one that nobody waits for gives its worker
// back.
func TestSandboxThatDoesNotGetToWake(t *testing.T) {
	t.Parallel()
	left := func(t *testing.T, i *installation) (*Driver, store.Session) {
		d := i.driverWithLog(i.log)
		agent, err := i.store.Agent(ctx, i.session(store.Agent{}).AgentID)
		if err != nil {
			t.Fatal(err)
		}
		session := i.awakeAndIdle(d, agent)
		i.leftWaking(d, &session, session.Sandbox)
		return d, session
	}
	t.Run("before it is put right", func(t *testing.T) {
		t.Parallel()
		i := install(t)
		d, session := left(t, i)
		i.define(renewed)
		i.start(d)
		i.goesOn(i.send(d, &session, "hello"), session.Sandbox)
		if got := i.template(session.Sandbox); got != i.of(renewed) {
			t.Errorf("the turn runs in %s", got)
		}
	})
	// That the former wake was given up on is no failed start, nor why the turn fails.
	t.Run("and does not start afterwards", func(t *testing.T) {
		t.Parallel()
		i := install(t)
		d, session := left(t, i)
		i.service.Break(renewed.Image, "the image has no manifest")
		i.define(renewed)
		woken := i.service.Woken(session.Sandbox)
		i.start(d)
		ended := i.ended(i.send(d, &session, "hello").ID)
		if tries := i.service.Woken(session.Sandbox) - woken; tries != startAttempts || !failed(ended, store.FailureSandbox) || !strings.HasSuffix(ended.Failure.Message, "no manifest") {
			t.Errorf("after %d attempts: %+v, %+v", tries, ended, ended.Failure)
		}
	})
	t.Run("while nobody waits for it", func(t *testing.T) {
		t.Parallel()
		// Long enough for the turn at the end on a busy computer.
		i := install(t, func(c *Config) { c.MaxStartup, c.CancelGrace = 3*time.Second, time.Second })
		d, session := left(t, i)
		i.service.Slow(true)
		i.start(d)
		i.becomes(session.Sandbox, sandbox.Asleep)
		i.service.Slow(false)
		i.goesOn(i.send(d, &session, "hello"), session.Sandbox)
	})
}

// What an agent names may not be there: turns fail at once and say what is missing, also
// in a sandbox that is awake, and go on once it is defined. The files stay open for people
// meanwhile, even in a sandbox that did not get to wake.
func TestUndefinedSandbox(t *testing.T) {
	t.Parallel()
	mine := store.Definition{Name: "mine", Image: opencode.Image, Size: opencode.Size}
	i := install(t)
	i.define(mine)
	d, _ := i.supervisor()
	session := i.session(store.Agent{Sandbox: "mine"})
	turn := i.send(d, session, "one")
	name := sandboxOf(session.ID)
	i.goesOn(turn, name)
	storetest.Drop(t, i.store, store.LockedSpace.DeleteSandbox, i.space, "mine")
	for _, in := range []*store.Session{session, i.session(store.Agent{Sandbox: "mine"})} {
		ended := i.ended(i.send(d, in, "two").ID)
		if !failed(ended, store.FailureUndefined) || ended.Failure.Message != "the agent's space has no sandbox named mine" {
			t.Errorf("ended turn = %+v, %+v", ended, ended.Failure)
		}
	}
	if made := i.service.Made(); len(made) != 1 {
		t.Errorf("made %d sandboxes, want that of the first session alone", len(made))
	}
	i.sleeps(d, session)
	i.service.Pool()
	woken := i.service.Woken(name)
	if ended := i.ended(i.send(d, session, "three").ID); !failed(ended, store.FailureUndefined) || i.service.Woken(name) != woken {
		t.Errorf("ended turn of a sandbox that sleeps = %+v, %+v, after %d wakes", ended, ended.Failure, i.service.Woken(name)-woken)
	}
	i.service.Room(0)
	i.leftWaking(d, session, name)
	seen, err := i.service.Sandbox(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	// A sweep can have given it up already.
	if err := i.service.GiveUp(ctx, seen); err != nil && !errors.Is(err, sandbox.ErrOperating) {
		t.Fatal(err)
	}
	i.becomes(name, sandbox.Asleep)
	workspace, err := d.Workspace(ctx, session.ID, store.Admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	workspace.Close()
	i.define(mine)
	i.goesOn(i.send(d, session, "four"), name)
}

// An upgrade that changes a built-in sandbox reaches the sessions that there are. What the
// space defines by its name comes before it, for as long as it does.
func TestBuiltinSandboxChanges(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, stop := i.supervisor()
	session, name := i.used(d)
	i.sleeps(d, session)
	stop()
	i.config.Builtins = map[string]store.Definition{"opencode": renewed}
	d, _ = i.supervisor()
	runsIn := func(when string, want store.Definition) {
		t.Helper()
		i.goesOn(i.send(d, session, when), name)
		if got := i.template(name); got != i.of(want) {
			t.Errorf("%s: the turn runs in %s, want %s", when, got, i.of(want))
		}
		i.sleeps(d, session)
	}
	runsIn("after the upgrade", renewed)
	mine := store.Definition{Name: "opencode", Image: opencode.Image, Size: store.Size(large)}
	i.define(mine)
	runsIn("with one of the space", mine)
	storetest.Drop(t, i.store, store.LockedSpace.DeleteSandbox, i.space, "opencode")
	runsIn("without it", renewed)
}

// A session follows its agent to another sandbox, also to one that is made of the same.
func TestAgentNamesAnotherSandbox(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, _ := i.supervisor()
	session, name := i.used(d)
	agent, err := i.store.Agent(ctx, session.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []store.Definition{
		{Name: "larger", Image: opencode.Image, Size: store.Size(large)}, {Name: "twin", Image: opencode.Image, Size: store.Size(large)},
		{Name: "newer", Image: renewed.Image, Size: store.Size(small)},
	} {
		i.define(to)
		agent.Sandbox = to.Name
		storetest.Put(t, i.store, store.LockedSpace.PutAgent, agent)
		i.sleeps(d, session)
		i.goesOn(i.send(d, session, to.Name), name)
		if made, err := i.store.SandboxMade(ctx, session.ID); err != nil || made.MadeOf != (store.MadeOf{Name: to.Name, Size: to.Size}) || made.Defined != to {
			t.Errorf("made of %+v, %v, want %+v", made, err, to)
		}
	}
}

// Once the installation takes images from fewer registries, turns that need another image
// fail at once and say so, also behind one that waits for a worker, and wake nothing for it. A
// session goes on with the sandbox that it has, also in another size, but has no forks.
func TestImageOfAnotherRegistry(t *testing.T) {
	t.Parallel()
	digest := "@sha256:" + strings.Repeat("0a", 32)
	ours := store.Definition{Name: "ours", Image: "ghcr.io/our-org/harness" + digest, Size: store.Size(small)}
	theirs := store.Definition{Name: "theirs", Image: "ghcr.io/their-org/harness" + digest, Size: store.Size(small)}
	i := install(t)
	i.define(ours)
	i.define(theirs)
	d, stop := i.supervisor()
	has := i.session(store.Agent{Sandbox: "theirs"})
	turn := i.send(d, has, "one")
	i.goesOn(turn, sandboxOf(has.ID))
	session, name := i.used(d)
	i.sleeps(d, has)
	i.sleeps(d, session)
	stop()
	i.config.Registries = sandbox.Registries{"ghcr.io/our-org"}
	theirs.Size = store.Size(large)
	i.define(theirs)
	d, _ = i.supervisor()
	i.goesOn(i.send(d, has, "two"), sandboxOf(has.ID))
	if got := i.template(sandboxOf(has.ID)); got != i.of(theirs) {
		t.Errorf("the session goes on in %s, want %s", got, i.of(theirs))
	}
	var why NotForked
	if _, err := d.Fork(ctx, has.ID, uuid.Nil, store.Admin, ""); !errors.As(err, &why) || !strings.Contains(err.Error(), "no sandbox images from ghcr.io/their-org/harness") {
		t.Errorf("a fork that would have the image: %v", err)
	}

	names := func(sandbox string) {
		t.Helper()
		agent, err := i.store.Agent(ctx, session.AgentID)
		if err != nil {
			t.Fatal(err)
		}
		agent.Sandbox = sandbox
		storetest.Put(t, i.store, store.LockedSpace.PutAgent, agent)
	}
	names("theirs")
	i.service.Pool()
	waits := i.send(d, i.session(store.Agent{}), "one")
	woken := i.service.Woken(name)
	for _, in := range []*store.Session{session, i.session(store.Agent{Sandbox: "theirs"})} {
		ended := i.ended(i.send(d, in, "three").ID)
		if !failed(ended, store.FailureImageNotAllowed) || !strings.Contains(ended.Failure.Message, "no sandbox images from ghcr.io/their-org/harness") {
			t.Errorf("ended turn = %+v, %+v", ended, ended.Failure)
		}
	}
	if i.service.Woken(name) != woken || i.turn(waits.ID).State != store.TurnQueued {
		t.Errorf("woke a sandbox %d times, want none, while a turn waits for a worker", i.service.Woken(name)-woken)
	}
	i.service.Room(0)
	i.goesOn(waits, sandboxOf(waits.SessionID))
	names("ours")
	i.goesOn(i.send(d, session, "four"), name)
}

// No worker holds a sandbox that is larger than each of them. Without workers, nobody
// knows what that is.
func TestFits(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.service.Pool(sandbox.Size{CPU: 4000, Memory: 2 * gib}, sandbox.Size{CPU: 1000, Memory: 8 * gib})
	d := i.driverWithLog(i.log)
	for _, test := range []struct {
		size store.Size
		why  string
	}{
		{store.Size{CPU: 4000, Memory: 2 * gib}, ""},
		{store.Size{CPU: 1000, Memory: 8 * gib}, ""},
		{store.Size{CPU: 2000, Memory: 4 * gib}, "no worker is as large as the sandbox: they have up to 4 CPU and 8Gi of memory"},
	} {
		why := ""
		if err := d.Fits(ctx)(test.size); err != nil {
			why = err.Error()
		}
		if why != test.why {
			t.Errorf("%+v: %q, want %q", test.size, why, test.why)
		}
	}
	i.service.Pool()
	if err := d.Fits(ctx)(store.Size(large)); err != nil {
		t.Error("without workers:", err)
	}
}

// A sandbox in whose image no harness can run gets no turn, which says why. The session goes
// on once the image is right.
func TestUnfitImage(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, _ := i.supervisor()
	const why = "the sandbox's image runs as root"
	i.service.Unfit(why)
	session := i.session(store.Agent{})
	ended := i.ended(i.send(d, session, "one").ID)
	if !failed(ended, store.FailureSandbox) || ended.Failure.Message != why || ended.StartedAt != nil {
		t.Errorf("ended turn = %+v, %+v", ended, ended.Failure)
	}
	name := sandboxOf(session.ID)
	i.becomes(name, sandbox.Asleep)
	i.service.Unfit("")
	i.goesOn(i.send(d, session, "two"), name)
}

// The sandbox of a turn that failed to start sleeps, so that the next one wakes it
// with whatever was put right meanwhile. One that a person uses stays awake.
func TestSandboxOfAFailedStart(t *testing.T) {
	t.Parallel()
	for name, used := range map[string]bool{"nobody uses it": false, "a person uses it": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			i := install(t)
			d, _ := i.supervisor()
			session, sandboxName := i.used(d)
			if used {
				workspace, err := d.Workspace(ctx, session.ID, store.Admin.ID)
				if err != nil {
					t.Fatal(err)
				}
				defer workspace.Close()
			}
			turn := i.send(d, session, "two")
			i.service.Turn(t).Tell("failed", store.Failure{Reason: store.FailureResume, Message: "Internal error"})
			if ended := i.ended(turn.ID); !failed(ended, store.FailureResume) {
				t.Fatalf("ended turn = %+v, %+v", ended, ended.Failure)
			}
			if used {
				time.Sleep(3 * d.config.Sweep)
				if state := i.service.State(sandboxName); state != sandbox.Running {
					t.Error("the sandbox under the person's hands is", state)
				}
				return
			}
			i.becomes(sandboxName, sandbox.Asleep)
			i.define(renewed)
			i.goesOn(i.send(d, session, "three"), sandboxName)
			if got := i.template(sandboxName); got != i.of(renewed) {
				t.Errorf("the next turn runs in %s", got)
			}
		})
	}
}
