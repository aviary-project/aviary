package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/coder/websocket"
	"github.com/google/uuid"
	credprovider "go.ate.dev/substrate/api/credprovider/v1"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/events"
	"aviary/supervisor/internal/gateway"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/sandbox/runnertest"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

const atKeys = "/v1/spaces/default/keys/"

// keyAs makes a key of the name in the space default, or changes it, and returns it.
func (s *supervisor) keyAs(token, name, body string) (key v1.Key) {
	s.t.Helper()
	if status, _ := s.requestAs(token, "PUT", atKeys+name, body, &key); status != http.StatusCreated && status != http.StatusOK {
		s.t.Fatalf("PUT the key %s %s: status %d, %+v", name, body, status, key)
	}
	return key
}

// rotateAs gives the key another secret, and returns it.
func (s *supervisor) rotateAs(token, name, body string) (key v1.Key) {
	s.t.Helper()
	if status, _ := s.requestAs(token, "POST", atKeys+name+"/rotate", body, &key); status != http.StatusOK || key.Secret == "" {
		s.t.Fatalf("rotate the key %s: status %d, %+v", name, status, key)
	}
	return key
}

// refusalOf sends the request with the token, and returns the status and why it is
// refused.
func (s *supervisor) refusalOf(token, method, path, body string) (int, string) {
	s.t.Helper()
	var refusal v1.Error
	status, _ := s.requestAs(token, method, path, body, &refusal)
	return status, refusal.Message
}

