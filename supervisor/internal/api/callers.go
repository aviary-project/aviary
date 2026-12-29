package api

import (
	"bufio"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/gateway"
	"aviary/supervisor/internal/metrics"
	"aviary/supervisor/internal/store"
)

// Callers says how the API knows who calls it.
type Callers struct {
	// Master are the keys with which store.Admin calls the API.
	Master *auth.MasterKeys
	// Sandboxes checks the tokens with which sandboxes call the API. It is nil
	// if they do not call it.
	Sandboxes *auth.Sandboxes
	// People checks the tokens with which people and services call the API,
	// if they sign in, and Admins are the names of the installation's
	// administrators among them, as members of spaces are named.
	People *auth.People
	Admins []string
	// SignedInFor is how long after someone signed in last agents act for them, what they
	// opened with a token that has expired since goes on, and their personal tokens work, if
	// PersonalTokens is set.
	SignedInFor    time.Duration
	PersonalTokens bool
	// LookAgain is how often it is decided again whether a request that stays open may
	// go on: every minute, unless it is set.
	LookAgain time.Duration
	// CLI is the client of one of the issuers with which command-line tools
	// sign people in, or nil if the installation names none.
	CLI *v1.AuthClient
}

// lookAgain is how long what was decided for a request holds.
func (c Callers) lookAgain() time.Duration { return cmp.Or(c.LookAgain, time.Minute) }

// caller is who sends a request: a principal, or an agent from its session's
// sandbox, which acts for one.
type caller struct {
	session    *store.Session
	delegation store.Delegation
	principal  store.Principal
	// person is whom the token of the request names, if it has one of a provider, or else
	// the person whose personal token it has or for whom an agent acts, as they signed in
	// last.
	person *auth.Caller
	// token is the personal token that the request has, if it has one, with which the
	// person may do no more than it says.
	token *store.PersonalToken
	// admin is set for whoever may do everything, and everywhere for an administrator
	// whose personal token says less: they may do that in every space.
	admin, everywhere bool
	// key is the name of what the request has, if it is a key, master or of a space, or a
	// personal token, or of the key for which an agent acts, and secret the thing itself.
	// expires is when it does, unless it is a master key, and space the name of the space
	// that a key is of.
	key, secret, space string
	expires            *time.Time
	// busy is set if the request found no place.
	busy atomic.Bool
	// reads is whose session the request is about, unless it is the caller's own.
	reads atomic.Pointer[uuid.UUID]
}

// kind names the caller's kind in the log.
func (c *caller) kind() string {
	switch {
	case c.session != nil:
		return "agent"
	case c.principal.ID != uuid.Nil:
		return c.principal.Kind
	}
	return "unknown"
}

// named returns the attributes that name the caller in the log: a person, and what they
// call with if it has a name, or a key.
func (c *caller) named() (attributes []any) {
	if c.person != nil {
		attributes = append(attributes, "user", c.person.Subject, "issuer", c.person.Issuer)
	}
	if c.key != "" {
		attributes = append(attributes, "credential", c.key)
	}
	return attributes
}

// lets returns what is left to the caller of the access that a space gives them.
func (c *caller) lets(given store.Access) store.Access {
	switch {
	case c.everywhere:
		given.Role = c.token.Role
	case c.token != nil:
		given.Role = min(given.Role, c.token.Role)
	}
	return given
}

// asMember returns by what the members of spaces name the caller.
func (c *caller) asMember() store.Caller {
	named := store.Caller{Principal: c.principal.ID}
	if c.person != nil {
		named.Names = c.person.Names()
	}
	return named
}

// author returns the caller as the audit log names who did something.
func (c *caller) author() store.Author {
	author := store.Author{Principal: c.principal}
	if c.principal.Kind != v1.KindKey {
		// The key of a space is the principal itself.
		author.Credential = c.key
	}
	if c.person != nil {
		author.Identity = store.Identity{Issuer: c.person.Issuer, Subject: c.person.Subject}
	}
	return author
}

type callerKey struct{}

// callerOf returns who sends the request. It is empty until the request's
// caller is known.
func callerOf(ctx context.Context) *caller {
	if found, ok := ctx.Value(callerKey{}).(*caller); ok {
		return found
	}
	return &caller{}
}

// callingSession returns the session from which an agent sends the request,
// if a sandbox sent it.
func callingSession(ctx context.Context) (store.Session, bool) {
	if session := callerOf(ctx).session; session != nil {
		return *session, true
	}
	return store.Session{}, false
}

