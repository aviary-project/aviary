package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/driver"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

// Every space has the installation's built-in sandboxes and those that it defines itself,
// one of which takes the place of a built-in one of its name. The turns of the agents that
// name one are given sandboxes like that.
func TestSandboxes(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.service.Pool(sandbox.Size{CPU: 4000, Memory: 8 << 30})
	s := i.supervisor()
	const in = "/v1/spaces/default/sandboxes"
	builtin := func(name, image string) v1.Sandbox {
		return v1.Sandbox{Space: "default", Name: name, Builtin: true, Image: image, Resources: v1.SandboxResources{Limits: v1.SandboxLimits{CPU: "1500m", Memory: "4Gi"}}}
	}
	codex, opencode := builtin("codex", codexImage), builtin("opencode", opencodeImage)
	has := func(want ...v1.Sandbox) {
		t.Helper()
		var listed v1.Sandboxes
		if s.request("GET", in, "", &listed); !slices.Equal(listed.Sandboxes, want) {
			t.Errorf("the sandboxes = %+v, want %+v", listed.Sandboxes, want)
		}
		for _, one := range want {
			var read v1.Sandbox
			if status := s.request("GET", in+"/"+one.Name, "", &read); status != http.StatusOK || read != one {
				t.Errorf("%s: status %d, %+v, want %+v", one.Name, status, read, one)
			}
		}
	}
	define := func(name, body string, want int) v1.Sandbox {
		t.Helper()
		var defined v1.Sandbox
		if status := s.request("PUT", in+"/"+name, body, &defined); status != want {
			t.Fatalf("PUT %s: status %d, want %d", name, status, want)
		}
		return defined
	}
	remote := s.remote(s.agent(), a2a.TransportProtocolHTTPJSON)
	runsIn := func(image string, size sandbox.Size) {
		t.Helper()
		given := s.service.TurnWith(t, string(tell(t, remote, saying("", "hello")).ID))
		if of := i.service.Made()[given.Sandbox].Definition; of != (sandbox.Definition{Image: image, Size: size}) {
			t.Errorf("the turn has a sandbox of %+v, want one of %s of %+v", of, image, size)
		}
		given.Tell("finished", map[string]string{"stop_reason": "end_turn"})
	}
	has(codex, opencode)
	runsIn(opencodeImage, sandbox.Size{CPU: 1500, Memory: 4 << 30})

	mine := define("opencode", sandboxOf(opencodeImage, "2", "6144Mi"), http.StatusCreated)
	if mine.Space != "default" || mine.Name != "opencode" || mine.Builtin || mine.Image != opencodeImage || mine.Declared || mine.CreatedAt.IsZero() ||
		mine.Resources.Limits != (v1.SandboxLimits{CPU: "2", Memory: "6Gi"}) {
		t.Errorf("defined = %+v", mine)
	}
	another := define("another", sandboxOf("localhost:5001/ours:1.4@sha256:"+strings.Repeat("2", 64), "0.5", "512Mi"), http.StatusCreated)
	has(another, codex, mine)
	runsIn(opencodeImage, sandbox.Size{CPU: 2000, Memory: 6 << 30})
	replaced := define("opencode", sandboxOf(codexImage, "4", "8Gi"), http.StatusOK)
	if !replaced.CreatedAt.Equal(mine.CreatedAt) || !replaced.UpdatedAt.After(mine.UpdatedAt) {
		t.Errorf("replaced = %+v", replaced)
	}
	runsIn(codexImage, sandbox.Size{CPU: 4000, Memory: 8 << 30})
	for body, why := range map[string]string{
		`{}`: "image must be the address of an image",
		sandboxOf("registry.example.com/harness-opencode:1.4", "2", "4Gi"): "image must name a digest",
		sandboxOf(opencodeImage, "2", "4Gi", `"name": "larger"`):           "name cannot change",
		sandboxOf(opencodeImage, "0", "4Gi"):                               "resources.limits must have a cpu above zero and a memory of at least 1Mi",
		sandboxOf(opencodeImage, "2", ""):                                  "resources.limits must have a cpu above zero and a memory of at least 1Mi",
		sandboxOf(opencodeImage, "2", "8 GB"):                              "resources.limits must have a cpu above zero and a memory of at least 1Mi",
		sandboxOf(opencodeImage, "2", "9Gi"):                               "no worker is as large as the sandbox: they have up to 4 CPU and 8Gi of memory",
	} {
		var refused refusal
		if status := s.request("PUT", in+"/opencode", body, &refused); status != http.StatusBadRequest || refused.Code != "invalid_request" || !strings.Contains(refused.Message, why) {
			t.Errorf("%s: status %d, %+v, want %q", body, status, refused, why)
		}
	}
	// The built-in one is there again, and stays.
	if status := s.request("DELETE", in+"/opencode", "", nil); status != http.StatusNoContent {
		t.Fatalf("delete: status %d", status)
	}
	var refused refusal
	if status := s.request("DELETE", in+"/opencode", "", &refused); status != http.StatusNotFound || !strings.Contains(refused.Message, "built in") {
		t.Errorf("delete the built-in one: status %d, %+v", status, refused)
	}
	has(another, codex, opencode)
	runsIn(opencodeImage, sandbox.Size{CPU: 1500, Memory: 4 << 30})

	// An agent can name one that is not there. Its turns say so.
	remote = s.remote(s.agent(`"sandbox": "large"`), a2a.TransportProtocolHTTPJSON)
	sent := tell(t, remote, saying("", "hello"))
	eventually(t, "the turn fails", func() bool { return task(t, remote, sent.ID).Status.State == a2a.TaskStateFailed })
	if said := task(t, remote, sent.ID).Status.Message.Parts[0].Text(); !strings.Contains(said, "the agent's space has no sandbox named large") {
		t.Errorf("the task says %q", said)
	}
}

