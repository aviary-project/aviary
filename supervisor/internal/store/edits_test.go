package store_test

import (
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// conversation is a session with a harness that remembers the messages that it got, and
// can go back to a snapshot.
type conversation struct {
	supervisor
	session uuid.UUID
	turns   []store.Turn
	// has are the numbers of the turns that the harness remembers.
	has, snapshot []int
}

// conversation returns one with as many turns, or with its first message in the queue if
// that is 0.
func (s supervisor) conversation(turns int) *conversation {
	s.t.Helper()
	session, first, _, err := s.CreateSession(ctx, s.agentOf("opencode").ID, uuid.New(), nil, 0, nil, store.Admin.ID)
	if err != nil {
		s.t.Fatal(err)
	}
	c := &conversation{supervisor: s, session: session.ID, turns: []store.Turn{first}}
	if turns == 0 {
		return c
	}
	c.run(first)
	for range turns - 1 {
		c.say()
	}
	return c
}

func (c *conversation) of(seq int) store.Turn {
	return c.turns[slices.IndexFunc(c.turns, func(turn store.Turn) bool { return turn.Seq == seq })]
}

// send queues a message, which takes the place of the turn replaces and what came after
// it if that is not 0.
func (c *conversation) send(replaces int) (store.Turn, error) {
	in := store.Submission{SessionID: c.session, Sender: store.Principal{ID: store.Admin.ID}}
	if replaces != 0 {
		in.Replaces, in.Latest = c.of(replaces).ID, c.turns[len(c.turns)-1].ID
	}
	_, turn, _, err := c.Submit(ctx, uuid.New(), in, store.Limits{})
	if err == nil {
		c.turns = append(c.turns, turn)
	}
	return turn, err
}

// say runs a message to its end, and edit one that takes the place of others.
func (c *conversation) say() { c.t.Helper(); c.edit(0) }

func (c *conversation) edit(replaces int) {
	c.t.Helper()
	turn, err := c.send(replaces)
	if err != nil {
		c.t.Fatalf("a message in place of turn %d: %v", replaces, err)
	}
	c.run(turn)
}

func (c *conversation) run(turn store.Turn) {
	c.t.Helper()
	c.start(turn)
	c.end(turn.ID, store.Outcome{StopReason: "end_turn"})
}

// start starts the queued turn, whose harness forgets first what other messages replaced.
func (c *conversation) start(turn store.Turn) {
	c.t.Helper()
	c.dispatch()
	c.authorize(turn.ID)
	replaced, err := c.ReplacedTurns(ctx, c.session, turn.Seq)
	if err != nil {
		c.t.Fatal(err)
	}
	if at := slices.IndexFunc(c.has, func(seq int) bool {
		return slices.ContainsFunc(replaced, func(run [2]int32) bool { return int(run[0]) <= seq && seq <= int(run[1]) })
	}); at >= 0 {
		c.has = slices.Clone(c.has[:at])
	}
	var remembered *store.Remembered
	if len(c.has) > 0 {
		remembered = &store.Remembered{}
		for _, seq := range c.has {
			remembered.Turns = append(remembered.Turns, [2]int32{int32(seq), int32(seq)})
		}
	}
	followed, err := c.FollowTurn(ctx, turn.ID)
	if err != nil {
		c.t.Fatal(err)
	}
	if _, _, err := c.StartTurnRecord(ctx, c.writer, followed.Checkpoint, progress(1, 1, nil), remembered); err != nil {
		c.t.Fatal(err)
	}
	c.has = append(c.has, turn.Seq)
	// It remembers what is shown and not marked as forgotten, and nothing else.
	known := slices.DeleteFunc(c.shown(), func(seq int) bool {
		turn := c.turn(c.of(seq).ID)
		return turn.StartedAt == nil || turn.ForgottenAt != nil
	})
	if !slices.Equal(known, c.has) {
		c.t.Fatalf("turn %d: the harness has %v, and the record says %v", turn.Seq, c.has, known)
	}
}

// sleep takes a snapshot of the sandbox, and crash has it go back to the last one.
func (c *conversation) sleep() { c.snapshot = slices.Clone(c.has) }
func (c *conversation) crash() { c.has = slices.Clone(c.snapshot) }

func (c *conversation) cancel(turn store.Turn) {
	c.t.Helper()
	if _, _, err := c.CancelTurn(ctx, turn.ID, uuid.Nil); err != nil {
		c.t.Fatal(err)
	}
}

func (c *conversation) shown() []int {
	c.t.Helper()
	cards, err := c.Cards(ctx, c.session, 1<<30, 100, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	var shown []int
	for _, card := range slices.Backward(cards) {
		shown = append(shown, card.Seq)
	}
	return shown
}

// editable checks which of the shown turns the list of turns says that a message can take
// the place of.
func (c *conversation) editable(want ...int) {
	c.t.Helper()
	cards, err := c.Cards(ctx, c.session, 1<<30, 100, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	var got []int
	for _, card := range slices.Backward(cards) {
		if card.Replaceable {
			got = append(got, card.Seq)
		}
	}
	if !slices.Equal(got, want) {
		c.t.Errorf("editable = %v, want %v", got, want)
	}
}

func (c *conversation) shows(want ...int) {
	c.t.Helper()
	if got := c.shown(); !slices.Equal(got, want) {
		c.t.Errorf("shown = %v, want %v", got, want)
	}
	if last, err := c.LastTurns(ctx, []uuid.UUID{c.session}); err != nil || last[c.session].Turns != len(want) {
		c.t.Errorf("the session has %d turns, %v, want %d", last[c.session].Turns, err, len(want))
	}
}

// An edited message takes the place of an earlier one and of all that came after it.
func TestEditedMessage(t *testing.T) {
	t.Parallel()
	c := open(t).conversation(3)
	c.edit(2)
	c.shows(1, 4)
	c.say()
	// Again, and then one from before all of them.
	c.edit(5)
	c.edit(6)
	c.shows(1, 4, 7)
	c.edit(4)
	c.shows(1, 8)
	c.edit(1)
	c.shows(9)
	if last, err := c.LastTurns(ctx, []uuid.UUID{c.session}); err != nil || last[c.session].Seq != 9 || last[c.session].Turns != 1 {
		t.Errorf("the session's newest turn = %+v, %v", last[c.session], err)
	}
	// A message that edits another that did is where that one is.
	var places []int
	for _, turn := range c.turns {
		places = append(places, turn.Replaces)
	}
	if want := []int{0, 0, 0, 2, 0, 5, 5, 2, 1}; !slices.Equal(places, want) {
		t.Errorf("places = %v, want %v", places, want)
	}

	// The others are still tasks that were done, and no turns of the conversation.
	page, err := c.History(ctx, c.session, store.HistoryQuery{Before: 3, Limit: 1})
	if err != nil || len(page.Turns) != 1 || page.Turns[0].ID != c.of(2).ID || page.Turns[0].State != store.TurnCompleted {
		t.Errorf("a replaced task = %+v, %v", page.Turns, err)
	}
	for seq, want := range map[int]error{2: store.ErrNotFound, 8: store.ErrNotFound, 9: nil} {
		if got, err := c.ShownTurnSeq(ctx, c.session, c.of(seq).ID); !errors.Is(err, want) || want == nil && got != seq {
			t.Errorf("turn %d = %d, %v, want %v", seq, got, err, want)
		}
	}
}

// A sandbox that comes back from before an edit must not go on with what was replaced.
func TestEditedMessageAfterACrash(t *testing.T) {
	t.Parallel()
	for name, play := range map[string]func(*conversation){
		"before one edit":            func(c *conversation) { c.edit(3) },
		"before two in a row":        func(c *conversation) { c.edit(3); c.edit(4) },
		"before two apart":           func(c *conversation) { c.edit(2); c.say(); c.edit(5) },
		"before an earlier one":      func(c *conversation) { c.edit(3); c.edit(2) },
		"before the first":           func(c *conversation) { c.edit(1); c.say() },
		"after one, before another":  func(c *conversation) { c.edit(3); c.sleep(); c.edit(2) },
		"of the first and another":   func(c *conversation) { c.edit(1); c.say(); c.edit(5) },
		"of a message that was lost": func(c *conversation) { c.say(); c.crash(); c.edit(4) },
		"of one before that":         func(c *conversation) { c.say(); c.crash(); c.edit(3) },
		"with one that never began": func(c *conversation) {
			turn, err := c.send(2)
			if err != nil {
				c.t.Fatal(err)
			}
			c.cancel(turn)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := open(t).conversation(3)
			c.sleep()
			play(c)
			c.crash()
			// Each start checks what the harness remembers.
			c.say()
			c.say()
		})
	}
}

// Nothing is lost if the edited message never got to the harness.
func TestEditedMessageThatDoesNotStart(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*conversation, store.Turn){
		"cancelled": (*conversation).cancel,
		"expired": func(c *conversation, _ store.Turn) {
			storetest.Exec(c.t, c.database, "update turns set created_at = created_at - interval '1 hour', ended_at = ended_at - interval '1 hour' where session_id = $1", c.session)
			if expired, err := c.ExpireTurns(ctx, time.Minute); err != nil || len(expired) != 1 {
				c.t.Fatal(expired, err)
			}
		},
		"failed": func(c *conversation, turn store.Turn) {
			c.dispatch()
			c.authorize(turn.ID)
			c.end(turn.ID, store.Outcome{Failure: store.Failure{Reason: store.FailureRewind}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := open(t).conversation(3)
			turn, err := c.send(2)
			if err != nil {
				t.Fatal(err)
			}
			c.shows(1, 4)
			end(c, turn)
			c.shows(1, 2, 3, 4)
			c.say()
			c.edit(4)
			c.shows(1, 2, 3, 6)
			c.edit(2)
			c.shows(1, 7)
		})
	}
}

// A message that is sent again and again before it starts takes the place of the tries
// before it, and never that of a turn that the harness has.
func TestMessageSentAgainThatDoesNotStart(t *testing.T) {
	t.Parallel()
	c := open(t).conversation(0)
	// The turn is to take the place of those from one on, and took that from another on.
	again := func(replaces, from, took int) {
		t.Helper()
		turn, err := c.send(replaces)
		if err != nil {
			t.Fatal(err)
		}
		if turn.Replaces != from {
			t.Errorf("turn %d is to replace from %d on, want %d", turn.Seq, turn.Replaces, from)
		}
		c.cancel(turn)
		if last, err := c.LastTurns(ctx, []uuid.UUID{c.session}); err != nil || last[c.session].Replaces != took {
			t.Errorf("turn %d replaced from %d on, %v, want %d", turn.Seq, last[c.session].Replaces, err, took)
		}
	}
	// The first message of the session, which is the first however often it is sent.
	c.cancel(c.of(1))
	again(1, 1, 1)
	c.shows(2)
	again(2, 1, 1)
	c.shows(3)
	c.edit(3)
	c.shows(4)
	c.say()
	// One in the place of turns that the harness has.
	again(4, 1, 0)
	c.shows(4, 5, 6)
	again(4, 1, 6)
	c.shows(4, 5, 7)
	// Edited itself, it is where it is shown.
	again(7, 6, 6)
	c.shows(4, 5, 8)
	if last, err := c.LastTurns(ctx, []uuid.UUID{c.session}); err != nil || last[c.session].Turns != 3 {
		t.Errorf("the session has %d turns, %v, want 3", last[c.session].Turns, err)
	}
	c.edit(5)
	c.shows(4, 9)
}

// The harness can have gone back though nobody recorded that the turn started. Then the
// agent has forgotten turns that are shown again.
func TestEditedMessageWhoseStartIsNotRecorded(t *testing.T) {
	t.Parallel()
	c := open(t).conversation(3)
	turn, err := c.send(2)
	if err != nil {
		t.Fatal(err)
	}
	c.dispatch()
	c.authorize(turn.ID)
	c.end(turn.ID, store.Outcome{Unknown: true, Failure: store.Failure{Reason: store.FailureStartup}})
	c.has = []int{1}
	// It stays, unlike those that surely did not start.
	for _, replaces := range []int{2, 5} {
		if turn, err = c.send(replaces); err != nil {
			t.Fatal(err)
		}
		c.cancel(turn)
	}
	c.shows(1, 2, 3, 4, 6)
	c.say()
	c.shows(1, 2, 3, 4, 6, 7)
	c.edit(3)
	c.shows(1, 2, 8)
}

func TestMessageThatCannotBeEdited(t *testing.T) {
	t.Parallel()
	st := open(t)
	other := st.conversation(1)
	c := st.conversation(3)
	refused := func(what string, replaces, latest uuid.UUID, want error) {
		t.Helper()
		before := c.shown()
		in := store.Submission{SessionID: c.session, Sender: store.Principal{ID: store.Admin.ID}, Replaces: replaces, Latest: latest}
		if _, _, _, err := c.Submit(ctx, uuid.New(), in, store.Limits{}); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", what, err, want)
		}
		c.shows(before...)
	}
	refused("of another session", other.of(1).ID, c.of(3).ID, store.ErrNotFound)
	refused("whose sender has not seen the last turn", c.of(2).ID, c.of(2).ID, store.ErrOutdated)
	c.edit(3)
	refused("that is replaced", c.of(3).ID, c.of(4).ID, store.ErrOutdated)
	next, err := c.send(0)
	if err != nil {
		t.Fatal(err)
	}
	refused("while a turn is queued", c.of(2).ID, next.ID, store.ErrSessionBusy)
	c.start(next)
	refused("while a turn runs", c.of(2).ID, next.ID, store.ErrSessionBusy)
	c.editable(1, 2, 4, 5)
	c.end(next.ID, store.Outcome{StopReason: "end_turn", Fixed: [][2]int32{{5, 5}}})
	c.editable(1, 2, 4)
	refused("before which the harness cannot go back", next.ID, next.ID, store.ErrNotReplaceable)

	// One that the harness never got leaves that to the next that it did get.
	unstarted, err := c.send(0)
	if err != nil {
		t.Fatal(err)
	}
	c.cancel(unstarted)
	last, err := c.send(0)
	if err != nil {
		t.Fatal(err)
	}
	c.start(last)
	c.end(last.ID, store.Outcome{Failure: store.Failure{Reason: store.FailureHarness}, Fixed: [][2]int32{{5, 5}, {7, 7}}})
	refused("that is one with a later turn", unstarted.ID, last.ID, store.ErrNotReplaceable)
	c.shows(1, 2, 4, 5, 6, 7)
	c.editable(1, 2, 4)
	// The harness has neither after a crash, and could go back to before an earlier one all along.
	c.has = c.has[:2]
	c.say()
	c.editable(1, 2, 4, 5, 6, 7, 8)
	c.edit(5)
	c.edit(4)
	c.shows(1, 2, 10)
}

// The harness goes back to before none of the messages of which it has only a summary, but
// begins anew for the first. Any later turn tells so, also if nobody read the end of the one
// in which it summed them up.
func TestEditedMessageAfterACompaction(t *testing.T) {
	t.Parallel()
	c := open(t).conversation(4)
	c.editable(1, 2, 3, 4)
	turn, err := c.send(0)
	if err != nil {
		t.Fatal(err)
	}
	c.start(turn)
	c.end(turn.ID, store.Outcome{StopReason: "end_turn", Fixed: [][2]int32{{2, 4}}})
	c.editable(1, 5)
	c.say()
	c.editable(1, 5, 6)
	c.edit(5)
	c.editable(1, 7)
	c.edit(1)
	c.say()
	c.editable(8, 9)
	c.shows(8, 9)
}

// Of messages that come at once one takes the place, and the others find that it did.
func TestEditsAtOnce(t *testing.T) {
	t.Parallel()
	c := open(t).conversation(3)
	var taken, late atomic.Int32
	all := c.supervisors(8)
	atOnce(len(all), func(i int) {
		in := store.Submission{SessionID: c.session, Sender: store.Principal{ID: store.Admin.ID}, Latest: c.of(3).ID}
		// Some do not edit.
		if i%3 != 0 {
			in.Replaces = c.of(1 + i%3).ID
		}
		switch _, _, _, err := all[i].Submit(ctx, uuid.New(), in, store.Limits{}); {
		case err == nil && in.Replaces != uuid.Nil:
			taken.Add(1)
		case errors.Is(err, store.ErrOutdated):
			late.Add(1)
		case err != nil:
			t.Error(err)
		}
	})
	if taken.Load() > 1 || taken.Load()+late.Load() != 5 {
		t.Errorf("%d taken, %d late", taken.Load(), late.Load())
	}
	shown := c.shown()
	if taken.Load() == 1 && slices.Contains(shown, 3) || taken.Load() == 0 && !slices.Contains(shown, 3) {
		t.Errorf("shown = %v with %d taken", shown, taken.Load())
	}
}
