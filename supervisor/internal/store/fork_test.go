package store_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
	"aviary/supervisor/internal/turnrecord"
)

// source is a session of alice's to fork, with something in every column that a fork copies.
type source struct {
	supervisor
	alice store.Principal
	id    uuid.UUID
	file  uuid.UUID
	turns []store.Turn
	uid   string
}

func (s supervisor) source() source {
	s.t.Helper()
	src := source{supervisor: s, alice: storetest.Person(s.t, s.Store, "alice"), file: uuid.New()}
	agent := s.agentOf("opencode").ID
	if err := s.CreateFile(ctx, store.File{ID: src.file, AgentID: agent, Uploader: src.alice.ID, Name: "plan.txt", MediaType: "text/plain", Size: 5000}); err != nil {
		s.t.Fatal(err)
	}
	say := func(message string, files ...uuid.UUID) {
		s.t.Helper()
		in := store.Submission{SessionID: src.id, Message: json.RawMessage(message), Sender: src.alice, Files: files}
		if src.id == uuid.Nil {
			in.AgentID = agent
		}
		_, turn, _, err := s.Submit(ctx, uuid.New(), in, store.Limits{})
		if err != nil {
			s.t.Fatal(err)
		}
		s.dispatch()
		s.authorize(turn.ID)
		if len(src.turns) == 0 {
			from, _ := s.checkpoint(turn.ID)
			does := progress(2, 2, []turnrecord.Change{toolWith("b", "", 3), textItem(2, "", `"said"`, "It is empty.")})
			does.Bodies = []turnrecord.Body{piece("b", 0, `"`), piece("b", 1, `x"`)}
			if _, err := s.SaveTurnCheckpoint(ctx, s.writer, from, does); err != nil {
				s.t.Fatal(err)
			}
		}
		s.end(turn.ID, store.Outcome{StopReason: "end_turn"})
		src.id, src.turns = turn.SessionID, append(src.turns, turn)
	}
	named := fmt.Sprintf(`{"url":"/v1/files/%s"}`, src.file)
	say(`{"messageId":"m1","parts":[{"text":"Read \"`+src.file.String()+`\"."},`+named+`]}`, src.file)
	say(`{"messageId":"m2","parts":[{"text":"And \"` + uuid.NewString() + `\"?"}]}`)
	say(fmt.Sprintf(`{"messageId":"m3","referenceTaskIds":[%q],"metadata":{"a2uiRendererDataModel":{"surfaces":{}}},"parts":[{"text":%q},%s]}`,
		src.turns[0].ID, strings.Repeat("Again. ", 2000), named))
	at := time.Date(2026, 1, 2, 3, 4, 5, 678e6, time.UTC)
	owned := []any{src.id, at, src.alice.ID}
	for _, statement := range []string{
		`update sessions set title = 'Plans', own_cpu = 500, own_memory = 1 << 30, parent_id = id, root_id = id, depth = 1, total_tokens = 9 where id = $1 and $2::timestamptz < now() and $3::uuid is not null`,
		`update turns set status_changed_at = $2, created_at = $2, dispatched_at = $2, started_at = $2, waited = 1.5, cancel_requested_at = $2,
			cancelled_by = $3, limit_reason = 'turn_time', limit_message = 'too long', record_incomplete = true, failure_reason = 'harness_error', failure_message = 'It broke.', failure_data = '{"code":1}', outcome_unknown = true,
			forgotten_at = $2, forgotten_after = 'out_of_memory', replaceable = false, total_tokens = 6, input_tokens = 1, output_tokens = 2, thought_tokens = 3,
			cached_read_tokens = 4, cached_write_tokens = 5, parent_turn_id = $1, root_turn_id = $1, depth = 1 where session_id = $1 and seq = 1`,
		`update turns set replaces = 2 where session_id = $1 and seq = 3 and $2 < now() and $3::uuid is not null`,
		`insert into turn_requests (turn_id, request_id, request_seq, item_seq, surface_id, tool_kind, title, description, request,
			answered_at, answered_by, answer_message_id, answer_hash, message, option_id, reply, resolved_seq, cancelled)
			select t.id, r.id, r.at, 1, r.surface, 'edit', 'Write', 'Say it', r.request::json, $2, json_build_object('id', $3::uuid), r.id, sha256('x'), '{}', r.option, r.reply::json, r.resolved, r.resolved is not null
			from turns t, (values ('1', 1, null, '{"id":"1"}', 'once', null, null), ('2', 2, 'mail', null, null, '{"text":"Send"}', null), ('3', 3, 'mail', null, null, null, 4)) r (id, at, surface, request, option, reply, resolved)
			where t.session_id = $1 and t.seq = 1`,
		`insert into session_work (session_id, stream_id, start_seq, id, turn_id, origin_id, parent, child, terminal_session, terminal_id, title, description, cancellable, state, stop_reason,
			started_at, ended_at, cancelled_by, cancel_at, confirm_by, total_tokens, input_tokens, output_tokens, thought_tokens, cached_read_tokens, cached_write_tokens)
			select t.session_id, $3, w.at, gen_random_uuid(), t.id, t.id, w.parent, w.child, w.terminal, w.terminal, 'make', 'Build it', true, 'idle', 'end_turn', $2, $2, $3, $2, $2, 6, 1, 2, 3, 4, 5
			from turns t, (values (1, 'p', null, null), (2, null, 'c', null), (3, null, null, 't')) w (at, parent, child, terminal) where t.session_id = $1 and t.seq = 2`,
		`insert into session_events (session_id, stream_id, seq, harness_id, work, name, received_at, body, bodies) select $1, $3, at, $3, 1, 'message.delta', $2, '{}', '[{"at":"/text","body":"b","end":1}]'
			from generate_series(1, 2) at`,
		`insert into session_bodies (session_id, owner, body, start_byte, data, digest) select $1, $3, 'b', at, 'x', sha256('x') from generate_series(0, 1) at where $2 < now()`,
		`insert into session_mcp_servers (session_id, mcp_server, enabled) select $1, name, name = 'docs' from (values ('docs'), ('mail')) m (name) where $2 < now() and $3::uuid is not null`,
	} {
		storetest.Exec(s.t, s.database, statement, owned...)
	}
	// What was put into the tables behind its back is charged like the rest.
	storetest.Exec(s.t, s.database, "update storage_accounts set records = (select sum(bytes) from turn_storage) + (select sum(metadata) from file_storage)")
	src.uid = src.session().SandboxUID
	return src
}