// What a space holds has its name in the space from the path. A request may give
// the names too, but no others.
func TestWhatSpacesHoldIsNamed(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	const (
		in     = "/v1/spaces/default/"
		models = in + "model-providers/models"
		body   = `{"url": "https://models.example.com/v1"}`
		server = `{"transport": "stdio", "command": "uvx"}`
	)
	var put v1.Provider
	if status := s.request("PUT", models, body, &put); status != http.StatusCreated || put.Space != "default" || put.Name != "models" {
		t.Fatalf("put a provider: status %d, %+v, want it named by the path", status, put)
	}
	for _, test := range []struct {
		what, method, path, body string
		status                   int
		code                     string
	}{
		{"another name than the path's", "PUT", models, `{"name": "others", "url": "https://models.example.com/v1"}`, http.StatusBadRequest, "invalid_request"},
		{"another space than the path's", "PUT", models, `{"space": "elsewhere", "url": "https://models.example.com/v1"}`, http.StatusBadRequest, "invalid_request"},
		{"a name that is none", "PUT", in + "model-providers/My%20models", body, http.StatusBadRequest, "invalid_request"},
		{"an MCP server of the name of every agent's own", "PUT", in + "mcp-servers/aviary", server, http.StatusBadRequest, "invalid_request"},
		{"an MCP server of a long name", "PUT", in + "mcp-servers/" + strings.Repeat("a", 33), server, http.StatusBadRequest, "invalid_request"},
		{"a provider that is not", "GET", in + "model-providers/others", "", http.StatusNotFound, "not_found"},
		{"deleting a provider that is not", "DELETE", in + "model-providers/others", "", http.StatusNotFound, "not_found"},
		{"checking a provider that is not", "POST", in + "model-providers/others/check", "", http.StatusNotFound, "not_found"},
		{"a provider in no space", "PUT", "/v1/spaces/nowhere/model-providers/models", body, http.StatusNotFound, "not_found"},
		{"the agents of no space", "GET", "/v1/spaces/nowhere/agents", "", http.StatusNotFound, "not_found"},
		{"the events of no space", "GET", "/v1/spaces/nowhere/events", "", http.StatusNotFound, "not_found"},
	} {
		if code := s.refused(test.status, test.method, test.path, test.body); code != test.code {
			t.Errorf("%s: %s, want %s", test.what, code, test.code)
		}
	}
	if status := s.statusOf("", "PUT", models, body, "If-None-Match", "*"); status != http.StatusPreconditionFailed {
		t.Errorf("put a provider only if there is none of its name: status %d, want 412", status)
	}
	if status := s.request("PUT", models, `{"space": "default", "name": "models", "url": "https://new.example.com/v1"}`, nil); status != http.StatusOK {
		t.Errorf("put the provider again: status %d, want 200", status)
	}
	var listed v1.Providers
	if s.request("GET", in+"model-providers", "", &listed); len(listed.Providers) != 1 || listed.Providers[0].URL != "https://new.example.com/v1" {
		t.Errorf("the providers = %+v, want the one that was put last", listed)
	}
}

