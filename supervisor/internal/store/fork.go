package store

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store/internal/db"
)

// Refusals of a fork, beside ErrSessionBusy and ErrSessionEnded.
var (
	// ErrWorking means that background work goes on in the session.
	ErrWorking = errors.New("background work goes on in the session")
	// ErrInUse means that a person uses the session's sandbox, as in a terminal.
	ErrInUse = errors.New("the session's sandbox is in use")
)

// Fork is a session of the Owner's, in the making, that goes on from the Turn of the Source, or
// from its last one if that is uuid.Nil.
type Fork struct {
	ID, Source, Turn uuid.UUID
	Owner            Principal
	// Title is its title, or empty for that of the Source.
	Title string
	// Sandbox is the name of its sandbox, and of the tag that this is made from.
	Sandbox string
	// SandboxUID and Made tell of the sandbox once it is made.
	SandboxUID string
	Made       MadeOf
	// Until is when the reservation of the source's sandbox runs out.
	Until time.Time
	// last is the number of the last turn that it has of the source.
	last int32
}

// BeginFork reserves the source's sandbox, whose UID is given, for as long as reserved, as
// BeginSandboxSleep does for sleep: the source stays as it is until the caller ends that. It
// notes that what the fork is made with is to be removed after leftover, by when the fork can no
// longer be finished, and reports false while another reservation goes on. It returns
// ErrNotOwner if the source is somebody else's, ErrSessionBusy if a turn of it has not ended,
// ErrWorking, ErrInUse, ErrSessionEnded, ErrNotFound if it does not show such a turn,
// ErrNotReplaceable if the agent cannot go back to that, and ErrStorageFull or ErrStorageRate if
// the owner may not keep the copy.
func (s *Store) BeginFork(ctx context.Context, fork *Fork, uid string, reserved, leftover time.Duration) (begun bool, err error) {
	err = s.changeOpenSession(ctx, fork.Source, func(queries *db.Queries) error {
		if source, err := queries.GetSession(ctx, fork.Source); err != nil {
			return err
		} else if source.OwnerID != fork.Owner.ID {
			return ErrNotOwner
		}
		if busy, err := queries.HasUnfinishedTurn(ctx, fork.Source); err != nil {
			return err
		} else if busy {
			return ErrSessionBusy
		}
		last := int32(math.MaxInt32)
		if fork.Turn != uuid.Nil {
			turn, err := queries.TurnToFork(ctx, db.TurnToForkParams{ID: fork.Turn, SessionID: fork.Source})
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				return ErrNotFound
			case err != nil:
				return err
			case !turn.Replaceable:
				return ErrNotReplaceable
			}
			last = turn.Seq
		}
		use, err := queries.SandboxInUse(ctx, fork.Source)
		switch {
		case err != nil:
			return err
		case use.Working:
			return ErrWorking
		case use.Used:
			return ErrInUse
		}
		until, err := queries.ReserveSandbox(ctx, db.ReserveSandboxParams{ID: fork.Source, Uid: uid, Seconds: reserved.Seconds()})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		noted, err := queries.NoteFork(ctx, db.NoteForkParams{
			Fork: fork.ID, Source: fork.Source, Last: last, Sandbox: fork.Sandbox, Seconds: leftover.Seconds(), OwnerID: fork.Owner.ID,
			MaxRecords: s.storage.RecordBytes, MaxFiles: s.storage.FileBytes,
			ActionRate: s.storage.ActionsPerMinute, ByteRate: s.storage.BytesPerMinute,
		})
		if err := storageResult(noted.Refusal, err); err != nil {
			return err
		}
		fork.Until, fork.last = *until, noted.Last
		begun = true
		return nil
	})
	return begun && err == nil, err
}

// CopiedFile is a file of a session, and its copy in a fork.
type CopiedFile struct {
	Original, Copy, SpaceID uuid.UUID
}