// The owners of a space make keys, each of which calls as itself: it does in the space
// what it says, and nothing elsewhere. Only who makes one is told the key.
func TestKeys(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	i.make("elsewhere")
	s := i.supervisor()
	admin, owner, mia := as("ada", "aviary-admins"), as("oda", "owners"), as("mia", "users")
	agent := s.agentAs(admin)
	expires := time.Now().Add(90 * 24 * time.Hour).UTC().Truncate(time.Second)
	made := s.keyAs(owner, "slack-bot", `{"role": "user", "expires_at": "`+expires.Format(time.RFC3339)+`"}`)
	key := made.Secret
	if !auth.IsSecret(key, auth.KeyPrefix) || made.Begins != key[:8] || made.Role != "user" || made.ExpiresAt == nil ||
		!made.ExpiresAt.Equal(expires) || made.UsedAt != nil || made.CreatedBy == nil || *made.CreatedBy != s.whoIs(owner) {
		t.Fatalf("the key that was made = %+v", made)
	}

	var me v1.Me
	if status, _ := s.requestAs(key, "GET", "/v1/me", "", &me); status != http.StatusOK || me.Principal != (v1.Principal{ID: made.ID, Kind: v1.KindKey, Name: "slack-bot"}) ||
		me.Admin || me.User != "" || len(me.Roles) != 1 || me.Roles["default"] != "user" || !me.ExpiresAt.Equal(expires) {
		t.Errorf("who the key is = %+v, status %d", me, status)
	}
	sent := tell(t, s.remoteAs(agent, key), saying("", "hello"))
	given := s.service.TurnWith(t, string(sent.ID))
	given.Tell("started", started)
	s.done(key, agent, sent, given)
	var session v1.Session
	if status, _ := s.requestAs(owner, "GET", "/v1/sessions/"+sent.ContextID, "", &session); status != http.StatusOK || session.Owner != me.Principal {
		t.Errorf("the session of the key = %+v, status %d", session, status)
	}
	if status, _ := s.refusedAs(mia, "GET", "/v1/sessions/"+sent.ContextID, ""); status != http.StatusNotFound {
		t.Errorf("a user reads the session of the key: status %d, want 404", status)
	}

	// The key is told once, and its owner sees that it is used.
	var listed v1.Keys
	if status, _ := s.requestAs(owner, "GET", atKeys[:len(atKeys)-1], "", &listed); status != http.StatusOK || len(listed.Keys) != 1 || listed.MaxActiveSessions != 10 {
		t.Fatalf("the keys = %+v, status %d", listed, status)
	}
	var read v1.Key
	s.requestAs(owner, "GET", atKeys+"slack-bot", "", &read)
	for _, shown := range []v1.Key{listed.Keys[0], read} {
		if shown.Secret != "" || shown.Begins != made.Begins || shown.UsedAt == nil || shown.ID != made.ID || shown.Space != "default" {
			t.Errorf("the key as it is listed = %+v", shown)
		}
	}
	if texts := s.audit(owner, "/v1/spaces/default/audit?kind=keys"); !slices.Equal(texts, []string{"oda create keys/slack-bot"}) {
		t.Errorf("the audit log tells %q", texts)
	}

	// Whatever a key may do, it gives nobody access, and has none elsewhere.
	editor := s.keyAs(owner, "pipeline", `{"role": "editor"}`).Secret
	s.createAs(editor, "mcp-servers", `{"name": "tools", "transport": "stdio", "command": "uvx"}`)
	if texts := s.audit(owner, "/v1/spaces/default/audit?kind=mcp_servers"); !slices.Equal(texts, []string{"pipeline create mcp_servers/tools"}) {
		t.Errorf("the audit log tells %q", texts)
	}
	for _, test := range []struct {
		method, path, body string
		user, editor       int
	}{
		{"GET", "/v1/spaces/default/mcp-servers", "", 403, 200},
		{"GET", "/v1/sessions/" + sent.ContextID, "", 200, 200},
		{"GET", atKeys[:len(atKeys)-1], "", 403, 403},
		{"GET", atKeys + "slack-bot", "", 403, 403},
		{"PUT", atKeys + "more", `{"role": "user"}`, 403, 403},
		{"PUT", atKeys + "slack-bot", `{"role": "editor"}`, 403, 403},
		{"POST", atKeys + "slack-bot/rotate", `{}`, 403, 403},
		{"DELETE", atKeys + "slack-bot", "", 403, 403},
		{"GET", "/v1/keys", "", 403, 403},
		{"GET", "/v1/audit", "", 403, 403},
		{"GET", "/v1/spaces/default/members", "", 403, 403},
		{"PUT", "/v1/spaces/default/members/users/mallory", asRole("owner"), 403, 403},
		{"GET", "/v1/spaces/default/candidates", "", 403, 403},
		{"PUT", "/v1/spaces/mine", "", 403, 403},
		{"DELETE", "/v1/spaces/default", "", 403, 403},
		{"DELETE", "/v1/sessions/" + sent.ContextID + "/record", "", 409, 403},
		{"GET", "/v1/spaces/elsewhere/agents", "", 404, 404},
		{"GET", "/v1/spaces/elsewhere/keys", "", 404, 404},
	} {
		for token, want := range map[string]int{key: test.user, editor: test.editor} {
			if status, _ := s.requestAs(token, test.method, test.path, test.body, nil); status != want {
				t.Errorf("%s %s with a key: status %d, want %d", test.method, test.path, status, want)
			}
		}
	}
	for who, want := range map[string]int{as("eli", "editors"): 403, mia: 403, as("sam"): 404} {
		if status, _ := s.refusedAs(who, "PUT", atKeys+"theirs", `{"role": "user"}`); status != want {
			t.Errorf("someone who does not own the space makes a key: status %d, want %d", status, want)
		}
	}

	for _, wrong := range []struct{ name, body, why string }{
		{"Bot", `{"role": "user"}`, "lowercase letters"},
		{"bot", `{"role": "owner"}`, "user or editor"},
		{"bot", `{}`, "user or editor"},
		{"bot", `{"role": "user", "agents": []}`, "leave it out"},
		{"bot", `{"role": "user", "agents": ["nobody"]}`, "no agent nobody"},
		{"bot", `{"role": "editor", "agents": ["` + nameIn(agent) + `"]}`, "only a key with the role user"},
		{"bot", `{"role": "user", "max_active_sessions": -1}`, "from 1 to"},
		{"bot", `{"role": "user", "expires_at": "2020-01-01T00:00:00Z"}`, "in the past"},
		{"slack-bot", `{"role": "user", "expires_at": "2099-01-01T00:00:00Z"}`, "rotate the key"},
	} {
		if status, why := s.refusalOf(owner, "PUT", atKeys+wrong.name, wrong.body); status != http.StatusBadRequest || !strings.Contains(why, wrong.why) {
			t.Errorf("PUT %s %s: %d %q, want 400 for %q", wrong.name, wrong.body, status, why, wrong.why)
		}
	}
	// What is shown can be sent back, and changes nothing.
	again := s.keyAs(owner, "slack-bot", `{"role": "user", "expires_at": "`+expires.Format(time.RFC3339)+`"}`)
	if again.Secret != "" || again.ID != made.ID || again.Begins != made.Begins {
		t.Errorf("the key after no change = %+v", again)
	}

	other := "x"
	if key[20:21] == other {
		other = "y"
	}
	for what, token := range map[string]string{"mistyped": key[:20] + other + key[21:], "unknown": auth.NewSecret(auth.KeyPrefix)} {
		if status, why := s.refusalOf(token, "GET", "/v1/me", ""); status != http.StatusUnauthorized || !strings.Contains(why, "or a key") {
			t.Errorf("a key that is %s: %d %q", what, status, why)
		}
	}
}

