package driver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/api/resource"

	"aviary/supervisor/internal/folders"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

// orphaned is the age after which a sandbox that its session does not
// reference is deleted. A younger one may not be recorded for its session
// yet.
func (d *Driver) orphaned() time.Duration {
	return 30 * d.config.Sweep
}

// look reconciles the sessions with Substrate and retires idle resources.
func (d *Driver) look(ctx context.Context) {
	// Read sessions first so a concurrent creation cannot appear to be a loss.
	sessions, err := d.store.SessionsWithSandbox(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list sessions with a sandbox", "error", err)
		return
	}
	d.compare(ctx, sessions)
	if d.config.Idle > 0 {
		d.lull(ctx)
	}
}

// compare consumes the session index. Keep only discrepancies across
// pages and act on them after every atespace has been listed successfully.
func (d *Driver) compare(ctx context.Context, recorded map[string]store.SandboxSession) {
	atespaces, err := d.store.SpaceAtespaces(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list the atespaces of spaces", "error", err)
		return
	}
	var pending []sandbox.Sandbox
	err = d.sandboxes.WalkSandboxes(ctx, atespaces, func(made sandbox.Sandbox) {
		if row, ok := recorded[made.Name]; ok && d.upToDate(row, made) {
			delete(recorded, made.Name)
			return
		}
		pending = append(pending, made)
	})
	if err != nil {
		slog.ErrorContext(ctx, "list sandboxes", "error", err)
		return
	}
	for _, made := range pending {
		if ctx.Err() != nil {
			return
		}
		if row, ok := recorded[made.Name]; ok {
			delete(recorded, made.Name)
			d.tend(ctx, row.Session(made.Name), made)
		} else {
			d.unrecorded(ctx, made)
		}
	}
	for name, row := range recorded {
		if ctx.Err() != nil {
			return
		}
		d.tend(ctx, row.Session(name), sandbox.Sandbox{Name: name, State: sandbox.Lost})
	}
}

func (d *Driver) upToDate(row store.SandboxSession, made sandbox.Sandbox) bool {
	return row.EndedAt == nil && !d.sessionExpired(row.ActiveAt) &&
		made.UID == row.UID && made.Version <= row.Version && stateOf(made) != "" && made.State != sandbox.Waking
}

// A session may have attached its sandbox since the scan. Never reap
// sandboxes belonging to sessions this installation does not know.
func (d *Driver) unrecorded(ctx context.Context, made sandbox.Sandbox) {
	sessionID, err := uuid.Parse(made.Session)
	if err != nil {
		return
	}
	session, err := d.store.Session(ctx, sessionID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return
	case err != nil:
		slog.ErrorContext(ctx, "read sandbox session", "sandbox", made.Name, "error", err)
	case session.Sandbox != made.Name:
		d.reap(ctx, sessionID, made)
	default:
		d.tend(ctx, session, made)
	}
}

// evacuate puts to sleep, durably, the sandboxes whose workers are going
// away, so that their snapshots outlive the workers. A sandbox whose snapshot
// keeps its processes continues its turn on its next worker.
func (d *Driver) evacuate(ctx context.Context) {
	atespaces, err := d.store.SpaceAtespaces(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list the atespaces of spaces", "error", err)
		return
	}
	assignments, err := d.sandboxes.Draining(ctx, atespaces)
	if err != nil {
		slog.ErrorContext(ctx, "list sandboxes of workers that go away", "error", err)
		return
	}
	for _, assignment := range assignments {
		_ = shortly(func() error {
			d.evacuateSandbox(ctx, assignment)
			return nil
		})
	}
}

