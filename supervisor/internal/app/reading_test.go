package app

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/coder/websocket"
	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/auth/authtest"
	"aviary/supervisor/internal/sandbox/runnertest"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// readers is an installation with people of each kind in the space default: users,
// editors, owners, and others, whom it gives nothing. Its sandboxes call agents.
func readers(t *testing.T) (*installation, func(name string, groups ...string) string, func(sandbox string) string) {
	t.Helper()
	i, issuer := signingIn(t)
	actors := authtest.New(t)
	i.config.SandboxAPI, i.config.MaxAgentDepth = sandboxURL, 2
	i.tokens = auth.NewSandboxes(actors.URL, actors.Keys, sandboxURL, actors.Client())
	i.allow("default", store.RoleUser, "users")
	i.allow("default", store.RoleEditor, "editors")
	i.allow("default", store.RoleOwner, "owners")
	as := func(name string, groups ...string) string {
		return issuer.TokenWith(t, map[string]any{"sub": name, "groups": groups})
	}
	return i, as, func(sandbox string) string { return actors.Token(t, "actor/"+sandbox, sandboxURL) }
}

// done has the agent of the task answer and end its turn.
func (s *supervisor) done(token, agent string, sent *a2a.Task, given *runnertest.Turn) {
	s.t.Helper()
	given.Tell("finished", finished)
	remote := s.remoteAs(agent, token)
	eventually(s.t, "the task ends", func() bool { return task(s.t, remote, sent.ID).Status.State == a2a.TaskStateCompleted })
}