// CopyFiles records copies of the files that the messages of the turns name, whose bytes the caller
// copies. No message names them until the fork is finished, and if it is not by leftover, they are
// deleted as uploads are that broke off.
func (s *Store) CopyFiles(ctx context.Context, fork Fork, leftover time.Duration) ([]CopiedFile, error) {
	rows, err := s.queries.CopyFiles(ctx, db.CopyFilesParams{
		Fork: fork.ID, Source: fork.Source, Last: fork.last, OwnerID: fork.Owner.ID, Seconds: leftover.Seconds(),
	})
	if err != nil {
		return nil, err
	}
	files := make([]CopiedFile, len(rows))
	for i, row := range rows {
		files[i] = CopiedFile(row)
	}
	return files, nil
}

// FinishFork opens the fork with copies of the source's turns and of what was said and done in
// them. It is there in full from then on, or not at all. It returns ErrChanged if the source may
// have gone on meanwhile, or is gone, if its agent is deleted, or if the owner is a key that is
// revoked, and ErrStorageFull or ErrStorageRate as BeginFork does.
func (s *Store) FinishFork(ctx context.Context, fork Fork) (Session, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback(ctx)
	queries := s.queries.WithTx(tx)
	if fork.Owner.Kind == v1.KindKey {
		if _, err := queries.HoldKey(ctx, fork.Owner.ID); errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrChanged
		} else if err != nil {
			return Session{}, err
		}
	}
	opened, err := queries.CreateFork(ctx, db.CreateForkParams{
		ID: fork.ID, OwnerID: fork.Owner.ID, Title: fork.Title, Source: fork.Source, Sandbox: fork.Sandbox, Uid: fork.SandboxUID,
		Definition: fork.Made.Name, Cpu: fork.Made.Size.CPU, Memory: fork.Made.Size.Memory,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrChanged
	}
	if err != nil {
		return Session{}, err
	}
	turns := db.CopyTurnsParams{Fork: fork.ID, Source: fork.Source, Last: fork.last}
	work := db.CopyWorkEventsParams{Fork: fork.ID, Source: fork.Source}
	for _, copied := range []func() error{
		func() error { return queries.CopyTurns(ctx, turns) },
		func() error { return queries.CopyMessages(ctx, db.CopyMessagesParams(turns)) },
		func() error { return queries.CopyItems(ctx, db.CopyItemsParams(turns)) },
		func() error { return queries.CopyBodies(ctx, db.CopyBodiesParams(turns)) },
		func() error { return queries.CopyRequests(ctx, db.CopyRequestsParams(turns)) },
		func() error { return queries.CopyWork(ctx, db.CopyWorkParams(turns)) },
		func() error { return queries.CopyWorkEvents(ctx, work) },
		func() error { return queries.CopyWorkBodies(ctx, db.CopyWorkBodiesParams(work)) },
		func() error { return queries.CopySessionMcpServers(ctx, db.CopySessionMcpServersParams(work)) },
	} {
		if err := copied(); err != nil {
			return Session{}, err
		}
	}
	missing, err := queries.NameCopiedFiles(ctx, db.NameCopiedFilesParams{Fork: fork.ID, Source: fork.Source, Last: fork.last})
	if err != nil {
		return Session{}, err
	}
	if err := storageResult(queries.ChargeFork(ctx, db.ChargeForkParams{
		Fork: fork.ID, Source: fork.Source, Last: fork.last, OwnerID: fork.Owner.ID,
		MaxRecords: s.storage.RecordBytes, MaxFiles: s.storage.FileBytes,
		ActionRate: s.storage.ActionsPerMinute, ByteRate: s.storage.BytesPerMinute,
	})); err != nil {
		return Session{}, err
	}
	if err := queries.CapWrites(ctx, fork.Owner.ID); err != nil {
		return Session{}, err
	}
	// Nothing changes the source while its sandbox is reserved. If it still is once everything
	// has been read, all of that is of one moment.
	held, err := queries.HoldsSandbox(ctx, db.HoldsSandboxParams{ID: fork.Source, Until: fork.Until})
	if err != nil {
		return Session{}, err
	}
	if missing != 0 || !held {
		return Session{}, ErrChanged
	}
	return sessionFrom(opened), tx.Commit(ctx)
}
