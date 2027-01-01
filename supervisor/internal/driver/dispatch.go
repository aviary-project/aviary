package driver

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/events"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

// Only one pass at a time competes for worker space. While it runs,
// keep dispatching turns whose sandboxes already have a worker.
func (d *Driver) dispatching(ctx context.Context) {
	ticker := time.NewTicker(recheck)
	defer ticker.Stop()
	placed := make(chan refusal, 1)
	var current uuid.UUID
	var waiting []store.QueuedTurn
	var retry, revisit bool
	d.Wake()
	for ctx.Err() == nil {
		select {
		case <-d.wake:
			waiting = d.dispatchAwake(ctx, current)
		case <-ticker.C:
			waiting = d.dispatchAwake(ctx, current)
		case refused := <-placed:
			current = uuid.Nil
			if refused != nil {
				waiting = slices.DeleteFunc(waiting, refused)
				// Finish trying the others before rereading. An
				// immediate wake can make two full senders spin.
				revisit = revisit || retry
			}
		case <-ctx.Done():
			return
		}

		if current != uuid.Nil {
			// The wake may have freed a worker after placement checked.
			// Recheck the head of the queue once if this attempt fails.
			retry = true
			continue
		}
		if len(waiting) == 0 {
			if revisit {
				revisit = false
				d.Wake()
			}
			continue
		}
		turn := waiting[0]
		waiting = waiting[1:]
		current = turn.TurnID
		retry = false
		d.inflight.Go(func() { placed <- d.placeAndDispatch(ctx, turn) })
	}
}

// Replace the pending queue on each read. A turn can be cancelled or
// dispatched elsewhere while another sandbox is being prepared.
func (d *Driver) dispatchAwake(ctx context.Context, current uuid.UUID) []store.QueuedTurn {
	d.expire(ctx)
	next, err := d.store.NextTurns(ctx, nextTurns, d.config.MaxActiveSessionsPerSender)
	if err != nil {
		slog.ErrorContext(ctx, "read queued turns", "error", err)
		return nil
	}
	d.lastDispatch.Store(time.Now().UnixNano())
	d.forgetSandboxTold(next)
	waiting := next[:0]
	var refusals []refusal
	for _, turn := range next {
		if ctx.Err() != nil {
			return nil
		}
		if turn.TurnID == current || slices.ContainsFunc(refusals, func(refused refusal) bool { return refused(turn) }) {
			continue
		}
		if turn.SandboxState == store.SandboxAwake {
			if refused := d.tryDispatch(ctx, turn, false); refused != nil {
				// An idle user wait may be reclaimable. Keep the suspend
				// RPC off the loop that dispatches awake sandboxes.
				waiting = append(waiting, turn)
				refusals = append(refusals, refused)
			}
		} else {
			waiting = append(waiting, turn)
		}
	}
	return waiting
}

// A refusal tells which other turns to leave alone in this pass, since they
// would be refused as well.
type refusal func(store.QueuedTurn) bool

func (d *Driver) placeAndDispatch(ctx context.Context, turn store.QueuedTurn) refusal {
	return d.tryDispatch(ctx, turn, true)
}