// Editors and owners read the sessions of everyone in a space, and users only their own:
// a request about one of another is answered as if there were none, and no list, count or
// stream tells of one.
func TestWhoSeesASession(t *testing.T) {
	t.Parallel()
	i, as, actor := readers(t)
	s := i.supervisor()
	admin, mia := as("ada", "aviary-admins"), as("mia", "users")
	agent := s.agentAs(admin)
	s.createAs(admin, "mcp-servers", `{"name": "tools", "transport": "stdio", "command": "uvx"}`)

	// Mia's message names a file, and her agent calls another.
	var file v1.File
	if status, _ := s.requestAs(mia, "POST", "/v1"+agent+"/files?name=notes.txt", "to do", &file); status != http.StatusCreated {
		t.Fatalf("upload: status %d", status)
	}
	if status, _ := s.requestAs(admin, "GET", "/v1/files/"+file.ID, "", nil); status != http.StatusNotFound {
		t.Errorf("an administrator reads what mia is still to send: status %d, want 404", status)
	}
	sent := tell(t, s.remoteAs(agent, mia), naming("", "read the file", file.URL))
	given := s.service.TurnWith(t, string(sent.ID))
	given.Tell("started", started)
	call := tell(t, s.sandboxRemote(agent, actor(given.Sandbox)), saying("", "help"))
	callee := s.service.TurnWith(t, string(call.ID))
	callee.Tell("started", started)
	s.done(mia, agent, call, callee)
	s.done(mia, agent, sent, given)

	// The others who may talk to the agent have done so, too.
	callers := map[string]string{
		"users": as("uma", "users"), "editors": as("eli", "editors"), "owners": as("oda", "owners"), "administrators": admin, "mia": mia, "others": as("sam"),
	}
	reading := []string{"editors", "owners", "administrators", "mia"}
	contexts := map[string]string{sent.ContextID: "mia", call.ContextID: "mia"}
	for who, token := range callers {
		if who == "mia" || who == "others" {
			continue
		}
		own := tell(t, s.remoteAs(agent, token), saying("", "hello"))
		contexts[own.ContextID] = who
		turn := s.service.TurnWith(t, string(own.ID))
		turn.Tell("started", started)
		s.done(token, agent, own, turn)
	}

	session, turn := "/v1/sessions/"+sent.ContextID, string(sent.ID)
	const wrong = http.StatusBadRequest
	for path, status := range map[string]int{
		session:                                    http.StatusOK,
		session + "/turns":                         http.StatusOK,
		session + "/turns?turn=" + turn:            http.StatusOK,
		session + "/turns/" + turn + "/items":      http.StatusOK,
		session + "/turns/" + turn + "/follow-ups": http.StatusOK,
		session + "/turns/" + turn + "/queue":      http.StatusOK,
		session + "/turns/" + turn + "/bodies/a":   wrong,
		session + "/calls":                         http.StatusOK,
		session + "/work":                          http.StatusOK,
		session + "/work?ended=true":               http.StatusOK,
		session + "/events":                        http.StatusOK,
		session + "/sandbox":                       http.StatusOK,
		session + "/workspace":                     http.StatusOK,
		session + "/workspace/search?query=notes":  http.StatusOK,
		session + "/workspace/content":             wrong,
		session + "/workspace/archive":             http.StatusOK,
		"/v1/files/" + file.ID:                     http.StatusOK,
		"/a2a" + agent + "/sessions/" + sent.ContextID + "/turns/" + turn + "/messages":        wrong,
		"/a2a" + agent + "/sessions/" + sent.ContextID + "/turns/" + turn + "/bodies/a?end=no": wrong,
	} {
		for who, token := range callers {
			want := status
			if !slices.Contains(reading, who) {
				want = http.StatusNotFound
			}
			// What the path asks for is checked first by some, which tells nothing.
			if got := s.statusOf(token, "GET", path, "", "", ""); got != want && !(status == wrong && got == wrong) {
				t.Errorf("GET %s by one of the %s: status %d, want %d", path, who, got, want)
			}
		}
	}

	// What only the owner of a session does is refused to those who read it, and what the
	// owners of its space do to the rest of these.
	for _, test := range []struct {
		method, path, body string
		managing           bool
	}{
		{"PUT", session, `{"title": "theirs"}`, false},
		{"PUT", session + "/mcp-servers/tools", `{"enabled": true}`, false},
		{"DELETE", session + "/mcp-servers", "", false},
		{"PUT", session + "/sandbox", `{"resources": {"limits": {"cpu": "4"}}}`, false},
		{"POST", session + "/sandbox/restart", "", false},
		{"POST", session + "/fork", "", false},
		{"GET", session + "/exec", "", false},
		{"PUT", session + "/workspace/content?path=a", "a", false},
		{"POST", session + "/approvals/" + uuid.NewString(), `{"option_id": "once"}`, false},
		{"POST", session + "/work/" + uuid.NewString() + "/cancel", "", true},
		{"DELETE", session, "", true},
		{"DELETE", session + "/record", "", true},
	} {
		for who, want := range map[string]int{"users": 404, "others": 404, "editors": 403, "owners": 403, "administrators": 403} {
			if test.managing && (who == "owners" || who == "administrators") {
				// TestOwnersStopSessions does.
				continue
			}
			if got, _ := s.refusedAs(callers[who], test.method, test.path, test.body); got != want {
				t.Errorf("%s %s by one of the %s: status %d, want %d", test.method, test.path, who, got, want)
			}
		}
	}
	for who, token := range callers {
		remote := s.remoteAs(agent, token)
		if read, err := remote.GetTask(t.Context(), &a2a.GetTaskRequest{ID: sent.ID}); (err == nil) != slices.Contains(reading, who) {
			t.Errorf("one of the %s reads mia's task: %+v, %v", who, read, err)
		}
		for event, err := range remote.SubscribeToTask(t.Context(), &a2a.SubscribeToTaskRequest{ID: sent.ID}) {
			// It has ended.
			if errors.Is(err, a2a.ErrUnsupportedOperation) != slices.Contains(reading, who) {
				t.Errorf("one of the %s follows mia's task: %+v, %v", who, event, err)
			}
		}
	}
	for who, want := range map[string]error{"users": a2a.ErrInvalidParams, "editors": a2a.ErrUnauthorized, "owners": a2a.ErrUnauthorized} {
		if _, err := s.sendAs(callers[who], agent, saying(sent.ContextID, "and me")); !errors.Is(err, want) {
			t.Errorf("one of the %s writes in mia's session: %v, want %v", who, err, want)
		}
		_, err := s.remoteAs(agent, callers[who]).CancelTask(t.Context(), &a2a.CancelTaskRequest{ID: sent.ID})
		if unseen := errors.Is(err, a2a.ErrTaskNotFound); unseen != !slices.Contains(reading, who) {
			t.Errorf("one of the %s cancels mia's task: %v", who, err)
		}
	}

	var named []string
	for id := range contexts {
		named = append(named, "id="+id)
	}
	for who, token := range callers {
		if who == "others" {
			continue
		}
		var want []string
		for id, owner := range contexts {
			if owner == who || who != "mia" && slices.Contains(reading, who) {
				want = append(want, id)
			}
		}
		slices.Sort(want)
		told := func(what string, ids []string) {
			t.Helper()
			slices.Sort(ids)
			if !slices.Equal(ids, want) {
				t.Errorf("%s tells one of the %s of %d sessions, want %d", what, who, len(ids), len(want))
			}
		}
		for _, path := range []string{
			"/v1/spaces/default/sessions", "/v1/spaces/default/sessions?order=tokens", "/v1/spaces/default/sessions?" + strings.Join(named, "&"), "/v1" + agent + "/sessions",
		} {
			var listed v1.Sessions
			s.requestAs(token, "GET", path, "", &listed)
			var ids []string
			for _, session := range listed.Sessions {
				ids = append(ids, session.ID)
			}
			told(path, ids)
		}
		var recent v1.RecentSessions
		s.requestAs(token, "GET", "/v1/spaces/default/sessions/recent", "", &recent)
		var ids []string
		for _, session := range recent.Sessions {
			ids = append(ids, session.ID)
		}
		told("the recent sessions", ids)
		var stats v1.SessionStats
		s.requestAs(token, "GET", "/v1/spaces/default/sessions/stats?since="+time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), "", &stats)
		if stats.Total.Open != int64(len(want)) || stats.Total.Period == nil || stats.Total.Period.Requests != int64(len(want)) {
			t.Errorf("the statistics tell one of the %s of %d sessions and %+v, want %d and as many requests", who, stats.Total.Open, stats.Total.Period, len(want))
		}
		tasks, err := s.remoteAs(agent, token).ListTasks(t.Context(), &a2a.ListTasksRequest{})
		if err != nil {
			t.Fatal(err)
		}
		ids = nil
		for _, task := range tasks.Tasks {
			ids = append(ids, task.ContextID)
		}
		told("the list of tasks", ids)
		if tasks.TotalSize != len(want) {
			t.Errorf("one of the %s has %d tasks in all, want %d", who, tasks.TotalSize, len(want))
		}
		in, err := s.remoteAs(agent, token).ListTasks(t.Context(), &a2a.ListTasksRequest{ContextID: sent.ContextID})
		if err != nil || (in.TotalSize == 1) != slices.Contains(reading, who) {
			t.Errorf("one of the %s lists %d tasks of mia's context: %v", who, in.TotalSize, err)
		}
	}
	// What an agent began is told of the sessions that the caller sees.
	for _, who := range reading {
		var calls v1.Calls
		if s.requestAs(callers[who], "GET", session+"/calls", "", &calls); len(calls.Calls) != 1 || calls.Calls[0].Session.ID != call.ContextID {
			t.Errorf("one of the %s sees the calls %+v, want one", who, calls.Calls)
		}
	}
}