// A key that is narrowed to agents reaches no other, nor what it did with one before,
// whoever asks for it, and through whichever agent.
func TestNarrowedKeys(t *testing.T) {
	t.Parallel()
	i, as, actor := readers(t)
	s := i.supervisor()
	admin, owner := as("ada", "aviary-admins"), as("oda", "owners")
	inside, helper, outside := s.agentAs(admin), s.agentAs(admin), s.agentAs(admin)
	key := s.keyAs(owner, "bot", `{"role": "user"}`).Secret
	talk := func(token, agent string) *a2a.Task {
		t.Helper()
		sent := tell(t, s.remoteAs(agent, token), saying("", "hello"))
		given := s.service.TurnWith(t, string(sent.ID))
		given.Tell("started", started)
		s.done(token, agent, sent, given)
		return sent
	}
	seen, unseen := talk(key, inside), talk(key, outside)
	s.keyAs(owner, "bot", `{"role": "user", "agents": ["`+nameIn(inside)+`", "`+nameIn(helper)+`"]}`)
	var file v1.File
	if status, _ := s.requestAs(key, "POST", "/v1"+inside+"/files?name=a", "a", &file); status != http.StatusCreated {
		t.Fatalf("a file for an agent of the key: status %d", status)
	}
	named := strings.TrimPrefix(file.URL, s.api)

	events := s.followSpace(key, "default")
	var agents v1.Agents
	s.requestAs(key, "GET", "/v1/spaces/default/agents", "", &agents)
	var names []string
	for _, agent := range agents.Agents {
		names = append(names, agent.Name)
	}
	if want := slices.Sorted(slices.Values([]string{nameIn(inside), nameIn(helper)})); !slices.Equal(names, want) {
		t.Errorf("the key lists the agents %v, want %v", names, want)
	}
	for path, want := range map[string]int{
		"/v1" + inside: 200, "/v1" + outside: 404, "/a2a" + inside + "/.well-known/agent-card.json": 200, "/a2a" + outside + "/.well-known/agent-card.json": 404,
		"/v1" + inside + "/sessions": 200, "/v1" + outside + "/sessions": 404,
		"/v1/sessions/" + seen.ContextID: 200, "/v1/sessions/" + unseen.ContextID: 404, "/v1/sessions/" + unseen.ContextID + "/turns": 404,
		"/a2a" + outside + "/tasks/" + string(unseen.ID): 404, named: 200,
	} {
		if status := s.statusOf(key, "GET", path, "", "", ""); status != want {
			t.Errorf("GET %s with the key: status %d, want %d", path, status, want)
		}
	}
	if status, _ := s.refusedAs(key, "POST", "/v1"+outside+"/files?name=a", "a"); status != http.StatusNotFound {
		t.Errorf("a file for another agent: status %d, want 404", status)
	}
	if _, err := s.sendAs(key, outside, saying("", "hello")); err == nil {
		t.Error("the key talks to another agent")
	}
	var listed v1.Sessions
	s.requestAs(key, "GET", "/v1/spaces/default/sessions?id="+seen.ContextID+"&id="+unseen.ContextID, "", &listed)
	if len(listed.Sessions) != 1 || listed.Sessions[0].ID != seen.ContextID {
		t.Errorf("the sessions that the key names = %+v", listed.Sessions)
	}

	// Its agent calls as the key.
	own := tell(t, s.remoteAs(inside, key), saying("", "get help"))
	running := s.service.TurnWith(t, string(own.ID))
	running.Tell("started", started)
	call := tell(t, s.sandboxRemote(helper, actor(running.Sandbox)), saying("", "help"))
	helping := s.service.TurnWith(t, string(call.ID))
	helping.Tell("started", started)
	for _, sandbox := range []string{running.Sandbox, helping.Sandbox} {
		if code := s.sandboxRequest(http.StatusNotFound, actor(sandbox), "GET", "/a2a"+outside+"/.well-known/agent-card.json"); code != "not_found" {
			t.Errorf("an agent of the key finds another: %s", code)
		}
		if _, err := s.sandboxRemote(outside, actor(sandbox)).SendMessage(t.Context(), &a2a.SendMessageRequest{Message: saying("", "help")}); err == nil {
			t.Error("an agent of the key talks to another")
		}
	}

	// The stream tells of its agents and their sessions alone, also of what is deleted.
	for _, session := range []string{seen.ContextID, unseen.ContextID} {
		for _, path := range []string{"", "/record"} {
			if status, _ := s.requestAs(owner, "DELETE", "/v1/sessions/"+session+path, "", nil); status >= 300 {
				t.Fatalf("delete the session %s%s: status %d", session, path, status)
			}
		}
	}
	change := func(agent, model string) {
		s.createAs(admin, "agents", `{"name": "`+nameIn(agent)+`", "harness": "opencode", "model": "`+model+`", "provider": "models"}`)
	}
	change(outside, "another")
	if status, _ := s.requestAs(admin, "DELETE", "/v1"+outside, "", nil); status != http.StatusNoContent {
		t.Fatalf("delete an agent: status %d", status)
	}
	var told []string
	// What changes at once is told in any order, but all of it before what changes next.
	for _, model := range []string{"another", "a third"} {
		change(helper, model)
		for deadline := time.After(patience); ; {
			var event spaceEvent
			open := false
			select {
			case event, open = <-events:
			case <-deadline:
			}
			if !open {
				t.Fatalf("the key is not told of its own agent, but of %v", told)
			}
			told = append(told, event.name+" "+string(event.data))
			if event.name == "agent" && strings.Contains(string(event.data), model) {
				break
			}
		}
	}
	of := func(text string) bool {
		return slices.ContainsFunc(told, func(event string) bool { return strings.Contains(event, text) })
	}
	if of(nameIn(outside)) || of(unseen.ContextID) || !of(`deleted {"kind":"session","id":"`+seen.ContextID) {
		t.Errorf("the key is told of %v", told)
	}

	// To narrow it more takes away what it did with the others, too, and ends the stream
	// that told of them.
	s.keyAs(owner, "bot", `{"role": "user", "agents": ["`+nameIn(helper)+`"]}`)
	for _, path := range []string{"/v1/sessions/" + own.ContextID, named} {
		if status, _ := s.refusedAs(key, "GET", path, ""); status != http.StatusNotFound {
			t.Errorf("GET %s of an agent that the key uses no more: status %d, want 404", path, status)
		}
	}
	ends(t, "that the key had before it was narrowed", events)
	s.keyAs(owner, "bot", `{"role": "user"}`)
	talk(key, inside)
}

