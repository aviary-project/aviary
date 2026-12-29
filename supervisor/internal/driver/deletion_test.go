package driver

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/metrics"
	"aviary/supervisor/internal/objects/objectstest"
	"aviary/supervisor/internal/sandbox"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

func (i *installation) sessionWithFiles(d *Driver) (store.Session, []uuid.UUID) {
	i.t.Helper()
	agent, err := i.store.Agent(ctx, i.session(store.Agent{}).AgentID)
	if err != nil {
		i.t.Fatal(err)
	}
	var files []uuid.UUID
	for _, name := range []string{"a.txt", "b.txt"} {
		file, err := d.CreateFile(ctx, agent, name, "text/plain", 5, store.Admin.ID)
		if err != nil {
			i.t.Fatal(err)
		}
		if err := d.WriteFile(ctx, file, strings.NewReader("notes")); err != nil {
			i.t.Fatal(err)
		}
		files = append(files, file.ID)
	}
	session, turn, _, err := i.store.CreateSession(ctx, agent.ID, uuid.New(), sent("hello"), 0, nil, store.Admin.ID, files...)
	if err != nil {
		i.t.Fatal(err)
	}
	if _, err := d.Cancel(ctx, turn.ID, uuid.Nil); err != nil {
		i.t.Fatal(err)
	}
	if _, err := i.service.Create(ctx, sandbox.Request{Session: session.ID, Atespace: atespace}); err != nil {
		i.t.Fatal(err)
	}
	if ok, err := i.store.SetSandbox(ctx, session.ID, sandboxOf(session.ID), i.service.UID(sandboxOf(session.ID)), store.MadeOf{}); err != nil || !ok {
		i.t.Fatalf("set sandbox = %t, %v", ok, err)
	}
	ended, err := d.EndSession(ctx, session.ID)
	if err != nil || ended.Sandbox != "" || ended.EndedAt == nil {
		i.t.Fatalf("ended session = %+v, %v", ended, err)
	}
	return ended, files
}

func TestSessionDeletionCommitFailure(t *testing.T) {
	t.Parallel()
	i := install(t)
	backend := objectstest.New(t)
	i.config.Objects = backend.Store(t, "s3://files/")
	i.config.MaxFileBytes = 1024
	d := New(i.config, i.service, i.store, i.events, metrics.New(nil))
	session, ids := i.sessionWithFiles(d)

	// Fail at COMMIT, after every DELETE statement succeeded.
	storetest.Exec(t, i.database, `create function reject_delete() returns trigger language plpgsql as $$
		begin raise exception 'reject deletion'; end $$;
		create constraint trigger reject_delete after delete on sessions
		deferrable initially deferred for each row execute function reject_delete()`)
	if err := d.DeleteSession(ctx, session.ID); err == nil || !strings.Contains(err.Error(), "reject deletion") {
		t.Fatalf("delete = %v, want the failed commit", err)
	}
	d.cleanSessions(ctx, nil)
	files, err := i.store.Files(ctx, ids)
	if err != nil || len(files) != 2 {
		t.Fatalf("files after rollback = %v, %v", files, err)
	}
	for _, file := range files {
		part, err := d.ReadFile(ctx, file, "")
		if err != nil {
			t.Errorf("read after rollback: %v", err)
			continue
		}
		part.Body.Close()
	}
}

// deleteAgentOf deletes the agent of the session.
func (i *installation) deleteAgentOf(session store.Session) {
	i.t.Helper()
	agent, err := i.store.Agent(ctx, session.AgentID)
	if err != nil {
		i.t.Fatal(err)
	}
	storetest.Drop(i.t, i.store, store.LockedSpace.DeleteAgent, i.space, agent.Name)
}

func TestEmptyAgentWaitsForBusySandbox(t *testing.T) {
	t.Parallel()
	i, d, session := runningSandbox(t)
	i.service.Operate(session.Sandbox, 1)
	i.deleteAgentOf(session)
	d.EmptyAgent(ctx, session.AgentID)
	if ended := i.sessionOf(session.ID); ended.Sandbox != "" || i.service.UID(session.Sandbox) != "" {
		t.Fatal("agent deletion left the sandbox for a later sweep")
	}
}

// Any Supervisor goes on with an agent when the one that deleted it is gone.
func TestEmptyAgents(t *testing.T) {
	t.Parallel()
	i, d, session := runningSandbox(t)
	i.deleteAgentOf(session)
	d.EmptyAgents(ctx)
	if ended := i.sessionOf(session.ID); ended.EndReason != store.EndAgentDeleted || ended.Sandbox != "" || i.service.UID(session.Sandbox) != "" {
		t.Fatalf("the session of the deleted agent = %+v, want it ended and its sandbox deleted", ended)
	}
}