// The stream of a space tells each caller of the sessions that they see, also of one that
// is deleted, and of what its agents connect to only those who may read that.
func TestSpaceEventsByReading(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	s := i.supervisor()
	admin, mia := as("ada", "aviary-admins"), as("mia", "users")
	agent := s.agentAs(admin)
	streams := map[string]<-chan spaceEvent{
		"mia": s.followSpace(mia, "default"), "users": s.followSpace(as("uma", "users"), "default"), "editors": s.followSpace(as("eli", "editors"), "default"),
		"owners": s.followSpace(as("oda", "owners"), "default"),
	}
	sees := []string{"mia", "editors", "owners"}

	sent := tell(t, s.remoteAs(agent, mia), saying("", "hello"))
	given := s.service.TurnWith(t, string(sent.ID))
	given.Tell("started", started)
	s.done(mia, agent, sent, given)
	if status, _ := s.requestAs(mia, "DELETE", "/v1/sessions/"+sent.ContextID, "", nil); status != http.StatusOK {
		t.Fatalf("mia ends her session: status %d", status)
	}
	if status, _ := s.requestAs(mia, "DELETE", "/v1/sessions/"+sent.ContextID+"/record", "", nil); status != http.StatusNoContent {
		t.Fatalf("mia deletes the record: status %d", status)
	}
	for _, who := range sees {
		spaceTold(t, streams[who], "session", func(session v1.Session) bool { return session.ID == sent.ContextID })
		spaceTold(t, streams[who], "deleted", func(gone v1.Deleted) bool { return gone.Kind == store.KindSession && gone.ID == sent.ContextID })
	}
	// Whatever is told after that comes after it to everyone.
	s.createAs(admin, "mcp-servers", `{"name": "tools", "transport": "stdio", "command": "uvx"}`)
	spaceTold(t, streams["owners"], "mcp_server", func(server v1.McpServer) bool { return server.Name == "tools" })
	last := s.agentAs(admin)
	for who, told := range streams {
		var events []string
		for deadline := time.After(patience); ; {
			var event spaceEvent
			open := false
			select {
			case event, open = <-told:
			case <-deadline:
			}
			if !open {
				t.Fatalf("the stream of the %s ended with %v", who, events)
			}
			events = append(events, event.name+" "+string(event.data))
			if event.name == "agent" && strings.Contains(string(event.data), nameIn(last)) {
				break
			}
		}
		of := func(text string) bool {
			return slices.ContainsFunc(events, func(event string) bool { return strings.Contains(event, text) })
		}
		if !slices.Contains(sees, who) && of(sent.ContextID) {
			t.Errorf("the stream of the %s tells of mia's session: %v", who, events)
		}
		if builds := who == "editors" || who == "owners"; builds != (of("mcp_server ") || who == "owners") {
			t.Errorf("the stream of the %s tells of an MCP server: %v", who, events)
		}
	}
}

