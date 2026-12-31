package driver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

// restarting is how long a sandbox that restarts has to sleep and to have its snapshot
// stored, with all that it has in memory. Nothing else uses it until then.
const restarting = 2 * time.Minute

// ErrNotRestarted means that the sandbox goes on as it was, with what it has in memory.
var ErrNotRestarted = errors.New("the sandbox was not restarted")

// errStoring is the ErrNotRestarted of a sandbox that is left asleep: once awake, it would
// have to store its memory all over again.
var errStoring = fmt.Errorf("%w: its memory is still being stored, so restart it again in a while", ErrNotRestarted)

// Restart boots the session's sandbox anew, as what the session's agent names by now and
// with the files of its home. The commands of people and the background work in it end.
// It is awake then, or boots the next time that it wakes if it finds no room now. What has
// begun goes on when ctx ends.
//
// It returns store.ErrSessionBusy while a turn of the session has not ended, ErrNotRestarted,
// with the reason if that is for people, and sandbox.ErrCrashed if the sandbox restarted, but
// does not start.
func (d *Driver) Restart(ctx context.Context, sessionID, sender uuid.UUID) error {
	restarted := make(chan error, 1)
	// Not even the end of Run cuts it short: the request that waits for it keeps the server up.
	goesOn := store.Internal(context.WithoutCancel(ctx))
	go func() { restarted <- d.restart(goesOn, sessionID, sender) }()
	select {
	case err := <-restarted:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *Driver) restart(ctx context.Context, sessionID, sender uuid.UUID) error {
	session, err := d.store.Session(ctx, sessionID)
	switch {
	case err != nil:
		return err
	case session.EndedAt != nil:
		return store.ErrSessionEnded
	case session.Sandbox == "" || session.SandboxState == store.SandboxLost:
		return ErrNoSandbox
	}
	made, err := d.store.SandboxMade(ctx, sessionID)
	if err != nil {
		return err
	}
	defined, err := d.definition(made.Defined, made.Name)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotRestarted, err)
	}
	limited, done := context.WithTimeout(ctx, restarting)
	defer done()
	var until time.Time
	err = d.patiently(limited, func() (err error) {
		until, err = d.store.BeginRestart(limited, sessionID, session.SandboxUID, restarting)
		if err == nil && until.IsZero() {
			err = sandbox.ErrOperating
		}
		return err
	})
	if errors.Is(err, sandbox.ErrOperating) {
		return fmt.Errorf("%w: %w", ErrNotRestarted, err)
	}
	if err != nil {
		return err
	}
	err = d.bootAnew(limited, session, store.MadeOf{Name: made.Defined.Name, Size: store.Size(defined.Size)}, defined)
	d.endReservation(ctx, sessionID, session.Sandbox, session.SandboxUID, until)
	if errors.Is(err, ErrNoSandbox) || errors.Is(err, errStoring) {
		return err
	}
	// Restarted or not, it is not left asleep, unless there is no way now.
	workspace, woken := d.Workspace(ctx, sessionID, sender)
	switch {
	case woken == nil:
		workspace.Close()
	case errors.Is(woken, sandbox.ErrCrashed), errors.Is(woken, store.ErrSessionEnded), errors.Is(woken, ErrNoSandbox):
	default:
		slog.WarnContext(ctx, "sandbox sleeps after its restart", "session", sessionID, "sandbox", session.Sandbox, "error", woken)
		woken = nil
	}
	return cmp.Or(err, woken)
}

// bootAnew has the sandbox, which is reserved for that, boot anew the next time that it
// wakes, as what is defined so. Only once that is sure does what ran in it count as ended.
// Any step can be taken again, and is if it fails: the sandbox can have crashed, or lost
// its node.
func (d *Driver) bootAnew(ctx context.Context, session store.Session, made store.MadeOf, defined sandbox.Definition) error {
	var why error
	for pause := booking; ; pause = min(2*pause, time.Second) {
		err := d.towardsBoot(ctx, session, defined)
		if err == nil {
			break
		}
		if errors.Is(err, sandbox.ErrNotFound) || errors.Is(err, errActorChanged) || errors.Is(err, errSandboxGone) {
			return ErrNoSandbox
		}
		if ctx.Err() == nil {
			why = err
		}
		if ctx.Err() != nil || errors.Is(err, sandbox.ErrRefused) {
			slog.ErrorContext(ctx, "restart a sandbox", "session", session.ID, "sandbox", session.Sandbox, "error", why)
			if errors.Is(why, errStoring) {
				return errStoring
			}
			return ErrNotRestarted
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
	// Whoever follows the work finds out by itself if this fails.
	if err := errors.Join(
		d.store.SetSandboxMade(ctx, session.ID, session.SandboxUID, made),
		d.store.LoseActivity(ctx, session.ID, session.SandboxUID, store.StopRestarted),
	); err != nil {
		slog.ErrorContext(ctx, "record that a sandbox restarts", "session", session.ID, "error", err)
	}
	slog.InfoContext(ctx, "sandbox restarts", "session", session.ID, "sandbox", session.Sandbox)
	return nil
}

// towardsBoot takes one step of bootAnew, and returns errStoring or ErrOperating if another
// follows. The snapshot has to be stored before the sandbox changes, since one that does not
// start then goes back to it.
func (d *Driver) towardsBoot(ctx context.Context, session store.Session, defined sandbox.Definition) error {
	seen, err := d.towardsSleep(ctx, session)
	if err != nil {
		return err
	}
	if seen.Unstored {
		return errStoring
	}
	_, err = d.sandboxes.Retemplate(ctx, seen, defined, true)
	return err
}

// towardsSleep returns the session's sandbox, which is reserved, if it sleeps. Otherwise it
// takes one step towards that, and returns ErrOperating if another follows. The sandbox
// loses nothing by that but what a crash has cost it already.
func (d *Driver) towardsSleep(ctx context.Context, session store.Session) (sandbox.Sandbox, error) {
	seen, err := d.lookupActor(ctx, session.Sandbox, session.SandboxUID)
	if err != nil {
		return sandbox.Sandbox{}, err
	}
	switch {
	case seen.State == sandbox.Asleep:
		return seen, nil
	case seen.State == sandbox.Crashed:
		err = d.revertReserved(ctx, session.ID, seen)
	case seen.State == sandbox.Waking && seen.Unstored:
		// It would lose the snapshot, which only its node has.
		_, err = d.sandboxes.Resume(ctx, seen.Name)
	case seen.State == sandbox.Waking:
		err = d.sandboxes.GiveUp(ctx, seen)
	case seen.State == sandbox.Lost:
		err = errSandboxGone
	default:
		_, err = d.fallAsleep(ctx, session.ID, session.Sandbox, session.SandboxUID)
	}
	if err == nil {
		err = fmt.Errorf("sandbox %s does not sleep yet: %w", seen.Name, sandbox.ErrOperating)
	}
	return sandbox.Sandbox{}, err
}