// What waits in the queue behind the sessions of a key does not tell the key of those that
// it may not see any more.
func TestQueuedTurnsOfNarrowedKeys(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	i.config.MaxActiveSessionsPerSender, i.config.Idle = 2, time.Hour
	i.service.Room(5)
	s := i.supervisor()
	admin, owner := as("ada", "aviary-admins"), as("oda", "owners")
	inside, outside := s.agentAs(admin), s.agentAs(admin)
	key := s.keyAs(owner, "bot", `{"role": "user"}`).Secret
	begin := func(agent string) *a2a.Task {
		t.Helper()
		sent := tell(t, s.remoteAs(agent, key), saying("", "work"))
		s.service.TurnWith(t, string(sent.ID)).Tell("started", started)
		return sent
	}
	begin(outside)
	seen := begin(inside)
	s.keyAs(owner, "bot", `{"role": "user", "agents": ["`+nameIn(inside)+`"]}`)
	waiting := tell(t, s.remoteAs(inside, key), saying("", "work"))
	var got v1.Queued
	s.requestAs(key, "GET", "/v1/sessions/"+waiting.ContextID+"/turns/"+string(waiting.ID)+"/queue", "", &got)
	if got.WaitsFor != v1.WaitsForSender || got.Limit != 2 || len(got.Sessions) != 1 || got.Sessions[0].ID != seen.ContextID {
		t.Errorf("what the turn waits for = %+v, want only the session %s", got, seen.ContextID)
	}
}

