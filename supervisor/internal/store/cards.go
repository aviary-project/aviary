package store

import (
	"context"
	"encoding/json"
	"errors"
	"math"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store/internal/db"
	"aviary/supervisor/internal/turnrecord"
)

// A card contains display values only. Never resume a writer from this view.
type Card struct {
	Turn
	Revision int64
	// From sent the turn's message, and Canceller cancelled the turn, if it
	// ended cancelled at someone's request.
	From, Canceller Principal
	ParentSession   uuid.UUID
	// Replaced reports that an edited message took the turn's place, and Replaceable
	// that one can.
	Replaced, Replaceable bool
	Message               json.RawMessage
	Items                 []turnrecord.Item
	// Excerpts tell of the turn's message and failure. Each item has its own.
	Excerpts                         []v1.Excerpt
	NextItem, LastMessageItem        int
	Waiting                          []turnrecord.Request
	Final                            *turnrecord.Item
	Earlier                          bool
	LastSurfaceItem, previousSurface int
	SingleSurface                    *turnrecord.Item
}

func cardTurn(r db.ListTurnCardsRow) db.Turn {
	var replaces *int32
	if r.Place != r.Seq {
		replaces = &r.Place
	}
	return db.Turn{
		ID: r.ID, SessionID: r.SessionID, Seq: r.Seq, State: r.State, CreatedAt: r.CreatedAt,
		StatusChangedAt: r.StatusChangedAt, DispatchedAt: r.DispatchedAt, StartedAt: r.StartedAt,
		EndedAt: r.EndedAt, WaitingSince: r.WaitingSince, CancelRequestedAt: r.CancelRequestedAt,
		StopReason: r.StopReason, FailureReason: r.FailureReason, FailureMessage: &r.FailureMessage, FailureData: r.FailureData,
		TotalTokens: r.TotalTokens, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, ThoughtTokens: r.ThoughtTokens,
		CachedReadTokens: r.CachedReadTokens, CachedWriteTokens: r.CachedWriteTokens,
		SenderID: r.SenderID, CancelledBy: r.CancelledBy,
		RecordIncomplete: r.RecordIncomplete, ForgottenAt: r.ForgottenAt, ForgottenAfter: r.ForgottenAfter, ControlDeadline: r.ControlDeadline,
		ExecutionID: r.ExecutionID, OutcomeUnknown: r.OutcomeUnknown,
		LastOutputSeq: r.LastOutputSeq, RecordedSeq: r.RecordedSeq, GeneratedBytes: r.GeneratedBytes,
		ParentTurnID: r.ParentTurnID, RootTurnID: r.RootTurnID, Replaces: replaces,
	}
}

func dueCards(rows []db.ListTurnCardsRow) []uuid.UUID {
	var due []uuid.UUID
	for _, row := range rows {
		if quarantineDue(cardTurn(row), row.ObservedAt) {
			due = append(due, row.ID)
		}
	}
	return due
}

// Cards selects the turns, their item prefixes and open questions at one
// instant. admit must not wait inside the snapshot.
func (s *Store) Cards(ctx context.Context, session uuid.UUID, before, limit int, admit func(count int) error) ([]Card, error) {
	for publish := true; ; publish = false {
		tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return nil, err
		}
		defer tx.Rollback(ctx)
		q := s.queries.WithTx(tx)
		rows, err := q.ListTurnCards(ctx, db.ListTurnCardsParams{SessionIds: []uuid.UUID{session}, Before: int64(before), Count: int32(limit), History: true})
		if err != nil {
			return nil, err
		}
		if due := dueCards(rows); publish && len(due) > 0 {
			if err := tx.Rollback(ctx); err != nil {
				return nil, err
			}
			if err := s.queries.PublishQuarantines(ctx, due); err != nil {
				return nil, err
			}
			continue
		}
		if admit != nil {
			if err := admit(len(rows)); err != nil {
				return nil, err
			}
		}
		cards := cardsFrom(rows)
		if err := readCards(ctx, tx, cards, 0, nil); err != nil {
			return nil, err
		}
		for i := range cards {
			c := &cards[i]
			if c.WaitingSince != nil && c.CancelRequestedAt == nil && c.Failure == nil {
				if err := cardQuestions(ctx, q, map[uuid.UUID]*Card{c.ID: c}, false); err != nil {
					return nil, err
				}
			}
		}
		return cards, tx.Commit(ctx)
	}
}