func (s source) session() store.Session {
	s.t.Helper()
	session, err := s.Session(ctx, s.id)
	if err != nil {
		s.t.Fatal(err)
	}
	return session
}

// begin begins a fork for the owner.
func (s source) begin(owner store.Principal) (store.Fork, error) {
	id := uuid.New()
	fork := store.Fork{ID: id, Source: s.id, Owner: owner, Sandbox: "default/session-" + id.String()}
	begun, err := s.BeginFork(ctx, &fork, s.uid, time.Minute, time.Hour)
	if err == nil && !begun {
		err = errors.New("the sandbox is reserved")
	}
	fork.SandboxUID, fork.Made = uuid.NewString(), store.MadeOf{Name: "opencode", Size: store.Size{CPU: 500, Memory: 1 << 30}}
	return fork, err
}

func (s source) fork(owner store.Principal) store.Session {
	s.t.Helper()
	fork, err := s.begin(owner)
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.CopyFiles(ctx, fork); err != nil {
		s.t.Fatal(err)
	}
	made, err := s.FinishFork(ctx, fork)
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.EndSandboxSleep(ctx, s.id, s.uid, fork.Until); err != nil {
		s.t.Fatal(err)
	}
	return made
}

// A fork has all of the session but what the table says. A column or a table that is added to
// the schema has to be copied, or named here.
func TestForkCopies(t *testing.T) {
	t.Parallel()
	s := open(t).source()
	bob := storetest.Person(t, s.Store, "bob")
	account := func(person uuid.UUID) string {
		return fmt.Sprint(rows(t, s.database, "select records, files from storage_accounts where principal_id = $1", person))
	}
	before := account(s.alice.ID)
	fork := s.fork(bob)

	mine, turns := "session_id = $1", "turn_id in (select id from turns where session_id = $1)"
	ids := []string{s.id.String(), fork.ID.String()}
	for _, table := range []string{"turns where " + mine, "files where " + turns} {
		for _, id := range rows(t, s.database, "select id::text from "+table, s.id) {
			ids = append(ids, id, rows(t, s.database, "select aviary_copy($1, $2)::text", fork.ID, id)[0])
		}
	}
	if len(ids) != 2*(1+3+1) {
		t.Fatalf("found the IDs %v", ids)
	}
	renamed := strings.NewReplacer(ids...)
	paid := fmt.Sprintf(`{"principal_id": %q}`, bob.ID)
	copies := map[string]struct {
		// of selects the rows of a session, and but has what is another in the fork.
		of, but string
	}{
		"turns": {mine, `{"depth": 0, "writer_id": null, "root_turn_id": null, "parent_turn_id": null, "replay_through": 0, "replay_finished": false,
			"control_deadline": null, "stop_control_seq": null, "dispatched_awake": null, "waiting_since": null}`},
		"turn_messages": {turns, `{"submission_key": null}`},
		"turn_items":    {turns, `{}`},
		"turn_bodies":   {"owner in (select id from turns where session_id = $1)", `{}`},
		"turn_requests": {turns, `{}`},
		"turn_storage":  {turns, paid},
		"files":         {turns, fmt.Sprintf(`{"uploader_id": %q, "upload_until": null, "created_at": "now"}`, bob.ID)},
		"file_storage":  {"file_id in (select id from files where turn_id in (select id from turns where session_id = $1))", paid},

		"session_work":        {mine, `{}`},
		"session_events":      {mine, `{}`},
		"session_bodies":      {mine, `{}`},
		"session_mcp_servers": {mine, `{}`},
	}
	storetest.Exec(t, s.database, "update files set created_at = now() - interval '1 hour' where turn_id in (select id from turns where session_id = $1)", s.id)
	for _, table := range rows(t, s.database, `select table_name::text from information_schema.columns join information_schema.tables using (table_schema, table_name)
		where table_schema = current_schema() and table_type = 'BASE TABLE' and column_name in ('session_id', 'turn_id', 'owner', 'file_id') group by 1 order by 1`) {
		copied, found := copies[table]
		if !found {
			// What goes on in a session, and what is left of it.
			if !slices.Contains([]string{"session_children", "session_cleanup", "session_questions", "session_receivers", "session_status", "worker_places"}, table) {
				t.Errorf("does a fork copy %s?", table)
			}
			continue
		}
		var but map[string]any
		if err := json.Unmarshal([]byte(copied.but), &but); err != nil {
			t.Fatal(err)
		}
		of := " from " + table + " t where " + copied.of
		if trivial := rows(t, s.database, `select key from (select to_jsonb(t) - array(select jsonb_object_keys($2::jsonb)) as r`+of+`) r, jsonb_each(r) group by key
			having bool_and(value::text in ('null', '""', '0', case key when 'replaceable' then 'true' else 'false' end))`, s.id, copied.but); len(trivial) > 0 {
			t.Errorf("no row of %s has %v, so nobody can tell whether a fork copies that", table, trivial)
		}
		read := func(session uuid.UUID) []string {
			return rows(t, s.database, `select (to_jsonb(t) - array(select jsonb_object_keys($2::jsonb)))::text`+of, session, copied.but)
		}
		want, got := read(s.id), read(fork.ID)
		for i := range want {
			want[i] = renamed.Replace(want[i])
		}
		slices.Sort(want)
		slices.Sort(got)
		if len(want) == 0 || !slices.Equal(got, want) {
			t.Errorf("%s:\n got %s\nwant %s", table, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
		}
		if _, dated := but["created_at"]; dated {
			copied.but = strings.Replace(copied.but, `"now"`, rows(t, s.database, `select to_jsonb(created_at)::text from sessions where id = $1`, fork.ID)[0], 1)
			storetest.Exec(t, s.database, "update "+table+" t set created_at = (select created_at from sessions where id = $1) where created_at > now() - interval '10 minutes' and "+copied.of, fork.ID)
		}
		if other := rows(t, s.database, `select distinct (select coalesce(jsonb_object_agg(key, value), '{}') from jsonb_each(to_jsonb(t)) where $2::jsonb ? key) = $2::jsonb`+of, fork.ID, copied.but); fmt.Sprint(other) != "[true]" {
			t.Errorf("%s does not have %s", table, copied.but)
		}
	}

	was := s.session()
	want := store.Session{
		ID: fork.ID, AgentID: was.AgentID, Owner: bob.ID, Title: "Plans", CreatedAt: fork.CreatedAt, ActiveAt: fork.CreatedAt,
		Sandbox: fork.Sandbox, SandboxUID: fork.SandboxUID, SandboxState: store.SandboxAsleep,
	}
	if stored, err := s.Session(ctx, fork.ID); err != nil || stored != fork || stored != want || !strings.HasSuffix(stored.Sandbox, fork.ID.String()) || stored.SandboxUID == was.SandboxUID {
		t.Errorf("the fork is %+v, want %+v: %v", stored, want, err)
	}
	if got := rows(t, s.database, "select concat_ws(' ', own_cpu, own_memory, sandbox_definition, sandbox_cpu, sandbox_memory, total_tokens, input_tokens) from sessions where id = $1", fork.ID)[0]; got != "500 1073741824 opencode 500 1073741824 0 0" {
		t.Errorf("the fork has %s", got)
	}
	// It is told of as the session is, and paid for by whom it belongs to.
	conversation := func(session uuid.UUID) (texts []string) {
		cards, err := s.Cards(ctx, session, 1<<30, 100, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, card := range cards {
			texts = append(texts, fmt.Sprint(card.Seq, card.State, renamed.Replace(string(card.Message))))
		}
		return texts
	}
	if got, want := conversation(fork.ID), conversation(s.id); len(want) != 2 || !slices.Equal(got, want) {
		t.Errorf("the fork shows %q, want %q", got, want)
	}
	if after := account(s.alice.ID); after != before || account(bob.ID) != before {
		t.Errorf("alice has %s after %s, and bob %s", after, before, account(bob.ID))
	}
	// Nobody asked for it again.
	since, until := time.Time{}, time.Now().Add(time.Hour)
	stats, err := s.SessionStats(ctx, store.Viewer{Owner: bob.ID}, []uuid.UUID{was.AgentID}, store.StatsScope{Since: &since, Until: &until, Starts: []time.Time{since}})
	if err != nil || stats.Agents[0].Asked.Requests != 0 || stats.Agents[0].Asked.Tokens != 0 {
		t.Errorf("counted the requests of the fork %+v, %v", stats, err)
	}

	// Neither needs the other.
	remove := func(session uuid.UUID) {
		t.Helper()
		if _, err := s.EndSession(ctx, session, ""); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteSession(ctx, session); err != nil {
			t.Fatal(err)
		}
	}
	copied := conversation(fork.ID)
	remove(s.id)
	if got := conversation(fork.ID); !slices.Equal(got, copied) {
		t.Errorf("without the session, the fork shows %q", got)
	}
	remove(fork.ID)
	for table := range copies {
		if left := rows(t, s.database, "select count(*) from "+table)[0]; left != "0" && table != "file_storage" {
			t.Errorf("%s of %s are left", left, table)
		}
	}
}

// What a fork would leave out, or take that is not its owner's to have, keeps it from being
// made. Nothing is reserved or noted then.
func TestForkRefusals(t *testing.T) {
	t.Parallel()
	s := open(t).source()
	const files = 5000
	records := func() int64 {
		taken, err := strconv.ParseInt(rows(t, s.database, "select records from storage_accounts where principal_id = $1", s.alice.ID)[0], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return taken
	}
	unlimited := s.Store
	refused := func(when string, want error, owner store.Principal, limits store.StorageLimits) {
		t.Helper()
		s.Store = unlimited.WithStorageLimits(limits)
		defer func() { s.Store = unlimited }()
		if _, err := s.begin(owner); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", when, err, want)
		}
		if left := rows(t, s.database, "select concat((select count(*) from session_cleanup), ' ', (select count(*) from sessions where sandbox_sleep_lease_until is not null))"); left[0] != "0 0" {
			t.Errorf("%s: noted and reserved %s", when, left)
		}
	}
	bob := storetest.Person(t, s.Store, "bob")
	refused("without room for the files", store.ErrStorageFull, bob, store.StorageLimits{FileBytes: files - 1})
	refused("without room for the turns", store.ErrStorageFull, bob, store.StorageLimits{RecordBytes: records() - 1})
	turn := s.queue(s.id)
	refused("with a message in the queue", store.ErrSessionBusy, bob, store.StorageLimits{})
	if _, _, err := s.CancelTurn(ctx, turn.ID, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, s.database, "update session_receivers set listening = true, busy = true, stream_id = $1, harness_id = $1 where session_id = $1", s.id)
	storetest.Exec(t, s.database, "insert into session_receivers (session_id, turn_id, stream_id, harness_id, busy) select $1, $1, $1, $1, true where not exists (select from session_receivers)", s.id)
	refused("with background work", store.ErrWorking, bob, store.StorageLimits{})
	storetest.Exec(t, s.database, "delete from session_receivers")
	place, err := s.ReserveWorkspace(ctx, s.alice.ID, s.id, s.uid, 0, time.Minute)
	if err != nil || place == uuid.Nil {
		t.Fatal(place, err)
	}
	refused("with a terminal", store.ErrInUse, bob, store.StorageLimits{})
	if err := s.ReleaseWorkerPlace(ctx, place); err != nil {
		t.Fatal(err)
	}

	// One operation may exceed a minute's writes, and a fork is one. What is sent next does not
	// wait for the rest of that.
	s.Store = unlimited.WithStorageLimits(store.StorageLimits{FileBytes: files, RecordBytes: records(), BytesPerMinute: files + 1, ActionsPerMinute: 1})
	s.fork(bob)
	if owes := rows(t, s.database, "select written = write_rate and records + files > 2 * write_rate from storage_accounts where principal_id = $1", bob.ID); owes[0] != "true" {
		t.Error("the fork leaves its owner to wait for more than a minute")
	}
	if _, err := s.begin(bob); !errors.Is(err, store.ErrStorageFull) {
		t.Errorf("a second fork: %v", err)
	}
	s.Store = unlimited
	if _, err := s.EndSession(ctx, s.id, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.begin(bob); !errors.Is(err, store.ErrSessionEnded) {
		t.Errorf("once it has ended: %v", err)
	}
}

// A fork is finished only while nobody else could change its session, and by somebody who may
// still open one.
func TestForkUnfinished(t *testing.T) {
	t.Parallel()
	s := open(t).source()
	bob := storetest.Person(t, s.Store, "bob")
	key := s.key(store.Key{Name: "bot"})
	unfinished := func(when string, want error, owner store.Principal, before func(store.Fork)) {
		t.Helper()
		fork, err := s.begin(owner)
		if err != nil {
			t.Fatal(when, err)
		}
		if _, err := s.CopyFiles(ctx, fork); err != nil {
			t.Fatal(when, err)
		}
		before(fork)
		if made, err := s.FinishFork(ctx, fork); !errors.Is(err, want) {
			t.Errorf("%s: %+v, %v, want %v", when, made, err, want)
		}
		if _, err := s.Session(ctx, fork.ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: there is a fork: %v", when, err)
		}
		if account := rows(t, s.database, "select count(*) from storage_accounts where principal_id = $1 and records + files > 0", owner.ID); account[0] != "0" {
			t.Errorf("%s: it is charged", when)
		}
		storetest.Exec(t, s.database, "update sessions set sandbox_sleep_lease_until = null")
	}
	unfinished("after another has reserved the sandbox", store.ErrChanged, bob, func(store.Fork) {
		storetest.Exec(t, s.database, "update sessions set sandbox_sleep_lease_until = now() + interval '1 hour'")
	})
	unfinished("after the reservation has run out", store.ErrChanged, bob, func(store.Fork) {
		storetest.Exec(t, s.database, "update sessions set sandbox_sleep_lease_until = null")
	})
	unfinished("after a file is gone", store.ErrChanged, bob, func(store.Fork) {
		storetest.Exec(t, s.database, "delete from files where turn_id is null")
	})
	unfinished("by a key that is revoked", store.ErrChanged, store.Principal{ID: key.ID, Kind: v1.KindKey}, func(store.Fork) {
		storetest.Drop(t, s.Store, store.LockedSpace.RevokeKey, s.space, key.Name)
	})
	unfinished("after its agent is deleted", store.ErrChanged, bob, func(store.Fork) {
		storetest.Exec(t, s.database, "update agents set deleted_at = now()")
	})
}

// What an unfinished fork was made with is removed once it can no longer be finished. A
// finished one needs its tag for as long as its sandbox may not have slept.
func TestForkLeftovers(t *testing.T) {
	t.Parallel()
	s := open(t).source()
	due := func(when string, want ...uuid.UUID) {
		t.Helper()
		batch, err := s.ClaimSessionCleanup(ctx, nil, 10, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		var got []uuid.UUID
		for _, item := range batch {
			if !item.Fork || item.Sandbox == nil || *item.Sandbox != "default/session-"+item.SessionID.String() {
				t.Errorf("%s: %+v", when, item)
			}
			got = append(got, item.SessionID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v is due, want %v", when, got, want)
		}
		storetest.Exec(t, s.database, "update session_cleanup set retry_at = now() where retry_at < now() + interval '2 minutes'")
	}
	fork, err := s.begin(s.alice)
	if err != nil {
		t.Fatal(err)
	}
	due("while it is made")
	storetest.Exec(t, s.database, "update session_cleanup set retry_at = now()")
	due("once it can no longer be finished", fork.ID)
	storetest.Exec(t, s.database, "delete from session_cleanup")
	storetest.Exec(t, s.database, "update sessions set sandbox_sleep_lease_until = null")

	made := s.fork(s.alice)
	storetest.Exec(t, s.database, "update session_cleanup set retry_at = now()")
	due("before its sandbox woke")
	state := func(state string, version int64) {
		t.Helper()
		if err := s.SetSandboxState(ctx, made.ID, made.SandboxUID, version, state, ""); err != nil {
			t.Fatal(err)
		}
	}
	state(store.SandboxAwake, 1)
	if err := s.SetSandboxBooted(ctx, made.ID, made.SandboxUID, time.Now()); err != nil {
		t.Fatal(err)
	}
	due("while its sandbox is awake")
	state(store.SandboxAsleep, 2)
	due("once its sandbox has slept", made.ID)
	state(store.SandboxAwake, 3)
	if err := s.LoseSandbox(ctx, made.ID, made.SandboxUID); err != nil {
		t.Fatal(err)
	}
	due("once its sandbox is lost", made.ID)

	other := s.fork(s.alice)
	storetest.Exec(t, s.database, "delete from session_cleanup where session_id = $1", made.ID)
	storetest.Exec(t, s.database, "update session_cleanup set retry_at = now()")
	due("beside another")
	if _, err := s.EndSession(ctx, other.ID, ""); err != nil {
		t.Fatal(err)
	}
	due("once it has ended", other.ID)
}

// An agent that has a turn up to a question that nobody answered has forgotten nothing of it,
// in the fork as in the session.
func TestForkRemembersWhatATurnAsked(t *testing.T) {
	t.Parallel()
	s := open(t)
	session := s.session()
	asked := s.running(session)
	s.request(asked.ID, s.writer, turnrecord.ApprovalRequested, `{"id":"1","options":[{"id":"once"}]}`)
	s.end(asked.ID, store.Outcome{StopReason: "cancelled"})
	source := source{supervisor: s, alice: store.Admin, id: session}
	source.uid = source.session().SandboxUID
	for _, id := range []uuid.UUID{source.fork(store.Admin).ID, session} {
		turn := s.running(id)
		has := &store.Remembered{Turns: [][2]int32{{1, int32(asked.Seq)}}, Left: true, Waiting: "1"}
		if _, _, err := s.StartTurnRecord(ctx, s.writer, turn.Checkpoint, progress(1, 1, nil), has); err != nil {
			t.Fatal(err)
		}
		if forgotten := rows(t, s.database, "select count(*) from turns where session_id = $1 and forgotten_at is not null", id); forgotten[0] != "0" {
			t.Errorf("%s turns count as forgotten in the session %s, of which the first is %s", forgotten[0], id, session)
		}
	}
}