// A provider's secrets are stored sealed, and responses show only that they
// are stored. Its values in plain text are stored and shown as they are.
func TestProvidersKeepTheirSecretsToThemselves(t *testing.T) {
	t.Parallel()
	i := install(t)
	s := i.supervisor()
	id := s.create("model-providers", `{"name": "models", "url": "https://models.example.com/v1",
		"headers": [{"name": "X-Tenant", "value": "acme"}, {"name": "x-token", "secret": {"value": "t0k3n"}}],
		"api_key": {"secret": {"value": "sk-a-key"}}}`)

	var raw json.RawMessage
	if status := s.request("GET", "/v1"+id, "", &raw); status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	var read v1.Provider
	if err := json.Unmarshal(raw, &read); err != nil {
		t.Fatal(err)
	}
	stored := &v1.Secret{Stored: true}
	if read.Name != "models" || !reflect.DeepEqual(read.APIKey, &v1.Credential{Secret: stored}) || !reflect.DeepEqual(read.Headers, []v1.Header{
		{Name: "x-tenant", Credential: v1.Credential{Value: "acme"}}, {Name: "x-token", Credential: v1.Credential{Secret: stored}},
	}) {
		t.Errorf("provider = %s", raw)
	}
	if strings.Contains(string(raw), "sk-a-key") || strings.Contains(string(raw), "t0k3n") {
		t.Errorf("the provider shows its secrets: %s", raw)
	}
	kept, err := s.store.Provider(t.Context(), s.space("default").ID, "models")
	if err != nil {
		t.Fatal(err)
	}
	if kept.APIKey.Plain != "" || strings.Contains(string(kept.APIKey.Sealed), "sk-a-key") {
		t.Errorf("the stored key = %+v, want it sealed", kept.APIKey)
	}
	if key, err := i.keys.Open(kept.APIKey.Sealed, kept.KeyPlace()); err != nil || key != "sk-a-key" {
		t.Errorf("the stored key opens as %q, %v", key, err)
	}
	if token, err := i.keys.Open(kept.Headers[1].Sealed, kept.HeaderPlace("x-token")); err != nil || token != "t0k3n" {
		t.Errorf("the stored header opens as %q, %v", token, err)
	}

	var plain v1.Provider
	s.request("GET", "/v1"+s.create("model-providers", `{"name": "local", "url": "https://local.example.com/v1",
		"api_key": {"value": "sk-plain"}}`), "", &plain)
	if !reflect.DeepEqual(plain.APIKey, &v1.Credential{Value: "sk-plain"}) {
		t.Errorf("a key in plain text = %+v, want it shown", plain.APIKey)
	}
}

// A provider that is replaced keeps its stored secrets while its URL stays
// the same, so that they go to no other endpoint. What a response shows can
// be sent back as it is.
func TestReplacedProvidersKeepTheirSecretsAtTheSameURL(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	id := s.create("model-providers", `{"name": "models", "url": "https://models.example.com/v1",
		"headers": [{"name": "x-tenant", "secret": {"value": "acme"}}], "api_key": {"secret": {"value": "sk-a-key"}}}`)
	path := "/v1" + id
	before, err := s.store.Provider(t.Context(), s.space("default").ID, "models")
	if err != nil {
		t.Fatal(err)
	}

	var read v1.Provider
	s.request("GET", path, "", &read)
	if status := s.request("PUT", path, encode(t, read), nil); status != http.StatusOK {
		t.Fatalf("replace with what was read: status %d", status)
	}
	after, err := s.store.Provider(t.Context(), s.space("default").ID, "models")
	if err != nil {
		t.Fatal(err)
	}
	if !after.UpdatedAt.After(before.UpdatedAt) || !bytes.Equal(after.APIKey.Sealed, before.APIKey.Sealed) || !bytes.Equal(after.Headers[0].Sealed, before.Headers[0].Sealed) {
		t.Errorf("stored provider = %+v, want its secrets kept", after)
	}

	elsewhere := `"url": "https://elsewhere.example.com/v1"`
	s.refused(http.StatusBadRequest, "PUT", path, `{`+elsewhere+`, "api_key": {"secret": {"stored": true}}}`)
	s.refused(http.StatusBadRequest, "PUT", path, `{`+elsewhere+`, "headers": [{"name": "x-tenant", "secret": {"stored": true}}]}`)
	if status := s.request("PUT", path, `{`+elsewhere+`}`, nil); status != http.StatusOK {
		t.Fatalf("replace without the key: status %d", status)
	}
	if after, _ = s.store.Provider(t.Context(), s.space("default").ID, "models"); !after.APIKey.IsZero() || len(after.Headers) != 0 {
		t.Errorf("stored provider = %+v, want no key and no headers", after)
	}
}