func (d *Driver) evacuateSandbox(ctx context.Context, assignment sandbox.Assignment) {
	name := assignment.Name
	current, err := d.lookupActor(ctx, name, assignment.UID)
	if err != nil || current.Worker != assignment.Worker || current.State != sandbox.Running && current.State != sandbox.FallingAsleep {
		return
	}
	seen, err := d.sandboxes.Suspend(ctx, name, true)
	if errors.Is(err, sandbox.ErrNotFound) || errors.Is(err, sandbox.ErrOperating) {
		// It is gone, or the next pass looks at it again.
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "put to sleep a sandbox whose worker goes away", "sandbox", name, "error", err)
		return
	}
	if id, err := uuid.Parse(current.Session); err == nil {
		if err := d.recordSandbox(ctx, id, assignment.UID, seen); err != nil {
			slog.ErrorContext(ctx, "record evacuated sandbox", "sandbox", name, "error", err)
		}
	}
	slog.InfoContext(ctx, "sandbox put to sleep, since its worker goes away", "sandbox", name)
}

func (d *Driver) sessionExpired(active time.Time) bool {
	return d.config.Retention > 0 && time.Since(active) >= d.config.Retention
}

// tend brings the session's sandbox and its recorded state in line. made is
// the sandbox as it was listed, lost if it was not.
func (d *Driver) tend(ctx context.Context, session store.Session, made sandbox.Sandbox) {
	switch {
	case session.EndedAt != nil:
		if err := d.discard(ctx, session); err != nil {
			slog.ErrorContext(ctx, "delete sandbox of ended session", "session", session.ID, "sandbox", made.Name, "error", err)
			return
		}
		slog.InfoContext(ctx, "sandbox of ended session deleted", "session", session.ID, "sandbox", made.Name)
	case d.sessionExpired(session.ActiveAt) && d.expireSession(ctx, session.ID, session.ActiveAt):
	case made.State == sandbox.Lost || made.UID != session.SandboxUID:
		d.lose(ctx, session)
	case made.State == sandbox.Crashed:
		d.recover(ctx, session, made)
	case made.State == sandbox.Waking:
		// A restore can take long, and other sandboxes do not wait for it.
		d.inflight.Go(func() { d.finishWaking(ctx, session, made) })
	default:
		d.correct(ctx, session, made)
	}
}

// expireSession leaves a session alone if a message came since the check,
// even if the new turn has already ended.
func (d *Driver) expireSession(ctx context.Context, id uuid.UUID, lastActive time.Time) bool {
	session, err := d.store.ExpireSession(ctx, id, lastActive)
	if errors.Is(err, store.ErrSessionBusy) {
		return false
	}
	if err != nil {
		slog.ErrorContext(ctx, "end expired session", "session", id, "error", err)
		return false
	}
	if session.EndedAt == nil {
		return false
	}
	if session.Sandbox != "" {
		if err := d.discard(ctx, session); err != nil {
			slog.ErrorContext(ctx, "delete sandbox of expired session", "session", id, "error", err)
			return true
		}
	}
	slog.InfoContext(ctx, "session expired", "session", id, "sandbox", session.Sandbox)
	return true
}

// A later queued turn may have been cancelled while an earlier one is
// still running. Leave recovery to that turn's writer.
func (d *Driver) canRepair(ctx context.Context, sessionID uuid.UUID) bool {
	busy, err := d.store.HasUnfinishedTurn(ctx, sessionID)
	if err != nil {
		slog.ErrorContext(ctx, "check for an unfinished turn", "session", sessionID, "error", err)
		return false
	}
	return !busy
}

// finishWaking goes on with waking the sandbox up. Whoever began that may be
// gone, as a person who left or a Supervisor that ended, and until it is awake
// nothing can put it back to sleep.
func (d *Driver) finishWaking(ctx context.Context, session store.Session, made sandbox.Sandbox) {
	seen, err := d.lookupActor(ctx, made.Name, session.SandboxUID)
	if err != nil || seen.State != sandbox.Waking || seen.Version != made.Version {
		return
	}
	switch _, err := d.awaken(ctx, session.ID, seen); {
	case err == nil:
		// A queued turn may wait for its place.
		d.Wake()
	case !errors.Is(err, sandbox.ErrOperating):
		slog.WarnContext(ctx, "finish waking a sandbox up", "session", session.ID, "sandbox", made.Name, "error", err)
		d.letGo(ctx, session.ID, seen)
	}
}

