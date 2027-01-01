package driver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

// size returns that of a session's sandbox if it is awake, and otherwise the one that
// it wakes with, which is as it is defined by now.
func (d *Driver) size(of store.Definition, made store.MadeOf, awake bool) sandbox.Size {
	if defined, err := d.definition(of, made.Name); err == nil && !awake {
		return defined.Size
	}
	return sandbox.Size(made.Size)
}

// places returns how many sessions may be at work at once: the sender's own, and
// everyone's.
func (d *Driver) places(ctx context.Context, sender uuid.UUID) (places store.Places, err error) {
	places.All = d.config.MaxActiveSessions
	if store.Limited(sender) {
		places.Own, err = d.store.PlacesOf(ctx, sender, d.config.MaxActiveSessionsPerSender)
	}
	return places, err
}

// CanStart reports whether a queued turn of the target gets a place at some
// time although the waiter's turn waits for it.
func (d *Driver) CanStart(ctx context.Context, sender, waiter, target uuid.UUID) (bool, error) {
	limits, err := d.limitsOfWait(ctx, sender)
	if err != nil {
		return false, err
	}
	return d.store.CanStart(ctx, sender, waiter, target, limits)
}

// limitsOfWait returns the limits of the sender's turn that another waits for.
func (d *Driver) limitsOfWait(ctx context.Context, sender uuid.UUID) (store.Limits, error) {
	places, err := d.places(ctx, sender)
	if err != nil {
		return store.Limits{}, err
	}
	workers, err := d.sandboxes.Workers(ctx)
	return store.Limits{Places: places.All, PlacesPerSender: places.Own, Room: func(target store.Occupant, others []store.Occupant) bool {
		return d.roomBeside(workers, target, others)
	}}, err
}

// roomBeside reports whether a worker has room for the target when only the
// others are left.
func (d *Driver) roomBeside(workers []sandbox.Worker, target store.Occupant, others []store.Occupant) bool {
	for i := range workers {
		workers[i].Free = workers[i].Total
	}
	// place puts one on its worker, or else on any that holds it.
	place := func(one store.Occupant) bool {
		size := d.size(one.Defined, one.Made, one.Worker != "")
		holds := func(w sandbox.Worker) bool { return w.Free.Holds(w.Takes(size)) }
		i := slices.IndexFunc(workers, func(w sandbox.Worker) bool { return w.Name == one.Worker && holds(w) })
		if i < 0 {
			i = slices.IndexFunc(workers, holds)
		}
		if i < 0 {
			return false
		}
		workers[i].Free = workers[i].Free.Less(workers[i].Takes(size))
		return true
	}
	// Those that have no worker take what the rest leave.
	slices.SortFunc(others, func(a, b store.Occupant) int { return cmp.Compare(b.Worker, a.Worker) })
	for _, each := range others {
		place(each)
	}
	return place(target)
}

// Waiting is why a turn is still in the queue.
type Waiting struct {
	// For is one of the values of v1.Queued.WaitsFor.
	For string
	// Limit is how many places the sender's sessions may hold, or everyone's,
	// while the turn waits for one of them.
	Limit int
	// Holders are the sender's sessions that hold a place, if there may be only
	// so many of theirs or of everyone's. One that ends can also make room on a
	// worker.
	Holders []store.PlaceHolder
}

// Waits tells what a queued turn waits for, as this moment has it.
func (d *Driver) Waits(ctx context.Context, turn store.Turn) (Waiting, error) {
	if ahead, err := d.store.HasTurnAhead(ctx, turn); err != nil || ahead {
		return Waiting{For: v1.WaitsForTurn}, err
	}
	places, err := d.places(ctx, turn.Sender)
	if err != nil || places == (store.Places{}) {
		return Waiting{For: v1.WaitsForWorker}, err
	}
	holders, err := d.store.PlaceHolders(ctx, turn.Sender)
	if err != nil {
		return Waiting{}, err
	}
	// The turn takes the place that its own session holds, if it holds one, as
	// it also does while it is being placed.
	others := slices.DeleteFunc(slices.Clone(holders), func(h store.PlaceHolder) bool { return h.ID == turn.SessionID })
	waiting := Waiting{For: v1.WaitsForWorker, Holders: others}
	if reuses := len(others) < len(holders); reuses {
		return waiting, nil
	}
	if places.Own > 0 && len(others) >= places.Own {
		waiting.For, waiting.Limit = v1.WaitsForSender, places.Own
		return waiting, nil
	}
	if places.All > 0 {
		active, err := d.store.ActiveSessions(ctx)
		if err != nil {
			return Waiting{}, err
		}
		if active >= places.All {
			waiting.For, waiting.Limit = v1.WaitsForAnyone, places.All
		}
	}
	return waiting, nil
}

