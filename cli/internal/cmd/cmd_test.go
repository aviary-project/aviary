package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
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

// registry is a fake API that keeps what it is sent, the queries of the
// lists that it is asked for, and the If-Match of the last replacement.
type registry struct {
	mu      sync.Mutex
	sent    map[string]json.RawMessage
	asked   map[string]string
	matched string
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
	case "GET /v1/providers":
		json.NewEncoder(w).Encode(v1.Providers{Providers: []v1.Provider{
			{ID: "01a2-1111", Name: "models", URL: "https://models.example.com/v1", APIKey: &v1.Credential{Secret: &v1.Secret{Stored: true}}},
		}})
	case "GET /v1/mcp-servers":
		json.NewEncoder(w).Encode(v1.McpServers{McpServers: []v1.McpServer{
			{ID: "01a2-2222", Name: "files", Transport: "stdio", Command: "npx"},
			{ID: "01a2-3333", Name: "search", Transport: "http", URL: "https://mcp.example.com/mcp"},
		}})
	case "GET /v1/agents":
		json.NewEncoder(w).Encode(v1.Agents{Agents: []v1.Agent{{ID: "01a2-4444", Name: "reviewer"}}})
	case "GET /v1/agents/01a2-4444":
		json.NewEncoder(w).Encode(v1.Agent{
			ID: "01a2-4444", Name: "reviewer", Harness: "opencode", Provider: "01a2-1111", Model: "a-model", UpdatedAt: time.UnixMicro(1733480000123456),
			Examples: []string{"Say hello"}, Look: "wren",
		})
	case "PUT /v1/agents/01a2-4444":
		body, _ := io.ReadAll(request.Body)
		r.mu.Lock()
		r.sent[request.URL.Path], r.matched = body, request.Header.Get("If-Match")
		r.mu.Unlock()
		w.Write(body)
	case "GET /v1/agents/01a2-4444/sessions", "GET /v1/spaces/team-a/sessions":
		json.NewEncoder(w).Encode(v1.Sessions{Sessions: []v1.Session{
			{ID: "s1", Owner: &v1.Sender{Issuer: "https://idp.example.com", Subject: "ada", Name: "Ada"}},
		}})
	case "GET /v1/sessions/s1":
		json.NewEncoder(w).Encode(v1.Session{ID: "s1", ActiveAt: time.UnixMicro(1733480000123456).UTC()})
	case "POST /v1/providers", "POST /v1/agents", "POST /v1/mcp-servers":
		body, _ := io.ReadAll(request.Body)
		r.mu.Lock()
		r.sent[request.URL.Path] = body
		r.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		w.Write(body)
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

func TestRegistering(t *testing.T) {
	fake := &registry{sent: map[string]json.RawMessage{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	directory := t.TempDir()
	key, token := filepath.Join(directory, "key"), filepath.Join(directory, "token")
	os.WriteFile(key, []byte("sk-a-key\n"), 0o600)
	os.WriteFile(token, []byte("Bearer secret\n"), 0o600)

	if _, err := run(t, server.URL, "providers", "create", "--name", "models", "--url", "https://models.example.com/v1",
		"--api-key-file", key, "--header-file", "X-Token="+token, "--header", "X-Tenant=acme"); err != nil {
		t.Fatal(err)
	}
	var provider v1.Provider
	json.Unmarshal(fake.body("/v1/providers"), &provider)
	if !reflect.DeepEqual(provider.APIKey, &v1.Credential{Secret: &v1.Secret{Value: "sk-a-key"}}) || !reflect.DeepEqual(provider.Headers, []v1.Header{
		{Name: "x-tenant", Credential: v1.Credential{Value: "acme"}}, {Name: "x-token", Credential: v1.Credential{Secret: &v1.Secret{Value: "Bearer secret"}}},
	}) {
		t.Errorf("provider sent = %s, want the key and x-token as secrets and x-tenant in plain text", fake.body("/v1/providers"))
	}

	// The provider and the MCP servers are named by their names or the
	// beginnings of their IDs.
	out, err := run(t, server.URL, "agents", "create", "--name", "a", "--harness", "opencode", "--provider", "models",
		"--model", "a-model", "--mcp", "files", "--mcp", "01a2-33", "--example", "Review this, please", "--example", "Say hello", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var agent v1.Agent
	json.Unmarshal(fake.body("/v1/agents"), &agent)
	if agent.Provider != "01a2-1111" || strings.Join(agent.McpServers, ",") != "01a2-2222,01a2-3333" || !strings.Contains(out, `"model": "a-model"`) ||
		!slices.Equal(agent.Examples, []string{"Review this, please", "Say hello"}) {
		t.Errorf("agent sent = %s, output %s", fake.body("/v1/agents"), out)
	}

	file := filepath.Join(directory, "server.yaml")
	os.WriteFile(file, []byte("name: time\ntransport: stdio\ncommand: uvx\nargs: [mcp-server-time]\n"), 0o600)
	if _, err := run(t, server.URL, "mcp", "create", "-f", file); err != nil {
		t.Fatal(err)
	}
	if sent := string(fake.body("/v1/mcp-servers")); !strings.Contains(sent, `"args":["mcp-server-time"]`) {
		t.Errorf("server sent = %s", sent)
	}
	os.WriteFile(file, []byte("name: time\nport: 1\n"), 0o600)
	if _, err := run(t, server.URL, "mcp", "create", "-f", file); err == nil {
		t.Error("a file with a field that a server does not have was taken")
	}

	if _, err := run(t, server.URL, "providers", "create", "--name", "stored", "--url", "https://models.example.com/v1",
		"--api-key-ref", "vault/openai", "--header-ref", "X-Team=vault/teams/a"); err != nil {
		t.Fatal(err)
	}
	var stored v1.Provider
	json.Unmarshal(fake.body("/v1/providers"), &stored)
	if !reflect.DeepEqual(stored.APIKey, &v1.Credential{StoreRef: &v1.KeyRef{Name: "vault", Key: "openai"}}) ||
		!reflect.DeepEqual(stored.Headers, []v1.Header{{Name: "x-team", Credential: v1.Credential{StoreRef: &v1.KeyRef{Name: "vault", Key: "teams/a"}}}}) {
		t.Errorf("provider sent = %s, want the key and x-team named in the secret store", fake.body("/v1/providers"))
	}
	for _, given := range [][]string{{"--api-key-ref", "vault/openai", "--api-key-file", key}, {"--api-key-ref", "openai"}, {"--header-ref", "x-team=team"}} {
		if _, err := run(t, server.URL, append([]string{"providers", "create", "--name", "stored", "--url", "https://models.example.com/v1"}, given...)...); err == nil {
			t.Errorf("a provider with %v was taken", given)
		}
	}

	if _, err := run(t, server.URL, "providers", "create", "--name", "gateway", "--url", "https://gateway.example.com/v1", "--user-token"); err != nil {
		t.Fatal(err)
	}
	var gateway v1.Provider
	json.Unmarshal(fake.body("/v1/providers"), &gateway)
	if gateway.Auth != v1.AuthUserToken || gateway.APIKey != nil {
		t.Errorf("provider sent = %s, want one of the user's token", fake.body("/v1/providers"))
	}

	if _, err := run(t, server.URL, "agents", "create", "--provider", "nobody"); err == nil || !strings.Contains(err.Error(), `no model provider is "nobody"`) {
		t.Errorf("an agent of a provider that does not exist: %v", err)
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
	if working, err := o.transport().(*client.Bearer).Working(t.Context()); err != nil || !working {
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

// update reads the resource, and replaces it with what its flags change only
// if no one replaced it meanwhile.
func TestUpdatingWhatWasRead(t *testing.T) {
	fake := &registry{sent: map[string]json.RawMessage{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	if _, err := run(t, server.URL, "agents", "update", "reviewer", "--name", "renamed"); err != nil {
		t.Fatal(err)
	}
	sent := fake.body("/v1/agents/01a2-4444")
	var agent v1.Agent
	json.Unmarshal(sent, &agent)
	fake.mu.Lock()
	matched := fake.matched
	fake.mu.Unlock()
	if agent.Name != "renamed" || agent.Model != "a-model" || matched != `"1733480000123456"` {
		t.Errorf("agent sent = %s with If-Match %q, want the agent as read, renamed, with its version", sent, matched)
	}
	if !slices.Equal(agent.Examples, []string{"Say hello"}) || agent.Look != "wren" {
		t.Errorf("agent sent = %s, want its examples and look as read", sent)
	}
	if _, err := run(t, server.URL, "agents", "update", "reviewer", "--example", ""); err != nil {
		t.Fatal(err)
	}
	var cleared v1.Agent
	json.Unmarshal(fake.body("/v1/agents/01a2-4444"), &cleared)
	if len(cleared.Examples) != 0 || cleared.Look != "wren" {
		t.Errorf("agent sent = %s, want no examples", fake.body("/v1/agents/01a2-4444"))
	}
}

// sessions list shows whose each session is, lists only the caller's own
// with --mine, those that were active last first with --order active, and
// those of the space's agents without an agent.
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
	const agent = "/v1/agents/01a2-4444/sessions"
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
	if _, err := run(t, server.URL, "sessions", "list"); err == nil || !strings.Contains(err.Error(), "--space") {
		t.Errorf("sessions list without an agent or a space: %v", err)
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

// An access rule is created only if there is none of its name, and update changes
// what its flags or a file give of the one that there is. Without a space, that is
// in the space default.
func TestAccessRules(t *testing.T) {
	var sent v1.AccessRule
	var path, unless, as string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		rule := v1.AccessRule{Name: "people", Role: "member", Claim: "groups", Values: []string{"a", "b"}, UpdatedAt: time.Unix(1, 0)}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut {
			sent, unless, as = v1.AccessRule{}, r.Header.Get("If-None-Match"), r.Header.Get("If-Match")
			json.NewDecoder(r.Body).Decode(&sent)
			rule = sent
			rule.Declared = false
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(path, "/peopel") {
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(v1.Error{Code: "not_found", Message: "no such resource"})
			return
		}
		if strings.HasSuffix(path, "/access-rules") {
			json.NewEncoder(w).Encode(v1.AccessRules{AccessRules: []v1.AccessRule{rule}})
			return
		}
		json.NewEncoder(w).Encode(rule)
	}))
	defer server.Close()
	t.Setenv("AVIARY_SPACE", "")

	out, err := run(t, server.URL, "access-rules", "create", "people", "--role", "member", "--claim", "groups", "--value", "a", "--value", "b")
	if err != nil || path != "/v1/spaces/default/access-rules/people" || unless != "*" || sent.Role != "member" || !slices.Equal(sent.Values, []string{"a", "b"}) || !strings.Contains(out, "a,b") {
		t.Errorf("create: %q, %v, sent %+v to %s unless %q", out, err, sent, path, unless)
	}
	if _, err := run(t, server.URL, "--space", "team-a", "access-rules", "update", "people", "--value", "c"); err != nil ||
		path != "/v1/spaces/team-a/access-rules/people" || as == "" || sent.Role != "member" || !slices.Equal(sent.Values, []string{"c"}) {
		t.Errorf("update: %v, sent %+v to %s, if it is %q", err, sent, path, as)
	}
	// A rule as get shows it, which a resource declares.
	file := filepath.Join(t.TempDir(), "rule.yaml")
	if err := os.WriteFile(file, []byte("name: people\nrole: editor\nclaim: groups\nvalues: [leads]\ndeclared: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, server.URL, "access-rules", "create", "copy", "-f", file); err != nil || sent.Name != "copy" || sent.Role != "editor" || strings.Contains(out, "yes") {
		t.Errorf("create a copy of a declared rule: %q, %v, sent %+v, want it not declared", out, err, sent)
	}
	if _, err := run(t, server.URL, "access-rules", "update", "people", "-f", file); err != nil || as == "" || sent.Role != "editor" || !slices.Equal(sent.Values, []string{"leads"}) {
		t.Errorf("update from a file: %v, sent %+v, if it is %q", err, sent, as)
	}
	sent = v1.AccessRule{}
	if _, err := run(t, server.URL, "access-rules", "update", "peopel", "-f", file); err == nil || sent.Name != "" {
		t.Errorf("update of a rule that is not: %v, sent %+v, want an error and no request", err, sent)
	}
	if out, err := run(t, server.URL, "access-rules", "list"); err != nil || !strings.Contains(out, "people") {
		t.Errorf("list: %q, %v", out, err)
	}
	if out, err := run(t, server.URL, "access-rules", "delete", "people"); err != nil || out != "deleted people\n" {
		t.Errorf("delete: %q, %v", out, err)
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

// --space or $AVIARY_SPACE names the space that commands list and create in.
// Without either, they list from every space, and leave it to the API where
// they create.
func TestTheSpace(t *testing.T) {
	fake := &registry{sent: map[string]json.RawMessage{}, asked: map[string]string{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	t.Setenv("AVIARY_SPACE", "")
	query := func() string {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.asked["/v1/providers"]
	}
	created := func() string {
		var provider v1.Provider
		json.Unmarshal(fake.body("/v1/providers"), &provider)
		return provider.Space
	}
	create := []string{"providers", "create", "--name", "models", "--url", "https://models.example.com/v1"}

	if _, err := run(t, server.URL, "providers", "list"); err != nil || query() != "" {
		t.Errorf("a list without a space asked for %q, %v, want every space", query(), err)
	}
	if _, err := run(t, server.URL, create...); err != nil || created() != "" {
		t.Errorf("a provider created without a space named %q, %v, want none", created(), err)
	}
	if _, err := run(t, server.URL, "--space", "team-a", "providers", "list"); err != nil || query() != "space=team-a" {
		t.Errorf("a list with --space asked for %q, %v", query(), err)
	}
	if _, err := run(t, server.URL, append([]string{"--space", "team-a"}, create...)...); err != nil || created() != "team-a" {
		t.Errorf("a provider created with --space named %q, %v", created(), err)
	}
	t.Setenv("AVIARY_SPACE", "team-b")
	if _, err := run(t, server.URL, "providers", "list"); err != nil || query() != "space=team-b" {
		t.Errorf("a list with $AVIARY_SPACE asked for %q, %v", query(), err)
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
			Kind: "person", Issuer: "https://idp.example.com", Subject: "alice", Roles: map[string]string{"team-b": "member", "team-a": "editor"},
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

	if out, err := run(t, server.URL, "whoami"); err != nil || last() != "" || !strings.Contains(out, "alice") || !strings.Contains(out, "team-a=editor,team-b=member") {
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
			told := v1.Auth{Issuers: []string{provider.URL}}
			if named {
				told.CLI = &v1.AuthClient{Issuer: provider.URL, ClientID: idptest.ClientID}
			}
			json.NewEncoder(w).Encode(told)
		case "/v1/me":
			json.NewEncoder(w).Encode(v1.Me{Kind: "person", Issuer: provider.URL, Subject: "ada", Name: "Ada"})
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
	mu.Lock()
	named = false
	mu.Unlock()
	if out, err := run(t, server.URL, "login"); err == nil || !strings.Contains(err.Error(), "auth.cli") {
		t.Errorf("login where the installation names no client: %q, %v", out, err)
	}
}
