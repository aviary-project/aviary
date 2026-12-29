package app

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubetesting "k8s.io/client-go/testing"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/credentials/credentialstest"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/sandbox/runnertest"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// The specs of an agent, and of the model provider and the MCP server that it
// names.
var (
	modelsSpec = map[string]any{
		"url": "https://models.example.com/v1", "apiKey": map[string]any{"secretRef": map[string]any{"name": "models", "key": "key"}},
	}
	webSpec = map[string]any{"http": map[string]any{
		"url": "https://tools.example.com/mcp", "headers": []any{map[string]any{"name": "X-Team", "value": "a"}},
	}}
	reviewerSpec = map[string]any{
		"displayName": "Code reviewer", "sandbox": "opencode", "provider": "models", "model": "a-model",
		"mcpServers": []any{"web"}, "instructions": "Review the change.",
	}
)

// sandboxSpec returns the spec of a sandbox of the image and size.
func sandboxSpec(image string, cpu, memory any) map[string]any {
	return map[string]any{"image": image, "resources": map[string]any{"limits": map[string]any{"cpu": cpu, "memory": memory}}}
}

// with returns the spec with the fields, in place of its own.
func with(spec, fields map[string]any) map[string]any {
	spec = maps.Clone(spec)
	maps.Copy(spec, fields)
	return spec
}

// declareReviewer declares the space with the agent reviewer, the provider models
// and the server web, and waits until they are ready.
func declareReviewer(t *testing.T, client *dynamicfake.FakeDynamicClient, space string) {
	t.Helper()
	secretIn(t, client, space, "models", "key", "sk-in-a-secret")
	// In whatever order.
	apply(t, client, spaces.Agents, space, "reviewer", reviewerSpec)
	apply(t, client, spaces.McpServers, space, "web", webSpec)
	declare(t, client, space)
	apply(t, client, spaces.ModelProviders, space, "models", modelsSpec)
	eventually(t, "the agent and what it names are ready", func() bool {
		content, _ := condition(t, client, space, "ContentReady")
		return content == "True" && isReady(t, client, spaces.Agents, space, "reviewer") && isReady(t, client, spaces.ModelProviders, space, "models")
	})
}

func isReady(t *testing.T, client *dynamicfake.FakeDynamicClient, of schema.GroupVersionResource, namespace, name string) bool {
	t.Helper()
	status, _ := conditionOf(t, client, of, namespace, name, "Ready")
	return status == "True"
}

// says waits until the resource says that it is not ready, and why.
func says(t *testing.T, client *dynamicfake.FakeDynamicClient, of schema.GroupVersionResource, namespace, name, why string) {
	t.Helper()
	eventually(t, name+" says "+why, func() bool {
		status, message := conditionOf(t, client, of, namespace, name, "Ready")
		return status == "False" && strings.Contains(message, why)
	})
}

// isThere reports whether the cluster has the resource, be it one that is being
// deleted.
func isThere(t *testing.T, client *dynamicfake.FakeDynamicClient, of schema.GroupVersionResource, namespace, name string) bool {
	t.Helper()
	_, err := client.Resource(of).Namespace(namespace).Get(context.Background(), name, metav1.GetOptions{})
	return err == nil
}

// turnIn sends the agent a message in the context, or in a new one if it is empty,
// and returns the task and the turn that the harness is given for it.
func (s *supervisor) turnIn(agent, contextID string) (*a2a.Task, *runnertest.Turn) {
	s.t.Helper()
	sent := tell(s.t, s.remote(agent, a2a.TransportProtocolHTTPJSON), saying(contextID, "hello"))
	given := s.service.TurnWith(s.t, string(sent.ID))
	given.Tell("started", started)
	return sent, given
}

