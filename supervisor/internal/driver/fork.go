package driver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/objects"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

const (
	// forking is how long a fork may take. The sandbox of the session is reserved for all of
	// that, and nothing else uses it until then. The app's server waits a little longer for the
	// answer, as images/app says.
	forking = 5 * time.Minute
	// leftover is when what an unfinished fork was made with is removed. By then nobody makes
	// any more of it, whichever call was cut short.
	leftover = 2 * forking
)

// NotForked is why there is no fork, for people. The session goes on as it was.
type NotForked string

func (why NotForked) Error() string { return "the session was not forked: " + string(why) }

// errBorrows means that a session goes on from the tag that it was forked with.
var errBorrows = errors.New("the sandbox has no snapshot of its own")

// Fork opens a session of the owner's that goes on from the turn of the session, or from its
// last one if that is uuid.Nil. It has copies of the turns up to there, of the files that their
// messages name, and of the files in the sandbox's home as they are by now, where the harness
// has what it remembers. That goes back to the turn once the fork gets its first message. The
// fork has the title, or that of the session if this is empty. What runs in the sandbox does
// not come along: that of the new session boots the first time that it wakes, as what the agent
// names by now. The session's own sandbox sleeps afterwards, with its memory, and what is sent
// to it meanwhile waits. Fork stops when ctx ends, and there is no new session then.
//
// It returns the errors of store.BeginFork, ErrNoSandbox if the session has none or it never
// slept, sandbox.ErrOperating if something else is done with it, and NotForked otherwise.
func (d *Driver) Fork(ctx context.Context, sessionID, turn uuid.UUID, owner store.Principal, title string) (store.Session, error) {
	session, err := d.store.Session(ctx, sessionID)
	switch {
	case err != nil:
		return store.Session{}, err
	case session.EndedAt != nil:
		return store.Session{}, store.ErrSessionEnded
	case session.Sandbox == "" || session.SandboxState == store.SandboxLost:
		return store.Session{}, ErrNoSandbox
	case session.Folder != "":
		// Substrate makes no sandbox from the snapshot of one that has such a volume.
		return store.Session{}, NotForked("its files are in a folder outside of its sandbox")
	}
	made, err := d.store.SandboxMade(ctx, sessionID)
	if err != nil {
		return store.Session{}, err
	}
	// The fork is new, so its image has to be one that new sessions can have.
	defined, err := d.definition(made.Defined, "")
	if err != nil {
		return store.Session{}, NotForked(err.Error())
	}
	fork := store.Fork{Source: sessionID, Turn: turn, Owner: owner, Title: title, Made: store.MadeOf{Name: made.Defined.Name, Size: store.Size(defined.Size)}}
	if fork.ID, err = uuid.NewV7(); err != nil {
		return store.Session{}, err
	}
	fork.Sandbox = sandbox.ID(sandbox.AtespaceOf(session.Sandbox), fork.ID)

	limited, done := context.WithTimeout(ctx, forking)
	defer done()
	// Also if BeginFork fails: whoever asked can leave just as it commits.
	defer func() {
		if !fork.Until.IsZero() {
			d.endReservation(ctx, sessionID, session.Sandbox, session.SandboxUID, fork.Until)
		}
	}()
	asked := time.Now()
	if err := d.patiently(limited, func() error {
		begun, err := d.store.BeginFork(limited, &fork, session.SandboxUID, forking, leftover)
		used := errors.Is(err, store.ErrInUse) || errors.Is(err, store.ErrWorking)
		// Somebody may only look at a file, and work that is over may still have to tell of
		// that. A terminal and work that goes on take longer.
		if err == nil && !begun || used && time.Since(asked) < d.config.Sweep/3 {
			return sandbox.ErrOperating
		}
		return err
	}); errors.Is(err, store.ErrNotReplaceable) {
		return store.Session{}, NotForked("the agent cannot go back to that turn")
	} else if err != nil {
		return store.Session{}, err
	}
	forked, err := d.fork(limited, session, fork, defined)
	switch {
	case err != nil && limited.Err() != nil && ctx.Err() == nil:
		slog.ErrorContext(ctx, "a fork takes too long", "session", sessionID, "sandbox", session.Sandbox, "error", err)
		return store.Session{}, NotForked(fmt.Sprintf("the copy took more than %.0f minutes", forking.Minutes()))
	case errors.Is(err, store.ErrChanged):
		return store.Session{}, NotForked("the session has changed meanwhile")
	}
	return forked, err
}

