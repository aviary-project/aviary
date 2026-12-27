package app

import (
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	vaultapi "github.com/hashicorp/vault/api"
	credprovider "go.ate.dev/substrate/api/credprovider/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubetesting "k8s.io/client-go/testing"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/gateway"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

func init() {
	spacesEvery = 100 * time.Millisecond
}

// declaring returns an installation whose Supervisors follow the Space
// resources of a fake cluster.
func declaring(t *testing.T) (*installation, *dynamicfake.FakeDynamicClient) {
	t.Helper()
	i := install(t)
	return i, i.cluster()
}

// cluster gives the installation a fake cluster, whose Space resources its
// Supervisors follow.
func (i *installation) cluster() *dynamicfake.FakeDynamicClient {
	client := cluster()
	i.making.client = client
	return client
}

// cluster returns a fake cluster. As a real one does, it keeps a Space that
// has finalizers when it is deleted, until the last of them is removed.
func cluster() *dynamicfake.FakeDynamicClient {
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			spaces.Resource: "SpaceList", spaces.AccessRules: "AccessRuleList", {Version: "v1", Resource: "secrets"}: "SecretList",
		})
	tracker := client.Tracker()
	react := kubetesting.ObjectReaction(tracker)
	client.PrependReactor("delete", spaces.Resource.Resource, func(action kubetesting.Action) (bool, runtime.Object, error) {
		kept, err := tracker.Get(action.GetResource(), action.GetNamespace(), action.(kubetesting.DeleteAction).GetName())
		if err != nil {
			return true, nil, err
		}
		space := kept.(*unstructured.Unstructured)
		if len(space.GetFinalizers()) == 0 {
			return react(action)
		}
		now := metav1.Now()
		space.SetDeletionTimestamp(&now)
		return true, nil, tracker.Update(action.GetResource(), space, action.GetNamespace())
	})
	client.PrependReactor("patch", spaces.Resource.Resource, func(action kubetesting.Action) (bool, runtime.Object, error) {
		handled, patched, err := react(action)
		if space, _ := patched.(*unstructured.Unstructured); err == nil && space.GetDeletionTimestamp() != nil && len(space.GetFinalizers()) == 0 {
			err = tracker.Delete(action.GetResource(), action.GetNamespace(), space.GetName())
		}
		return handled, patched, err
	})
	return client
}

// declare has a Space declare the space, with the spec if one is given.
func declare(t *testing.T, client *dynamicfake.FakeDynamicClient, name string, spec ...map[string]any) {
	t.Helper()
	of := map[string]any{}
	if len(spec) > 0 {
		of = spec[0]
	}
	apply(t, client, spaces.Resource, name, spaces.Name, of)
}

// apply makes the resource in the namespace, or replaces the spec of the one of
// the name.
func apply(t *testing.T, client *dynamicfake.FakeDynamicClient, of schema.GroupVersionResource, namespace, name string, spec map[string]any) {
	t.Helper()
	resources := client.Resource(of).Namespace(namespace)
	resource, err := resources.Get(context.Background(), name, metav1.GetOptions{})
	if err == nil {
		resource.Object["spec"] = spec
		resource.SetGeneration(resource.GetGeneration() + 1)
		_, err = resources.Update(context.Background(), resource, metav1.UpdateOptions{})
	} else if apierrors.IsNotFound(err) {
		kind := map[schema.GroupVersionResource]string{spaces.Resource: "Space", spaces.AccessRules: "AccessRule"}[of]
		_, err = resources.Create(context.Background(), &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": of.GroupVersion().String(), "kind": kind, "spec": spec,
			"metadata": map[string]any{"name": name, "namespace": namespace, "generation": int64(1)},
		}}, metav1.CreateOptions{})
	}
	if err != nil {
		t.Fatal(err)
	}
}