// A GET of a provider, an MCP server or an agent tells its version in ETag,
// which follows its updated_at. A PUT with the version in If-Match replaces
// the resource only if no one replaced it meanwhile, and one without a
// version, or with If-Match: *, replaces it whatever its version. A DELETE takes
// the version alike, and so does the rotation of a key.
func TestReplacingWhatWasRead(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	agent := s.agent()
	s.create("mcp-servers", `{"name": "web", "transport": "stdio", "command": "uvx"}`)
	send := func(method, path, version, body string) (int, string, refusal) {
		t.Helper()
		request, err := http.NewRequest(method, s.api+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		if version != "" {
			request.Header.Set("If-Match", version)
		}
		response, err := httpClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var answer struct {
			refusal
			UpdatedAt time.Time `json:"updated_at"`
		}
		if err := json.NewDecoder(response.Body).Decode(&answer); err != nil && response.StatusCode != http.StatusNoContent {
			t.Fatal(err)
		}
		if tag := response.Header.Get("ETag"); method == "GET" && tag != v1.ETag(answer.UpdatedAt) {
			t.Errorf("GET %s: ETag %q, want %q from its updated_at", path, tag, v1.ETag(answer.UpdatedAt))
		}
		return response.StatusCode, response.Header.Get("ETag"), answer.refusal
	}
	for path, body := range map[string]string{
		"/v1/spaces/default/model-providers/models": `{"url": "https://models.example.com/v1"}`,
		"/v1/spaces/default/mcp-servers/web":        `{"transport": "stdio", "command": "uvx"}`,
		"/v1" + agent:                               `{"sandbox": "opencode", "model": "a-model", "provider": "models"}`,
	} {
		status, read, _ := send("GET", path, "", "")
		if status != http.StatusOK || read == "" {
			t.Fatalf("GET %s: status %d, ETag %q", path, status, read)
		}
		if status, _, _ := send("PUT", path, read, body); status != http.StatusOK {
			t.Errorf("PUT %s with the version that was read: status %d", path, status)
		}
		if status, _, refused := send("PUT", path, read, body); status != http.StatusPreconditionFailed || refused.Code != "changed" {
			t.Errorf("PUT %s with the version before: %d %+v, want 412 changed", path, status, refused)
		}
		if _, now, _ := send("GET", path, "", ""); now == read {
			t.Errorf("GET %s after PUT: ETag %q, want a new one", path, now)
		}
		// Nor does it matter that a proxy compressed what was read.
		_, now, _ := send("GET", path, "", "")
		for _, version := range []string{"W/" + now, "", "*"} {
			if status, _, _ := send("PUT", path, version, body); status != http.StatusOK {
				t.Errorf("PUT %s with If-Match %q: status %d", path, version, status)
			}
		}
		if status, _, refused := send("DELETE", path, read, ""); status != http.StatusPreconditionFailed || refused.Code != "changed" {
			t.Errorf("DELETE %s with the version before: %d %+v, want 412 changed", path, status, refused)
		}
		_, now, _ = send("GET", path, "", "")
		if status, _, _ := send("DELETE", path, now, ""); status != http.StatusNoContent {
			t.Errorf("DELETE %s with its version: status %d, want 204", path, status)
		}
	}

	key := atKeys + "bot"
	send("PUT", key, "", `{"role": "user"}`)
	_, read, _ := send("GET", key, "", "")
	if status, _, _ := send("POST", key+"/rotate", read, `{}`); status != http.StatusOK {
		t.Errorf("rotate a key with the version that was read: status %d", status)
	}
	if status, _, refused := send("POST", key+"/rotate", read, `{}`); status != http.StatusPreconditionFailed || refused.Code != "changed" {
		t.Errorf("rotate a key with the version before: %d %+v, want 412 changed", status, refused)
	}
}

// lateBody is the body of a request that something happens before.
type lateBody struct {
	io.Reader
	before func()
}

func (b lateBody) Read(p []byte) (int, error) {
	b.before()
	return b.Reader.Read(p)
}

// A request into a space that is deleted and made again while it is on its way is
// for the new one, and leaves nothing in the old one.
func TestASpaceMadeAgainDuringARequest(t *testing.T) {
	t.Parallel()
	i := install(t)
	s := i.supervisor()
	s.request("PUT", "/v1/spaces/team-a", "", nil)
	old := i.space("team-a")
	again := sync.OnceFunc(func() {
		for _, method := range []string{"DELETE", "PUT"} {
			s.request(method, "/v1/spaces/team-a", "", nil)
		}
	})
	const agent = "/v1/spaces/team-a/agents/late"
	body := lateBody{strings.NewReader(`{"sandbox": "opencode", "model": "a-model", "provider": "models"}`), again}
	request, err := http.NewRequest("PUT", s.api+agent, body)
	if err != nil {
		t.Fatal(err)
	}
	// The API asks for the body once it has found the space.
	request.Header.Set("Expect", "100-continue")
	request.Header.Set("Content-Type", "application/json")
	response, err := (byAdmin{&http.Transport{ExpectContinueTimeout: patience}}).RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		t.Errorf("PUT into a space that was made again meanwhile: status %d, want 201", response.StatusCode)
	}
	if i.space("team-a").ID == old.ID {
		t.Fatal("the space was not made again")
	}
	if status := s.request("GET", agent, "", nil); status != http.StatusOK {
		t.Errorf("GET the agent in the new space: status %d, want 200", status)
	}
	eventually(t, "nothing is left of the old space", func() bool { return !i.service.Atespace(old.Atespace) })
}

// A PUT whose resource another creates while the API reads what it names, as in a
// slow secret store, replaces that, unless it is only to create one.
func TestAnotherChangeDuringARequest(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	const models = "/v1/spaces/default/model-providers/"
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.request("PUT", models+path.Base(r.URL.Path), `{"url": "https://theirs.example.com/v1"}`, nil)
		w.Write([]byte(`{"data": {"data": {"key": "sk"}}}`))
	}))
	t.Cleanup(vault.Close)
	for name, want := range map[string]struct {
		status int
		url    string
	}{
		"created": {http.StatusPreconditionFailed, "https://theirs.example.com/v1"},
		"put":     {http.StatusOK, "https://mine.example.com/v1"},
	} {
		s.create("secret-stores", `{"name": "`+name+`", "vault": {"address": "`+vault.URL+`", "path": "`+name+`", "token": {"value": "a-token"}}}`)
		mine := `{"url": "https://mine.example.com/v1", "api_key": {"store_ref": {"name": "` + name + `", "key": "key"}}}`
		request, err := http.NewRequest("PUT", s.api+models+name, strings.NewReader(mine))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		if name == "created" {
			request.Header.Set("If-None-Match", "*")
		}
		response, err := httpClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != want.status {
			t.Errorf("PUT of the provider %s: status %d, want %d", name, response.StatusCode, want.status)
		}
		var kept v1.Provider
		if s.request("GET", models+name, "", &kept); kept.URL != want.url {
			t.Errorf("the provider %s = %+v, want it at %s", name, kept, want.url)
		}
	}
}

