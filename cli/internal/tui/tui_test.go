package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
)

// api is a fake of the API: it answers each request with the response that
// it has for the request's method and path, and records what it was sent.
type api struct {
	mu        sync.Mutex
	responses map[string]any
	// sent has the last body of each route, and matched its last If-Match.
	sent, matched map[string]string
}

// refusal is a response that refuses a request.
type refusal struct {
	status int
	v1.Error
}

// sse is a response of server-sent events, which ends after them.
type sse string

func serve(t *testing.T, responses map[string]any) (*api, *client.Client) {
	t.Helper()
	fake := &api{responses: responses, sent: map[string]string{}, matched: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	return fake, client.New(server.URL, server.Client())
}

func (f *api) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	route := r.Method + " " + r.URL.Path
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
		f.sent[route], f.matched[route] = string(body), r.Header.Get("If-Match")
	}
	response, found := f.responses[route]
	if !found && r.URL.RawQuery != "" {
		response, found = f.responses[route+"?"+r.URL.RawQuery]
	}
	w.Header().Set("Content-Type", "application/json")
	switch response := response.(type) {
	case func(body string) any:
		_ = json.NewEncoder(w).Encode(response(string(body)))
		return
	case sse:
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(response))
		return
	case refusal:
		w.WriteHeader(response.status)
		_ = json.NewEncoder(w).Encode(response.Error)
		return
	case nil:
		if !found {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(v1.Error{Code: "not_found", Message: "no " + route})
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	_ = json.NewEncoder(w).Encode(response)
}

// set replaces the response to a request.
func (f *api) set(route string, response any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.responses[route] = response
}

// body returns what the last request to the route sent.
func (f *api) body(route string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sent[route]
}

// version returns the version for which the last request to the route was.
func (f *api) version(route string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.matched[route]
}

// called reports whether a request was sent to the route.
func (f *api) called(route string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, sent := f.sent[route]
	return sent
}

// open returns the UI over the API, as Run starts it, once it has loaded,
// which talks to the agent if it is given one.
func open(t *testing.T, api *client.Client, space string, agent ...Remote) *app {
	t.Helper()
	config := Config{API: api, Space: space}
	if len(agent) > 0 {
		config.Talk = func(context.Context, string, string) (Remote, error) { return agent[0], nil }
	}
	e := &env{ctx: context.Background(), api: api, config: config}
	first := []screen{newHome(e)}
	if space != "" {
		first = append(first, newSpaceNamed(e, space))
	}
	a := newApp(e, first...)
	settle(t, a, a.Init())
	_, cmd := a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	settle(t, a, cmd)
	return a
}

// press sends the keys to the UI, and settles what they start.
func press(t *testing.T, a *app, keys ...string) {
	t.Helper()
	for _, k := range keys {
		_, cmd := a.Update(pressOf(k))
		settle(t, a, cmd)
	}
}

// pressOf returns the key press of a key's name, such as "enter" or "a".
func pressOf(name string) tea.KeyPressMsg {
	codes := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "up": tea.KeyUp, "down": tea.KeyDown, "tab": tea.KeyTab, "backspace": tea.KeyBackspace, "space": tea.KeySpace, "pgdown": tea.KeyPgDown}
	if code, found := codes[name]; found {
		return tea.KeyPressMsg{Code: code}
	}
	if strings.HasPrefix(name, "ctrl+") {
		return tea.KeyPressMsg{Code: rune(name[len("ctrl+")]), Mod: tea.ModCtrl}
	}
	if name == "shift+enter" {
		return tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift}
	}
	r := []rune(name)[0]
	return tea.KeyPressMsg{Code: r, Text: name}
}

// typing types the text into the UI, a key at a time.
func typing(t *testing.T, a *app, text string) {
	t.Helper()
	for _, r := range text {
		_, cmd := a.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		settle(t, a, cmd)
	}
}

// settle runs the command and what follows from it, as the program would,
// until nothing is left. It does not run commands that wait for time, and leaves
// those that wait for an event once none has come for a while. All others end.
func settle(t *testing.T, a *app, cmd tea.Cmd) {
	t.Helper()
	queue := []tea.Cmd{cmd}
	var seen []string
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 1000 {
			t.Fatalf("the UI does not settle: %v", seen[len(seen)-10:])
		}
		next := queue[0]
		queue = queue[1:]
		if next == nil {
			continue
		}
		// A command that waits, such as a cursor's blink, is left out.
		name := runtime.FuncForPC(reflect.ValueOf(next).Pointer()).Name()
		if strings.Contains(name, "Tick") || strings.Contains(strings.ToLower(name), "blink") {
			continue
		}
		follows := strings.Contains(name, "(*chatScreen).pull") || strings.Contains(name, "(*checks).wait")
		limit := time.Minute
		if follows {
			limit = 500 * time.Millisecond
		}
		done := make(chan tea.Msg, 1)
		go func() { done <- next() }()
		var got tea.Msg
		select {
		case got = <-done:
		case <-time.After(limit):
			if !follows {
				t.Fatalf("after %s, the command %s did not end", limit, name)
			}
			continue
		}
		seen = append(seen, fmt.Sprintf("%T", got))
		// tea.Sequence's message runs its commands in order.
		if v := reflect.ValueOf(got); v.Kind() == reflect.Slice && v.Type().Elem() == reflect.TypeFor[tea.Cmd]() {
			var cmds []tea.Cmd
			for i := range v.Len() {
				cmds = append(cmds, v.Index(i).Interface().(tea.Cmd))
			}
			queue = append(cmds, queue...)
			continue
		}
		switch msg := got.(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case tea.QuitMsg:
			return
		default:
			_, more := a.Update(msg)
			queue = append(queue, more)
		}
	}
}

// screenOf returns what the UI shows, without its styles.
func screenOf(a *app) string {
	return ansi.Strip(a.View().Content)
}

// shows fails the test unless the UI shows each of the texts.
func shows(t *testing.T, a *app, texts ...string) {
	t.Helper()
	shown := screenOf(a)
	for _, text := range texts {
		if !strings.Contains(shown, text) {
			t.Errorf("the screen does not show %q:\n%s", text, shown)
			return
		}
	}
}

var (
	team  = v1.Space{Name: "team-a", Role: "editor", Editable: []string{"members", "secret_stores", "model_providers", "mcp_servers", "sandboxes", "agents"}}
	vault = v1.SecretStore{Name: "vault", Vault: v1.VaultSecret{
		Address: "https://vault.example.com", Mount: "secret", Path: "team-a/aviary", Token: &v1.Credential{Secret: &v1.Secret{Stored: true}},
	}}
	models = v1.Provider{Space: "team-a", Name: "models", URL: "https://models.example.com/v1",
		APIKey:  &v1.Credential{StoreRef: &v1.KeyRef{Name: "vault", Key: "openai"}},
		Headers: []v1.Header{{Name: "x-team", Credential: v1.Credential{Value: "a"}}}, UpdatedAt: time.UnixMicro(1733480000123456)}
	codex    = v1.Sandbox{Space: "team-a", Name: "codex", Builtin: true, Image: "registry.example.com/codex@sha256:0123", Resources: limits("2", "2Gi")}
	opencode = v1.Sandbox{Space: "team-a", Name: "opencode", Builtin: true, Image: "registry.example.com/opencode@sha256:4567", Resources: limits("1", "3Gi")}
	large    = v1.Sandbox{Space: "team-a", Name: "codex-large", Image: codex.Image, Resources: limits("4", "8Gi"), UpdatedAt: time.UnixMicro(1733480000123456)}
	docs     = v1.McpServer{Space: "team-a", Name: "docs", Transport: v1.TransportHTTP, URL: "https://docs.example.com/mcp",
		Headers: []v1.Header{{Name: "authorization", Credential: v1.Credential{Secret: &v1.Secret{Stored: true}}}}}
	reviewer = v1.Agent{Space: "team-a", Name: "reviewer", Sandbox: "opencode", Provider: "models", Model: "big",
		McpServers: []string{"docs"}, A2UI: true, Instructions: "Review the change.\nBe brief.",
		Examples: []string{"Review the open pull request"}, Look: "kingfisher"}
)

// ada is the caller of the installation, as the owner of a session names it.
var ada = v1.Principal{ID: "ada", Kind: v1.KindPerson, Name: "ada"}

func limits(cpu, memory string) v1.SandboxResources {
	return v1.SandboxResources{Limits: v1.SandboxLimits{CPU: cpu, Memory: memory}}
}