// Once the installation takes images from fewer registries, nobody defines a sandbox of
// another image. One that a space has stays, and says so if it is declared.
func TestImagesOfOtherRegistries(t *testing.T) {
	t.Parallel()
	theirs := "ghcr.io/their-org/harness@sha256:" + strings.Repeat("2", 64)
	i, client := declaring(t)
	s := i.supervisor()
	declare(t, client, "team-a")
	apply(t, client, spaces.Sandboxes, "team-a", "large", sandboxSpec(theirs, "2", "4Gi"))
	eventually(t, "the sandbox is ready", func() bool { return isReady(t, client, spaces.Sandboxes, "team-a", "large") })
	s.stop()
	i.config.Registries = sandbox.Registries{"registry.example.com"}
	s = i.supervisor()
	says(t, client, spaces.Sandboxes, "team-a", "large", "this installation takes no sandbox images from ghcr.io/their-org/harness")
	var large v1.Sandbox
	if s.request("GET", "/v1/spaces/team-a/sandboxes/large", "", &large); large.Image != theirs {
		t.Errorf("the space has %+v, want it as it was", large)
	}
	const byHand = "/v1/spaces/default/sandboxes/large"
	if code := s.refused(http.StatusBadRequest, "PUT", byHand, sandboxOf(theirs, "2", "4Gi")); code != "image_not_allowed" {
		t.Errorf("an image of another registry: code %q, want image_not_allowed", code)
	}
	if status := s.request("PUT", byHand, sandboxOf(opencodeImage, "2", "4Gi"), nil); status != http.StatusCreated {
		t.Errorf("an image of the installation's: status %d, want 201", status)
	}
}

const reviewer = "/spaces/team-a/agents/reviewer"