var (
	errNoCredential = refusal(http.StatusUnauthorized, "unauthenticated",
		"the request needs a bearer token that the API takes: one of the installation's identity providers, a personal one, or a key")
	errKeyExpired    = refusal(http.StatusUnauthorized, "unauthenticated", "the key has expired: an owner of its space can rotate it")
	errKeyRevoked    = refusal(http.StatusUnauthorized, "unauthenticated", "the key is revoked")
	errOnlyAdmins    = refusal(http.StatusForbidden, "forbidden", "only the installation's administrators may do this")
	errNoOneToActFor = refusal(http.StatusForbidden, "forbidden", "the session owner does not match the installation's sign-in settings")
	errAwayTooLong   = refusal(http.StatusForbidden, "forbidden",
		"the person for whom this is done has not signed in for too long: they have to sign in to Aviary")
)

func probe(r *http.Request) bool {
	return r.URL.Path == "/healthz" || r.URL.Path == "/readyz"
}

// logged logs every request but the checks of the Supervisor's health, with
// who sent it, once it is answered.
func (a *api) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if probe(r) {
			next.ServeHTTP(w, r)
			return
		}
		began := time.Now()
		who := &caller{}
		recorder := &recorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r.WithContext(context.WithValue(r.Context(), callerKey{}, who)))
		attributes := append([]any{
			"method", r.Method, "path", r.URL.Path, "status", recorder.status, "duration", time.Since(began),
			"caller", who.kind(),
		}, who.named()...)
		if who.space != "" {
			// Another space can have a key of the name.
			attributes = append(attributes, "space", who.space)
		}
		if who.session != nil {
			attributes = append(attributes, "session", who.session.ID, "root", who.session.RootID())
		}
		if owner := who.reads.Load(); owner != nil {
			attributes = append(attributes, "owner", *owner)
		}
		if who.busy.Load() {
			a.metrics.Busy()
		}
		slog.InfoContext(r.Context(), "request", attributes...)
	})
}

