package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store/internal/db"
	"aviary/supervisor/internal/turnrecord"
)

// CreateSession opens a session and queues its owner's first message.
// The parent links sessions only. For a delegated turn, use Submit with
// Submission.Delegation. A missing or deleted agent gives ErrNotFound or
// ErrAgentDeleted. A refused message leaves no session behind.
func (s *Store) CreateSession(ctx context.Context, agentID, turnID uuid.UUID, message json.RawMessage, maxQueued int, parent *Session, owner uuid.UUID, files ...uuid.UUID) (Session, Turn, int, error) {
	return s.Submit(ctx, turnID, Submission{
		AgentID: agentID, ParentSession: parent, Message: message, Sender: Principal{ID: owner}, Files: files,
	}, Limits{Queued: maxQueued})
}

// CreateTurn queues the owner's next message and returns the queue size.
// A zero maxQueued disables the limit of the queue.
func (s *Store) CreateTurn(ctx context.Context, id, sessionID uuid.UUID, message json.RawMessage, sender uuid.UUID, maxQueued int, files ...uuid.UUID) (Turn, int, error) {
	_, turn, queued, err := s.Submit(ctx, id, Submission{SessionID: sessionID, Message: message, Sender: Principal{ID: sender}, Files: files}, Limits{Queued: maxQueued})
	return turn, queued, err
}

// Submission queues a message in SessionID or opens a session with AgentID,
// which gets the Title, and a Folder of its own if that is set.
// Key identifies an initial send across Supervisors. Answers have their own keys.
type Submission struct {
	AgentID, SessionID uuid.UUID
	ParentSession      *Session
	Title              string
	Folder             bool
	Delegation         Delegation
	Sender             Principal
	Files              []uuid.UUID
	Message            json.RawMessage
	Key                []byte
	// Replaces is the turn of the session whose place the message takes, with that of all
	// after it up to Latest, the session's last turn as the sender knows it.
	Replaces, Latest uuid.UUID
	// Waiter is the session whose turn waits for the outcome, if one does.
	Waiter uuid.UUID
}

// Limits are what turns must fit into, for the installation and for each
// limited sender. Zero is no limit.
type Limits struct {
	Queued, QueuedPerSender int
	// Places and PlacesPerSender are how many sandboxes the workers hold at
	// once, of everyone and of a sender, and Room reports whether they have room
	// for that of the target when only the others are left. Only a submission
	// that another turn waits for is checked against them, and it needs Room.
	Places, PlacesPerSender int
	Room                    func(target Occupant, others []Occupant) bool
}

// Occupant is a session as one that takes room on a worker.
type Occupant struct {
	// Defined is what the session's agent names for its sandbox, and Made what the one
	// that it has was made of, or zero without any.
	Defined Definition
	Made    MadeOf
	// Worker is empty unless the sandbox is awake.
	Worker string
}

// A request can have this many delegated turns that have not ended, and go
// through as many in a row. The latter stops agents that keep calling each
// other, as a hop limit does.
const (
	maxDelegated       = 64
	maxDelegationDepth = 64
)

// Refusals of a delegation. An agent reads their texts.
var (
	ErrDelegation      = errors.New("only the one turn that is running in a session can start a task; this one has stopped, or background work could have sent the message")
	ErrDelegated       = errors.New("the request already has 64 tasks that have not ended; wait for one of them, or do the work yourself")
	ErrDelegationDepth = errors.New("the request has gone through 64 tasks in a row; do the work yourself")
	ErrDeadlock        = errors.New("the task might never start while this turn waits for it; do the work yourself, or send the message with returnImmediately and end the turn")
)

var ErrSubmitted = errors.New("message ID already submitted")

// Refusals of an edited message.
var (
	ErrOutdated       = errors.New("the session has gone on since the sender read it")
	ErrNotReplaceable = errors.New("the agent cannot go back to before the message")
)

// Submit commits the message and its key together with any new session,
// claimed files and storage charges. A duplicate rolls all of them back.
func (s *Store) Submit(ctx context.Context, id uuid.UUID, in Submission, limits Limits) (Session, Turn, int, error) {
	if err := s.previewTurn(ctx, in.Sender.ID, in.Message); err != nil {
		return Session{}, Turn{}, 0, err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Session{}, Turn{}, 0, err
	}
	defer tx.Rollback(ctx)
	queries := s.queries.WithTx(tx)
	if in.Sender.Kind == v1.KindKey {
		// It can have been revoked since it sent this. EmptyKey waits for what is here
		// before.
		if _, err := queries.HoldKey(ctx, in.Sender.ID); errors.Is(err, pgx.ErrNoRows) {
			return Session{}, Turn{}, 0, ErrKeyRevoked
		} else if err != nil {
			return Session{}, Turn{}, 0, err
		}
	}
	sessionID := in.SessionID
	var opened Session
	if sessionID == uuid.Nil {
		opened, err = openSession(ctx, queries, in)
		if err != nil {
			return Session{}, Turn{}, 0, err
		}
		sessionID = opened.ID
	} else {
		// Lock the session before its status, as EndTurn does. Read the next
		// sequence number in a separate statement after any prior writer commits.
		owner, err := queries.SetSessionActive(ctx, sessionID)
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, Turn{}, 0, ErrNotFound
		}
		if err != nil {
			return Session{}, Turn{}, 0, err
		}
		if owner != in.Sender.ID {
			return Session{}, Turn{}, 0, ErrNotOwner
		}
	}
	turn, queued, err := s.queue(ctx, queries, id, sessionID, in, limits)
	if err != nil {
		return Session{}, Turn{}, 0, err
	}
	return opened, turn, queued, tx.Commit(ctx)
}