// A key that is rotated goes on as itself with the next secret. The one before is taken for
// a while, or ends at once with whatever it opened.
func TestRotatedKeys(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	i.config.Idle, i.lookAgain = time.Hour, 50*time.Millisecond
	s := i.supervisor()
	admin, owner := as("ada", "aviary-admins"), as("oda", "owners")
	agent := s.agentAs(admin)
	first := s.keyAs(owner, "bot", `{"role": "user"}`)
	send := func(key, context string) *a2a.Task {
		t.Helper()
		sent := tell(t, s.remoteAs(agent, key), saying(context, "hello"))
		given := s.service.TurnWith(t, string(sent.ID))
		given.Tell("started", started)
		s.done(key, agent, sent, given)
		return sent
	}
	session := send(first.Secret, "").ContextID
	second := s.rotateAs(owner, "bot", `{}`)
	if second.ID != first.ID || second.Secret == first.Secret || len(second.Replaced) != 1 || second.Replaced[0].Begins != first.Begins || second.Replaced[0].ExpiresAt == nil {
		t.Errorf("the key that was rotated = %+v", second)
	}
	send(first.Secret, session)
	send(second.Secret, session)

	terminal, _, err := websocket.Dial(t.Context(), s.api+"/v1/sessions/"+session+"/exec?command=cat&stdin=true", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + first.Secret}}, Subprotocols: []string{execProtocol},
	})
	if err != nil {
		t.Fatal(err)
	}
	stays := s.watchSession(second.Secret, session)
	until(t, stays, "session", func(v1.Session) bool { return true })
	third := s.rotateAs(owner, "bot", `{"end_now": true, "expires_at": "`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"}`)
	if len(third.Replaced) != 0 || third.ExpiresAt == nil {
		t.Errorf("the key whose others ended = %+v", third)
	}
	if got := read(t, terminal); got.closed.Code != websocket.StatusPolicyViolation {
		t.Errorf("the terminal of a secret that ended closed with %+v", got.closed)
	}
	ends(t, "of a secret that ended", stays)
	for _, ended := range []string{first.Secret, second.Secret} {
		if status, _ := s.refusalOf(ended, "GET", "/v1/me", ""); status != http.StatusUnauthorized {
			t.Errorf("a secret that ended: status %d, want 401", status)
		}
	}
	send(third.Secret, session)

	// A key that has expired says so, and comes back with another secret.
	storetest.Exec(t, i.database, "update key_secrets set expires_at = now()")
	if status, why := s.refusalOf(third.Secret, "GET", "/v1/me", ""); status != http.StatusUnauthorized || !strings.Contains(why, "expired") {
		t.Errorf("a key that has expired: %d %q", status, why)
	}
	send(s.rotateAs(owner, "bot", `{}`).Secret, session)
	if status, _ := s.refusedAs(owner, "POST", atKeys+"none/rotate", `{}`); status != http.StatusNotFound {
		t.Errorf("rotate a key that there is not: status %d, want 404", status)
	}
}

// With a key that is revoked ends what it did: the turn that runs and those that wait, its
// sessions and what its agents call. What was said stays for the space's owners.
func TestRevokedKeys(t *testing.T) {
	t.Parallel()
	i, as, actor := readers(t)
	s := i.supervisor()
	admin, owner, mia := as("ada", "aviary-admins"), as("oda", "owners"), as("mia", "users")
	agent := s.agentAs(admin)
	key := s.keyAs(owner, "bot", `{"role": "user"}`).Secret
	idle := tell(t, s.remoteAs(agent, key), saying("", "hello"))
	given := s.service.TurnWith(t, string(idle.ID))
	given.Tell("started", started)
	s.done(key, agent, idle, given)
	sent := tell(t, s.remoteAs(agent, key), saying("", "work for hours"))
	running := s.service.TurnWith(t, string(sent.ID))
	running.Tell("started", started)
	waiting := tell(t, s.remoteAs(agent, key), saying(sent.ContextID, "and then"))
	hers := tell(t, s.remoteAs(agent, mia), saying("", "work for hours"))
	goesOn := s.service.TurnWith(t, string(hers.ID))
	goesOn.Tell("started", started)

	if status, _ := s.requestAs(owner, "DELETE", atKeys+"bot", "", nil); status != http.StatusNoContent {
		t.Fatalf("revoke the key: status %d", status)
	}
	if status, why := s.refusalOf(key, "GET", "/v1/me", ""); status != http.StatusUnauthorized || !strings.Contains(why, "revoked") {
		t.Errorf("a key that is revoked: %d %q", status, why)
	}
	if code := s.sandboxRequest(http.StatusForbidden, actor(running.Sandbox), "GET", "/a2a"+agent+"/.well-known/agent-card.json"); code != "forbidden" {
		t.Errorf("the agent of a key that is revoked calls another: %s", code)
	}
	running.Stopped(t)
	running.Tell("finished", map[string]string{"stop_reason": "cancelled"})
	for _, context := range []string{idle.ContextID, sent.ContextID} {
		var session v1.Session
		eventually(t, "the session of the key ends", func() bool {
			status, _ := s.requestAs(owner, "GET", "/v1/sessions/"+context, "", &session)
			return status == http.StatusOK && session.EndedAt != nil
		})
		if session.EndReason != store.EndKeyRevoked || session.Owner.Name != "bot" {
			t.Errorf("the session that ended = %+v", session)
		}
	}
	for _, id := range []a2a.TaskID{sent.ID, waiting.ID} {
		if ended := task(t, s.remoteAs(agent, owner), id); ended.Status.State != a2a.TaskStateCanceled {
			t.Errorf("the task %s of the key is %s, want it cancelled", id, ended.Status.State)
		}
	}
	s.done(mia, agent, hers, goesOn)
	if texts := s.audit(owner, "/v1/spaces/default/audit?kind=keys&kind=sessions"); !slices.Equal(texts, []string{"oda create keys/bot", "oda delete keys/bot"}) {
		t.Errorf("the audit log tells %q", texts)
	}
	// Another key of the name has nothing of it.
	next := s.keyAs(owner, "bot", `{"role": "user"}`).Secret
	if status, _ := s.refusedAs(next, "GET", "/v1/sessions/"+idle.ContextID, ""); status != http.StatusNotFound {
		t.Errorf("the next key of the name reads what the one before said: status %d, want 404", status)
	}
}