// A secret that a PUT keeps is the one that is stored, for where that goes: if
// another has the provider send another secret elsewhere meanwhile, it is not sent to
// the URL of the PUT.
func TestAStoredSecretDuringARequest(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	const models = "/v1/spaces/default/model-providers/models"
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.request("PUT", models, `{"url": "https://theirs.example.com/v1", "api_key": {"secret": {"value": "sk-theirs"}}}`, nil)
		w.Write([]byte(`{"data": {"data": {"key": "a"}}}`))
	}))
	t.Cleanup(vault.Close)
	s.create("secret-stores", `{"name": "vault", "vault": {"address": "`+vault.URL+`", "path": "a", "token": {"value": "a-token"}}}`)
	s.request("PUT", models, `{"url": "https://mine.example.com/v1", "api_key": {"secret": {"value": "sk-mine"}}}`, nil)
	s.refused(http.StatusBadRequest, "PUT", models, `{"url": "https://mine.example.com/v1", "api_key": {"secret": {"stored": true}},
		"headers": [{"name": "x-team", "store_ref": {"name": "vault", "key": "key"}}]}`)
	var kept v1.Provider
	if s.request("GET", models, "", &kept); kept.URL != "https://theirs.example.com/v1" || len(kept.Headers) > 0 {
		t.Errorf("the provider = %+v, want the one that came meanwhile", kept)
	}
}

// Nothing has a name that is no text to the database, and nothing fails over one.
func TestNamesThatAreNoText(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	for _, test := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/v1/spaces/%00/agents", "", http.StatusNotFound},
		{"GET", "/v1/spaces/default/agents/%00", "", http.StatusNotFound},
		{"DELETE", "/v1/spaces/default/model-providers/%ff", "", http.StatusNotFound},
		{"GET", "/a2a/spaces/default/agents/%00/.well-known/agent-card.json", "", http.StatusNotFound},
		{"GET", "/v1/spaces/default/sessions?agent=%00", "", http.StatusBadRequest},
		{"POST", "/v1/spaces/default/model-providers/check", `{"name": "\u0000", "url": "https://models.example.com/v1"}`, http.StatusBadRequest},
	} {
		s.refused(test.status, test.method, test.path, test.body)
	}
}

// The conversations of a deleted agent are not those of another that has its name
// now.
func TestAnotherAgentOfTheName(t *testing.T) {
	t.Parallel()
	i := install(t)
	s := i.supervisor()
	agent := s.agent(`"name": "reviewer"`)
	remote := s.remote(agent, a2a.TransportProtocolHTTPJSON)
	before := tell(t, remote, saying("", "hello"))
	if status := s.request("DELETE", "/v1"+agent, "", nil); status != http.StatusNoContent {
		t.Fatalf("delete the agent: status %d", status)
	}
	s.agent(`"name": "reviewer"`)
	if _, err := remote.GetTask(context.Background(), &a2a.GetTaskRequest{ID: before.ID}); !errors.Is(err, a2a.ErrTaskNotFound) {
		t.Errorf("a task of the agent before: %v, want that there is none", err)
	}
	if _, err := remote.SendMessage(context.Background(), &a2a.SendMessageRequest{Message: saying(before.ContextID, "go on")}); err == nil {
		t.Error("the agent takes a message in a context of the one before")
	}
	var listed v1.Sessions
	if s.request("GET", "/v1"+agent+"/sessions", "", &listed); len(listed.Sessions) != 0 {
		t.Errorf("the sessions of the agent = %+v, want none", listed.Sessions)
	}
}

// An installation without an encryption key takes no secrets, and values in
// plain text.
func TestSecretsNeedAnEncryptionKey(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.keys = nil
	s := i.supervisor()
	s.refused(http.StatusBadRequest, "PUT", "/v1/spaces/default/model-providers/models", `{"url": "https://models.example.com/v1",
		"api_key": {"secret": {"value": "sk-a-key"}}}`)
	s.create("model-providers", `{"name": "models", "url": "https://models.example.com/v1", "api_key": {"value": "sk-a-key"}}`)
}