func cardsFrom(rows []db.ListTurnCardsRow) []Card {
	cards := make([]Card, len(rows))
	for i, row := range rows {
		c := &cards[i]
		c.Turn = turnFromAt(cardTurn(row), row.ObservedAt)
		c.From = Principal{ID: row.SenderID, Kind: row.SenderKind, Name: row.SenderName}
		if row.CancellerKind != "" {
			c.Canceller = Principal{ID: *row.CancelledBy, Kind: row.CancellerKind, Name: row.CancellerName}
		}
		if row.ParentSessionID != nil {
			c.ParentSession = *row.ParentSessionID
		}
		c.Replaced, c.Replaceable = row.Replaced, row.Replaceable && !row.Replaced
		c.Revision = row.RecordRevision
		c.LastMessageItem = int(row.LastMessageItem)
		if len(row.ResultSurfaces) > 0 {
			c.LastSurfaceItem = int(row.ResultSurfaces[0])
			if len(row.ResultSurfaces) > 1 {
				c.previousSurface = int(row.ResultSurfaces[1])
			}
		}
		c.Message = row.Message
		if row.MessageBytes > 0 && row.Message == nil {
			preview := map[string]any{"role": "ROLE_USER", "parts": []map[string]string{{"text": row.Preview}}}
			if row.PreviewMessageID != "" {
				preview["messageId"] = row.PreviewMessageID
			}
			if row.SurfaceTask != "" {
				preview["referenceTaskIds"] = []string{row.SurfaceTask}
			}
			c.Message, _ = json.Marshal(preview)
			c.detail("/message", MessageBody, row.MessageBytes, true)
			c.Excerpts[len(c.Excerpts)-1].Media = row.PreviewFiles
		}
		if row.FailureBytes > int32(len(row.FailureMessage)) {
			c.detail("/failure/message", FailureMessageBody, row.FailureBytes, false)
		}
		if row.DataBytes > 0 && row.FailureData == nil {
			c.detail("/failure/data", FailureDataBody, row.DataBytes, true)
		}
	}
	return cards
}

// cardQuestions adds each turn's open questions: all of them, or else those on
// the card's items and the first.
func cardQuestions(ctx context.Context, q *db.Queries, cards map[uuid.UUID]*Card, all bool) error {
	if len(cards) == 0 {
		return nil
	}
	var params db.CardRequestsParams
	for id, c := range cards {
		last := len(c.Items)
		if all {
			last = math.MaxInt32
		}
		params.TurnIds = append(params.TurnIds, id)
		params.LastItems = append(params.LastItems, int32(last))
	}
	rows, err := q.CardRequests(ctx, params)
	if err != nil {
		return err
	}
	for _, r := range rows {
		c := cards[r.TurnID]
		waiting := turnrecord.Request{ID: r.RequestID, ItemSeq: int(r.ItemSeq)}
		if r.SurfaceID != nil {
			waiting.Surface = *r.SurfaceID
		}
		c.Waiting = append(c.Waiting, waiting)
	}
	return nil
}

// Answers change the revision even when the runner has no new output.
func (s *Store) CardCurrent(ctx context.Context, id uuid.UUID, revision int64) (bool, error) {
	var current bool
	err := s.pool.QueryRow(ctx, "select exists(select from turns where id=$1 and record_revision=$2)", id, revision).Scan(&current)
	return current, err
}

func (c *Card) detail(at, id string, size int32, isJSON bool) {
	c.Excerpts = append(c.Excerpts, v1.Excerpt{TurnID: c.ID.String(), Body: v1.Body{At: at, ID: id, End: int64(size), JSON: isJSON}})
}

// ItemsQuery selects a page of a turn's items.
type ItemsQuery struct {
	// After is the position of the item before the page.
	After int
	// Since, if it is not nil, leaves out the items that did not change after
	// this revision.
	Since *int64
	// Revision, if it is not nil, is the only one that the page may be of.
	Revision *int64
}