// installation returns the responses of an installation with the space
// team-a, as an editor of it sees them.
func installation() map[string]any {
	return map[string]any{
		"GET /v1/me":                          v1.Me{Principal: ada, Issuer: "https://idp.example.com", Subject: "ada", Roles: map[string]string{"team-a": "editor"}},
		"GET /v1/spaces":                      v1.Spaces{Spaces: []v1.Space{{Name: "default", Role: "user"}, team}},
		"GET /v1/spaces/team-a/secret-stores": v1.SecretStores{SecretStores: []v1.SecretStore{vault}},
		"POST /v1/spaces/team-a/secret-stores/vault/check":                     v1.SecretStoreCheck{Reached: true, Keys: []v1.SecretKey{{Key: "openai", Present: true}}},
		"GET /v1/spaces/team-a/sessions/stats":                                 v1.SessionStats{Agents: []v1.AgentSessionCounts{{Agent: "reviewer", SessionCounts: v1.SessionCounts{Open: 3}}}},
		"GET /v1/spaces/default/sessions/stats":                                v1.SessionStats{},
		"GET /v1/spaces/team-a/agents":                                         v1.Agents{Agents: []v1.Agent{reviewer}},
		"GET /v1/spaces/team-a/model-providers":                                v1.Providers{Providers: []v1.Provider{models}},
		"POST /v1/spaces/team-a/model-providers/models/check":                  v1.Check{Reached: true, Status: 200, Models: []string{"big", "small"}},
		"POST /v1/spaces/team-a/mcp-servers/docs/check":                        v1.Check{Reached: true, Status: 200, Tools: []string{"search"}},
		"POST /v1/spaces/team-a/model-providers/check":                         v1.Check{Reached: true, Status: 200, Models: []string{"big", "small"}},
		"POST /v1/spaces/team-a/mcp-servers/check":                             v1.Check{Reached: true, Status: 200, Tools: []string{"search"}},
		"GET /v1/spaces/team-a/mcp-servers":                                    v1.McpServers{McpServers: []v1.McpServer{docs}},
		"GET /v1/spaces/default/agents":                                        v1.Agents{},
		"GET /v1/spaces/team-a/sandboxes":                                      v1.Sandboxes{Sandboxes: []v1.Sandbox{codex, large, opencode}},
		"GET /v1/spaces/team-a/agents/reviewer/sessions?limit=50&order=active": v1.Sessions{},
		"GET /a2a/spaces/team-a/agents/reviewer/.well-known/agent-card.json": map[string]any{
			"supportedInterfaces": []map[string]string{{"url": "https://aviary.example.com/a2a/spaces/team-a/agents/reviewer"}},
		},
	}
}

// The first screen tells who calls the API and lists the spaces that they
// see. A space shows what it holds, and opens a view of each.
func TestGoingThroughASpace(t *testing.T) {
	_, api := serve(t, installation())
	a := open(t, api, "")
	shows(t, a, "█████╗", "Signed in as ada", "default", "user", "team-a", "editor")

	press(t, a, "down", "enter")
	shows(t, a, "team-a", "your role: editor", "Agents", "1", "reviewer", "Model providers", "models",
		"MCP servers", "docs", pad("Secret stores", 18)+pad("1", 5)+"vault")

	press(t, a, "p")
	shows(t, a, "Model providers", "models", "https://models.example.com/v1", "key openai of the secret store vault", "x-team: a")
	press(t, a, "esc", "m")
	shows(t, a, "docs", "http", "https://docs.example.com/mcp")
	press(t, a, "esc", "a")
	shows(t, a, "reviewer", "opencode", "big", "models", "Review the change.", "Be brief.",
		"A2A address", "https://aviary.example.com/a2a/spaces/team-a/agents/reviewer")
	press(t, a, "esc", "b")
	shows(t, a, "Sandboxes", "codex", "built-in", "codex-large", "8Gi", "opencode")
	press(t, a, "esc", "s")
	shows(t, a, "Vault or OpenBao", "https://vault.example.com", "team-a/aviary", "✓ Reached the store", "✓ "+pad("openai", 20)+"key of the provider models")
}

// An agent's A2A address is the one that its card names. A client that
// forwarded a port reaches the API at an address that no one else reaches:
// its card names that, and the address is the API's path alone.
func TestAgentAddressThroughAForwardedPort(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("GET /a2a/spaces/team-a/agents/reviewer/.well-known/agent-card.json", map[string]any{
		"supportedInterfaces": []map[string]string{{"url": api.Address() + "/a2a/spaces/team-a/agents/reviewer"}},
	})
	api.Forwarded = true
	a := open(t, api, "team-a")
	press(t, a, "a")
	shows(t, a, "A2A address", "/a2a/spaces/team-a/agents/reviewer")
	if strings.Contains(screenOf(a), api.Address()) {
		t.Errorf("the screen names the forwarded address %s:\n%s", api.Address(), screenOf(a))
	}
}

// --space opens the space at once, and a space that the caller does not see
// says so.
func TestOpeningASpaceByName(t *testing.T) {
	_, api := serve(t, installation())
	a := open(t, api, "team-a")
	shows(t, a, "team-a", "your role: editor", "reviewer")
	if len(a.stack) != 2 {
		t.Errorf("screens = %d, want the spaces and team-a", len(a.stack))
	}
	press(t, a, "esc")
	shows(t, a, "Signed in as ada", "team-a")

	a = open(t, api, "team-b")
	shows(t, a, `you see no space named "team-b"`)
}

// A user of a space sees its agents and their own sessions, and of what the agents
// connect to only the names.
func TestWhatAUserSeesOfASpace(t *testing.T) {
	responses := installation()
	helper, now := reviewer, time.Now()
	helper.Space = "default"
	responses["GET /v1/spaces/default/agents"] = v1.Agents{Agents: []v1.Agent{helper}}
	responses["GET /v1/spaces/default/agents/reviewer"] = helper
	mine := v1.Sessions{Sessions: []v1.Session{{Owner: ada, ID: "s1", Space: "default", Agent: "reviewer", Title: "Mine", CreatedAt: now, ActiveAt: now}}}
	responses["GET /v1/spaces/default/agents/reviewer/sessions?limit=50&order=active"] = mine
	responses["GET /v1/spaces/default/sessions?limit=5&order=active"] = mine
	responses["GET /v1/spaces/default/sessions?limit=50&order=active"] = mine
	fake, api := serve(t, responses)
	a := open(t, api, "default")
	shows(t, a, "your role: user", "Agents            1    reviewer", "Sessions          yours, the last active first", "agents, sessions")
	for _, without := range []string{"Model providers", "MCP servers", "Secret stores"} {
		if strings.Contains(screenOf(a), without) {
			t.Errorf("a user's menu has %s:\n%s", without, screenOf(a))
		}
	}
	press(t, a, "p")
	shows(t, a, "your role: user")
	press(t, a, "a")
	shows(t, a, "opencode", "big", "provider models", "docs")
	press(t, a, "enter")
	shows(t, a, "big of models · MCP: docs", "1 session goes on, 0 awake", "yours, those that go on")
	press(t, a, "m")
	shows(t, a, "yours, those that go on")
	if text := screenOf(a); strings.Contains(text, "missing") || strings.Contains(text, "mine or all") {
		t.Errorf("a user is told of what they do not see:\n%s", text)
	}
	press(t, a, "esc", "esc", "l")
	shows(t, a, "Sessions", "yours, the last active first", "Mine")
	for _, asked := range []string{"model-providers", "mcp-servers", "secret-stores"} {
		if fake.called("GET /v1/spaces/default/" + asked) {
			t.Errorf("asked for the %s, which only editors read", asked)
		}
	}
}

// Deleting an agent ends its sessions.
func TestWhatEndsWithAnAgent(t *testing.T) {
	_, api := serve(t, installation())
	a := open(t, api, "team-a")
	press(t, a, "a", "d")
	shows(t, a, "Its 3 open sessions end at once")
}

// A caller without a token is told how to sign in.
func TestSigningInIsRequired(t *testing.T) {
	_, api := serve(t, map[string]any{
		"GET /v1/me": refusal{http.StatusUnauthorized, v1.Error{Code: "unauthenticated", Message: "the request has no token"}},
	})
	a := open(t, api, "")
	shows(t, a, "Sign-in required: the request has no token. Run aviary login, or give a token or a key with --token-file.")
}