func TestInvalidProvidersAreRefused(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	const models = "/v1/spaces/default/model-providers/models"
	for _, body := range []string{
		`{"name": "models"}`,
		`{"name": "models", "url": "ftp://models.example.com"}`,
		`{"name": "models", "url": "https://user:secret@models.example.com"}`,
		`{"name": "models", "url": "https://models.example.com/v1?key=secret"}`,
		`{"name": "models", "url": "https://10.0.0.1/v1"}`,
		// Sandboxes do not reach the local host unless the installation
		// names a host in its place.
		`{"name": "models", "url": "http://localhost:11434/v1"}`,
		`{"name": "models", "url": "https://models.example.com", "headers": [{"name": "authorization", "value": "Bearer sk"}]}`,
		`{"name": "models", "url": "https://models.example.com", "headers": [{"name": "host", "value": "elsewhere"}]}`,
		`{"name": "models", "url": "https://models.example.com", "headers": [{"name": "x-aviary-mcp", "value": "1"}]}`,
		`{"name": "models", "url": "https://models.example.com", "headers": [{"name": "x-a b", "value": "1"}]}`,
		`{"name": "models", "url": "https://models.example.com", "headers": [{"name": "x-a"}]}`,
		`{"name": "models", "url": "https://models.example.com", "headers": [{"name": "x-a", "value": "1"}, {"name": "X-A", "value": "2"}]}`,
		`{"name": "models", "url": "https://models.example.com", "api_key": {"value": "line\nbreak"}}`,
		`{"name": "models", "url": "https://models.example.com", "api_key": {"secret": {"value": "line\nbreak"}}}`,
		`{"name": "models", "url": "https://models.example.com", "api_key": "sk-a-key"}`,
		`{"name": "models", "url": "https://models.example.com", "api_key": {}}`,
		`{"name": "models", "url": "https://models.example.com", "api_key": {"value": "a", "secret": {"value": "b"}}}`,
		`{"name": "models", "url": "https://models.example.com", "api_key": {"secret": {}}}`,
		`{"name": "models", "url": "https://models.example.com", "api_key": {"secret": {"stored": true}}}`,
		`{"name": "models", "url": "https://models.example.com", "unknown": true}`,
		`not JSON`,
	} {
		if code := s.refused(http.StatusBadRequest, "PUT", models, body); code != "invalid_request" {
			t.Errorf("%s: code %q", body, code)
		}
	}
	// Sandboxes reach only the hosts that the installation allows: here
	// those of https URLs at the default port.
	for _, refused := range []struct{ method, path, body string }{
		{"PUT", models, `{"url": "http://models.example.com/v1"}`},
		{"PUT", models, `{"url": "https://models.example.com:8443/v1"}`},
		{"POST", "/v1/spaces/default/model-providers/check", `{"url": "http://models.example.com/v1"}`},
		{"PUT", "/v1/spaces/default/mcp-servers/web", `{"transport": "http", "url": "http://tools.example.com/mcp"}`},
	} {
		if code := s.refused(http.StatusBadRequest, refused.method, refused.path, refused.body); code != "host_not_allowed" {
			t.Errorf("%s %s %s: code %q, want host_not_allowed", refused.method, refused.path, refused.body, code)
		}
	}
	var headers []v1.Header
	for range 16 {
		headers = append(headers, v1.Header{Name: "x-" + uuid.NewString(), Credential: v1.Credential{Value: "1"}})
	}
	s.refused(http.StatusBadRequest, "PUT", models, encode(t, map[string]any{
		"url": "https://models.example.com", "headers": headers,
	}))
}

// The API takes request bodies only as JSON that says so, which a page in a
// browser cannot send to another site without its leave.
func TestRequestBodiesMustBeJSON(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	request, err := http.NewRequest("PUT", s.api+"/v1/spaces/default/model-providers/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
		request.Body = http.NoBody
		request.Header.Set("Content-Type", kind)
		response, err := httpClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusUnsupportedMediaType {
			t.Errorf("Content-Type %q: status %d", kind, response.StatusCode)
		}
	}
}

// An agent keeps the names of its model provider and its MCP servers whether its
// space has them or not. Its turns go without a server that is not there, and fail
// without the provider.
func TestAnAgentThatNamesWhatIsNotThere(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	s.create("mcp-servers", `{"name": "files", "transport": "stdio", "command": "uvx"}`)
	agent := s.agent(`"mcp_servers": ["web", "files"]`)
	if given := s.turnOf(agent); len(given.McpServers) != 1 || given.McpServers[0].Name != "files" {
		t.Errorf("the servers of the turn = %+v, want only files", given.McpServers)
	}
	for _, path := range []string{"model-providers/models", "mcp-servers/files"} {
		if status := s.request("DELETE", "/v1/spaces/default/"+path, "", nil); status != http.StatusNoContent {
			t.Fatalf("delete %s: status %d, want 204", path, status)
		}
	}
	var read v1.Agent
	if s.request("GET", "/v1"+agent, "", &read); read.Provider != "models" || !slices.Equal(read.McpServers, []string{"web", "files"}) {
		t.Errorf("the agent = %+v, want the names that it was given", read)
	}
	sent := tell(t, s.remote(agent, a2a.TransportProtocolHTTPJSON), saying("", "hello"))
	var session v1.Session
	eventually(t, "the turn ends", func() bool {
		s.request("GET", "/v1/sessions/"+sent.ContextID, "", &session)
		return session.LastTurn != nil && session.LastTurn.EndedAt != nil
	})
	if failure := session.LastTurn.Failure; failure == nil || failure.Reason != store.FailureNoProvider || !strings.Contains(failure.Message, "models") {
		t.Errorf("the turn without a provider failed with %+v, want no_model_provider", failure)
	}
}

