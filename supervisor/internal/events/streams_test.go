package events_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/events"
	"aviary/supervisor/internal/events/memory"
)

var ctx = context.Background()

func TestSessionStream(t *testing.T) {
	t.Parallel()
	streams, session := events.New(memory.New(), time.Hour), uuid.New()
	first := events.SessionTold{Turn: uuid.New(), Seq: 1, Sender: v1.Principal{ID: uuid.NewString(), Kind: v1.KindPerson, Name: "Ada"}}
	if err := streams.TellSession(ctx, session, first); err != nil {
		t.Fatal(err)
	}
	read, err := streams.ReadSession(ctx, session, events.Start, 0)
	if err != nil || len(read) != 1 || read[0].Type != events.SessionTurn {
		t.Fatalf("ReadSession = %+v, %v, want the turn", read, err)
	}
	var told events.SessionTold
	if err := json.Unmarshal([]byte(read[0].Data), &told); err != nil || told != first {
		t.Errorf("the event tells %+v, %v, want %+v", told, err, first)
	}
	second := uuid.New()
	go func() {
		time.Sleep(50 * time.Millisecond)
		if err := streams.TellSession(context.Background(), session, events.SessionTold{Turn: second}); err != nil {
			t.Error(err)
		}
	}()
	next, err := streams.ReadSession(ctx, session, read[0].ID, 5*time.Second)
	if err != nil || len(next) != 1 || !strings.Contains(next[0].Data, second.String()) {
		t.Errorf("ReadSession after the first = %+v, %v, want the second turn", next, err)
	}
}

func TestAnnounce(t *testing.T) {
	t.Parallel()
	log := memory.New()
	asked, connected := events.New(log, time.Hour), events.New(log, time.Hour)
	watching, stop := context.WithCancel(ctx)
	defer stop()
	cancelled, answered, saved := make(chan uuid.UUID, 10), make(chan uuid.UUID, 10), make(chan uuid.UUID, 10)
	go connected.WatchCancels(watching, func(turn uuid.UUID) { cancelled <- turn })
	go connected.WatchAnswers(watching, func(turn uuid.UUID) { answered <- turn })
	go connected.WatchOutputs(watching, func(session uuid.UUID) { saved <- session })

	// Announcements made before the watcher subscribes are lost, so the ID
	// is announced until it is heard.
	heard := func(announce func(context.Context, uuid.UUID) error, on, other chan uuid.UUID) {
		t.Helper()
		id := uuid.New()
		deadline := time.After(10 * time.Second)
		for {
			if err := announce(ctx, id); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-on:
				if got != id {
					t.Errorf("unexpected announced ID %s", got)
				}
				select {
				case got := <-other:
					t.Fatalf("%s announced on the wrong channel", got)
				default:
				}
				return
			case <-time.After(20 * time.Millisecond):
			case <-deadline:
				t.Fatal("announcement not received")
			}
		}
	}
	heard(asked.AnnounceCancel, cancelled, answered)
	heard(asked.AnnounceAnswer, answered, cancelled)
	heard(asked.AnnounceOutput, saved, answered)
}