// An editor registers a model provider, changes it and deletes it, and the
// API's refusal says why.
func TestRegisteringAProvider(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("PUT /v1/spaces/team-a/model-providers/openai", v1.Provider{Name: "openai"})
	fake.set("PUT /v1/spaces/team-a/model-providers/models", models)
	fake.set("DELETE /v1/spaces/team-a/model-providers/models", nil)
	a := open(t, api, "team-a")
	press(t, a, "p", "n")
	shows(t, a, "New model provider", "Name", "URL")
	typing(t, a, "openai")
	press(t, a, "enter")
	typing(t, a, "https://api.openai.com/v1")
	// The second option keeps the key as a secret.
	press(t, a, "enter", "down", "down", "enter")
	typing(t, a, "sk-123")
	press(t, a, "enter")
	// The headers come in a list, a header at a time.
	shows(t, a, "Headers", "None.", "a add a header")
	press(t, a, "a")
	typing(t, a, "X-Team")
	press(t, a, "enter", "enter")
	typing(t, a, "a")
	press(t, a, "enter")
	shows(t, a, "x-team", "plain text")
	press(t, a, "enter")
	// The provider is checked before it is saved.
	shows(t, a, "✓ Reached: it lists 2 models.", "save it")
	press(t, a, "enter")
	var sent v1.Provider
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/model-providers/openai")), &sent); err != nil {
		t.Fatalf("the request = %q: %v", fake.body("PUT /v1/spaces/team-a/model-providers/openai"), err)
	}
	if sent.Space != "team-a" || sent.Name != "openai" || sent.URL != "https://api.openai.com/v1" || sent.APIKey == nil ||
		sent.APIKey.Secret == nil || sent.APIKey.Secret.Value != "sk-123" || len(sent.Headers) != 1 || sent.Headers[0].Value != "a" {
		t.Errorf("the provider sent = %+v", sent)
	}
	shows(t, a, "Registered the model provider openai.", "Model providers")

	// The form of a provider has what it has: here, a key of the store. One
	// that is not reached is saved after the person says so, or the person
	// goes back to the form.
	fake.set("POST /v1/spaces/team-a/model-providers/check", v1.Check{Reason: "the provider refused the connection"})
	press(t, a, "e")
	shows(t, a, "Change models", "models, which does not change", "https://models.example.com/v1")
	press(t, a, "enter", "enter", "enter", "enter")
	shows(t, a, "✗ Not reached: the provider refused the connection.", "save it anyway")
	var checked v1.Provider
	if err := json.Unmarshal([]byte(fake.body("POST /v1/spaces/team-a/model-providers/check")), &checked); err != nil || checked.Name != "models" {
		t.Errorf("the provider checked = %+v, %v, want it with its name, for the values that it keeps", checked, err)
	}
	press(t, a, "esc")
	shows(t, a, "Change models")
	press(t, a, "enter", "enter", "enter", "enter", "enter")
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/model-providers/models")), &sent); err != nil || sent.APIKey == nil ||
		sent.APIKey.StoreRef == nil || *sent.APIKey.StoreRef != *models.APIKey.StoreRef || sent.Headers[0].Name != "x-team" {
		t.Errorf("the provider sent unchanged = %+v, %v", sent, err)
	}

	// The question tells what becomes of the agents that use the provider.
	press(t, a, "d")
	shows(t, a, "Delete the model provider \"models\"? The turns of reviewer fail without it. y deletes it, any other key keeps it.")
	fake.set("GET /v1/spaces/team-a/agents", v1.Agents{})
	press(t, a, "n", "r", "d")
	shows(t, a, "Delete the model provider \"models\"? y deletes it, any other key keeps it.")
	press(t, a, "y")
	shows(t, a, "Deleted the model provider \"models\".")
	if version := fake.version("DELETE /v1/spaces/team-a/model-providers/models"); version != v1.ETag(models.UpdatedAt) {
		t.Errorf("DELETE of the provider for the version %q, want the one that the list shows", version)
	}

	fake.set("DELETE /v1/spaces/team-a/model-providers/models", refusal{http.StatusConflict, v1.Error{Code: "declared", Message: "a resource declares it"}})
	press(t, a, "d", "y")
	shows(t, a, "a resource declares it")
}

// A name that the space cannot have is refused as it is typed, and one that it has
// already leaves the form as it was filled.
func TestNamesThatAreRefused(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("PUT /v1/spaces/team-a/mcp-servers/docs", refusal{http.StatusPreconditionFailed, v1.Error{Code: "exists", Message: "there is one of the name already"}})
	a := open(t, api, "team-a")
	press(t, a, "m", "n")
	typing(t, a, "My docs")
	press(t, a, "enter")
	shows(t, a, "give at most 32 lowercase letters, digits and dashes")
	for range "My docs" {
		press(t, a, "backspace")
	}
	typing(t, a, "docs")
	press(t, a, "enter", "down", "enter")
	typing(t, a, "uvx")
	press(t, a, "enter", "enter", "enter")
	shows(t, a, "there is one of the name already", "New MCP server", "docs")
	if strings.Contains(screenOf(a), "Someone changed it") {
		t.Errorf("a taken name is told as a change:\n%s", screenOf(a))
	}
}

// What people call an agent is shown in place of its name, which the list and the
// details have too. A provider or an MCP server that the space does not have is
// marked.
func TestAnAgentWithADisplayName(t *testing.T) {
	responses := installation()
	helper := reviewer
	helper.DisplayName, helper.Provider, helper.McpServers = "Code reviewer", "gone", []string{"docs", "lost"}
	responses["GET /v1/spaces/team-a/agents"] = v1.Agents{Agents: []v1.Agent{helper}}
	responses["GET /v1/spaces/team-a/agents/reviewer"] = helper
	_, api := serve(t, responses)
	a := open(t, api, "team-a")
	shows(t, a, pad("Agents", 18)+pad("1", 5)+"Code reviewer")
	press(t, a, "a")
	shows(t, a, "Code reviewer  reviewer", "Display name", "gone (missing)", "docs, lost (missing)")
	press(t, a, "enter")
	shows(t, a, "Code reviewer", "big of gone (missing)", "MCP: docs, lost (missing)")
}

// What an agent names and its space lacks stays as it is in the agent's form, and
// in that of an agent from a file, where it is marked, until another is chosen.
func TestTheFormOfAnAgentThatLacksSomething(t *testing.T) {
	helper := reviewer
	helper.Sandbox, helper.Provider, helper.McpServers = "former", "gone", []string{"docs", "lost"}
	responses := installation()
	responses["GET /v1/spaces/team-a/agents"] = v1.Agents{Agents: []v1.Agent{helper}}
	responses["GET /v1/spaces/team-a/model-providers"] = v1.Providers{}
	const path = "PUT /v1/spaces/team-a/agents/reviewer"
	responses[path] = helper
	fake, api := serve(t, responses)
	a := open(t, api, "team-a")
	sent := func() (agent v1.Agent) {
		t.Helper()
		if err := json.Unmarshal([]byte(fake.body(path)), &agent); err != nil {
			t.Fatalf("the request = %q: %v", fake.body(path), err)
		}
		return agent
	}
	through := func(pages ...string) {
		t.Helper()
		for _, page := range pages {
			shows(t, a, page)
			press(t, a, "enter")
		}
	}
	// The space has no provider at all, which the form does not need.
	press(t, a, "a", "e", "enter", "enter")
	through("former (missing)", "gone (missing)", "the space has no model provider gone", "lost (missing)", "A2UI surfaces", "Instructions")
	if agent := sent(); agent.Sandbox != "former" || agent.Provider != "gone" || !slices.Equal(agent.McpServers, []string{"docs", "lost"}) {
		t.Errorf("the agent sent unchanged = %+v, want what it named", agent)
	}

	// A server that is left out stays so while a check of one ends.
	press(t, a, "e", "enter", "enter", "enter", "enter", "enter")
	shows(t, a, "docs", "lost (missing)")
	press(t, a, "down", "space")
	form := a.top()
	settle(t, a, func() tea.Msg { return toMsg{form, checkEnded{}} })
	press(t, a, "enter")
	settle(t, a, func() tea.Msg { return toMsg{form, checkEnded{}} })
	through("A2UI surfaces", "Instructions")
	if agent := sent(); !slices.Equal(agent.McpServers, []string{"docs"}) {
		t.Errorf("the servers sent = %v, want docs alone", agent.McpServers)
	}
}