// letGo has a sandbox that did not get to wake give its worker back, which it would
// otherwise hold for as long as its image does not come. It stays while a turn waits for
// it, whose follower goes on trying, and for what goes on in its memory.
func (d *Driver) letGo(ctx context.Context, sessionID uuid.UUID, seen sandbox.Sandbox) {
	if seen.Unstored || ctx.Err() != nil || !d.canRepair(ctx, sessionID) {
		return
	}
	made, err := d.store.SandboxMade(ctx, sessionID)
	if err == nil && !made.GoesOn {
		err = d.sandboxes.GiveUp(ctx, seen)
	}
	if err != nil && !errors.Is(err, sandbox.ErrOperating) {
		slog.ErrorContext(ctx, "give up waking a sandbox", "session", sessionID, "sandbox", seen.Name, "error", err)
	}
}

// definition returns what the sandboxes are made of that a space defines so, or if it
// defines none of the name, those of the built-in one, in the size of which of has its
// own. It returns why a session can have none. The one that it has already, by its name,
// goes on wherever its image is from.
func (d *Driver) definition(of store.Definition, has string) (sandbox.Definition, error) {
	if of.Image == "" {
		builtin, found := d.config.Builtins[of.Name]
		if !found {
			return sandbox.Definition{}, fmt.Errorf("%w %s", errNoSandbox, of.Name)
		}
		of.Image = builtin.Image
		of.Size = store.Size{CPU: cmp.Or(of.Size.CPU, builtin.Size.CPU), Memory: cmp.Or(of.Size.Memory, builtin.Size.Memory)}
	} else if of.Name != has {
		if err := d.config.Registries.Check(of.Image); err != nil {
			return sandbox.Definition{}, err
		}
	}
	return sandbox.Definition{Image: of.Image, Size: sandbox.Size(of.Size)}, nil
}

// due returns what the sandbox that is made so is to be made of by now, or why it can be
// made of nothing.
func (d *Driver) due(made store.SandboxMade) (sandbox.Definition, error) {
	defined, err := d.definition(made.Defined, made.Name)
	defined.Folder = made.InFolder && err == nil
	return defined, err
}

// madeOf returns what the sandbox of the session is to be made of by now, and that as it
// is recorded.
func (d *Driver) madeOf(ctx context.Context, sessionID uuid.UUID) (sandbox.Definition, store.MadeOf, error) {
	made, err := d.store.SandboxMade(ctx, sessionID)
	if err != nil {
		return sandbox.Definition{}, store.MadeOf{}, err
	}
	defined, err := d.due(made)
	return defined, store.MadeOf{Name: made.Defined.Name, Size: store.Size(defined.Size)}, err
}

// SandboxOf returns what the session's sandbox is made of, and what it is to be the next
// time that it restarts or wakes, or nil if its agent names none that it can have.
func (d *Driver) SandboxOf(ctx context.Context, sessionID uuid.UUID) (store.SandboxMade, *store.MadeOf, error) {
	made, err := d.store.SandboxMade(ctx, sessionID)
	if err != nil {
		return store.SandboxMade{}, nil, err
	}
	defined, err := d.definition(made.Defined, made.Name)
	if err != nil {
		return made, nil, nil
	}
	return made, &store.MadeOf{Name: made.Defined.Name, Size: store.Size(defined.Size)}, nil
}

// Fits returns what tells why no worker can have a sandbox of the size, if none can. That
// is unknown while there are no workers, or Substrate does not tell of them.
func (d *Driver) Fits(ctx context.Context) func(store.Size) error {
	workers := sync.OnceValue(func() []sandbox.Worker {
		workers, err := d.sandboxes.Workers(ctx)
		if err != nil {
			slog.WarnContext(ctx, "list the workers", "error", err)
		}
		return workers
	})
	return func(size store.Size) error {
		var most sandbox.Room
		for _, worker := range workers() {
			if worker.Total.Holds(worker.Takes(sandbox.Size(size))) {
				return nil
			}
			most.CPU, most.Memory = max(most.CPU, worker.Total.CPU), max(most.Memory, worker.Total.Memory)
		}
		if most == (sandbox.Room{}) {
			return nil
		}
		has := store.Size{CPU: most.CPU, Memory: most.Memory}.Shown().Limits
		return fmt.Errorf("no worker is as large as the sandbox: they have up to %s CPU and %s of memory", has.CPU, has.Memory)
	}
}

