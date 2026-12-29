package store_test

import (
	"testing"
	"time"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
	"aviary/supervisor/internal/turnrecord"
)

func (st supervisor) watchChanges() (<-chan store.Change, func(string)) {
	t := st.t
	t.Helper()
	changes := make(chan store.Change, 1000)
	listening := make(chan struct{}, 10)
	go st.another().WatchChanges(t.Context(), func(c store.Change) { changes <- c }, func() { listening <- struct{}{} })
	listens := func(why string) {
		t.Helper()
		select {
		case <-listening:
		case <-time.After(10 * time.Second):
			t.Fatal(why)
		}
	}
	listens("the watcher does not listen")
	return changes, listens
}

// The database tells each change that a transaction commits, through any
// Store: what changed, by its kind, and its ID or its space and name. A change
// to a session's turns or MCP servers is the session's. A watcher tells when it
// listens: at first, and again after its connection breaks, when it may have
// missed changes.
func TestWatchChanges(t *testing.T) {
	t.Parallel()
	st := open(t)
	changes, listens := st.watchChanges()
	told := func(want store.Change) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case got := <-changes:
				if got == want {
					return
				}
			case <-deadline:
				t.Fatalf("the change %+v is not told", want)
			}
		}
	}
	putServer := func() {
		t.Helper()
		storetest.Put(t, st.Store, store.LockedSpace.PutMcpServer, store.McpServer{Space: st.space, Name: "tools", Transport: store.TransportStdio, Command: "uvx"})
		told(store.Change{Kind: store.KindMcpServer, Space: st.space, Name: "tools"})
	}
	putServer()
	storetest.Put(t, st.Store, store.LockedSpace.PutProvider, store.Provider{Space: st.space, Name: "models", URL: "https://models.example.com/v1"})
	told(store.Change{Kind: store.KindProvider, Space: st.space, Name: "models"})
	storetest.Put(t, st.Store, store.LockedSpace.PutSandbox, store.Sandbox{Space: st.space, Definition: store.Definition{Name: "codex", Image: "codex@sha256:0123", Size: store.Size{CPU: 2000, Memory: 4 << 30}}})
	told(store.Change{Kind: store.KindSandbox, Space: st.space, Name: "codex"})
	agent := st.agentOf("codex")
	told(store.Change{Kind: store.KindAgent, ID: agent.ID, Space: st.space, Name: agent.Name})
	session := st.sessionOf(agent.ID)
	told(store.Change{Kind: store.KindSession, ID: session})
	if err := st.SetSessionMcpServer(ctx, session, "tools", false); err != nil {
		t.Fatal(err)
	}
	told(store.Change{Kind: store.KindSession, ID: session})
	storetest.Drop(t, st.Store, store.LockedSpace.DeleteMcpServer, st.space, "tools")
	told(store.Change{Kind: store.KindMcpServer, Space: st.space, Name: "tools"})

	storetest.Exec(t, st.database, `select pg_terminate_backend(pid) from pg_stat_activity
		where datname = current_database() and query = 'listen aviary_changes'`)
	listens("the watcher does not listen again")
	putServer()
}

func TestWatchOverlappingRequests(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent := st.agentOf("codex")
	turn := st.running(st.sessionOf(agent.ID))
	changes, _ := st.watchChanges()

	// A later commit on the same channel bounds the notices for this step.
	check := func(step string, want int) {
		t.Helper()
		marker := st.sessionOf(agent.ID)
		timeout := time.After(5 * time.Second)
		got := 0
		for {
			select {
			case c := <-changes:
				if c.Kind != store.KindSession {
					continue
				}
				switch c.ID {
				case turn.SessionID:
					got++
				case marker:
					if got != want {
						t.Errorf("%s: got %d session notices, want %d", step, got, want)
					}
					return
				}
			case <-timeout:
				t.Fatalf("%s: missing marker", step)
			}
		}
	}

	st.request(turn.ID, st.writer, turnrecord.ApprovalRequested, `{"id":"1","options":[{"id":"once"}]}`)
	check("first question", 1)
	cp := st.request(turn.ID, st.writer,
		turnrecord.SurfaceUpdate, `{"id":"mail","message":{"version":"1.0"}}`,
		turnrecord.SurfaceWaiting, `{"id":"mail","request":"2"}`)
	check("second question", 1)
	if _, err := st.SaveTurnCheckpoint(ctx, st.writer, cp, progress(cp.RecordedSeq+1, cp.LastOutputSeq, nil)); err != nil {
		t.Fatal(err)
	}
	check("ordinary checkpoint", 0)
	answer := func() {
		t.Helper()
		if _, _, err := st.AnswerTurnRequest(ctx, turn.ID, "1", choice("m")); err != nil {
			t.Fatal(err)
		}
	}
	answer()
	check("first answer accepted", 1)
	answer()
	check("same answer retried", 0)
	st.request(turn.ID, st.writer, turnrecord.ApprovalResolved, `{"id":"1","outcome":"selected","option_id":"once"}`)
	check("first answer confirmed", 1)
	st.request(turn.ID, st.writer, turnrecord.SurfaceCancelled, `{"id":"mail","request":"2"}`)
	check("last question cancelled", 1)
}
