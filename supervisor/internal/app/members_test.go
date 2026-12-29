package app

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/jackc/pgx/v5"
	"k8s.io/apimachinery/pkg/runtime"
	kubetesting "k8s.io/client-go/testing"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/auth/authtest"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// asRole is the body of a request that gives a member the role.
func asRole(role string) string { return `{"role": "` + role + `"}` }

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

// tokenOf returns a token of the person of the subject, who has the user name.
func tokenOf(t *testing.T, issuer *authtest.Issuer, subject, username string, groups ...string) string {
	return issuer.TokenWith(t, map[string]any{"sub": subject, "preferred_username": username, "name": "The " + username, "groups": groups})
}

// statusOf sends the request with the token and the header, and returns the status.
func (s *supervisor) statusOf(token, method, path, body, header, value string) int {
	s.t.Helper()
	request, err := http.NewRequest(method, s.api+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	if header != "" {
		request.Header.Set(header, value)
	}
	response, err := (bearing{token, httpClient.Transport}).RoundTrip(request)
	if err != nil {
		s.t.Fatal(err)
	}
	response.Body.Close()
	return response.StatusCode
}

// What each role may do in a space. Whoever has none there is not told that there is
// such a space. TestWhoSeesASession has what each may do with sessions.
func TestWhatEachRoleMayDo(t *testing.T) {
	t.Parallel()
	const user, editor, owner, administrator = store.RoleUser, store.RoleEditor, store.RoleOwner, store.RoleOwner + 1
	i, issuer := signingIn(t)
	i.allow("default", user, "users")
	i.allow("default", editor, "editors")
	i.allow("default", owner, "owners")
	s := i.supervisor()
	admin, of := groupTokens(t, issuer)
	agent := s.agentAs(admin)
	s.createAs(admin, "mcp-servers", `{"name": "tools", "transport": "stdio", "command": "uvx"}`)
	s.createAs(admin, "secret-stores", `{"name": "vault", "vault": {"address": "https://vault.example.com", "path": "team", "token": {"value": "a-token"}}}`)
	s.createAs(admin, "sandboxes", sandboxOf(opencodeImage, "2", "4Gi", `"name": "large"`))

	const in = "/v1/spaces/default"
	const ok, invalid, changed = http.StatusOK, http.StatusBadRequest, http.StatusPreconditionFailed
	for _, test := range []struct {
		least        store.Role
		method, path string
		// status is what the request has for an answer if the caller may do it. None
		// changes anything.
		status int
	}{
		{user, "GET", in + "/agents", ok},
		{user, "GET", "/v1" + agent, ok},
		{user, "GET", "/a2a" + agent + "/.well-known/agent-card.json", ok},
		{user, "GET", in + "/events", ok},
		{user, "GET", "/v1" + agent + "/sessions", ok},
		{user, "GET", in + "/sessions?needs_response=true&q=review", ok},
		{user, "GET", in + "/sessions/recent", ok},
		{user, "GET", in + "/sessions/stats", ok},
		{editor, "GET", in + "/model-providers", ok},
		{editor, "GET", in + "/model-providers/models", ok},
		{editor, "GET", in + "/mcp-servers", ok},
		{editor, "GET", in + "/mcp-servers/tools", ok},
		{editor, "GET", in + "/secret-stores", ok},
		{editor, "GET", in + "/secret-stores/vault", ok},
		{editor, "PUT", "/v1" + agent, changed},
		{editor, "DELETE", "/v1" + agent, changed},
		{editor, "PUT", in + "/agents/another", changed},
		{editor, "PUT", in + "/model-providers/models", changed},
		{editor, "DELETE", in + "/model-providers/models", changed},
		{editor, "POST", in + "/model-providers/check", invalid},
		{editor, "POST", in + "/model-providers/none/check", http.StatusNotFound},
		{editor, "PUT", in + "/mcp-servers/tools", changed},
		{editor, "DELETE", in + "/mcp-servers/tools", changed},
		{editor, "POST", in + "/mcp-servers/check", invalid},
		{editor, "GET", in + "/sandboxes", ok},
		{editor, "GET", in + "/sandboxes/large", ok},
		{editor, "PUT", in + "/sandboxes/large", changed},
		{editor, "DELETE", in + "/sandboxes/large", changed},
		{editor, "PUT", in + "/secret-stores/vault", changed},
		{editor, "DELETE", in + "/secret-stores/vault", changed},
		{editor, "POST", in + "/secret-stores/none/check", http.StatusNotFound},
		{editor, "GET", in + "/audit", ok},
		{editor, "GET", in + "/audit?kind=agents&kind=model_providers&kind=mcp_servers&kind=secret_stores&kind=sandboxes", ok},
		{owner, "GET", in + "/audit?kind=members", ok},
		{owner, "GET", in + "/audit?kind=sessions", ok},
		{owner, "GET", in + "/audit?kind=agents&kind=spaces", ok},
		{owner, "GET", in + "/members", ok},
		{owner, "GET", in + "/members/groups/users", ok},
		{owner, "GET", in + "/candidates?q=a", ok},
		{owner, "PUT", in + "/members/groups/users", changed},
		{owner, "PUT", in + "/members/users/someone", changed},
		{owner, "DELETE", in + "/members/groups/users", changed},
		{administrator, "GET", "/v1/audit", ok},
		{administrator, "PUT", "/v1/spaces/default", changed},
		{administrator, "DELETE", "/v1/spaces/nowhere", http.StatusNotFound},
	} {
		for has, group := range []string{store.NoRole: "others", user: "users", editor: "editors", owner: "owners", administrator: "aviary-admins"} {
			want := test.status
			switch has := store.Role(has); {
			case has >= test.least:
			case has == store.NoRole && test.least != administrator:
				want = http.StatusNotFound
			default:
				want = http.StatusForbidden
			}
			body, header, value := "", "", ""
			switch test.method {
			case "POST":
				body = "{}"
			case "PUT", "DELETE":
				body, header, value = "{}", "If-Match", `"another"`
			}
			if test.path == "/v1/spaces/default" {
				header, value = "If-None-Match", "*"
			}
			if status := s.statusOf(of(group), test.method, test.path, body, header, value); status != want {
				t.Errorf("%s %s by one of the %s: status %d, want %d", test.method, test.path, group, status, want)
			}
		}
	}
}

// An administrator gives a space its owners, and those decide who else uses it, from
// the next request on.
func TestMembers(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.make("team-a")
	s := i.supervisor()
	admin, of := groupTokens(t, issuer)
	owner, mia, max := of("owners"), tokenOf(t, issuer, "m-1", "Mia.Kim"), tokenOf(t, issuer, "m-2", "max", "/platform/leads")
	const at = "/v1/spaces/team-a/members"
	put := func(token, name, role string, status int) v1.Member {
		t.Helper()
		var member v1.Member
		if got, _ := s.requestAs(token, "PUT", at+name, asRole(role), &member); got != status {
			t.Fatalf("make %s %s: status %d, want %d", name, role, got, status)
		}
		return member
	}
	put(admin, "/groups/owners", "owner", http.StatusCreated)
	put(owner, "/users/mia.kim", "editor", http.StatusCreated)
	if member := put(owner, "/users/Mia.Kim", "user", http.StatusOK); member.User != "mia.kim" || member.Group != "" || member.Role != "user" || member.Declared ||
		member.AddedBy == nil || *member.AddedBy != s.whoIs(owner) || member.CreatedAt.IsZero() {
		t.Errorf("the user that an owner added = %+v", member)
	}
	if member := put(owner, "/groups/%2Fplatform%2Fleads", "editor", http.StatusCreated); member.Group != "/platform/leads" || member.User != "" || member.Person != nil {
		t.Errorf("the group that an owner added = %+v", member)
	}
	for token, want := range map[string]string{owner: "owner", mia: "user", max: "editor", of("others"): ""} {
		if got := s.roleIn(token, "team-a"); got != want {
			t.Errorf("the role = %q, want %q", got, want)
		}
	}

	long := strings.Repeat("a", 256)
	for _, test := range []struct {
		what, method, path, body string
		status                   int
		code                     string
	}{
		{"a member of no space", "PUT", "/v1/spaces/nowhere/members/groups/more", asRole("user"), http.StatusNotFound, "not_found"},
		{"a member who is not", "GET", at + "/groups/none", "", http.StatusNotFound, "not_found"},
		{"a group that is a user", "GET", at + "/groups/mia.kim", "", http.StatusNotFound, "not_found"},
		{"removing a member who is not", "DELETE", at + "/users/none", "", http.StatusNotFound, "not_found"},
		{"neither a user nor a group", "PUT", at + "/teams/more", asRole("user"), http.StatusNotFound, "not_found"},
		{"a role that is none", "PUT", at + "/groups/more", asRole("member"), http.StatusBadRequest, "invalid_request"},
		{"a role that is written otherwise", "PUT", at + "/groups/more", asRole("Owner"), http.StatusBadRequest, "invalid_request"},
		{"no role", "PUT", at + "/groups/more", "{}", http.StatusBadRequest, "invalid_request"},
		{"another group than the path", "PUT", at + "/groups/more", `{"group": "less", "role": "user"}`, http.StatusBadRequest, "invalid_request"},
		{"a user in place of the group", "PUT", at + "/groups/more", `{"user": "more", "role": "user"}`, http.StatusBadRequest, "invalid_request"},
		{"a user and a group", "PUT", at + "/groups/more", `{"user": "more", "group": "more", "role": "user"}`, http.StatusBadRequest, "invalid_request"},
		{"a space at the end", "PUT", at + "/groups/more%20", asRole("user"), http.StatusBadRequest, "invalid_request"},
		{"a control character", "PUT", at + "/groups/more%0A", asRole("user"), http.StatusBadRequest, "invalid_request"},
		{"a name that is too long", "PUT", at + "/users/" + long, asRole("user"), http.StatusBadRequest, "invalid_request"},
		{"removing the last owner", "DELETE", at + "/groups/owners", "", http.StatusForbidden, "forbidden"},
		{"giving the last owner another role", "PUT", at + "/groups/owners", asRole("editor"), http.StatusForbidden, "forbidden"},
	} {
		if status, code := s.refusedAs(owner, test.method, test.path, test.body); status != test.status || code != test.code {
			t.Errorf("%s: %d %s, want %d %s", test.what, status, code, test.status, test.code)
		}
	}
	named := func() []string {
		t.Helper()
		var listed v1.Members
		s.requestAs(owner, "GET", at, "", &listed)
		// The database has an order of its own for what is no letter.
		return slices.Sorted(each(listed.Members, func(member v1.Member) string {
			who := member.Role + " " + member.User + member.Group
			if member.Person != nil {
				who += ", " + member.Person.Name
			}
			return who
		}))
	}
	if got, want := named(), []string{"editor /platform/leads", "owner owners", "user mia.kim, The Mia.Kim"}; !slices.Equal(got, want) {
		t.Errorf("the members = %q, want %q", got, want)
	}

	// What a caller has read is replaced only as it was.
	_, headers := s.requestAs(owner, "GET", at+"/users/mia.kim", "", nil)
	for _, test := range []struct {
		what, name, header, value string
		status                    int
	}{
		{"another version", "/users/mia.kim", "If-Match", `"another"`, http.StatusPreconditionFailed},
		{"none of the name", "/users/mia.kim", "If-None-Match", "*", http.StatusPreconditionFailed},
		{"a version of who is not", "/users/more", "If-Match", headers.Get("ETag"), http.StatusPreconditionFailed},
		{"the version that was read", "/users/mia.kim", "If-Match", headers.Get("ETag"), http.StatusOK},
	} {
		if status := s.statusOf(owner, "PUT", at+test.name, asRole("owner"), test.header, test.value); status != test.status {
			t.Errorf("replace the member only if it is %s: status %d, want %d", test.what, status, test.status)
		}
	}

	// One owner of two goes, also by the hand of the other.
	if status, _ := s.requestAs(mia, "DELETE", at+"/groups/owners", "", nil); status != http.StatusNoContent || s.roleIn(owner, "team-a") != "" {
		t.Errorf("an owner removes the others: status %d, and their role is %q", status, s.roleIn(owner, "team-a"))
	}
	if status, code := s.refusedAs(mia, "DELETE", at+"/users/mia.kim", ""); status != http.StatusForbidden || code != "forbidden" {
		t.Errorf("the last owner leaves: %d %s, want 403 forbidden", status, code)
	}
	if status, _ := s.requestAs(admin, "DELETE", at+"/users/mia.kim", "", nil); status != http.StatusNoContent || s.roleIn(mia, "team-a") != "" {
		t.Errorf("an administrator removes the last owner: status %d, and their role is %q", status, s.roleIn(mia, "team-a"))
	}
}

// each returns what of returns of the items.
func each[T, S any](items []T, of func(T) S) iter.Seq[S] {
	return func(yield func(S) bool) {
		for _, item := range items {
			if !yield(of(item)) {
				return
			}
		}
	}
}

// The members of a space are told with who of them has signed in, everyone in it is told
// who owns it, and its owners find whom to add.
func TestWhoTheMembersAre(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.make("team-a")
	s := i.supervisor()
	admin, _ := groupTokens(t, issuer)
	ada, ben := tokenOf(t, issuer, "1", "ada", "leads", "everyone"), tokenOf(t, issuer, "2", "ben", "everyone")
	const at = "/v1/spaces/team-a"
	for name, role := range map[string]string{"users/ada": "owner", "groups/everyone": "user", "groups/leads": "editor", "users/new": "editor"} {
		if status, _ := s.requestAs(admin, "PUT", at+"/members/"+name, asRole(role), nil); status != http.StatusCreated {
			t.Fatalf("add %s: status %d", name, status)
		}
	}
	first, second := s.whoIs(ada), s.whoIs(ben)

	var listed v1.Members
	if status, _ := s.requestAs(ada, "GET", at+"/members", "", &listed); status != http.StatusOK || len(listed.Members) != 4 {
		t.Fatalf("the members: status %d, %+v", status, listed)
	}
	members := map[string]v1.Member{}
	for _, member := range listed.Members {
		members[member.User+member.Group] = member
	}
	if one := members["ada"]; one.Person == nil || *one.Person != first || one.ActiveAt == nil || time.Since(*one.ActiveAt) > time.Minute || one.People != nil {
		t.Errorf("ada = %+v", one)
	}
	if one := members["new"]; one.Person != nil || one.ActiveAt != nil {
		t.Errorf("a user who has not signed in = %+v", one)
	}
	if one := members["everyone"]; one.People == nil || one.People.Count != 2 || len(one.People.Latest) != 2 || one.ActiveAt == nil {
		t.Errorf("a group of two = %+v", one)
	}
	if one := members["leads"]; one.People == nil || one.People.Count != 1 || one.People.Latest[0] != first {
		t.Errorf("a group of one = %+v", one)
	}
	// What else gives a user a role is told of each alone.
	for name, want := range map[string]*v1.Grant{"users/ada": {Role: "editor", By: "groups/leads"}, "users/new": nil, "groups/leads": nil} {
		var one v1.Member
		if s.requestAs(ada, "GET", at+"/members/"+name, "", &one); !reflect.DeepEqual(one.Also, want) {
			t.Errorf("%s also has %+v, want %+v", name, one.Also, want)
		}
	}
	// Ada owns the space, whatever her groups are there, and the one who has not signed
	// in counts for one.
	if roles := listed.Roles; roles["owner"].Count != 1 || roles["editor"].Count != 1 || len(roles["editor"].Latest) != 0 || roles["user"].Count != 1 || roles["user"].Latest[0] != second {
		t.Errorf("the people with each role = %+v", listed.Roles)
	}

	var spaces v1.Spaces
	s.requestAs(ben, "GET", "/v1/spaces", "", &spaces)
	if len(spaces.Spaces) != 1 || len(spaces.Spaces[0].Owners) != 1 || spaces.Spaces[0].Owners[0].User != "ada" || *spaces.Spaces[0].Owners[0].Person != first {
		t.Errorf("the space as a user sees it = %+v, want it owned by ada", spaces.Spaces)
	}
	told := s.followSpace(ben, "team-a")
	if status, _ := s.requestAs(ada, "PUT", at+"/members/groups/leads", asRole("owner"), nil); status != http.StatusOK {
		t.Fatalf("make the leads owners: status %d", status)
	}
	spaceTold(t, told, "space", func(space v1.Space) bool {
		return space.Role == "user" && len(space.Owners) == 2 && space.Owners[0].Group == "leads"
	})

	var found v1.Candidates
	if status, _ := s.requestAs(ada, "GET", at+"/candidates?q=be", "", &found); status != http.StatusOK || len(found.Candidates) != 1 ||
		found.Candidates[0].User != "ben" || *found.Candidates[0].Person != second || found.Candidates[0].Role != "user" || found.Candidates[0].By != "groups/everyone" {
		t.Errorf("whom be finds: status %d, %+v", status, found)
	}
	if status, code := s.refusedAs(ada, "GET", at+"/candidates?q=%00", ""); status != http.StatusBadRequest || code != "invalid_request" {
		t.Errorf("a NUL character: %d %s, want 400 invalid_request", status, code)
	}
}

// A user whom an owner added is that person from then on, or from their first sign-in.
// Who has the user name later is someone else.
func TestAUserNameOfSomeoneElse(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	s := i.supervisor()
	admin, _ := groupTokens(t, issuer)
	const at = "/v1/spaces/default/members/users/"
	add := func(name, role string, status int) *v1.Principal {
		t.Helper()
		var member v1.Member
		if got, _ := s.requestAs(admin, "PUT", at+name, asRole(role), &member); got != status {
			t.Fatalf("make %s %s: status %d, want %d", name, role, got, status)
		}
		return member.Person
	}
	first := issuer.TokenWith(t, map[string]any{"sub": "1", "preferred_username": "ada", "iat": time.Now().Add(-time.Hour).Unix()})
	ada := s.whoIs(first)
	if person := add("ada", "editor", http.StatusCreated); person == nil || *person != ada {
		t.Errorf("the member who has signed in = %+v, want %+v", person, ada)
	}
	if person := add("kai", "user", http.StatusCreated); person != nil {
		t.Errorf("the member who has not = %+v", person)
	}
	kai := s.whoIs(tokenOf(t, issuer, "2", "kai"))
	if person := add("kai", "editor", http.StatusOK); person == nil || *person != kai {
		t.Errorf("the member who has now = %+v, want %+v", person, kai)
	}

	second := tokenOf(t, issuer, "3", "ada")
	if role := s.roleIn(second, "default"); role != "" {
		t.Errorf("the next ada is %s", role)
	}
	if role := s.roleIn(first, "default"); role != "editor" {
		t.Errorf("the first ada = %q, want an editor still", role)
	}
	next := s.whoIs(second)
	var found v1.Candidates
	if s.requestAs(admin, "GET", "/v1/spaces/default/candidates?q=ada", "", &found); len(found.Candidates) != 1 || *found.Candidates[0].Person != next {
		t.Errorf("who is found by the user name = %+v, want whoever has it now", found)
	}
	// Whoever changes the role would give it to the one or the other.
	if status, code := s.refusedAs(admin, "PUT", at+"ada", asRole("owner")); status != http.StatusConflict || code != "another_person" {
		t.Errorf("change the role of the first ada: %d %s, want 409 another_person", status, code)
	}
	if status, _ := s.requestAs(admin, "DELETE", at+"ada", "", nil); status != http.StatusNoContent {
		t.Fatalf("remove the first ada: status %d", status)
	}
	// A request that tells whom it means adds nobody else.
	meaning := func(who v1.Principal) string { return `{"role": "user", "person": {"id": "` + who.ID + `"}}` }
	if status, code := s.refusedAs(admin, "PUT", at+"ada", meaning(ada)); status != http.StatusConflict || code != "another_person" || s.roleIn(second, "default") != "" {
		t.Errorf("add the first ada by the user name of the next: %d %s, and the next is %q", status, code, s.roleIn(second, "default"))
	}
	if status, code := s.refusedAs(admin, "PUT", at+"nobody", meaning(ada)); status != http.StatusConflict || code != "another_person" {
		t.Errorf("add ada by a user name that nobody has: %d %s, want 409 another_person", status, code)
	}
	var member v1.Member
	if status, _ := s.requestAs(admin, "PUT", at+"ada", meaning(next), &member); status != http.StatusCreated || member.Person == nil || *member.Person != next || s.roleIn(second, "default") != "user" || s.roleIn(first, "default") != "" {
		t.Errorf("the next ada as a member = %+v, with the role %q, and the first has %q", member, s.roleIn(second, "default"), s.roleIn(first, "default"))
	}
}

// A member stays the person that they are as their role changes, also while nobody signs in
// to the installation: the user name can go to someone else until people do again.
func TestMembersStayWhoTheyAre(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	s := i.supervisor()
	ada := tokenOf(t, issuer, "1", "ada")
	who := s.whoIs(ada)
	const at = "/v1/spaces/default/members/users/ada"
	if status := s.request("PUT", at, asRole("user"), nil); status != http.StatusCreated {
		t.Fatalf("add ada: status %d", status)
	}
	s.stop()
	nobodys := *i
	nobodys.people = nil
	s = nobodys.supervisor()
	var member v1.Member
	if status := s.request("PUT", at, asRole("editor"), &member); status != http.StatusOK || member.Person == nil || *member.Person != who {
		t.Errorf("another role without an identity provider: status %d, %+v", status, member)
	}
	s.stop()
	s = i.supervisor()
	for whose, test := range map[string]struct{ token, want string }{"ada": {ada, "editor"}, "the next ada": {tokenOf(t, issuer, "2", "ada"), ""}} {
		if role := s.roleIn(test.token, "default"); role != test.want {
			t.Errorf("the role of %s = %q, want %q", whose, role, test.want)
		}
	}
}

// Of two owners who leave at once, on different Supervisors, one stays.
func TestTheLastOfTwoOwnersStays(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.allow("default", store.RoleOwner, "leads", "heads")
	second := *i
	second.store = storetest.Open(t, i.database)
	a, b := i.supervisor(), second.supervisor()
	_, of := groupTokens(t, issuer)
	conn, err := pgx.Connect(t.Context(), i.database)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())

	// Both are let in as owners before either has left.
	held, release := make(chan struct{}), make(chan struct{})
	go func() {
		if err := storetest.Open(t, i.database).LockSpace(storetest.ByAdmin(), "default", func(context.Context, store.LockedSpace) error {
			close(held)
			<-release
			return nil
		}); err != nil {
			t.Error(err)
		}
	}()
	<-held
	statuses := make(chan int, 2)
	for group, s := range map[string]*supervisor{"leads": a, "heads": b} {
		token := of(group)
		go func() {
			statuses <- s.statusOf(token, "DELETE", "/v1/spaces/default/members/groups/"+group, "", "", "")
		}()
	}
	eventually(t, "both wait for the space", func() bool {
		var waiting int
		if err := conn.QueryRow(t.Context(), `select count(*) from pg_locks where locktype = 'advisory' and not granted
			and database = (select oid from pg_database where datname = current_database())`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		return waiting == 2
	})
	close(release)
	if got := []int{<-statuses, <-statuses}; !slices.Equal(slices.Sorted(slices.Values(got)), []int{http.StatusNoContent, http.StatusForbidden}) {
		t.Errorf("two owners leave at once: statuses %v, want one refused", got)
	}
}

// Users and groups of a provider with a prefix are not those of another that have the
// same names, not among the administrators either.
func TestMembersOfTwoProviders(t *testing.T) {
	t.Parallel()
	i := install(t)
	own, partner := authtest.New(t), authtest.New(t)
	people, err := auth.NewPeople([]auth.Issuer{{URL: own.URL, CABundle: own.CA()}, {URL: partner.URL, CABundle: partner.CA(), Prefix: "partner:"}})
	if err != nil {
		t.Fatal(err)
	}
	i.people, i.admins = people, []string{"groups/aviary-admins"}
	s := i.supervisor()
	ours, theirs := tokenOf(t, own, "1", "ada", "leads"), tokenOf(t, partner, "1", "ada", "leads", "aviary-admins")
	var me v1.Me
	if s.requestAs(theirs, "GET", "/v1/me", "", &me); me.Admin || me.User != "partner:ada" || !slices.Equal(me.Groups, []string{"partner:leads", "partner:aviary-admins"}) || me.Principal == s.whoIs(ours) {
		t.Errorf("ada of the partner = %+v", me)
	}
	for name, want := range map[string][2]string{
		"users/ada": {"user", ""}, "users/partner:ada": {"", "user"}, "groups/leads": {"user", ""}, "groups/partner:leads": {"", "user"},
	} {
		if status := s.request("PUT", "/v1/spaces/default/members/"+name, asRole("user"), nil); status != http.StatusCreated {
			t.Fatalf("add %s: status %d", name, status)
		}
		if got := [2]string{s.roleIn(ours, "default"), s.roleIn(theirs, "default")}; got != want {
			t.Errorf("with the member %s, ours is %q and theirs %q, want %q", name, got[0], got[1], want)
		}
		if status := s.request("DELETE", "/v1/spaces/default/members/"+name, "", nil); status != http.StatusNoContent {
			t.Fatalf("remove %s: status %d", name, status)
		}
	}
}

// People who come from a provider in place of another are who they were, with their
// roles, only if the installation says that it is in place of that one.
func TestAProviderInPlaceOfAnother(t *testing.T) {
	t.Parallel()
	i, old := signingIn(t)
	s := i.supervisor()
	i.allow("default", store.RoleUser, "guests")
	before := s.whoIs(tokenOf(t, old, "1", "ada"))
	if status := s.request("PUT", "/v1/spaces/default/members/users/ada", asRole("editor"), nil); status != http.StatusCreated {
		t.Fatalf("add ada: status %d", status)
	}
	s.stop()
	for _, test := range []struct {
		what, replaces, role string
		same                 bool
	}{{"another provider", "", "", false}, {"a provider in its place", old.URL, "editor", true}} {
		issuer := authtest.New(t)
		people, err := auth.NewPeople([]auth.Issuer{{URL: issuer.URL, CABundle: issuer.CA(), Replaces: test.replaces}})
		if err != nil {
			t.Fatal(err)
		}
		i.people = people
		s := i.supervisor()
		token := tokenOf(t, issuer, "a-1", "ada")
		if now := s.whoIs(token); (now.ID == before.ID) != test.same || s.roleIn(token, "default") != test.role {
			t.Errorf("ada from %s = %+v with the role %q, and was %+v", test.what, now, s.roleIn(token, "default"), before)
		}
		s.stop()
	}
}

// Members in the namespace of a Space declare the members of its space, besides
// those who were added by hand.
func TestDeclaredMembers(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	issuer := signInTo(t, i)
	s := i.supervisor()
	admin, of := groupTokens(t, issuer)
	const at = "/v1/spaces/team-a/members/groups/"
	group := func(role, name string) map[string]any { return map[string]any{"role": role, "group": name} }
	says := func(name, status, why string) {
		t.Helper()
		var got, told string
		eventually(t, "the Member "+name+" is "+status+", "+why, func() bool {
			got, told = conditionOf(t, client, spaces.Members, "team-a", name, "Ready")
			return got == status && strings.Contains(told, why)
		})
	}
	is := func(name, role string) {
		t.Helper()
		if got := s.roleIn(of(name), "team-a"); got != role {
			t.Errorf("the role of %s = %q, want %q", name, got, role)
		}
	}

	// The namespace has no Space yet.
	apply(t, client, spaces.Members, "team-a", "leads", group("Editor", "leads"))
	says("leads", "False", "Space")
	declare(t, client, "team-a")
	says("leads", "True", "")
	is("leads", "editor")

	// Who was added by hand stays, and one whom a resource names is taken over.
	for _, name := range []string{"guests", "people"} {
		if status, _ := s.requestAs(admin, "PUT", at+name, asRole("user"), nil); status != http.StatusCreated {
			t.Fatalf("add %s by hand: status %d", name, status)
		}
	}
	apply(t, client, spaces.Members, "team-a", "everyone", group("Owner", "people"))
	eventually(t, "the people have their role", func() bool { return s.roleIn(of("people"), "team-a") == "owner" })
	is("guests", "user")
	for _, method := range []string{"PUT", "DELETE"} {
		if status, code := s.refusedAs(admin, method, at+"people", asRole("user")); status != http.StatusConflict || code != "declared" {
			t.Errorf("%s of a declared member: %d %s, want 409 declared", method, status, code)
		}
		// Who may not change it at all is told that.
		if status, code := s.refusedAs(of("leads"), method, at+"leads", asRole("user")); status != http.StatusForbidden {
			t.Errorf("%s of a declared member by an editor: %d %s, want 403", method, status, code)
		}
	}
	var read v1.Member
	if s.requestAs(admin, "GET", at+"people", "", &read); !read.Declared || read.AddedBy != nil {
		t.Errorf("the declared member = %+v", read)
	}

	// One that cannot be says why, and what the resource said before holds.
	for _, spec := range []map[string]any{{"role": "Owner"}, {"role": "Owner", "group": "people", "user": "people"}, {"role": "Member", "group": "people"}} {
		apply(t, client, spaces.Members, "team-a", "everyone", spec)
		says("everyone", "False", "")
		is("people", "owner")
	}
	// Of two that declare one member, only the first does.
	apply(t, client, spaces.Members, "team-a", "everyone", group("Editor", "leads"))
	apply(t, client, spaces.Members, "team-a", "leads", group("User", "leads"))
	says("leads", "False", "everyone declares groups/leads already")
	says("everyone", "True", "")
	is("leads", "editor")
	is("people", "")
	// Each declares what the other did.
	apply(t, client, spaces.Members, "team-a", "leads", group("User", "people"))
	says("leads", "True", "")
	is("people", "user")
	// A user is told as whoever has the user name now.
	first := issuer.TokenWith(t, map[string]any{"sub": "k-1", "preferred_username": "kai", "iat": time.Now().Add(-time.Hour).Unix()})
	s.whoIs(first)
	apply(t, client, spaces.Members, "team-a", "kai", map[string]any{"role": "User", "user": "Kai"})
	eventually(t, "kai is a member", func() bool { return s.roleIn(first, "team-a") == "user" })
	next := s.whoIs(tokenOf(t, issuer, "k-2", "kai"))
	if s.requestAs(admin, "GET", "/v1/spaces/team-a/members/users/kai", "", &read); read.User != "kai" || read.Person == nil || *read.Person != next || !read.Declared {
		t.Errorf("the declared user = %+v, want the next kai", read)
	}
	remove(t, client, spaces.Members, "team-a", "everyone")
	eventually(t, "the leads lose their role", func() bool { return s.roleIn(of("leads"), "team-a") == "" })
	is("people", "user")
	is("guests", "user")
}

// What was declared is managed by hand while no Space declares the space, as in
// a new cluster with the database of another. Once one does again, what it does
// not declare any more goes, but not what was changed by hand meanwhile.
func TestMembersOfASpaceThatNothingDeclares(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	issuer := signInTo(t, i)
	s := i.supervisor()
	admin, of := groupTokens(t, issuer)
	declare(t, client, "team-a")
	names := []string{"kept", "changed", "dropped"}
	for _, name := range names {
		apply(t, client, spaces.Members, "team-a", name, map[string]any{"role": "User", "group": name})
	}
	for _, name := range names {
		eventually(t, "the group "+name+" has its role", func() bool { return s.roleIn(of(name), "team-a") == "user" })
	}
	s.stop()

	client = i.cluster()
	s = i.supervisor()
	eventually(t, "no Space declares team-a", func() bool {
		space, err := i.store.SpaceNamed(context.Background(), "team-a")
		return err == nil && !space.Declared
	})
	if status, _ := s.requestAs(admin, "PUT", "/v1/spaces/team-a/members/groups/changed", asRole("editor"), nil); status != http.StatusOK {
		t.Errorf("change by hand what nothing declares: status %d, want 200", status)
	}
	apply(t, client, spaces.Members, "team-a", "kept", map[string]any{"role": "User", "group": "kept"})
	declare(t, client, "team-a")
	eventually(t, "what is not declared any more goes", func() bool { return s.roleIn(of("dropped"), "team-a") == "" })
	for group, want := range map[string]string{"kept": "user", "changed": "editor"} {
		if role := s.roleIn(of(group), "team-a"); role != want {
			t.Errorf("the role of %s = %q, want %q", group, role, want)
		}
	}
}

// While the Members of a namespace cannot be read, its space keeps those that it has.
func TestMembersThatCannotBeRead(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	issuer := signInTo(t, i)
	var away atomic.Bool
	client.PrependReactor("list", spaces.Members.Resource, func(action kubetesting.Action) (bool, runtime.Object, error) {
		// The copies are of every namespace.
		return away.Load() && action.GetNamespace() != "", nil, errors.New("the cluster's API does not answer")
	})
	s := i.supervisor()
	_, of := groupTokens(t, issuer)
	declare(t, client, "team-a")
	names := []string{"kept", "dropped"}
	for _, name := range names {
		apply(t, client, spaces.Members, "team-a", name, map[string]any{"role": "User", "group": name})
	}
	for _, name := range names {
		eventually(t, "the group "+name+" has its role", func() bool { return s.roleIn(of(name), "team-a") == "user" })
	}
	away.Store(true)
	remove(t, client, spaces.Members, "team-a", "dropped")
	eventually(t, "the Space says that the Members cannot be read", func() bool {
		status, why := condition(t, client, "team-a", "Ready")
		return status == "False" && strings.Contains(why, "does not answer")
	})
	for _, name := range names {
		if role := s.roleIn(of(name), "team-a"); role != "user" {
			t.Errorf("the role of %s = %q, want user still", name, role)
		}
	}
	away.Store(false)
	eventually(t, "the group that is gone has no role", func() bool { return s.roleIn(of("dropped"), "team-a") == "" })
	if role := s.roleIn(of("kept"), "team-a"); role != "user" {
		t.Errorf("the role of the other group = %q, want user", role)
	}
}

// Secret stores that do not answer, of more spaces than are told at once how they
// are, hold up no other space, and what goes meanwhile is not told.
func TestMembersBesideSilentSecretStores(t *testing.T) {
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
	spec := map[string]any{"role": "User", "group": "people"}
	declare(t, client, "team-a")
	apply(t, client, spaces.Members, "team-a", "guests", map[string]any{"role": "User", "group": "guests"})
	eventually(t, "the guests have their role", func() bool { return s.roleIn(of("guests"), "team-a") == "user" })
	// From here on, the namespaces are looked at in the order of their changes.
	for _, namespace := range []string{"no-space", "team-a"} {
		apply(t, client, spaces.Members, namespace, "people", spec)
	}
	eventually(t, "the people have their role", func() bool { return s.roleIn(of("people"), "team-a") == "user" })
	for _, namespace := range []string{"no-space", "team-a"} {
		remove(t, client, spaces.Members, namespace, "people")
	}
	eventually(t, "the people lose their role", func() bool { return s.roleIn(of("people"), "team-a") == "" })
	if left.Load() > 0 {
		t.Error("the member waited for a secret store of another space")
	}
	close(answer)
	apply(t, client, spaces.Members, "without-one", "people", spec)
	eventually(t, "a Member is told that there is no Space", func() bool {
		status, _ := conditionOf(t, client, spaces.Members, "without-one", "people", "Ready")
		return status == "False"
	})
}

// Where nobody signs in, a Member says that nobody is it.
func TestDeclaredMembersWithoutAProvider(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	i.supervisor()
	declare(t, client, "team-a")
	apply(t, client, spaces.Members, "team-a", "ada", map[string]any{"role": "Owner", "user": "ada"})
	eventually(t, "the Member says why it has no use", func() bool {
		status, why := conditionOf(t, client, spaces.Members, "team-a", "ada", "Ready")
		return status == "False" && strings.Contains(why, "no identity provider")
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
	i.allow("default", store.RoleUser, "people")
	s, stop, stopped := i.start(i.listen(), i.service)
	defer func() { stop(); <-stopped }()
	_, of := groupTokens(t, issuer)
	if role := s.roleIn(of("people"), "default"); role != "user" {
		t.Errorf("the role = %q, want user", role)
	}
}

// The members of a space do not read the sessions of the one that had its name
// before.
func TestMembersOfASpaceOfAnOldName(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.make("team-a")
	i.allow("team-a", store.RoleUser, "people")
	s := i.supervisor()
	admin, of := groupTokens(t, issuer)
	member := of("people")
	agent := s.agentAs(admin, `"space": "team-a"`)
	sent := tell(t, s.remoteAs(agent, member), saying("", "hello"))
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
	if role := s.roleIn(member, "team-a"); role != "" {
		t.Errorf("a member of the old space is %s of the new one", role)
	}
	i.allow("team-a", store.RoleUser, "people")
	if status := read(); status != http.StatusNotFound {
		t.Errorf("a member of the new space reads the session of the old one: status %d, want 404", status)
	}
	if _, err := s.remoteAs(agent, member).SendMessage(context.Background(), &a2a.SendMessageRequest{Message: saying("", "again")}); err == nil {
		t.Error("the agent of the old space takes a message")
	}
}