// A ModelProvider, an MCPServer, a Sandbox and an Agent in the namespace of a Space
// declare what its space holds, in whatever order they come. What changes in them holds
// from the agent's next turn on, and what is deleted goes at once.
func TestDeclaredAgents(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declareReviewer(t, client, "team-a")
	var agent v1.Agent
	if s.request("GET", "/v1"+reviewer, "", &agent); !agent.Declared || agent.DisplayName != "Code reviewer" || !slices.Equal(agent.McpServers, []string{"web"}) {
		t.Errorf("the declared agent = %+v", agent)
	}
	var provider v1.Provider
	if s.request("GET", "/v1/spaces/team-a/model-providers/models", "", &provider); !provider.Declared ||
		!reflect.DeepEqual(provider.APIKey, &v1.Credential{SecretRef: &v1.KeyRef{Name: "models", Key: "key"}}) {
		t.Errorf("the declared provider = %+v", provider)
	}
	var server v1.McpServer
	if s.request("GET", "/v1/spaces/team-a/mcp-servers/web", "", &server); !server.Declared ||
		!reflect.DeepEqual(server.Headers, []v1.Header{{Name: "x-team", Credential: v1.Credential{Value: "a"}}}) {
		t.Errorf("the declared server = %+v", server)
	}
	apply(t, client, spaces.McpServers, "team-a", "clock", map[string]any{"stdio": map[string]any{
		"command": "uvx", "args": []any{"mcp-server-time"}, "env": map[string]any{"TZ": "Asia/Seoul"},
	}})
	eventually(t, "the server over stdio is ready", func() bool { return isReady(t, client, spaces.McpServers, "team-a", "clock") })
	if s.request("GET", "/v1/spaces/team-a/mcp-servers/clock", "", &server); server.Transport != v1.TransportStdio || server.Command != "uvx" ||
		!slices.Equal(server.Args, []string{"mcp-server-time"}) || !maps.Equal(server.Env, map[string]string{"TZ": "Asia/Seoul"}) {
		t.Errorf("the declared server over stdio = %+v", server)
	}
	apply(t, client, spaces.Sandboxes, "team-a", "large", sandboxSpec(codexImage, int64(4), "8Gi"))
	eventually(t, "the sandbox is ready", func() bool { return isReady(t, client, spaces.Sandboxes, "team-a", "large") })
	var large v1.Sandbox
	if s.request("GET", "/v1/spaces/team-a/sandboxes/large", "", &large); !large.Declared || large.Image != codexImage ||
		large.Resources != (v1.SandboxResources{Limits: v1.SandboxLimits{CPU: "4", Memory: "8Gi"}}) {
		t.Errorf("the declared sandbox = %+v", large)
	}
	for path, body := range map[string]string{
		"/spaces/team-a/sandboxes/large": sandboxOf(opencodeImage, "2", "4Gi"),
		reviewer:                         `{"sandbox": "opencode", "provider": "models", "model": "another"}`,
		// As it was read.
		"/spaces/team-a/model-providers/models": `{"url": "https://models.example.com", "api_key": {"secret_ref": {"name": "models", "key": "key"}}}`,
		"/spaces/team-a/mcp-servers/web":        `{"transport": "stdio", "command": "uvx"}`,
	} {
		for _, method := range []string{"PUT", "DELETE"} {
			if code := s.refused(http.StatusConflict, method, "/v1"+path, body); code != "declared" {
				t.Errorf("%s %s, which is declared: %s, want declared", method, path, code)
			}
		}
	}

	sent, given := s.turnIn(reviewer, "")
	if !strings.Contains(given.Instructions, "Review the change.") || given.Environment["AVIARY_LLM_MODEL"] != "a-model" ||
		!slices.ContainsFunc(given.McpServers, func(server runnertest.McpServer) bool { return server.Name == "web" }) {
		t.Errorf("the turn = %+v, want what the resources declare", given)
	}
	if key, err := s.keyFor(given, "https://models.example.com/v1"); err != nil || key != "sk-in-a-secret" {
		t.Errorf("the key = %q, %v, want that of the Secret in the namespace", key, err)
	}
	given.Tell("finished", map[string]string{"stop_reason": "end_turn"})
	apply(t, client, spaces.Agents, "team-a", "reviewer", with(reviewerSpec, map[string]any{"model": "another-model"}))
	eventually(t, "the agent has another model", func() bool {
		s.request("GET", "/v1"+reviewer, "", &agent)
		return agent.Model == "another-model"
	})
	if _, given = s.turnIn(reviewer, sent.ContextID); given.Environment["AVIARY_LLM_MODEL"] != "another-model" {
		t.Errorf("the model of the next turn = %s, want another-model", given.Environment["AVIARY_LLM_MODEL"])
	}

	remove(t, client, spaces.ModelProviders, "team-a", "models")
	says(t, client, spaces.Agents, "team-a", "reviewer", "the space has no model provider models")
	eventually(t, "the Space names the agent", func() bool {
		status, message := condition(t, client, "team-a", "ContentReady")
		return status == "False" && message == "not ready: Agent reviewer"
	})
	if key, err := s.keyFor(given, "https://models.example.com/v1"); err == nil {
		t.Errorf("the key of a provider that is deleted = %q", key)
	}
	apply(t, client, spaces.ModelProviders, "team-a", "models", modelsSpec)
	eventually(t, "the agent is ready again", func() bool { return isReady(t, client, spaces.Agents, "team-a", "reviewer") })

	apply(t, client, spaces.Agents, "team-a", "reviewer", with(reviewerSpec, map[string]any{"sandbox": "large"}))
	remove(t, client, spaces.Sandboxes, "team-a", "large")
	says(t, client, spaces.Agents, "team-a", "reviewer", "the space has no sandbox large")
	apply(t, client, spaces.Agents, "team-a", "reviewer", reviewerSpec)
	eventually(t, "the agent has a sandbox again", func() bool { return isReady(t, client, spaces.Agents, "team-a", "reviewer") })

	before := i.idOf(reviewer)
	remove(t, client, spaces.Agents, "team-a", "reviewer")
	given.Stopped(t)
	eventually(t, "the Agent goes, without waiting for the turn", func() bool { return !isThere(t, client, spaces.Agents, "team-a", "reviewer") })
	s.refused(http.StatusNotFound, "GET", "/v1"+reviewer, "")
	given.Tell("finished", map[string]string{"stop_reason": "cancelled"})
	eventually(t, "the session ends", func() bool {
		var session v1.Session
		s.request("GET", "/v1/sessions/"+sent.ContextID, "", &session)
		return session.EndReason == "agent_deleted"
	})
	apply(t, client, spaces.Agents, "team-a", "reviewer", reviewerSpec)
	eventually(t, "there is an agent of the name again", func() bool { return s.request("GET", "/v1"+reviewer, "", nil) == http.StatusOK })
	if i.idOf(reviewer) == before {
		t.Error("the deleted agent is back, want a new one of its name")
	}
}