// counted has the metrics count something about the session's sandbox, by the name of
// what it is made of.
func (d *Driver) counted(ctx context.Context, sessionID uuid.UUID, count func(store.SandboxName)) {
	name, err := d.store.SandboxNameOf(ctx, sessionID)
	if err != nil {
		slog.ErrorContext(ctx, "read what a sandbox is made of", "session", sessionID, "error", err)
		return
	}
	count(name)
}

// awaken wakes the session's sandbox up, unless it was seen awake or crashed, and returns
// it as it is then. Whatever needs a sandbox awake comes through here, so this is
// where a sandbox becomes what it is defined as by now. A snapshot can
// hold a turn that was stopped while it slept, so the runner hears which turns have
// ended before anything uses the sandbox.
func (d *Driver) awaken(ctx context.Context, sessionID uuid.UUID, seen sandbox.Sandbox) (sandbox.Sandbox, error) {
	ctx, done := context.WithTimeout(ctx, d.waking())
	defer done()
	name, uid := seen.Name, seen.UID
	if seen.State == sandbox.Crashed {
		// Somebody may have reverted it since, and it would wake as it was made.
		return sandbox.Sandbox{}, &sandbox.CrashError{Name: name, Message: seen.Message}
	}
	if seen.State != sandbox.Running {
		err := d.retemplate(ctx, sessionID, seen)
		if err != nil {
			return sandbox.Sandbox{}, err
		}
		if seen, err = d.sandboxes.Resume(ctx, name); err != nil {
			return sandbox.Sandbox{}, err
		}
	}
	if err := d.recordSandbox(ctx, sessionID, uid, seen); err != nil {
		return sandbox.Sandbox{}, err
	}
	booted, err := d.endEarlier(ctx, sessionID, name)
	if err != nil {
		return seen, err
	}
	if err := d.store.SetSandboxBooted(ctx, sessionID, uid, booted); err != nil {
		slog.ErrorContext(ctx, "record when a sandbox booted", "session", sessionID, "error", err)
	}
	return seen, nil
}

// retemplate has a sandbox that is about to wake do so with the image and the size that
// the session's agent has for it now, and with the installation's runner. That boots it
// anew with the files of /home, so one with something in its memory that has to go on
// wakes as it is, and changes the next time. So does one whose snapshot is not stored
// yet: an image that does not start would cost it that snapshot. One that cannot be what
// the agent names stays as it is, for its files.
func (d *Driver) retemplate(ctx context.Context, sessionID uuid.UUID, seen sandbox.Sandbox) error {
	if seen.State != sandbox.Asleep && seen.State != sandbox.Waking {
		return nil
	}
	made, err := d.store.SandboxMade(ctx, sessionID)
	if err != nil {
		return err
	}
	defined, undefined := d.due(made)
	follows := func() bool { return undefined != nil || d.sandboxes.Follows(seen, defined) }
	if !follows() || seen.Halfway {
		if !seen.Halfway && (seen.Unstored || made.GoesOn) {
			return nil
		}
		if seen.State == sandbox.Waking {
			// Only one that sleeps can change, and what this one waits for may never come.
			if err := d.sandboxes.GiveUp(ctx, seen); err != nil {
				return err
			}
			return fmt.Errorf("sandbox %s wakes from a former template: %w", seen.Name, sandbox.ErrOperating)
		}
		former := seen.Template
		if seen, err = d.sandboxes.Retemplate(ctx, seen, defined, false); err != nil || !follows() {
			return err
		}
		if former != seen.Template {
			slog.InfoContext(ctx, "sandbox changes with its definition", "session", sessionID, "sandbox", seen.Name, "from", former, "to", seen.Template)
		}
	}
	// Whoever makes room for it reads the size. An earlier attempt can have failed to
	// record it.
	if of := (store.MadeOf{Name: made.Defined.Name, Size: store.Size(defined.Size)}); undefined == nil && of != made.MadeOf {
		return d.store.SetSandboxMade(ctx, sessionID, seen.UID, of)
	}
	return nil
}