// fork makes the fork of the session, whose sandbox is reserved for that. Until the store has
// all of it, nobody can see it. If that does not happen, what is there is removed later.
func (d *Driver) fork(ctx context.Context, session store.Session, fork store.Fork, defined sandbox.Definition) (store.Session, error) {
	err := d.tag(store.Internal(ctx), session, fork.Sandbox)
	var made sandbox.Sandbox
	if err == nil {
		made, err = d.sandboxes.Fork(ctx, fork.Sandbox, session.Sandbox, defined)
	}
	if errors.Is(err, sandbox.ErrRefused) {
		slog.ErrorContext(ctx, "fork a sandbox", "session", session.ID, "sandbox", session.Sandbox, "error", err)
		return store.Session{}, NotForked("the sandbox can only go on as it is")
	}
	if err != nil {
		return store.Session{}, err
	}
	fork.SandboxUID = made.UID
	files, err := d.store.CopyFiles(ctx, fork, leftover)
	if err != nil {
		return store.Session{}, err
	}
	for _, file := range files {
		// One whose bytes are gone is as gone in the fork.
		err := d.config.Objects.Copy(ctx, fileKey(file.SpaceID, file.Original), fileKey(file.SpaceID, file.Copy))
		if err != nil && !errors.Is(err, objects.ErrNotFound) {
			return store.Session{}, err
		}
	}
	return d.store.FinishFork(ctx, fork)
}

// tag keeps a copy of what the session's sandbox sleeps with, for the fork of the name. One
// that has crashed goes back to its last snapshot first, as it does before it next wakes.
func (d *Driver) tag(ctx context.Context, session store.Session, fork string) error {
	for pause := booking; ; pause = min(2*pause, time.Second) {
		seen, err := d.towardsSleep(ctx, session)
		if err == nil && !seen.Unstored && !slices.ContainsFunc(seen.Snapshots, func(s sandbox.Snapshot) bool { return s.Durable }) {
			return ErrNoSandbox
		}
		if err == nil {
			err = d.sandboxes.Tag(ctx, seen.Name, fork)
			if errors.Is(err, sandbox.ErrRefused) {
				// Unless something has happened to the sandbox since, that is for good.
				if now, _ := d.sandboxes.Sandbox(ctx, seen.Name); now.Version != seen.Version {
					err = sandbox.ErrOperating
				}
			}
		}
		switch {
		case errors.Is(err, sandbox.ErrNotFound), errors.Is(err, errActorChanged), errors.Is(err, errSandboxGone):
			return ErrNoSandbox
		case !errors.Is(err, sandbox.ErrOperating) && !errors.Is(err, sandbox.ErrCrashed):
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(pause):
		}
	}
}

// removeFork removes the tag that the session was forked with, unless its sandbox goes back to
// that if it crashes, and the sandbox too if there is no such session: it was never finished,
// or is deleted.
func (d *Driver) removeFork(ctx context.Context, id uuid.UUID, name string) error {
	session, err := d.store.Session(ctx, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		err = d.sandboxes.Delete(ctx, name, "")
	case err == nil && session.EndedAt == nil && session.SandboxState != store.SandboxLost:
		var seen sandbox.Sandbox
		if seen, err = d.sandboxes.Sandbox(ctx, name); err == nil && seen.Borrows {
			return errBorrows
		}
		if errors.Is(err, sandbox.ErrNotFound) {
			err = nil
		}
	}
	if err != nil {
		return err
	}
	return d.sandboxes.DeleteTag(ctx, name)
}
