package app

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	credprovider "go.ate.dev/substrate/api/credprovider/v1"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/auth/authtest"
	"aviary/supervisor/internal/gateway"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// tokenAs makes a personal token for whoever has the credential, and returns it.
func (s *supervisor) tokenAs(credential, body string) (token v1.Token) {
	s.t.Helper()
	if status, _ := s.requestAs(credential, "POST", "/v1/me/tokens", body, &token); status != http.StatusCreated || token.Secret == "" {
		s.t.Fatalf("make a token %s: status %d, %+v", body, status, token)
	}
	return token
}

// A personal token is whoever made it: with it, a script goes on with what they began in
// the app, and can do no more than they can, nor than the token says. It makes no other.
func TestPersonalTokens(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	i.make("elsewhere")
	i.allow("elsewhere", store.RoleEditor, "users")
	s := i.supervisor()
	admin, mia := as("ada", "aviary-admins"), as("mia", "users")
	agent := s.agentAs(admin)
	expires := time.Now().Add(90 * 24 * time.Hour).UTC().Truncate(time.Second)
	made := s.tokenAs(mia, `{"name": "laptop", "role": "user", "expires_at": "`+expires.Format(time.RFC3339)+`"}`)
	token := made.Secret
	if !auth.IsSecret(token, auth.TokenPrefix) || made.Begins != token[:8] || made.Role != "user" || !made.ExpiresAt.Equal(expires) ||
		made.UsedAt != nil || made.Person != nil {
		t.Fatalf("the token that was made = %+v", made)
	}

	// Mia is Mia, whatever she calls with.
	var me v1.Me
	s.requestAs(token, "GET", "/v1/me", "", &me)
	if me.Principal != s.whoIs(mia) || me.Token != "laptop" || !me.ExpiresAt.Equal(expires) || me.Admin ||
		me.Roles["default"] != "user" || me.Roles["elsewhere"] != "user" {
		t.Errorf("who has the token = %+v", me)
	}
	begun := tell(t, s.remoteAs(agent, mia), saying("", "hello"))
	given := s.service.TurnWith(t, string(begun.ID))
	given.Tell("started", started)
	s.done(mia, agent, begun, given)
	next := tell(t, s.remoteAs(agent, token), saying(begun.ContextID, "and then"))
	given = s.service.TurnWith(t, string(next.ID))
	given.Tell("started", started)
	s.done(token, agent, next, given)

	// Mia edits what is elsewhere, but not with this token, and nobody makes a token with one.
	const provider = "/v1/spaces/elsewhere/model-providers/models"
	editor := s.tokenAs(mia, `{"name": "sync", "role": "editor"}`).Secret
	key := s.keyAs(admin, "bot", `{"role": "editor"}`).Secret
	for _, test := range []struct {
		what, token, method, path, body string
		status                          int
	}{
		{"change a provider", token, "PUT", provider, `{"url": "https://models.example.com/v1"}`, 403},
		{"change a provider as an editor", editor, "PUT", provider, `{"url": "https://models.example.com/v1"}`, 201},
		{"change a provider where she is a user", editor, "PUT", "/v1/spaces/default/model-providers/more", `{"url": "https://models.example.com/v1"}`, 403},
		{"list her tokens", token, "GET", "/v1/me/tokens", "", 403},
		{"make a token", editor, "POST", "/v1/me/tokens", `{"name": "more", "role": "user"}`, 403},
		{"revoke a token", editor, "DELETE", "/v1/me/tokens/laptop", "", 403},
		{"find everyone's", editor, "GET", "/v1/tokens", "", 403},
		{"make a token with a master key", masterKey, "POST", "/v1/me/tokens", `{"name": "more", "role": "user"}`, 403},
		{"make a token with a key", key, "POST", "/v1/me/tokens", `{"name": "more", "role": "user"}`, 403},
	} {
		if status, _ := s.requestAs(test.token, test.method, test.path, test.body, nil); status != test.status {
			t.Errorf("%s: status %d, want %d", test.what, status, test.status)
		}
	}
	if texts := s.audit(admin, "/v1/spaces/elsewhere/audit?kind=model_providers"); !slices.Equal(texts, []string{"mia create model_providers/models"}) {
		t.Errorf("the audit log tells %q", texts)
	}
	var audited v1.Audit
	if s.requestAs(admin, "GET", "/v1/spaces/elsewhere/audit?kind=model_providers", "", &audited); audited.Entries[0].Credential != "sync" {
		t.Errorf("the audit log tells of the credential %q, want sync", audited.Entries[0].Credential)
	}

	// With her role goes that of her tokens.
	storetest.Drop(t, i.store, store.LockedSpace.DeleteMember, i.space("elsewhere").ID, v1.Groups+"users")
	if status, _ := s.refusedAs(editor, "GET", provider, ""); status != http.StatusNotFound {
		t.Errorf("a token in a space that its person has left: status %d, want 404", status)
	}

	for _, wrong := range []struct{ body, why string }{
		{`{"name": "Laptop", "role": "user"}`, "lowercase"}, {`{"name": "a", "role": "king"}`, "user, editor, owner or admin"}, {`{"name": "a"}`, "user, editor, owner or admin"},
		{`{"name": "a", "role": "user", "expires_at": "2020-01-01T00:00:00Z"}`, "in the past"},
	} {
		if status, why := s.refusalOf(mia, "POST", "/v1/me/tokens", wrong.body); status != http.StatusBadRequest || !strings.Contains(why, wrong.why) {
			t.Errorf("make %s: %d %q, want 400 for %q", wrong.body, status, why, wrong.why)
		}
	}
	if status, code := s.refusedAs(mia, "POST", "/v1/me/tokens", `{"name": "laptop", "role": "user"}`); status != http.StatusConflict || code != "exists" {
		t.Errorf("another token of the name: %d %s", status, code)
	}
	if status, _ := s.refusedAs(mia, "POST", "/v1/me/tokens", `{"name": "root", "role": "admin"}`); status != http.StatusForbidden {
		t.Errorf("a token of an administrator for someone who is none: status %d", status)
	}

	// She sees what she has, and revokes it.
	var listed v1.Tokens
	s.requestAs(mia, "GET", "/v1/me/tokens", "", &listed)
	if len(listed.Tokens) != 2 || listed.Tokens[0].Name != "laptop" || listed.Tokens[0].Secret != "" || listed.Tokens[0].UsedAt == nil || listed.Unavailable != "" {
		t.Errorf("her tokens = %+v", listed)
	}
	if status, _ := s.requestAs(mia, "DELETE", "/v1/me/tokens/laptop", "", nil); status != http.StatusNoContent {
		t.Fatalf("revoke her token: status %d", status)
	}
	if status, why := s.refusalOf(token, "GET", "/v1/me", ""); status != http.StatusUnauthorized || !strings.Contains(why, "revoked") {
		t.Errorf("a token that is revoked: %d %q", status, why)
	}
	var session v1.Session
	if s.requestAs(mia, "GET", "/v1/sessions/"+begun.ContextID, "", &session); session.EndedAt != nil {
		t.Errorf("the session of a revoked token = %+v, want it to go on", session)
	}
	if texts, want := s.audit(admin, "/v1/audit?kind=tokens"), []string{"mia create tokens/laptop of mia", "mia create tokens/sync of mia", "mia delete tokens/laptop of mia"}; !slices.Equal(texts, want) {
		t.Errorf("the audit log tells %q, want %q", texts, want)
	}
}

