package auth_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/auth/authtest"
)

// A token of one of the issuers tells its caller. An issuer with audiences takes only
// a token that names one of them.
func TestPeople(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	open, strict := authtest.New(t), authtest.New(t)
	people, err := auth.NewPeople([]auth.Issuer{
		{URL: open.URL, CABundle: open.CA()},
		{URL: strict.URL, Audiences: []string{"aviary"}, CABundle: strict.CA(), Prefix: "partner:"},
	})
	if err != nil {
		t.Fatal(err)
	}
	caller, err := people.Caller(ctx, open.TokenWith(t, map[string]any{"sub": "alice"}))
	if err != nil || caller.Subject != "alice" || caller.Issuer != open.URL || time.Since(caller.Issued) > time.Minute {
		t.Fatalf("Caller = %+v, %v, want alice of the first issuer", caller, err)
	}
	if _, err := people.Caller(ctx, strict.TokenWith(t, map[string]any{"sub": "bob", "aud": "aviary"})); err != nil {
		t.Errorf("a token for the audience of the issuer: %v", err)
	}
	for what, token := range map[string]string{
		"a token for another audience":  strict.TokenWith(t, map[string]any{"sub": "bob", "aud": "elsewhere"}),
		"a token for no audience":       strict.TokenWith(t, map[string]any{"sub": "bob", "aud": nil}),
		"a token of an unknown issuer":  authtest.New(t).TokenWith(t, map[string]any{"sub": "eve"}),
		"an expired token":              open.TokenWith(t, map[string]any{"sub": "alice", "exp": time.Now().Add(-time.Minute).Unix()}),
		"a token without a subject":     open.TokenWith(t, map[string]any{}),
		"something that is not a token": "aviary",
		"no token":                      "",
	} {
		if caller, err := people.Caller(ctx, token); err == nil {
			t.Errorf("%s: Caller = %+v, want an error", what, caller)
		}
	}
	if caller, err := people.Caller(ctx, open.TokenWith(t, map[string]any{"sub": "alice", "iat": nil})); err != nil || !caller.Issued.IsZero() {
		t.Errorf("a token that does not tell when it was issued: %+v, %v", caller, err)
	}
}