// A resource that declares what no space can have says why. What it declared
// before stays as it was, and the others hold.
func TestDeclarationsThatCannotBe(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declareReviewer(t, client, "team-a")
	apply(t, client, spaces.Sandboxes, "team-a", "large", sandboxSpec(opencodeImage, "2", "4Gi"))
	eventually(t, "the sandbox is ready", func() bool { return isReady(t, client, spaces.Sandboxes, "team-a", "large") })
	paths := map[schema.GroupVersionResource]string{
		spaces.Agents: "/v1/spaces/team-a/agents", spaces.ModelProviders: "/v1/spaces/team-a/model-providers", spaces.McpServers: "/v1/spaces/team-a/mcp-servers",
		spaces.Sandboxes: "/v1/spaces/team-a/sandboxes",
	}
	was := map[string]map[string]any{}
	read := func(path string) map[string]any {
		t.Helper()
		var shown map[string]any
		s.request("GET", path, "", &shown)
		return shown
	}
	for of, name := range map[schema.GroupVersionResource]string{spaces.Agents: "reviewer", spaces.ModelProviders: "models", spaces.McpServers: "web", spaces.Sandboxes: "large"} {
		was[paths[of]+"/"+name] = read(paths[of] + "/" + name)
	}
	at := func(url string, more map[string]any) map[string]any {
		return map[string]any{"http": with(map[string]any{"url": url}, more)}
	}
	header := func(name string) map[string]any {
		return map[string]any{"headers": []any{map[string]any{"name": name, "value": "a"}}}
	}
	for _, test := range []struct {
		of   schema.GroupVersionResource
		name string
		spec map[string]any
		why  string
	}{
		{spaces.Agents, "writer", with(reviewerSpec, map[string]any{"sandbox": ""}), "sandbox must be the name of a sandbox"},
		{spaces.Sandboxes, "large", map[string]any{}, "image must be the address of an image"},
		{spaces.Sandboxes, "large", sandboxSpec(opencodeImage, "0", "8Gi"), "resources.limits must have a cpu above zero and a memory of at least 1Mi"},
		{spaces.Sandboxes, "large", sandboxSpec(opencodeImage, "2", "a lot"), "resources.limits must have a cpu above zero and a memory of at least 1Mi"},
		{spaces.Agents, "reviewer", with(reviewerSpec, map[string]any{"mcpServers": []any{"aviary"}}), "every agent has one of its own"},
		{spaces.Agents, "reviewer", with(reviewerSpec, map[string]any{"instructions": "a\x00b"}), "NUL character"},
		{spaces.ModelProviders, "models", with(modelsSpec, map[string]any{"url": "http://models.example.com/v1"}), "does not let sandboxes reach http://models.example.com"},
		{spaces.ModelProviders, "models", with(modelsSpec, map[string]any{"url": "https://*.example.com/v1"}), "url must name one host"},
		{spaces.ModelProviders, "models", with(modelsSpec, header("Authorization")), "headers cannot have authorization"},
		{spaces.ModelProviders, "models", with(modelsSpec, map[string]any{"apiKey": map[string]any{"value": "a\nb"}}), "the key must be the value of an HTTP header"},
		{spaces.ModelProviders, "models", map[string]any{"url": "https://models.example.com/v1", "auth": "UserToken"}, "callers do not sign in"},
		{spaces.McpServers, "web", map[string]any{}, "the transport is http or stdio"},
		{spaces.McpServers, "web", at("https://tools.example.com/mcp", header("Host")), "headers cannot have host, which is reserved"},
		{spaces.McpServers, "aviary", webSpec, "no MCP server is named aviary"},
	} {
		apply(t, client, test.of, "team-a", test.name, test.spec)
		says(t, client, test.of, "team-a", test.name, test.why)
		path := paths[test.of] + "/" + test.name
		if had, declared := was[path]; !declared {
			s.refused(http.StatusNotFound, "GET", path, "")
		} else if now := read(path); !reflect.DeepEqual(now, had) {
			t.Errorf("%s with %v = %v, want %v as before", path, test.spec, now, had)
		}
	}
	// Nothing is in the way of what is put right.
	apply(t, client, spaces.Agents, "team-a", "writer", reviewerSpec)
	eventually(t, "another agent is declared beside them", func() bool {
		return s.request("GET", "/v1/spaces/team-a/agents/writer", "", nil) == http.StatusOK
	})
}