// The servers that are found are none, as the form goes on.
func TestFindingNoServerInAForm(t *testing.T) {
	_, api := serve(t, installation())
	a := open(t, api, "team-a")
	press(t, a, "a", "e", "enter", "enter", "enter", "enter", "enter")
	shows(t, a, "MCP servers", "docs")
	press(t, a, "/", "z", "z", "down", "enter", "enter")
	shows(t, a, "A2UI surfaces")
}

// An agent from a file keeps the sandbox that the file names, also if the
// space has none of the name, and needs a provider in the space.
func TestAFileThatNamesWhatIsNotThere(t *testing.T) {
	folder := t.TempDir()
	t.Chdir(folder)
	file := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, "helper.yaml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	responses := installation()
	const path = "PUT /v1/spaces/team-a/agents/helper"
	responses[path] = reviewer
	fake, api := serve(t, responses)
	a := open(t, api, "team-a")
	file("name: helper\nsandbox: another\nprovider: models\nmodel: big\n")
	press(t, a, "a", "@", "enter")
	shows(t, a, "another (missing)")
	for !fake.called(path) {
		page := screenOf(a)
		if press(t, a, "enter"); screenOf(a) == page {
			t.Fatalf("enter does not go on from:\n%s", page)
		}
	}
	var sent v1.Agent
	if err := json.Unmarshal([]byte(fake.body(path)), &sent); err != nil || sent.Sandbox != "another" {
		t.Errorf("the agent sent = %+v, %v, want the sandbox of the file", sent, err)
	}

	fake.set("GET /v1/spaces/team-a/model-providers", v1.Providers{})
	a = open(t, api, "team-a")
	file("name: helper\nsandbox: opencode\nmodel: big\n")
	press(t, a, "a", "@", "enter")
	shows(t, a, "Register a model provider in the space first")
}

// What is deleted, or ended, is what the question named, also if that goes or
// others come while it is asked.
func TestTheAnswerIsForWhatWasAsked(t *testing.T) {
	responses := installation()
	sessions(responses)
	other := reviewer
	other.Name = "translator"
	responses["GET /v1/spaces/team-a/agents"] = v1.Agents{Agents: []v1.Agent{reviewer, other}}
	now := time.Now()
	first := v1.Session{Owner: ada, ID: "s1", Agent: "reviewer", Title: "Review the release notes", Sandbox: "awake", CreatedAt: now, ActiveAt: now}
	second := first
	second.ID, second.Title = "s9", "Another talk"
	responses["GET /v1/spaces/team-a/agents/reviewer/sessions?limit=50&order=active"] = v1.Sessions{Sessions: []v1.Session{first, second}}
	fake, api := serve(t, responses)
	a := open(t, api, "team-a")
	happens := func(event *client.SpaceEvent) {
		t.Helper()
		settle(t, a, func() tea.Msg { return spaceChange{space: "team-a", event: event} })
	}
	press(t, a, "a", "enter", "x")
	shows(t, a, `End the session "Review the release notes"`)
	first.EndedAt = &now
	happens(&client.SpaceEvent{Session: &first})
	press(t, a, "y")
	if !fake.called("DELETE /v1/sessions/s1") || fake.called("DELETE /v1/sessions/s9") {
		t.Error("the answer was not for the session that was asked about")
	}
	press(t, a, "esc", "d")
	shows(t, a, `Delete the agent "reviewer"?`)
	deleted := &client.SpaceEvent{Deleted: &v1.Deleted{Kind: "agent", Name: "reviewer"}}
	happens(deleted)
	press(t, a, "y")
	if !fake.called("DELETE /v1/spaces/team-a/agents/reviewer") || fake.called("DELETE /v1/spaces/team-a/agents/translator") {
		t.Error("the answer was not for the agent that was asked about")
	}

	// The agent goes while its screen asks about a session, which leaves nothing to
	// answer.
	a = open(t, api, "team-a")
	press(t, a, "a", "enter", "x")
	happens(deleted)
	shows(t, a, "The agent was deleted.")
	press(t, a, "esc")
	shows(t, a, "translator")
}

// What a resource declares is changed there, and so is every one of a kind that the
// space's editors do not change by hand.
func TestWhatOnlyResourcesChange(t *testing.T) {
	declared, space := reviewer, team
	declared.Declared, space.Editable = true, []string{"agents"}
	responses := installation()
	responses["GET /v1/spaces"] = v1.Spaces{Spaces: []v1.Space{space}}
	responses["GET /v1/spaces/team-a/agents"] = v1.Agents{Agents: []v1.Agent{declared}}
	responses["GET /v1/spaces/team-a/agents/reviewer"] = declared
	responses["GET /v1/spaces/team-a/secret-stores"] = v1.SecretStores{}
	_, api := serve(t, responses)
	a := open(t, api, "team-a")
	press(t, a, "a")
	shows(t, a, "by its Agent resource")
	for _, key := range []string{"e", "d"} {
		press(t, a, key)
		shows(t, a, "Refused: its Agent resource declares it: change that instead.")
	}
	press(t, a, "n")
	shows(t, a, "New agent")
	press(t, a, "esc", "enter", "e")
	shows(t, a, "Refused: its Agent resource declares it")
	press(t, a, "esc", "esc", "p")
	for _, key := range []string{"n", "e", "d"} {
		press(t, a, key)
		shows(t, a, "Refused: only ModelProvider resources change the space's model providers.")
	}
	if press(t, a, "?"); strings.Contains(screenOf(a), "register one") {
		t.Errorf("the help tells how to register one:\n%s", screenOf(a))
	}
	press(t, a, "esc", "esc", "s")
	shows(t, a, "Only SecretStore resources change the space's secret stores.")
}

// A space can have no secret store, or no longer the one that a value names. Its
// forms open, and leave such a value as it is.
func TestFormsWithoutTheSecretStore(t *testing.T) {
	responses := installation()
	responses["GET /v1/spaces/team-a/secret-stores"] = v1.SecretStores{}
	had := models
	had.Headers = []v1.Header{{Name: "x-team", Credential: v1.Credential{StoreRef: &v1.KeyRef{Name: "vault", Key: "team"}}}}
	responses["GET /v1/spaces/team-a/model-providers"] = v1.Providers{Providers: []v1.Provider{had}}
	fake, api := serve(t, responses)
	fake.set("PUT /v1/spaces/team-a/model-providers/models", had)
	a := open(t, api, "team-a")
	press(t, a, "p", "n")
	shows(t, a, "New model provider", "Name", "URL")
	press(t, a, "esc", "e")
	shows(t, a, "Change models", "https://models.example.com/v1")
	press(t, a, "enter", "enter", "enter", "enter", "enter")
	var sent v1.Provider
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/model-providers/models")), &sent); err != nil || sent.APIKey == nil || sent.APIKey.StoreRef == nil ||
		*sent.APIKey.StoreRef != *had.APIKey.StoreRef || len(sent.Headers) != 1 || sent.Headers[0].StoreRef == nil || *sent.Headers[0].StoreRef != *had.Headers[0].StoreRef {
		t.Errorf("the provider sent unchanged = %+v, %v", sent, err)
	}
}

// The secret stores of a space scroll if there are many.
func TestManySecretStores(t *testing.T) {
	responses := installation()
	var stores []v1.SecretStore
	for i := range 9 {
		stores = append(stores, vault)
		stores[i].Name = fmt.Sprintf("vault-%d", i)
		responses["POST /v1/spaces/team-a/secret-stores/"+stores[i].Name+"/check"] = v1.SecretStoreCheck{Reached: true}
	}
	responses["GET /v1/spaces/team-a/secret-stores"] = v1.SecretStores{SecretStores: stores}
	_, api := serve(t, responses)
	a := open(t, api, "team-a")
	press(t, a, "s")
	shows(t, a, "vault-0")
	press(t, a, "pgdown", "pgdown", "pgdown")
	shows(t, a, "vault-8")
}

// A member of a space is told that only editors register what it holds.
func TestAMemberDoesNotRegister(t *testing.T) {
	_, api := serve(t, installation())
	a := open(t, api, "default")
	press(t, a, "a", "n")
	shows(t, a, "Refused: only the space's editors register and change its agents.")
}