// tryDispatch returns nil once the turn is dispatched, or no longer in the queue.
func (d *Driver) tryDispatch(ctx context.Context, turn store.QueuedTurn, reclaim bool) refusal {
	sender := func(t store.QueuedTurn) bool { return t.Sender == turn.Sender }
	p, err := d.reserve(ctx, turn.Sender, turn.SessionID, &turn, "")
	switch {
	case errors.Is(err, store.ErrChanged):
		return nil
	case errors.Is(err, store.ErrWorkerLimit), errors.Is(err, store.ErrSessionLimit):
		if reclaim && d.freePlace(ctx, turn.Sender, err) {
			d.Wake()
		}
		if errors.Is(err, store.ErrSessionLimit) {
			// Only a session whose sandbox is awake can have a place already.
			return func(t store.QueuedTurn) bool { return t.SandboxState != store.SandboxAwake }
		}
		return sender
	case err != nil:
		slog.ErrorContext(ctx, "reserve worker place", "turn", turn.TurnID, "error", err)
		return sender
	}
	if may, err := d.mayStart(ctx, turn); !may {
		d.releasePlace(ctx, p)
		if err != nil {
			return sender
		}
		return nil
	}
	var token *uuid.UUID
	if p != nil {
		token = &p.token
	}
	awake := turn.SandboxState == store.SandboxAwake
	if !awake && !d.place(ctx, turn) {
		d.releasePlace(ctx, p)
		// Its size is as awaken recorded it: it can have to wake as it was.
		made, err := d.store.SandboxMade(ctx, turn.SessionID)
		if err != nil {
			slog.ErrorContext(ctx, "read the size of a sandbox", "turn", turn.TurnID, "error", err)
			return sender
		}
		return func(t store.QueuedTurn) bool {
			// One that cannot have the sandbox that its agent names needs no room to fail.
			_, err := d.definition(t.Defined, t.Made.Name)
			return err == nil && d.size(t.Defined, t.Made, t.SandboxState == store.SandboxAwake).AsLarge(sandbox.Size(made.Size))
		}
	}
	at, err := d.store.DispatchReserved(ctx, turn.TurnID, awake, token)
	if p != nil {
		p.stop()
		<-p.done
	}
	if err != nil {
		slog.ErrorContext(ctx, "dispatch turn", "turn", turn.TurnID, "error", err)
		return sender
	}
	if !at.IsZero() {
		d.metrics.Dispatched(at.Sub(turn.QueuedSince))
		// If following fails here, a sweep takes the turn over.
		d.follow(ctx, turn.TurnID)
	}
	return nil
}

// mayStart reports whether the turn may start, and cancels it if whoever sent it may no
// longer talk to the agent. If that cannot be told, the turn waits.
func (d *Driver) mayStart(ctx context.Context, turn store.QueuedTurn) (bool, error) {
	if d.config.MayStart == nil {
		return true, nil
	}
	may, err := d.config.MayStart(ctx, turn)
	if err == nil && !may {
		slog.InfoContext(ctx, "cancel a turn whose sender may no longer talk to the agent", "session", turn.SessionID, "turn", turn.TurnID)
		_, err = d.Cancel(ctx, turn.TurnID, uuid.Nil)
	}
	if err != nil {
		slog.ErrorContext(ctx, "decide whether a turn may start", "turn", turn.TurnID, "error", err)
	}
	return may && err == nil, err
}

// place wakes the queued turn's sandbox on a worker, creating it if the
// session has none, and reports whether a worker had room for it, or could be
// given room. A sandbox that cannot be what the agent names or cannot be created, or fails
// to wake up for another reason such as a crash, is left to the turn's follower.
func (d *Driver) place(ctx context.Context, turn store.QueuedTurn) bool {
	if _, err := d.definition(turn.Defined, turn.Made.Name); err != nil {
		return true
	}
	id, uid := turn.Sandbox, turn.SandboxUID
	// The turn's follower replaces a lost sandbox with a new one.
	state := events.SandboxWaking
	if id == "" || turn.SandboxState == store.SandboxLost {
		state = events.SandboxStarting
	}
	setup, cancel := context.WithTimeout(ctx, placing)
	defer cancel()
	if id == "" {
		created, createdUID, err := d.create(setup, turn.SessionID, turn.Atespace, sandbox.Egress{})
		if err != nil {
			// The reply may have been lost. The follower retries with
			// the same session-derived name and checks the recorded UID.
			slog.WarnContext(ctx, "create sandbox", "session", turn.SessionID, "error", err)
			return true
		}
		id, uid = created, createdUID
	}
	err := d.withRoom(ctx, turn.SessionID, func() error { return d.wakeUp(ctx, turn.SessionID, id, uid) })
	if errors.Is(err, sandbox.ErrNoWorker) {
		return false
	}
	// Until here the turn waited for a worker, which can take long.
	d.ready(ctx, turn.SessionID, turn.TurnID, state)
	return true
}