// A temporary reservation protects a worker place or an upload.
// A dispatched turn holds its own place even if its Supervisor dies.
type reservation struct {
	ctx   context.Context
	token uuid.UUID
	stop  context.CancelFunc
	done  chan struct{}
}

// reserve returns none for an unlimited sender, unless there may be only so many
// places for everyone, their workspace has to stay awake, or other Supervisors have
// to leave their turn alone while this one makes room for it.
func (d *Driver) reserve(ctx context.Context, sender, session uuid.UUID, turn *store.QueuedTurn, workspaceUID string) (*reservation, error) {
	limit, err := d.places(ctx, sender)
	if err != nil {
		return nil, err
	}
	if !store.Limited(sender) && limit.All == 0 && workspaceUID == "" && (turn == nil || turn.SandboxState == store.SandboxAwake) {
		return nil, nil
	}
	lease := max(storeTimeout, d.lease())
	until := time.Now().Add(lease)
	var token uuid.UUID
	if workspaceUID != "" {
		token, err = d.store.ReserveWorkspace(ctx, sender, session, workspaceUID, limit, lease)
		if err == nil && token == uuid.Nil {
			return nil, sandbox.ErrOperating
		}
	} else {
		token, err = d.store.ReserveWorkerPlace(ctx, sender, session, turn, limit, lease)
	}
	if err != nil {
		return nil, err
	}
	if token == uuid.Nil {
		return nil, store.ErrChanged
	}
	return keepReservation(ctx, token, lease, until, d.store.RenewWorkerPlace), nil
}

// Stop the operation before another Supervisor can reclaim the reservation.
func keepReservation(ctx context.Context, token uuid.UUID, lease time.Duration, until time.Time, extend func(context.Context, uuid.UUID, time.Duration) (bool, error)) *reservation {
	renew, stop := context.WithCancel(ctx)
	p := &reservation{ctx: renew, token: token, stop: stop, done: make(chan struct{})}
	go func() {
		defer close(p.done)
		defer stop()
		ticker := time.NewTicker(lease / 3)
		defer ticker.Stop()
		expiry := time.NewTimer(time.Until(until))
		defer expiry.Stop()
		for {
			select {
			case <-renew.Done():
				return
			case <-expiry.C:
				return
			case <-ticker.C:
				start := time.Now()
				write, cancel := context.WithDeadline(store.Internal(renew), until)
				renewed, err := extend(write, token, lease)
				cancel()
				if renew.Err() != nil || !time.Now().Before(until) {
					return
				}
				if err != nil {
					slog.ErrorContext(ctx, "renew reservation", "reservation", token, "error", err)
				} else if !renewed {
					return
				} else {
					until = start.Add(lease)
					expiry.Reset(time.Until(until))
				}
			}
		}
	}()
	return p
}

func (p *reservation) close() {
	p.stop()
	<-p.done
}

func (d *Driver) releasePlace(ctx context.Context, p *reservation) {
	if p == nil {
		return
	}
	p.close()
	release, done := toEnd(ctx)
	defer done()
	if err := d.store.ReleaseWorkerPlace(release, p.token); err != nil {
		slog.ErrorContext(ctx, "release worker place", "error", err)
	}
}

// toEnd returns a context for writing that something has ended, although the
// request that began it may be over.
func toEnd(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(store.Internal(context.WithoutCancel(ctx)), storeTimeout)
}

// usePlace stops a temporary user if its reservation cannot be renewed.
// Only a resuming turn can displace another that waits for a person.
func (d *Driver) usePlace(ctx context.Context, sender, session uuid.UUID, workspaceUID string, reclaim bool) (context.Context, func(), error) {
	p, err := d.reserve(ctx, sender, session, nil, workspaceUID)
	if reclaim && d.freePlace(ctx, sender, err) {
		// Another Supervisor may have taken the freed place. Retry once.
		p, err = d.reserve(ctx, sender, session, nil, workspaceUID)
	}
	if errors.Is(err, store.ErrWorkerLimit) || errors.Is(err, store.ErrSessionLimit) {
		return nil, nil, fmt.Errorf("%w: %w", sandbox.ErrNoWorker, err)
	}
	if err != nil {
		return nil, nil, err
	}
	if p == nil {
		return ctx, func() {}, nil
	}
	return p.ctx, func() {
		d.releasePlace(ctx, p)
		d.Wake()
	}, nil
}