// An MCP server over stdio is registered with its command, its arguments,
// a line each, and its environment.
func TestRegisteringAServer(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("PUT /v1/spaces/team-a/mcp-servers/local", v1.McpServer{Name: "local"})
	a := open(t, api, "team-a")
	press(t, a, "m", "n")
	typing(t, a, "local")
	press(t, a, "enter", "down", "enter")
	typing(t, a, "uvx")
	press(t, a, "enter")
	typing(t, a, "--with")
	press(t, a, "ctrl+j")
	typing(t, a, "probe")
	press(t, a, "enter")
	typing(t, a, "WORD=plum")
	press(t, a, "enter")
	var sent v1.McpServer
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/mcp-servers/local")), &sent); err != nil || sent.Transport != v1.TransportStdio ||
		sent.Command != "uvx" || strings.Join(sent.Args, " ") != "--with probe" || sent.Env["WORD"] != "plum" {
		t.Errorf("the server sent = %+v, %v", sent, err)
	}
}

// The shortcuts take a letter in either case, as with caps lock.
func TestShortcutsTakeCapitals(t *testing.T) {
	_, api := serve(t, installation())
	a := open(t, api, "team-a")
	press(t, a, "P")
	shows(t, a, "Model providers", "models")
	press(t, a, "N")
	shows(t, a, "New model provider")
}

// A new line in a field of many lines is shift+enter where the terminal tells
// it from enter, as the hints then say, and ctrl+j in every terminal.
func TestNewLines(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("PUT /v1/spaces/team-a/agents/writer", v1.Agent{Name: "writer"})
	a := open(t, api, "team-a")
	press(t, a, "a", "n")
	shows(t, a, "ctrl+j new line")
	press(t, a, "esc")
	_, cmd := a.Update(tea.KeyboardEnhancementsMsg{Flags: 1})
	settle(t, a, cmd)
	press(t, a, "n")
	shows(t, a, "shift+enter new line")
	typing(t, a, "writer")
	press(t, a, "enter", "enter", "enter", "enter", "enter", "enter", "space", "enter", "enter")
	shows(t, a, "Instructions", "shift+enter starts a new line")
	typing(t, a, "Write.")
	press(t, a, "shift+enter")
	typing(t, a, "Be brief.")
	press(t, a, "ctrl+j")
	typing(t, a, "Cite.")
	press(t, a, "enter")
	var sent v1.Agent
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/agents/writer")), &sent); err != nil || sent.Instructions != "Write.\nBe brief.\nCite." {
		t.Errorf("the agent sent = %+v, %v", sent, err)
	}
}

// An MCP server at a URL is checked before it is saved, and the form says
// how many tools it lists.
func TestRegisteringAServerAtAURL(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("PUT /v1/spaces/team-a/mcp-servers/web", v1.McpServer{Name: "web"})
	a := open(t, api, "team-a")
	press(t, a, "m", "n")
	typing(t, a, "web")
	press(t, a, "enter", "enter")
	typing(t, a, "https://mcp.example.com/mcp")
	press(t, a, "enter", "enter", "enter")
	shows(t, a, "✓ Reached: it lists 1 tool.", "save it")
	press(t, a, "enter")
	var sent v1.McpServer
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/mcp-servers/web")), &sent); err != nil || sent.URL != "https://mcp.example.com/mcp" {
		t.Errorf("the server sent = %+v, %v", sent, err)
	}
	shows(t, a, "Registered the MCP server web.")
}

// The headers of an MCP server are added one at a time, each with how its
// value is kept, and the list shows them, but not a secret. A header is
// deleted, and one that is stored stays as it is.
func TestTheHeaderList(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("PUT /v1/spaces/team-a/mcp-servers/web", v1.McpServer{Name: "web"})
	fake.set("PUT /v1/spaces/team-a/mcp-servers/docs", docs)
	a := open(t, api, "team-a")
	press(t, a, "m", "n")
	typing(t, a, "web")
	press(t, a, "enter", "enter")
	typing(t, a, "https://mcp.example.com/mcp")
	press(t, a, "enter", "enter")
	shows(t, a, "Headers", "None.")
	press(t, a, "a")
	typing(t, a, "authorization")
	press(t, a, "enter", "down", "enter")
	typing(t, a, "Bearer k")
	press(t, a, "enter", "a")
	typing(t, a, "x-team")
	press(t, a, "enter", "enter")
	typing(t, a, "a")
	press(t, a, "enter")
	shows(t, a, "authorization", "secret", "••••", "x-team", "plain text")
	if strings.Contains(screenOf(a), "Bearer k") {
		t.Errorf("the list shows a secret:\n%s", screenOf(a))
	}
	// The cursor is on the header added last.
	press(t, a, "d")
	if strings.Contains(screenOf(a), "x-team") {
		t.Errorf("a deleted header is listed:\n%s", screenOf(a))
	}
	press(t, a, "enter", "enter")
	var sent v1.McpServer
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/mcp-servers/web")), &sent); err != nil || len(sent.Headers) != 1 ||
		sent.Headers[0].Name != "authorization" || sent.Headers[0].Secret == nil || sent.Headers[0].Secret.Value != "Bearer k" {
		t.Errorf("the server sent = %+v, %v", sent, err)
	}

	press(t, a, "e")
	shows(t, a, "Change docs")
	press(t, a, "enter", "enter", "enter")
	shows(t, a, "authorization", "secret", "stored")
	press(t, a, "enter", "enter")
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/mcp-servers/docs")), &sent); err != nil || len(sent.Headers) != 1 ||
		sent.Headers[0].Secret == nil || !sent.Headers[0].Secret.Stored {
		t.Errorf("the server sent unchanged = %+v, %v", sent, err)
	}
}

// A server that answers but lists no tools is reached, and the warning that
// it lists none says why, with what it said, as the agent's form does.
func TestAServerThatListsNoTools(t *testing.T) {
	responses := installation()
	responses["POST /v1/spaces/team-a/mcp-servers/check"] = v1.Check{Reached: true, Status: http.StatusUnauthorized,
		Reason: "the server answered 401 Unauthorized", Message: "the token is not valid for this server"}
	fake, api := serve(t, responses)
	fake.set("PUT /v1/spaces/team-a/mcp-servers/web", v1.McpServer{Name: "web"})
	a := open(t, api, "team-a")
	press(t, a, "m", "n")
	typing(t, a, "web")
	press(t, a, "enter", "enter")
	typing(t, a, "https://mcp.example.com/mcp")
	press(t, a, "enter", "enter", "enter")
	shows(t, a, "✓ Reached.", "⚠ It lists no tools: the server answered 401 Unauthorized.",
		`It said: "the token is not valid for this server"`, "save it")
	press(t, a, "enter")
	shows(t, a, "Registered the MCP server web.")
	fake.set("POST /v1/spaces/team-a/mcp-servers/docs/check", responses["POST /v1/spaces/team-a/mcp-servers/check"])
	press(t, a, "esc", "a", "n")
	typing(t, a, "writer")
	press(t, a, "enter", "enter", "enter", "enter", "enter", "enter")
	shows(t, a, "MCP servers", "docs", "✓ reached", "⚠ no tools: 401 Unauthorized, the token is not valid for this server")
}

// An endpoint that answers but lists nothing, as a gateway may for a server
// behind it that refuses, is reached, with a warning that it lists none.
func TestAnEndpointThatListsNothing(t *testing.T) {
	responses := installation()
	responses["POST /v1/spaces/team-a/model-providers/models/check"] = v1.Check{Reached: true, Status: http.StatusOK, Models: []string{}}
	for _, server := range []string{"", "docs/"} {
		responses["POST /v1/spaces/team-a/mcp-servers/"+server+"check"] = v1.Check{Reached: true, Status: http.StatusOK, Tools: []string{}}
	}
	fake, api := serve(t, responses)
	fake.set("PUT /v1/spaces/team-a/mcp-servers/web", v1.McpServer{Name: "web"})
	a := open(t, api, "team-a")
	press(t, a, "m", "n")
	typing(t, a, "web")
	press(t, a, "enter", "enter")
	typing(t, a, "https://mcp.example.com/mcp")
	press(t, a, "enter", "enter", "enter")
	shows(t, a, "✓ Reached.", "⚠ It lists no tools.", "save it")
	if strings.Contains(screenOf(a), "anyway") {
		t.Errorf("a server that answers is saved only anyway:\n%s", screenOf(a))
	}
	press(t, a, "enter", "esc", "a", "n")
	typing(t, a, "writer")
	press(t, a, "enter", "enter", "enter", "enter")
	shows(t, a, "Model provider", "✓ reached  ⚠ no models")
	press(t, a, "enter")
	shows(t, a, "Type a model name", "⚠ the provider lists no models")
	press(t, a, "enter")
	typing(t, a, "custom")
	press(t, a, "enter")
	shows(t, a, "MCP servers", "✓ reached  ⚠ no tools")
}