// The owners of a space stop, end and delete the sessions of others there, which the
// audit log tells. Those who only read them do not.
func TestOwnersStopSessions(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	i.make("elsewhere")
	i.allow("elsewhere", store.RoleOwner, "strangers")
	s := i.supervisor()
	admin, mia, owner, reader := as("ada", "aviary-admins"), as("mia", "users"), as("oda", "owners"), as("eli", "editors")
	agent := s.agentAs(admin)
	for _, stranger := range []string{as("sam", "strangers"), as("uma", "users")} {
		sent := tell(t, s.remoteAs(agent, mia), saying("", "wait"))
		given := s.service.TurnWith(t, string(sent.ID))
		given.Tell("started", started)
		session := "/v1/sessions/" + sent.ContextID
		if _, err := s.remoteAs(agent, reader).CancelTask(t.Context(), &a2a.CancelTaskRequest{ID: sent.ID}); !errors.Is(err, a2a.ErrUnauthorized) || codeOf(err) != "forbidden" {
			t.Errorf("an editor cancels mia's task: %v, want permission denied", err)
		}
		if status, _ := s.refusedAs(stranger, "DELETE", session, ""); status != http.StatusNotFound {
			t.Errorf("someone who does not see mia's session ends it: status %d, want 404", status)
		}
		stopped := make(chan error, 1)
		go func() {
			_, err := s.remoteAs(agent, owner).CancelTask(context.Background(), &a2a.CancelTaskRequest{ID: sent.ID})
			stopped <- err
		}()
		given.Stopped(t)
		given.Tell("finished", map[string]string{"stop_reason": "cancelled"})
		if err := <-stopped; err != nil {
			t.Fatalf("an owner of the space cancels mia's task: %v", err)
		}
		for _, step := range []struct {
			path   string
			status int
		}{{session, http.StatusOK}, {session + "/record", http.StatusNoContent}} {
			if status, _ := s.refusedAs(reader, "DELETE", step.path, ""); status != http.StatusForbidden {
				t.Errorf("an editor: DELETE %s: status %d, want 403", step.path, status)
			}
			if status, _ := s.requestAs(owner, "DELETE", step.path, "", nil); status != step.status {
				t.Errorf("an owner of the space: DELETE %s: status %d, want %d", step.path, status, step.status)
			}
		}
		whose := " sessions/" + sent.ContextID + " of mia with " + nameIn(agent)
		told := s.audit(owner, "/v1/spaces/default/audit?kind=sessions&name="+sent.ContextID)
		if want := []string{"oda stop" + whose, "oda end" + whose, "oda delete" + whose}; !slices.Equal(told, want) {
			t.Errorf("the audit log tells %q, want %q", told, want)
		}
	}
}