// The API passes on the tokens of people alone. An endpoint that takes them gets no key,
// neither as it is checked nor from what a key's agent does, and says why.
func TestKeysGoNowhereElse(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	host := sandbox.Host{TLS: true, Name: "gateway.example.com", Port: 443}
	i.making.tokenHosts = []sandbox.Host{host}
	s := i.supervisor()
	admin := issuer.TokenWith(t, map[string]any{"sub": "ada", "groups": []string{"aviary-admins"}})
	s.createAs(admin, "model-providers", `{"name": "models", "url": "https://gateway.example.com/v1", "auth": "user_token"}`)
	s.createAs(admin, "mcp-servers", `{"name": "tools", "transport": "http", "url": "https://gateway.example.com/mcp", "auth": "user_token"}`)
	agent := s.createAs(admin, "agents", `{"name": "an-agent", "harness": "opencode", "model": "a-model", "provider": "models", "mcp_servers": ["tools"]}`)
	key := s.keyAs(admin, "pipeline", `{"role": "editor"}`).Secret
	for _, token := range []string{key, masterKey} {
		for _, path := range []string{"model-providers/models/check", "mcp-servers/tools/check"} {
			var checked v1.Check
			if status, _ := s.requestAs(token, "POST", "/v1/spaces/default/"+path, "", &checked); status != http.StatusOK || checked.Reached || !strings.Contains(checked.Reason, "one with a key does not") {
				t.Errorf("%s with a key: status %d, %+v", path, status, checked)
			}
		}
		sent := tell(t, s.remoteAs(agent, token), saying("", "hello"))
		given := s.service.TurnWith(t, string(sent.ID))
		given.Tell("started", started)
		answer, err := s.gateway.FetchSecret(context.Background(), &credprovider.FetchSecretRequest{
			Uri: gateway.ModelKey(host), ActorSpiffeId: "spiffe://substrate-actor.local/actor/" + given.Sandbox,
		})
		if got := string(answer.GetOpaqueBytes()); err != nil || got != gateway.Placeholder {
			t.Errorf("the provider gets %q for a key, %v, want none", got, err)
		}
	}
	if kept, found, err := events.New(i.log, i.retention).Token(t.Context(), uuid.MustParse(s.whoIs(key).ID)); err != nil || found {
		t.Errorf("the key is kept: %d bytes, %v", len(kept), err)
	}
}