// ready tells the session's clients that its sandbox is readied for the turn
// as state, events.SandboxStarting or events.SandboxWaking, unless this
// Supervisor told so already. A new sandbox that starts for the turn is
// starting until the turn's harness is ready, also as it wakes.
func (d *Driver) ready(ctx context.Context, sessionID, turnID uuid.UUID, state string) {
	d.mu.Lock()
	told := d.sandboxTold[turnID]
	if told == state || told == events.SandboxStarting {
		d.mu.Unlock()
		return
	}
	d.sandboxTold[turnID] = state
	d.mu.Unlock()
	d.tellSandbox(ctx, sessionID, turnID, state)
}

// readied tells the session's clients that its sandbox is no longer readied
// for the turn: events.SandboxReady once the turn's harness is ready, or
// events.SandboxEnded if the turn ended before.
func (d *Driver) readied(ctx context.Context, sessionID, turnID uuid.UUID, state string) {
	d.mu.Lock()
	delete(d.sandboxTold, turnID)
	d.mu.Unlock()
	d.tellSandbox(ctx, sessionID, turnID, state)
}

// forgetSandboxTold forgets what this Supervisor told of the sandboxes of
// turns that left the queue, of which next holds the head, unless it follows
// them.
func (d *Driver) forgetSandboxTold(next []store.QueuedTurn) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for turnID := range d.sandboxTold {
		_, mine := d.following[turnID]
		if !mine && !slices.ContainsFunc(next, func(turn store.QueuedTurn) bool { return turn.TurnID == turnID }) {
			delete(d.sandboxTold, turnID)
		}
	}
}

// tellSandbox tells the session's clients how its sandbox is readied for the
// turn. That only shows, so a failure is only logged.
func (d *Driver) tellSandbox(ctx context.Context, sessionID, turnID uuid.UUID, state string) {
	if err := d.events.TellSandbox(ctx, sessionID, events.SandboxTold{Turn: turnID, State: state}); err != nil {
		slog.ErrorContext(ctx, "tell how a sandbox is readied", "session", sessionID, "turn", turnID, "state", state, "error", err)
	}
}

// wakeUp waits only for a worker assignment. The follower checks the
// sandbox again if the assignment is still unknown when the wait ends.
func (d *Driver) wakeUp(ctx context.Context, sessionID uuid.UUID, id, uid string) error {
	check, cancel := context.WithTimeout(ctx, placing)
	defer cancel()
	asleep, err := d.lookupActor(check, id, uid)
	if err != nil {
		return err
	}
	woken := make(chan error, 1)
	d.inflight.Go(func() {
		// The restore can outlive the placement check.
		_, err := d.awaken(ctx, sessionID, asleep)
		woken <- err
	})
	look := time.NewTicker(booking)
	defer look.Stop()
	for {
		var err error
		select {
		case err = <-woken:
			return err
		case <-check.Done():
			err = ctx.Err()
		case <-look.C:
			var seen sandbox.Sandbox
			seen, err = d.lookupActor(check, id, uid)
			if err == nil {
				if seen.State == sandbox.Waking || seen.State == sandbox.Running {
					return d.recordSandbox(check, sessionID, uid, seen)
				}
				continue
			}
		}
		// A worker refusal may have arrived during the last lookup.
		select {
		case result := <-woken:
			return result
		default:
			return err
		}
	}
}

// candidates bounds how many sandboxes are put to sleep at once to make room, for
// the sake of their node, and how often that is tried. One can be in use again,
// Substrate busy with it, or its node hang, and others can take the room.
const candidates = 8

// withRoom has wake wake the session's sandbox up, and makes room for it as long as
// no worker has any.
func (d *Driver) withRoom(ctx context.Context, sessionID uuid.UUID, wake func() error) error {
	err := wake()
	for tries := 0; tries < candidates && errors.Is(err, sandbox.ErrNoWorker) && d.makeRoom(ctx, sessionID); tries++ {
		err = wake()
	}
	return err
}