// An agent acts for the person whose turn it runs, whatever they may do, and reaches
// what that conversation opened: not the conversations of others, nor the other ones of
// the same person. What a turn asks a person, no agent answers.
func TestAgentsReachTheirConversationAlone(t *testing.T) {
	t.Parallel()
	for _, group := range []string{"users", "owners", "aviary-admins"} {
		t.Run(group, func(t *testing.T) {
			t.Parallel()
			i, as, actor := readers(t)
			s := i.supervisor()
			agent := s.agentAs(as("ada", "aviary-admins"))
			ali, cal := as("ali", group), as("cal", "users")
			ended := func(token, text string) *a2a.Task {
				t.Helper()
				sent := tell(t, s.remoteAs(agent, token), saying("", text))
				given := s.service.TurnWith(t, string(sent.ID))
				given.Tell("started", started)
				s.done(token, agent, sent, given)
				return sent
			}
			others := map[string]*a2a.Task{"cal's conversation": ended(cal, "my salary is 4200"), "another one of ali's": ended(ali, "my password is hunter2")}

			own := tell(t, s.remoteAs(agent, ali), saying("", "read this page"))
			running := s.service.TurnWith(t, string(own.ID))
			running.Tell("started", started)
			remote := s.sandboxRemote(agent, actor(running.Sandbox))
			child := tell(t, remote, saying("", "help me"))
			helping := s.service.TurnWith(t, string(child.ID))
			helping.Tell("started", started)
			helping.Tell("approval.requested", asks)
			running.Tell("approval.requested", asks)
			for _, sent := range []*a2a.Task{own, child} {
				eventually(t, "the turn asks ali", func() bool {
					return task(t, s.remoteAs(agent, ali), sent.ID).Status.State == a2a.TaskStateInputRequired
				})
			}

			for whose, other := range others {
				if read, err := remote.GetTask(t.Context(), &a2a.GetTaskRequest{ID: other.ID}); !errors.Is(err, a2a.ErrTaskNotFound) {
					t.Errorf("ali's agent reads %s: %+v, %v", whose, read, err)
				}
				for event, err := range remote.SubscribeToTask(t.Context(), &a2a.SubscribeToTaskRequest{ID: other.ID}) {
					if !errors.Is(err, a2a.ErrTaskNotFound) {
						t.Errorf("ali's agent follows %s: %+v, %v", whose, event, err)
					}
				}
				if listed, err := remote.ListTasks(t.Context(), &a2a.ListTasksRequest{ContextID: other.ContextID}); err != nil || listed.TotalSize != 0 || len(listed.Tasks) != 0 {
					t.Errorf("ali's agent lists the tasks of %s: %+v, %v", whose, listed, err)
				}
				if _, err := remote.CancelTask(t.Context(), &a2a.CancelTaskRequest{ID: other.ID}); !errors.Is(err, a2a.ErrTaskNotFound) {
					t.Errorf("ali's agent cancels %s: %v", whose, err)
				}
				if _, err := remote.SendMessage(t.Context(), &a2a.SendMessageRequest{Message: saying(other.ContextID, "and")}); !errors.Is(err, a2a.ErrInvalidParams) {
					t.Errorf("ali's agent writes into %s: %v", whose, err)
				}
				messages := "/a2a" + agent + "/sessions/" + other.ContextID + "/turns/" + string(other.ID) + "/messages?after=0&before=9"
				if code := s.sandboxRequest(http.StatusNotFound, actor(running.Sandbox), "GET", messages); code != "not_found" {
					t.Errorf("ali's agent reads the messages of %s: %s", whose, code)
				}
			}
			listed, err := remote.ListTasks(t.Context(), &a2a.ListTasksRequest{})
			if err != nil || listed.TotalSize != 2 || len(listed.Tasks) != 2 {
				t.Errorf("ali's agent lists %+v, %v, want the tasks of its conversation", listed, err)
			}

			// Neither the one that asks nor the one that called it answers.
			for sent, asking := range map[*a2a.Task]*runnertest.Turn{own: running, child: helping} {
				for _, sandbox := range []string{running.Sandbox, helping.Sandbox} {
					_, err := s.sandboxRemote(agent, actor(sandbox)).SendMessage(t.Context(), &a2a.SendMessageRequest{
						Message: answering(t, sent, "1", "once"), Config: &a2a.SendMessageConfig{ReturnImmediately: true},
					})
					if !errors.Is(err, a2a.ErrUnauthorized) || codeOf(err) != "forbidden" {
						t.Errorf("an agent answers what a turn asks ali: %v", err)
					}
				}
				if asking.AnswerCount() != 0 {
					t.Error("the answer of an agent reached the runner")
				}
			}
			// The agent goes on with the session that it opened.
			tell(t, remote, saying(child.ContextID, "and this"))
		})
	}
}