// A person makes ten tokens at most. The list tells so before they try another, and has
// them make one again once they revoke one.
func TestMostPersonalTokens(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	s := i.supervisor()
	mia := as("mia", "users")
	listed := func() (listed v1.Tokens) {
		t.Helper()
		if status, _ := s.requestAs(mia, "GET", "/v1/me/tokens", "", &listed); status != http.StatusOK {
			t.Fatalf("list her tokens: status %d", status)
		}
		return listed
	}
	for n := range 10 {
		if why := listed().Unavailable; why != "" {
			t.Fatalf("with %d tokens she can make no other: %s", n, why)
		}
		s.tokenAs(mia, fmt.Sprintf(`{"name": "script-%d", "role": "user"}`, n))
	}
	const more = `{"name": "one-more", "role": "user"}`
	var refused v1.Error
	if status, _ := s.requestAs(mia, "POST", "/v1/me/tokens", more, &refused); status != http.StatusConflict || refused.Code != "tokens_full" ||
		!strings.Contains(refused.Message, "10 personal tokens at most") {
		t.Errorf("make another: %d %+v", status, refused)
	}
	if all := listed(); len(all.Tokens) != 10 || all.Unavailable != refused.Message {
		t.Errorf("her %d tokens, and why she can make no other: %q", len(all.Tokens), all.Unavailable)
	}
	if status, _ := s.requestAs(mia, "DELETE", "/v1/me/tokens/script-0", "", nil); status != http.StatusNoContent {
		t.Fatalf("revoke one: status %d", status)
	}
	if why := listed().Unavailable; why != "" {
		t.Errorf("once one is revoked she can make no other: %s", why)
	}
	s.tokenAs(mia, more)
}

