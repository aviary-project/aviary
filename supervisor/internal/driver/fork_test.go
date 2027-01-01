package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/objects/objectstest"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// forkable starts a driver with a session whose first message names a file, and which has
// answered that.
func (i *installation) forkable() (d *Driver, session *store.Session, name string, files *objectstest.Server) {
	i.t.Helper()
	files = objectstest.New(i.t)
	i.config.Objects, i.config.MaxFileBytes = files.Store(i.t, "s3://files/"), 1024
	d, _ = i.supervisor()
	session = i.session(store.Agent{})
	agent, err := i.store.Agent(ctx, session.AgentID)
	if err != nil {
		i.t.Fatal(err)
	}
	file, err := d.CreateFile(ctx, agent, "notes.txt", "text/plain", 5, store.Admin.ID)
	if err != nil {
		i.t.Fatal(err)
	}
	if err := d.WriteFile(ctx, file, strings.NewReader("notes")); err != nil {
		i.t.Fatal(err)
	}
	turn, err := d.Accept(ctx, store.Submission{
		AgentID: agent.ID, Sender: store.Admin, Files: []uuid.UUID{file.ID},
		Message: json.RawMessage(`{"role":"ROLE_USER","parts":[{"text":"Read it."},{"url":"` + FilePath + file.ID.String() + `"}]}`),
	})
	if err != nil {
		i.t.Fatal(err)
	}
	session.ID = turn.SessionID
	i.goesOn(turn, sandboxOf(session.ID))
	return d, session, sandboxOf(session.ID), files
}

// forks counts the sessions beside the one, which nobody may see before they are whole.
func (i *installation) forks(of *store.Session) int {
	i.t.Helper()
	sessions, err := i.store.SessionsWithSandbox(ctx)
	if err != nil {
		i.t.Fatal(err)
	}
	delete(sessions, sandboxOf(of.ID))
	return len(sessions)
}

// expire has what unfinished forks were made with removed, as after leftover, and waits until
// that many tags are left: the driver, which runs, may have taken it up a moment before.
func (i *installation) expire(d *Driver, tags int) {
	i.t.Helper()
	storetest.Exec(i.t, i.database, "update session_cleanup set retry_at = now()")
	d.cleanSessions(ctx, nil)
	i.eventually(fmt.Sprintf("the number of tags is %d", tags), func() bool { return len(i.service.Tags()) == tags })
}

var fileNamed = regexp.MustCompile(FilePath + "([0-9a-f-]{36})")

// filesOf returns the files that the messages of the session name.
func (i *installation) filesOf(session uuid.UUID) (files []store.File) {
	i.t.Helper()
	cards, err := i.store.Cards(ctx, session, 1<<30, 100, nil)
	if err != nil {
		i.t.Fatal(err)
	}
	for _, card := range cards {
		for _, named := range fileNamed.FindAllStringSubmatch(string(card.Message), -1) {
			file, err := i.store.File(ctx, uuid.MustParse(named[1]))
			if err != nil {
				i.t.Fatal(err)
			}
			files = append(files, file)
		}
	}
	return files
}

// turnsOf returns the IDs of the session's turns.
func (i *installation) turnsOf(session uuid.UUID) (turns []uuid.UUID) {
	i.t.Helper()
	cards, err := i.store.Cards(ctx, session, 1<<30, 100, nil)
	if err != nil {
		i.t.Fatal(err)
	}
	for _, card := range slices.Backward(cards) {
		turns = append(turns, card.ID)
	}
	return turns
}