// What a session of a key asks, the owners of its space and administrators may answer, too:
// whoever calls with the key may have nowhere to. It is told who did. Nobody else answers,
// and nobody at all for a person.
func TestAnswersForKeys(t *testing.T) {
	t.Parallel()
	i, as, actor := readers(t)
	s := i.supervisor()
	admin, owner, mia := as("ada", "aviary-admins"), as("oda", "owners"), as("mia", "users")
	agent := s.agentAs(admin)
	key, reads := s.keyAs(owner, "bot", `{"role": "user"}`).Secret, s.keyAs(owner, "usage", `{"role": "editor"}`).Secret
	asked := func(token string) (*a2a.Task, *runnertest.Turn) {
		t.Helper()
		sent := tell(t, s.remoteAs(agent, token), saying("", "deploy"))
		given := s.service.TurnWith(t, string(sent.ID))
		given.Tell("started", started)
		given.Tell("approval.requested", asks)
		eventually(t, "the turn asks", func() bool {
			return task(t, s.remoteAs(agent, token), sent.ID).Status.State == a2a.TaskStateInputRequired
		})
		return sent, given
	}
	answer := func(token string, sent *a2a.Task) error {
		t.Helper()
		_, err := s.sendAs(token, agent, answering(t, sent, "1", "once"))
		return err
	}
	theirs, _ := asked(mia)
	for who, token := range map[string]string{"an owner": owner, "an administrator": admin, "a key": key} {
		if err := answer(token, theirs); err == nil {
			t.Errorf("%s answers for mia", who)
		}
	}
	for who, token := range map[string]string{"oda": owner, "ada": admin, "bot": key} {
		sent, given := asked(key)
		for what, stranger := range map[string]string{"a user": mia, "an editor": as("eli", "editors"), "another key": reads} {
			if err := answer(stranger, sent); err == nil {
				t.Errorf("%s answers for the key", what)
			}
		}
		if _, err := s.sandboxRemote(agent, actor(given.Sandbox)).SendMessage(t.Context(), &a2a.SendMessageRequest{Message: answering(t, sent, "1", "once")}); !errors.Is(err, a2a.ErrUnauthorized) {
			t.Errorf("the agent of the key answers itself: %v", err)
		}
		if given.AnswerCount() != 0 {
			t.Fatal("an answer that was refused reached the runner")
		}
		if err := answer(token, sent); err != nil {
			t.Fatalf("%s answers for the key: %v", who, err)
		}
		if request, option := given.Answered(t); request != "1" || option != "once" {
			t.Errorf("the harness was given option %q for request %q", option, request)
		}
		record, _ := task(t, s.remoteAs(agent, owner, activity), sent.ID).Metadata[activity].(map[string]any)
		items, _ := record["items"].([]any)
		var by any
		if len(items) > 0 {
			by, _ = items[0].(map[string]any)["answered_by"].(map[string]any)["name"]
		}
		if by != who {
			t.Errorf("the record names %v for who answered, want %s", by, who)
		}
		want := []string{who + " answer sessions/" + sent.ContextID + " of bot with " + nameIn(agent)}
		if who == "bot" {
			want = nil
		}
		if texts := s.audit(owner, "/v1/spaces/default/audit?kind=sessions&name="+sent.ContextID); !slices.Equal(texts, want) {
			t.Errorf("the audit log tells %q, want %q", texts, want)
		}
	}
	// They still write in none of its sessions.
	sent, _ := asked(key)
	if _, err := s.sendAs(owner, agent, saying(sent.ContextID, "and me")); !errors.Is(err, a2a.ErrUnauthorized) {
		t.Errorf("an owner of the space writes in the session of the key: %v", err)
	}
}

// What the background work of a session of a key asks, they answer too.
func TestBackgroundAnswersForKeys(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	b := i.background()
	s := i.supervisor()
	admin, owner := as("ada", "aviary-admins"), as("oda", "owners")
	agent := s.agentAs(admin)
	key, reads := s.keyAs(owner, "bot", `{"role": "user"}`).Secret, s.keyAs(owner, "usage", `{"role": "editor"}`).Secret
	turn := tell(t, s.remoteAs(agent, key), saying("", "delegate"))
	at := "/v1/sessions/" + turn.ContextID
	runner := i.service.TurnWith(t, string(turn.ID))
	runner.Tell("started", b.started())
	child := b.tell(0, turn.ID, "subagent.update", `{"sessionId":"child","title":"Check the docs","state":{"state":"running"}}`)
	runner.Tell("finished", b.finished())
	long := b.body("/tool_call/input/command", "rm -r build")
	b.tell(child, turn.ID, "approval.requested", `{"id":"3","tool_call":{"id":"t","title":"rm -r build","input":{"command":""}},"options":[{"id":"once","name":"Allow"},{"id":"no","name":"Deny"}]}`, long)
	var listed v1.SessionWork
	eventually(t, "the subagent asks", func() bool {
		s.requestAs(owner, "GET", at+"/work", "", &listed)
		return len(listed.Approvals) == 1
	})
	path, whole := at+"/approvals/"+listed.Approvals[0].ID, fmt.Sprintf("/bodies/%s?end=%d", long.ID, long.End)
	for who, test := range map[string]struct {
		token  string
		status int
	}{"a user": {as("mia", "users"), 404}, "an editor": {as("eli", "editors"), 403}, "another key": {reads, 403}} {
		if status, _ := s.refusedAs(test.token, "POST", path, `{"option_id": "once"}`); status != test.status {
			t.Errorf("%s answers for the key: status %d, want %d", who, status, test.status)
		}
		// Whoever reads the session reads all that its work does.
		sees := http.StatusOK
		if test.status == http.StatusNotFound {
			sees = http.StatusNotFound
		}
		for _, what := range []string{at + "/work/" + listed.Work[0].ID + "/events", at + "/work/" + listed.Work[0].ID + whole, path + whole} {
			if response, _ := s.readAs(test.token, what, ""); response.StatusCode != sees {
				t.Errorf("%s reads %s: %s, want %d", who, what, response.Status, sees)
			}
		}
	}
	var given v1.WorkApproval
	if status, _ := s.requestAs(owner, "POST", path, `{"option_id": "once"}`, &given); status != http.StatusOK || given.AnsweredBy == nil || *given.AnsweredBy != s.whoIs(owner) {
		t.Errorf("an owner answers for the key: status %d, %+v", status, given)
	}
	if command := b.command(t); command.op != "answer_session_approval" || command.Option != "once" {
		t.Errorf("the runner got %+v", command)
	}
	if texts, want := s.audit(owner, "/v1/spaces/default/audit?kind=sessions"), []string{"oda answer sessions/" + turn.ContextID + " of bot with " + nameIn(agent)}; !slices.Equal(texts, want) {
		t.Errorf("the audit log tells %q, want %q", texts, want)
	}
}