// finalizers gives the resource these finalizers in place of its own.
func finalizers(t *testing.T, client *dynamicfake.FakeDynamicClient, of schema.GroupVersionResource, namespace, name string, given ...string) {
	t.Helper()
	resources := client.Resource(of).Namespace(namespace)
	resource, err := resources.Get(context.Background(), name, metav1.GetOptions{})
	if err == nil {
		resource.SetFinalizers(given)
		_, err = resources.Update(context.Background(), resource, metav1.UpdateOptions{})
	}
	if err != nil {
		t.Fatal(err)
	}
}

// An Agent that cannot be any more goes with the agent that it declared before,
// although whoever changed it took the finalizer away.
func TestAnAgentGoesWithWhatItDeclaredBefore(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declareReviewer(t, client, "team-a")
	apply(t, client, spaces.Agents, "team-a", "reviewer", with(reviewerSpec, map[string]any{"model": " "}))
	says(t, client, spaces.Agents, "team-a", "reviewer", "model is required")
	finalizers(t, client, spaces.Agents, "team-a", "reviewer")
	eventually(t, "the Agent has the finalizer again", func() bool {
		resource, err := client.Resource(spaces.Agents).Namespace("team-a").Get(context.Background(), "reviewer", metav1.GetOptions{})
		return err == nil && slices.Contains(resource.GetFinalizers(), spaces.Finalizer)
	})
	remove(t, client, spaces.Agents, "team-a", "reviewer")
	eventually(t, "the Agent goes", func() bool { return !isThere(t, client, spaces.Agents, "team-a", "reviewer") })
	s.refused(http.StatusNotFound, "GET", "/v1"+reviewer, "")
}