// A server that answers with an error in place of its tools, as a gateway
// does when the servers behind it fail, says the error as it is checked.
func TestAnErrorInPlaceOfTools(t *testing.T) {
	responses := installation()
	responses["POST /v1/spaces/team-a/mcp-servers/docs/check"] = v1.Check{Reached: true, Status: http.StatusOK,
		Reason: "the server answered with an error", Message: "Every MCP server in scope failed to list tools"}
	_, api := serve(t, responses)
	a := open(t, api, "team-a")
	press(t, a, "a", "n")
	typing(t, a, "writer")
	press(t, a, "enter", "enter", "enter", "enter", "enter", "enter")
	shows(t, a, "MCP servers", "⚠ no tools: the server answered with an error, Every MCP server in scope")
}

// What an endpoint says as it refuses is shown whole as it is checked, on as
// many lines as it takes, and the agent's form keeps each provider and each
// server to a line, cut where it is longer.
func TestALongRefusal(t *testing.T) {
	long := "the key is not valid here: ask the team that runs the gateway for a key of your own, " +
		"and send it in every request as the docs of the gateway say, until the end"
	refused := v1.Check{Reached: true, Status: http.StatusUnauthorized, Reason: "the endpoint answered 401 Unauthorized", Message: long}
	responses := installation()
	for _, at := range []string{"model-providers/models/check", "mcp-servers/check", "mcp-servers/docs/check"} {
		responses["POST /v1/spaces/team-a/"+at] = refused
	}
	fake, api := serve(t, responses)
	fake.set("PUT /v1/spaces/team-a/mcp-servers/web", v1.McpServer{Name: "web"})
	a := open(t, api, "team-a")
	lineWith := func(text string) string {
		for _, line := range strings.Split(screenOf(a), "\n") {
			if strings.Contains(line, text) {
				return strings.TrimRight(line, " ")
			}
		}
		return ""
	}
	press(t, a, "m", "n")
	typing(t, a, "web")
	press(t, a, "enter", "enter")
	typing(t, a, "https://mcp.example.com/mcp")
	press(t, a, "enter", "enter", "enter")
	shows(t, a, `It said: "the key is not valid here`, `until the end"`)
	if line := lineWith(`until the end"`); !strings.HasPrefix(line, "   ") || strings.Contains(line, "It said") {
		t.Errorf("what the server said does not go on to an indented line: %q", line)
	}
	press(t, a, "enter", "esc", "a", "n")
	typing(t, a, "writer")
	press(t, a, "enter", "enter", "enter", "enter")
	shows(t, a, "Model provider", "⚠ no models: 401 Unauthorized, the key")
	if line := lineWith("https://models.example.com/v1"); !strings.HasSuffix(line, "…") {
		t.Errorf("the provider is not cut to a line: %q", line)
	}
	press(t, a, "enter", "enter")
	typing(t, a, "custom")
	press(t, a, "enter")
	shows(t, a, "MCP servers", "⚠ no tools: 401 Unauthorized, the key is not valid here")
	if line := lineWith("docs  ✓ reached"); !strings.HasSuffix(line, "…") {
		t.Errorf("the server is not cut to a line: %q", line)
	}
}

// An agent's form offers the sandboxes, providers and MCP servers of the space, with
// the sizes of the first and what the checks of the others found, turns A2UI surfaces
// on, and takes its instructions on many lines.
func TestRegisteringAnAgent(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("PUT /v1/spaces/team-a/agents/writer", v1.Agent{Name: "writer"})
	a := open(t, api, "team-a")
	press(t, a, "a", "n")
	shows(t, a, "New agent", "Sandbox", "codex  2 CPU · 2Gi", "codex-large  4 CPU · 8Gi", "opencode  1 CPU · 3Gi")
	typing(t, a, "writer")
	press(t, a, "enter")
	typing(t, a, "Note writer")
	press(t, a, "enter")
	typing(t, a, "Writes notes")
	press(t, a, "enter", "down", "enter")
	shows(t, a, "Model provider", "models", "✓ 2 models")
	press(t, a, "enter")
	// The provider's models are offered.
	shows(t, a, "Model", "big", "small", "Type a model name")
	press(t, a, "enter")
	shows(t, a, "MCP servers", "docs", "✓ 1 tool")
	press(t, a, "space", "enter")
	shows(t, a, "A2UI surfaces", "On", "Off")
	press(t, a, "y")
	typing(t, a, "Write.")
	press(t, a, "ctrl+j")
	typing(t, a, "Be brief.")
	press(t, a, "enter")
	var sent v1.Agent
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/agents/writer")), &sent); err != nil || sent.Space != "team-a" || sent.Name != "writer" || sent.DisplayName != "Note writer" ||
		sent.Description != "Writes notes" || sent.Sandbox != "codex-large" || sent.Provider != "models" || sent.Model != "big" ||
		strings.Join(sent.McpServers, ",") != "docs" || !sent.A2UI || sent.Instructions != "Write.\nBe brief." {
		t.Errorf("the agent sent = %+v, %v", sent, err)
	}
	shows(t, a, "Registered the agent writer.")
}

// Where the provider's models do not load, the form says why, and takes a
// model that is typed.
func TestAModelThatIsTyped(t *testing.T) {
	responses := installation()
	responses["POST /v1/spaces/team-a/model-providers/models/check"] = v1.Check{Reason: "the provider refused the connection"}
	fake, api := serve(t, responses)
	fake.set("PUT /v1/spaces/team-a/agents/writer", v1.Agent{Name: "writer"})
	a := open(t, api, "team-a")
	press(t, a, "a", "n")
	typing(t, a, "writer")
	press(t, a, "enter", "enter", "enter", "enter", "enter")
	shows(t, a, "Type a model name", "the provider refused the connection")
	press(t, a, "enter")
	typing(t, a, "custom")
	press(t, a, "enter", "enter", "enter", "enter")
	var sent v1.Agent
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/agents/writer")), &sent); err != nil || sent.Model != "custom" {
		t.Errorf("the agent sent = %+v, %v", sent, err)
	}
}

