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
			Space: "default", Name: "reviewer", Harness: "opencode", Provider: "models", Model: "a-model", UpdatedAt: time.UnixMicro(1733480000123456),
			Examples: []string{"Say hello"}, Look: "wren",
		})
	case "GET /v1/spaces/default/agents/reviewer/sessions", "GET /v1/spaces/default/sessions", "GET /v1/spaces/team-a/sessions":
		json.NewEncoder(w).Encode(v1.Sessions{Sessions: []v1.Session{
			{ID: "s1", Owner: v1.Principal{ID: "ada", Kind: v1.KindPerson, Name: "Ada"}},
		}})
	case "GET /v1/sessions/s1":
		json.NewEncoder(w).Encode(v1.Session{ID: "s1", ActiveAt: time.UnixMicro(1733480000123456).UTC()})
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

	out, err := run(t, server.URL, "agents", "create", "a", "--display-name", "An agent", "--harness", "opencode", "--provider", "models",
		"--model", "a-model", "--mcp", "files", "--mcp", "search", "--example", "Review this, please", "--example", "Say hello", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var agent v1.Agent
	json.Unmarshal(fake.body("/v1/spaces/default/agents/a"), &agent)
	if agent.Name != "a" || agent.DisplayName != "An agent" || agent.Provider != "models" || strings.Join(agent.McpServers, ",") != "files,search" || !strings.Contains(out, `"model": "a-model"`) ||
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

	if _, err := run(t, server.URL, "agents", "create", "--harness", "opencode"); err == nil {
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
	mu.Lock()
	named = false
	mu.Unlock()
	if out, err := run(t, server.URL, "login"); err == nil || !strings.Contains(err.Error(), "auth.cli") {
		t.Errorf("login where the installation names no client: %q, %v", out, err)
	}
}