// Whoever reads the sessions of everyone does so with a token of a role that does, and
// nobody does with one who could not without.
func TestWhatPersonalTokensRead(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	s := i.supervisor()
	admin, mia := as("ada", "aviary-admins"), as("mia", "users")
	agent := s.agentAs(admin)
	sent := tell(t, s.remoteAs(agent, mia), saying("", "hello"))
	reads := func(credential, role string) string {
		t.Helper()
		return s.tokenAs(credential, `{"name": "as-`+role+`", "role": "`+role+`"}`).Secret
	}
	for what, test := range map[string]struct {
		token  string
		status int
	}{
		"an owner's as an editor":         {reads(as("oda", "owners"), "editor"), http.StatusOK},
		"an owner's as a user":            {reads(as("oda", "owners"), "user"), http.StatusNotFound},
		"a user's as an owner":            {reads(as("uma", "users"), "owner"), http.StatusNotFound},
		"an administrator's as an editor": {reads(admin, "editor"), http.StatusOK},
		"an administrator's as a user":    {reads(admin, "user"), http.StatusNotFound},
	} {
		if status, _ := s.requestAs(test.token, "GET", "/v1/sessions/"+sent.ContextID, "", nil); status != test.status {
			t.Errorf("%s token gets the session of mia: status %d, want %d", what, status, test.status)
		}
		var listed v1.Sessions
		s.requestAs(test.token, "GET", "/v1/spaces/default/sessions", "", &listed)
		if sees := len(listed.Sessions) == 1; sees != (test.status == http.StatusOK) {
			t.Errorf("%s token lists %d sessions", what, len(listed.Sessions))
		}
	}
}

