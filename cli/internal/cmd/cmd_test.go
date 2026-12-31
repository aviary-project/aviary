package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	v1 "aviary/api/v1"
	"aviary/cli/internal/client"
	"aviary/cli/internal/client/idptest"
)

// TestMain keeps the commands from the token file of whoever runs the tests.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "aviary-cmd-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	status := m.Run()
	os.RemoveAll(home)
	os.Exit(status)
}

// The space of the fake API defines the sandbox large, and has a built-in one.
var (
	large = v1.Sandbox{
		Space: "default", Name: "large", Image: "registry.example.com/codex@sha256:0123", UpdatedAt: time.UnixMicro(1733480000123456),
		Resources: v1.SandboxResources{Limits: v1.SandboxLimits{CPU: "4", Memory: "8Gi"}},
	}
	builtin = v1.Sandbox{
		Space: "default", Name: "opencode", Builtin: true, Image: "registry.example.com/opencode@sha256:4567",
		Resources: v1.SandboxResources{Limits: v1.SandboxLimits{CPU: "500m", Memory: "4Gi"}},
	}
)

// booted is when the sandbox of the session s1 booted.
var booted = time.UnixMicro(1733480000123456).UTC()

// registry is a fake API that keeps what it is sent, the queries of the
// lists that it is asked for, and the conditions of the last PUT.
type registry struct {
	mu              sync.Mutex
	sent            map[string]json.RawMessage
	asked           map[string]string
	matched, unless string
}

