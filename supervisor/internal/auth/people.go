package auth

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	v1 "aviary/api/v1"
)

// Issuer is an identity provider whose tokens people and services call the
// API with.
type Issuer struct {
	// Name is what clients call the provider: its host if it is empty.
	Name string `json:"name,omitempty"`
	// URL is where the issuer publishes its discovery document, and names
	// the issuer in its tokens.
	URL string `json:"url"`
	// Audiences, if any, are the audiences of which a token must name one.
	// Without them, a token of any audience is taken.
	Audiences []string `json:"audiences,omitempty"`
	// CABundle, if not empty, holds the certificates in PEM that sign the
	// issuer's, in place of the public authorities.
	CABundle string `json:"caBundle,omitempty"`
	Claims   Claims `json:"claims,omitzero"`
	// Prefix begins the names of the provider's users and groups here, so that they
	// are not taken for those of another.
	Prefix string `json:"prefix,omitempty"`
	// Replaces, if not empty, is the URL of the issuer in whose place this one is.
	// Who comes from this one is whoever had their user name at that one.
	Replaces string `json:"replaces,omitempty"`
}

// Claims are the claims of an issuer's tokens that tell a person's user name, the
// name that clients show, and the person's groups. Each is named as in the token,
// or by its dotted path if it is nested, such as realm_access.roles. An empty one
// is preferred_username, name or groups.
type Claims struct {
	Username string `json:"username,omitempty"`
	Name     string `json:"name,omitempty"`
	Groups   string `json:"groups,omitempty"`
}

// Caller is a person or a service that calls the API with a token of one of
// the installation's issuers.
type Caller struct {
	Issuer, Subject string
	// Username and Groups are the caller's user name, in lowercase, and groups at the
	// provider, and Name is what clients show. A caller without a user name has the
	// subject for one.
	Username, Name string
	Groups         []string
	// Token is from Issued, which is zero if it does not tell, until Expiry.
	Token          string
	Issued, Expiry time.Time
	provider       Issuer
}

// IssuedBefore reports whether the caller's token was issued before the
// other's, as far as both tell.
func (c Caller) IssuedBefore(other Caller) bool {
	return !c.Issued.IsZero() && c.Issued.Before(other.Issued)
}

// ForAudience reports whether the caller's token names an audience that the installation
// asks for, and not just any application of the provider.
func (c Caller) ForAudience() bool { return len(c.provider.Audiences) > 0 }

// User returns the caller's user name with the prefix of the provider, in lowercase.
func (c Caller) User() string { return strings.ToLower(c.provider.Prefix) + c.Username }

// Names returns the names of the members that are the caller: its user name after
// v1.Users, and each of its groups after v1.Groups.
func (c Caller) Names() []string {
	names := make([]string, 0, 1+len(c.Groups))
	names = append(names, v1.Users+c.User())
	for _, group := range c.Groups {
		names = append(names, v1.Groups+c.provider.Prefix+group)
	}
	return names
}

// Replaces returns the URL of the issuer in whose place the caller's is, or "".
func (c Caller) Replaces() string { return c.provider.Replaces }

// read has the caller be the one that the claims of its token tell.
func (c *Caller) read(claims map[string]any) error {
	of := c.provider.Claims
	username := cmp.Or(of.Username, "preferred_username")
	if username == "email" {
		// Anyone may claim an address that no one has verified.
		if verified := valuesOf(claims, "email_verified"); len(verified) > 0 && verified[0] != "true" {
			return errors.New("the token's email is not verified")
		}
	}
	first := func(claim string) string {
		if values := valuesOf(claims, claim); len(values) > 0 {
			return strings.TrimSpace(values[0])
		}
		return ""
	}
	given := cmp.Or(first(username), c.Subject)
	c.Username, c.Name = strings.ToLower(given), cmp.Or(first(cmp.Or(of.Name, "name")), given)
	c.Groups = slices.DeleteFunc(valuesOf(claims, cmp.Or(of.Groups, "groups")), func(group string) bool { return group == "" })
	return nil
}

// valuesOf returns the values of the claim that are texts, without the characters
// that no text in the database can have, or whether it is true.
func valuesOf(claims map[string]any, name string) []string {
	var value any = claims
	if found, ok := claims[name]; ok {
		value = found
	} else {
		for _, step := range strings.Split(name, ".") {
			inside, _ := value.(map[string]any)
			value = inside[step]
		}
	}
	switch value := value.(type) {
	case bool:
		return []string{strconv.FormatBool(value)}
	case string:
		return []string{strings.ReplaceAll(value, "\x00", "")}
	case []any:
		var all []string
		for _, one := range value {
			if one, ok := one.(string); ok {
				all = append(all, strings.ReplaceAll(one, "\x00", ""))
			}
		}
		return all
	}
	return nil
}

// People checks the tokens with which people and services call the API.
type People struct {
	issuers map[string]*issuer
}

type issuer struct {
	Issuer
	client *http.Client

	mu       sync.Mutex
	verifier *oidc.IDTokenVerifier
}