// setAside puts the sandbox of a session whose turn failed to start to sleep, unless
// a person uses it or the next turn waits already. What was wrong can be its image or
// size, which a sandbox gets anew only as it wakes. One that still wakes is
// left to do so: its node can need longer for the image than the turn had.
func (d *Driver) setAside(sessionID uuid.UUID) {
	session, err := d.store.Session(d.running, sessionID)
	if err == nil && session.SandboxState == store.SandboxAwake {
		err = d.suspend(d.running, session.ID, session.Sandbox, session.SandboxUID)
	}
	if err != nil && !errors.Is(err, errNotIdle) && !errors.Is(err, sandbox.ErrOperating) && !errors.Is(err, store.ErrNotFound) && d.running.Err() == nil {
		slog.WarnContext(d.running, "put to sleep a sandbox in which a turn did not start", "session", sessionID, "error", err)
	}
}

// recover reverts a crashed sandbox so that it wakes at its last snapshot, unless somebody
// else does so just now. It reports false if a turn that has not ended is to do it, or if
// that fails.
func (d *Driver) recover(ctx context.Context, session store.Session, made sandbox.Sandbox) bool {
	if !d.canRepair(ctx, session.ID) {
		return false
	}
	if err := d.revert(ctx, session.ID, made); err != nil && !errors.Is(err, sandbox.ErrOperating) {
		slog.ErrorContext(ctx, "revert crashed sandbox", "session", session.ID, "sandbox", made.Name, "error", err)
		return false
	}
	return true
}

func (d *Driver) lose(ctx context.Context, session store.Session) {
	if session.SandboxState == store.SandboxLost || !d.canRepair(ctx, session.ID) {
		return
	}
	// A turn may have created the sandbox again since the sandboxes were
	// listed.
	seen, err := d.sandboxes.Sandbox(ctx, session.Sandbox)
	switch {
	case errors.Is(err, sandbox.ErrNotFound):
	case err != nil:
		slog.ErrorContext(ctx, "read sandbox", "session", session.ID, "sandbox", session.Sandbox, "error", err)
		return
	case seen.State != sandbox.Lost && seen.UID == session.SandboxUID:
		return
	}
	if err := d.store.LoseSandbox(ctx, session.ID, session.SandboxUID); err != nil {
		slog.ErrorContext(ctx, "record sandbox state", "session", session.ID, "sandbox", session.Sandbox, "error", err)
		return
	}
	slog.WarnContext(ctx, "sandbox lost", "session", session.ID, "sandbox", session.Sandbox)
}

// reap deletes a sandbox that its session does not reference: a Supervisor
// stopped between creating it and recording it, or deleting it failed. It
// gives up after a while, as discard does.
func (d *Driver) reap(ctx context.Context, sessionID uuid.UUID, made sandbox.Sandbox) {
	if time.Since(made.Created) < d.orphaned() {
		return
	}
	ctx, done := context.WithTimeout(ctx, max(storeTimeout, d.config.Sweep))
	defer done()
	slog.WarnContext(ctx, "deleting orphaned sandbox", "session", sessionID, "sandbox", made.Name)
	// Only the listed sandbox: the session may have a new one with the same
	// name by now.
	if err := d.sandboxes.Delete(ctx, made.Name, made.UID); err != nil {
		slog.ErrorContext(ctx, "delete orphaned sandbox", "sandbox", made.Name, "error", err)
	}
}