// @ picks a file of an agent, as agents create -f takes it, from the folder
// in which aviary runs, and fills the form with it.
func TestAnAgentFromAFile(t *testing.T) {
	folder := t.TempDir()
	if err := os.MkdirAll(filepath.Join(folder, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := "name: from-file\nsandbox: opencode\nprovider: models\nmodel: big\nmcp_servers: [docs]\ninstructions: Read the file.\n"
	if err := os.WriteFile(filepath.Join(folder, "agents", "reader.yaml"), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "notes.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(folder)
	fake, api := serve(t, installation())
	fake.set("PUT /v1/spaces/team-a/agents/from-file", v1.Agent{Name: "from-file"})
	a := open(t, api, "team-a")
	press(t, a, "a", "@")
	shows(t, a, "agents/", "notes.txt")
	typing(t, a, "age")
	press(t, a, "enter")
	shows(t, a, "reader.yaml")
	press(t, a, "enter")
	shows(t, a, "New agent", "from-file")
	press(t, a, "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter", "enter")
	var sent v1.Agent
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/agents/from-file")), &sent); err != nil || sent.Name != "from-file" ||
		sent.Provider != "models" || strings.Join(sent.McpServers, ",") != "docs" || sent.Instructions != "Read the file." {
		t.Errorf("the agent sent from the file = %+v, %v", sent, err)
	}

	// A file that is not an agent says why.
	if err := os.WriteFile(filepath.Join(folder, "agents", "wrong.yaml"), []byte("nmae: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	press(t, a, "@")
	typing(t, a, "agents")
	press(t, a, "enter")
	typing(t, a, "wrong")
	press(t, a, "enter")
	shows(t, a, `unknown field "nmae"`)
}

// The built-in sandboxes are listed with those of the space, and stay as they are. A new one
// has the image of another in a size of its own, or an image at an address.
func TestSandboxes(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("PUT /v1/spaces/team-a/sandboxes/opencode", v1.Sandbox{Name: "opencode"})
	fake.set("PUT /v1/spaces/team-a/sandboxes/ours", v1.Sandbox{Name: "ours"})
	fake.set("PUT /v1/spaces/team-a/sandboxes/codex-large", large)
	sent := func(name string) (sandbox v1.Sandbox) {
		t.Helper()
		if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/sandboxes/"+name)), &sandbox); err != nil {
			t.Fatal(err)
		}
		return sandbox
	}
	a := open(t, api, "team-a")
	press(t, a, "b")
	shows(t, a, "codex  built-in", "registry.example.com/codex@sha256:0123", "Used by", "every space has it")
	press(t, a, "e")
	shows(t, a, "Refused: every space has it.")
	press(t, a, "d")
	shows(t, a, "Refused: every space has it.")

	press(t, a, "n")
	typing(t, a, "opencode")
	press(t, a, "enter")
	shows(t, a, "codex  registry.example.com/codex", "codex-large  registry.example.com/codex", "opencode  registry.example.com/opencode", "Type an address")
	press(t, a, "down", "down", "enter")
	shows(t, a, "CPU", "Memory", "3Gi")
	typing(t, a, "none")
	press(t, a, "enter")
	shows(t, a, "give a quantity above zero")
	press(t, a, "backspace", "backspace", "backspace", "backspace")
	typing(t, a, "500m")
	press(t, a, "enter", "enter")
	shows(t, a, "Registered the sandbox opencode.")
	if made := sent("opencode"); made.Name != "opencode" || made.Image != opencode.Image || made.Resources != limits("500m", "3Gi") {
		t.Errorf("the sandbox sent = %+v, want that of opencode with less CPU", made)
	}

	press(t, a, "n")
	typing(t, a, "ours")
	press(t, a, "enter", "down", "down", "down", "enter")
	typing(t, a, "ghcr.io/example/ours:1.4")
	press(t, a, "enter")
	shows(t, a, "the address needs the digest of the image")
	typing(t, a, "@sha256:89ab")
	press(t, a, "enter", "enter")
	// No other tells what is usual.
	shows(t, a, "give a quantity above zero")
	typing(t, a, "1")
	press(t, a, "enter")
	typing(t, a, "1Gi")
	press(t, a, "enter")
	shows(t, a, "Registered the sandbox ours.")
	if made := sent("ours"); made.Image != "ghcr.io/example/ours:1.4@sha256:89ab" || made.Resources != limits("1", "1Gi") {
		t.Errorf("the sandbox sent = %+v, want the image at the address", made)
	}

	// That of the space takes the place of the built-in one, which is back once it is gone.
	mine := v1.Sandbox{Space: "team-a", Name: "opencode", Image: codex.Image, Resources: limits("1", "6Gi")}
	settle(t, a, func() tea.Msg { return spaceChange{space: "team-a", event: &client.SpaceEvent{Sandbox: &mine}} })
	press(t, a, "down", "down", "down", "d")
	shows(t, a, "6Gi", `Delete the sandbox "opencode"? The turns of reviewer fail without it, unless a built-in one has its name.`)
	press(t, a, "n")
	settle(t, a, func() tea.Msg { return spaceChange{space: "team-a", event: &client.SpaceEvent{Sandbox: &opencode}} })
	shows(t, a, "opencode  built-in", "3Gi")

	press(t, a, "up", "e")
	shows(t, a, "Change codex-large", "codex-large, which does not change")
	press(t, a, "enter", "enter", "enter")
	if changed := sent("codex-large"); changed.Image != large.Image || changed.Resources != large.Resources {
		t.Errorf("the sandbox sent unchanged = %+v", changed)
	}
}

// Changing an agent keeps what is not changed.
func TestChangingAnAgent(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("PUT /v1/spaces/team-a/agents/reviewer", reviewer)
	a := open(t, api, "team-a")
	press(t, a, "a", "e")
	shows(t, a, "Change reviewer", "reviewer, which does not change", "Sandbox", "opencode")
	for range 9 {
		press(t, a, "enter")
	}
	var sent v1.Agent
	if err := json.Unmarshal([]byte(fake.body("PUT /v1/spaces/team-a/agents/reviewer")), &sent); err != nil || sent.Sandbox != "opencode" ||
		sent.Instructions != reviewer.Instructions || strings.Join(sent.McpServers, ",") != "docs" || !sent.A2UI ||
		!slices.Equal(sent.Examples, reviewer.Examples) || sent.Look != reviewer.Look {
		t.Errorf("the agent sent unchanged = %+v, %v", sent, err)
	}
}

// sessions returns the responses of reviewer's sessions: one that goes on,
// with two turns, and one that ended.
func sessions(responses map[string]any) {
	now := time.Now()
	ongoing := v1.Session{Owner: ada, ID: "s1", Agent: "reviewer", Title: "Review the release notes", Sandbox: "awake", CreatedAt: now, ActiveAt: now,
		LastTurn: &v1.Turn{ID: "t2", Seq: 2, State: "failed"}}
	ended := v1.Session{Owner: ada, ID: "s2", Agent: "reviewer", Title: "Old talk", CreatedAt: now, ActiveAt: now, EndedAt: &now}
	said := func(text string) json.RawMessage {
		encoded, _ := json.Marshal(map[string]any{"role": "ROLE_USER", "parts": []map[string]string{{"text": text}}})
		return encoded
	}
	responses["GET /v1/spaces/team-a/agents/reviewer"] = reviewer
	responses["GET /v1/spaces/team-a/agents/reviewer/sessions?limit=50&order=active"] = v1.Sessions{Sessions: []v1.Session{ongoing, ended}}
	responses["GET /v1/sessions/s1"] = ongoing
	responses["GET /v1/sessions/s1/turns?limit=50"] = v1.Turns{Turns: []v1.Turn{
		{ID: "t2", Seq: 2, State: "failed", Message: said("And the docs?"), Sender: &v1.Principal{ID: "mia", Kind: v1.KindPerson, Name: "mia"},
			Failure: &v1.Failure{Reason: "timed_out", Message: "the turn ran for longer than 1h"}},
		{ID: "t1", Seq: 1, State: "completed", Message: said("Review the release notes"), Sender: &ada,
			ForgottenAt: &now, Items: []json.RawMessage{
				json.RawMessage(`{"type": "thought", "text": "The notes first."}`),
				json.RawMessage(`{"type": "tool_call", "id": "c1", "title": "cat NOTES.md", "status": "completed",
					"output": {"output": "v2: faster\n", "metadata": {"exit": 0}}}`),
				json.RawMessage(`{"type": "message", "text": "They say v2 is faster."}`),
			}},
	}}
	responses["DELETE /v1/sessions/s1"] = ongoing
}

// told returns server-sent events, each of the name with the data as JSON.
func toldAs(t *testing.T, events ...any) sse {
	t.Helper()
	var said strings.Builder
	for i := 0; i < len(events); i += 2 {
		encoded, err := json.Marshal(events[i+1])
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&said, "event: %s\ndata: %s\n\n", events[i], encoded)
	}
	return sse(said.String())
}

// The screen of a space follows the space's events, from a stream that it
// opens before it loads: what the space holds, each as it is now, what is
// gone, and the space itself.
func TestTheSpaceAsItChanges(t *testing.T) {
	responses := installation()
	critic := v1.Agent{Space: "team-a", Name: "critic", Sandbox: "codex", Provider: "models", Model: "big"}
	responses["GET /v1/spaces/team-a/events"] = toldAs(t,
		"agent", critic, "model_provider", v1.Provider{Space: "team-a", Name: "spare", URL: "https://spare.example.com/v1"},
		"deleted", v1.Deleted{Kind: "mcp_server", Name: "docs"},
		"sandbox", v1.Sandbox{Space: "team-a", Name: "spare", Image: codex.Image}, "deleted", v1.Deleted{Kind: "sandbox", Name: "codex-large"})
	fake, api := serve(t, responses)
	a := open(t, api, "team-a")
	shows(t, a, pad("Agents", 18)+pad("2", 5)+"critic, reviewer", pad("Model providers", 18)+pad("2", 5)+"models, spare",
		pad("MCP servers", 18)+pad("0", 5), pad("Secret stores", 18)+pad("1", 5)+"vault", pad("Sandboxes", 18)+pad("3", 5)+"codex, opencode, spare")

	// An event of the space is for its secret stores too.
	fake.set("GET /v1/spaces/team-a/secret-stores", v1.SecretStores{})
	settle(t, a, func() tea.Msg { return spaceChange{space: "team-a", event: &client.SpaceEvent{Space: &team}} })
	shows(t, a, pad("Secret stores", 18)+pad("0", 5))
}

// The screens below the space's follow what changes in it, as it tells them:
// a list of what the space holds, and an agent's screen, with its sessions,
// until the agent is deleted. Where they may have missed changes, they load
// again.
func TestFollowersOfTheSpace(t *testing.T) {
	responses := installation()
	sessions(responses)
	fake, api := serve(t, responses)
	a := open(t, api, "team-a")
	change := func(event *client.SpaceEvent) {
		t.Helper()
		settle(t, a, func() tea.Msg { return spaceChange{space: "team-a", event: event} })
	}
	press(t, a, "a")
	writer := v1.Agent{Space: "team-a", Name: "writer", Sandbox: "codex", Provider: "models", Model: "big"}
	change(&client.SpaceEvent{Agent: &writer})
	shows(t, a, "reviewer", "writer")
	press(t, a, "enter")
	shows(t, a, "●  Review the release notes")
	change(&client.SpaceEvent{Session: &v1.Session{Owner: ada, ID: "s1", Agent: "reviewer", Title: "Review the release notes", Sandbox: "asleep",
		LastTurn: &v1.Turn{ID: "t3", Seq: 3, State: "completed"}}})
	shows(t, a, "○  Review the release notes", "completed")
	change(&client.SpaceEvent{Session: &v1.Session{Owner: ada, ID: "s3", Agent: "reviewer", Title: "A new talk", Sandbox: "awake", CreatedAt: time.Now(), ActiveAt: time.Now()}})
	change(&client.SpaceEvent{Session: &v1.Session{Owner: ada, ID: "s4", Agent: "writer", Title: "Their talk"}})
	shown := screenOf(a)
	if !strings.Contains(shown, "●  A new talk") || strings.Index(shown, "A new talk") > strings.Index(shown, "Review the release notes") ||
		strings.Contains(shown, "Their talk") {
		t.Errorf("the sessions, after a new session of the agent and one of another agent:\n%s", shown)
	}
	change(&client.SpaceEvent{Deleted: &v1.Deleted{Kind: "agent", Name: "reviewer"}})
	shows(t, a, "The agent was deleted.")
	// The list loads again as it shows again, as the API has it now.
	fake.set("GET /v1/spaces/team-a/agents", v1.Agents{Agents: []v1.Agent{reviewer, writer}})
	press(t, a, "esc")
	change(&client.SpaceEvent{Deleted: &v1.Deleted{Kind: "agent", Name: "reviewer"}})
	shows(t, a, "writer")
	if strings.Contains(screenOf(a), "reviewer") {
		t.Errorf("the deleted agent is listed:\n%s", screenOf(a))
	}
	scout := v1.Agent{Space: "team-a", Name: "scout", Sandbox: "codex", Provider: "models", Model: "big"}
	fake.set("GET /v1/spaces/team-a/agents", v1.Agents{Agents: []v1.Agent{scout}})
	change(nil)
	shows(t, a, "scout")
}

// An agent's screen tells what the agent is and lists its sessions, and a
// session shows its conversation.
func TestAnAgentsSessions(t *testing.T) {
	responses := installation()
	sessions(responses)
	fake, api := serve(t, responses)
	a := open(t, api, "team-a")
	press(t, a, "a", "enter")
	shows(t, a, "reviewer", "opencode · big of models · MCP: docs", "1 session goes on, 1 yours, 1 awake",
		"●  Review the release notes", "failed")
	if strings.Contains(screenOf(a), "Old talk") {
		t.Errorf("an ended session is listed:\n%s", screenOf(a))
	}
	press(t, a, "a")
	shows(t, a, "Old talk", "ended")
	press(t, a, "a")

	press(t, a, "enter")
	shows(t, a, "reviewer · Review the release notes", "● awake",
		"ada › Review the release notes", "∴ The notes first.", "● cat NOTES.md", "└ v2: faster", "They say v2 is faster.",
		"⚠ the agent no longer remembers this turn", "mia › And the docs?", "✗ failed: the turn ran for longer than 1h")
	shown := screenOf(a)
	if strings.Index(shown, "ada ›") > strings.Index(shown, "mia ›") {
		t.Errorf("the turns are not in order:\n%s", shown)
	}

	press(t, a, "esc", "x")
	shows(t, a, "End the session \"Review the release notes\" and delete its sandbox?")
	press(t, a, "y")
	shows(t, a, "Ended the session \"Review the release notes\".")
	if _, sent := fake.sent["DELETE /v1/sessions/s1"]; !sent {
		t.Error("the session was not ended")
	}
}

// The agent's sessions show whose they are, and m lists only one's own.
func TestMineOrAllSessions(t *testing.T) {
	responses := installation()
	sessions(responses)
	now := time.Now()
	carol := v1.Principal{ID: "carol", Kind: v1.KindPerson, Name: "carol"}
	responses["GET /v1/spaces/team-a/agents/reviewer/sessions?limit=50&order=active"] = v1.Sessions{Sessions: []v1.Session{
		{Owner: ada, ID: "s1", Agent: "reviewer", Title: "Mine", Sandbox: "awake", CreatedAt: now, ActiveAt: now},
		{Owner: carol, ID: "s5", Agent: "reviewer", Title: "Hers", Sandbox: "asleep", CreatedAt: now.Add(-time.Hour), ActiveAt: now.Add(-time.Hour)}}}
	responses["GET /v1/spaces/team-a/agents/reviewer/sessions?limit=50&mine=true&order=active"] = v1.Sessions{Sessions: []v1.Session{
		{Owner: ada, ID: "s1", Agent: "reviewer", Title: "Mine", Sandbox: "awake", CreatedAt: now, ActiveAt: now}}}
	_, api := serve(t, responses)
	a := open(t, api, "team-a")
	press(t, a, "a", "enter")
	shows(t, a, "2 sessions go on, 1 yours, 1 awake", "everyone's, those that go on", "you", "carol", "Hers", "just now")
	press(t, a, "m")
	shows(t, a, "yours, those that go on")
	if strings.Contains(screenOf(a), "Hers") {
		t.Errorf("the sessions of others, listed as one's own:\n%s", screenOf(a))
	}
	press(t, a, "m")
	press(t, a, "down", "x")
	shows(t, a, "Refused: only the session's owner and the owners of its space end it.")

	owned := team
	owned.Role = "owner"
	responses["GET /v1/spaces"] = v1.Spaces{Spaces: []v1.Space{owned}}
	_, api = serve(t, responses)
	a = open(t, api, "team-a")
	press(t, a, "a", "enter", "down", "x")
	shows(t, a, `End the session "Hers" and delete its sandbox?`)
}

// A form that edits what was replaced since it was read keeps its answers.
func TestSomeoneChangedIt(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("PUT /v1/spaces/team-a/agents/reviewer", refusal{http.StatusPreconditionFailed, v1.Error{Code: "changed", Message: "changed"}})
	a := open(t, api, "team-a")
	press(t, a, "a", "e")
	for range 8 {
		press(t, a, "enter")
	}
	shows(t, a, "Someone changed it since you opened it. esc, then open it again to see their version.", "Change reviewer")
}

// Whoever may create spaces is told how while there are none, and an
// administrator who may not, what makes them.
func TestNoSpaces(t *testing.T) {
	fake, api := serve(t, installation())
	fake.set("GET /v1/spaces", v1.Spaces{Editable: true})
	shows(t, open(t, api, ""), "There are no spaces yet. Create one with aviary spaces create NAME.")
	fake.set("GET /v1/spaces", v1.Spaces{})
	fake.set("GET /v1/me", v1.Me{Principal: v1.Principal{Kind: v1.KindAdmin}, Admin: true})
	shows(t, open(t, api, ""), "Signed in with a master key · administrator", "There are no spaces yet. Declare one with a Space resource.")
}

// A space that the caller lost its role in takes the caller back to the
// spaces.
func TestAccessToASpaceIsLost(t *testing.T) {
	fake, api := serve(t, installation())
	a := open(t, api, "team-a")
	press(t, a, "a")
	fake.set("GET /v1/spaces/team-a/agents", refusal{http.StatusNotFound, v1.Error{Code: "not_found", Message: `no space named "team-a" that you may use`}})
	fake.set("GET /v1/spaces", v1.Spaces{})
	press(t, a, "r")
	shows(t, a, `You no longer have access to "team-a".`, "You have no role in any space")
}