// NewPeople returns the checker of the issuers' tokens.
func NewPeople(issuers []Issuer) (*People, error) {
	if len(issuers) == 0 {
		return nil, errors.New("no issuers")
	}
	p := &People{issuers: map[string]*issuer{}}
	for _, given := range issuers {
		at, err := url.Parse(given.URL)
		if err != nil || (at.Scheme != "https" && at.Scheme != "http") || at.Host == "" || at.RawQuery != "" || at.Fragment != "" {
			return nil, fmt.Errorf("issuer %q is not an http or https URL", given.URL)
		}
		for _, other := range p.issuers {
			theirs, its := strings.ToLower(other.Prefix), strings.ToLower(given.Prefix)
			switch {
			case other.URL == given.URL:
				return nil, fmt.Errorf("issuer %s is given twice", given.URL)
			case theirs == its, theirs != "" && its != "" && (strings.HasPrefix(theirs, its) || strings.HasPrefix(its, theirs)):
				// One could name its users and groups as the other does.
				return nil, fmt.Errorf("the issuers %s and %s need prefixes of their own, of which none begins the other: only one can do without", other.URL, given.URL)
			}
		}
		given.Name = cmp.Or(given.Name, at.Host)
		transport := http.DefaultTransport.(*http.Transport).Clone()
		if given.CABundle != "" {
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM([]byte(given.CABundle)) {
				return nil, fmt.Errorf("the caBundle of issuer %s has no certificate", given.URL)
			}
			transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
		}
		p.issuers[given.URL] = &issuer{Issuer: given, client: &http.Client{Timeout: 10 * time.Second, Transport: transport}}
	}
	return p, nil
}

// Issuers returns the issuers.
func (p *People) Issuers() []Issuer {
	all := make([]Issuer, 0, len(p.issuers))
	for _, is := range p.issuers {
		all = append(all, is.Issuer)
	}
	slices.SortFunc(all, func(a, b Issuer) int { return strings.Compare(a.URL, b.URL) })
	return all
}

// Caller returns whom the token is for, if one of the issuers signed it, it
// has not expired, and it names one of the issuer's audiences if the issuer
// has any.
func (p *People) Caller(ctx context.Context, token string) (Caller, error) {
	named, err := issuerOf(token)
	if err != nil {
		return Caller{}, err
	}
	is, found := p.issuers[named]
	if !found {
		return Caller{}, fmt.Errorf("the token's issuer %q is not one of the installation's", named)
	}
	verifier, err := is.verifierFor(ctx)
	if err != nil {
		return Caller{}, err
	}
	verified, err := verifier.Verify(ctx, token)
	if err != nil {
		return Caller{}, err
	}
	if len(is.Audiences) > 0 && !slices.ContainsFunc(verified.Audience, func(audience string) bool { return slices.Contains(is.Audiences, audience) }) {
		return Caller{}, fmt.Errorf("the token is for %v, none of which the issuer's audiences are", verified.Audience)
	}
	var claims map[string]any
	if err := verified.Claims(&claims); err != nil {
		return Caller{}, err
	}
	if verified.Subject == "" {
		return Caller{}, errors.New("the token has no subject")
	}
	caller := Caller{Issuer: verified.Issuer, Subject: verified.Subject, Token: token, Issued: verified.IssuedAt, Expiry: verified.Expiry, provider: is.Issuer}
	return caller, caller.read(claims)
}

// At returns the caller, who signed in earlier with one of the issuers, with the names
// that the issuer's users and groups have here by now.
func (p *People) At(caller Caller) Caller {
	if is, found := p.issuers[caller.Issuer]; found {
		caller.provider = is.Issuer
	}
	return caller
}

// Known is a user name as an issuer has it.
type Known struct{ Issuer, Name string }

// Known returns what a user name of this installation, in lowercase, can be at the
// issuers.
func (p *People) Known(name string) []Known {
	var known []Known
	for _, is := range p.issuers {
		if there, found := strings.CutPrefix(name, strings.ToLower(is.Prefix)); found && there != "" {
			known = append(known, Known{is.URL, there})
		}
	}
	return known
}

// verifierFor returns the issuer's verifier, which it makes from the issuer's
// discovery document when it first needs it. A failure is not kept, so that
// the next token tries again.
func (is *issuer) verifierFor(ctx context.Context) (*oidc.IDTokenVerifier, error) {
	is.mu.Lock()
	defer is.mu.Unlock()
	if is.verifier != nil {
		return is.verifier, nil
	}
	// The keys are fetched with the context of the first token, so they must
	// outlive its request.
	discovering := oidc.ClientContext(context.WithoutCancel(ctx), is.client)
	provider, err := oidc.NewProvider(discovering, is.URL)
	if err != nil {
		return nil, fmt.Errorf("discover issuer %s: %w", is.URL, err)
	}
	is.verifier = provider.Verifier(&oidc.Config{SkipClientIDCheck: true})
	return is.verifier, nil
}

// issuerOf returns the issuer that the token names, before the token is
// verified, which tells which issuer verifies it.
func issuerOf(token string) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", errors.New("the token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", errors.New("the token is not a JWT")
	}
	var claims struct {
		Issuer string `json:"iss"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Issuer == "" {
		return "", errors.New("the token names no issuer")
	}
	return claims.Issuer, nil
}