// Each key has as many sessions at work as a person, or as many as it says.
func TestActiveSessionsOfKeys(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	i.config.MaxActiveSessionsPerSender, i.config.Idle = 1, time.Hour
	i.service.Room(5)
	s := i.supervisor()
	owner := as("oda", "owners")
	agent := s.agentAs(as("ada", "aviary-admins"))
	plain, more := s.keyAs(owner, "plain", `{"role": "user"}`).Secret, s.keyAs(owner, "more", `{"role": "user", "max_active_sessions": 2}`).Secret
	begin := func(key string) {
		t.Helper()
		sent := tell(t, s.remoteAs(agent, key), saying("", "work"))
		s.service.TurnWith(t, string(sent.ID)).Tell("started", started)
	}
	waits := func(key string, limit int) *a2a.Task {
		t.Helper()
		sent := tell(t, s.remoteAs(agent, key), saying("", "work"))
		var got v1.Queued
		if s.requestAs(key, "GET", "/v1/sessions/"+sent.ContextID+"/turns/"+string(sent.ID)+"/queue", "", &got); got.WaitsFor != v1.WaitsForSender || got.Limit != limit {
			t.Errorf("a turn beyond the limit = %+v, want it to wait with %d at work", got, limit)
		}
		return sent
	}
	begin(plain)
	begin(more)
	begin(more)
	next := waits(more, 2)
	waits(plain, 1)
	// What waits goes on once the key may have more.
	s.keyAs(owner, "more", `{"role": "user", "max_active_sessions": 3}`)
	s.service.TurnWith(t, string(next.ID)).Tell("started", started)
}

// Administrators find a key in any space by how it begins, as one that has leaked does.
func TestFindKeys(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	i.make("elsewhere")
	s := i.supervisor()
	admin := as("ada", "aviary-admins")
	leaked := s.keyAs(admin, "bot", `{"role": "user"}`)
	var other v1.Key
	s.requestAs(admin, "PUT", "/v1/spaces/elsewhere/keys/ci", `{"role": "editor"}`, &other)
	find := func(query string) (found v1.Keys) {
		t.Helper()
		if status, _ := s.requestAs(admin, "GET", "/v1/keys"+query, "", &found); status != http.StatusOK {
			t.Fatalf("GET /v1/keys%s: status %d", query, status)
		}
		return found
	}
	for _, begins := range []string{leaked.Begins, leaked.Secret} {
		if found := find("?q=" + begins); len(found.Keys) != 1 || found.Keys[0].ID != leaked.ID || found.Keys[0].Space != "default" || found.Keys[0].Secret != "" {
			t.Errorf("the key that begins so = %+v", found)
		}
	}
	first := find("?limit=1")
	if len(first.Keys) != 1 || !first.More || first.Keys[0].ID != other.ID || first.Keys[0].Space != "elsewhere" {
		t.Errorf("the newest key = %+v", first)
	}
	if next := find("?limit=1&before=" + other.ID); len(next.Keys) != 1 || next.More || next.Keys[0].ID != leaked.ID {
		t.Errorf("the next = %+v", next)
	}
	if status, _ := s.refusedAs(as("oda", "owners"), "GET", "/v1/keys", ""); status != http.StatusForbidden {
		t.Errorf("an owner looks for the keys of every space: status %d, want 403", status)
	}
}

// Whoever has a key calls where nobody signs in, too.
func TestKeysWithoutSignIn(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	agent := s.agent()
	key := s.keyAs("", "bot", `{"role": "user"}`).Secret
	sent := tell(t, s.remoteAs(agent, key), saying("", "hello"))
	given := s.service.TurnWith(t, string(sent.ID))
	given.Tell("started", started)
	s.done(key, agent, sent, given)
	if got := s.whoIs(key); got.Kind != v1.KindKey || got.Name != "bot" {
		t.Errorf("who the key is = %+v", got)
	}
}