// A fork goes on in a sandbox of its own, and so does the session, whichever comes first. The
// tag that it was made with stays until the fork has a snapshot of its own that outlives its
// node.
func TestFork(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, session, name, files := i.forkable()
	i.service.HoldUploads()
	forked, err := d.Fork(ctx, session.ID, uuid.Nil, store.Admin, "")
	if err != nil {
		t.Fatal(err)
	}
	fork := sandboxOf(forked.ID)
	if forked.Sandbox != fork || forked.SandboxUID != i.service.UID(fork) || forked.SandboxState != store.SandboxAsleep || i.service.State(fork) != sandbox.Asleep {
		t.Fatalf("forked %+v, and its sandbox is %s", forked, i.service.State(fork))
	}
	if i.service.State(name) != sandbox.Asleep || i.sessionOf(session.ID).SandboxState != store.SandboxAsleep {
		t.Errorf("the sandbox of the session is %s", i.service.State(name))
	}
	if its := i.service.Made()[fork]; len(its.Egress.Hosts) == 0 {
		t.Errorf("the fork may connect to %+v, as nothing has set yet", its.Egress)
	}
	copied := i.filesOf(forked.ID)
	if len(copied) != 1 || *copied[0].SessionID != forked.ID || copied[0].ID == i.filesOf(session.ID)[0].ID {
		t.Fatalf("the fork names the files %+v", copied)
	}
	if stored, found := files.Object("files", fileKey(i.space, copied[0].ID)); !found || string(stored) != "notes" {
		t.Errorf("the copy of the file has %q, %t", stored, found)
	}

	cleaned := func(when string, tags int) {
		t.Helper()
		i.expire(d, tags)
		if i.service.UID(fork) != forked.SandboxUID {
			t.Errorf("%s: the fork's sandbox is %q, want %q", when, i.service.UID(fork), forked.SandboxUID)
		}
	}
	cleaned("before it woke", 1)
	i.goesOn(i.send(d, &forked, "two"), fork)
	cleaned("while it is awake", 1)
	i.service.Crash(fork, "it broke")
	i.eventually("the crash is over", func() bool { return i.service.State(fork) == sandbox.Asleep })
	i.eventually("that is recorded", func() bool { return i.sessionOf(forked.ID).SandboxState == store.SandboxAsleep })
	cleaned("back where it was made", 1)
	i.goesOn(i.send(d, &forked, "three"), fork)
	i.sleeps(d, &forked)
	cleaned("while only its node has what it sleeps with", 1)
	i.service.Upload(fork)
	cleaned("once that is stored", 0)
	i.goesOn(i.send(d, session, "two"), name)
	i.goesOn(i.send(d, &forked, "four"), fork)
}

// The harness of a fork is told with the first message to go back to the turn that the fork
// goes on from. There is no fork if it cannot.
func TestForkAtATurn(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, session, name, files := i.forkable()
	first := i.turnsOf(session.ID)[0]
	i.goesOn(i.send(d, session, "two"), name)
	i.goesOn(i.send(d, session, "three"), name)
	kept := len(files.Keys("files", ""))
	forked, err := d.Fork(ctx, session.ID, first, store.Admin, "")
	if err != nil {
		t.Fatal(err)
	}
	if turns, copied := i.turnsOf(forked.ID), len(files.Keys("files", ""))-kept; len(turns) != 1 || copied != 1 {
		t.Errorf("the fork has %d turns and %d files, want 1 of each", len(turns), copied)
	}
	for _, seq := range []int{4, 5} {
		turn := i.send(d, &forked, "another two")
		if given := i.goesOn(turn, sandboxOf(forked.ID)); turn.Seq != seq || !slices.Equal(given.Replaced, [][2]int{{2, 3}}) {
			t.Errorf("the harness is to forget %v before turn %d, want 2 and 3 before turn %d", given.Replaced, turn.Seq, seq)
		}
	}

	storetest.Exec(t, i.database, "update turns set replaceable = false where session_id = $1", session.ID)
	if _, err := d.Fork(ctx, session.ID, first, store.Admin, ""); !errors.Is(err, NotForked("the agent cannot go back to that turn")) {
		t.Errorf("fork at a turn that the harness cannot go back to: %v", err)
	}
	if _, err := d.Fork(ctx, session.ID, i.turnsOf(forked.ID)[0], store.Admin, ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("fork at a turn of another session: %v", err)
	}
	if i.forks(session) != 1 {
		t.Errorf("there are %d forks", i.forks(session))
	}
}

