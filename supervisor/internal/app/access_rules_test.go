package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubetesting "k8s.io/client-go/testing"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth/authtest"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// rule is the body of a request that puts an access rule for a group.
func rule(role, group string) string {
	return `{"role": "` + role + `", "claim": "groups", "values": ["` + group + `"]}`
}

// roleIn returns the caller's role in the space, or "" if the caller does not see
// it.
func (s *supervisor) roleIn(token, space string) string {
	s.t.Helper()
	var me v1.Me
	if status, _ := s.requestAs(token, "GET", "/v1/me", "", &me); status != http.StatusOK {
		s.t.Fatalf("GET /v1/me: status %d", status)
	}
	return me.Roles[space]
}

// groupTokens returns tokens of an administrator, and of callers in the groups of
// their names.
func groupTokens(t *testing.T, issuer *authtest.Issuer) (admin string, of func(group string) string) {
	of = func(group string) string {
		return issuer.TokenWith(t, map[string]any{"sub": "of " + group, "groups": []string{group}})
	}
	return of("aviary-admins"), of
}

// An administrator gives a space its editors, and those decide who its members
// are, by access rules that apply to the next request.
func TestAccessRules(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.make("team-a")
	s := i.supervisor()
	admin, of := groupTokens(t, issuer)
	lead, member, stranger := of("leads"), of("members"), of("others")
	const path = "/v1/spaces/team-a/access-rules"

	if status, _ := s.requestAs(admin, "PUT", path+"/leads", rule("editor", "leads"), nil); status != http.StatusCreated {
		t.Fatalf("an administrator adds the editors: status %d, want 201", status)
	}
	var put v1.AccessRule
	if status, _ := s.requestAs(lead, "PUT", path+"/people", rule("member", "nobody"), &put); status != http.StatusCreated || put.Name != "people" || put.Declared {
		t.Fatalf("an editor adds members: status %d, %+v", status, put)
	}
	if status, _ := s.requestAs(lead, "PUT", path+"/people", rule("member", "members"), nil); status != http.StatusOK {
		t.Fatalf("an editor changes the members: status %d, want 200", status)
	}
	for token, want := range map[string]string{lead: "editor", member: "member", stranger: ""} {
		if got := s.roleIn(token, "team-a"); got != want {
			t.Errorf("the role = %q, want %q", got, want)
		}
	}

	for _, test := range []struct {
		what, token, method, name, body string
		status                          int
		code                            string
	}{
		{"an editor adds an editor", lead, "PUT", "more", rule("editor", "others"), http.StatusForbidden, "forbidden"},
		{"an editor makes members editors", lead, "PUT", "people", rule("editor", "members"), http.StatusForbidden, "forbidden"},
		{"an editor makes editors members", lead, "PUT", "leads", rule("member", "leads"), http.StatusForbidden, "forbidden"},
		{"an editor removes editors", lead, "DELETE", "leads", "", http.StatusForbidden, "forbidden"},
		{"a member reads the rules", member, "GET", "", "", http.StatusForbidden, "forbidden"},
		{"a member adds a member", member, "PUT", "more", rule("member", "others"), http.StatusForbidden, "forbidden"},
		{"a stranger reads the rules", stranger, "GET", "", "", http.StatusNotFound, "not_found"},
		{"a rule in no space", admin, "PUT", "../../nowhere/access-rules/more", rule("member", "others"), http.StatusNotFound, "not_found"},
		{"a rule that is not", admin, "GET", "none", "", http.StatusNotFound, "not_found"},
		{"deleting a rule that is not", admin, "DELETE", "none", "", http.StatusNotFound, "not_found"},
		{"a role that is none", admin, "PUT", "more", rule("owner", "others"), http.StatusBadRequest, "invalid_request"},
		{"no claim", admin, "PUT", "more", `{"role": "member", "values": ["others"]}`, http.StatusBadRequest, "invalid_request"},
		{"no value", admin, "PUT", "more", `{"role": "member", "claim": "groups", "values": []}`, http.StatusBadRequest, "invalid_request"},
		{"an empty value", admin, "PUT", "more", rule("member", ""), http.StatusBadRequest, "invalid_request"},
		{"a NUL character", admin, "PUT", "more", rule("member", `a\u0000`), http.StatusBadRequest, "invalid_request"},
		{"a name that is none", admin, "PUT", "More", rule("member", "others"), http.StatusBadRequest, "invalid_request"},
		{"another name than the path", admin, "PUT", "more", `{"name": "less", "role": "member", "claim": "groups", "values": ["others"]}`, http.StatusBadRequest, "invalid_request"},
	} {
		at := path
		if test.name != "" {
			at += "/" + test.name
		}
		if status, code := s.refusedAs(test.token, test.method, at, test.body); status != test.status || code != test.code {
			t.Errorf("%s: %d %s, want %d %s", test.what, status, code, test.status, test.code)
		}
	}
	var listed v1.AccessRules
	if s.requestAs(lead, "GET", path, "", &listed); len(listed.AccessRules) != 2 || listed.AccessRules[0].Name != "leads" || listed.AccessRules[1].Values[0] != "members" {
		t.Errorf("the rules = %+v, want those of the leads and of the people", listed)
	}

	// What a caller has read is replaced only as it was.
	var read v1.AccessRule
	_, headers := s.requestAs(admin, "GET", path+"/people", "", &read)
	for _, test := range []struct {
		what, name, header, value string
		status                    int
	}{
		{"another version", "people", "If-Match", `"another"`, http.StatusPreconditionFailed},
		{"none of the name", "people", "If-None-Match", "*", http.StatusPreconditionFailed},
		{"a version of what is not", "more", "If-Match", headers.Get("ETag"), http.StatusPreconditionFailed},
		{"the version that was read", "people", "If-Match", headers.Get("ETag"), http.StatusOK},
	} {
		if status := s.requestIf(admin, path+"/"+test.name, rule("member", "members"), test.header, test.value); status != test.status {
			t.Errorf("replace the rule only if it is %s: status %d, want %d", test.what, status, test.status)
		}
	}

	if status, _ := s.requestAs(lead, "DELETE", path+"/people", "", nil); status != http.StatusNoContent || s.roleIn(member, "team-a") != "" {
		t.Errorf("an editor removes the members: status %d, and their role is %q", status, s.roleIn(member, "team-a"))
	}
}