// undeclare deletes the space's Space.
func undeclare(t *testing.T, client *dynamicfake.FakeDynamicClient, name string) {
	t.Helper()
	if err := client.Resource(spaces.Resource).Namespace(name).Delete(context.Background(), spaces.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
}

// isDeclared reports whether the cluster has the space's Space, be it one that
// is being deleted.
func isDeclared(t *testing.T, client *dynamicfake.FakeDynamicClient, name string) bool {
	t.Helper()
	_, err := client.Resource(spaces.Resource).Namespace(name).Get(context.Background(), spaces.Name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	return err == nil
}

// atespaceOf returns the atespace that the status of the space's Space names,
// if it is ready.
func atespaceOf(t *testing.T, client *dynamicfake.FakeDynamicClient, name string) string {
	t.Helper()
	read, err := client.Resource(spaces.Resource).Namespace(name).Get(context.Background(), spaces.Name, metav1.GetOptions{})
	if err != nil {
		return ""
	}
	conditions, _, _ := unstructured.NestedSlice(read.Object, "status", "conditions")
	for _, condition := range conditions {
		if fields, _ := condition.(map[string]any); fields["type"] == "Ready" && fields["status"] == "True" {
			atespace, _, _ := unstructured.NestedString(read.Object, "status", "atespace")
			return atespace
		}
	}
	return ""
}

// spaces returns the names of the spaces, each with whether a Space declares it.
func (s *supervisor) spaces() map[string]bool {
	s.t.Helper()
	var listed v1.Spaces
	if status := s.request("GET", "/v1/spaces", "", &listed); status != http.StatusOK {
		s.t.Fatalf("list the spaces: status %d", status)
	}
	declared := map[string]bool{}
	for _, space := range listed.Spaces {
		declared[space.Name] = space.Declared
	}
	return declared
}

// atespace returns the atespace of the space.
func (i *installation) atespace(name string) string {
	i.t.Helper()
	space, err := i.store.SpaceNamed(context.Background(), name)
	if err != nil {
		i.t.Fatal(err)
	}
	return space.Atespace
}

// Spaces can be made and deleted by hand, without a cluster that declares any.
// Deleting one deletes all that is in it, as for a Space.
func TestSpacesMadeByHand(t *testing.T) {
	t.Parallel()
	i := install(t)
	s := i.supervisor()
	for _, wrong := range []string{"Team-A", "team_a", "-team", strings.Repeat("a", 57), "team%2Fa"} {
		if code := s.refused(http.StatusBadRequest, "PUT", "/v1/spaces/"+wrong, ""); code != "invalid_request" {
			t.Errorf("create the space %s: %s, want invalid_request", wrong, code)
		}
	}
	// However many create it at once, there is one.
	statuses := make(chan int)
	for range 4 {
		go func() { statuses <- s.request("PUT", "/v1/spaces/team-a", "", nil) }()
	}
	created := map[int]int{}
	for range 4 {
		created[<-statuses]++
	}
	if !maps.Equal(created, map[int]int{http.StatusCreated: 1, http.StatusOK: 3}) {
		t.Errorf("creating a space at once four times: statuses %v, want one 201 and 200 for the rest", created)
	}
	if got := s.spaces(); !maps.Equal(got, map[string]bool{"default": false, "team-a": false}) {
		t.Errorf("spaces = %v, want default and team-a, which no Space declares", got)
	}
	request, err := http.NewRequest("PUT", s.api+"/v1/spaces/team-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("If-None-Match", "*")
	response, err := httpClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("create a space that there is, unless there is one: status %d, want 412", response.StatusCode)
	}

	atespace := i.atespace("team-a")
	agent := s.inSpace("team-a")
	remote := s.remote(agent, a2a.TransportProtocolHTTPJSON)
	given := s.service.TurnWith(t, string(tell(t, remote, saying("", "hello")).ID))
	if !strings.HasPrefix(atespace, "team-a-") || !strings.HasPrefix(given.Sandbox, atespace+"/session-") {
		t.Errorf("the sandbox = %s, want it in the space's atespace %s, which begins with its name", given.Sandbox, atespace)
	}
	given.Tell("started", started)
	if status := s.request("DELETE", "/v1/spaces/team-a", "", nil); status != http.StatusNoContent {
		t.Fatalf("delete the space: status %d, want 204", status)
	}
	given.Stopped(t)
	s.refused(http.StatusNotFound, "DELETE", "/v1/spaces/team-a", "")
	s.refused(http.StatusNotFound, "GET", "/v1/agents/"+agent, "")
	if _, err := remote.SendMessage(context.Background(), &a2a.SendMessageRequest{Message: saying("", "another")}); codeOf(err) != "agent_deleted" {
		t.Errorf("a message to the agent of the deleted space: %v, want agent_deleted", err)
	}
	// A space of the same name is a new one, before the old one is emptied.
	if status := s.request("PUT", "/v1/spaces/team-a", "", nil); status != http.StatusCreated || i.atespace("team-a") == atespace {
		t.Errorf("create the space again: status %d, in the atespace %s, want 201 in a new one", status, i.atespace("team-a"))
	}
	given.Tell("finished", map[string]string{"stop_reason": "cancelled"})
	eventually(t, "the deleted space is emptied", func() bool { return !i.service.Atespace(atespace) })
	if !i.service.Atespace(i.atespace("team-a")) {
		t.Error("the atespace of the new space is gone")
	}
}

// unanswering is a Substrate that makes no atespaces until answers is set.
type unanswering struct {
	sandboxes
	answers *atomic.Bool
}

func (s unanswering) CreateAtespace(ctx context.Context, atespace string) error {
	if !s.answers.Load() {
		return errors.New("Substrate does not answer")
	}
	return s.sandboxes.CreateAtespace(ctx, atespace)
}

// A space that is made while Substrate does not answer gets its atespace once
// it does.
func TestASpaceMadeWithoutSubstrate(t *testing.T) {
	t.Parallel()
	i := install(t)
	var answers atomic.Bool
	s, stop, stopped := i.start(i.listen(), unanswering{i.service, &answers})
	defer func() { stop(); <-stopped }()
	if status := s.request("PUT", "/v1/spaces/team-a", "", nil); status != http.StatusCreated {
		t.Fatalf("create the space: status %d, want 201", status)
	}
	atespace := i.atespace("team-a")
	if i.service.Atespace(atespace) {
		t.Fatal("the atespace exists although Substrate does not answer")
	}
	answers.Store(true)
	eventually(t, "the atespace is made", func() bool { return i.service.Atespace(atespace) })
}

// Only administrators make and delete spaces by hand, and nobody does where
// spaces are only declared.
func TestWhoMakesSpaces(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	issuer := signInTo(t, i)
	declare(t, client, "team-a")
	s := i.supervisor()
	eventually(t, "team-a is ready", func() bool { return atespaceOf(t, client, "team-a") != "" })
	i.allow("team-a", store.RoleEditor, "team-a-leads")
	locked := *i
	locked.making.editable = false
	only := locked.supervisor()
	admin := issuer.TokenWith(t, map[string]any{"sub": "ada", "groups": []string{"aviary-admins"}})
	lead := issuer.TokenWith(t, map[string]any{"sub": "lee", "groups": []string{"team-a-leads"}})
	for _, test := range []struct {
		what         string
		s            *supervisor
		token        string
		method, name string
		status       int
		code         string
	}{
		{"an editor creates a space", s, lead, "PUT", "team-b", http.StatusForbidden, "forbidden"},
		{"an editor deletes their space", s, lead, "DELETE", "team-a", http.StatusForbidden, "forbidden"},
		{"an editor deletes a space that they do not see", s, lead, "DELETE", "default", http.StatusForbidden, "forbidden"},
		{"an administrator deletes a declared space", s, admin, "DELETE", "team-a", http.StatusConflict, "declared"},
		{"an administrator creates a space where they are only declared", only, admin, "PUT", "team-b", http.StatusConflict, "declared"},
		{"an administrator deletes a space where they are only declared", only, admin, "DELETE", "default", http.StatusConflict, "declared"},
	} {
		if status, code := test.s.refusedAs(test.token, test.method, "/v1/spaces/"+test.name, ""); status != test.status || code != test.code {
			t.Errorf("%s: %d %s, want %d %s", test.what, status, code, test.status, test.code)
		}
	}
	if status, _ := s.requestAs(admin, "PUT", "/v1/spaces/team-b", "", nil); status != http.StatusCreated {
		t.Errorf("an administrator creates a space: status %d, want 201", status)
	}
	for _, test := range []struct {
		what     string
		s        *supervisor
		token    string
		editable bool
	}{{"an administrator", s, admin, true}, {"an editor", s, lead, false}, {"an administrator where spaces are only declared", only, admin, false}} {
		var listed v1.Spaces
		if test.s.requestAs(test.token, "GET", "/v1/spaces", "", &listed); listed.Editable != test.editable {
			t.Errorf("the spaces are editable for %s: %t, want %t", test.what, listed.Editable, test.editable)
		}
	}
}

// A Space takes over the space of its name that was made by hand, with all that
// is in it.
func TestASpaceTakesOverWhatWasMadeByHand(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	s.request("PUT", "/v1/spaces/team-a", "", nil)
	atespace, agent := i.atespace("team-a"), s.inSpace("team-a")
	declare(t, client, "team-a")
	eventually(t, "the Space is ready with the space's atespace", func() bool { return atespaceOf(t, client, "team-a") == atespace })
	if got := s.spaces(); !got["team-a"] {
		t.Errorf("spaces = %v, want team-a to be declared", got)
	}
	if code := s.refused(http.StatusConflict, "DELETE", "/v1/spaces/team-a", ""); code != "declared" {
		t.Errorf("delete the declared space by hand: %s, want declared", code)
	}
	if status := s.request("GET", "/v1/agents/"+agent, "", nil); status != http.StatusOK {
		t.Errorf("GET the agent of the space: status %d, want 200", status)
	}
	undeclare(t, client, "team-a")
	eventually(t, "the space is deleted with its Space", func() bool { return !i.service.Atespace(atespace) })
}

// A Space in a namespace whose name no space can have declares none, and says
// so.
func TestANamespaceWhoseNameNoSpaceCanHave(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	name := strings.Repeat("a", 57)
	declare(t, client, name)
	eventually(t, "the Space says why it declares no space", func() bool {
		status, message := condition(t, client, name, "Ready")
		return status == "False" && strings.Contains(message, "the name of this namespace") && strings.Contains(message, "at most 56 characters")
	})
	if got := s.spaces(); !maps.Equal(got, map[string]bool{"default": false}) {
		t.Errorf("spaces = %v, want only default", got)
	}
}

// A Space makes a space with an atespace of its own, in which the sessions
// of the space's agents have their sandboxes. Deleting the Space deletes the
// space with all that is in it: its agents take no message from then on, and
// what is left goes once their turns have stopped.
func TestSpacesFollowTheirDeclarations(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declare(t, client, "team-a")
	var atespace string
	eventually(t, "team-a is ready", func() bool {
		atespace = atespaceOf(t, client, "team-a")
		return atespace != ""
	})
	if !strings.HasPrefix(atespace, "team-a-") || !i.service.Atespace(atespace) {
		t.Errorf("the atespace of team-a = %q, want team-a- and a suffix, and to exist", atespace)
	}
	if got := s.spaces(); !maps.Equal(got, map[string]bool{"default": false, "team-a": true}) {
		t.Errorf("spaces = %v, want default, and team-a, which a Space declares", got)
	}

	provider := s.create("/v1/providers", `{"space": "team-a", "name": "models", "url": "https://models.example.com/v1", "api_key": {"secret": {"value": "sk-a-key"}}}`)
	elsewhere := s.create("/v1/providers", `{"name": "models", "url": "https://models.example.com/v1"}`)
	if code := s.refused(http.StatusBadRequest, "POST", "/v1/agents", `{"space": "team-a", "name": "an agent", "harness": "opencode", "model": "a-model", "provider": "`+elsewhere+`"}`); code != "invalid_request" {
		t.Errorf("an agent with a provider of another space: %s, want invalid_request", code)
	}
	agent := s.create("/v1/agents", `{"space": "team-a", "name": "an agent", "harness": "opencode", "model": "a-model", "provider": "`+provider+`"}`)
	remote := s.remote(agent, a2a.TransportProtocolHTTPJSON)
	sent := tell(t, remote, saying("", "hello"))
	given := s.service.TurnWith(t, string(sent.ID))
	if !strings.HasPrefix(given.Sandbox, atespace+"/session-") {
		t.Errorf("the sandbox = %s, want it in %s", given.Sandbox, atespace)
	}
	given.Tell("started", started)

	// The egress gateway gives the provider's key to the sandbox in the
	// space's atespace, and to no sandbox of that name elsewhere.
	host, err := sandbox.HostOf("https://models.example.com/v1")
	if err != nil {
		t.Fatal(err)
	}
	key := gateway.ModelKey(host)
	answer, err := s.gateway.FetchSecret(context.Background(), &credprovider.FetchSecretRequest{
		Uri: key, ActorSpiffeId: "spiffe://substrate-actor.local/actor/" + given.Sandbox,
	})
	if err != nil || string(answer.GetOpaqueBytes()) != "sk-a-key" {
		t.Errorf("FetchSecret for the space's sandbox = %v, %v", answer, err)
	}
	if _, err := s.gateway.FetchSecret(context.Background(), &credprovider.FetchSecretRequest{
		Uri: key, ActorSpiffeId: "spiffe://substrate-actor.local/actor/default/" + strings.TrimPrefix(given.Sandbox, atespace+"/"),
	}); status.Code(err) != codes.PermissionDenied {
		t.Errorf("FetchSecret for a sandbox of that name in another atespace: %v, want PermissionDenied", err)
	}

	undeclare(t, client, "team-a")
	given.Stopped(t)
	eventually(t, "the Space goes, without waiting for the turn", func() bool { return !isDeclared(t, client, "team-a") })
	if status := s.request("GET", "/v1/agents/"+agent, "", nil); status != http.StatusNotFound {
		t.Errorf("GET the agent of the deleted space: status %d, want 404", status)
	}
	for _, contextID := range []string{"", sent.ContextID} {
		if _, err := remote.SendMessage(context.Background(), &a2a.SendMessageRequest{Message: saying(contextID, "another")}); codeOf(err) != "agent_deleted" {
			t.Errorf("a message to the agent of the deleted space, in context %q: %v, want agent_deleted", contextID, err)
		}
	}
	if !i.service.Atespace(atespace) {
		t.Fatal("space removed before its running turn stopped")
	}
	given.Tell("finished", map[string]string{"stop_reason": "cancelled"})
	eventually(t, "team-a is emptied", func() bool { return !i.service.Atespace(atespace) })
	var session v1.Session
	if s.request("GET", "/v1/sessions/"+sent.ContextID, "", &session); session.EndedAt == nil {
		t.Errorf("the session of the deleted space = %+v, want it ended", session)
	}
	if status := s.request("GET", "/v1/providers/"+provider, "", nil); status != http.StatusNotFound {
		t.Errorf("GET the provider of the deleted space: status %d, want 404", status)
	}
	if got := s.spaces(); !maps.Equal(got, map[string]bool{"default": false}) {
		t.Errorf("spaces after team-a is deleted = %v, want only default", got)
	}

	// A space of the same name later has an atespace of a new name.
	declare(t, client, "team-a")
	eventually(t, "team-a is ready again", func() bool {
		again := atespaceOf(t, client, "team-a")
		return again != "" && again != atespace
	})
}

// inSpace registers an agent, with a provider, in the space.
func (s *supervisor) inSpace(name string) string {
	s.t.Helper()
	provider := s.create("/v1/providers", `{"space": "`+name+`", "name": "models", "url": "https://models.example.com/v1"}`)
	return s.create("/v1/agents", `{"space": "`+name+`", "name": "an agent", "harness": "opencode", "model": "m", "provider": "`+provider+`"}`)
}

// That a cluster has no Space of a space deletes nothing: it may be a new one
// with the database of another. The space is managed by hand then, until a
// Space declares it again.
func TestASpaceThatNothingDeclaresStays(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	for _, name := range []string{"team-a", "team-b"} {
		declare(t, client, name)
		eventually(t, name+" is ready", func() bool { return atespaceOf(t, client, name) != "" })
	}
	atespace, agent := i.atespace("team-a"), s.inSpace("team-a")
	s.stop()

	client = i.cluster()
	s = i.supervisor()
	eventually(t, "no Space declares the spaces", func() bool {
		return maps.Equal(s.spaces(), map[string]bool{"default": false, "team-a": false, "team-b": false})
	})
	if status := s.request("GET", "/v1/agents/"+agent, "", nil); status != http.StatusOK {
		t.Errorf("GET the agent of team-a: status %d, want 200", status)
	}
	if status := s.request("DELETE", "/v1/spaces/team-b", "", nil); status != http.StatusNoContent {
		t.Errorf("delete the space that nothing declares: status %d, want 204", status)
	}
	declare(t, client, "team-a")
	eventually(t, "team-a is declared again", func() bool { return atespaceOf(t, client, "team-a") == atespace })
	if got := s.spaces(); !maps.Equal(got, map[string]bool{"default": false, "team-a": true}) {
		t.Errorf("spaces = %v, want default, and team-a, which a Space declares", got)
	}
}

// A Supervisor whose copy lacks a Space reads the cluster anew before it takes
// the space for one that nothing declares.
func TestASpaceThatACopyLacks(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declare(t, client, "team-a")
	eventually(t, "team-a is ready", func() bool { return atespaceOf(t, client, "team-a") != "" })
	s.stop()
	read := make(chan struct{}, 1)
	behind := i.cluster()
	behind.PrependReactor("get", spaces.Resource.Resource, func(action kubetesting.Action) (bool, runtime.Object, error) {
		select {
		case read <- struct{}{}:
		default:
		}
		space, err := client.Tracker().Get(action.GetResource(), action.GetNamespace(), action.(kubetesting.GetAction).GetName())
		return true, space, err
	})
	s = i.supervisor()
	// Once it reads the Space for the second time, it is done with the first.
	for range 2 {
		select {
		case <-read:
		case <-time.After(patience):
			t.Fatal("the Space was not read anew")
		}
	}
	if got := s.spaces(); !got["team-a"] {
		t.Errorf("spaces = %v, want team-a still to be declared", got)
	}
}

// A Space that is deleted while no Supervisor runs waits for one, which
// deletes its space.
func TestASpaceDeletedWhileNoSupervisorRuns(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	declare(t, client, "team-a")
	var atespace string
	eventually(t, "team-a is ready", func() bool {
		atespace = atespaceOf(t, client, "team-a")
		return atespace != ""
	})
	agent := s.inSpace("team-a")
	s.stop()
	undeclare(t, client, "team-a")
	if !isDeclared(t, client, "team-a") {
		t.Fatal("the Space went although no Supervisor has deleted its space")
	}
	s = i.supervisor()
	eventually(t, "team-a goes and is emptied", func() bool { return !isDeclared(t, client, "team-a") && !i.service.Atespace(atespace) })
	s.refused(http.StatusNotFound, "GET", "/v1/agents/"+agent, "")
}

// A Space that goes takes only the space that it declared: not one of the name
// that was made by hand after that was deleted, while the Space waited for the
// cluster's API to let it go.
func TestASpaceMadeByHandWhileItsSpaceGoes(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	var away atomic.Bool
	client.PrependReactor("patch", spaces.Resource.Resource, func(action kubetesting.Action) (bool, runtime.Object, error) {
		if !away.Load() || action.GetSubresource() != "" {
			return false, nil, nil
		}
		return true, nil, apierrors.NewServiceUnavailable("the cluster's API is away")
	})
	s := i.supervisor()
	declare(t, client, "team-a")
	eventually(t, "team-a is ready", func() bool { return atespaceOf(t, client, "team-a") != "" })
	away.Store(true)
	undeclare(t, client, "team-a")
	eventually(t, "the declared space is deleted", func() bool { _, there := s.spaces()["team-a"]; return !there })
	if status := s.request("PUT", "/v1/spaces/team-a", "", nil); status != http.StatusCreated {
		t.Fatalf("create the space by hand: status %d, want 201", status)
	}
	agent := s.inSpace("team-a")
	away.Store(false)
	eventually(t, "the Space goes", func() bool { return !isDeclared(t, client, "team-a") })
	if status := s.request("GET", "/v1/agents/"+agent, "", nil); status != http.StatusOK {
		t.Errorf("GET the agent of the space that was made by hand: status %d, want 200", status)
	}
}

// A Space goes with its space although the cluster has no resources of the other
// kinds any more, as when an administrator removes them all at once.
func TestASpaceGoesAfterTheOtherKinds(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	var gone atomic.Bool
	client.PrependReactor("list", "*", func(action kubetesting.Action) (bool, runtime.Object, error) {
		return gone.Load() && action.GetResource() != spaces.Resource, nil, apierrors.NewNotFound(action.GetResource().GroupResource(), "")
	})
	s := i.supervisor()
	declare(t, client, "team-a")
	eventually(t, "team-a is ready", func() bool { return atespaceOf(t, client, "team-a") != "" })
	gone.Store(true)
	undeclare(t, client, "team-a")
	eventually(t, "the Space goes", func() bool { return !isDeclared(t, client, "team-a") })
	if _, there := s.spaces()["team-a"]; there {
		t.Error("the space stays without its Space")
	}
}

// A Space that is deleted before a Supervisor has taken the space of its name
// over leaves the space as it was made by hand.
func TestASpaceGoesBeforeItTakesOver(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	made := storetest.Space(t, i.store, "team-a")
	declare(t, client, "team-a")
	declared := client.Resource(spaces.Resource).Namespace("team-a")
	space, err := declared.Get(context.Background(), spaces.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// A Supervisor stopped right after this.
	space.SetFinalizers([]string{spaces.Finalizer})
	if _, err := declared.Update(context.Background(), space, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	undeclare(t, client, "team-a")
	i.supervisor()
	eventually(t, "the Space goes", func() bool { return !isDeclared(t, client, "team-a") })
	if kept, err := i.store.SpaceNamed(context.Background(), "team-a"); err != nil || kept.ID != made.ID || kept.Declared {
		t.Errorf("the space = %+v, %v, want it as it was made by hand", kept, err)
	}
}

// A Supervisor whose copy still has a Space that is gone does not make its
// space again.
func TestASpaceIsNotMadeFromAnOldCopy(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	read := make(chan struct{}, 1)
	client.PrependReactor("get", spaces.Resource.Resource, func(action kubetesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() != "team-a" {
			return false, nil, nil
		}
		select {
		case read <- struct{}{}:
		default:
		}
		return true, nil, apierrors.NewNotFound(action.GetResource().GroupResource(), spaces.Name)
	})
	s := i.supervisor()
	declare(t, client, "team-a")
	select {
	case <-read:
	case <-time.After(patience):
		t.Fatal("the Space was not read anew")
	}
	declare(t, client, "team-b")
	eventually(t, "team-b is ready", func() bool { return atespaceOf(t, client, "team-b") != "" })
	if got := s.spaces(); !maps.Equal(got, map[string]bool{"default": false, "team-b": true}) {
		t.Errorf("spaces = %v, want default and team-b", got)
	}
}

// openbao returns the address of the OpenBao of the tests, whose root token
// is "test", with the values put into the secret at path.
func openbao(t *testing.T, path string, values map[string]any) string {
	t.Helper()
	address := os.Getenv("AVIARY_TEST_OPENBAO_URL")
	if address == "" {
		t.Skip("AVIARY_TEST_OPENBAO_URL is not set: run the tests with `make test-supervisor`")
	}
	config := vaultapi.DefaultConfig()
	config.Address = address
	client, err := vaultapi.NewClient(config)
	if err != nil {
		t.Fatal(err)
	}
	client.SetToken("test")
	if _, err := client.KVv2("secret").Put(context.Background(), path, values); err != nil {
		t.Fatal(err)
	}
	return address
}

// condition returns the status of the condition of the type of the space's
// Space, and its message.
func condition(t *testing.T, client *dynamicfake.FakeDynamicClient, name, kind string) (string, string) {
	t.Helper()
	return conditionOf(t, client, spaces.Resource, name, spaces.Name, kind)
}

// conditionOf returns the status of the resource's condition of the type, for
// the resource as it is now, and its message.
func conditionOf(t *testing.T, client *dynamicfake.FakeDynamicClient, of schema.GroupVersionResource, namespace, name, kind string) (string, string) {
	t.Helper()
	read, err := client.Resource(of).Namespace(namespace).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		return "", ""
	}
	conditions, _, _ := unstructured.NestedSlice(read.Object, "status", "conditions")
	for _, each := range conditions {
		if fields, _ := each.(map[string]any); fields["type"] == kind && (fields["observedGeneration"] == nil || fields["observedGeneration"] == read.GetGeneration()) {
			status, _ := fields["status"].(string)
			message, _ := fields["message"].(string)
			return status, message
		}
	}
	return "", ""
}

// A Space's secret store, with its token in a Secret of the Space's namespace,
// gives the values of its space by their keys: the API takes a key of the store
// that has a value, and the egress gateway puts the value into the requests. The
// Space reports whether the Supervisors read the store, and a check tells which
// keys that the space's values name it has.
func TestSecretStoresOfSpaces(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	path := "team-" + uuid.NewString()
	address := openbao(t, path, map[string]any{"openai": "sk-from-the-store"})
	// The cluster keeps the Secrets of team-d from the Supervisors.
	client.PrependReactor("get", "secrets", func(action kubetesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() != "team-d" {
			return false, nil, nil
		}
		return true, nil, apierrors.NewForbidden(action.GetResource().GroupResource(), "store-token", nil)
	})
	s := i.supervisor()
	token := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "store-token", "namespace": "team-a"},
		"data": map[string]any{"token": base64.StdEncoding.EncodeToString([]byte("test"))},
	}}
	if _, err := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Namespace("team-a").
		Create(context.Background(), token, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	store := func(token map[string]any) map[string]any {
		return map[string]any{"secretProvider": map[string]any{"vault": map[string]any{"address": address, "path": path, "token": token}}}
	}
	inSecret := store(map[string]any{"secretRef": map[string]any{"name": "store-token", "key": "token"}})
	declare(t, client, "team-a", inSecret)
	declare(t, client, "team-b", store(map[string]any{"value": "a-wrong-token"}))
	// Neither what another space's Secret opens nor what the cluster keeps from
	// the Supervisors is read.
	declare(t, client, "team-c", inSecret)
	declare(t, client, "team-d", inSecret)
	for name, why := range map[string]string{"team-c": "not found", "team-d": "a RoleBinding in the namespace team-d must let them"} {
		eventually(t, name+" reports why it cannot read its store", func() bool {
			status, message := condition(t, client, name, "SecretProviderReady")
			return status == "False" && strings.Contains(message, why)
		})
	}
	eventually(t, "team-a reads its store", func() bool {
		status, _ := condition(t, client, "team-a", "SecretProviderReady")
		return status == "True"
	})
	eventually(t, "team-b reports that it cannot read its store", func() bool {
		status, message := condition(t, client, "team-b", "SecretProviderReady")
		return status == "False" && message != ""
	})

	for _, body := range []string{
		`{"space": "team-a", "name": "models", "url": "https://models.example.com/v1", "api_key": {"secret": {"key": "none"}}}`,
		`{"space": "team-b", "name": "models", "url": "https://models.example.com/v1", "api_key": {"secret": {"key": "openai"}}}`,
		`{"name": "models", "url": "https://models.example.com/v1", "api_key": {"secret": {"key": "openai"}}}`,
		`{"space": "team-a", "name": "models", "url": "https://models.example.com/v1", "api_key": {"secret": {"key": "openai", "value": "sk"}}}`,
	} {
		if code := s.refused(http.StatusBadRequest, "POST", "/v1/providers", body); code != "invalid_request" {
			t.Errorf("%s: %s, want invalid_request", body, code)
		}
	}
	var listed v1.Spaces
	s.request("GET", "/v1/spaces", "", &listed)
	vaultOf := func(name string) *v1.VaultSecret {
		for _, space := range listed.Spaces {
			if space.Name == name && space.SecretProvider != nil {
				return space.SecretProvider.Vault
			}
		}
		return nil
	}
	for _, name := range []string{"team-a", "team-b"} {
		if store := vaultOf(name); store == nil || *store != (v1.VaultSecret{Address: address, Mount: "secret", Path: path}) {
			t.Errorf("the secret store of %s = %+v", name, store)
		}
	}
	if store := vaultOf("default"); store != nil {
		t.Errorf("the space default has a secret store: %+v", store)
	}
	provider := s.create("/v1/providers", `{"space": "team-a", "name": "models", "url": "https://models.example.com/v1",
		"api_key": {"secret": {"key": "openai"}}}`)
	var shown v1.Provider
	if s.request("GET", "/v1/providers/"+provider, "", &shown); shown.APIKey == nil || shown.APIKey.Secret == nil || shown.APIKey.Secret.Key != "openai" {
		t.Errorf("the provider = %+v, want its key named in the store", shown)
	}
	agent := s.create("/v1/agents", `{"space": "team-a", "name": "an agent", "harness": "opencode", "model": "a-model", "provider": "`+provider+`"}`)
	sent := tell(t, s.remote(agent, a2a.TransportProtocolHTTPJSON), saying("", "hello"))
	given := s.service.TurnWith(t, string(sent.ID))
	given.Tell("started", started)
	host, err := sandbox.HostOf("https://models.example.com/v1")
	if err != nil {
		t.Fatal(err)
	}
	answer, err := s.gateway.FetchSecret(context.Background(), &credprovider.FetchSecretRequest{
		Uri: gateway.ModelKey(host), ActorSpiffeId: "spiffe://substrate-actor.local/actor/" + given.Sandbox,
	})
	if err != nil || string(answer.GetOpaqueBytes()) != "sk-from-the-store" {
		t.Errorf("FetchSecret = %q, %v, want the value in the store", answer.GetOpaqueBytes(), err)
	}

	check := func(space string, reached bool, keys ...v1.SecretKey) {
		t.Helper()
		var checked v1.SecretStoreCheck
		if status := s.request("POST", "/v1/spaces/"+space+"/secret-store/check", "", &checked); status != http.StatusOK ||
			checked.Reached != reached || (checked.Reason == "") != reached || !slices.Equal(checked.Keys, keys) {
			t.Errorf("the check of the store of %s = %d %+v, want reached %t and keys %+v", space, status, checked, reached, keys)
		}
	}
	check("team-a", true, v1.SecretKey{Key: "openai", Present: true})
	// The check reads the store anew.
	openbao(t, path, map[string]any{"other": "sk-other"})
	check("team-a", true, v1.SecretKey{Key: "openai"})
	check("team-b", false)
	if code := s.refused(http.StatusNotFound, "POST", "/v1/spaces/default/secret-store/check", ""); code != "not_found" {
		t.Errorf("check the store of a space without one: %s, want not_found", code)
	}
}
