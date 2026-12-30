package app

import (
	"net/http"
	"slices"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store/storetest"
)

// editable returns the kinds of what the space holds that can be changed by hand.
func (s *supervisor) editable(space string) []string {
	s.t.Helper()
	var listed v1.Spaces
	s.request("GET", "/v1/spaces", "", &listed)
	for _, each := range listed.Spaces {
		if each.Name == space {
			return each.Editable
		}
	}
	return nil
}

// all are all of the kinds, as the API lists them.
var all = []string{"members", "secret_stores", "model_providers", "mcp_servers", "sandboxes", "agents", "keys"}

// A Space says which kinds of what its space holds can also be changed by hand. The
// others are changed only by resources: also nothing that a request gives is
// checked, but what is there is, and no session gets another size than its agent's
// sandbox. What was made by hand before stays, and the Space names what a resource could
// declare of it.
func TestOnlyResourcesChangeSomeKinds(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declare(t, client, "team-a")
	eventually(t, "team-a is ready", func() bool { return atespaceOf(t, client, "team-a") != "" })
	if got := s.editable("team-a"); !slices.Equal(got, all) {
		t.Errorf("a Space that says nothing has %v changed by hand, want all", got)
	}
	agent := s.agent(`"space": "team-a"`)
	remote := s.remote(agent, a2a.TransportProtocolHTTPJSON)
	sent := tell(t, remote, saying("", "hello"))
	turn := s.service.TurnWith(t, string(sent.ID))
	turn.Tell("started", started)
	turn.Tell("finished", finished)
	eventually(t, "the turn ends", func() bool { return task(t, remote, sent.ID).Status.State == a2a.TaskStateCompleted })
	sandbox := "/v1/sessions/" + sent.ContextID + "/sandbox"
	var bot v1.Key
	for _, name := range []string{"ci", "bot"} {
		if status := s.request("PUT", "/v1/spaces/team-a/keys/"+name, `{"role": "user"}`, &bot); status != http.StatusCreated {
			t.Fatalf("make the key %s: status %d", name, status)
		}
	}
	const in, models = "/v1/spaces/team-a/", `{"url": "https://models.example.com/v1"}`

	declare(t, client, "team-a", map[string]any{"editable": []any{"Agent", "Member"}})
	eventually(t, "the Space has two kinds changed by hand", func() bool { return slices.Equal(s.editable("team-a"), []string{"members", "agents"}) })
	for _, test := range []struct{ method, path, body string }{
		{"PUT", in + "model-providers/others", models},
		{"PUT", in + "model-providers/models", models},
		{"DELETE", in + "model-providers/models", ""},
		{"POST", in + "model-providers/check", models},
		{"PUT", in + "mcp-servers/web", `{"transport": "stdio", "command": "uvx"}`},
		{"PUT", in + "sandboxes/more", sandboxOf(opencodeImage, "2", "4Gi")},
		{"PUT", sandbox, `{"resources": {"limits": {"memory": "6Gi"}}}`},
		{"POST", in + "mcp-servers/check", `{"transport": "http", "url": "https://tools.example.com/mcp"}`},
		{"PUT", in + "secret-stores/vault", `{"vault": {"address": "https://vault.example.com", "path": "a", "token": {"value": "a"}}}`},
		{"PUT", in + "keys/more", `{"role": "user"}`},
		{"PUT", in + "keys/bot", `{"role": "editor"}`},
		{"POST", in + "keys/bot/rotate", `{}`},
	} {
		if code := s.refused(http.StatusConflict, test.method, test.path, test.body); code != "declared" {
			t.Errorf("%s %s: %s, want declared", test.method, test.path, code)
		}
	}
	for _, test := range []struct{ method, path, body string }{
		{"PUT", "/v1" + agent, `{"sandbox": "opencode", "provider": "models", "model": "another"}`},
		{"PUT", in + "members/groups/leads", asRole("editor")},
		{"POST", in + "model-providers/models/check", ""},
		{"POST", sandbox + "/restart", ""},
		// No resource declares a key, and one can always be revoked.
		{"DELETE", in + "keys/ci", ""},
	} {
		if status := s.request(test.method, test.path, test.body, nil); status != http.StatusOK && status != http.StatusCreated && status != http.StatusNoContent {
			t.Errorf("%s %s: status %d, want it done", test.method, test.path, status)
		}
	}
	eventually(t, "the Space names what was made by hand", func() bool {
		status, message := condition(t, client, "team-a", "ContentReady")
		return status == "False" && message == "no resource declares: ModelProvider models"
	})
	apply(t, client, spaces.ModelProviders, "team-a", "models", map[string]any{"url": "https://models.example.com/v1"})
	eventually(t, "a resource has taken it over", func() bool { status, _ := condition(t, client, "team-a", "ContentReady"); return status == "True" })
	if status, _ := s.requestAs(bot.Secret, "GET", "/v1/me", "", nil); status != http.StatusOK {
		t.Errorf("call with a key that is locked: status %d, want 200", status)
	}

	declare(t, client, "team-a", map[string]any{"editable": []any{}})
	eventually(t, "nothing is changed by hand", func() bool { got := s.editable("team-a"); return got != nil && len(got) == 0 })
	if code := s.refused(http.StatusConflict, "DELETE", "/v1"+agent, ""); code != "declared" {
		t.Errorf("delete an agent that was made by hand: %s, want declared", code)
	}
	declare(t, client, "team-a")
	eventually(t, "all is again", func() bool { return slices.Equal(s.editable("team-a"), all) })
	if status := s.request("DELETE", "/v1"+agent, "", nil); status != http.StatusNoContent {
		t.Errorf("delete the agent then: status %d, want 204", status)
	}
}

// Where spaces are only declared, nothing is changed by hand in one that nothing
// declares, as in a new cluster with the database of another.
func TestASpaceThatNothingDeclaresWhereAllAre(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.making.editable = false
	storetest.Space(t, i.store, "team-a")
	s := i.supervisor()
	if got := s.editable("team-a"); got == nil || len(got) != 0 {
		t.Errorf("%v can be changed by hand, want nothing", got)
	}
	if code := s.refused(http.StatusConflict, "PUT", "/v1/spaces/team-a/model-providers/models", `{"url": "https://models.example.com/v1"}`); code != "declared" {
		t.Errorf("register a provider by hand: %s, want declared", code)
	}
}