// An administrator's token can say less than that: it then does as much in every space, and
// nothing of the installation.
func TestTokensOfAdministrators(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	i.make("elsewhere")
	s := i.supervisor()
	admin, mia := as("ada", "aviary-admins"), as("mia", "users")
	root, editor := s.tokenAs(admin, `{"name": "root", "role": "admin"}`).Secret, s.tokenAs(admin, `{"name": "sync", "role": "editor"}`).Secret
	for path, want := range map[string][2]int{
		"PUT /v1/spaces/more": {201, 403}, "GET /v1/audit": {200, 403}, "GET /v1/keys": {200, 403}, "GET /v1/tokens": {200, 403},
		"GET /v1/spaces/elsewhere/members": {200, 403}, "GET /v1/spaces/elsewhere/model-providers": {200, 200},
	} {
		method, path, _ := strings.Cut(path, " ")
		for n, token := range []string{root, editor} {
			if status, _ := s.requestAs(token, method, path, "", nil); status != want[n] {
				t.Errorf("%s %s with the token %d: status %d, want %d", method, path, n, status, want[n])
			}
		}
	}
	var me v1.Me
	if s.requestAs(editor, "GET", "/v1/me", "", &me); me.Admin || me.Roles["elsewhere"] != "editor" {
		t.Errorf("who has the token of an editor = %+v", me)
	}

	// Administrators find anyone's token by how it begins, and revoke it.
	leaked := s.tokenAs(mia, `{"name": "laptop", "role": "user"}`)
	var found v1.Tokens
	s.requestAs(admin, "GET", "/v1/tokens?q="+leaked.Begins, "", &found)
	if len(found.Tokens) != 1 || found.Tokens[0].ID != leaked.ID || *found.Tokens[0].Person != s.whoIs(mia) || found.Tokens[0].Paused || found.Tokens[0].Secret != "" {
		t.Fatalf("the token that begins so = %+v", found)
	}
	if s.requestAs(admin, "GET", "/v1/tokens?limit=2", "", &found); len(found.Tokens) != 2 || !found.More || found.Tokens[0].ID != leaked.ID {
		t.Errorf("the newest tokens = %+v", found)
	}
	if status, _ := s.requestAs(admin, "DELETE", "/v1/tokens/"+leaked.ID, "", nil); status != http.StatusNoContent {
		t.Fatalf("revoke it: status %d", status)
	}
	if status, _ := s.refusedAs(leaked.Secret, "GET", "/v1/me", ""); status != http.StatusUnauthorized {
		t.Errorf("a token that an administrator revoked: status %d, want 401", status)
	}
	if status, _ := s.refusedAs(admin, "DELETE", "/v1/tokens/"+leaked.ID, ""); status != http.StatusNotFound {
		t.Errorf("revoke it again: status %d, want 404", status)
	}
	if texts := s.audit(admin, "/v1/audit?name=laptop"); !slices.Equal(texts, []string{"mia create tokens/laptop of mia", "ada delete tokens/laptop of mia"}) {
		t.Errorf("the audit log tells %q", texts)
	}
}

// Only administrators revoke a token by its ID, whoever's it is.
func TestWhoRevokesTokensByID(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	s := i.supervisor()
	admin, mia := as("ada", "aviary-admins"), as("mia", "users")
	made := s.tokenAs(mia, `{"name": "laptop", "role": "user"}`)
	for what, credential := range map[string]string{
		"itself": made.Secret, "its person": mia, "someone else": as("uma", "users"), "a key": s.keyAs(as("oda", "owners"), "bot", `{"role": "editor"}`).Secret,
		"an administrator's token for less": s.tokenAs(admin, `{"name": "sync", "role": "owner"}`).Secret,
	} {
		if status, _ := s.refusedAs(credential, "DELETE", "/v1/tokens/"+made.ID, ""); status != http.StatusForbidden {
			t.Errorf("%s revokes a token by its ID: status %d, want 403", what, status)
		}
	}
	if status, _ := s.requestAs(made.Secret, "GET", "/v1/me", "", nil); status != http.StatusOK {
		t.Errorf("the token after that: status %d", status)
	}
}