// A cluster whose policy refuses to have an Agent changed holds up only that Agent,
// which says so.
func TestAPolicyAgainstAnAgent(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	var refused atomic.Bool
	client.PrependReactor("patch", spaces.Agents.Resource, func(action kubetesting.Action) (bool, runtime.Object, error) {
		if !refused.Load() || action.GetSubresource() != "" || action.(kubetesting.PatchAction).GetName() != "writer" {
			return false, nil, nil
		}
		return true, nil, apierrors.NewForbidden(spaces.Agents.GroupResource(), "writer", errors.New("it needs a label"))
	})
	refused.Store(true)
	s := i.supervisor()
	apply(t, client, spaces.Agents, "team-a", "writer", reviewerSpec)
	apply(t, client, spaces.Agents, "team-a", "reviewer", with(reviewerSpec, map[string]any{"mcpServers": []any{}}))
	apply(t, client, spaces.ModelProviders, "team-a", "models", map[string]any{"url": "https://models.example.com/v1"})
	apply(t, client, spaces.McpServers, "team-a", "web", webSpec)
	declare(t, client, "team-a")
	eventually(t, "the other agent is ready", func() bool { return isReady(t, client, spaces.Agents, "team-a", "reviewer") })
	says(t, client, spaces.Agents, "team-a", "writer", "it needs a label")
	const writer = "/v1/spaces/team-a/agents/writer"
	s.refused(http.StatusNotFound, "GET", writer, "")
	refused.Store(false)
	eventually(t, "the agent is ready once it may be", func() bool { return isReady(t, client, spaces.Agents, "team-a", "writer") })

	refused.Store(true)
	remove(t, client, spaces.Agents, "team-a", "writer")
	eventually(t, "the agent is deleted", func() bool { return s.request("GET", writer, "", nil) == http.StatusNotFound })
	remove(t, client, spaces.Agents, "team-a", "reviewer")
	eventually(t, "the other Agent goes", func() bool { return !isThere(t, client, spaces.Agents, "team-a", "reviewer") })
	if !isThere(t, client, spaces.Agents, "team-a", "writer") {
		t.Fatal("the Agent went although the cluster keeps it")
	}
	refused.Store(false)
	eventually(t, "the Agent goes once it may", func() bool { return !isThere(t, client, spaces.Agents, "team-a", "writer") })
}

// A resource that names something which is not there holds, but it is not ready
// until that is.
func TestDeclarationsThatLackSomething(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declare(t, client, "team-a")
	stored := map[string]any{"storeRef": map[string]any{"name": "vault", "key": "openai"}}
	apply(t, client, spaces.ModelProviders, "team-a", "in-a-store", with(modelsSpec, map[string]any{"apiKey": stored}))
	apply(t, client, spaces.ModelProviders, "team-a", "in-a-secret", modelsSpec)
	apply(t, client, spaces.McpServers, "team-a", "web", map[string]any{"http": map[string]any{
		"url": "https://tools.example.com/mcp", "headers": []any{with(stored, map[string]any{"name": "x-key"})},
	}})
	apply(t, client, spaces.Agents, "team-a", "reviewer", with(reviewerSpec, map[string]any{"sandbox": "large", "mcpServers": []any{"web", "local"}}))
	says(t, client, spaces.ModelProviders, "team-a", "in-a-store", "the key: the space has no secret store vault")
	says(t, client, spaces.ModelProviders, "team-a", "in-a-secret", "the key: the Secret models: the namespace team-a has no Secret models")
	says(t, client, spaces.McpServers, "team-a", "web", "the header x-key: the space has no secret store vault")
	says(t, client, spaces.Agents, "team-a", "reviewer", "the space has no sandbox large, no model provider models, no MCP server local")
	eventually(t, "the Space names what is not ready", func() bool {
		status, message := condition(t, client, "team-a", "ContentReady")
		return status == "False" && message == "not ready: ModelProvider in-a-secret, ModelProvider in-a-store, MCPServer web, Agent reviewer"
	})
	if status, _ := condition(t, client, "team-a", "Ready"); status != "True" {
		t.Errorf("the Space is ready: %s, want True", status)
	}

	// What is missing may be registered by hand.
	path := "team-" + uuid.NewString()
	address := credentialstest.OpenBao(t, path, map[string]any{"openai": "sk-from-the-store"})
	if status := s.request("PUT", "/v1/spaces/team-a/secret-stores/vault",
		`{"vault": {"address": "`+address+`", "path": "`+path+`", "token": {"value": "test"}}}`, nil); status != http.StatusCreated {
		t.Fatalf("add the secret store: status %d", status)
	}
	s.create("model-providers", `{"space": "team-a", "name": "models", "url": "https://models.example.com/v1"}`)
	s.create("sandboxes", sandboxOf(opencodeImage, "2", "4Gi", `"space": "team-a"`, `"name": "large"`))
	s.create("mcp-servers", `{"space": "team-a", "name": "local", "transport": "stdio", "command": "uvx"}`)
	for name, of := range map[string]schema.GroupVersionResource{"in-a-store": spaces.ModelProviders, "web": spaces.McpServers, "reviewer": spaces.Agents} {
		eventually(t, name+" is ready", func() bool { return isReady(t, client, of, "team-a", name) })
	}
}

