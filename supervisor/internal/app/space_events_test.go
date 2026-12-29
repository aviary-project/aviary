package app

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store"
)

// spaceEvent is an event of a space's stream, as a client reads it.
type spaceEvent struct {
	name string
	data json.RawMessage
}

// followSpace follows the events of the named space with the token. The
// stream ends with the test.
func (s *supervisor) followSpace(token, space string) <-chan spaceEvent {
	s.t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	s.t.Cleanup(stop)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.api+"/v1/spaces/"+space+"/events", nil)
	if err != nil {
		s.t.Fatal(err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := httpClient.Do(request)
	if err != nil {
		s.t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
		response.Body.Close()
		s.t.Fatalf("follow the events of space %s: status %d, %s", space, response.StatusCode, response.Header.Get("Content-Type"))
	}
	told := make(chan spaceEvent)
	go func() {
		defer close(told)
		defer response.Body.Close()
		lines := bufio.NewScanner(response.Body)
		lines.Buffer(nil, 1<<20)
		var event spaceEvent
		for lines.Scan() {
			switch line := lines.Text(); {
			case strings.HasPrefix(line, "event: "):
				event.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				event.data = json.RawMessage(strings.TrimPrefix(line, "data: "))
			case line == "" && event.name != "":
				select {
				case told <- event:
				case <-ctx.Done():
					return
				}
				event = spaceEvent{}
			}
		}
	}()
	return told
}

// spaceTold returns the data of the first event of the name that holds, of
// a space's stream, skipping the other events.
func spaceTold[T any](t *testing.T, told <-chan spaceEvent, name string, holds func(T) bool) T {
	t.Helper()
	deadline := time.After(patience)
	for {
		select {
		case event, open := <-told:
			if !open {
				t.Fatalf("the space's stream ended before a %s event", name)
			}
			var data T
			if event.name == name && json.Unmarshal(event.data, &data) == nil && holds(data) {
				return data
			}
		case <-deadline:
			t.Fatalf("the space's stream did not tell the %s event wanted", name)
		}
	}
}

// spaceToldAll waits until the events of a space's stream hold each of the
// tests, in any order.
func spaceToldAll(t *testing.T, told <-chan spaceEvent, tests ...func(spaceEvent) bool) {
	t.Helper()
	deadline := time.After(patience)
	for len(tests) > 0 {
		select {
		case event, open := <-told:
			if !open {
				t.Fatal("the space's stream ended")
			}
			tests = slices.DeleteFunc(tests, func(test func(spaceEvent) bool) bool { return test(event) })
		case <-deadline:
			t.Fatalf("the space's stream did not tell %d of the events wanted", len(tests))
		}
	}
}

// A space's events tell its agents, sandboxes, providers and MCP servers, and
// the sessions of its agents, each as it is now whenever it changes, and what
// of them is deleted.
func TestSpaceEvents(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	told := s.followSpace("", "default")
	s.create("model-providers", `{"name": "models", "url": "https://models.example.com/v1"}`)
	spaceTold(t, told, "model_provider", func(p v1.Provider) bool { return p.Space == "default" && p.Name == "models" })
	s.create("secret-stores", `{"name": "vault", "vault": {"address": "https://vault.example.com", "path": "team", "token": {"value": "a-token"}}}`)
	spaceTold(t, told, "space", func(space v1.Space) bool { return space.Name == "default" })
	s.create("mcp-servers", `{"name": "web", "transport": "stdio", "command": "uvx"}`)
	spaceTold(t, told, "mcp_server", func(m v1.McpServer) bool { return m.Name == "web" })
	// A built-in sandbox is there again once the space's own one of its name is gone.
	mine := s.create("sandboxes", sandboxOf(codexImage, "2", "4Gi", `"name": "opencode"`))
	spaceTold(t, told, "sandbox", func(of v1.Sandbox) bool { return of.Name == "opencode" && of.Image == codexImage && !of.Builtin })
	s.request("DELETE", "/v1"+mine, "", nil)
	spaceTold(t, told, "sandbox", func(of v1.Sandbox) bool { return of.Name == "opencode" && of.Image == opencodeImage && of.Builtin })
	s.create("sandboxes", sandboxOf(opencodeImage, "1", "1Gi", `"name": "small"`))
	spaceTold(t, told, "sandbox", func(of v1.Sandbox) bool { return of.Name == "small" })
	agent := s.create("agents", `{"name": "an-agent", "sandbox": "opencode", "model": "a-model", "provider": "models"}`)
	spaceTold(t, told, "agent", func(a v1.Agent) bool { return a.Name == "an-agent" && a.DisplayName == "" })
	if status := s.request("PUT", "/v1"+agent, `{"display_name": "An agent", "sandbox": "opencode", "model": "a-model", "provider": "models", "mcp_servers": ["web"]}`, nil); status != http.StatusOK {
		t.Fatalf("PUT of the agent: status %d", status)
	}
	spaceTold(t, told, "agent", func(a v1.Agent) bool {
		return a.Name == "an-agent" && a.DisplayName == "An agent" && len(a.McpServers) == 1
	})

	remote := s.remote(agent, a2a.TransportProtocolHTTPJSON)
	sent := tell(t, remote, saying("", "hello"))
	spaceTold(t, told, "session", func(session v1.Session) bool { return session.ID == sent.ContextID && session.Agent == "an-agent" })
	given := s.service.TurnWith(t, string(sent.ID))
	given.Tell("started", started)
	given.Tell("finished", finished)
	spaceTold(t, told, "session", func(session v1.Session) bool {
		return session.ID == sent.ContextID && session.LastTurn != nil && session.LastTurn.State == "completed"
	})

	s.request("DELETE", "/v1/spaces/default/mcp-servers/web", "", nil)
	spaceTold(t, told, "deleted", func(gone v1.Deleted) bool { return gone == v1.Deleted{Kind: "mcp_server", Name: "web"} })
	s.request("DELETE", "/v1/spaces/default/sandboxes/small", "", nil)
	spaceTold(t, told, "deleted", func(gone v1.Deleted) bool { return gone == v1.Deleted{Kind: "sandbox", Name: "small"} })
	if status := s.request("DELETE", "/v1"+agent, "", nil); status != http.StatusNoContent {
		t.Fatalf("DELETE of the agent: status %d", status)
	}
	// The agent and its sessions end together.
	spaceToldAll(t, told, func(event spaceEvent) bool {
		var gone v1.Deleted
		return event.name == "deleted" && json.Unmarshal(event.data, &gone) == nil && gone == v1.Deleted{Kind: "agent", Name: "an-agent"}
	}, func(event spaceEvent) bool {
		var session v1.Session
		return event.name == "session" && json.Unmarshal(event.data, &session) == nil && session.ID == sent.ContextID && session.EndedAt != nil
	})
	s.request("DELETE", "/v1/spaces/default/model-providers/models", "", nil)
	spaceTold(t, told, "deleted", func(gone v1.Deleted) bool { return gone == v1.Deleted{Kind: "model_provider", Name: "models"} })
}

// A space's events tell each caller of what the space holds and of the sessions of its
// agents as far as they see that: TestSpaceEventsByReading has the sessions.
func TestSpaceEventsByRole(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.allow("default", store.RoleEditor, "team-a-leads")
	i.allow("default", store.RoleUser, "team-a")
	s := i.supervisor()
	lead := issuer.TokenWith(t, map[string]any{"sub": "lee", "groups": []string{"team-a-leads"}})
	member := issuer.TokenWith(t, map[string]any{"sub": "mia", "groups": []string{"team-a"}})
	stranger := issuer.TokenWith(t, map[string]any{"sub": "sam"})
	if status, _ := s.requestAs(stranger, "GET", "/v1/spaces/default/events", "", nil); status != http.StatusNotFound {
		t.Errorf("a stranger follows the space: status %d, want 404", status)
	}
	leads, members := s.followSpace(lead, "default"), s.followSpace(member, "default")

	s.createAs(lead, "model-providers", `{"name": "models", "url": "https://models.example.com/v1"}`)
	agent := s.createAs(lead, "agents", `{"name": "an-agent", "sandbox": "opencode", "model": "a-model", "provider": "models"}`)
	// Changes of a moment are told in any order.
	anAgent := func(event spaceEvent) bool {
		return event.name == "agent" && strings.Contains(string(event.data), `"an-agent"`)
	}
	spaceToldAll(t, leads, anAgent, func(event spaceEvent) bool {
		return event.name == "model_provider" && strings.Contains(string(event.data), `"models"`)
	})
	spaceToldAll(t, members, anAgent)
	sent := tell(t, s.remoteAs(agent, member), saying("", "hello"))
	spaceTold(t, members, "session", func(session v1.Session) bool { return session.ID == sent.ContextID })
	mia := s.whoIs(member)
	spaceTold(t, leads, "session", func(session v1.Session) bool { return session.ID == sent.ContextID && session.Owner == mia })
}

// A space's events tell a caller its role as the space's members change, and end then:
// whoever still has one reads anew.
func TestSpaceEventsFollowTheRoles(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	s := i.supervisor()
	admin, of := groupTokens(t, issuer)
	const people = "/v1/spaces/default/members/groups/people"
	give := func(role string) {
		t.Helper()
		if status, _ := s.requestAs(admin, "PUT", people, asRole(role), nil); status != http.StatusCreated && status != http.StatusOK {
			t.Fatalf("make the people %s: status %d", role, status)
		}
	}
	give("user")
	for _, role := range []string{"editor", "user"} {
		told := s.followSpace(of("people"), "default")
		give(role)
		spaceTold(t, told, "space", func(space v1.Space) bool { return space.Name == "default" && space.Role == role })
		ends(t, "of another role", told)
	}
	// What someone else gets changes nothing.
	told := s.followSpace(of("people"), "default")
	if status, _ := s.requestAs(admin, "PUT", "/v1/spaces/default/members/groups/others", asRole("editor"), nil); status != http.StatusCreated {
		t.Fatalf("add others: status %d", status)
	}
	spaceTold(t, told, "space", func(space v1.Space) bool { return space.Role == "user" })
	if status, _ := s.requestAs(admin, "DELETE", people, "", nil); status != http.StatusNoContent {
		t.Fatalf("remove the people: status %d", status)
	}
	ends(t, "of a caller without a role", told)
}

// A space's events tell the space as its declaration changes, and that it
// is gone when it is deleted, after which they end.
func TestSpaceEventsFollowTheDeclaration(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	i.make("team-a")
	s := i.supervisor()
	told := s.followSpace("", "team-a")
	declare(t, client, "team-a")
	spaceTold(t, told, "space", func(space v1.Space) bool { return space.Name == "team-a" && space.Declared })
	undeclare(t, client, "team-a")
	spaceTold(t, told, "deleted", func(gone v1.Deleted) bool { return gone.Kind == "space" })
	for event := range told {
		t.Errorf("an event after the space is deleted: %+v", event)
	}
}