// A fork of a fork that has never woken needs nothing of that, and one that ends before it
// ever woke leaves nothing.
func TestForkOfAFork(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, session, _, _ := i.forkable()
	first, err := d.Fork(ctx, session.ID, uuid.Nil, store.Admin, "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.Fork(ctx, first.ID, uuid.Nil, store.Admin, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.EndSession(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	i.expire(d, 1)
	if got := i.service.Tags(); !slices.Equal(got, []string{sandboxOf(second.ID)}) || i.service.UID(sandboxOf(first.ID)) != "" {
		t.Fatalf("the tags are %v, want that of the second fork alone", got)
	}
	i.goesOn(i.send(d, &second, "two"), sandboxOf(second.ID))
	for _, id := range []uuid.UUID{first.ID, second.ID} {
		if _, err := d.EndSession(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := d.DeleteSession(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	i.expire(d, 0)
	if got := i.service.Made(); len(got) != 1 {
		t.Errorf("the sandboxes %v are left", got)
	}
}

// Wherever making a fork is cut short, nobody sees it, the session goes on as before, and
// what was made by then is removed later, but not while it could still be finished.
func TestForkCutShort(t *testing.T) {
	t.Parallel()
	for what, cut := range map[string]func(*installation, *Driver, *objectstest.Server){
		"before the tag":                func(i *installation, _ *Driver, _ *objectstest.Server) { i.service.Interrupt("Tag", false) },
		"after the tag":                 func(i *installation, _ *Driver, _ *objectstest.Server) { i.service.Interrupt("Tag", true) },
		"before the sandbox":            func(i *installation, _ *Driver, _ *objectstest.Server) { i.service.Interrupt("Fork", false) },
		"after the sandbox":             func(i *installation, _ *Driver, _ *objectstest.Server) { i.service.Interrupt("Fork", true) },
		"by a template that is refused": func(i *installation, _ *Driver, _ *objectstest.Server) { i.service.Refuse(true) },
		"by the object storage":         func(_ *installation, _ *Driver, files *objectstest.Server) { files.Down(true) },
		"by the database": func(i *installation, _ *Driver, _ *objectstest.Server) {
			storetest.Exec(i.t, i.database, `create function reject() returns trigger language plpgsql as $$ begin raise exception 'reject the fork'; end $$;
				create constraint trigger reject after insert on sessions deferrable initially deferred for each row execute function reject()`)
		},
		"by another who uses the sandbox": func(i *installation, _ *Driver, _ *objectstest.Server) {
			storetest.Exec(i.t, i.database, `create function lapse() returns trigger language plpgsql as $$ begin update sessions set sandbox_reserved_until = now() + interval '1 minute' where sandbox_reserved_until is not null; return null; end $$;
				create trigger lapse after insert on files for each statement execute function lapse()`)
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			i := install(t)
			d, session, name, files := i.forkable()
			before := i.filesOf(session.ID)
			cut(i, d, files)
			if forked, err := d.Fork(ctx, session.ID, uuid.Nil, store.Admin, ""); err == nil {
				t.Fatalf("forked %+v", forked)
			}
			tags, made := len(i.service.Tags()), len(i.service.Made())
			d.cleanSessions(ctx, nil)
			if i.forks(session) != 0 || len(i.service.Tags()) != tags || len(i.service.Made()) != made {
				t.Errorf("%d forks, and %d of %d tags and %d of %d sandboxes are left at once", i.forks(session), len(i.service.Tags()), tags, len(i.service.Made()), made)
			}
			i.service.Refuse(false)
			files.Down(false)
			storetest.Exec(t, i.database, "drop trigger if exists reject on sessions")
			if strings.Contains(what, "another") {
				storetest.Exec(t, i.database, "update sessions set sandbox_reserved_until = null")
			}
			i.goesOn(i.send(d, session, "two"), name)
			i.expire(d, 0)
			if left := i.service.Made(); len(left) != 1 {
				t.Errorf("the sandboxes %v are left", left)
			}
			if after := i.filesOf(session.ID); len(after) != 1 || after[0].ID != before[0].ID {
				t.Errorf("the session names the files %+v, want %+v", after, before)
			}
			storetest.Exec(t, i.database, "update files set upload_until = now() where turn_id is null and upload_until <= now() + $1::interval", leftover.String())
			d.prune(ctx)
			if stored := files.Keys("files", ""); len(stored) != 1 {
				t.Errorf("the files %v are left", stored)
			}
		})
	}
}

// A message that comes meanwhile waits, and is not in the fork. A fork that nobody waits for
// any more is not made.
func TestForkMeanwhile(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, session, name, _ := i.forkable()
	asks, leave := context.WithCancel(ctx)
	defer leave()
	type made struct {
		session store.Session
		err     error
	}
	fork := func(ctx context.Context) <-chan made {
		done := make(chan made, 1)
		go func() {
			forked, err := d.Fork(ctx, session.ID, uuid.Nil, store.Admin, "")
			done <- made{forked, err}
		}()
		return done
	}
	i.service.Slow(true)
	left := fork(asks)
	i.becomes(name, sandbox.FallingAsleep)
	leave()
	if gone := <-left; !errors.Is(gone.err, context.Canceled) {
		t.Fatalf("whoever asked has left: %+v", gone)
	}
	first := fork(ctx)
	i.eventually("it is reserved again", func() bool {
		reserved, err := i.store.SandboxReserved(ctx, session.ID)
		return err == nil && reserved
	})
	turn := i.send(d, session, "two")
	time.Sleep(3 * d.config.Sweep)
	if waits := i.turn(turn.ID); waits.State != store.TurnQueued {
		t.Errorf("the message is %s while the session is forked", waits.State)
	}
	i.service.Slow(false)
	forked := <-first
	if forked.err != nil {
		t.Fatal(forked.err)
	}
	if last, err := i.store.LastTurns(ctx, []uuid.UUID{forked.session.ID}); err != nil || last[forked.session.ID].Turns != 1 {
		t.Errorf("the fork has %d turns, %v, want the one that had ended", last[forked.session.ID].Turns, err)
	}
	i.goesOn(turn, name)
	i.goesOn(i.send(d, &forked.session, "two"), sandboxOf(forked.session.ID))
}

// What a fork would leave behind or does not know keeps the session from it, and what only
// passes does not.
func TestForkRefused(t *testing.T) {
	t.Parallel()
	i := install(t, func(c *Config) { c.Sweep = 3 * time.Second })
	d, session, name, _ := i.forkable()
	refused := func(when string, want error) {
		t.Helper()
		if forked, err := d.Fork(ctx, session.ID, uuid.Nil, store.Admin, ""); !errors.Is(err, want) {
			t.Errorf("%s: %+v, %v, want %v", when, forked, err, want)
		}
		if reserved, err := i.store.SandboxReserved(ctx, session.ID); err != nil || reserved || i.forks(session) != 0 {
			t.Errorf("%s: reserved %t, %v, with %d forks", when, reserved, err, i.forks(session))
		}
	}
	turn := i.send(d, session, "two")
	given := i.service.Turn(t)
	given.Tell("started", started)
	refused("while a turn runs", store.ErrSessionBusy)
	given.Tell("finished", finished)
	i.ended(turn.ID)

	terminal, err := d.Workspace(ctx, session.ID, store.Admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	refused("with a terminal", store.ErrInUse)
	time.AfterFunc(100*time.Millisecond, terminal.Close)
	if _, err := d.Fork(ctx, session.ID, uuid.Nil, store.Admin, ""); err != nil {
		t.Error("after a look at a file:", err)
	}
	i.goesOn(i.send(d, session, "three"), name)

	agent, err := i.store.Agent(ctx, session.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	agent.Sandbox = "mine"
	storetest.Put(t, i.store, store.LockedSpace.PutAgent, agent)
	if _, err := d.Fork(ctx, session.ID, uuid.Nil, store.Admin, ""); !errors.Is(err, NotForked(errNoSandbox.Error()+" mine")) {
		t.Errorf("as what the space does not have: %v", err)
	}
	if _, err := d.Fork(ctx, i.idle().ID, uuid.Nil, store.Admin, ""); !errors.Is(err, ErrNoSandbox) {
		t.Errorf("without a sandbox: %v", err)
	}
	if _, err := d.EndSession(ctx, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Fork(ctx, session.ID, uuid.Nil, store.Admin, ""); !errors.Is(err, store.ErrSessionEnded) {
		t.Errorf("once it has ended: %v", err)
	}
	if _, err := d.Fork(ctx, uuid.New(), uuid.Nil, store.Admin, ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("of no session: %v", err)
	}
}

// refusing has Substrate refuse to tag the sandbox: for good, or the first time, before which
// something else wakes it.
type refusing struct {
	Sandboxes
	woken *bool
}

func (r refusing) Tag(ctx context.Context, name, fork string) error {
	if r.woken == nil {
		return sandbox.ErrRefused
	}
	if *r.woken {
		return r.Sandboxes.Tag(ctx, name, fork)
	}
	*r.woken = true
	if _, err := r.Resume(ctx, name); err != nil {
		return err
	}
	return sandbox.ErrRefused
}

// A sandbox that cannot be tagged, as when its node has lost what it sleeps with, does not
// hold up its session for long. One that has only woken up since sleeps again.
func TestForkOfWhatCannotBeTagged(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, session, name, _ := i.forkable()
	other := i.driverWithLog(i.log)
	other.sandboxes = refusing{Sandboxes: i.service}
	soon, done := context.WithTimeout(ctx, patience)
	defer done()
	if _, err := other.Fork(soon, session.ID, uuid.Nil, store.Admin, ""); !errors.Is(err, NotForked("the sandbox can only go on as it is")) {
		t.Fatalf("refused for good: %v", err)
	}
	i.goesOn(i.send(d, session, "two"), name)
	other.sandboxes = refusing{Sandboxes: i.service, woken: new(bool)}
	forked, err := other.Fork(ctx, session.ID, uuid.Nil, store.Admin, "")
	if err != nil {
		t.Fatal("woken meanwhile:", err)
	}
	i.goesOn(i.send(d, &forked, "three"), sandboxOf(forked.ID))
}

// Work that goes on in the memory of the sandbox would be left behind.
func TestForkWithBackgroundWork(t *testing.T) {
	t.Parallel()
	b := install(t).background()
	d, _ := b.supervisor()
	b.prompt(d, func() { b.emit(1, "terminal.update", `{"terminalId":"job","command":"make"}`) })
	if _, err := d.Fork(ctx, b.session.ID, uuid.Nil, store.Admin, ""); !errors.Is(err, store.ErrWorking) {
		t.Fatal("while it goes on:", err)
	}
	b.emit(1, "terminal.update", `{"terminalId":"job","exitStatus":{}}`)
	b.eventually("the exit is saved", func() bool { return !b.receiver().Busy })
	storetest.Exec(t, b.database, "update session_receivers set tail_until = now()")
	forked, err := d.Fork(ctx, b.session.ID, uuid.Nil, store.Admin, "")
	if err != nil {
		t.Fatal("once it is over:", err)
	}
	if ended, err := b.store.EndedWork(ctx, forked.ID, uuid.Max, 10); err != nil || len(ended) != 1 || ended[0].Title != "make" {
		t.Errorf("the fork tells of the work %+v, %v", ended, err)
	}
}

// A session whose sandbox never slept has nothing to fork, and one that crashed is forked
// from where it goes on itself.
func TestForkOfACrashedSandbox(t *testing.T) {
	t.Parallel()
	i := install(t)
	d, session, name, _ := i.forkable()
	i.sleeps(d, session)
	turn := i.send(d, session, "two")
	i.goesOn(turn, name)
	i.service.Crash(name, "it broke")
	forked, err := d.Fork(ctx, session.ID, uuid.Nil, store.Admin, "")
	if err != nil {
		t.Fatal(err)
	}
	i.goesOn(i.send(d, &forked, "three"), sandboxOf(forked.ID))
	i.goesOn(i.send(d, session, "three"), name)

	never := i.idle()
	if _, err := i.service.Create(ctx, sandbox.Request{Session: never.ID, Atespace: atespace, Definition: sandbox.Definition{Image: opencode.Image, Size: small}}); err != nil {
		t.Fatal(err)
	}
	if ok, err := i.store.SetSandbox(ctx, never.ID, sandboxOf(never.ID), i.service.UID(sandboxOf(never.ID)), store.MadeOf{}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err := d.Fork(ctx, never.ID, uuid.Nil, store.Admin, ""); !errors.Is(err, ErrNoSandbox) {
		t.Errorf("of one that never slept: %v", err)
	}
}