// recorder keeps the status of a response.
type recorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (r *recorder) WriteHeader(status int) {
	if !r.wrote {
		r.status, r.wrote = status, true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController flush the event streams.
func (r *recorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func (r *recorder) Flush() {
	_ = r.FlushError()
}

func (r *recorder) FlushError() error {
	return http.NewResponseController(r.ResponseWriter).Flush()
}

// Hijack lets a request open a WebSocket.
func (r *recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	r.status, r.wrote = http.StatusSwitchingProtocols, true
	return http.NewResponseController(r.ResponseWriter).Hijack()
}

// A sandbox can only call agents over A2A while its session has active work.
// It acts for the session's owner.
func (a *api) identify(next http.Handler) http.Handler {
	return handler(func(w http.ResponseWriter, r *http.Request) error {
		who := callerOf(r.Context())
		if probe(r) {
			next.ServeHTTP(w, r)
			return nil
		}
		if r.Header.Get(gateway.SandboxHeader) != "" {
			session, origin, err := a.sandboxSession(r)
			if err != nil {
				if err == errNoSandboxToken {
					a.metrics.Unauthenticated(metrics.WrongSandbox)
				}
				return err
			}
			who.session = &session
			who.delegation = origin
			if !strings.HasPrefix(r.URL.Path, "/a2a/") {
				return errOnlyA2A
			}
			if err := a.actFor(r.Context(), who, session.Owner); err != nil {
				return err
			}
			next.ServeHTTP(w, r)
			return nil
		}
		if r.URL.Path == "/v1/auth" {
			// How to sign in is told to anyone.
			next.ServeHTTP(w, r)
			return nil
		}
		if err := a.authenticate(w, r, who); err != nil {
			return err
		}
		next.ServeHTTP(w, r)
		return nil
	})
}

// appHeader is set on a request to which the server of an app has added a master
// key, since it came without a credential.
const appHeader = "X-Aviary-App"

// authenticate has the request be that of whom its bearer token names: a person, a key
// of a space, or the administrator if it is a master key.
func (a *api) authenticate(w http.ResponseWriter, r *http.Request, who *caller) error {
	token := bearer(r)
	if token == "" {
		a.metrics.Unauthenticated(metrics.NoCredential)
		w.Header().Set("WWW-Authenticate", `Bearer realm="aviary"`)
		return errNoCredential
	}
	refuse := func(why error, reason string, attributes ...any) error {
		a.metrics.Unauthenticated(reason)
		slog.InfoContext(r.Context(), "credential refused", append([]any{"reason", reason, "path", r.URL.Path}, attributes...)...)
		w.Header().Set("WWW-Authenticate", `Bearer realm="aviary", error="invalid_token"`)
		return why
	}
	if auth.IsJWT(token) {
		if !a.signingIn() {
			return refuse(errNoCredential, metrics.WrongToken, "error", "the installation has no identity providers")
		}
		person, err := a.callers.People.Caller(r.Context(), token)
		if err != nil {
			return refuse(errNoCredential, metrics.WrongToken, "error", err)
		}
		return a.signIn(r.Context(), who, person)
	}
	var refused *apiError
	switch err := a.bySecret(r.Context(), who, token); {
	case errors.As(err, &refused) && refused.status == http.StatusUnauthorized:
		// A key tells by how it begins which one it was.
		return refuse(err, metrics.WrongKey, "begins", auth.Begins(token))
	case err != nil:
		return err
	case a.signingIn() && r.Header.Get(appHeader) != "":
		// The app was there before people signed in. Whoever opens it now does.
		return refuse(errNoCredential, metrics.AppKey, "credential", who.key)
	}
	return nil
}

// bySecret has the request be that of whose the secret is: a key of a space, the person who
// made a personal token, or the administrator if it is a master key. It returns
// errNoCredential for one that is none of these.
func (a *api) bySecret(ctx context.Context, who *caller, secret string) error {
	switch {
	case auth.IsSecret(secret, auth.KeyPrefix):
		return a.byKey(ctx, who, secret)
	case auth.IsSecret(secret, auth.TokenPrefix):
		return a.byToken(ctx, who, secret)
	}
	name, err := a.callers.Master.Name(secret)
	if err != nil || name == "" {
		return cmp.Or(err, error(errNoCredential))
	}
	who.principal, who.admin, who.key, who.secret = store.Admin, true, name, secret
	return nil
}

// byKey has the request be that of the key of a space, which is a principal of its own.
func (a *api) byKey(ctx context.Context, who *caller, secret string) error {
	key, err := a.store.UseKey(store.ByUnknown(ctx), auth.HashOf(secret))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errNoCredential
	case err != nil:
		return err
	case key.RevokedAt != nil:
		return errKeyRevoked
	case key.Secrets[0].Expired:
		return errKeyExpired
	}
	who.principal, who.key, who.secret = key.Principal(), key.Name, secret
	who.space, who.expires = key.SpaceName, key.Secrets[0].ExpiresAt
	return nil
}

// signIn has the request be the person's.
func (a *api) signIn(ctx context.Context, who *caller, person auth.Caller) error {
	principal, err := a.personOf(ctx, person)
	if err != nil {
		return err
	}
	who.principal, who.person, who.admin = principal, &person, a.administers(person)
	return nil
}

// administers reports whether the person is one of the installation's administrators.
func (a *api) administers(person auth.Caller) bool {
	return slices.ContainsFunc(person.Names(), func(name string) bool { return slices.Contains(a.callers.Admins, name) })
}

// actFor has the request of an agent be the owner's of its session. A person has the names
// with which they signed in last, for a while after that. Their roles are those that
// the names have by now, and a key's that which it has.
func (a *api) actFor(ctx context.Context, who *caller, owner uuid.UUID) error {
	if err := a.asLast(ctx, who, owner); err != nil {
		return err
	}
	if who.person != nil && time.Since(who.person.Issued) > a.callers.SignedInFor {
		return errAwayTooLong
	}
	return nil
}

// asLast has the caller be the principal, a person as they signed in last, however long ago
// that was.
func (a *api) asLast(ctx context.Context, who *caller, id uuid.UUID) error {
	if id == store.Admin.ID {
		who.principal, who.admin = store.Admin, true
		return nil
	}
	principal, person, err := a.signedInLast(ctx, id)
	switch {
	case err != nil:
		return err
	case principal.Kind == v1.KindKey:
		who.principal, who.key = principal, principal.Name
		return nil
	case person == nil:
		// Their provider is no longer one of the installation's.
		return errNoOneToActFor
	}
	who.principal, who.person, who.admin = principal, person, a.administers(*person)
	return nil
}

// signedInLast returns the principal, and the person as they signed in last with one of the
// installation's providers, or nil if they never did.
func (a *api) signedInLast(ctx context.Context, id uuid.UUID) (store.Principal, *auth.Caller, error) {
	principal, last, err := a.store.PrincipalFor(ctx, id, each(a.issuers(), func(issuer store.Issuer) string { return issuer.URL }))
	if err != nil || last.Issuer == "" {
		return principal, nil, err
	}
	person := a.callers.People.At(auth.Caller{
		Issuer: last.Issuer, Subject: last.Subject, Username: last.Username, Name: last.Name, Groups: last.Groups, Issued: last.Issued,
	})
	return principal, &person, nil
}

// again returns the caller of a request that has gone on for a while as they are by now,
// or why their credential no longer counts. The token of an identity provider counts
// until it expires, by when whoever sent it has another: from then on they are who they
// were as they signed in last.
func (a *api) again(ctx context.Context) (*caller, error) {
	who := callerOf(ctx)
	switch {
	case who.session != nil:
		_, err := a.store.SandboxCaller(ctx, who.session.ID)
		if errors.Is(err, store.ErrNotFound) {
			err = errNoActiveWork
		}
		now := &caller{session: who.session}
		if err == nil {
			err = a.actFor(ctx, now, who.session.Owner)
		}
		return now, err
	case who.secret != "":
		now := &caller{}
		return now, a.bySecret(ctx, now, who.secret)
	case who.person != nil && time.Now().After(who.person.Expiry):
		now := &caller{}
		return now, a.actFor(ctx, now, who.principal.ID)
	}
	return who, nil
}

// bearerProtocol begins the subprotocol in which a request that opens a
// WebSocket offers its caller's token, in base64url without padding, as
// Kubernetes' clients do: a page in a browser cannot give a WebSocket an
// Authorization header.
const bearerProtocol = "base64url.bearer.authorization.k8s.io."

// bearer returns the token of the request's caller, or nothing if it has
// none: the bearer token of its Authorization header, or else, if it opens a
// WebSocket, the one among the subprotocols that it offers.
func bearer(r *http.Request) string {
	if token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); found {
		return token
	}
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return ""
	}
	for _, offered := range r.Header.Values("Sec-WebSocket-Protocol") {
		for name := range strings.SplitSeq(offered, ",") {
			if encoded, found := strings.CutPrefix(strings.TrimSpace(name), bearerProtocol); found {
				token, _ := base64.RawURLEncoding.DecodeString(encoded)
				return string(token)
			}
		}
	}
	return ""
}

