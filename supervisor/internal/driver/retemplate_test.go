package driver

import (
	"strings"
	"testing"
	"time"

	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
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

// A sandbox gets what its harness is configured with when it wakes, whatever wakes
// it, and room is made for the size that it has then. One that is awake stays as it
// is.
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
			if got, want := i.template(session.Sandbox), i.service.Template("opencode"); got != want || got == former {
				t.Errorf("woke from %s, want %s", got, want)
			}
			if made, err := i.store.SandboxMade(ctx, session.ID); err != nil || sandbox.Size(made.Size) != large {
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
		i.service.Configure("opencode", "")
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
		if got := i.template(given.Sandbox); got != i.service.Template("opencode") {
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
		b.service.Configure("opencode", "")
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
		i.service.Configure("opencode", "")
		i.goesOn(i.send(d, session, "two"), name)
		if got := i.template(name); got != former {
			t.Errorf("woke from %s although only its node had the snapshot", got)
		}
		i.sleeps(d, session)
		i.service.Upload(name)
		i.goesOn(i.send(d, session, "three"), name)
		if got := i.template(name); got != i.service.Template("opencode") {
			t.Errorf("woke from %s once the snapshot was stored", got)
		}
	})
}

// A turn whose sandbox crashes whenever it starts fails soon, and says why. The next
// message does once the harness is put right.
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
			i.service.Configure("opencode", why)
			woken, begun := i.service.Woken(name), time.Now()
			ended := i.ended(i.send(d, session, "two").ID)
			if !failed(ended, want.Reason) || !strings.HasSuffix(ended.Failure.Message, want.Message) {
				t.Errorf("ended turn = %+v, %+v", ended, ended.Failure)
			}
			// What its follower did not wake, as when the turn is placed, does not count.
			if tries := i.service.Woken(name) - woken; tries != 1+startAttempts || time.Since(begun) > d.config.MaxStartup/2 {
				t.Errorf("gave up after %d attempts and %v", tries, time.Since(begun))
			}
			i.service.Configure("opencode", "")
			i.goesOn(i.send(d, session, "three"), name)
		})
	}
}

// Substrate goes on waking a sandbox whose image does not come. One that was left so
// takes what its harness has by now, and one that nobody waits for gives its worker
// back. It wakes again even if its harness is not configured any more.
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
	t.Run("before its harness is put right", func(t *testing.T) {
		t.Parallel()
		i := install(t)
		d, session := left(t, i)
		i.service.Configure("opencode", "")
		i.start(d)
		i.goesOn(i.send(d, &session, "hello"), session.Sandbox)
		if got := i.template(session.Sandbox); got != i.service.Template("opencode") {
			t.Errorf("the turn runs in %s", got)
		}
	})
	// That the former wake was given up on is no failed start, nor why the turn fails.
	t.Run("and does not start afterwards", func(t *testing.T) {
		t.Parallel()
		i := install(t)
		d, session := left(t, i)
		i.service.Configure("opencode", "the image has no manifest")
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
		i.service.Forget("opencode")
		i.service.Slow(false)
		i.goesOn(i.send(d, &session, "hello"), session.Sandbox)
	})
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
			i.service.Configure("opencode", "")
			i.goesOn(i.send(d, session, "three"), sandboxName)
			if got := i.template(sandboxName); got != i.service.Template("opencode") {
				t.Errorf("the next turn runs in %s", got)
			}
		})
	}
}