// Whoever administers no more does no more with their tokens than as a member, and what
// they follow with one tells them no more than that.
func TestTokensOfWhoAdministersNoMore(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.allow("default", store.RoleUser, "users")
	i.make("elsewhere")
	i.lookAgain = 50 * time.Millisecond
	s := i.supervisor()
	at := func(ago time.Duration, groups ...string) string {
		return issuer.TokenWith(t, map[string]any{"sub": "ada", "groups": groups, "iat": time.Now().Add(-ago).Unix()})
	}
	admin := at(time.Hour, "aviary-admins", "users")
	root, editor := s.tokenAs(admin, `{"name": "root", "role": "admin"}`).Secret, s.tokenAs(admin, `{"name": "sync", "role": "editor"}`).Secret
	followed := map[string]<-chan spaceEvent{"where she is nothing": s.followSpace(root, "elsewhere"), "where she is a user": s.followSpace(root, "default")}
	s.whoIs(at(0, "users"))
	for what, token := range map[string]string{"an administrator's": root, "an editor's": editor} {
		for path, want := range map[string]int{
			"/v1/audit": 403, "/v1/keys": 403, "/v1/spaces/elsewhere/agents": 404, "/v1/spaces/default/agents": 200, "/v1/spaces/default/model-providers": 403,
		} {
			if status, _ := s.requestAs(token, "GET", path, "", nil); status != want {
				t.Errorf("GET %s with %s token of who is none any more: status %d, want %d", path, what, status, want)
			}
		}
	}
	for where, follow := range followed {
		ends(t, "of who administers no more, "+where, follow)
	}
}

// A token that has expired is refused, and so is what it follows.
func TestTokensExpire(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	i.lookAgain = 50 * time.Millisecond
	s := i.supervisor()
	token := s.tokenAs(as("mia", "users"), `{"name": "laptop", "role": "user", "expires_at": "2099-01-01T00:00:00Z"}`).Secret
	follow := s.followSpace(token, "default")
	storetest.Exec(t, i.database, "update personal_tokens set expires_at = now()")
	if status, why := s.refusalOf(token, "GET", "/v1/me", ""); status != http.StatusUnauthorized || !strings.Contains(why, "expired") {
		t.Errorf("a token that has expired: %d %q", status, why)
	}
	ends(t, "of a token that has expired", follow)
}

// What a token follows goes on as its space changes, and tells what the token has there.
func TestWhatTokensFollow(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	s := i.supervisor()
	admin := as("ada", "aviary-admins")
	for _, whose := range []string{admin, as("oda", "owners")} {
		follow := s.followSpace(s.tokenAs(whose, `{"name": "watch", "role": "user"}`).Secret, "default")
		for _, change := range []struct {
			method string
			status int
		}{{"PUT", http.StatusCreated}, {"DELETE", http.StatusNoContent}} {
			if status, _ := s.requestAs(admin, change.method, "/v1/spaces/default/members/users/someone", asRole("user"), nil); status != change.status {
				t.Fatalf("%s a member: status %d", change.method, status)
			}
			if told := spaceTold(t, follow, "space", func(v1.Space) bool { return true }); told.Role != "user" {
				t.Errorf("the stream tells the role %q, want that of the token", told.Role)
			}
		}
	}
}

// A personal token works for as long as its person signs in now and then: whoever has left
// the company does not.
func TestTokensPause(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	i.allow("default", store.RoleUser, "users")
	i.lookAgain = 50 * time.Millisecond
	s := i.supervisor()
	at := func(ago time.Duration) string {
		return issuer.TokenWith(t, map[string]any{"sub": "mia", "groups": []string{"users"}, "iat": time.Now().Add(-ago).Unix()})
	}
	admin := issuer.TokenWith(t, map[string]any{"sub": "ada", "groups": []string{"aviary-admins"}})
	token := s.tokenAs(at(time.Hour), `{"name": "laptop", "role": "user"}`).Secret
	follow := s.followSpace(token, "default")
	storetest.Exec(t, i.database, "update identities set issued_at = now() - interval '40 days' where subject = 'mia'")
	if status, why := s.refusalOf(token, "GET", "/v1/spaces", ""); status != http.StatusUnauthorized || !strings.Contains(why, "sign in") {
		t.Errorf("the token of someone who does not sign in: %d %q", status, why)
	}
	ends(t, "of a token that is paused", follow)
	var found v1.Tokens
	if s.requestAs(admin, "GET", "/v1/tokens", "", &found); len(found.Tokens) != 1 || !found.Tokens[0].Paused {
		t.Errorf("the tokens as administrators see them = %+v, want it paused", found)
	}
	s.whoIs(at(0))
	if status, _ := s.requestAs(token, "GET", "/v1/spaces", "", nil); status != http.StatusOK {
		t.Errorf("the token once its person signs in again: status %d", status)
	}
}