// howToSignIn answers how callers sign in, to anyone: the issuers whose
// tokens the API takes, and the client with which command-line tools sign
// people in.
func (a *api) howToSignIn(w http.ResponseWriter, _ *http.Request) error {
	told := v1.Auth{Issuers: []v1.Issuer{}, CLI: a.callers.CLI}
	if a.callers.People != nil {
		for _, issuer := range a.callers.People.Issuers() {
			told.Issuers = append(told.Issuers, v1.Issuer{Name: issuer.Name, URL: issuer.URL})
		}
	}
	respond(w, http.StatusOK, told)
	return nil
}

// me answers who calls, the caller's roles in the spaces, and whether they
// have work.
func (a *api) me(w http.ResponseWriter, r *http.Request) error {
	who := callerOf(r.Context())
	me := v1.Me{Principal: *who.principal.Shown(), Admin: who.admin, ExpiresAt: who.expires}
	if who.token != nil {
		me.Token = who.token.Name
	}
	if who.person != nil {
		me.Issuer, me.Subject, me.User = who.person.Issuer, who.person.Subject, who.person.User()
		for _, name := range who.person.Names() {
			if group, is := strings.CutPrefix(name, v1.Groups); is {
				me.Groups = append(me.Groups, group)
			}
		}
	}
	spaces, access, err := a.spacesTo(r.Context(), talk)
	if err != nil {
		return err
	}
	for _, space := range spaces {
		if role := access[space.ID].Role; role != store.NoRole {
			if me.Roles == nil {
				me.Roles = map[string]string{}
			}
			me.Roles[space.Name] = role.String()
		}
	}
	if me.Working, err = a.store.IsWorking(r.Context(), who.principal.ID); err != nil {
		return err
	}
	respond(w, http.StatusOK, me)
	return nil
}