func TestMcpServers(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	web := s.create("mcp-servers", `{"name": "web-search", "transport": "http", "url": "https://mcp.example.com/mcp",
		"headers": [{"name": "authorization", "secret": {"value": "Bearer secret"}}, {"name": "x-region", "value": "eu"}]}`)
	s.create("mcp-servers", `{"name": "files", "transport": "stdio", "command": "npx",
		"args": ["-y", "@modelcontextprotocol/server-filesystem", "/home"], "env": {"LOG_LEVEL": "debug"}}`)

	var listed v1.McpServers
	s.request("GET", "/v1/spaces/default/mcp-servers", "", &listed)
	if len(listed.McpServers) != 2 {
		t.Fatalf("servers = %+v", listed.McpServers)
	}
	stdio, shown := listed.McpServers[0], listed.McpServers[1]
	if shown.Name != "web-search" || shown.Transport != "http" || !reflect.DeepEqual(shown.Headers, []v1.Header{
		{Name: "authorization", Credential: v1.Credential{Secret: &v1.Secret{Stored: true}}}, {Name: "x-region", Credential: v1.Credential{Value: "eu"}},
	}) {
		t.Errorf("http server = %+v", shown)
	}
	if stdio.Name != "files" || stdio.Command != "npx" || len(stdio.Args) != 3 || stdio.Env["LOG_LEVEL"] != "debug" {
		t.Errorf("stdio server = %+v", stdio)
	}

	// A stored secret is kept while the URL stays the same.
	if status := s.request("PUT", "/v1"+web, `{"transport": "http", "url": "https://mcp.example.com/mcp",
		"headers": [{"name": "authorization", "secret": {"stored": true}}]}`, nil); status != http.StatusOK {
		t.Fatalf("replace: status %d", status)
	}
	stored, err := s.store.McpServer(t.Context(), s.space("default").ID, "web-search")
	if err != nil {
		t.Fatal(err)
	}
	if value, err := s.keys.Open(stored.Headers[0].Sealed, stored.HeaderPlace("authorization")); err != nil || value != "Bearer secret" {
		t.Errorf("stored server = %+v, whose header opens as %q, %v", stored, value, err)
	}

	for _, body := range []string{
		`{"url": "https://mcp.example.com"}`,
		`{"transport": "sse", "url": "https://mcp.example.com"}`,
		`{"transport": "http", "url": "https://mcp.example.com", "command": "npx"}`,
		`{"transport": "stdio"}`,
		`{"transport": "stdio", "command": "npx", "url": "https://mcp.example.com"}`,
		`{"transport": "stdio", "command": "npx", "env": {"1A": "b"}}`,
		`{"transport": "stdio", "command": "npx", "args": ["a\u0000b"]}`,
	} {
		s.refused(http.StatusBadRequest, "PUT", "/v1/spaces/default/mcp-servers/a", body)
	}
}