// Only a token of the provider for this installation makes a personal one, which works
// while the installation has the provider, and an installation can take none.
func TestWhereTokensAreMade(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	mia := issuer.TokenWith(t, map[string]any{"sub": "mia", "groups": []string{"aviary-admins"}})
	token := i.supervisor().tokenAs(mia, `{"name": "laptop", "role": "user"}`).Secret

	anyones := *i
	anyones.people = peopleOf(t, issuer)
	none := *i
	none.noTokens = true
	for name, test := range map[string]struct {
		in     *installation
		why    string
		status int
	}{
		"no audiences": {&anyones, "audiences", http.StatusOK}, "no personal tokens": {&none, "takes no personal tokens", http.StatusUnauthorized},
	} {
		s := test.in.supervisor()
		var listed v1.Tokens
		if status, _ := s.requestAs(mia, "GET", "/v1/me/tokens", "", &listed); status != http.StatusOK || !strings.Contains(listed.Unavailable, test.why) {
			t.Errorf("%s: her tokens are %+v, status %d", name, listed, status)
		}
		if status, why := s.refusalOf(mia, "POST", "/v1/me/tokens", `{"name": "more", "role": "user"}`); status != http.StatusForbidden || !strings.Contains(why, test.why) {
			t.Errorf("%s: make a token: %d %q", name, status, why)
		}
		if status, _ := s.requestAs(token, "GET", "/v1/me", "", nil); status != test.status {
			t.Errorf("%s: a request with one: status %d, want %d", name, status, test.status)
		}
	}
	other, nobodys := *i, *i
	other.people, nobodys.people = peopleOf(t, authtest.New(t), authtest.Audience), nil
	for name, in := range map[string]*installation{"another provider": &other, "no provider": &nobodys} {
		if status, _ := in.supervisor().refusedAs(token, "GET", "/v1/me", ""); status != http.StatusUnauthorized {
			t.Errorf("a token where there is %s: status %d, want 401", name, status)
		}
	}
}

// The endpoints that take the users' tokens get the person's own while it lasts, whatever
// they sent the message with, and never a personal token.
func TestPersonalTokensGoNowhereElse(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	host := sandbox.Host{TLS: true, Name: "gateway.example.com", Port: 443}
	i.making.tokenHosts = []sandbox.Host{host}
	s := i.supervisor()
	admin := issuer.TokenWith(t, map[string]any{"sub": "ada", "groups": []string{"aviary-admins"}, "exp": time.Now().Add(time.Hour).Unix()})
	s.createAs(admin, "model-providers", `{"name": "models", "url": "https://gateway.example.com/v1", "auth": "user_token"}`)
	agent := s.createAs(admin, "agents", `{"name": "an-agent", "sandbox": "opencode", "model": "a-model", "provider": "models"}`)
	token := s.tokenAs(admin, `{"name": "root", "role": "admin"}`).Secret
	var checked v1.Check
	if status, _ := s.requestAs(token, "POST", "/v1/spaces/default/model-providers/models/check", "", &checked); status != http.StatusOK || checked.Reached ||
		!strings.Contains(checked.Reason, "carries none that it may get") {
		t.Errorf("check with a personal token: status %d, %+v", status, checked)
	}
	fetch := func() string {
		t.Helper()
		sent := tell(t, s.remoteAs(agent, token), saying("", "hello"))
		given := s.service.TurnWith(t, string(sent.ID))
		given.Tell("started", started)
		answer, err := s.gateway.FetchSecret(context.Background(), &credprovider.FetchSecretRequest{
			Uri: gateway.ModelKey(host), ActorSpiffeId: "spiffe://substrate-actor.local/actor/" + given.Sandbox,
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(answer.GetOpaqueBytes())
	}
	if got := fetch(); got != admin {
		t.Errorf("the provider gets %q, want the token of the provider that the person has", got)
	}
}