// lull puts to sleep the sandboxes that have been idle for Idle: those whose
// sessions have not run a turn for that long, and those of the turns that
// have waited that long for a person. A turn that is given
// to a sandbox right between the check and the suspension sleeps with it: the
// follower of the turn then wakes the sandbox again, and the turn goes on if
// the snapshot kept it.
func (d *Driver) lull(ctx context.Context) {
	idle, err := d.store.IdleSandboxes(ctx, lulled)
	if err != nil {
		slog.ErrorContext(ctx, "list idle sandboxes", "error", err)
		return
	}
	for _, each := range idle {
		if each.Idle < d.config.Idle {
			return
		}
		_ = d.putToSleep(ctx, each, false)
	}
}

var (
	errNotIdle = errors.New("sandbox is no longer idle")
	errSlow    = errors.New("sandbox does not go to sleep in time")
)

// shortly runs the operation, which puts a sandbox to sleep, and waits for it
// for up to sleeping. A node that hangs holds it up for as long as it does, so
// after that it goes on beside the caller, which gets errSlow.
func shortly(operation func() error) error {
	done := make(chan error, 1)
	go func() { done <- operation() }()
	select {
	case err := <-done:
		return err
	case <-time.After(sleeping):
		return errSlow
	}
}

// putToSleep puts the idle sandbox to sleep, to make room if there is
// pressure. One that takes longer than sleeping has the rest of its
// reservation for that, during which it is not tried again.
func (d *Driver) putToSleep(ctx context.Context, idle store.IdleSandbox, pressure bool) error {
	return shortly(func() error {
		err := d.sleepSandbox(ctx, idle.SessionID, idle.Sandbox, idle.SandboxUID, pressure)
		log := slog.With("session", idle.SessionID, "sandbox", idle.Sandbox, "pressure", pressure)
		switch {
		case err == nil:
			log.InfoContext(ctx, "idle sandbox put to sleep", "idle", idle.Idle.String())
			if pressure {
				d.Wake()
			}
		case !errors.Is(err, sandbox.ErrNotFound) && !errors.Is(err, errNotIdle) && !errors.Is(err, sandbox.ErrOperating):
			log.ErrorContext(ctx, "put idle sandbox to sleep", "error", err)
		}
		return err
	})
}

// Reserve only voluntary sleep. A worker evacuation or a forced stop
// must still be able to interrupt a workspace.
func (d *Driver) suspend(ctx context.Context, sessionID uuid.UUID, name, uid string) error {
	return d.sleepSandbox(ctx, sessionID, name, uid, false)
}

// sleepSandbox returns once the sandbox has given its place back. The
// reservation goes on until the snapshot is stored: a sandbox that crashes goes
// back to the last stored one, and would lose a later one that it woke from.
func (d *Driver) sleepSandbox(ctx context.Context, sessionID uuid.UUID, name, uid string, pressure bool) error {
	lease := max(storeTimeout, d.lease())
	expires := time.Now().Add(lease)
	sleep, cancel := context.WithDeadline(ctx, expires)
	defer cancel()
	begin := d.store.BeginSandboxSleep
	if pressure {
		begin = d.store.BeginReclaim
	}
	until, err := begin(sleep, sessionID, uid, lease)
	if err != nil {
		return err
	}
	if until.IsZero() {
		return errNotIdle
	}
	// Nobody else can use the sandbox until this is over, so from here on it
	// does not stand in line for the database.
	sleep = store.Internal(sleep)
	seen, err := d.fallAsleep(sleep, sessionID, name, uid)
	if err != nil || !seen.Unstored {
		d.endReservation(ctx, sessionID, name, uid, until)
		return err
	}
	go func() {
		upload, done := context.WithDeadline(d.running, expires)
		defer done()
		stored := d.awaitUpload(upload, name, uid)
		if d.running.Err() != nil {
			return // The reservation runs out by itself.
		}
		if !stored {
			slog.WarnContext(ctx, "sandbox may wake before its snapshot is stored", "session", sessionID, "sandbox", name)
		}
		d.endReservation(ctx, sessionID, name, uid, until)
	}()
	return nil
}