func (r *registry) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if request.Method == http.MethodGet {
		r.mu.Lock()
		if r.asked != nil {
			r.asked[request.URL.Path] = request.URL.RawQuery
		}
		r.mu.Unlock()
	}
	if held := strings.HasPrefix(request.URL.Path, "/v1/spaces/default/"); held && request.Method == http.MethodPut {
		body, _ := io.ReadAll(request.Body)
		r.mu.Lock()
		r.sent[request.URL.Path] = body
		r.matched, r.unless = request.Header.Get("If-Match"), request.Header.Get("If-None-Match")
		r.mu.Unlock()
		w.Write(body)
		return
	}
	switch request.Method + " " + request.URL.Path {
	case "PUT /v1/spaces/team-b":
		if request.Header.Get("If-None-Match") != "*" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(v1.Space{Name: "team-b"})
	case "DELETE /v1/spaces/team-b":
		w.WriteHeader(http.StatusNoContent)
	case "GET /v1/spaces":
		json.NewEncoder(w).Encode(v1.Spaces{Spaces: []v1.Space{{Name: "default"}, {Name: "team-a"}}})
	case "GET /v1/spaces/default/model-providers", "GET /v1/spaces/team-a/model-providers", "GET /v1/spaces/team-b/model-providers":
		json.NewEncoder(w).Encode(v1.Providers{Providers: []v1.Provider{
			{Name: "models", URL: "https://models.example.com/v1", APIKey: &v1.Credential{Secret: &v1.Secret{Stored: true}}},
		}})
	case "GET /v1/spaces/default/agents/reviewer":
		json.NewEncoder(w).Encode(v1.Agent{
			Space: "default", Name: "reviewer", Sandbox: "opencode", Provider: "models", Model: "a-model", UpdatedAt: time.UnixMicro(1733480000123456),
			Examples: []string{"Say hello"}, Look: "wren",
		})
	case "GET /v1/spaces/default/sandboxes":
		json.NewEncoder(w).Encode(v1.Sandboxes{Sandboxes: []v1.Sandbox{large, builtin}})
	case "GET /v1/spaces/default/sandboxes/opencode":
		json.NewEncoder(w).Encode(builtin)
	case "GET /v1/spaces/default/sandboxes/large":
		json.NewEncoder(w).Encode(large)
	case "GET /v1/spaces/default/agents/reviewer/sessions", "GET /v1/spaces/default/sessions", "GET /v1/spaces/team-a/sessions":
		json.NewEncoder(w).Encode(v1.Sessions{Sessions: []v1.Session{
			{ID: "s1", Owner: v1.Principal{ID: "ada", Kind: v1.KindPerson, Name: "Ada"}},
		}})
	case "GET /v1/sessions/s1":
		json.NewEncoder(w).Encode(v1.Session{ID: "s1", ActiveAt: time.UnixMicro(1733480000123456).UTC()})
	case "GET /v1/sessions/s1/sandbox", "PUT /v1/sessions/s1/sandbox", "POST /v1/sessions/s1/sandbox/restart":
		made := v1.MadeSandbox{Name: "opencode", Resources: v1.SandboxResources{Limits: v1.SandboxLimits{CPU: "1500m", Memory: "4Gi"}}}
		sandbox := v1.SessionSandbox{Resources: v1.SandboxResources{Limits: v1.SandboxLimits{CPU: "3"}}, Current: &made, Next: &made, BootedAt: &booted}
		if request.Method == http.MethodPut {
			body, _ := io.ReadAll(request.Body)
			r.mu.Lock()
			r.sent[request.URL.Path] = body
			r.mu.Unlock()
			json.Unmarshal(body, &sandbox)
			sandbox.Next = &v1.MadeSandbox{Name: "opencode", Resources: sandbox.Resources}
		}
		json.NewEncoder(w).Encode(sandbox)
	case "PUT /v1/sessions/s1":
		body, _ := io.ReadAll(request.Body)
		r.mu.Lock()
		r.sent[request.URL.Path] = body
		r.mu.Unlock()
		var session v1.Session
		json.Unmarshal(body, &session)
		session.ID = "s1"
		json.NewEncoder(w).Encode(session)
	default:
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"code": "not_found", "message": "no such resource"}`))
	}
}

// body returns what the API was last sent at the path.
func (r *registry) body(path string) json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sent[path]
}

// run runs the command with the arguments against the API, and returns its
// output.
func run(t *testing.T, api string, args ...string) (string, error) {
	t.Helper()
	command := root()
	var out bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&out)
	command.SetArgs(append([]string{"--server", api}, args...))
	err := command.Execute()
	return out.String(), err
}

// The command tells which release it is of, for which it needs no API.
func TestVersion(t *testing.T) {
	if out, err := run(t, "", "--version"); err != nil || out != "aviary version dev\n" {
		t.Errorf("--version prints %q, %v", out, err)
	}
}

// create registers what the flags or a file give under the name, in the space
// default without another, unless there is one of the name.
func TestRegistering(t *testing.T) {
	fake := &registry{sent: map[string]json.RawMessage{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	t.Setenv("AVIARY_SPACE", "")
	const providers = "/v1/spaces/default/model-providers/"
	directory := t.TempDir()
	key, token := filepath.Join(directory, "key"), filepath.Join(directory, "token")
	os.WriteFile(key, []byte("sk-a-key\n"), 0o600)
	os.WriteFile(token, []byte("Bearer secret\n"), 0o600)

	if _, err := run(t, server.URL, "providers", "create", "models", "--url", "https://models.example.com/v1",
		"--api-key-file", key, "--header-file", "X-Token="+token, "--header", "X-Tenant=acme"); err != nil {
		t.Fatal(err)
	}
	var provider v1.Provider
	json.Unmarshal(fake.body(providers+"models"), &provider)
	if provider.Name != "models" || fake.unless != "*" ||
		!reflect.DeepEqual(provider.APIKey, &v1.Credential{Secret: &v1.Secret{Value: "sk-a-key"}}) || !reflect.DeepEqual(provider.Headers, []v1.Header{
		{Name: "x-tenant", Credential: v1.Credential{Value: "acme"}}, {Name: "x-token", Credential: v1.Credential{Secret: &v1.Secret{Value: "Bearer secret"}}},
	}) {
		t.Errorf("provider sent = %s, want the key and x-token as secrets and x-tenant in plain text", fake.body(providers+"models"))
	}

	out, err := run(t, server.URL, "agents", "create", "a", "--display-name", "An agent", "--sandbox", "opencode", "--provider", "models",
		"--model", "a-model", "--mcp", "files", "--mcp", "search", "--example", "Review this, please", "--example", "Say hello", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var agent v1.Agent
	json.Unmarshal(fake.body("/v1/spaces/default/agents/a"), &agent)
	if agent.Name != "a" || agent.DisplayName != "An agent" || agent.Sandbox != "opencode" || agent.Provider != "models" || strings.Join(agent.McpServers, ",") != "files,search" || !strings.Contains(out, `"model": "a-model"`) ||
		!slices.Equal(agent.Examples, []string{"Review this, please", "Say hello"}) {
		t.Errorf("agent sent = %s, output %s", fake.body("/v1/spaces/default/agents/a"), out)
	}

	file := filepath.Join(directory, "server.yaml")
	os.WriteFile(file, []byte("name: time\ntransport: stdio\ncommand: uvx\nargs: [mcp-server-time]\n"), 0o600)
	if _, err := run(t, server.URL, "mcp", "create", "clock", "-f", file); err != nil {
		t.Fatal(err)
	}
	if sent := string(fake.body("/v1/spaces/default/mcp-servers/clock")); !strings.Contains(sent, `"args":["mcp-server-time"]`) || !strings.Contains(sent, `"name":"clock"`) {
		t.Errorf("server sent = %s", sent)
	}
	os.WriteFile(file, []byte("name: time\nport: 1\n"), 0o600)
	if _, err := run(t, server.URL, "mcp", "create", "clock", "-f", file); err == nil {
		t.Error("a file with a field that a server does not have was taken")
	}

	if _, err := run(t, server.URL, "providers", "create", "stored", "--url", "https://models.example.com/v1",
		"--api-key-ref", "vault/openai", "--header-ref", "X-Team=vault/teams/a"); err != nil {
		t.Fatal(err)
	}
	var stored v1.Provider
	json.Unmarshal(fake.body(providers+"stored"), &stored)
	if !reflect.DeepEqual(stored.APIKey, &v1.Credential{StoreRef: &v1.KeyRef{Name: "vault", Key: "openai"}}) ||
		!reflect.DeepEqual(stored.Headers, []v1.Header{{Name: "x-team", Credential: v1.Credential{StoreRef: &v1.KeyRef{Name: "vault", Key: "teams/a"}}}}) {
		t.Errorf("provider sent = %s, want the key and x-team named in the secret store", fake.body(providers+"stored"))
	}
	for _, given := range [][]string{{"--api-key-ref", "vault/openai", "--api-key-file", key}, {"--api-key-ref", "openai"}, {"--header-ref", "x-team=team"}} {
		if _, err := run(t, server.URL, append([]string{"providers", "create", "stored", "--url", "https://models.example.com/v1"}, given...)...); err == nil {
			t.Errorf("a provider with %v was taken", given)
		}
	}

	if _, err := run(t, server.URL, "providers", "create", "gateway", "--url", "https://gateway.example.com/v1", "--user-token"); err != nil {
		t.Fatal(err)
	}
	var gateway v1.Provider
	json.Unmarshal(fake.body(providers+"gateway"), &gateway)
	if gateway.Auth != v1.AuthUserToken || gateway.APIKey != nil {
		t.Errorf("provider sent = %s, want one of the user's token", fake.body(providers+"gateway"))
	}

	if _, err := run(t, server.URL, "sandboxes", "create", "small", "--image", "ghcr.io/example/ours@sha256:89ab", "--cpu", "500m", "--memory", "512Mi"); err != nil {
		t.Fatal(err)
	}
	var sandbox v1.Sandbox
	json.Unmarshal(fake.body("/v1/spaces/default/sandboxes/small"), &sandbox)
	if sandbox.Name != "small" || sandbox.Image != "ghcr.io/example/ours@sha256:89ab" || sandbox.Resources.Limits != (v1.SandboxLimits{CPU: "500m", Memory: "512Mi"}) {
		t.Errorf("sandbox sent = %s", fake.body("/v1/spaces/default/sandboxes/small"))
	}
	if _, err := run(t, server.URL, "sandboxes", "update", "large", "--memory", "16Gi"); err != nil {
		t.Fatal(err)
	}
	sandbox = v1.Sandbox{}
	json.Unmarshal(fake.body("/v1/spaces/default/sandboxes/large"), &sandbox)
	if sandbox.Image != large.Image || sandbox.Resources.Limits != (v1.SandboxLimits{CPU: "4", Memory: "16Gi"}) {
		t.Errorf("sandbox sent = %s, want only its memory changed", fake.body("/v1/spaces/default/sandboxes/large"))
	}
	if _, err := run(t, server.URL, "sandboxes", "update", "opencode", "--memory", "8Gi"); err == nil || !strings.Contains(err.Error(), "opencode is built in") {
		t.Errorf("a built-in sandbox is changed: %v", err)
	}
	if out, err := run(t, server.URL, "sandboxes", "list"); err != nil || strings.Join(strings.Fields(out), " ") != "NAME CPU MEMORY BUILT-IN DECLARED IMAGE "+
		"large 4 8Gi - - registry.example.com/codex@sha256:0123 opencode 500m 4Gi yes - registry.example.com/opencode@sha256:4567" {
		t.Errorf("the sandboxes are listed as\n%s%v", out, err)
	}

	if _, err := run(t, server.URL, "agents", "create", "--sandbox", "opencode"); err == nil {
		t.Error("an agent without a name was taken")
	}
	if _, err := run(t, server.URL, "providers", "list", "-o", "xml"); err == nil {
		t.Error("an output format that does not exist was taken")
	}
}

// sessions update gives a session the title of --title, which it needs.
// The commands' token is renewed ahead of time while the person has work.
func TestTheTokenLastsForWork(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(v1.Me{Working: r.URL.Path == "/v1/me"})
	}))
	defer api.Close()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("a-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := &options{server: api.URL, tokenFile: file}
	_, stop, err := o.connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if working, err := o.sender.(*client.Bearer).Working(t.Context()); err != nil || !working {
		t.Errorf("the person has work: %v, %v", working, err)
	}
}

func TestTitlingASession(t *testing.T) {
	fake := &registry{sent: map[string]json.RawMessage{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	title := func() string {
		var session v1.Session
		json.Unmarshal(fake.body("/v1/sessions/s1"), &session)
		return session.Title
	}
	out, err := run(t, server.URL, "sessions", "update", "s1", "--title", "Release notes")
	if err != nil || title() != "Release notes" || !strings.Contains(out, "Release notes") {
		t.Errorf("sessions update --title: %q, %v, sent the title %q", out, err, title())
	}
	if _, err := run(t, server.URL, "sessions", "update", "s1"); err == nil || !strings.Contains(err.Error(), "--title") {
		t.Errorf("sessions update without --title: %v", err)
	}
}

// resize changes only the limits of the session's own that its flags give, and restart
// tells what the sandbox is made of by then.
func TestTheSandboxOfASession(t *testing.T) {
	fake := &registry{sent: map[string]json.RawMessage{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	since := booted.Local().Format(time.DateTime)
	row := func(out, when string) []string {
		for line := range strings.Lines(out) {
			if rest, found := strings.CutPrefix(line, when); found {
				return strings.Fields(rest)
			}
		}
		return nil
	}
	for _, test := range []struct {
		flags []string
		sent  v1.SandboxLimits
	}{
		{[]string{"--memory", "8Gi"}, v1.SandboxLimits{CPU: "3", Memory: "8Gi"}},
		{[]string{"--cpu", "", "--memory", "8Gi"}, v1.SandboxLimits{Memory: "8Gi"}},
	} {
		out, err := run(t, server.URL, append([]string{"sessions", "resize", "s1"}, test.flags...)...)
		if err != nil {
			t.Fatal(test.flags, err)
		}
		var sent v1.SessionSandbox
		if json.Unmarshal(fake.body("/v1/sessions/s1/sandbox"), &sent); sent.Resources.Limits != test.sent {
			t.Errorf("resize %q sent %+v, want %+v", test.flags, sent.Resources.Limits, test.sent)
		}
		if now := row(out, "now"); !slices.Equal(now, append([]string{"opencode", "1500m", "4Gi"}, strings.Fields(since)...)) || row(out, "after a restart") == nil {
			t.Errorf("resize %q prints\n%s", test.flags, out)
		}
	}
	if _, err := run(t, server.URL, "sessions", "resize", "s1"); err == nil || !strings.Contains(err.Error(), "--cpu") {
		t.Errorf("resize without a size: %v", err)
	}
	out, err := run(t, server.URL, "sessions", "restart", "s1")
	if err != nil || row(out, "now") == nil || strings.Contains(out, "after a restart") {
		t.Errorf("restart prints\n%s%v", out, err)
	}
}

// update reads the resource, and replaces it with what its flags change only
// if no one replaced it meanwhile.
func TestUpdatingWhatWasRead(t *testing.T) {
	fake := &registry{sent: map[string]json.RawMessage{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	t.Setenv("AVIARY_SPACE", "")
	const path = "/v1/spaces/default/agents/reviewer"
	if _, err := run(t, server.URL, "agents", "update", "reviewer", "--display-name", "Renamed"); err != nil {
		t.Fatal(err)
	}
	sent := fake.body(path)
	var agent v1.Agent
	json.Unmarshal(sent, &agent)
	fake.mu.Lock()
	matched := fake.matched
	fake.mu.Unlock()
	if agent.Name != "reviewer" || agent.DisplayName != "Renamed" || agent.Model != "a-model" || matched != `"1733480000123456"` {
		t.Errorf("agent sent = %s with If-Match %q, want the agent as read, with the display name and its version", sent, matched)
	}
	if !slices.Equal(agent.Examples, []string{"Say hello"}) || agent.Look != "wren" {
		t.Errorf("agent sent = %s, want its examples and look as read", sent)
	}
	if _, err := run(t, server.URL, "agents", "update", "reviewer", "--example", ""); err != nil {
		t.Fatal(err)
	}
	var cleared v1.Agent
	json.Unmarshal(fake.body(path), &cleared)
	if len(cleared.Examples) != 0 || cleared.Look != "wren" {
		t.Errorf("agent sent = %s, want no examples", fake.body(path))
	}
}

// A file that tells its version, as get -o yaml writes it, replaces only that, and
// one of another space than the command's is refused.
func TestUpdatingFromAFile(t *testing.T) {
	fake := &registry{sent: map[string]json.RawMessage{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	t.Setenv("AVIARY_SPACE", "")
	out, err := run(t, server.URL, "agents", "get", "reviewer", "-o", "yaml")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "reviewer.yaml")
	update := func(content string) error {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := run(t, server.URL, "agents", "update", "reviewer", "-f", file)
		return err
	}
	written := regexp.MustCompile(`(?m)^updated_at: .*\n`)
	for content, version := range map[string]string{
		written.ReplaceAllString(out, "updated_at: \"2024-12-01T00:00:00Z\"\n"): v1.ETag(time.Date(2024, 12, 1, 0, 0, 0, 0, time.UTC)),
		written.ReplaceAllString(out, ""):                                       `"1733480000123456"`,
	} {
		if err := update(content); err != nil || fake.matched != version {
			t.Errorf("update from %s: %v, with If-Match %s, want %s", content, err, fake.matched, version)
		}
	}
	if err := update(strings.Replace(out, "space: default", "space: team-b", 1)); err == nil || !strings.Contains(err.Error(), "pass --space team-b") {
		t.Errorf("update from a file of another space: %v, want it refused", err)
	}
}

// sessions list shows whose each session is, lists only the caller's own
// with --mine, those that were active last first with --order active, and
// those of all the agents of the space without an agent.
func TestListingSessions(t *testing.T) {
	fake := &registry{sent: map[string]json.RawMessage{}, asked: map[string]string{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	t.Setenv("AVIARY_SPACE", "")
	query := func(path string) string {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.asked[path]
	}
	const agent = "/v1/spaces/default/agents/reviewer/sessions"
	if out, err := run(t, server.URL, "sessions", "list", "reviewer"); err != nil || query(agent) != "limit=20" || !strings.Contains(out, "Ada") {
		t.Errorf("sessions list: %q, %v, asked for %q", out, err, query(agent))
	}
	if _, err := run(t, server.URL, "sessions", "list", "reviewer", "--mine"); err != nil || query(agent) != "limit=20&mine=true" {
		t.Errorf("sessions list --mine: %v, asked for %q", err, query(agent))
	}
	// The page after a session by activity begins where it was active last.
	if _, err := run(t, server.URL, "sessions", "list", "reviewer", "--order", "active", "--before", "s1"); err != nil ||
		query(agent) != "before=2024-12-06T10%3A13%3A20.123456Z%2Cs1&limit=20&order=active" {
		t.Errorf("sessions list --order active --before: %v, asked for %q", err, query(agent))
	}
	if _, err := run(t, server.URL, "sessions", "list", "--space", "team-a", "--order", "active"); err != nil ||
		query("/v1/spaces/team-a/sessions") != "limit=20&order=active" {
		t.Errorf("sessions list --space: %v, asked for %q", err, query("/v1/spaces/team-a/sessions"))
	}
	if _, err := run(t, server.URL, "sessions", "list"); err != nil || query("/v1/spaces/default/sessions") != "limit=20" {
		t.Errorf("sessions list without an agent or a space: %v, asked for %q", err, query("/v1/spaces/default/sessions"))
	}
}

// spaces create asks for a space that there is not yet, and shows it.
func TestSpaces(t *testing.T) {
	server := httptest.NewServer(&registry{})
	defer server.Close()
	if out, err := run(t, server.URL, "spaces", "create", "team-b"); err != nil || !strings.Contains(out, "team-b") {
		t.Errorf("spaces create: %q, %v", out, err)
	}
	if out, err := run(t, server.URL, "spaces", "delete", "team-b"); err != nil || out != "deleted team-b\n" {
		t.Errorf("spaces delete: %q, %v", out, err)
	}
}

// A member is created only if there is none of the name, and update changes the one
// that there is. Without a space, that is in the space default.
func TestMembers(t *testing.T) {
	var sent v1.Member
	var path, unless, as string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.EscapedPath()
		member := v1.Member{Group: "team-a", Role: "user", UpdatedAt: time.Unix(1, 0)}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			sent, unless, as = v1.Member{}, r.Header.Get("If-None-Match"), r.Header.Get("If-Match")
			json.NewDecoder(r.Body).Decode(&sent)
			member = sent
			member.Declared, member.Person = false, &v1.Principal{Name: "Ada Kim"}
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(path, "/none") {
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(v1.Error{Code: "not_found", Message: "no such resource"})
			return
		}
		if strings.HasSuffix(path, "/members") {
			json.NewEncoder(w).Encode(v1.Members{Members: []v1.Member{member}})
			return
		}
		json.NewEncoder(w).Encode(member)
	}))
	defer server.Close()
	t.Setenv("AVIARY_SPACE", "")

	out, err := run(t, server.URL, "members", "create", "users/ada.kim", "--role", "owner")
	if err != nil || path != "/v1/spaces/default/members/users/ada.kim" || unless != "*" || sent.Role != "owner" || sent.User != "ada.kim" || sent.Group != "" ||
		!strings.Contains(out, "users/ada.kim") || !strings.Contains(out, "Ada Kim") {
		t.Errorf("create: %q, %v, sent %+v to %s unless %q", out, err, sent, path, unless)
	}
	// Some providers name a group by its path.
	if _, err := run(t, server.URL, "--space", "team-a", "members", "update", "groups//platform/team-a", "--role", "editor"); err != nil ||
		path != "/v1/spaces/team-a/members/groups/%2Fplatform%2Fteam-a" || as == "" || sent.Role != "editor" || sent.Group != "/platform/team-a" || sent.User != "" {
		t.Errorf("update: %v, sent %+v to %s, if it is %q", err, sent, path, as)
	}
	// A member as get shows it, whom a resource declares.
	file := filepath.Join(t.TempDir(), "member.yaml")
	if err := os.WriteFile(file, []byte("group: team-a\nrole: editor\ndeclared: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, server.URL, "members", "create", "users/kai", "-f", file); err != nil || sent.User != "kai" || sent.Group != "" || sent.Role != "editor" || strings.Contains(out, "yes") {
		t.Errorf("create a copy of a declared member: %q, %v, sent %+v, want it not declared", out, err, sent)
	}
	sent = v1.Member{}
	if _, err := run(t, server.URL, "members", "update", "groups/none", "--role", "user"); err == nil || sent.Role != "" {
		t.Errorf("update of a member who is not: %v, sent %+v, want an error and no request", err, sent)
	}
	for _, name := range []string{"ada", "teams/a", "users/", "groups"} {
		path = ""
		if _, err := run(t, server.URL, "members", "get", name); err == nil || !strings.Contains(err.Error(), "groups/NAME") || path != "" {
			t.Errorf("get %q: %v, asked for %q, want how to name a member", name, err, path)
		}
	}
	if out, err := run(t, server.URL, "members", "list"); err != nil || !strings.Contains(out, "groups/team-a") {
		t.Errorf("list: %q, %v", out, err)
	}
	if out, err := run(t, server.URL, "members", "delete", "groups/team-a"); err != nil || out != "deleted groups/team-a\n" {
		t.Errorf("delete: %q, %v", out, err)
	}
}

// The commands for keys write a key once, alone in a table's place, and give one that
// they make an end.
func TestKeys(t *testing.T) {
	const secret = "avk_the-key-itself"
	kept := v1.Key{
		ID: "k1", Space: "default", Name: "slack-bot", Role: "user", Agents: []string{"reviewer"},
		SecretInfo: v1.SecretInfo{Begins: "avk_3fK9", ExpiresAt: new(time.Now().Add(time.Hour).UTC())}, UpdatedAt: time.Unix(1, 0),
	}
	var sent v1.Key
	var rotation v1.KeyRotation
	var path string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path = r.URL.RequestURI()
		answer := kept
		switch r.Method + " " + r.URL.Path {
		case "PUT /v1/spaces/default/keys/slack-bot":
			sent = v1.Key{}
			json.NewDecoder(r.Body).Decode(&sent)
			answer = sent
			if r.Header.Get("If-None-Match") != "" {
				answer.Secret = secret
			}
		case "POST /v1/spaces/default/keys/slack-bot/rotate":
			rotation = v1.KeyRotation{}
			json.NewDecoder(r.Body).Decode(&rotation)
			answer.Secret = secret
		case "GET /v1/spaces/default/keys", "GET /v1/keys":
			json.NewEncoder(w).Encode(v1.Keys{Keys: []v1.Key{kept}})
			return
		case "DELETE /v1/spaces/default/keys/slack-bot":
			w.WriteHeader(http.StatusNoContent)
			return
		}
		json.NewEncoder(w).Encode(answer)
	}))
	defer server.Close()
	t.Setenv("AVIARY_SPACE", "")
	in := func(days int, at *time.Time) bool {
		return at != nil && time.Until(*at).Round(24*time.Hour) == time.Duration(days)*24*time.Hour
	}

	command := root()
	var out, notes bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&notes)
	command.SetArgs([]string{"--server", server.URL, "keys", "create", "slack-bot", "--role", "user", "--agent", "reviewer", "--agent", "triage"})
	if err := command.Execute(); err != nil || out.String() != secret+"\n" || notes.Len() == 0 {
		t.Errorf("create writes %q, and next to it %q, %v, want the key alone", out.String(), notes.String(), err)
	}
	if sent.Role != "user" || !slices.Equal(sent.Agents, []string{"reviewer", "triage"}) || !in(90, sent.ExpiresAt) {
		t.Errorf("create sent %+v, want it to expire in 90 days", sent)
	}
	if out, err := run(t, server.URL, "keys", "create", "slack-bot", "--role", "editor", "--expires", "never", "-o", "json"); err != nil || sent.ExpiresAt != nil ||
		!strings.Contains(out, `"secret": "`+secret+`"`) {
		t.Errorf("create in JSON: %q, %v, sent %+v", out, err, sent)
	}
	file := filepath.Join(t.TempDir(), "key.yaml")
	if err := os.WriteFile(file, []byte("role: user\nmax_active_sessions: 5\nexpires_at: 2099-01-01T00:00:00Z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, server.URL, "keys", "create", "slack-bot", "-f", file); err != nil || sent.MaxActiveSessions != 5 || sent.ExpiresAt.Year() != 2099 {
		t.Errorf("create from a file: %v, sent %+v", err, sent)
	}
	if _, err := run(t, server.URL, "keys", "create", "slack-bot", "--role", "user", "--expires", "soon"); err == nil || !strings.Contains(err.Error(), "90d") {
		t.Errorf("create with --expires soon: %v, want what it takes", err)
	}

	// What an update does not give stays, and an empty name, as of a variable that is not
	// set, lets no key use all agents.
	if out, err := run(t, server.URL, "keys", "update", "slack-bot", "--max-active-sessions", "3"); err != nil || sent.MaxActiveSessions != 3 ||
		!slices.Equal(sent.Agents, kept.Agents) || !sent.ExpiresAt.Equal(*kept.ExpiresAt) || !strings.Contains(out, "avk_3fK9") {
		t.Errorf("update: %q, %v, sent %+v", out, err, sent)
	}
	if _, err := run(t, server.URL, "keys", "update", "slack-bot", "--all-agents"); err != nil || sent.Agents != nil {
		t.Errorf("update for all agents: %v, sent %+v", err, sent)
	}
	// The API refuses an empty list, which the command must not leave out.
	if err := os.WriteFile(file, []byte("role: user\nagents: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"create", "update"} {
		sent = v1.Key{}
		if _, err := run(t, server.URL, "keys", change, "slack-bot", "-f", file); err != nil || sent.Agents == nil {
			t.Errorf("%s from a file with no agents in its list: %v, sent %+v, want the empty list", change, err, sent)
		}
	}
	for _, change := range []string{"create", "update"} {
		sent = v1.Key{}
		if _, err := run(t, server.URL, "keys", change, "slack-bot", "--role", "user", "--agent", ""); err == nil || sent.Role != "" {
			t.Errorf("%s with an empty agent: %v, sent %+v, want an error and no request", change, err, sent)
		}
	}
	if _, err := run(t, server.URL, "keys", "update", "slack-bot", "--expires", "never"); err == nil {
		t.Error("an update takes --expires")
	}

	if out, err := run(t, server.URL, "keys", "rotate", "slack-bot"); err != nil || !strings.HasSuffix(out, secret+"\n") || rotation.EndNow || !in(90, rotation.ExpiresAt) {
		t.Errorf("rotate: %q, %v, sent %+v", out, err, rotation)
	}
	if _, err := run(t, server.URL, "keys", "rotate", "slack-bot", "--end-now", "--expires", "2099-03-31"); err != nil || !rotation.EndNow ||
		rotation.ExpiresAt.Local().Format(time.DateTime) != "2099-03-31 00:00:00" {
		t.Errorf("rotate and end now: %v, sent %+v", err, rotation)
	}
	// Only how a key begins that was given whole is sent.
	for _, args := range [][]string{{"list"}, {"get", "slack-bot"}, {"find", "avk_3fK9mVbN8sLrT4wYcE1h"}} {
		if out, err := run(t, server.URL, append([]string{"keys"}, args...)...); err != nil || !strings.Contains(out, "slack-bot") || !strings.Contains(out, "avk_3fK9") ||
			!strings.Contains(out, "reviewer") {
			t.Errorf("keys %v: %q, %v", args, out, err)
		}
	}
	if path != "/v1/keys?limit=20&q=avk_3fK9" {
		t.Errorf("find asks for %s", path)
	}
	if out, err := run(t, server.URL, "keys", "delete", "slack-bot"); err != nil || out != "deleted slack-bot\n" {
		t.Errorf("delete: %q, %v", out, err)
	}
}

// The commands for personal tokens write one once, alone in a table's place, and revoke
// one's own by its name and anyone's by its ID.
func TestTokens(t *testing.T) {
	const secret = "avp_the-token-itself"
	kept := v1.Token{ID: "t1", Name: "laptop", Role: "user", SecretInfo: v1.SecretInfo{Begins: "avp_Hc4e"}}
	var sent v1.Token
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		asked = append(asked, r.Method+" "+r.URL.RequestURI())
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/me/tokens":
			sent = v1.Token{}
			json.NewDecoder(r.Body).Decode(&sent)
			made := kept
			made.Secret = secret
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(made)
		case "GET /v1/me/tokens":
			json.NewEncoder(w).Encode(v1.Tokens{Tokens: []v1.Token{kept}})
		case "GET /v1/tokens":
			found := kept
			found.Person, found.Paused = &v1.Principal{Name: "Ada Kim"}, true
			json.NewEncoder(w).Encode(v1.Tokens{Tokens: []v1.Token{found}})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	command := root()
	var out, notes bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&notes)
	command.SetArgs([]string{"--server", server.URL, "tokens", "create", "laptop"})
	if err := command.Execute(); err != nil || out.String() != secret+"\n" || notes.Len() == 0 {
		t.Errorf("create writes %q, and next to it %q, %v, want the token alone", out.String(), notes.String(), err)
	}
	if sent.Name != "laptop" || sent.Role != "user" || sent.ExpiresAt == nil || time.Until(*sent.ExpiresAt).Round(24*time.Hour) != 90*24*time.Hour {
		t.Errorf("create sent %+v, want a user's for 90 days", sent)
	}
	for _, test := range []struct {
		args []string
		want []string
	}{
		{[]string{"list"}, []string{"laptop", "avp_Hc4e", "never"}},
		{[]string{"find", "avp_Hc4e"}, []string{"t1", "Ada Kim", "laptop", "paused"}},
		{[]string{"delete", "laptop"}, []string{"deleted laptop"}},
		{[]string{"delete", "--id", "t1"}, []string{"deleted t1"}},
	} {
		out, err := run(t, server.URL, append([]string{"tokens"}, test.args...)...)
		if err != nil || slices.ContainsFunc(test.want, func(text string) bool { return !strings.Contains(out, text) }) {
			t.Errorf("tokens %v: %q, %v, want %v", test.args, out, err, test.want)
		}
	}
	if want := []string{"POST /v1/me/tokens", "GET /v1/me/tokens", "GET /v1/tokens?limit=20&q=avp_Hc4e", "DELETE /v1/me/tokens/laptop", "DELETE /v1/tokens/t1"}; !slices.Equal(asked, want) {
		t.Errorf("the commands ask for %v, want %v", asked, want)
	}
	for _, wrong := range [][]string{
		{"delete"}, {"delete", "laptop", "--id", "t1"}, {"delete", "laptop", "phone", "--id", "t1"}, {"delete", "laptop", "phone"}, {"create", "laptop", "--expires", "soon"},
	} {
		if out, err := run(t, server.URL, append([]string{"tokens"}, wrong...)...); err == nil {
			t.Errorf("tokens %v: %q, want an error", wrong, out)
		}
	}
}

// The commands for secret stores work in one space too, send the token of a file as
// a secret, and tell why a store cannot be read.
func TestSecretStores(t *testing.T) {
	var sent v1.SecretStore
	var asked string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		from := v1.SecretStore{Name: "vault", UpdatedAt: time.Unix(1, 0), Vault: v1.VaultSecret{
			Address: "https://vault.example.com", Mount: "secret", Path: "team-a", Token: &v1.Credential{Secret: &v1.Secret{Stored: true}},
		}}
		switch {
		case r.Method == http.MethodPost:
			json.NewEncoder(w).Encode(v1.SecretStoreCheck{Reason: "permission denied"})
			return
		case r.Method == http.MethodPut:
			sent = v1.SecretStore{}
			json.NewDecoder(r.Body).Decode(&sent)
		case strings.HasSuffix(r.URL.Path, "/secret-stores"):
			json.NewEncoder(w).Encode(v1.SecretStores{SecretStores: []v1.SecretStore{from}})
			return
		}
		json.NewEncoder(w).Encode(from)
	}))
	defer server.Close()
	t.Setenv("AVIARY_SPACE", "")
	token := filepath.Join(t.TempDir(), "token")
	os.WriteFile(token, []byte("a-token\n"), 0o600)

	if _, err := run(t, server.URL, "secret-stores", "create", "vault", "--address", "https://vault.example.com", "--path", "team-a", "--token-file", token); err != nil ||
		asked != "PUT /v1/spaces/default/secret-stores/vault" || !reflect.DeepEqual(sent.Vault, v1.VaultSecret{
		Address: "https://vault.example.com", Path: "team-a", Token: &v1.Credential{Secret: &v1.Secret{Value: "a-token"}},
	}) {
		t.Errorf("create: %v, sent %+v with %s", err, sent, asked)
	}
	if _, err := run(t, server.URL, "secret-stores", "update", "vault", "--path", "team-b"); err != nil || sent.Vault.Path != "team-b" ||
		sent.Vault.Address != "https://vault.example.com" || !sent.Vault.Token.Secret.Stored {
		t.Errorf("update: %v, sent %+v", err, sent)
	}
	// What a command shows is what the API answers, which has no token.
	for _, verb := range []string{"create", "update"} {
		if out, err := run(t, server.URL, "-o", "yaml", "secret-stores", verb, "vault", "--path", "team-a", "--token-file", token); err != nil ||
			strings.Contains(out, "a-token") || !strings.Contains(out, "stored: true") {
			t.Errorf("%s shows %q, %v, want the store without its token", verb, out, err)
		}
	}
	if out, err := run(t, server.URL, "secret-stores", "list"); err != nil || !strings.Contains(out, "https://vault.example.com") {
		t.Errorf("list: %q, %v", out, err)
	}
	if _, err := run(t, server.URL, "--space", "team-a", "secret-stores", "check", "vault"); err == nil || !strings.Contains(err.Error(), "permission denied") ||
		asked != "POST /v1/spaces/team-a/secret-stores/vault/check" {
		t.Errorf("check: %v with %s, want why the store cannot be read", err, asked)
	}
}

// --space or $AVIARY_SPACE names the space that commands work in, which is default
// without either.
func TestTheSpace(t *testing.T) {
	fake := &registry{asked: map[string]string{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	for _, test := range []struct{ flag, environment, want string }{
		{"", "", "default"}, {"team-a", "", "team-a"}, {"", "team-b", "team-b"}, {"team-a", "team-b", "team-a"},
	} {
		clear(fake.asked)
		t.Setenv("AVIARY_SPACE", test.environment)
		_, err := run(t, server.URL, "--space", test.flag, "providers", "list")
		if _, asked := fake.asked["/v1/spaces/"+test.want+"/model-providers"]; err != nil || !asked {
			t.Errorf("a list with --space %q and $AVIARY_SPACE %q: %v, asked for %v, want %s", test.flag, test.environment, err, fake.asked, test.want)
		}
	}
	out, err := run(t, server.URL, "spaces", "list")
	if err != nil || !strings.Contains(out, "team-a") {
		t.Errorf("spaces list: %q, %v", out, err)
	}
}

// With --token-file or $AVIARY_TOKEN_FILE, each request carries the token in
// the file, read anew for each.
func TestSigningIn(t *testing.T) {
	var mu sync.Mutex
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		mu.Lock()
		sent = append(sent, request.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v1.Me{
			Principal: v1.Principal{Kind: v1.KindPerson, Name: "alice"}, Issuer: "https://idp.example.com", Subject: "a-1", User: "alice.lee", Groups: []string{"leads", "team-a"},
			Roles: map[string]string{"team-b": "user", "team-a": "editor"},
		})
	}))
	defer server.Close()
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		return sent[len(sent)-1]
	}
	t.Setenv("AVIARY_TOKEN_FILE", "")
	file := filepath.Join(t.TempDir(), "token")

	if out, err := run(t, server.URL, "whoami"); err != nil || last() != "" || !strings.Contains(out, "alice") || !strings.Contains(out, "team-a=editor,team-b=user") || !strings.Contains(out, "alice.lee") || !strings.Contains(out, "leads,team-a") {
		t.Errorf("whoami without a token file: %q, %v, sent %q", out, err, last())
	}
	os.WriteFile(file, []byte("first\n"), 0o600)
	if _, err := run(t, server.URL, "--token-file", file, "whoami"); err != nil || last() != "Bearer first" {
		t.Errorf("whoami with --token-file: %v, sent %q", err, last())
	}
	os.WriteFile(file, []byte("second"), 0o600)
	t.Setenv("AVIARY_TOKEN_FILE", file)
	if _, err := run(t, server.URL, "whoami", "-o", "json"); err != nil || last() != "Bearer second" {
		t.Errorf("whoami with $AVIARY_TOKEN_FILE: %v, sent %q", err, last())
	}
	if _, err := run(t, server.URL, "--token-file", file+".missing", "whoami"); err == nil {
		t.Error("a token file that does not exist was taken")
	}
}

// Through the cluster of an installation without an identity provider, the command
// sends its master key, whatever token of another installation's is left in the
// default file. It does not take the key where people sign in, nor in place of a
// credential that the person gave.
func TestTheMasterKey(t *testing.T) {
	const jwt, key, master = "header.claims.signature", "avk_a-key-that-the-person-has", "avm_the-master-key"
	var told v1.Auth
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/v1/auth" {
			json.NewEncoder(w).Encode(told)
			return
		}
		json.NewEncoder(w).Encode(v1.Me{Principal: v1.Principal{Name: request.Header.Get("Authorization")}})
	}))
	defer server.Close()
	secret := func(context.Context) (string, error) { return master, nil }
	provider := []v1.Issuer{{Name: "Example", URL: "https://idp.example.com"}}
	for name, test := range map[string]struct {
		issuers     []v1.Issuer
		kept, given string
		masterKey   func(context.Context) (string, error)
		want        string
	}{
		"through the cluster":                          {masterKey: secret, want: master},
		"with a token of an identity provider left":    {masterKey: secret, kept: jwt, want: master},
		"with a key kept":                              {masterKey: secret, kept: key, want: key},
		"with a token given":                           {masterKey: secret, kept: key, given: jwt, want: jwt},
		"where people sign in":                         {masterKey: secret, issuers: provider, kept: jwt, want: jwt},
		"where people sign in, and the person did not": {masterKey: secret, issuers: provider},
		"at an address":                                {kept: jwt, want: jwt},
	} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("AVIARY_TOKEN_FILE", "")
		told = v1.Auth{Issuers: test.issuers}
		o := &options{}
		write := func(file, token string) {
			if token == "" {
				return
			}
			os.MkdirAll(filepath.Dir(file), 0o700)
			if err := os.WriteFile(file, []byte(token+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		write(filepath.Join(home, ".config", "aviary", "token"), test.kept)
		if test.given != "" {
			o.tokenFile = filepath.Join(home, "given")
			write(o.tokenFile, test.given)
		}
		sender, err := o.credential(t.Context(), client.New(server.URL, http.DefaultClient), test.masterKey)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		me, err := client.New(server.URL, &http.Client{Transport: sender}).Me(t.Context())
		if err != nil || strings.TrimPrefix(me.Name, "Bearer ") != test.want {
			t.Errorf("%s: sent %q, %v, want %q", name, me.Name, err, test.want)
		}
	}

	t.Setenv("HOME", t.TempDir())
	told = v1.Auth{}
	denied := func(context.Context) (string, error) { return "", errors.New("secrets is forbidden") }
	if _, err := (&options{}).credential(t.Context(), client.New(server.URL, http.DefaultClient), denied); err == nil ||
		!strings.Contains(err.Error(), "secrets is forbidden") || !strings.Contains(err.Error(), "--token-file") {
		t.Errorf("a kubeconfig that may not read the key: %v, want why, and what to do", err)
	}
}

// login signs in to the identity provider that the API names, and keeps the
// token in the default token file, which the other commands send, and
// logout deletes it.
func TestLoggingIn(t *testing.T) {
	provider := idptest.New(t, true)
	named := true
	var mu sync.Mutex
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, request.Header.Get("Authorization"))
		switch request.URL.Path {
		case "/v1/auth":
			told := v1.Auth{Issuers: []v1.Issuer{{URL: provider.URL}}}
			if named {
				told.CLI = &v1.AuthClient{Issuer: provider.URL, ClientID: idptest.ClientID}
			}
			json.NewEncoder(w).Encode(told)
		case "/v1/me":
			if request.Header.Get("Authorization") == "Bearer avk_revoked" {
				w.WriteHeader(http.StatusUnauthorized)
				json.NewEncoder(w).Encode(v1.Error{Code: "unauthenticated", Message: "the key is revoked"})
				return
			}
			json.NewEncoder(w).Encode(v1.Me{Principal: v1.Principal{Kind: v1.KindPerson, Name: "Ada"}, Issuer: provider.URL, Subject: "ada"})
		}
	}))
	defer server.Close()
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		return sent[len(sent)-1]
	}
	t.Setenv("AVIARY_TOKEN_FILE", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	file := filepath.Join(home, ".config", "aviary", "token")

	out, err := run(t, server.URL, "login")
	if err != nil || !strings.Contains(out, "WDJB-MJHT") || !strings.Contains(out, "Signed in as Ada.") {
		t.Fatalf("login: %q, %v", out, err)
	}
	if kept, err := os.ReadFile(file); err != nil || strings.TrimSpace(string(kept)) != provider.Token() {
		t.Errorf("the token file has %q, %v, want the provider's token", kept, err)
	}
	if _, err := run(t, server.URL, "whoami"); err != nil || last() != "Bearer "+provider.Token() {
		t.Errorf("whoami after login: %v, sent %q", err, last())
	}
	if _, err := run(t, server.URL, "logout"); err != nil {
		t.Fatal(err)
	}
	for _, each := range []string{file, client.RefreshFile(file)} {
		if _, err := os.Stat(each); !os.IsNotExist(err) {
			t.Errorf("%s is left after logout: %v", each, err)
		}
	}
	if _, err := run(t, server.URL, "whoami"); err != nil || last() != "" {
		t.Errorf("whoami after logout: %v, sent %q", err, last())
	}
	// A key takes the place of a token and of what renews it, if the API takes the key.
	if _, err := run(t, server.URL, "login"); err != nil {
		t.Fatal(err)
	}
	with := func(key string) (string, error) {
		command := root()
		var out bytes.Buffer
		command.SetOut(&out)
		command.SetErr(&out)
		command.SetIn(strings.NewReader(key + "\n"))
		command.SetArgs([]string{"--server", server.URL, "login", "--key"})
		err := command.Execute()
		return out.String(), err
	}
	for _, wrong := range []string{"avk_revoked", ""} {
		if out, err := with(wrong); err == nil {
			t.Errorf("login with the key %q: %q, want an error", wrong, out)
		}
		if _, err := os.Stat(client.RefreshFile(file)); err != nil {
			t.Errorf("the token before is gone after a key that was refused: %v", err)
		}
	}
	if out, err := with("avk_a-key"); err != nil || !strings.Contains(out, "Signed in as Ada.") {
		t.Errorf("login with a key: %q, %v", out, err)
	}
	if kept, err := os.ReadFile(file); err != nil || string(kept) != "avk_a-key\n" {
		t.Errorf("the token file has %q, %v, want the key", kept, err)
	}
	if _, err := os.Stat(client.RefreshFile(file)); !os.IsNotExist(err) {
		t.Errorf("the refresh token of the token before is left: %v", err)
	}
	if _, err := run(t, server.URL, "whoami"); err != nil || last() != "Bearer avk_a-key" {
		t.Errorf("whoami with a key: %v, sent %q", err, last())
	}
	mu.Lock()
	named = false
	mu.Unlock()
	if out, err := run(t, server.URL, "login"); err == nil || !strings.Contains(err.Error(), "auth.cli") {
		t.Errorf("login where the installation names no client: %q, %v", out, err)
	}
}