// requestIf puts the body at the path with the header, and returns the status.
func (s *supervisor) requestIf(token, path, body, header, value string) int {
	s.t.Helper()
	request, err := http.NewRequest("PUT", s.api+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(header, value)
	response, err := (bearing{token, httpClient.Transport}).RoundTrip(request)
	if err != nil {
		s.t.Fatal(err)
	}
	response.Body.Close()
	return response.StatusCode
}

// AccessRules in the namespace of a Space declare the rules of its space: what
// they say is what the space has, besides the rules that were made by hand.
func TestDeclaredAccessRules(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	issuer := signInTo(t, i)
	s := i.supervisor()
	admin, of := groupTokens(t, issuer)
	const path = "/v1/spaces/team-a/access-rules"
	spec := func(role string, groups ...any) map[string]any {
		return map[string]any{"role": role, "claim": "groups", "values": groups}
	}
	ready := func(name string) (string, string) {
		t.Helper()
		return conditionOf(t, client, spaces.AccessRules, "team-a", name, "Ready")
	}

	// The namespace has no Space yet.
	apply(t, client, spaces.AccessRules, "team-a", "leads", spec("Editor", "leads"))
	eventually(t, "the rule says that there is no Space", func() bool { status, why := ready("leads"); return status == "False" && why != "" })
	declare(t, client, "team-a")
	eventually(t, "the rule is ready", func() bool { status, _ := ready("leads"); return status == "True" })
	if role := s.roleIn(of("leads"), "team-a"); role != "editor" {
		t.Fatalf("the role of the leads = %q, want editor", role)
	}

	// A rule that was made by hand stays, and one of the same name is taken over.
	for name, group := range map[string]string{"by-hand": "guests", "people": "somebody"} {
		if status, _ := s.requestAs(admin, "PUT", path+"/"+name, rule("member", group), nil); status != http.StatusCreated {
			t.Fatalf("add the rule %s by hand: status %d", name, status)
		}
	}
	apply(t, client, spaces.AccessRules, "team-a", "people", spec("Member", "members"))
	eventually(t, "the members have their role", func() bool { return s.roleIn(of("members"), "team-a") == "member" })
	if s.roleIn(of("somebody"), "team-a") != "" || s.roleIn(of("guests"), "team-a") != "member" {
		t.Error("the declared rule did not take over the one of its name, or another that was made by hand is gone")
	}
	for _, method := range []string{"PUT", "DELETE"} {
		if status, code := s.refusedAs(admin, method, path+"/people", rule("member", "others")); status != http.StatusConflict || code != "declared" {
			t.Errorf("%s of a declared rule: %d %s, want 409 declared", method, status, code)
		}
	}
	var read v1.AccessRule
	if s.requestAs(admin, "GET", path+"/people", "", &read); !read.Declared {
		t.Errorf("the declared rule = %+v", read)
	}

	// A rule that cannot be is told, and what it was before holds.
	apply(t, client, spaces.AccessRules, "team-a", "people", spec("Member"))
	eventually(t, "the rule says why it cannot be", func() bool { status, why := ready("people"); return status == "False" && why != "" })
	if role := s.roleIn(of("members"), "team-a"); role != "member" {
		t.Errorf("the role of the members after a rule that cannot be = %q, want member", role)
	}
	if err := client.Resource(spaces.AccessRules).Namespace("team-a").Delete(context.Background(), "people", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the members lose their role", func() bool { return s.roleIn(of("members"), "team-a") == "" })
	if role := s.roleIn(of("guests"), "team-a"); role != "member" {
		t.Errorf("the role by the rule that was made by hand = %q, want member", role)
	}
}

// What was declared is managed by hand while no Space declares the space, as in
// a new cluster with the database of another. Once one does again, what it does
// not declare any more goes, but not what was changed by hand meanwhile.
func TestAccessRulesOfASpaceThatNothingDeclares(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	issuer := signInTo(t, i)
	s := i.supervisor()
	admin, of := groupTokens(t, issuer)
	declare(t, client, "team-a")
	names := []string{"kept", "changed", "dropped"}
	for _, name := range names {
		apply(t, client, spaces.AccessRules, "team-a", name, map[string]any{"role": "Member", "claim": "groups", "values": []any{name}})
	}
	for _, name := range names {
		eventually(t, "the rule "+name+" applies", func() bool { return s.roleIn(of(name), "team-a") == "member" })
	}
	s.stop()

	client = i.cluster()
	s = i.supervisor()
	eventually(t, "no Space declares team-a", func() bool {
		space, err := i.store.SpaceNamed(context.Background(), "team-a")
		return err == nil && !space.Declared
	})
	if status, _ := s.requestAs(admin, "PUT", "/v1/spaces/team-a/access-rules/changed", rule("member", "new"), nil); status != http.StatusOK {
		t.Errorf("change by hand what nothing declares: status %d, want 200", status)
	}
	apply(t, client, spaces.AccessRules, "team-a", "kept", map[string]any{"role": "Member", "claim": "groups", "values": []any{"kept"}})
	declare(t, client, "team-a")
	eventually(t, "what is not declared any more goes", func() bool { return s.roleIn(of("dropped"), "team-a") == "" })
	for _, group := range []string{"kept", "new"} {
		if role := s.roleIn(of(group), "team-a"); role != "member" {
			t.Errorf("the role of %s = %q, want member", group, role)
		}
	}
}

// While the rules of a namespace cannot be read, its space keeps those that it
// has.
func TestAccessRulesThatCannotBeRead(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	issuer := signInTo(t, i)
	var away atomic.Bool
	client.PrependReactor("list", spaces.AccessRules.Resource, func(action kubetesting.Action) (bool, runtime.Object, error) {
		// The copies are of every namespace.
		return away.Load() && action.GetNamespace() != "", nil, errors.New("the cluster's API does not answer")
	})
	s := i.supervisor()
	_, of := groupTokens(t, issuer)
	declare(t, client, "team-a")
	names := []string{"kept", "dropped"}
	for _, name := range names {
		apply(t, client, spaces.AccessRules, "team-a", name, map[string]any{"role": "Member", "claim": "groups", "values": []any{name}})
	}
	for _, name := range names {
		eventually(t, "the rule "+name+" applies", func() bool { return s.roleIn(of(name), "team-a") == "member" })
	}
	away.Store(true)
	if err := client.Resource(spaces.AccessRules).Namespace("team-a").Delete(context.Background(), "dropped", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the Space says that the rules cannot be read", func() bool {
		status, why := condition(t, client, "team-a", "Ready")
		return status == "False" && strings.Contains(why, "does not answer")
	})
	for _, name := range names {
		if role := s.roleIn(of(name), "team-a"); role != "member" {
			t.Errorf("the role by the rule %s = %q, want member still", name, role)
		}
	}
	away.Store(false)
	eventually(t, "the rule that is gone applies no more", func() bool { return s.roleIn(of("dropped"), "team-a") == "" })
	if role := s.roleIn(of("kept"), "team-a"); role != "member" {
		t.Errorf("the role by the other rule = %q, want member", role)
	}
}

// Secret stores that do not answer, of more spaces than are told at once how they
// are, hold up no other space, and what goes meanwhile is not told.
func TestAccessRulesBesideSilentSecretStores(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	issuer := signInTo(t, i)
	var asked, left atomic.Int32
	answer := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		select {
		case <-answer:
		case <-r.Context().Done():
			left.Add(1)
		}
	}))
	t.Cleanup(silent.Close)
	s := i.supervisor()
	_, of := groupTokens(t, issuer)
	const stores = 5
	for n := range stores {
		name := fmt.Sprintf("team-%d", n)
		declare(t, client, name)
		apply(t, client, spaces.SecretStores, name, "silent", map[string]any{"vault": map[string]any{
			"address": silent.URL, "path": name, "token": map[string]any{"value": "a-token"},
		}})
	}
	eventually(t, "the stores are asked", func() bool { return asked.Load() >= stores-1 })
	spec := map[string]any{"role": "Member", "claim": "groups", "values": []any{"members"}}
	declare(t, client, "team-a")
	apply(t, client, spaces.AccessRules, "team-a", "guests", map[string]any{"role": "Member", "claim": "groups", "values": []any{"guests"}})
	eventually(t, "the guests have their role", func() bool { return s.roleIn(of("guests"), "team-a") == "member" })
	// From here on, the namespaces are looked at in the order of their changes.
	for _, namespace := range []string{"no-space", "team-a"} {
		apply(t, client, spaces.AccessRules, namespace, "people", spec)
	}
	eventually(t, "the members have their role", func() bool { return s.roleIn(of("members"), "team-a") == "member" })
	for _, namespace := range []string{"no-space", "team-a"} {
		if err := client.Resource(spaces.AccessRules).Namespace(namespace).Delete(context.Background(), "people", metav1.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the members lose their role", func() bool { return s.roleIn(of("members"), "team-a") == "" })
	if left.Load() > 0 {
		t.Error("the rule waited for a secret store of another space")
	}
	close(answer)
	apply(t, client, spaces.AccessRules, "without-one", "people", spec)
	eventually(t, "a rule is told that there is no Space", func() bool {
		status, _ := conditionOf(t, client, spaces.AccessRules, "without-one", "people", "Ready")
		return status == "False"
	})
}

// Roles come from the database, so a Supervisor that starts while the cluster's
// API does not answer knows them.
func TestRolesWithoutTheClustersAPI(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	issuer := signInTo(t, i)
	client.PrependReactor("list", "*", func(kubetesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("the cluster's API does not answer")
	})
	i.allow("default", store.RoleMember, "members")
	s, stop, stopped := i.start(i.listen(), i.service)
	defer func() { stop(); <-stopped }()
	_, of := groupTokens(t, issuer)
	if role := s.roleIn(of("members"), "default"); role != "member" {
		t.Errorf("the role = %q, want member", role)
	}
}

// The members of a space do not read the sessions of the one that had its name
// before.
func TestMembersOfASpaceOfAnOldName(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.make("team-a")
	i.allow("team-a", store.RoleMember, "members")
	s := i.supervisor()
	admin, of := groupTokens(t, issuer)
	member := of("members")
	var provider, agent struct{ ID string }
	s.requestAs(admin, "POST", "/v1/providers", `{"space": "team-a", "name": "models", "url": "https://models.example.com/v1"}`, &provider)
	s.requestAs(admin, "POST", "/v1/agents", `{"space": "team-a", "name": "an agent", "harness": "opencode", "model": "m", "provider": "`+provider.ID+`"}`, &agent)
	sent := tell(t, s.remoteAs(agent.ID, member), saying("", "hello"))
	read := func() int {
		t.Helper()
		status, _ := s.requestAs(member, "GET", "/v1/sessions/"+sent.ContextID, "", nil)
		return status
	}
	if status := read(); status != http.StatusOK {
		t.Fatalf("a member reads a session of the space: status %d, want 200", status)
	}
	if status, _ := s.requestAs(admin, "DELETE", "/v1/spaces/team-a", "", nil); status != http.StatusNoContent {
		t.Fatalf("delete the space: status %d", status)
	}
	if status, _ := s.requestAs(admin, "PUT", "/v1/spaces/team-a", "", nil); status != http.StatusCreated {
		t.Fatalf("create the space again: status %d", status)
	}
	i.allow("team-a", store.RoleMember, "members")
	if status := read(); status != http.StatusNotFound {
		t.Errorf("a member of the new space reads the session of the old one: status %d, want 404", status)
	}
	if _, err := s.remoteAs(agent.ID, member).SendMessage(context.Background(), &a2a.SendMessageRequest{Message: saying("", "again")}); err == nil {
		t.Error("the agent of the old space takes a message")
	}
}
