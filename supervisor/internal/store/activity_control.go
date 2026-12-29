package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "aviary/api/v1"
)

// ActivityID always refers to the original stream, even after replacement.
type ActivityID struct {
	Session, Stream uuid.UUID
	Seq             int64
}

var (
	ErrCancelUnsupported = errors.New("work does not support cancellation")
	// ErrNoOption means that an answer names none of the request's options.
	ErrNoOption = errors.New("no such option")
)

// CancelWork records who asked and until when the harness may confirm it.
// Asking again before then changes nothing. The work can still finish
// normally before its harness acts on the request.
func (s *Store) CancelWork(ctx context.Context, id ActivityID, by uuid.UUID, operator bool, grace time.Duration) error {
	err := s.audited(ctx, func(tx pgx.Tx, trail *trail) error {
		var cancellable, asked bool
		if err := tx.QueryRow(ctx, `with target as (
			select w.session_id, w.stream_id, w.start_seq, w.cancellable, coalesce(w.confirm_by > now(), false) as asked
			from session_work w join sessions s on s.id = w.session_id
			where w.session_id = $1 and w.stream_id = $2 and w.start_seq = $3 and w.ended_at is null and s.ended_at is null
			and ($5 or s.owner_id = $4)
			for no key update of w
		), asked as (
			update session_work w set cancel_at = now(), cancelled_by = $4,
				confirm_by = now() + make_interval(secs => $6)
			from target t where w.session_id = t.session_id and w.stream_id = t.stream_id and w.start_seq = t.start_seq
			and t.cancellable and not t.asked
		)
		select cancellable, asked from target`,
			id.Session, id.Stream, id.Seq, by, operator, grace.Seconds()).Scan(&cancellable, &asked); err != nil || asked {
			return err
		}
		if !cancellable {
			return ErrCancelUnsupported
		}
		return trail.did(ctx, v1.AuditStop, id.Session)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// AnswerActivity records the choice of the session's owner for a request that is
// still open, or of someone in place of a key, which the audit log tells. The same
// choice can be sent again once its confirmation is overdue. No choice is taken for
// work while the harness has time to stop it.
func (s *Store) AnswerActivity(ctx context.Context, id ActivityID, by uuid.UUID, option string, grace time.Duration) error {
	return s.audited(ctx, func(tx pgx.Tx, trail *trail) error { return answerActivity(ctx, tx, trail, id, by, option, grace) })
}

func answerActivity(ctx context.Context, tx pgx.Tx, trail *trail, id ActivityID, by uuid.UUID, option string, grace time.Duration) error {
	var body []byte
	err := tx.QueryRow(ctx, `select e.body from session_events e join sessions s on s.id = e.session_id join principals owner on owner.id = s.owner_id
		where e.session_id = $1 and e.stream_id = $2 and e.seq = $3 and e.name = 'approval.requested'
		and s.ended_at is null and (s.owner_id = $4 or owner.kind = 'key')`,
		id.Session, id.Stream, id.Seq, by).Scan(&body)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var q struct {
		Data struct{ Options []struct{ ID string } }
	}
	if err = json.Unmarshal(body, &q); err != nil {
		return err
	}
	if option == "" || !slices.ContainsFunc(q.Data.Options, func(o struct{ ID string }) bool { return o.ID == option }) {
		return ErrNoOption
	}
	var now bool
	err = tx.QueryRow(ctx, `update session_questions q set option_id = $4,
		answered_at = case when confirm_by > now() then answered_at else now() end,
		answered_by = case when confirm_by > now() then answered_by else $6 end,
		confirm_by = case when confirm_by > now() then confirm_by else now() + make_interval(secs => $5) end
		where session_id = $1 and stream_id = $2 and request_seq = $3 and outcome is null and (option_id is null or option_id = $4)
		and not exists (select from session_work w where w.session_id = q.session_id and w.stream_id = q.stream_id
		and w.start_seq = q.work and w.confirm_by > now())
		returning answered_at = now()`, id.Session, id.Stream, id.Seq, option, grace.Seconds(), by).Scan(&now)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrChanged
	case err != nil || !now:
		return err
	}
	return trail.did(ctx, v1.AuditAnswer, id.Session)
}

type ActivityCommand struct {
	Seq    int64
	Option string
	Until  time.Time
}

// A missed confirmation stops retransmission. Only a later harness event
// can settle the work. An individual timeout cannot kill its siblings.
func (s *Store) ActivityCommands(ctx context.Context, r Receiver) ([]ActivityCommand, error) {
	rows, err := s.pool.Query(ctx, `select start_seq, '' as option, confirm_by from session_work
		where session_id = $1 and stream_id = $2 and ended_at is null and cancellable and confirm_by > now()
		union all
		select request_seq, option_id, confirm_by from session_questions q
		where session_id = $1 and stream_id = $2 and outcome is null and confirm_by > now()
		and not exists (select from session_work w where w.session_id = q.session_id and w.stream_id = q.stream_id
		and w.start_seq = q.work and w.confirm_by > now())`, r.Session, r.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ActivityCommand])
}