// The claims that the issuer's settings name tell a caller's names, which begin with
// the issuer's prefix in the installation.
func TestNamesOfCallers(t *testing.T) {
	t.Parallel()
	issuer := authtest.New(t)
	for what, test := range map[string]struct {
		of     auth.Issuer
		claims map[string]any
		name   string
		names  []string
	}{
		"the usual claims": {
			claims: map[string]any{"preferred_username": "Ada.Kim", "name": "Ada Kim", "groups": []string{"Leads", "team-a"}},
			name:   "Ada Kim", names: []string{"users/ada.kim", "groups/Leads", "groups/team-a"},
		},
		"claims of the settings": {
			of:     auth.Issuer{Claims: auth.Claims{Username: "https://example.com/login", Name: "profile.full", Groups: "realm_access.roles"}},
			claims: map[string]any{"https://example.com/login": "ada", "profile": map[string]any{"full": "Ada"}, "realm_access": map[string]any{"roles": []any{"lead", 7}}, "groups": []string{"other"}},
			name:   "Ada", names: []string{"users/ada", "groups/lead"},
		},
		"a prefix": {
			of:     auth.Issuer{Prefix: "partner:"},
			claims: map[string]any{"preferred_username": "ada", "groups": "leads"},
			name:   "ada", names: []string{"users/partner:ada", "groups/partner:leads"},
		},
		"a prefix with letters of both cases": {
			of:     auth.Issuer{Prefix: "Partner:"},
			claims: map[string]any{"preferred_username": "Ada", "groups": "Leads"},
			name:   "Ada", names: []string{"users/partner:ada", "groups/Partner:Leads"},
		},
		"nothing but the subject": {name: "The-Service", names: []string{"users/the-service"}},
		"texts that cannot be kept": {
			claims: map[string]any{"preferred_username": " a\x00da ", "name": "", "groups": []string{"", "\x00", "le\x00ads"}},
			name:   "ada", names: []string{"users/ada", "groups/leads"},
		},
		"a verified address": {
			of:     auth.Issuer{Claims: auth.Claims{Username: "email"}},
			claims: map[string]any{"email": "Ada@example.com", "email_verified": true},
			name:   "Ada@example.com", names: []string{"users/ada@example.com"},
		},
		"an address of which nothing is told": {
			of:     auth.Issuer{Claims: auth.Claims{Username: "email"}},
			claims: map[string]any{"email": "ada@example.com"},
			name:   "ada@example.com", names: []string{"users/ada@example.com"},
		},
	} {
		test.of.URL, test.of.CABundle = issuer.URL, issuer.CA()
		people, err := auth.NewPeople([]auth.Issuer{test.of})
		if err != nil {
			t.Fatal(err)
		}
		claims := map[string]any{"sub": "The-Service"}
		maps.Copy(claims, test.claims)
		caller, err := people.Caller(t.Context(), issuer.TokenWith(t, claims))
		if err != nil || caller.Name != test.name || !slices.Equal(caller.Names(), test.names) {
			t.Errorf("%s: named %q, %q, %v, want %q, %q", what, caller.Name, caller.Names(), err, test.name, test.names)
		}
	}
	people, err := auth.NewPeople([]auth.Issuer{{URL: issuer.URL, CABundle: issuer.CA(), Claims: auth.Claims{Username: "email"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, verified := range []any{false, "false"} {
		if caller, err := people.Caller(t.Context(), issuer.TokenWith(t, map[string]any{"sub": "eve", "email": "ada@example.com", "email_verified": verified})); err == nil {
			t.Errorf("an address that is not verified (%v) names %+v", verified, caller)
		}
	}
}

// Of the user names of an installation, those that begin with an issuer's prefix are of
// its users.
func TestWhereAUserNameIsKnown(t *testing.T) {
	t.Parallel()
	people, err := auth.NewPeople([]auth.Issuer{{URL: "https://idp.example.com"}, {URL: "https://partner.example.com", Prefix: "Partner:"}})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]auth.Known{
		"ada":         {{Issuer: "https://idp.example.com", Name: "ada"}},
		"partner:ada": {{Issuer: "https://idp.example.com", Name: "partner:ada"}, {Issuer: "https://partner.example.com", Name: "ada"}},
		"partner:":    {{Issuer: "https://idp.example.com", Name: "partner:"}},
	} {
		known := people.Known(name)
		slices.SortFunc(known, func(a, b auth.Known) int { return strings.Compare(a.Issuer, b.Issuer) })
		if !slices.Equal(known, want) {
			t.Errorf("%s is known as %+v, want %+v", name, known, want)
		}
	}
}

// An issuer must be an http or https URL, and given once. Of several, only one can do
// without a prefix, and none can name its users as another does.
func TestIssuersAreChecked(t *testing.T) {
	t.Parallel()
	const one, other = "https://idp.example.com", "https://partner.example.com"
	for _, issuers := range [][]auth.Issuer{
		nil,
		{{URL: "idp.example.com"}},
		{{URL: one}, {URL: one, Prefix: "b:"}},
		{{URL: one, CABundle: "not a certificate"}},
		{{URL: one}, {URL: other}},
		{{URL: one, Prefix: "a:"}, {URL: other, Prefix: "a:"}},
		{{URL: one, Prefix: "a:"}, {URL: other, Prefix: "A:"}},
		{{URL: one, Prefix: "a"}, {URL: other, Prefix: "ab"}},
		{{URL: one, Prefix: "ab"}, {URL: other, Prefix: "a"}},
	} {
		if _, err := auth.NewPeople(issuers); err == nil {
			t.Errorf("NewPeople(%+v) took them", issuers)
		}
	}
	people, err := auth.NewPeople([]auth.Issuer{{URL: one}, {URL: other, Name: "Partner", Prefix: "a:"}})
	if err != nil {
		t.Fatal(err)
	}
	if issuers := people.Issuers(); issuers[0].Name != "idp.example.com" || issuers[1].Name != "Partner" {
		t.Errorf("the issuers are called %q and %q", issuers[0].Name, issuers[1].Name)
	}
}