// An Agent takes over the agent of its name that was made by hand, with its
// conversations.
func TestAgentsTakeOverWhatWasMadeByHand(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	s.request("PUT", "/v1/spaces/team-a", "", nil)
	s.agent(`"space": "team-a"`, `"name": "reviewer"`)
	sent, given := s.turnIn(reviewer, "")
	given.Tell("finished", map[string]string{"stop_reason": "end_turn"})
	declare(t, client, "team-a")
	apply(t, client, spaces.Agents, "team-a", "reviewer", with(reviewerSpec, map[string]any{"mcpServers": []any{}}))
	eventually(t, "the Agent has taken the agent over", func() bool { return isReady(t, client, spaces.Agents, "team-a", "reviewer") })
	if _, given = s.turnIn(reviewer, sent.ContextID); !strings.Contains(given.Instructions, "Review the change.") {
		t.Errorf("the instructions of the next turn = %q, want those that are declared", given.Instructions)
	}
}

// What was declared is managed by hand while no Space declares the space. Once one
// does again, what it does not declare any more goes, but the agents stay, since
// nobody deleted them: they are managed by hand from then on.
func TestAgentsOfASpaceThatNothingDeclares(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declareReviewer(t, client, "team-a")
	before := i.idOf(reviewer)
	s.stop()

	client = i.cluster()
	s = i.supervisor()
	eventually(t, "no Space declares team-a", func() bool { return !s.spaces()["team-a"] })
	var agent v1.Agent
	if s.request("GET", "/v1"+reviewer, "", &agent); agent.Name != "reviewer" || agent.Declared {
		t.Errorf("the agent = %+v, want it managed by hand", agent)
	}
	declare(t, client, "team-a")
	eventually(t, "the provider goes", func() bool {
		return s.request("GET", "/v1/spaces/team-a/model-providers/models", "", nil) == http.StatusNotFound
	})
	if s.request("GET", "/v1"+reviewer, "", &agent); agent.Declared || i.idOf(reviewer) != before {
		t.Errorf("the agent = %+v, want the one that was declared before, managed by hand", agent)
	}
	if status := s.request("DELETE", "/v1"+reviewer, "", nil); status != http.StatusNoContent {
		t.Errorf("delete it by hand: status %d, want 204", status)
	}
}

// An Agent that is deleted while no Supervisor runs waits for one, which deletes
// its agent.
func TestAnAgentDeletedWhileNoSupervisorRuns(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declareReviewer(t, client, "team-a")
	s.stop()
	remove(t, client, spaces.Agents, "team-a", "reviewer")
	if !isThere(t, client, spaces.Agents, "team-a", "reviewer") {
		t.Fatal("the Agent went although no Supervisor has deleted its agent")
	}
	s = i.supervisor()
	eventually(t, "the Agent goes", func() bool { return !isThere(t, client, spaces.Agents, "team-a", "reviewer") })
	s.refused(http.StatusNotFound, "GET", "/v1"+reviewer, "")
}