// An agent acts for its person as they signed in last, for as long as the installation
// says, with no token of theirs, and with the roles that they have by then.
func TestAgentsActForWhoSignedIn(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	actors := authtest.New(t)
	i.config.SandboxAPI = sandboxURL
	i.tokens = auth.NewSandboxes(actors.URL, actors.Keys, sandboxURL, actors.Client())
	i.allow("default", store.RoleUser, "users")
	// Nothing keeps anyone's token.
	i.keys, i.signedInFor = nil, 48*time.Hour
	s := i.supervisor()
	as := func(name, group string, minutesAgo int) string {
		return issuer.TokenWith(t, map[string]any{"sub": name, "groups": []string{group}, "iat": time.Now().Add(-time.Duration(minutesAgo) * time.Minute).Unix()})
	}
	agent, _ := s.delegationAgents(as("ada", "aviary-admins", 0))
	sent := tell(t, s.remoteAs(agent, as("bri", "users", 3)), saying("", "work for days"))
	given := s.service.TurnWith(t, string(sent.ID))
	given.Tell("started", started)
	card := "/a2a" + agent + "/.well-known/agent-card.json"
	calls := func(when string, status int) {
		t.Helper()
		request, err := http.NewRequest("GET", s.api+card, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := (fromSandbox{actors.Token(t, "actor/"+given.Sandbox, sandboxURL), httpClient.Transport}).RoundTrip(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != status {
			t.Errorf("bri's agent calls another %s: status %d, want %d", when, response.StatusCode, status)
		}
	}
	signedIn := func(ago string) {
		t.Helper()
		storetest.Exec(t, i.database, "update identities set issued_at = now() - $1::interval where subject = 'bri'", ago)
	}
	calls("after bri signed in", http.StatusOK)
	signedIn("47 hours")
	calls("two days later", http.StatusOK)
	signedIn("49 hours")
	calls("later than that", http.StatusForbidden)
	// Whoever uses the installation signs in.
	s.requestAs(as("bri", "users", 2), "GET", "/v1/me", "", nil)
	calls("after bri came back", http.StatusOK)
	s.requestAs(as("bri", "others", 1), "GET", "/v1/me", "", nil)
	calls("after bri left the group", http.StatusNotFound)
}

// What someone opened with a token of their provider goes on while the token lasts, and after
// that only if they could still open it as they signed in last: a group that they have left by
// then gives them nothing.
func TestConnectionsPastTheirToken(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.allow("default", store.RoleUser, "users")
	i.lookAgain = 50 * time.Millisecond
	s := i.supervisor()
	as := func(name, group string, issued, expires time.Time) string {
		return issuer.TokenWith(t, map[string]any{"sub": name, "groups": []string{group}, "iat": issued.Unix(), "exp": expires.Unix()})
	}
	admin := issuer.TokenWith(t, map[string]any{"sub": "ada", "groups": []string{"aviary-admins"}})
	now := time.Now()
	until := now.Add(5 * time.Second).Truncate(time.Second)
	left, stays := s.followSpace(as("mia", "users", now.Add(-time.Minute), until), "default"), s.followSpace(as("eli", "users", now.Add(-time.Minute), until), "default")
	s.whoIs(as("mia", "others", now, now.Add(time.Hour)))
	s.whoIs(as("eli", "users", now, now.Add(time.Hour)))
	ends(t, "of who has left the group", left)
	if time.Now().Before(until) {
		t.Error("the stream ended before its token did")
	}
	agent := nameIn(s.agentAs(admin))
	spaceTold(t, stays, "agent", func(one v1.Agent) bool { return one.Name == agent })
}

// A message that waits is cancelled once whoever sent it may no longer talk to the agent:
// someone who is no member any more, or a key that may use only others. What runs goes on,
// and so does what the others sent, also a service whose token lasts for longer than agents
// act for a person.
func TestQueuedTurnsEndWithTheAccess(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.allow("default", store.RoleUser, "users", "services")
	i.lookAgain = time.Millisecond
	s := i.supervisor()
	const day = 24 * time.Hour
	as := func(name, group string, age time.Duration) string {
		now := time.Now()
		return issuer.TokenWith(t, map[string]any{"sub": name, "groups": []string{group}, "iat": now.Add(-age).Unix(), "exp": now.Add(100 * day).Unix()})
	}
	admin := as("ada", "aviary-admins", 0)
	agent, other := s.agentAs(admin), s.agentAs(admin)
	type sender struct {
		running     *runnertest.Turn
		first, next *a2a.Task
	}
	sends := func(token string) (of sender) {
		t.Helper()
		of.first = tell(t, s.remoteAs(agent, token), saying("", "work for hours"))
		of.running = s.service.TurnWith(t, string(of.first.ID))
		of.running.Tell("started", started)
		of.next = tell(t, s.remoteAs(agent, token), saying(of.first.ContextID, "and then"))
		return of
	}
	mia, bot, ci := sends(as("mia", "users", 0)), sends(s.keyAs(admin, "bot", `{"role": "user"}`).Secret), sends(as("ci", "services", i.signedInFor+day))
	if status, _ := s.requestAs(admin, "DELETE", "/v1/spaces/default/members/groups/users", "", nil); status != http.StatusNoContent {
		t.Fatalf("remove the users: status %d", status)
	}
	s.keyAs(admin, "bot", `{"role": "user", "agents": ["`+nameIn(other)+`"]}`)

	remote := s.remoteAs(agent, admin)
	for _, of := range []sender{mia, bot, ci} {
		of.running.Tell("finished", finished)
	}
	s.service.TurnWith(t, string(ci.next.ID)).Tell("started", started)
	for who, of := range map[string]sender{"mia": mia, "the key": bot} {
		eventually(t, "what "+who+" sent last is cancelled", func() bool { return task(t, remote, of.next.ID).Status.State == a2a.TaskStateCanceled })
		if first := task(t, remote, of.first.ID); first.Status.State != a2a.TaskStateCompleted {
			t.Errorf("what ran for %s is %s, want it completed", who, first.Status.State)
		}
	}
}

// What stays open is ended once whoever opened it could not open it any more: a
// terminal, a stream, a message that waits for its answer.
func TestConnectionsEndWithTheAccess(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	i.allow("default", store.RoleEditor, "leads")
	i.config.Idle, i.lookAgain = time.Hour, 50*time.Millisecond
	s := i.supervisor()
	admin := as("ada", "aviary-admins")
	agent := s.agentAs(admin)
	member := func(name string, body string) {
		t.Helper()
		method, want := "PUT", http.StatusOK
		if body == "" {
			method, want = "DELETE", http.StatusNoContent
		}
		if status, _ := s.requestAs(admin, method, "/v1/spaces/default/members/groups/"+name, body, nil); status != want {
			t.Fatalf("%s the member %s: status %d", method, name, status)
		}
	}
	terminal := func(token, session string) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.Dial(t.Context(), s.api+"/v1/sessions/"+session+"/exec?command=cat&stdin=true", &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}, Subprotocols: []string{execProtocol},
		})
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	begin := func(token string) (*a2a.Task, *runnertest.Turn) {
		t.Helper()
		sent := tell(t, s.remoteAs(agent, token), saying("", "hello"))
		given := s.service.TurnWith(t, string(sent.ID))
		given.Tell("started", started)
		return sent, given
	}

	mia, eli := as("mia", "users"), as("eli", "editors")
	sent, given := begin(mia)
	s.done(mia, agent, sent, given)
	other, given := begin(eli)
	s.done(eli, agent, other, given)
	shell, stays := terminal(mia, sent.ContextID), terminal(eli, other.ContextID)
	reads := s.watchSession(as("lee", "leads"), sent.ContextID)
	until(t, reads, "session", func(v1.Session) bool { return true })
	waits := make(chan error, 1)
	go func() {
		_, err := s.remoteAs(agent, mia).SendMessage(context.Background(), &a2a.SendMessageRequest{Message: saying("", "take your time")})
		waits <- err
	}()
	eventually(t, "the message waits", func() bool { return s.exposes("aviary_open_connections 4") })
	// Nothing ends on its own.
	time.Sleep(4 * i.lookAgain)

	member("leads", asRole("user"))
	ends(t, "of a session that lee reads no more", reads)
	writeTo(t, shell, 0, "still ")
	member("users", "")
	if got := read(t, shell); got.closed.Code != websocket.StatusPolicyViolation || got.closed.Reason != "you may no longer run commands in this session" {
		t.Errorf("mia's terminal closed with %+v", got.closed)
	}
	select {
	case err := <-waits:
		if err == nil {
			t.Error("mia's message was answered")
		}
	case <-time.After(patience):
		t.Error("mia's message still waits")
	}
	writeTo(t, stays, 0, "there")
	writeTo(t, stays, 255, "\x00")
	if got := read(t, stays); got.output != "there" {
		t.Errorf("eli's terminal sent %+v", got)
	}

	// The stream of a space ends as what it may tell changes, even if the change is not
	// told.
	storetest.Exec(t, i.database, "alter table members disable trigger members_changed")
	space := s.followSpace(eli, "default")
	member("editors", asRole("owner"))
	ends(t, "of a space with what it told before", space)

	// So does what a master key opened, once it is taken away.
	byKey := s.watchSession(masterKey, sent.ContextID)
	until(t, byKey, "session", func(v1.Session) bool { return true })
	if err := os.Remove(filepath.Join(i.masterKeys, "key")); err != nil {
		t.Fatal(err)
	}
	ends(t, "of a master key that is gone", byKey)
}
