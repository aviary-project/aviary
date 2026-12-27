package app

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	credprovider "go.ate.dev/substrate/api/credprovider/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubetesting "k8s.io/client-go/testing"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/credentials/credentialstest"
	"aviary/supervisor/internal/gateway"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/sandbox/runnertest"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// secretIn makes the Kubernetes Secret in the namespace.
func secretIn(t *testing.T, client *dynamicfake.FakeDynamicClient, namespace, name, key, value string) {
	t.Helper()
	made := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": name, "namespace": namespace},
		"data": map[string]any{key: base64.StdEncoding.EncodeToString([]byte(value))},
	}}
	if _, err := client.Resource(secrets).Namespace(namespace).Create(context.Background(), made, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

// turnOf sends the agent a message, and returns the turn that the harness is
// given for it.
func (s *supervisor) turnOf(agent string) *runnertest.Turn {
	s.t.Helper()
	sent := tell(s.t, s.remote(agent, a2a.TransportProtocolHTTPJSON), saying("", "hello"))
	given := s.service.TurnWith(s.t, string(sent.ID))
	given.Tell("started", started)
	return given
}

// keyFor asks for the key of the model provider at the URL, as the egress gateway
// does for a request of the turn's sandbox.
func (s *supervisor) keyFor(given *runnertest.Turn, url string) (string, error) {
	s.t.Helper()
	host, err := sandbox.HostOf(url)
	if err != nil {
		s.t.Fatal(err)
	}
	answer, err := s.gateway.FetchSecret(context.Background(), &credprovider.FetchSecretRequest{
		Uri: gateway.ModelKey(host), ActorSpiffeId: "spiffe://substrate-actor.local/actor/" + given.Sandbox,
	})
	return string(answer.GetOpaqueBytes()), err
}

// checkStore checks the secret store of the space, and what the check tells.
func (s *supervisor) checkStore(space, name string, reached bool, keys ...v1.SecretKey) {
	s.t.Helper()
	var checked v1.SecretStoreCheck
	if status := s.request("POST", "/v1/spaces/"+space+"/secret-stores/"+name+"/check", "", &checked); status != http.StatusOK ||
		checked.Reached != reached || (checked.Reason == "") != reached || !slices.Equal(checked.Keys, keys) {
		s.t.Errorf("the check of the store of %s = %d %+v, want reached %t and keys %+v", space, status, checked, reached, keys)
	}
}

// An editor registers a secret store, whose token no response shows, and names its
// keys in the space's providers: the egress gateway puts the values into the
// requests.
func TestSecretStores(t *testing.T) {
	t.Parallel()
	i := install(t)
	s := i.supervisor()
	path := "team-" + uuid.NewString()
	address := credentialstest.OpenBao(t, path, map[string]any{"openai": "sk-from-the-store\n"})
	const at = "/v1/spaces/default/secret-stores/vault"
	body := func(path, token string) string {
		return `{"vault": {"address": "` + address + `", "path": "` + path + `", "token": ` + token + `}}`
	}
	var put v1.SecretStore
	if status := s.request("PUT", at, body(path, `{"secret": {"value": "test"}}`), &put); status != http.StatusCreated {
		t.Fatalf("add a secret store: status %d, want 201", status)
	}
	shown := func(token *v1.Credential) bool {
		return token != nil && token.Value == "" && token.Secret != nil && *token.Secret == v1.Secret{Stored: true}
	}
	if put.Name != "vault" || put.Vault.Address != address || put.Vault.Mount != "secret" || put.Vault.Path != path || !shown(put.Vault.Token) {
		t.Errorf("the store = %+v", put)
	}
	// The token goes to no other server and reads no other secret without being
	// given again, and one in plain text is not shown either.
	for _, test := range []struct {
		what, body string
		status     int
	}{
		{"the same with the stored token", body(path, `{"secret": {"stored": true}}`), http.StatusOK},
		{"another path with the stored token", body("another", `{"secret": {"stored": true}}`), http.StatusBadRequest},
		{"no token", `{"vault": {"address": "` + address + `", "path": "` + path + `"}}`, http.StatusBadRequest},
		{"a token in a secret store", body(path, `{"store_ref": {"name": "vault", "key": "openai"}}`), http.StatusBadRequest},
		{"a token in a Kubernetes Secret", body(path, `{"secret_ref": {"name": "vault", "key": "token"}}`), http.StatusBadRequest},
		{"no path", body("", `{"value": "test"}`), http.StatusBadRequest},
		{"an address that is none", `{"vault": {"address": "vault", "path": "a", "token": {"value": "test"}}}`, http.StatusBadRequest},
		{"an address with a password", `{"vault": {"address": "https://me:hidden@vault.example.com", "path": "a", "token": {"value": "test"}}}`, http.StatusBadRequest},
		{"an address with a query", `{"vault": {"address": "https://vault.example.com?a=b", "path": "a", "token": {"value": "test"}}}`, http.StatusBadRequest},
		{"a path that leaves the secrets engine", body("../../sys/seal-status", `{"value": "test"}`), http.StatusBadRequest},
		{"a path with a NUL character", body(`a\u0000`, `{"value": "test"}`), http.StatusBadRequest},
		{"a token in plain text", body(path, `{"value": "test"}`), http.StatusOK},
		{"the same with that token, as stored", body(path, `{"secret": {"stored": true}}`), http.StatusOK},
	} {
		if status := s.request("PUT", at, test.body, nil); status != test.status {
			t.Errorf("replace the store by %s: status %d, want %d", test.what, status, test.status)
		}
	}
	var listed v1.SecretStores
	if s.request("GET", "/v1/spaces/default/secret-stores", "", &listed); len(listed.SecretStores) != 1 || !shown(listed.SecretStores[0].Vault.Token) {
		t.Errorf("the stores = %+v, want one without its token", listed)
	}

	const url = "https://models.example.com/v1"
	provider := func(key string) string {
		return `{"name": "models", "url": "` + url + `", "api_key": ` + key + `}`
	}
	for _, key := range []string{
		`{"store_ref": {"name": "vault", "key": "none"}}`,
		`{"store_ref": {"name": "none", "key": "openai"}}`,
		`{"store_ref": {"name": "vault", "key": "openai"}, "value": "sk"}`,
		`{"secret_ref": {"name": "openai", "key": "key"}}`,
	} {
		if code := s.refused(http.StatusBadRequest, "PUT", "/v1/spaces/default/model-providers/models", provider(key)); code != "invalid_request" {
			t.Errorf("a provider with the key %s: %s, want invalid_request", key, code)
		}
	}
	made := s.create("model-providers", provider(`{"store_ref": {"name": "vault", "key": "openai"}}`))
	var read v1.Provider
	if s.request("GET", "/v1"+made, "", &read); read.APIKey == nil || read.APIKey.StoreRef == nil || *read.APIKey.StoreRef != (v1.KeyRef{Name: "vault", Key: "openai"}) {
		t.Errorf("the provider = %+v, want its key named in the store", read)
	}
	given := s.turnOf(s.create("agents", `{"name": "an-agent", "harness": "opencode", "model": "a-model", "provider": "models"}`))
	if key, err := s.keyFor(given, url); err != nil || key != "sk-from-the-store" {
		t.Errorf("the key = %q, %v, want the value in the store without the end of its line", key, err)
	}

	s.checkStore("default", "vault", true, v1.SecretKey{Key: "openai", Present: true})
	// The check reads the store anew.
	credentialstest.OpenBao(t, path, map[string]any{"other": "sk-other"})
	s.checkStore("default", "vault", true, v1.SecretKey{Key: "openai"})
	if status := s.request("DELETE", at, "", nil); status != http.StatusNoContent {
		t.Errorf("delete the store: status %d, want 204", status)
	}
	if key, err := s.keyFor(given, url); err == nil {
		t.Errorf("the key in a store that is deleted = %q", key)
	}
	for method, path := range map[string]string{"GET": at, "DELETE": at, "POST": at + "/check"} {
		if code := s.refused(http.StatusNotFound, method, path, ""); code != "not_found" {
			t.Errorf("%s %s after the store is deleted: %s, want not_found", method, path, code)
		}
	}
}

// Who has a role in a space sees its secret stores, and only its editors change
// and check them.
func TestSecretStoresByRole(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.allow("default", store.RoleEditor, "leads")
	i.allow("default", store.RoleMember, "members")
	s := i.supervisor()
	_, of := groupTokens(t, issuer)
	const at = "/v1/spaces/default/secret-stores"
	body := `{"vault": {"address": "https://vault.example.com", "path": "team", "token": {"value": "a-token"}}}`
	for _, test := range []struct {
		group, method, path, body string
		status                    int
	}{
		{"members", "PUT", at + "/vault", body, http.StatusForbidden},
		{"others", "PUT", at + "/vault", body, http.StatusNotFound},
		{"leads", "PUT", at + "/vault", body, http.StatusCreated},
		{"members", "GET", at, "", http.StatusOK},
		{"members", "GET", at + "/vault", "", http.StatusOK},
		{"others", "GET", at, "", http.StatusNotFound},
		{"members", "POST", at + "/vault/check", "", http.StatusForbidden},
		{"members", "DELETE", at + "/vault", "", http.StatusForbidden},
		{"leads", "DELETE", at + "/vault", "", http.StatusNoContent},
	} {
		if status, _ := s.requestAs(of(test.group), test.method, test.path, test.body, nil); status != test.status {
			t.Errorf("%s %s by one of the %s: status %d, want %d", test.method, test.path, test.group, status, test.status)
		}
	}
}

// SecretStores in the namespace of a Space declare the secret stores of its space.
// Each says whether the Supervisors read it, with a token from a Secret of its own
// namespace, which must be granted to them.
func TestDeclaredSecretStores(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	// The cluster keeps the Secrets of team-d from the Supervisors.
	client.PrependReactor("get", secrets.Resource, func(action kubetesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() != "team-d" {
			return false, nil, nil
		}
		return true, nil, apierrors.NewForbidden(secrets.GroupResource(), "openbao", nil)
	})
	path := "team-" + uuid.NewString()
	address := credentialstest.OpenBao(t, path, map[string]any{"openai": "sk-from-the-store"})
	secretIn(t, client, "team-a", "openbao", "token", "test")
	s := i.supervisor()
	spec := func(token map[string]any) map[string]any {
		return map[string]any{"vault": map[string]any{"address": address, "path": path, "token": token}}
	}
	inSecret := spec(map[string]any{"secretRef": map[string]any{"name": "openbao", "key": "token"}})
	for name, declared := range map[string]map[string]any{
		"team-a": inSecret, "team-b": spec(map[string]any{"value": "a-wrong-token"}), "team-c": inSecret, "team-d": inSecret,
	} {
		declare(t, client, name)
		apply(t, client, spaces.SecretStores, name, "vault", declared)
	}
	for name, why := range map[string]string{
		"team-a": "", "team-b": "permission denied", "team-c": "the namespace team-c has no Secret openbao",
		"team-d": "a RoleBinding in the namespace team-d must let them",
	} {
		eventually(t, "the store of "+name+" says whether it is read", func() bool {
			status, message := conditionOf(t, client, spaces.SecretStores, name, "vault", "Ready")
			return why == "" && status == "True" || why != "" && status == "False" && strings.Contains(message, why)
		})
	}
	var read v1.SecretStore
	if s.request("GET", "/v1/spaces/team-a/secret-stores/vault", "", &read); !read.Declared || read.Vault.Mount != "secret" ||
		read.Vault.Token.SecretRef == nil || *read.Vault.Token.SecretRef != (v1.KeyRef{Name: "openbao", Key: "token"}) {
		t.Errorf("the declared store = %+v", read)
	}
	const at = "/v1/spaces/team-a/secret-stores/vault"
	for method, body := range map[string]string{"PUT": `{"vault": {"address": "https://vault.example.com", "path": "a", "token": {"value": "a"}}}`, "DELETE": ""} {
		if code := s.refused(http.StatusConflict, method, at, body); code != "declared" {
			t.Errorf("%s of a declared store: %s, want declared", method, code)
		}
	}
	s.checkStore("team-a", "vault", true)
	s.checkStore("team-b", "vault", false)

	// A store that cannot be stays as it was, and one that is deleted goes.
	apply(t, client, spaces.SecretStores, "team-a", "vault", map[string]any{"vault": map[string]any{"address": "vault", "path": path, "token": map[string]any{"value": "test"}}})
	eventually(t, "the store says why it cannot be", func() bool {
		status, message := conditionOf(t, client, spaces.SecretStores, "team-a", "vault", "Ready")
		return status == "False" && strings.Contains(message, "vault.address")
	})
	s.checkStore("team-a", "vault", true)
	if err := client.Resource(spaces.SecretStores).Namespace("team-a").Delete(context.Background(), "vault", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the store goes", func() bool { return s.request("GET", at, "", nil) == http.StatusNotFound })
}

// A secret store that a SecretStore declared, with its token in a Kubernetes
// Secret, is changed by hand once no Space declares its space, with a token that is
// given then.
func TestASecretStoreThatNothingDeclares(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declare(t, client, "team-a")
	vault := map[string]any{"address": "https://vault.example.com", "path": "team", "token": map[string]any{"secretRef": map[string]any{"name": "openbao", "key": "token"}}}
	apply(t, client, spaces.SecretStores, "team-a", "vault", map[string]any{"vault": vault})
	const at = "/v1/spaces/team-a/secret-stores/vault"
	eventually(t, "the store is there", func() bool { return s.request("GET", at, "", nil) == http.StatusOK })
	s.stop()

	i.cluster()
	s = i.supervisor()
	eventually(t, "no Space declares team-a", func() bool { return !s.spaces()["team-a"] })
	for _, test := range []struct {
		token  string
		status int
	}{{`{"secret": {"stored": true}}`, http.StatusBadRequest}, {`{"value": "test"}`, http.StatusOK}} {
		if status := s.request("PUT", at, `{"vault": {"address": "https://vault.example.com", "path": "team", "token": `+test.token+`}}`, nil); status != test.status {
			t.Errorf("replace the store with the token %s: status %d, want %d", test.token, status, test.status)
		}
	}
}

// Supervisors that found different things as they read a secret store each record
// that as they look at the space, and not as the other did.
func TestSupervisorsThatDisagreeAboutASecretStore(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	var asked, told atomic.Int32
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if asked.Add(1) > 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(`{"data": {"data": {}}}`))
	}))
	t.Cleanup(vault.Close)
	client.PrependReactor("patch", spaces.SecretStores.Resource, func(kubetesting.Action) (bool, runtime.Object, error) {
		told.Add(1)
		return false, nil, nil
	})
	ready := func(want string) func() bool {
		return func() bool {
			status, _ := conditionOf(t, client, spaces.SecretStores, "team-a", "vault", "Ready")
			return status == want
		}
	}
	i.supervisor()
	declare(t, client, "team-a")
	apply(t, client, spaces.SecretStores, "team-a", "vault", map[string]any{"vault": map[string]any{
		"address": vault.URL, "path": "team", "token": map[string]any{"value": "a-token"},
	}})
	eventually(t, "the first Supervisor has read the store", ready("True"))
	i.supervisor()
	eventually(t, "the second has not", ready("False"))
	began, before := time.Now(), told.Load()
	eventually(t, "the first says so again", ready("True"))
	eventually(t, "and the second", ready("False"))
	if looks, times := int32(time.Since(began)/spacesEvery)+2, told.Load()-before; times > 2*looks {
		t.Errorf("they told the store %d times in %d looks", times, looks)
	}
}