// endReservation gives up the reservation of the sandbox, with what waited for that.
func (d *Driver) endReservation(ctx context.Context, sessionID uuid.UUID, name, uid string, until time.Time) {
	release, done := toEnd(ctx)
	defer done()
	if next, err := d.store.EndReservation(release, sessionID, uid, until); err != nil {
		slog.ErrorContext(ctx, "end the reservation of a sandbox", "sandbox", name, "error", err)
	} else if next.State == store.TurnQueued {
		d.Wake()
	} else if next.State == store.TurnRunning {
		if err := d.events.AnnounceAnswer(release, next.ID); err != nil {
			slog.WarnContext(ctx, "check input after sleep", "turn", next.ID, "error", err)
		}
	}
}

func (d *Driver) fallAsleep(ctx context.Context, sessionID uuid.UUID, name, uid string) (sandbox.Sandbox, error) {
	if _, err := d.lookupActor(ctx, name, uid); err != nil {
		return sandbox.Sandbox{}, err
	}
	seen, err := d.sandboxes.Suspend(ctx, name, false)
	if err != nil {
		return sandbox.Sandbox{}, err
	}
	return seen, d.recordSandbox(ctx, sessionID, uid, seen)
}

// awaitUpload waits as long as ctx allows until no node holds a snapshot of the
// sandbox that is not stored, and reports whether that is so.
func (d *Driver) awaitUpload(ctx context.Context, name, uid string) bool {
	for pause := booking; ; pause = min(2*pause, time.Second) {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(pause):
		}
		seen, err := d.lookupActor(ctx, name, uid)
		if err == nil && !seen.Unstored || errors.Is(err, sandbox.ErrNotFound) || errors.Is(err, errActorChanged) {
			return true
		}
	}
}

// revert takes a crashed sandbox back to its last snapshot, for which nothing
// else is a reason: that undoes what the agent did since. Whatever ran in the
// sandbox ends with why it crashed, as far as that is known.
//
// Substrate reverts a sandbox that runs just as well, and several can have seen this one
// crash. So one of them at a time has it reserved, and looks whether it is as it was seen.
// Otherwise revert returns ErrOperating.
func (d *Driver) revert(ctx context.Context, sessionID uuid.UUID, crashed sandbox.Sandbox) error {
	lease := max(storeTimeout, d.lease())
	limited, done := context.WithTimeout(ctx, lease)
	defer done()
	// Whoever asked for this can leave just as it commits, and has to end it all the same.
	begin, begun := toEnd(ctx)
	until, err := d.store.BeginRevert(begin, sessionID, crashed.UID, lease)
	begun()
	if err != nil {
		return err
	}
	if until.IsZero() {
		return fmt.Errorf("sandbox %s is reserved: %w", crashed.Name, sandbox.ErrOperating)
	}
	defer d.endReservation(ctx, sessionID, crashed.Name, crashed.UID, until)
	limited = store.Internal(limited)
	seen, err := d.lookupActor(limited, crashed.Name, crashed.UID)
	if err != nil {
		return err
	}
	if seen.State != sandbox.Crashed || seen.Version != crashed.Version {
		return fmt.Errorf("sandbox %s has changed: %w", crashed.Name, sandbox.ErrOperating)
	}
	return d.revertReserved(limited, sessionID, seen)
}

// revertReserved is revert for whoever has the sandbox reserved, and has seen since that it
// has crashed.
func (d *Driver) revertReserved(ctx context.Context, sessionID uuid.UUID, crashed sandbox.Sandbox) error {
	reason := ""
	if crashed.OutOfMemory() {
		reason = store.FailureOutOfMemory
	}
	if err := d.store.LoseActivity(ctx, sessionID, crashed.UID, reason); err != nil {
		return err
	}
	seen, err := d.sandboxes.Revert(ctx, crashed.Name)
	if err != nil {
		return err
	}
	d.counted(ctx, sessionID, func(in store.SandboxName) { d.metrics.Crashed(in, crashed.OutOfMemory()) })
	slog.WarnContext(ctx, "crashed sandbox reverted to its last snapshot", "session", sessionID, "sandbox", crashed.Name, "crash", crashed.Message)
	if crashed.Unrestorable() {
		d.forget(ctx, sessionID, seen)
	}
	return d.recordSandbox(ctx, sessionID, crashed.UID, seen)
}