func openSession(ctx context.Context, queries *db.Queries, in Submission) (Session, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Session{}, err
	}
	params := db.CreateSessionParams{ID: id, AgentID: in.AgentID, Title: in.Title, InFolder: in.Folder, OwnerID: in.Sender.ID}
	if parent := in.ParentSession; parent != nil {
		if in.Sender.ID != parent.Owner {
			return Session{}, ErrNotOwner
		}
		root := parent.RootID()
		params.ParentID, params.RootID, params.Depth = &parent.ID, &root, int32(parent.Depth+1)
	}
	row, err := queries.CreateSession(ctx, params)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := queries.GetAgent(ctx, in.AgentID); errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrNotFound
		} else if err != nil {
			return Session{}, err
		}
		return Session{}, ErrAgentDeleted
	}
	if err != nil {
		return Session{}, err
	}

	return sessionFrom(row), nil
}

func (s *Store) SubmittedTurn(ctx context.Context, key []byte) (uuid.UUID, error) {
	id, err := s.queries.SubmittedTurn(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

func (s *Store) SameMessage(ctx context.Context, id uuid.UUID, message json.RawMessage) (bool, error) {
	same, err := s.queries.SameMessage(ctx, db.SameMessageParams{TurnID: id, Sent: message})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	return same, err
}

func (s *Store) queue(ctx context.Context, queries *db.Queries, id, sessionID uuid.UUID, in Submission, limits Limits) (Turn, int, error) {
	params := db.CreateTurnParams{ID: id, SessionID: sessionID, Message: in.Message, SubmissionKey: in.Key}
	delegated := in.Delegation.Parent != uuid.Nil
	if delegated {
		depth, err := queries.DelegationDepth(ctx, db.DelegationDepthParams{
			ParentID: in.Delegation.Parent, RootID: in.Delegation.Root, TargetID: sessionID,
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return Turn{}, 0, ErrDelegation
		case err != nil:
			return Turn{}, 0, err
		case depth > maxDelegationDepth:
			return Turn{}, 0, ErrDelegationDepth
		}
		params.ParentTurnID, params.RootTurnID, params.Depth = &in.Delegation.Parent, &in.Delegation.Root, depth
	}
	if in.Replaces != uuid.Nil {
		from, err := replaced(ctx, queries, sessionID, in)
		if err != nil {
			return Turn{}, 0, err
		}
		params.Replaces = &from
	}
	row, err := queries.CreateTurn(ctx, params)
	switch {
	case violates(err, "turn_messages_submission"):
		return Turn{}, 0, ErrSubmitted
	case errors.Is(err, pgx.ErrNoRows):
		// The session is locked, so it is as the insert found it.
		session, err := queries.GetSession(ctx, sessionID)
		if err != nil {
			return Turn{}, 0, err
		}
		if session.EndedAt == nil {
			return Turn{}, 0, ErrAgentDeleted
		}
		return Turn{}, 0, ErrSessionEnded
	case err != nil:
		return Turn{}, 0, err
	}
	if files := in.Files; len(files) > 0 {
		named, err := queries.NameFiles(ctx, db.NameFilesParams{TurnID: &id, Ids: files})
		if err != nil {
			return Turn{}, 0, err
		}
		if named != int64(len(files)) {
			return Turn{}, 0, ErrFileTaken
		}
	}
	cost, err := queries.ChargeTurn(ctx, db.ChargeTurnParams{TurnID: id, PrincipalID: row.SenderID, Base: turnOverhead})
	if err != nil {
		return Turn{}, 0, err
	}
	// The sender's account makes counts of one sender exact. What all of
	// them share needs the queue lock. Acquire both together after the
	// session and files are settled.
	if err := s.allocateTurn(ctx, queries, row.SenderID, cost, nil, limits.Queued > 0 || delegated); err != nil {
		return Turn{}, 0, err
	}
	// Count in a fresh snapshot after both locks are ours.
	queued, err := countQueued(ctx, queries, row.SenderID, limits)
	if err != nil {
		return Turn{}, 0, err
	}
	if delegated {
		if err := checkDelegated(ctx, queries, sessionID, in, limits); err != nil {
			return Turn{}, 0, err
		}
	}
	return turnFrom(db.Turn(row)), queued, nil
}

// replaced returns the number of the first of the turns whose place the message takes, with
// that of all after it. They stay as they are: that they are replaced follows from the new
// turn.
func replaced(ctx context.Context, queries *db.Queries, session uuid.UUID, in Submission) (int32, error) {
	turn, err := queries.TurnToReplace(ctx, db.TurnToReplaceParams{ID: in.Replaces, SessionID: session})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, ErrNotFound
	case err != nil:
		return 0, err
	case turn.Replaced, turn.Latest != in.Latest:
		return 0, ErrOutdated
	case turn.Busy:
		return 0, ErrSessionBusy
	case !turn.Replaceable:
		return 0, ErrNotReplaceable
	}
	return turn.Place, nil
}

// Count the new turn too. Only queued turns occupy a place, so dispatch,
// cancellation and expiry free it without a separate counter to reconcile.
func countQueued(ctx context.Context, queries *db.Queries, sender uuid.UUID, limits Limits) (int, error) {
	counts, err := queries.CountQueuedTurns(ctx, sender)
	if err != nil {
		return 0, err
	}
	if limits.Queued > 0 && counts.Total > int64(limits.Queued) {
		return 0, ErrQueueFull
	}
	own := limits.QueuedPerSender
	if own > 0 && limits.Queued > 1 {
		// Leave one place per 64, rounded up (8 in the default 500).
		// A single sender cannot borrow these even when alone: queued
		// turns cannot be evicted when a different sender arrives.
		own = min(own, limits.Queued-1-(limits.Queued-1)/64)
	}
	if own > 0 && Limited(sender) && counts.BySender > int64(own) {
		return 0, ErrSenderQueueFull
	}
	return int(counts.Total), nil
}

// checkDelegated counts the new turn too, under the queue lock.
func checkDelegated(ctx context.Context, queries *db.Queries, sessionID uuid.UUID, in Submission, limits Limits) error {
	n, err := queries.CountDelegatedTurns(ctx, in.Delegation.Root)
	if err != nil {
		return err
	}
	if n > maxDelegated {
		return ErrDelegated
	}
	if in.Waiter != uuid.Nil {
		starts, err := canStart(ctx, queries, in.Sender.ID, in.Waiter, sessionID, limits)
		if err != nil {
			return err
		}
		if !starts {
			return ErrDeadlock
		}
	}
	return nil
}

// CanStart reports whether a queued turn of the target gets a place at some
// time although the waiter's turn waits for it. Both are the sender's
// sessions.
func (s *Store) CanStart(ctx context.Context, sender, waiter, target uuid.UUID, limits Limits) (bool, error) {
	return canStart(ctx, s.queries, sender, waiter, target, limits)
}

// One place that is free, or is held by a turn that ends by itself, lets
// the turns in the queue run one after the other, if each has room there. The
// place that a session has already lets its own turns do so. None of them starts
// before a turn of that session that waits for it has ended.
func canStart(ctx context.Context, queries *db.Queries, sender, waiter, target uuid.UUID, limits Limits) (bool, error) {
	if waiter == target {
		return false, nil
	}
	rows, err := queries.StuckWorkerPlaces(ctx, db.StuckWorkerPlacesParams{SenderID: sender, Waiter: waiter, Target: target})
	if err != nil {
		return false, err
	}
	var next, stuck []Occupant
	own := 0
	for _, row := range rows {
		each := Occupant{
			Defined: Definition{Name: row.Defined, Image: row.Image, Size: Size{row.Cpu, row.Memory}},
			Made:    MadeOf{Name: row.SandboxDefinition, Size: Size{row.SandboxCpu, row.SandboxMemory}}, Worker: row.SandboxWorker,
		}
		// Any other that is stuck has a place, and what it waits for is awaited too.
		if row.Awaited && !row.GoesOn && (row.ID == target || !row.Stuck) {
			next = append(next, each)
		}
		if row.Stuck {
			stuck = append(stuck, each)
		}
		if row.BySender {
			own++
		}
	}
	if len(next) == 0 {
		return true, nil
	}
	if limits.PlacesPerSender > 0 && own >= limits.PlacesPerSender || limits.Places > 0 && len(stuck) >= limits.Places {
		return false, nil
	}
	return !slices.ContainsFunc(next, func(one Occupant) bool { return !limits.Room(one, stuck) }), nil
}

// AgentTurn returns the turn of the agent, and its session. It does not publish a
// status change.
func (s *Store) AgentTurn(ctx context.Context, agent, id uuid.UUID) (Turn, Session, error) {
	row, err := s.queries.GetAgentTurn(ctx, db.GetAgentTurnParams{AgentID: agent, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Turn{}, Session{}, ErrNotFound
	}
	if err != nil {
		return Turn{}, Session{}, err
	}
	turn := Turn{ID: row.ID, SessionID: row.SessionID, Seq: int(row.Seq), State: row.State, EndedAt: row.EndedAt, CancelRequestedAt: row.CancelRequestedAt}
	if row.FailureReason != nil {
		turn.Failure = &Failure{Reason: *row.FailureReason}
	}
	return turn, sessionFrom(row.Session), nil
}

// Turn publishes a due quarantine before returning the visible status.
func (s *Store) Turn(ctx context.Context, id uuid.UUID) (Turn, error) {
	row, err := s.queries.GetTurn(ctx, id)
	if err == nil && quarantineDue(row.Turn, row.ObservedAt) {
		if err := s.queries.PublishQuarantines(ctx, []uuid.UUID{id}); err != nil {
			return Turn{}, err
		}
		row, err = s.queries.GetTurn(ctx, id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Turn{}, ErrNotFound
	}
	return turnFromAt(row.Turn, row.ObservedAt), err
}

func (s *Store) HasUnfinishedTurn(ctx context.Context, sessionID uuid.UUID) (bool, error) {
	return s.queries.HasUnfinishedTurn(ctx, sessionID)
}

// Turns returns up to limit turns of the session with sequence numbers below
// before, newest first.
func (s *Store) Turns(ctx context.Context, sessionID uuid.UUID, before, limit int) ([]Turn, error) {
	rows, err := s.queries.ListTurns(ctx, db.ListTurnsParams{
		SessionID: sessionID, Before: int32(before), Count: int32(limit),
	})
	if err != nil {
		return nil, err
	}
	turns := make([]Turn, len(rows))
	for i, row := range rows {
		turns[i] = turnFrom(row)
	}
	return turns, nil
}

// LastTurn is the newest turn and, if a turn waits for an answer, its ID.
// The turn waiting may be older than a message in the queue.
type LastTurn struct {
	Turn
	// Turns is how many turns the session has, but for those that were replaced.
	Turns         int
	WaitingTurnID *uuid.UUID
	// Asked is what the waiting turn asks first.
	Asked *Asked
	// SessionWaitsSince is when the session began to wait for an answer that
	// a turn or background work asked for. It is nil unless the session waits.
	SessionWaitsSince *time.Time
}

// LastTurns returns the newest turn of each of the sessions, keyed by session ID.
func (s *Store) LastTurns(ctx context.Context, sessionIDs []uuid.UUID) (map[uuid.UUID]LastTurn, error) {
	rows, err := s.turnSummaries(ctx, db.ListTurnCardsParams{SessionIds: sessionIDs, Before: 1 << 31, Count: 1})
	if err != nil {
		return nil, err
	}
	turns := make(map[uuid.UUID]LastTurn, len(rows))
	for _, row := range rows {
		last := LastTurn{
			Turn: turnFromAt(cardTurn(row), row.ObservedAt), Turns: int(row.SessionTurns), WaitingTurnID: row.WaitingTurnID, SessionWaitsSince: row.SessionWaitsSince,
		}
		if row.Asks {
			last.Asked = &Asked{Surface: row.AsksSurface, ToolKind: row.AsksToolKind, Title: row.AsksTitle, Description: row.AsksDescription}
		}
		turns[row.SessionID] = last
	}
	return turns, nil
}

// turnSummaries reads the turns with a preview of their failures.
func (s *Store) turnSummaries(ctx context.Context, params db.ListTurnCardsParams) ([]db.ListTurnCardsRow, error) {
	rows, err := s.queries.ListTurnCards(ctx, params)
	if err != nil {
		return nil, err
	}
	if due := dueCards(rows); len(due) > 0 {
		if err := s.queries.PublishQuarantines(ctx, due); err != nil {
			return nil, err
		}
		rows, err = s.queries.ListTurnCards(ctx, params)
		if err != nil {
			return nil, err
		}
	}
	for i := range rows {
		if rows[i].FailureBytes > int32(len(rows[i].FailureMessage)) {
			rows[i].FailureMessage += "…"
		}
	}
	return rows, nil
}

// Call is a turn that an agent began over A2A, and its session.
type Call struct {
	Turn    Turn
	Session Session
}

// Calls returns a page of the turns that the session's agent began in other sessions,
// newest first: those before the turn with the ID, in sessions that the viewer of their
// space sees.
func (s *Store) Calls(ctx context.Context, viewers map[uuid.UUID]Viewer, session, before uuid.UUID, limit int) ([]Call, error) {
	calls := db.ListCallsParams{SessionID: session, Before: before, Count: int32(limit)}
	for space, viewer := range viewers {
		if owner := viewer.whose(false); owner == nil {
			calls.OpenIds = append(calls.OpenIds, space)
		} else {
			calls.SpaceIds, calls.OwnerID = append(calls.SpaceIds, space), *owner
		}
		if viewer.Agents != nil {
			// Only a key is narrowed to agents, and it is in one space.
			calls.AgentIds = viewer.Agents
		}
	}
	rows, err := s.queries.ListCalls(ctx, calls)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.TurnID
	}
	summaries, err := s.turnSummaries(ctx, db.ListTurnCardsParams{TaskIds: ids})
	if err != nil {
		return nil, err
	}
	turns := make(map[uuid.UUID]Turn, len(summaries))
	for _, row := range summaries {
		turns[row.ID] = turnFromAt(cardTurn(row), row.ObservedAt)
	}
	listed := make([]Call, 0, len(rows))
	for _, row := range rows {
		// The session can be deleted between the reads.
		if turn, ok := turns[row.TurnID]; ok {
			listed = append(listed, Call{Turn: turn, Session: sessionFrom(row.Session)})
		}
	}
	return listed, nil
}

// QueuedTurn is a queued turn with its session's sandbox.
type QueuedTurn struct {
	Sender, TurnID, SessionID uuid.UUID
	// Agent is whom the message is to, in Space, and SentAt when it was sent.
	Agent, Space uuid.UUID
	SentAt       time.Time
	// Defined is what the session's agent names for its sandbox.
	Defined Definition
	// The sandbox fields are empty if the session has no sandbox.
	Sandbox, SandboxUID, SandboxState string
	Made                              MadeOf
	// Atespace holds the sandboxes of the agent's space.
	Atespace string
	// QueuedSince is the later of the message and the end of earlier
	// turns in the session, on the database clock.
	QueuedSince time.Time
}

// NextTurns returns queued turns that are next in their sessions,
// in rounds by sender. The limit applies separately to awake sandboxes and all others.
// It leaves out turns for which their senders have no place left, as PlacesOf counts
// them.
func (s *Store) NextTurns(ctx context.Context, limit, anyones int) ([]QueuedTurn, error) {
	rows, err := s.queries.NextTurns(ctx, db.NextTurnsParams{Max: int32(limit), Anyones: int32(anyones), Unlimited: Admin.ID})
	if err != nil {
		return nil, err
	}
	turns := make([]QueuedTurn, len(rows))
	for i, row := range rows {
		turns[i] = QueuedTurn{
			Sender: row.SenderID, TurnID: row.TurnID, SessionID: row.SessionID,
			Defined: Definition{Name: row.Defined, Image: row.Image, Size: Size{row.Cpu, row.Memory}},
			Agent:   row.AgentID, Space: row.SpaceID, SentAt: row.SentAt,
			Sandbox: row.Sandbox, SandboxUID: row.SandboxUid, SandboxState: row.SandboxState,
			Made:     MadeOf{Name: row.SandboxDefinition, Size: Size{row.SandboxCpu, row.SandboxMemory}},
			Atespace: row.Atespace, QueuedSince: row.QueuedSince,
		}
	}
	return turns, nil
}

// DispatchTurn dispatches a turn of an unlimited sender, returning zero if it
// already left the queue or needs a sender reservation.
func (s *Store) DispatchTurn(ctx context.Context, turnID uuid.UUID) (time.Time, error) {
	return s.DispatchReserved(ctx, turnID, false, nil)
}

// DispatchReserved exchanges a live reservation for the dispatched turn
// atomically. Turns of an unlimited sender have no reservation.
func (s *Store) DispatchReserved(ctx context.Context, turnID uuid.UUID, awake bool, token *uuid.UUID) (time.Time, error) {
	dispatched, err := s.queries.DispatchTurn(ctx, db.DispatchTurnParams{ID: turnID, Awake: awake, Token: token, Unlimited: Admin.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	return dispatched, err
}

// ExpireTurns expires and returns the next turns in their sessions
// for which more than wait has passed since QueuedSince.
func (s *Store) ExpireTurns(ctx context.Context, wait time.Duration) ([]Turn, error) {
	rows, err := s.queries.ExpireTurns(ctx, wait.Seconds())
	if err != nil {
		return nil, err
	}
	turns := make([]Turn, len(rows))
	for i, row := range rows {
		turns[i] = turnFrom(row)
	}
	return turns, nil
}

// DispatchedTurn is a dispatched turn that has not ended.
type DispatchedTurn struct {
	ID uuid.UUID
	// Cancelling is how long ago cancellation was requested, or zero if it
	// was not.
	Cancelling time.Duration
	CheckInput bool
	// Rarely is set if the turn is quarantined, in a session that goes on.
	Rarely bool
}

func (s *Store) DispatchedTurns(ctx context.Context) ([]DispatchedTurn, error) {
	rows, err := s.queries.DispatchedTurns(ctx)
	if err != nil {
		return nil, err
	}
	turns := make([]DispatchedTurn, len(rows))
	for i, row := range rows {
		turns[i] = DispatchedTurn{ID: row.ID, Cancelling: seconds(row.Cancelling), CheckInput: row.CheckInput, Rarely: row.Rarely}
	}
	return turns, nil
}

// UnfinishedTurn is a turn that has not ended, as the state metrics count it.
type UnfinishedTurn struct {
	// State is TurnQueued, TurnDispatching or TurnRunning.
	State string
	// Started reports whether the turn has started: its harness was ready for
	// the message.
	Started bool
	// Waiting reports whether the turn waits for a person's answer.
	Waiting     bool
	Quarantined bool
	// Age is how long ago the turn left the queue or, for a queued turn, how
	// long ago its message was sent.
	Age time.Duration
}

// UnfinishedTurns returns the turns that have not ended, in no particular
// order.
func (s *Store) UnfinishedTurns(ctx context.Context) ([]UnfinishedTurn, error) {
	rows, err := s.queries.ListUnfinishedTurns(ctx)
	if err != nil {
		return nil, err
	}
	turns := make([]UnfinishedTurn, len(rows))
	for i, row := range rows {
		turns[i] = UnfinishedTurn{
			State: row.State, Started: row.Started, Waiting: row.Waiting, Quarantined: row.Quarantined, Age: seconds(row.Age),
		}
	}
	return turns, nil
}

// FollowedTurn is a turn with what the Supervisor that follows it needs to
// run it.
type FollowedTurn struct {
	Turn
	Checkpoint TurnCheckpoint
	Clock      TurnClock
	AgentID    uuid.UUID
	// The sandbox fields are empty if the session has no sandbox.
	Sandbox      string
	SandboxUID   string
	SandboxState string
	// Atespace holds the sandboxes of the agent's space.
	Atespace string
	// Dispatched is how long ago the turn was dispatched.
	Dispatched time.Duration
	// Message is the turn's message as the client sent it, or nil if the
	// store does not have it.
	Message json.RawMessage
}

// FollowTurn reads a dispatched turn without claiming it or authorizing
// execution. It returns ErrNotFound for queued or missing turns. To
// continue saved output, load the history with RestoreTurn first.
func (s *Store) FollowTurn(ctx context.Context, turnID uuid.UUID) (FollowedTurn, error) {
	row, err := s.queries.FollowedTurn(ctx, turnID)
	if errors.Is(err, pgx.ErrNoRows) {
		return FollowedTurn{}, ErrNotFound
	}
	if err != nil {
		return FollowedTurn{}, err
	}
	// Control must respect the deadline even before its status is published.
	at := time.Now()
	if quarantineDue(row.Turn, at) {
		row.Turn.StatusChangedAt = row.Turn.ControlDeadline.Truncate(time.Millisecond)
	}
	turn := turnFromAt(row.Turn, at)
	switch turn.State {
	case TurnDispatching, TurnRunning:
	case TurnQueued:
		return FollowedTurn{}, ErrNotFound
	default:
		return FollowedTurn{}, ErrTurnEnded
	}
	followed := FollowedTurn{Clock: clockOf(row.Turn),
		Checkpoint: checkpointOf(row.Turn, int(row.ItemCount)),
		Turn:       turn, AgentID: row.AgentID,
		Atespace: row.Atespace, Dispatched: seconds(row.Dispatched),
	}
	if row.Sandbox != nil {
		followed.Sandbox = *row.Sandbox
		followed.SandboxUID = *row.SandboxUid
	}
	if row.SandboxState != nil {
		followed.SandboxState = *row.SandboxState
	}
	followed.Message = row.Message
	return followed, nil
}

var nulEscape = []byte(`\u0000`)

// HasNUL reports whether a string in the JSON value has a NUL character, which
// PostgreSQL does not take.
func HasNUL(value []byte) bool { return len(withoutNUL(value)) < len(value) }

// withoutNUL returns the JSON value with the NUL characters removed from its
// strings, as a harness may write them in what a tool printed.
func withoutNUL(value json.RawMessage) json.RawMessage {
	if !bytes.Contains(value, nulEscape) {
		return value
	}
	kept := make(json.RawMessage, 0, len(value))
	for i := 0; i < len(value); i++ {
		switch {
		case value[i] != '\\':
			kept = append(kept, value[i])
		case bytes.HasPrefix(value[i:], nulEscape):
			i += len(nulEscape) - 1
		default:
			// Keep the escape whole, so that the backslash it escapes does
			// not begin another.
			kept = append(kept, value[i:min(i+2, len(value))]...)
			i++
		}
	}
	return kept
}

// TurnItems returns the saved items in the order they began, with all of
// their values.
func (s *Store) TurnItems(ctx context.Context, id uuid.UUID) ([]json.RawMessage, error) {
	saved, err := s.ItemsOf(ctx, id)
	if err != nil {
		return nil, err
	}
	items := make([]json.RawMessage, len(saved))
	for i, item := range saved {
		if item, err = whole(ctx, s.pool, id, item); err != nil {
			return nil, err
		}
		items[i] = item.Item
	}
	return items, nil
}

// ItemsOf returns the saved items of the turn as they are stored.
func (s *Store) ItemsOf(ctx context.Context, id uuid.UUID) ([]turnrecord.Item, error) {
	var items []turnrecord.Item
	err := readItems(ctx, s.pool, []uuid.UUID{id}, func(_ uuid.UUID, item turnrecord.Item) error {
		items = append(items, item)
		return nil
	})
	return items, err
}

// Remembered is what the harness of a session remembers, as the runner tells
// when the session's next turn starts: the turns that it has.
type Remembered struct {
	// Turns are the first and the last number of each run of them.
	Turns [][2]int32
	// Left reports that the last one had not ended when the next one came, as
	// when the sandbox went back to a snapshot taken while it ran: the harness
	// has the turn up to there.
	Left bool
	// Waiting is the approval request that the left turn waited for then, up
	// to which the harness has the turn, without the answer. It is empty if
	// the turn did not wait, and the turn counts as forgotten.
	Waiting string
}

// forget records what the agent of the turn's session no longer remembers
// when the turn starts: the turns before it that its harness had and that are
// not among remembered, or all of them if it is nil, and of a left turn what
// came after its waiting request.
func forget(ctx context.Context, q *db.Queries, turn db.StartTurnRow, remembered *Remembered) error {
	lost := db.ForgetTurnsParams{SessionID: turn.SessionID}
	next := int32(1)
	upTo := func(had int32) {
		if next < had {
			lost.Firsts, lost.Lasts = append(lost.Firsts, next), append(lost.Lasts, had-1)
		}
	}
	if remembered != nil {
		for _, run := range remembered.Turns {
			upTo(min(run[0], turn.Seq))
			next = max(next, run[1]+1)
		}
		if remembered.Left && next <= turn.Seq {
			var request *string
			if remembered.Waiting != "" {
				request = &remembered.Waiting
			}
			if err := q.ForgetTurnAfter(ctx, db.ForgetTurnAfterParams{SessionID: turn.SessionID, Seq: next - 1, Request: request}); err != nil {
				return err
			}
		}
	}
	upTo(turn.Seq)
	if len(lost.Firsts) == 0 {
		return nil
	}
	return q.ForgetTurns(ctx, lost)
}

// ReplacedTurns returns the first and the last number of each run of the session's
// turns whose place edited messages took, up to that of the turn seq.
func (s *Store) ReplacedTurns(ctx context.Context, session uuid.UUID, seq int) ([][2]int32, error) {
	rows, err := s.queries.ReplacedTurns(ctx, db.ReplacedTurnsParams{SessionID: session, Seq: int32(seq)})
	if err != nil {
		return nil, err
	}
	runs := make([][2]int32, len(rows))
	for i, run := range rows {
		runs[i] = [2]int32{run.First, run.Last}
	}
	return runs, nil
}

// Origin identifies a sandbox request. TurnID is zero without a unique caller.
type Origin struct {
	TurnID    uuid.UUID
	SessionID uuid.UUID
	// Agent and Space are the names of the agent and its space.
	Agent, Space string
	Sandbox      string
	// Owner is the session's, and Identity that of a person who owns it, or Key the name
	// of the key that does.
	Owner    uuid.UUID
	Identity Identity
	Key      string
	// TokenURL is the URL of the harness's model provider if it takes the
	// owner's token. Only SandboxOrigin tells it.
	TokenURL string
}

// SandboxCaller authenticates active work. Only a unique origin can
// supply the parent and root for a new delegation.
func (s *Store) SandboxCaller(ctx context.Context, sessionID uuid.UUID) (Delegation, error) {
	row, err := s.queries.SandboxCaller(ctx, sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Delegation{}, ErrNotFound
	}
	return Delegation{Parent: row.Parent, Root: row.Root}, err
}

// RunningProvider authenticates the session while a prompt or background work
// is active, and returns the model provider that its harness was set up with.
func (s *Store) RunningProvider(ctx context.Context, sessionID uuid.UUID) (Origin, Provider, error) {
	row, err := s.queries.RunningProvider(ctx, sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Origin{}, Provider{}, ErrNotFound
	}
	if err != nil {
		return Origin{}, Provider{}, err
	}
	provider, err := providerFrom(row.Provider, nil)
	return Origin{
		TurnID: row.TurnID, SessionID: sessionID, Agent: row.Agent, Space: row.Space, Sandbox: row.Sandbox,
		Owner: row.OwnerID, Identity: Identity{Issuer: row.Issuer, Subject: row.Subject}, Key: row.KeyName,
	}, provider, err
}

// HarnessAccess is what decides whether a session's harness gets the values of
// a model provider.
type HarnessAccess struct {
	// Calls means that a turn or its background work may use the provider that
	// the harness was set up with, and Provided that there still is one.
	Calls, Provided bool
	// Busy means that background work goes on, as far as is known.
	Busy bool
}

// HarnessAccess tells why RunningProvider finds no provider.
func (s *Store) HarnessAccess(ctx context.Context, sessionID uuid.UUID) (HarnessAccess, error) {
	row, err := s.queries.HarnessAccess(ctx, sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return HarnessAccess{}, nil
	}
	return HarnessAccess(row), err
}

// RunningMcpServer also requires the server to be enabled for the session.
func (s *Store) RunningMcpServer(ctx context.Context, sessionID uuid.UUID, name string) (Origin, McpServer, error) {
	row, err := s.queries.RunningMcpServer(ctx, db.RunningMcpServerParams{SessionID: sessionID, Server: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return Origin{}, McpServer{}, ErrNotFound
	}
	if err != nil {
		return Origin{}, McpServer{}, err
	}
	server, err := mcpServerFrom(row.McpServer, nil)
	return Origin{
		TurnID: row.TurnID, SessionID: sessionID, Agent: row.Agent, Space: row.Space, Sandbox: row.Sandbox,
		Owner: row.OwnerID, Identity: Identity{Issuer: row.Issuer, Subject: row.Subject}, Key: row.KeyName,
	}, server, err
}

// SandboxOrigin attributes sandbox traffic to the session owner while a
// turn or background work is active. held reports workspace use.
func (s *Store) SandboxOrigin(ctx context.Context, sessionID uuid.UUID) (origin Origin, held bool, err error) {
	row, err := s.queries.SandboxOrigin(ctx, sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Origin{}, false, ErrNotFound
	}
	if err != nil {
		return Origin{}, false, err
	}
	origin = Origin{SessionID: sessionID, Agent: row.Agent, Space: row.Space, Sandbox: row.Sandbox, TokenURL: row.TokenUrl}
	if row.Active {
		origin.TurnID = row.TurnID
		origin.Owner, origin.Identity, origin.Key = row.OwnerID, Identity{Issuer: row.Issuer, Subject: row.Subject}, row.KeyName
	}
	return origin, row.Held, nil
}

// Waited returns how long the turn has waited for people in all, including
// a wait that goes on. It returns ErrNotFound if there is no such turn.
func (s *Store) Waited(ctx context.Context, turnID uuid.UUID) (time.Duration, error) {
	waited, err := s.queries.Waited(ctx, turnID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return seconds(waited), err
}

// CancelTurn cancels the turn at the request of by, which is uuid.Nil if no
// one asked, as when the turn's space is deleted. A queued turn ends at once; a
// dispatched turn is marked, and ends when its harness has stopped. The first
// request names who cancelled the turn. CancelTurn returns the updated turn and
// whether this call requested cancellation first.
// It returns ErrNotFound if there is no such turn.
func (s *Store) CancelTurn(ctx context.Context, id, by uuid.UUID) (Turn, bool, error) {
	var row db.Turn
	err := s.audited(ctx, func(_ pgx.Tx, trail *trail) (err error) {
		row, err = trail.queries.CancelTurn(ctx, db.CancelTurnParams{ID: id, CancelledBy: optionalID(by)})
		if err != nil || by == uuid.Nil {
			return err
		}
		return trail.did(ctx, v1.AuditStop, row.SessionID)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		turn, err := s.Turn(ctx, id)
		return turn, false, err
	}
	if err != nil {
		return Turn{}, false, err
	}
	return turnFrom(row), true, nil
}

// Outcome holds the harness's stop reason and optional usage, or a failure
// if the harness did not finish the turn.
type Outcome struct {
	Unknown, Incomplete bool
	StopReason          string
	Usage               *Usage
	Failure             Failure
	// Fixed are the session's turns whose place no message can take, since the harness
	// cannot go back to before them: the first and the last number of each run.
	Fixed [][2]int32
}

func endParams(turnID, writer uuid.UUID, outcome Outcome) db.EndTurnParams {
	params := db.EndTurnParams{ID: turnID, Writer: writer, StopReason: outcome.StopReason, Unknown: outcome.Unknown, Incomplete: outcome.Incomplete}
	if outcome.StopReason == "" || outcome.Unknown {
		params.Reason = outcome.Failure.Reason
		params.Message = strings.ReplaceAll(outcome.Failure.Message, "\x00", "")
		params.Data = withoutNUL(outcome.Failure.Data)
	}
	if usage := outcome.Usage; usage != nil {
		params.TotalTokens, params.InputTokens, params.OutputTokens = &usage.TotalTokens, &usage.InputTokens, &usage.OutputTokens
		params.ThoughtTokens, params.CachedReadTokens, params.CachedWriteTokens = usage.ThoughtTokens, usage.CachedReadTokens, usage.CachedWriteTokens
	}
	return params
}

func turnFrom(row db.Turn) Turn {
	return turnFromAt(row, time.Now())
}

func quarantineDue(row db.Turn, at time.Time) bool {
	return row.FailureReason != nil && row.ControlDeadline != nil && !at.Before(*row.ControlDeadline) &&
		row.StatusChangedAt.Before(row.ControlDeadline.Truncate(time.Millisecond))
}

func turnFromAt(row db.Turn, at time.Time) Turn {
	turn := Turn{
		ID: row.ID, SessionID: row.SessionID, Seq: int(row.Seq), State: row.State,
		Sender: row.SenderID, CreatedAt: row.CreatedAt, StatusChangedAt: row.StatusChangedAt, DispatchedAt: row.DispatchedAt,
		StartedAt: row.StartedAt, CancelRequestedAt: row.CancelRequestedAt,
		EndedAt: row.EndedAt, WaitingSince: row.WaitingSince, StopReason: row.StopReason,
		RecordIncomplete: row.RecordIncomplete,
		ForgottenAt:      row.ForgottenAt, ForgottenAfter: row.ForgottenAfter,
	}
	turn.OutcomeUnknown = row.OutcomeUnknown
	if row.Replaces != nil {
		turn.Replaces = int(*row.Replaces)
	}
	turn.LastOutputSeq = uint64(row.LastOutputSeq)
	turn.RecordedSeq, turn.GeneratedBytes = uint64(row.RecordedSeq), row.GeneratedBytes
	if row.ParentTurnID != nil {
		turn.Delegation = Delegation{Parent: *row.ParentTurnID, Root: *row.RootTurnID}
	}
	turn.Quarantined = row.FailureReason != nil && row.ControlDeadline != nil && !at.Before(*row.ControlDeadline) &&
		!row.StatusChangedAt.Before(row.ControlDeadline.Truncate(time.Millisecond))
	if row.ExecutionID != nil {
		turn.ExecutionID = *row.ExecutionID
	}
	if row.FailureReason != nil {
		turn.Failure = &Failure{Reason: *row.FailureReason, Data: row.FailureData}
		if row.FailureMessage != nil {
			turn.Failure.Message = *row.FailureMessage
		}
	}
	if row.CancelledBy != nil {
		turn.CancelledBy = *row.CancelledBy
	}
	if row.TotalTokens != nil && row.InputTokens != nil && row.OutputTokens != nil {
		turn.Usage = &Usage{
			TotalTokens: *row.TotalTokens, InputTokens: *row.InputTokens, OutputTokens: *row.OutputTokens,
			ThoughtTokens: row.ThoughtTokens, CachedReadTokens: row.CachedReadTokens, CachedWriteTokens: row.CachedWriteTokens,
		}
	}
	return turn
}
