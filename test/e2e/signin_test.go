package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"

	v1 "aviary/api/v1"
)

// issuer is the issuer of the Keycloak of make keycloak, which its tokens
// name.
const issuer = "http://keycloak.localhost:8081/realms/aviary"

// tokenOf returns a token that the Keycloak of make keycloak gives the user,
// whose password is the username.
func tokenOf(t *testing.T, user string) string {
	t.Helper()
	response, err := http.PostForm(keycloakURL+"/realms/aviary/protocol/openid-connect/token", url.Values{
		"grant_type": {"password"}, "client_id": {"aviary"}, "username": {user}, "password": {user},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var answer struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil || response.StatusCode != http.StatusOK || answer.AccessToken == "" {
		t.Fatalf("a token of %s from Keycloak: status %d, %v", user, response.StatusCode, err)
	}
	return answer.AccessToken
}

// meOf returns who the API takes the caller with the token for.
func meOf(t *testing.T, token string) v1.Me {
	t.Helper()
	var me v1.Me
	if status := requestAs(t, token, "GET", "/v1/me", "", &me); status != http.StatusOK {
		t.Fatalf("GET /v1/me: status %d", status)
	}
	return me
}

// TestSignIn runs the tests on the installation after `make keycloak`, where
// people sign in with the tokens of its Keycloak: alice administers the
// installation, and in the space default bob is an editor and carol a
// user. dave has no role there.
func TestSignIn(t *testing.T) {
	if !signingIn {
		t.Skip("no one signs in: make keycloak has people sign in")
	}
	if keycloakURL == "" {
		t.Fatal("AVIARY_E2E_KEYCLOAK must be set: run the tests with `make e2e`")
	}
	alice, bob, carol, dave := tokenOf(t, "alice"), tokenOf(t, "bob"), tokenOf(t, "carol"), tokenOf(t, "dave")

	// The master key goes on to call the API, but not from an app that was installed
	// before people signed in, whose server adds it for whoever opens the app.
	answers := func(through http.RoundTripper, header ...string) int {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, "GET", apiURL+"/v1/spaces", nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range header {
			request.Header.Set(name, "1")
		}
		response, err := through.RoundTrip(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	for what, status := range map[string][2]int{
		"no credential":        {answers(http.DefaultTransport), http.StatusUnauthorized},
		"the master key":       {answers(http.DefaultClient.Transport), http.StatusOK},
		"the app's master key": {answers(http.DefaultClient.Transport, "X-Aviary-App"), http.StatusUnauthorized},
	} {
		if status[0] != status[1] {
			t.Errorf("a request with %s: status %d, want %d", what, status[0], status[1])
		}
	}

	// A Member makes carol an owner of its space, and she makes dave a user by hand.
	name := unique("signed")
	declare(t, name)
	apply(t, name, "Member", "leads", map[string]any{"role": "Owner", "group": "team-a"})
	eventually(t, soon, "carol did not become an owner of the declared space", func() bool {
		return meOf(t, carol).Roles[name] == "owner"
	})
	for path, want := range map[string]int{"/users/Dave": http.StatusCreated, "/groups/team-a": http.StatusConflict} {
		if status := requestAs(t, carol, "PUT", "/v1/spaces/"+name+"/members"+path, `{"role": "user"}`, nil); status != want {
			t.Errorf("carol puts the member %s: status %d, want %d", path, status, want)
		}
	}
	// Whoever signs in first with the user name is the member.
	signedIn := meOf(t, dave).Principal
	var members v1.Members
	if status := requestAs(t, carol, "GET", "/v1/spaces/"+name+"/members", "", &members); status != http.StatusOK || len(members.Members) != 2 ||
		!members.Members[0].Declared || members.Members[1].User != "dave" || members.Members[1].Person == nil || *members.Members[1].Person != signedIn {
		t.Errorf("the members of the declared space: status %d, %+v, want carol's group and dave", status, members)
	}
	if status := requestAs(t, bob, "GET", "/v1/spaces/default/members", "", nil); status != http.StatusForbidden {
		t.Errorf("bob, an editor, lists the members of the space default: status %d, want 403", status)
	}
	for _, test := range []struct {
		user, token string
		admin       bool
		roles       map[string]string
	}{
		{"alice", alice, true, nil},
		{"bob", bob, false, map[string]string{"default": "editor"}},
		{"carol", carol, false, map[string]string{"default": "user", name: "owner"}},
		{"dave", dave, false, map[string]string{name: "user"}},
	} {
		if me := meOf(t, test.token); me.Kind != "person" || me.Issuer != issuer || me.User != test.user || !strings.HasPrefix(strings.ToLower(me.Name), test.user+" ") ||
			me.Admin != test.admin || !maps.Equal(me.Roles, test.roles) {
			t.Errorf("%s is %+v, want the user of that name, an administrator: %t, with the roles %v", test.user, me, test.admin, test.roles)
		}
	}

	// bob registers an agent in the space default, where carol may not.
	provider := createAs(t, bob, "default", "model-providers", "mock", v1.Provider{URL: mockURL, APIKey: secret(mockKey)})
	registered := func(prefix string, agent v1.Agent) string {
		t.Helper()
		agent.Sandbox, agent.Model = harnesses[0], "mock"
		return agentPath("default", createAs(t, bob, "default", "agents", prefix, agent))
	}
	agent := registered("signed-in", v1.Agent{Provider: provider})
	if status := requestAs(t, carol, "PUT", "/v1/spaces/default/model-providers/carols", `{"url": "`+mockURL+`"}`, nil); status != http.StatusForbidden {
		t.Errorf("carol registers a provider in the space default: status %d, want 403", status)
	}
	createAs(t, carol, name, "model-providers", "mock", v1.Provider{URL: mockURL})
	for _, path := range []string{"/v1" + agent, "/a2a" + agent + "/.well-known/agent-card.json"} {
		if status := requestAs(t, dave, "GET", path, "", nil); status != http.StatusNotFound {
			t.Errorf("dave gets %s: status %d, want 404", path, status)
		}
	}

	// An editor and an administrator can both follow carol's work.
	c := talkAs(t, carol, agent)
	said := "say " + unique("hers")
	hers := c.run(said)
	sessionsOf := func(token, agent, query string) []string {
		var listed v1.Sessions
		if status := requestAs(t, token, "GET", "/v1"+agent+"/sessions"+query, "", &listed); status != http.StatusOK {
			t.Fatalf("list the sessions of %s: status %d", agent, status)
		}
		var ids []string
		for _, session := range listed.Sessions {
			ids = append(ids, session.ID)
		}
		return ids
	}
	for _, test := range []struct {
		user, token, query string
		want               []string
	}{
		{"carol", carol, "", []string{c.session}}, {"bob", bob, "", []string{c.session}}, {"alice", alice, "", []string{c.session}},
		{"carol", carol, "?mine=true", []string{c.session}}, {"bob", bob, "?mine=true", nil},
	} {
		if listed := sessionsOf(test.token, agent, test.query); !slices.Equal(listed, test.want) {
			t.Errorf("the sessions that %s lists with %q = %v, want %v", test.user, test.query, listed, test.want)
		}
	}
	caller := meOf(t, carol)
	var read v1.Session
	if status := requestAs(t, bob, "GET", "/v1/sessions/"+c.session, "", &read); status != http.StatusOK || read.Owner != caller.Principal {
		t.Errorf("bob gets the session of carol: status %d, owner %+v, want carol", status, read.Owner)
	}
	if status := requestAs(t, bob, "DELETE", "/v1/sessions/"+c.session, "", nil); status != http.StatusForbidden {
		t.Errorf("bob ends the session of carol: status %d, want 403", status)
	}
	// To carol, there are no sessions but her own.
	b := talkAs(t, bob, agent)
	b.run("say hello")
	if listed := sessionsOf(carol, agent, ""); !slices.Equal(listed, []string{c.session}) {
		t.Errorf("carol lists the sessions %v, want hers alone", listed)
	}
	if status := requestAs(t, carol, "GET", "/v1/sessions/"+b.session, "", nil); status != http.StatusNotFound {
		t.Errorf("carol gets the session of bob: status %d, want 404", status)
	}
	if tasks, err := remoteAs(t, carol, agent).ListTasks(ctx, &a2a.ListTasksRequest{ContextID: b.session}); err != nil || tasks.TotalSize != 0 {
		t.Errorf("carol lists the tasks of bob's session: %+v, %v, want none", tasks, err)
	}
	administering := remoteAs(t, alice, agent)
	listed, err := administering.ListTasks(ctx, &a2a.ListTasksRequest{ContextID: c.session, IncludeArtifacts: true})
	if err != nil || len(listed.Tasks) != 1 {
		t.Fatalf("the administrator lists the tasks of carol's session: %v, %v", listed, err)
	}
	if read := turnOf(t, listed.Tasks[0]); !strings.Contains(read.said(), strings.TrimPrefix(said, "say ")) {
		t.Errorf("the administrator reads carol's turn as saying %q", read.said())
	}
	subject := caller.Subject
	following := followSession(t, alice, c.session)
	join := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("say hello"))
	join.ContextID = c.session
	if _, err := administering.SendMessage(ctx, &a2a.SendMessageRequest{Message: join}); !errors.Is(err, a2a.ErrUnauthorized) {
		t.Fatalf("alice sends in carol's session: %v, want permission denied", err)
	}

	// Only carol's two messages should appear, in order.
	reply := strings.Repeat("report ", 800) + unique("end")
	report, next := c.send("say "+reply), c.send("say "+unique("again"))
	first, again := c.end(report.ID), c.end(next.ID)
	if first.State != "completed" || again.State != "completed" || again.StartedAt == nil ||
		first.EndedAt == nil || !again.StartedAt.After(*first.EndedAt) {
		t.Fatalf("carol's turns did not complete in order: %+v, %+v", first, again)
	}
	for _, want := range []turn{first, again} {
		select {
		case event := <-following:
			if event.Task != want.ID || event.Seq != want.Seq || event.Sender != caller.Principal {
				t.Errorf("alice is told %+v, want carol's task %s", event, want.ID)
			}
		case <-time.After(soon):
			t.Fatalf("alice is not told of task %s", want.ID)
		}
	}
	task, err := administering.GetTask(ctx, &a2a.GetTaskRequest{ID: report.ID})
	if err != nil || len(task.History) < 2 || task.History[0].Parts[0].Text() != "say "+reply ||
		task.History[len(task.History)-1].Role != a2a.MessageRoleAgent {
		t.Fatalf("alice could not read carol's message and answer: %v", err)
	}
	checkLinkedReply(t, task, reply, alice, dave)

	// carol's agent calls another agent as carol: the session that it opens
	// is carol's.
	callee := registered("callee", v1.Agent{Provider: provider})
	if said := c.run(call + callee).said(); !strings.Contains(said, "status 200") || !strings.Contains(said, "pong") {
		t.Errorf("carol's agent calls another agent: said %q, want status 200 and the other agent's answer", said)
	}
	if listed := sessionsOf(carol, callee, "?mine=true"); len(listed) != 1 {
		t.Errorf("the sessions of the agent that carol's agent called, as carol lists hers = %v, want one", listed)
	}
	if listed := sessionsOf(bob, callee, "?mine=true"); len(listed) != 0 {
		t.Errorf("the sessions of the agent that carol's agent called, as bob lists his = %v, want none", listed)
	}

	// A provider and an MCP server of the user's token get the token of
	// the turn's sender.
	tokened := createAs(t, bob, "default", "model-providers", "tokened", v1.Provider{URL: mockURL, Auth: v1.AuthUserToken})
	web := createAs(t, bob, "default", "mcp-servers", "web", v1.McpServer{
		Transport: v1.TransportHTTP, URL: "http://" + mcpHost + "/mcp", Auth: v1.AuthUserToken,
	})
	helper := registered("helper", v1.Agent{Provider: tokened, McpServers: []string{web}})
	// Changing servers requires both ownership and space edit access.
	for _, test := range []struct{ user, token string }{{"carol", carol}, {"bob", bob}, {"alice", alice}} {
		if status := requestAs(t, test.token, "PUT", "/v1/sessions/"+c.session+"/mcp-servers/"+web, `{"enabled": true}`, nil); status != http.StatusForbidden {
			t.Errorf("%s turns a server on in carol's session: status %d, want 403", test.user, status)
		}
	}
	asked := talkAs(t, carol, helper)
	if whose := asked.run("whose"); !strings.Contains(whose.said(), "the token of "+subject) {
		t.Errorf("the model of the user's token said %q, want the token of carol, %s", whose.said(), subject)
	}
	if heard := asked.run("use " + web + ` headers {"names": ["authorization"]}`); !strings.Contains(heard.said(), "authorization: Bearer "+carol) {
		t.Errorf("the MCP server of the user's token was not sent carol's token: said %q", heard.said())
	}
	// A script with a personal token of hers goes on with her session, but her model
	// still gets the token of her sign-in.
	var personal v1.Token
	if status := requestAs(t, carol, "POST", "/v1/me/tokens", `{"name": "`+unique("script")+`", "role": "user"}`, &personal); status != http.StatusCreated {
		t.Fatalf("carol makes a personal token: status %d", status)
	}
	script := talkAs(t, personal.Secret, helper)
	script.session = asked.session
	if whose := script.run("whose"); !strings.Contains(whose.said(), "the token of "+subject) {
		t.Errorf("the model of the user's token said %q to carol's script, want the token of carol, %s", whose.said(), subject)
	}
	administrator := meOf(t, alice).Subject
	own := talkAs(t, alice, helper).run("whose")
	if !strings.Contains(own.said(), "the token of "+administrator) {
		t.Errorf("alice's model did not receive her token: %q", own.said())
	}

	// The egress gateway's log names the sender of each turn as the user of
	// its requests.
	for _, test := range []struct{ turn, user string }{{hers.ID, subject}, {own.ID, administrator}} {
		eventually(t, soon, "the egress log has no request of the turn "+test.turn, func() bool {
			for _, line := range egressLog(t) {
				if line["turn"] == test.turn && line["authority"] == mockHost {
					if line["user"] != test.user || line["issuer"] != issuer {
						t.Fatalf("the log of a request of the turn %s = %v, want the user %s of %s", test.turn, line, test.user, issuer)
					}
					return true
				}
			}
			return false
		})
	}

	// A key calls as itself, and only the agents that it may use, also from their
	// sandboxes. What takes users' tokens does not get it, and the log names it.
	var key v1.Key
	pipeline := unique("pipeline")
	narrowed := `{"role": "user", "agents": ["` + path.Base(agent) + `", "` + path.Base(helper) + `"]}`
	if status := requestAs(t, alice, "PUT", "/v1/spaces/default/keys/"+pipeline, narrowed, &key); status != http.StatusCreated {
		t.Fatalf("make a key: status %d", status)
	}
	k := talkAs(t, key.Secret, agent)
	calling := k.run(call + callee)
	if said := calling.said(); !strings.Contains(said, "status 404") || strings.Contains(said, "pong") {
		t.Errorf("the agent of a key calls one that the key may not use: said %q, want status 404", said)
	}
	eventually(t, soon, "the egress log has no request of the key's turn", func() bool {
		for _, line := range egressLog(t) {
			if line["turn"] == calling.ID && line["authority"] == mockHost {
				if line["credential"] != pipeline || line["user"] != nil {
					t.Fatalf("the log of a request of a key's turn = %v, want the key %s", line, pipeline)
				}
				return true
			}
		}
		return false
	})
	refused := talkAs(t, key.Secret, helper)
	if ended := refused.end(refused.send("whose").ID); ended.State != "failed" || !strings.Contains(fmt.Sprint(ended.Failure), "a key is not passed on") {
		t.Errorf("a turn of a key whose model takes users' tokens: %s, %+v, want it refused", ended.State, ended.Failure)
	}
	if status := requestAs(t, alice, "DELETE", "/v1/spaces/default/keys/"+pipeline, "", nil); status != http.StatusNoContent {
		t.Errorf("revoke the key: status %d", status)
	}
	eventually(t, soon, "the session of the revoked key did not end", func() bool {
		return sessionOf(t, k.session).EndReason == "key_revoked"
	})
	if status := requestAs(t, key.Secret, "GET", "/v1/me", "", nil); status != http.StatusUnauthorized {
		t.Errorf("a request with a revoked key: status %d, want 401", status)
	}

	// Sessions from before sign-in are the administrator's with the master key, and
	// read-only for whoever signs in.
	var agents v1.Agents
	if status := requestAs(t, alice, "GET", "/v1/spaces/default/agents", "", &agents); status != http.StatusOK {
		t.Fatalf("the administrator lists the agents: status %d", status)
	}
	before := ""
	for _, listed := range agents.Agents {
		agent := agentPath("default", listed.Name)
		if sessions := sessionsOf(alice, agent, ""); strings.HasPrefix(listed.Name, "e2e-") && len(sessions) > 0 {
			before = agent
			if mine := sessionsOf(carol, agent, "?mine=true"); len(mine) != 0 {
				t.Errorf("carol lists sessions from before sign-in as hers: %v", mine)
			}
			var read v1.Session
			if status := requestAs(t, bob, "GET", "/v1/sessions/"+sessions[0], "", &read); status != http.StatusOK || read.Owner.Kind != v1.KindAdmin {
				t.Errorf("bob gets a session from before sign-in: status %d, owner %+v, want the administrator", status, read.Owner)
			}
			if status := requestAs(t, "", "PUT", "/v1/sessions/"+sessions[0], `{"title": "from before"}`, nil); status != http.StatusOK {
				t.Errorf("title a session from before sign-in with the master key: status %d, want 200", status)
			}
			for token, want := range map[string]int{carol: http.StatusNotFound, bob: http.StatusForbidden, alice: http.StatusForbidden} {
				if status := requestAs(t, token, "PUT", "/v1/sessions/"+sessions[0], `{"title": "mine"}`, nil); status != want {
					t.Errorf("title a session from before sign-in: status %d, want %d", status, want)
				}
			}
			break
		}
	}
	if before == "" {
		t.Error("no agent has a session from before callers signed in: the tests without sign-in run first")
	}
}

// The link advertised to an A2A client must work outside the cluster and
// require the same access as the task.
func checkLinkedReply(t *testing.T, task *a2a.Task, want, member, outsider string) {
	t.Helper()
	for _, artifact := range task.Artifacts {
		for _, part := range artifact.Parts {
			link, ok := part.Content.(a2a.URL)
			if !ok || part.MediaType != "text/plain" {
				continue
			}
			path, ok := strings.CutPrefix(string(link), apiURL+"/")
			if !ok {
				t.Fatalf("the reply link points outside the API: %s", link)
			}
			status, body := exchange(t, member, "GET", "/"+path, "")
			if status != http.StatusOK || string(body) != want {
				t.Errorf("linked reply: status %d, got %d bytes, want %d", status, len(body), len(want))
			}
			if status := requestAs(t, outsider, "GET", "/"+path, "", nil); status != http.StatusNotFound {
				t.Errorf("a caller outside the space got status %d for the reply, want 404", status)
			}
			return
		}
	}
	t.Fatal("the task has no link to the full answer")
}