// Any Supervisor goes on with a key, too, when the one that revoked it is gone.
func TestEmptyKeys(t *testing.T) {
	t.Parallel()
	i, d, session := runningSandbox(t)
	key := storetest.Put(t, i.store, store.LockedSpace.PutKey, store.Key{
		Space: i.space, Name: "bot", Role: store.RoleUser, Secrets: []store.Secret{{Hash: []byte("hash"), Begins: "avk_hash"}},
	})
	storetest.Exec(t, i.database, "update sessions set owner_id = $1 where id = $2", key.ID, session.ID)
	d.EmptyKeys(ctx)
	if goesOn := i.sessionOf(session.ID); goesOn.EndedAt != nil {
		t.Fatalf("the session of the key = %+v, want it to go on", goesOn)
	}
	storetest.Drop(t, i.store, store.LockedSpace.RevokeKey, i.space, key.Name)
	d.EmptyKeys(ctx)
	if ended := i.sessionOf(session.ID); ended.EndReason != store.EndKeyRevoked || ended.Sandbox != "" || i.service.UID(session.Sandbox) != "" {
		t.Fatalf("the session of the revoked key = %+v, want it ended and its sandbox deleted", ended)
	}
}

func TestSessionDeletionLeavesAReplacementAlone(t *testing.T) {
	t.Parallel()
	i := install(t)
	session := i.idle()
	req := sandbox.Request{Session: session.ID, Atespace: atespace}
	name := sandboxOf(session.ID)
	if _, err := i.service.Create(ctx, req); err != nil {
		t.Fatal(err)
	}
	if ok, err := i.store.SetSandbox(ctx, session.ID, name, i.service.UID(name), store.MadeOf{}); err != nil || !ok {
		t.Fatalf("set sandbox = %t, %v", ok, err)
	}
	if _, err := i.store.EndSession(ctx, session.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := i.store.DeleteSession(ctx, session.ID); err != nil {
		t.Fatal(err)
	}
	i.service.Lose(name)
	if _, err := i.service.Create(ctx, req); err != nil {
		t.Fatal(err)
	}
	next := i.driverWithLog(i.log)
	next.cleanSessions(ctx, nil)
	if i.service.UID(name) == "" {
		t.Fatal("deleted the replacement")
	}
}

func TestSessionDeletionRetriesOnlyTheRemainingFile(t *testing.T) {
	t.Parallel()
	i := install(t)
	backend := objectstest.New(t)
	var deletes atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && deletes.Add(1) == 2 {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	i.config.Objects = (&objectstest.Server{Server: proxy}).Store(t, "s3://files/")
	i.config.MaxFileBytes = 1024
	d := New(i.config, i.service, i.store, i.events, metrics.New(nil))
	session, ids := i.sessionWithFiles(d)
	if err := d.DeleteSession(ctx, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := i.store.Session(ctx, session.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleted session: %v, want ErrNotFound", err)
	}
	if files, err := i.store.Files(ctx, ids); err != nil || len(files) != 0 {
		t.Errorf("files still visible = %v, %v", files, err)
	}
	if keys := backend.Keys("files", ""); len(keys) != 1 || deletes.Load() != 2 {
		t.Fatalf("keys = %v, want one remaining object after two attempts", keys)
	}

	next := New(i.config, i.service, storetest.Open(t, i.database), i.events, metrics.New(nil))
	stop := i.start(next)
	i.eventually("the other Supervisor finishes deleting the files", func() bool {
		return len(backend.Keys("files", "")) == 0
	})
	stop()
	if deletes.Load() != 3 {
		t.Errorf("deletes = %d, want one retry", deletes.Load())
	}
}

func TestSandboxCreatedAfterSessionDeletion(t *testing.T) {
	t.Parallel()
	i := install(t)
	d := i.driverWithLog(i.log)
	block := blockedCreation{i.service, make(chan uuid.UUID, 1), make(chan struct{})}
	d.sandboxes = block
	turn := i.send(d, i.session(store.Agent{}), "first")
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.dispatch(t.Context())
	}()
	select {
	case <-block.called:
	case <-time.After(patience):
		t.Fatal("placement never reached Create")
	}

	next := New(i.config, i.service, storetest.Open(t, i.database), i.events, metrics.New(nil))
	if _, err := next.Cancel(ctx, turn.ID, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	if _, err := next.EndSession(ctx, turn.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := next.DeleteSession(ctx, turn.SessionID); err != nil {
		t.Fatal(err)
	}
	close(block.resume)
	<-done
	name := sandboxOf(turn.SessionID)
	if i.service.UID(name) == "" {
		t.Fatal("expected a late creation")
	}
	i.service.Operate(name, 1)
	next.cleanSessions(ctx, nil)
	if i.service.UID(name) == "" {
		t.Fatal("expected a busy sandbox")
	}
	storetest.Exec(t, i.database, "update session_cleanup set retry_at = now()")
	next.cleanSessions(ctx, nil)
	if i.service.UID(name) != "" {
		t.Fatal("late sandbox survived cleanup")
	}
}