// CardItems returns a page of the turn's items as they are now, with all of
// its open questions. If a checkpoint or an answer changed the turn since the
// revision that the query names, it returns ErrChanged.
func (s *Store) CardItems(ctx context.Context, session, id uuid.UUID, query ItemsQuery) (Card, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Card{}, err
	}
	defer tx.Rollback(ctx)
	var current int64
	var waiting bool
	err = tx.QueryRow(ctx, `select record_revision, waiting_since is not null and cancel_requested_at is null and failure_reason is null from turns where session_id=$1 and id=$2`, session, id).Scan(&current, &waiting)
	if errors.Is(err, pgx.ErrNoRows) {
		return Card{}, ErrNotFound
	}
	if err != nil {
		return Card{}, err
	}
	if query.Revision != nil && current != *query.Revision {
		return Card{}, ErrChanged
	}
	cards := []Card{{Turn: Turn{ID: id}, Revision: current}}
	if err := readCards(ctx, tx, cards, query.After, query.Since); err != nil {
		return Card{}, err
	}
	if waiting {
		if err := cardQuestions(ctx, s.queries.WithTx(tx), map[uuid.UUID]*Card{id: &cards[0]}, true); err != nil {
			return Card{}, err
		}
	}
	return cards[0], tx.Commit(ctx)
}

const CardItemLimit = 32

func readCards(ctx context.Context, tx pgx.Tx, cards []Card, after int, since *int64) error {
	if len(cards) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(cards))
	for i := range cards {
		ids[i] = cards[i].ID
	}
	// Read one extra item per turn, leaving its payload for the next page.
	rows, err := tx.Query(ctx, `select k.n, i.seq,
			case when i.nth < $3 then i.item end,
			case when i.nth < $3 then i.message_id else '' end,
			case when i.nth < $3 then i.fields end
		from unnest($1::uuid[]) with ordinality k(id,n)
		cross join lateral (
			select seq, item, message_id, fields, row_number() over (order by seq) as nth from turn_items
			where turn_id=k.id and seq>$2 and ($4::bigint is null or revision>$4) order by seq limit $3
		) i order by k.n, i.seq`, ids, after, CardItemLimit+1, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var n, seq int
		var header, fields []byte
		var message string
		if err := rows.Scan(&n, &seq, &header, &message, &fields); err != nil {
			return err
		}
		c := &cards[n-1]
		if since == nil && seq != after+len(c.Items)+1 {
			return turnrecord.ErrConflict
		}
		if len(c.Items) == CardItemLimit {
			c.NextItem = c.Items[CardItemLimit-1].Seq
			continue
		}
		item, err := itemFrom(seq, message, header, fields)
		if err != nil {
			return err
		}
		c.Items = append(c.Items, item)
	}
	return rows.Err()
}

// Partial reports whether the card lacks what a live record goes on from.
func (c *Card) Partial() bool {
	return c.NextItem != 0 || !turnrecord.Continues(c.Items)
}

// SurfaceAsked checks a follow-up action without loading any bodies.
func (s *Store) SurfaceAsked(ctx context.Context, id uuid.UUID, surface string) (bool, error) {
	// A tool ID elsewhere in the turn can contain an escaped NUL.
	// Decode only surface headers, in Go, as in a history read.
	rows, err := s.pool.Query(ctx, `select item from turn_items where turn_id=$1 and item::text like '%"type":"surface"}'`, id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var header struct {
			ID    string
			Asked bool
		}
		if err := rows.Scan(&header); err != nil {
			return false, err
		}
		if header.ID == surface {
			return header.Asked, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return false, ErrNotFound
}

// TaskStatus polls the same bounded failure fields as a task read.
func (s *Store) TaskStatus(ctx context.Context, id uuid.UUID) (Card, error) {
	for publish := true; ; publish = false {
		rows, err := s.queries.ListTurnCards(ctx, db.ListTurnCardsParams{TaskIds: []uuid.UUID{id}, History: true, OmitInput: true})
		if err != nil {
			return Card{}, err
		}
		if len(rows) == 0 {
			return Card{}, ErrNotFound
		}
		if due := dueCards(rows); publish && len(due) > 0 {
			if err := s.queries.PublishQuarantines(ctx, due); err != nil {
				return Card{}, err
			}
			continue
		}
		return cardsFrom(rows)[0], nil
	}
}
