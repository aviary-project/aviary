package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"aviary/supervisor/internal/store/internal/db"
)

// ErrWorkerLimit means the sender's sandboxes hold as many places as they may.
var ErrWorkerLimit = errors.New("sender has no more worker places")

// PlacesOf returns how many places the sessions of the limited sender may hold at once, if
// those of anyone may hold as many, and nobody's more than the most: any number if that is
// zero, unless the sender is a key that has a number of its own.
func (s *Store) PlacesOf(ctx context.Context, sender uuid.UUID, anyones, most int) (int, error) {
	places, err := s.queries.PlacesOf(ctx, db.PlacesOfParams{PrincipalID: sender, Anyones: int32(anyones), Most: int32(most)})
	return int(places), err
}

// ReserveWorkerPlace holds a sandbox's place during placement or restore.
// A queued turn must still be eligible and unclaimed. A limited sender's
// sandboxes hold up to limit places, or any number if it is zero.
// A zero token means another operation won that race.
func (s *Store) ReserveWorkerPlace(ctx context.Context, sender uuid.UUID, session uuid.UUID, queued *QueuedTurn, limit int, lease time.Duration) (uuid.UUID, error) {
	return s.reservePlace(ctx, sender, session, queued, "", limit, lease)
}

// ReserveWorkspace protects this incarnation of the sandbox from sleep
// for one handle. Those of an unlimited sender also need that protection.
func (s *Store) ReserveWorkspace(ctx context.Context, sender uuid.UUID, session uuid.UUID, uid string, limit int, lease time.Duration) (uuid.UUID, error) {
	if uid == "" {
		return uuid.Nil, nil
	}
	return s.reservePlace(ctx, sender, session, nil, uid, limit, lease)
}

// PlaceHolder is a session whose work holds a place on the workers.
type PlaceHolder struct {
	ID, AgentID uuid.UUID
	Agent       AgentName
	Title       string
	// By tells what holds it: a turn, background work, or the person's use
	// of the workspace, as a terminal is.
	By []string
}

// PlaceHolders returns the sessions that hold the sender's places.
func (s *Store) PlaceHolders(ctx context.Context, sender uuid.UUID) ([]PlaceHolder, error) {
	rows, err := s.queries.PlaceHolders(ctx, sender)
	if err != nil {
		return nil, err
	}
	holders := make([]PlaceHolder, len(rows))
	for i, row := range rows {
		holders[i] = PlaceHolder{ID: row.ID, AgentID: row.AgentID, Agent: AgentName{Space: row.Space, Name: row.Agent}, Title: row.Title, By: row.HeldBy}
	}
	return holders, nil
}

// IsWorking reports whether a turn of the principal has not ended, queued ones
// included, or background work of theirs goes on.
func (s *Store) IsWorking(ctx context.Context, principal uuid.UUID) (bool, error) {
	return s.queries.IsWorking(ctx, principal)
}

// HasTurnAhead reports whether an earlier turn of the session has not ended.
func (s *Store) HasTurnAhead(ctx context.Context, turn Turn) (bool, error) {
	return s.queries.HasTurnAhead(ctx, db.HasTurnAheadParams{SessionID: turn.SessionID, Seq: int32(turn.Seq)})
}

func (s *Store) reservePlace(ctx context.Context, sender, session uuid.UUID, queued *QueuedTurn, uid string, limit int, lease time.Duration) (uuid.UUID, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)
	// Take the session lock before the sender lock, including on resume.
	row, err := q.LockSession(ctx, session)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil || row.EndedAt != nil {
		return uuid.Nil, err
	}
	if uid == "" && row.OwnerID != sender {
		return uuid.Nil, ErrNotOwner
	}
	// Count in a new statement after the previous holder commits. No
	// database lock or connection is held while waiting for a worker.
	if Limited(sender) && limit > 0 {
		if err := q.LockWorkerPlaces(ctx, sender); err != nil {
			return uuid.Nil, err
		}
		room, err := q.HasWorkerRoom(ctx, db.HasWorkerRoomParams{PrincipalID: sender, SessionID: session, Places: int32(limit)})
		if err != nil {
			return uuid.Nil, err
		}
		if !room {
			return uuid.Nil, ErrWorkerLimit
		}
	}
	token := uuid.New()
	var n int64
	if uid != "" {
		n, err = q.ReserveWorkspace(ctx, db.ReserveWorkspaceParams{
			Token: token, PrincipalID: sender, SessionID: session, Uid: uid, Seconds: lease.Seconds(),
		})
	} else {
		params := db.ReserveWorkerPlaceParams{Token: token, PrincipalID: sender, SessionID: session, Seconds: lease.Seconds()}
		if queued != nil {
			params.TurnID, params.Uid, params.SandboxState = &queued.TurnID, queued.SandboxUID, queued.SandboxState
		}
		n, err = q.ReserveWorkerPlace(ctx, params)
	}
	if err != nil || n == 0 {
		return uuid.Nil, err
	}
	return token, tx.Commit(ctx)
}

func (s *Store) RenewWorkerPlace(ctx context.Context, token uuid.UUID, lease time.Duration) (bool, error) {
	n, err := s.queries.RenewWorkerPlace(ctx, db.RenewWorkerPlaceParams{Token: token, Seconds: lease.Seconds()})
	return n == 1, err
}

func (s *Store) ReleaseWorkerPlace(ctx context.Context, token uuid.UUID) error {
	return s.queries.ReleaseWorkerPlace(ctx, &token)
}

func (s *Store) DropExpiredPlaces(ctx context.Context) error {
	return s.queries.ReleaseWorkerPlace(ctx, nil)
}
