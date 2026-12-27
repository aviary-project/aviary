package driver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/turnrecord"
)

// A parked follower needs only the open requests to decide whether to wake.
// A connected one must first verify the history on its own stream.
func (d *Driver) handleInput(ctx context.Context, r *run, c *connection) error {
	rec := c.recording
	if r.givenUp != nil || r.turn.Checkpoint.WriterID != r.follower.id {
		return store.ErrChanged
	}
	if c.runner != nil && (rec == nil || !rec.caughtUp() || rec.execution != r.execution()) {
		return store.ErrChanged
	}
	read, done := context.WithTimeout(ctx, storeTimeout)
	defer done()
	readAt := time.Now()
	input, err := d.store.ReadTurnInput(read, r.turn.Checkpoint, r.turn.ExecutionID)
	if err != nil {
		return err
	}
	r.turn.Clock, r.turn.Checkpoint, r.answered = input.Clock, input.Checkpoint, input.Answered
	c.sleepExpiry = time.Time{}
	if r.cancelled() {
		c.parked = false
		return nil
	}
	if input.Clock.Replay.Through != 0 {
		return store.ErrChanged
	}
	if rec != nil {
		if _, err := rec.current.record.MergeAnswers(input.Requests); err != nil {
			return err
		}
		rec.saved = input.Checkpoint
		rec.requestsChanged = false
		err := d.settleRecovery(read, r, rec)
		if errors.Is(err, store.ErrChanged) {
			// An answer, a cancellation or the deadline itself came first.
			c.input = true
			return nil
		}
		if err != nil || rec.stopping {
			return err
		}
	}
	asked := r.classify(input.Requests)
	r.waitOnSurface(asked.surface, c.parked)
	if r.awaiting != awaitingUser {
		c.parked = false
	}
	// Release signals an input check. If the reserving Supervisor
	// disappears, recheck at expiry even when the stream stays open.
	if r.awaiting == awaitingRunner && input.SleepRemaining > 0 {
		c.sleepExpiry = readAt.Add(input.SleepRemaining)
		c.parked = c.runner == nil
		return nil
	}
	if c.runner == nil || len(asked.pending) == 0 && !r.sleepDue(d.config) {
		return nil
	}
	// A lost control reply does not invalidate the event stream. Check
	// for a queued resolution before one prompt retry, then let the sweep
	// pick up any answer still unconfirmed.
	for range 2 {
		answers, ready, err := d.checkRequests(ctx, r, c, input.Requests, asked.pending)
		if err == nil && ready {
			err = d.actOnInput(ctx, r, c, answers)
		}
		if !errors.Is(err, sandbox.ErrControlUnavailable) {
			return err
		}
		if len(asked.pending) == 0 {
			// Defer the failed pre-sleep inspection until the next check.
			r.surface = time.Now()
			break
		}
	}
	return nil
}

// settleRecovery ends the recovery of a runner that is back with all that it
// told. One that stops by itself still owes how the turn ends, for which it
// has as long as for a recovery.
func (d *Driver) settleRecovery(ctx context.Context, r *run, rec *turnRecorder) error {
	deadline := r.turn.Clock.Deadline
	if rec.stopping {
		r.surface = time.Time{}
		r.awaiting = awaitingRunner
	}
	switch {
	case rec.stopping && deadline == nil:
		until := time.Now().Add(d.config.Recovery).Truncate(time.Microsecond)
		deadline = &until
	case !rec.stopping && deadline != nil:
		deadline = nil
	default:
		return nil
	}
	write, done := context.WithTimeout(ctx, storeTimeout)
	defer done()
	next, err := d.store.SetRecoveryDeadline(write, r.turn.Checkpoint, deadline)
	if err != nil {
		return err
	}
	r.turn.Checkpoint, r.turn.Clock.Deadline, rec.saved = next, deadline, next
	return nil
}

// checkRequests returns which of the pending answers the runner can be given.
// Without any, it reports whether the runner only waits for a person, so that
// the actor can be suspended.
func (d *Driver) checkRequests(ctx context.Context, r *run, c *connection, open, pending []turnrecord.Request) (answers []turnrecord.Request, ready bool, err error) {
	rec := c.recording
	var status sandbox.ExecutionStatus
	err = d.command(ctx, r, d.config.CancelGrace, func(cmd context.Context, state *run) error {
		// The runner tells the digest of what it is told to let go of. If that
		// is the one of the record, its requests are those of the record.
		if err := c.runner.Confirm(cmd, state.execution(), int64(rec.saved.RecordedSeq)); err != nil {
			return err
		}
		var err error
		status, err = c.runner.Inspect(cmd, state.execution())
		return err
	})
	if err != nil {
		return nil, false, err
	}
	c.confirmed = rec.saved
	if err := status.CheckReplay(int64(rec.current.through)); err != nil {
		return nil, false, err
	}
	if status.Digest != rec.saved.Digest {
		return nil, false, fmt.Errorf("%w: different history through event %d", turnrecord.ErrConflict, status.After)
	}
	if uint64(status.Through) > rec.current.through && len(pending) != 0 {
		// There is always more to read of a harness that tells much, and no
		// answer waits for that. What the runner does not wait for any more
		// has its resolution on the way.
		rec.expect(uint64(status.Through))
		for _, q := range pending {
			if slices.Contains(status.Waiting, q.ID) {
				answers = append(answers, q)
			}
		}
		return answers, true, nil
	}
	// If Inspect sees a newer position, verify it before suspending the actor.
	rec.observe(status)
	if rec.target.Through > rec.current.through {
		c.input = true
		write, done := context.WithTimeout(ctx, storeTimeout)
		defer done()
		return nil, false, rec.beginReplay(write)
	}
	if rec.stopping {
		// The Runner can stop by itself before it publishes the cancellations.
		return nil, false, nil
	}
	if status.State != sandbox.Active || len(status.Waiting) != len(open) {
		return nil, false, fmt.Errorf("%w: inconsistent runner requests at event %d", turnrecord.ErrConflict, status.Through)
	}
	for i, q := range open {
		if status.Waiting[i] != q.ID {
			return nil, false, fmt.Errorf("%w: runner no longer awaits request %q", turnrecord.ErrConflict, q.ID)
		}
	}
	return pending, true, nil
}