// forget has the sandbox, which was seen asleep and cannot go on from its memory, boot anew
// with its home if the session works in a folder. What its processes had open there can be
// gone or have another name since, and then it never goes on. If this fails, the sandbox
// crashes again, and comes back here.
func (d *Driver) forget(ctx context.Context, sessionID uuid.UUID, seen sandbox.Sandbox) {
	made, err := d.store.SandboxMade(ctx, sessionID)
	if err == nil && !made.InFolder {
		return
	}
	var defined sandbox.Definition
	if err == nil {
		defined, err = d.due(made)
	}
	if err == nil {
		_, err = d.sandboxes.Retemplate(ctx, seen, defined, true)
	}
	if err != nil {
		slog.ErrorContext(ctx, "have a sandbox boot anew that cannot go on from its memory", "session", sessionID, "sandbox", seen.Name, "error", err)
		return
	}
	slog.WarnContext(ctx, "sandbox boots anew, since it cannot go on from its memory", "session", sessionID, "sandbox", seen.Name)
}

// crash returns the failure of a turn whose sandbox crashed under it.
func (d *Driver) crash(ctx context.Context, sessionID uuid.UUID, crashed sandbox.Sandbox) store.Failure {
	if why := folders.Unavailable(crashed.Message); why != "" {
		return store.Failure{Reason: store.FailureFolder, Message: why}
	}
	if !crashed.OutOfMemory() {
		return store.Failure{Reason: store.FailureSandboxLost, Message: "the session's sandbox crashed: " + crashed.Message}
	}
	memory := "memory"
	if made, err := d.store.SandboxMade(ctx, sessionID); err == nil && made.Size.Memory > 0 {
		memory = resource.NewQuantity(made.Size.Memory, resource.BinarySI).String() + " of memory"
	}
	return store.Failure{Reason: store.FailureOutOfMemory, Message: "the session's sandbox ran out of its " + memory +
		", and its files went back to when it last slept: have the agent do less at once, or give it a larger sandbox"}
}

// The result belongs to the actor that Substrate operated on, which
// may have replaced the actor seen before the RPC.
func (d *Driver) recordSandbox(ctx context.Context, sessionID uuid.UUID, uid string, seen sandbox.Sandbox) error {
	if seen.UID != uid || uid == "" {
		return errActorChanged
	}
	state := stateOf(seen)
	if state == "" {
		return sandbox.ErrOperating
	}
	return d.store.SetSandboxState(ctx, sessionID, uid, seen.Version, state, seen.Worker)
}

// stateOf returns whether the sandbox, as it was read, is awake or asleep, or
// "" if it has crashed or is lost.
func stateOf(seen sandbox.Sandbox) string {
	switch seen.State {
	case sandbox.Asleep:
		return store.SandboxAsleep
	case sandbox.Running, sandbox.Waking, sandbox.FallingAsleep:
		return store.SandboxAwake
	}
	return ""
}

// When the listing disagrees with the session, recheck the actor. The
// version check at write time also covers changes after this last read.
func (d *Driver) correct(ctx context.Context, session store.Session, made sandbox.Sandbox) {
	if made.Version <= session.SandboxVersion || stateOf(made) == "" || session.SandboxState == store.SandboxLost {
		return
	}
	seen := made
	if stateOf(made) != session.SandboxState {
		var err error
		seen, err = d.lookupActor(ctx, made.Name, session.SandboxUID)
		if err != nil {
			if !errors.Is(err, sandbox.ErrNotFound) && !errors.Is(err, errActorChanged) {
				slog.ErrorContext(ctx, "read sandbox", "session", session.ID, "sandbox", made.Name, "error", err)
			}
			return
		}
		if stateOf(seen) == "" {
			return
		}
	}
	if err := d.recordSandbox(ctx, session.ID, session.SandboxUID, seen); err != nil {
		slog.ErrorContext(ctx, "record sandbox state", "session", session.ID, "sandbox", made.Name, "error", err)
	}
}