// An Agent that goes takes only the agent that it declared: not one of the name that
// was made by hand after that was deleted, while the Agent waited for the cluster's
// API to let it go.
func TestAnAgentMadeByHandWhileItsAgentGoes(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	var away atomic.Bool
	client.PrependReactor("patch", spaces.Agents.Resource, func(action kubetesting.Action) (bool, runtime.Object, error) {
		if !away.Load() || action.GetSubresource() != "" {
			return false, nil, nil
		}
		return true, nil, apierrors.NewServiceUnavailable("the cluster's API is away")
	})
	s := i.supervisor()
	declareReviewer(t, client, "team-a")
	away.Store(true)
	remove(t, client, spaces.Agents, "team-a", "reviewer")
	eventually(t, "the declared agent is deleted", func() bool { return s.request("GET", "/v1"+reviewer, "", nil) == http.StatusNotFound })
	if status := s.request("PUT", "/v1"+reviewer, `{"sandbox": "opencode", "provider": "models", "model": "a-model"}`, nil); status != http.StatusCreated {
		t.Fatalf("create the agent by hand: status %d, want 201", status)
	}
	made := i.idOf(reviewer)
	away.Store(false)
	eventually(t, "the Agent goes", func() bool { return !isThere(t, client, spaces.Agents, "team-a", "reviewer") })
	if status := s.request("GET", "/v1"+reviewer, "", nil); status != http.StatusOK || i.idOf(reviewer) != made {
		t.Errorf("GET the agent that was made by hand: status %d, want it to stay", status)
	}
}

// A Sandbox that is larger than the workers says so, until they are larger.
func TestASandboxLargerThanTheWorkers(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	i.service.Pool(sandbox.Size{CPU: 2000, Memory: 4 << 30})
	i.supervisor()
	declare(t, client, "team-a")
	apply(t, client, spaces.Sandboxes, "team-a", "large", sandboxSpec(codexImage, "2", "8Gi"))
	says(t, client, spaces.Sandboxes, "team-a", "large", "no worker is as large as the sandbox")
	eventually(t, "the Space names it", func() bool {
		status, message := condition(t, client, "team-a", "ContentReady")
		return status == "False" && message == "not ready: Sandbox large"
	})
	i.service.Pool(sandbox.Size{CPU: 8000, Memory: 16 << 30})
	eventually(t, "it is ready with a larger worker", func() bool { return isReady(t, client, spaces.Sandboxes, "team-a", "large") })
}

// An Agent does not wait for a Space that is gone, as while its namespace is
// deleted, and declares nothing without one.
func TestAgentsWithoutASpace(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	i.supervisor()
	declareReviewer(t, client, "team-a")
	undeclare(t, client, "team-a")
	eventually(t, "the Space goes", func() bool { return !isDeclared(t, client, "team-a") })
	says(t, client, spaces.Agents, "team-a", "reviewer", "the namespace has no Space")
	remove(t, client, spaces.Agents, "team-a", "reviewer")
	eventually(t, "the Agent goes", func() bool { return !isThere(t, client, spaces.Agents, "team-a", "reviewer") })
	if _, err := i.store.SpaceNamed(context.Background(), "team-a"); err == nil {
		t.Error("the space is back")
	}
}

// A Supervisor whose copy lacks an Agent reads the cluster anew before it takes
// the agent for one that nothing declares.
func TestAnAgentThatACopyLacks(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declareReviewer(t, client, "team-a")
	s.stop()
	behind := i.cluster()
	declare(t, behind, "team-a")
	read := make(chan struct{}, 1)
	behind.PrependReactor("list", "*", func(action kubetesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() == "" {
			// A copy is made of all namespaces.
			return false, nil, nil
		}
		if action.GetResource() == spaces.Agents {
			select {
			case read <- struct{}{}:
			default:
			}
		}
		listed, err := client.Resource(action.GetResource()).Namespace(action.GetNamespace()).List(context.Background(), metav1.ListOptions{})
		return true, listed, err
	})
	i.supervisor()
	// Once it reads the resources for the second time, it is done with the first.
	for range 2 {
		select {
		case <-read:
		case <-time.After(patience):
			t.Fatal("the resources were not read anew")
		}
	}
	kept, err := i.store.Agents(context.Background(), i.space("team-a").ID)
	if err != nil || !slices.ContainsFunc(kept, func(agent store.Agent) bool { return agent.Name == "reviewer" && agent.Declared }) {
		t.Errorf("the agents = %+v, %v, want the reviewer still to be declared", kept, err)
	}
}