// makeRoom puts idle sandboxes to sleep so that a worker has room for that of the
// session, unless one has by now. It reports whether to try to place that one
// again. Its size is as awaken recorded it, which can have changed it just now.
func (d *Driver) makeRoom(ctx context.Context, sessionID uuid.UUID) bool {
	made, err := d.store.SandboxMade(ctx, sessionID)
	if err != nil {
		slog.ErrorContext(ctx, "read the size of a sandbox", "session", sessionID, "error", err)
		return false
	}
	idle, err := d.store.ReclaimableSandboxes(ctx, lulled)
	if err != nil {
		slog.ErrorContext(ctx, "list idle sandboxes", "error", err)
		return false
	}
	workers, err := d.sandboxes.Workers(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list the workers", "error", err)
		return false
	}
	for range candidates {
		some, enough := inTheWay(workers, idle, sandbox.Size(made.Size))
		if !enough {
			return false
		}
		if len(some) == 0 {
			// Substrate's scheduler can learn of that room a moment later.
			select {
			case <-time.After(booking):
			case <-ctx.Done():
			}
			return true
		}
		some = some[:min(len(some), candidates)]
		errs := make([]error, len(some))
		var all sync.WaitGroup
		for i, each := range some {
			all.Go(func() { errs[i] = d.putToSleep(ctx, each, true) })
		}
		all.Wait()
		if slices.Contains(errs, nil) {
			return true
		}
		idle = slices.DeleteFunc(idle, func(i store.IdleSandbox) bool { return slices.Contains(some, i) })
	}
	return false
}

// inTheWay returns the idle sandboxes, given the longest idle first, that have to
// sleep for a worker to have room for one of the size, and whether one has room
// then. It chooses the worker where they are the fewest, which can be none, and
// then the one with the longest idle.
func inTheWay(workers []sandbox.Worker, idle []store.IdleSandbox, size sandbox.Size) (fewest []store.IdleSandbox, enough bool) {
	for _, w := range workers {
		takes, free := w.Takes(size), w.Free
		var some []store.IdleSandbox
		for _, each := range idle {
			if free.Holds(takes) {
				break
			}
			if each.Worker == w.Name {
				some, free = append(some, each), free.Plus(w.Takes(sandbox.Size(each.Size)))
			}
		}
		if !free.Holds(takes) {
			continue
		}
		// A larger one can make up for others that were idle for longer.
		for i := len(some) - 1; i >= 0; i-- {
			if less := free.Less(w.Takes(sandbox.Size(some[i].Size))); less.Holds(takes) {
				some, free = slices.Delete(some, i, i+1), less
			}
		}
		if !enough || len(some) < len(fewest) || len(some) == len(fewest) && len(some) > 0 && some[0].Idle > fewest[0].Idle {
			fewest, enough = some, true
		}
	}
	return fewest, enough
}

// freePlace puts a sandbox whose turn waits for a person to sleep, so that another
// of the sender's may take its place: one of their own if they have too many, and
// anyone's if everyone does. It reports whether it has freed one for what was refused.
func (d *Driver) freePlace(ctx context.Context, sender uuid.UUID, refused error) bool {
	switch {
	case errors.Is(refused, store.ErrWorkerLimit):
	case errors.Is(refused, store.ErrSessionLimit):
		sender = uuid.Nil
	default:
		return false
	}
	idle, err := d.store.WaitingSandboxes(ctx, candidates, sender)
	if err != nil {
		slog.ErrorContext(ctx, "list idle sandboxes", "error", err)
		return false
	}
	for _, each := range idle {
		switch err := d.putToSleep(ctx, each, true); {
		case err == nil:
			return true
		case errors.Is(err, errNotIdle):
			// Another Supervisor may already be freeing this place.
			return false
		}
	}
	return false
}
