package api

import (
	"bufio"
	"context"
	"encoding/base64"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/gateway"
	"aviary/supervisor/internal/store"
)

// Callers says how the API knows who calls it.
type Callers struct {
	// Sandboxes checks the tokens with which sandboxes call the API. It is nil
	// if they do not call it.
	Sandboxes *auth.Sandboxes
	// People checks the tokens with which people and services call the API,
	// if they sign in, and Admins match the administrators of the
	// installation. Without People, every caller is store.Admin.
	People *auth.People
	Admins []auth.Rule
	// NameClaim names the claim of a token that holds its caller's name, as
	// a rule names one. Clients show the name with what the caller did.
	NameClaim string
	// CLI is the client of one of the issuers with which command-line tools
	// sign people in, or nil if the installation names none.
	CLI *v1.AuthClient
}

// caller is who sends a request: a principal, or an agent from its session's
// sandbox, which acts for one.
type caller struct {
	session    *store.Session
	delegation store.Delegation
	principal  store.Principal
	// person is whom the token of the request names, if it has one, or else
	// the one that is kept of the person for whom an agent acts.
	person *auth.Caller
	admin  bool
	// busy is set if the request found no place.
	busy atomic.Bool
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

// author returns the caller as the audit log names who did something.
func (c *caller) author() store.Author {
	author := store.Author{Principal: c.principal}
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
	errNoToken = refusal(http.StatusUnauthorized, "unauthenticated",
		"the request needs a bearer token of one of the installation's identity providers")
	errForbidden       = refusal(http.StatusForbidden, "forbidden", "the caller may not do this")
	errNoOneToActFor   = refusal(http.StatusForbidden, "forbidden", "the session owner does not match the installation's sign-in settings")
	errSenderTokenGone = refusal(http.StatusForbidden, "forbidden",
		"the token of the person for whom the agent works has expired: a new one comes once they open Aviary or send a message")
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
		attributes := []any{
			"method", r.Method, "path", r.URL.Path, "status", recorder.status, "duration", time.Since(began),
			"caller", who.kind(),
		}
		if who.person != nil {
			attributes = append(attributes, "user", who.person.Subject, "issuer", who.person.Issuer)
		}
		if who.session != nil {
			attributes = append(attributes, "session", who.session.ID, "root", who.session.RootID())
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
		if !a.signingIn() {
			who.principal, who.admin = store.Admin, true
			next.ServeHTTP(w, r)
			return nil
		}
		token := bearer(r)
		if token == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="aviary"`)
			return errNoToken
		}
		person, err := a.callers.People.Caller(r.Context(), token)
		if err != nil {
			slog.InfoContext(r.Context(), "token refused", "path", r.URL.Path, "error", err)
			w.Header().Set("WWW-Authenticate", `Bearer realm="aviary", error="invalid_token"`)
			return errNoToken
		}
		if err := a.signIn(r.Context(), who, person); err != nil {
			return err
		}
		next.ServeHTTP(w, r)
		return nil
	})
}

// signIn has the request be the person's.
func (a *api) signIn(ctx context.Context, who *caller, person auth.Caller) error {
	principal, err := a.personOf(ctx, person)
	if err != nil {
		return err
	}
	who.principal, who.person, who.admin = principal, &person, person.Matches(a.callers.Admins)
	return nil
}

// actFor has the request of an agent be the owner's, with the rights that the
// owner has by now.
func (a *api) actFor(ctx context.Context, who *caller, owner uuid.UUID) error {
	switch {
	case a.signingIn() == (owner == store.Admin.ID):
		// Sign-in was turned on or off since the session was opened.
		return errNoOneToActFor
	case owner == store.Admin.ID:
		who.principal, who.admin = store.Admin, true
		return nil
	case a.secrets.Keys == nil:
		return errSenderTokenGone
	}
	person, err := a.keptToken(ctx, owner)
	if err != nil {
		return err
	}
	if err := a.signIn(ctx, who, person); err != nil {
		return err
	}
	if who.principal.ID != owner {
		return errSenderTokenGone
	}
	return nil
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
	told := v1.Auth{Issuers: []string{}, CLI: a.callers.CLI}
	if a.callers.People != nil {
		for _, issuer := range a.callers.People.Issuers() {
			told.Issuers = append(told.Issuers, issuer.URL)
		}
	}
	respond(w, http.StatusOK, told)
	return nil
}

// me answers who calls, the caller's roles in the spaces, and whether they
// have work.
func (a *api) me(w http.ResponseWriter, r *http.Request) error {
	who := callerOf(r.Context())
	me := v1.Me{Principal: *who.principal.Shown(), Admin: who.admin}
	if who.person != nil {
		me.Issuer, me.Subject = who.person.Issuer, who.person.Subject
		spaces, err := a.store.Spaces(r.Context())
		if err != nil {
			return err
		}
		for _, space := range spaces {
			if role := a.roleIn(r.Context(), space); role != noRole {
				if me.Roles == nil {
					me.Roles = map[string]string{}
				}
				me.Roles[space.Name] = role.String()
			}
		}
		if me.Working, err = a.store.IsWorking(r.Context(), who.principal.ID); err != nil {
			return err
		}
	}
	respond(w, http.StatusOK, me)
	return nil
}