func TestAgents(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	reviewer := s.create("agents", `{"name": "reviewer", "display_name": "The reviewer", "description": "Reviews changes", "sandbox": "codex",
		"instructions": "Be brief.", "provider": "models", "model": "a-model", "mcp_servers": ["web", "files"],
		"examples": ["Review this", "뭐가 바뀌었어?"], "look": "wren"}`)

	var read v1.Agent
	if status := s.request("GET", "/v1"+reviewer, "", &read); status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if read.Space != "default" || read.Name != "reviewer" || read.DisplayName != "The reviewer" || read.Description != "Reviews changes" ||
		read.Sandbox != "codex" || read.Instructions != "Be brief." || read.Provider != "models" || read.Model != "a-model" ||
		!slices.Equal(read.McpServers, []string{"web", "files"}) || !slices.Equal(read.Examples, []string{"Review this", "뭐가 바뀌었어?"}) ||
		read.Look != "wren" {
		t.Errorf("agent = %+v", read)
	}

	// The space may have no sandbox of the name yet.
	replaced := `{"provider": "models", "model": "b-model", "sandbox": "large"}`
	var changed v1.Agent
	if status := s.request("PUT", "/v1"+reviewer, replaced, &changed); status != http.StatusOK {
		t.Fatalf("replace: status %d", status)
	}
	if changed.Sandbox != "large" || changed.Model != "b-model" || changed.DisplayName != "" || changed.Description != "" ||
		len(changed.McpServers) != 0 || len(changed.Examples) != 0 || changed.Look != "" {
		t.Errorf("replaced agent = %+v", changed)
	}

	const model = `"model": "a-model", "provider": "models"`
	for _, body := range []string{
		`{` + model + `}`,
		`{` + model + `, "sandbox": "a sandbox"}`,
		`{"sandbox": "opencode", "model": "a-model"}`,
		`{"sandbox": "opencode", "model": "a-model", "provider": "a provider"}`,
		`{"sandbox": "opencode", "provider": "models"}`,
		`{` + model + `, "sandbox": "opencode", "mcp_servers": ["a server"]}`,
		`{` + model + `, "sandbox": "opencode", "mcp_servers": ["files", "files"]}`,
		`{` + model + `, "sandbox": "opencode", "display_name": "` + strings.Repeat("é", 101) + `"}`,
		`{` + model + `, "sandbox": "opencode", "examples": ["1", "2", "3", "4", "5", "6", "7"]}`,
		`{` + model + `, "sandbox": "opencode", "examples": ["Review this", " "]}`,
		`{` + model + `, "sandbox": "opencode", "examples": ["` + strings.Repeat("é", 501) + `"]}`,
		`{` + model + `, "sandbox": "opencode", "examples": ["a\u0000b"]}`,
		`{` + model + `, "sandbox": "opencode", "look": "` + strings.Repeat("é", 33) + `"}`,
		`{` + model + `, "sandbox": "opencode", "look": "\u0000"}`,
	} {
		s.refused(http.StatusBadRequest, "PUT", "/v1/spaces/default/agents/a", body)
	}
	s.create("agents", `{"name": "auditor", `+model+`, "sandbox": "opencode", "display_name": "`+strings.Repeat("é", 100)+`",
		"examples": ["1", "2", "3", "4", "5", "`+strings.Repeat("é", 500)+`"], "look": "`+strings.Repeat("é", 32)+`"}`)

	named := func(want ...string) {
		t.Helper()
		var listed v1.Agents
		s.request("GET", "/v1/spaces/default/agents", "", &listed)
		var names []string
		for _, agent := range listed.Agents {
			names = append(names, agent.Name)
		}
		if !slices.Equal(names, want) {
			t.Errorf("agents = %v, want %v", names, want)
		}
	}
	named("auditor", "reviewer")
	if status := s.request("DELETE", "/v1"+reviewer, "", nil); status != http.StatusNoContent {
		t.Fatalf("delete: status %d", status)
	}
	s.refused(http.StatusNotFound, "GET", "/v1"+reviewer, "")
	s.refused(http.StatusNotFound, "DELETE", "/v1"+reviewer, "")
	named("auditor")
	// The name is free for another.
	if status := s.request("PUT", "/v1"+reviewer, replaced, nil); status != http.StatusCreated {
		t.Errorf("put another agent of the name: status %d, want 201", status)
	}
}

// An agent is deleted at once, whatever its sessions are doing: it takes no
// message from then on, its turns stop, and its sessions end once they have.
func TestDeleteAWorkingAgent(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	agent := s.agent()
	remote := s.remote(agent, a2a.TransportProtocolHTTPJSON)
	running := tell(t, remote, saying("", "hello"))
	given := s.service.TurnWith(t, string(running.ID))
	given.Tell("started", started)
	behind := tell(t, remote, saying(running.ContextID, "and then"))

	if status := s.request("DELETE", "/v1"+agent, "", nil); status != http.StatusNoContent {
		t.Fatalf("delete: status %d", status)
	}
	s.refused(http.StatusNotFound, "GET", "/v1"+agent, "")
	for _, contextID := range []string{"", running.ContextID} {
		if _, err := remote.SendMessage(context.Background(), &a2a.SendMessageRequest{Message: saying(contextID, "another")}); codeOf(err) != "agent_deleted" {
			t.Errorf("a message in context %q: %v, want agent_deleted", contextID, err)
		}
	}
	if state := task(t, remote, behind.ID).Status.State; state != a2a.TaskStateCanceled {
		t.Errorf("the queued task is %s, want it canceled", state)
	}
	given.Stopped(t)
	var session v1.Session
	if s.request("GET", "/v1/sessions/"+running.ContextID, "", &session); session.EndedAt != nil {
		t.Error("the session ended before its turn had stopped")
	}
	given.Tell("finished", map[string]string{"stop_reason": "cancelled"})
	eventually(t, "the session ends with its agent", func() bool {
		var session v1.Session
		s.request("GET", "/v1/sessions/"+running.ContextID, "", &session)
		return session.EndedAt != nil && session.EndReason == "agent_deleted" && session.Sandbox == ""
	})
	if state := task(t, remote, running.ID).Status.State; state != a2a.TaskStateCanceled {
		t.Errorf("the running task is %s, want it canceled", state)
	}
}

// A provider at localhost reaches the host that the installation names in its
// place, at any port, whatever hosts the installation allows.
func TestALocalProviderIsAllowedAtAnyPort(t *testing.T) {
	t.Parallel()
	s := install(t, func(c *driver.Config) { c.Localhost = "host.example.com" }).supervisor()
	if status := s.request("PUT", "/v1/spaces/default/model-providers/local", `{"url": "http://localhost:47831/v1"}`, nil); status != http.StatusCreated {
		t.Errorf("PUT of a provider at localhost:47831: status %d, want 201", status)
	}
}
