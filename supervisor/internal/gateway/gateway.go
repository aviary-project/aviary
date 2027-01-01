// Package gateway answers Agent Substrate's egress gateway, through which
// every connection of a sandbox leaves.
//
// The API keys and header values of model providers and MCP servers never
// reach a sandbox: it sends a placeholder instead of each. The gateway asks
// the Supervisor, its credential provider for the class [Class], for a
// provider's key or header value and replaces the placeholder with it. The
// provider is the one that the session's harness was set up with, even if its
// agent has another by now. The gateway asks by the value's URI alone, so the
// URI names the scheme, host and port of the requests that the sandbox's egress
// policy puts the value into, and the value is given only while the provider is
// at them.
//
// The gateway also asks, as an external processor, whom a sandbox's
// connections and requests are for, and writes the answer into its access
// log lines. A request to an MCP server names the server in [ServerHeader],
// since servers can share a host and a path, and the answer puts the server's
// headers into the request while the server is on in a turn that runs.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"github.com/google/uuid"
	credprovider "go.ate.dev/substrate/api/credprovider/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"aviary/supervisor/internal/capacity"
	"aviary/supervisor/internal/credentials"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/secret"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// Class names the Supervisor as a credential provider of the egress gateway.
// It is the host of the values' URIs.
const Class = "aviary-project.dev"

// Placeholder is what a sandbox sends in place of a key or a header value.
const Placeholder = "aviary"

// ServerHeader is the header with which a sandbox's request to an MCP server
// names the server, by its name in the space. The gateway removes it from the
// request.
const ServerHeader = "x-aviary-mcp"

// Path segments of the values' URIs.
const (
	modelPart  = "model"
	keyPart    = "key"
	headerPart = "headers"
)

// ModelKey returns the URI of the API key of the harness's model provider, for
// the requests to host.
func ModelKey(host sandbox.Host) string {
	return uri(host, keyPart)
}

// ModelHeader returns the URI of a header of the harness's model provider, for
// the requests to host.
func ModelHeader(host sandbox.Host, name string) string {
	return uri(host, headerPart, strings.ToLower(name))
}

// uri returns the URI of a value for the requests to host. An egress policy
// cannot have a URI with escaped characters, so the names of headers have only
// characters that a URI holds as they are.
func uri(host sandbox.Host, parts ...string) string {
	return "ate-secret://" + Class + "/default/" + modelPart + "/" + endpoint(host) + "/" + strings.Join(parts, "/")
}

// endpoint names the scheme, host and port of requests, as in
// "https:api.example.com:443".
func endpoint(host sandbox.Host) string {
	scheme := "http"
	if host.TLS {
		scheme = "https"
	}
	return scheme + ":" + host.Name + ":" + strconv.Itoa(host.Port)
}

// asked is what a URI names: a value of the harness's model provider.
type asked struct {
	// endpoint is the scheme, host and port of the requests that the value
	// goes into.
	endpoint string
	// header is the header's name, lowercase, or empty for an API key.
	header string
}

func parse(address string) (asked, error) {
	at, err := url.Parse(address)
	if err != nil || at.Scheme != "ate-secret" || at.Host != Class {
		return asked{}, fmt.Errorf("%q is not the URI of a value of %s", address, Class)
	}
	parts := strings.Split(strings.TrimPrefix(at.Path, "/"), "/")
	if len(parts) < 4 || parts[0] != "default" || parts[1] != modelPart || parts[2] == "" {
		return asked{}, fmt.Errorf("%q is not the URI of a value of %s", address, Class)
	}
	switch {
	case len(parts) == 4 && parts[3] == keyPart:
		return asked{endpoint: parts[2]}, nil
	case len(parts) == 5 && parts[3] == headerPart && parts[4] != "":
		return asked{endpoint: parts[2], header: parts[4]}, nil
	}
	return asked{}, fmt.Errorf("%q is not the URI of a value of %s", address, Class)
}

// Service answers the egress gateway for the sandboxes of the sessions. It
// gives a value only to the sandbox of a session with a running turn, only a
// value of the model provider that the harness was set up with or of an MCP
// server on in the session, and only while that provider's or server's URL is
// at the endpoint of the request. A user's token also has to be for an endpoint
// that the installation still sends them to.
type Service struct {
	credprovider.UnimplementedCredentialProviderServer
	extprocv3.UnimplementedExternalProcessorServer
	store *store.Store
	// localhost, if not empty, is the host that sandboxes reach in place of
	// a local host.
	localhost string
	Sources
}

// Sources are where the values that the gateway puts into requests come from.
type Sources struct {
	// Keys open the users' tokens.
	Keys *secret.Keys
	// Tokens supplies session owners' tokens while sign-in is enabled.
	Tokens Tokens
	// Values opens the values of the providers and the servers.
	Values *credentials.Opener
	// Rules tell which endpoints can get the users' tokens.
	Rules spaces.Rules
}

// Tokens reads sealed credentials for endpoints using store.AuthUserToken.
type Tokens interface {
	Token(ctx context.Context, principal uuid.UUID) ([]byte, bool, error)
}

// New returns the service. localhost, if not empty, is the host that sandboxes
// reach in place of a local host.
func New(st *store.Store, localhost string, sources Sources) *Service {
	return &Service{store: st, localhost: localhost, Sources: sources}
}

// sealedToken returns the session owner's token for the endpoint at the URL, or
// the reason for which a request cannot carry it. The installation may have
// removed the endpoint's host since the endpoint was registered.
func (s *Service) sealedToken(ctx context.Context, origin store.Origin, address string) ([]byte, error) {
	if origin.Identity == (store.Identity{}) || s.Tokens == nil {
		return nil, status.Error(codes.PermissionDenied, "the endpoint takes the token of a person who signed in, and the turn has no such sender: a key is not passed on")
	}
	if err := s.Rules.UserTokens(address); err != nil {
		return nil, status.Error(codes.PermissionDenied, err.Error())
	}
	sealed, found, err := s.Tokens.Token(ctx, origin.Owner)
	switch {
	case err != nil:
		return nil, failed(ctx, "read the token of a turn's sender", err)
	case !found:
		return nil, status.Error(codes.PermissionDenied, "the token of the turn's sender has expired: a new one comes once they use Aviary signed in, and not with a personal token")
	}
	return sealed, nil
}

// userToken opens the session owner's token for an authorized request to the
// endpoint at the URL.
func (s *Service) userToken(ctx context.Context, origin store.Origin, address string) (string, error) {
	sealed, err := s.sealedToken(ctx, origin, address)
	if err != nil {
		return "", err
	}
	token, err := s.Keys.Open(sealed, store.TokenPlace(origin.Owner))
	if err != nil {
		return "", failed(ctx, "open the token of a turn's sender", err)
	}
	return token, nil
}

// at reports whether sandboxes reach the URL at the endpoint.
func (s *Service) at(address, named string) bool {
	reached, err := sandbox.Reached(address, s.localhost)
	if err != nil {
		return false
	}
	host, err := sandbox.HostOf(reached)
	return err == nil && endpoint(host) == named
}

// actorDomain is the trust domain of actors' SPIFFE IDs.
const actorDomain = "substrate-actor.local"

// sandboxOf returns the sandbox that has the actor's SPIFFE ID,
// spiffe://substrate-actor.local/<kind>/<atespace>/session-<ID>, as its ID
// and its session. The kind is worker-for-actor for the certificate of the
// actor's tunnel, and actor otherwise. The ID has the actor's atespace: the
// actor is the session's sandbox only if the session records that ID.
func sandboxOf(actor string) (string, uuid.UUID, bool) {
	at, err := url.Parse(actor)
	if err != nil || at.Scheme != "spiffe" || at.Host != actorDomain {
		return "", uuid.Nil, false
	}
	for _, kind := range []string{"worker-for-actor", "actor"} {
		rest, found := strings.CutPrefix(at.Path, "/"+kind+"/")
		if !found {
			continue
		}
		atespace, name, named := strings.Cut(rest, "/")
		session, isSession := sandbox.SessionOf(name)
		if !named || !isSession {
			return "", uuid.Nil, false
		}
		return sandbox.ID(atespace, session), session, true
	}
	return "", uuid.Nil, false
}

// errNotTheSandbox refuses an actor that is not the sandbox of its session.
var errNotTheSandbox = status.Error(codes.PermissionDenied, "the actor is not the sandbox of a session")

// FetchSecret returns the value that the URI names, for the actor's sandbox.
// It logs every value that it gives, with the turn that the request comes
// from.
func (s *Service) FetchSecret(ctx context.Context, request *credprovider.FetchSecretRequest) (*credprovider.FetchSecretResponse, error) {
	answer, err := s.fetchSecret(ctx, request)
	if status.Code(err) == codes.ResourceExhausted {
		// The gateway answers 403 to a code that it does not expect, which a
		// harness does not retry. Process keeps the code, since Envoy itself
		// retries Unavailable.
		err = status.Error(codes.Unavailable, status.Convert(err).Message())
	}
	return answer, err
}

func (s *Service) fetchSecret(ctx context.Context, request *credprovider.FetchSecretRequest) (*credprovider.FetchSecretResponse, error) {
	id, sessionID, known := sandboxOf(request.GetActorSpiffeId())
	if !known {
		return nil, errNotTheSandbox
	}
	what, err := parse(request.GetUri())
	if err != nil {
		return nil, status.Error(codes.NotFound, err.Error())
	}
	origin, provider, err := s.providerFor(ctx, id, sessionID, what)
	if err != nil {
		return nil, err
	}
	if what.header == "" && provider.Auth == store.AuthUserToken {
		token, err := s.userToken(ctx, origin, provider.URL)
		if status.Code(err) == codes.PermissionDenied {
			// The gateway answers what is refused here with a text of its own.
			// Process, which it asks next, refuses the request with the reason.
			return &credprovider.FetchSecretResponse{OpaqueBytes: []byte(Placeholder)}, nil
		}
		if err != nil {
			return nil, err
		}
		logger(origin).InfoContext(ctx, "user's token put into a request of a sandbox", "provider", provider.Name)
		return &credprovider.FetchSecretResponse{OpaqueBytes: []byte(token)}, nil
	}
	given, place, header := provider.APIKey, provider.KeyPlace(), "authorization"
	if what.header != "" {
		i := slices.IndexFunc(provider.Headers, func(header store.Header) bool { return strings.EqualFold(header.Name, what.header) })
		if i < 0 {
			return nil, status.Error(codes.NotFound, "the model provider has no such header")
		}
		header = provider.Headers[i].Name
		given, place = provider.Headers[i].Credential, provider.HeaderPlace(header)
	} else if given.IsZero() {
		return nil, status.Error(codes.NotFound, "the model provider has no API key")
	}
	value, err := s.Values.Open(store.BySandbox(ctx, origin.SessionID), store.Space{ID: provider.Space, Name: origin.Space}, given, place)
	if err != nil {
		return nil, failed(ctx, "open a value of a model provider", err)
	}
	logger(origin).InfoContext(ctx, "value put into a request of a sandbox", "provider", provider.Name, "header", header)
	return &credprovider.FetchSecretResponse{OpaqueBytes: []byte(value)}, nil
}

func (s *Service) providerFor(ctx context.Context, id string, sessionID uuid.UUID, what asked) (store.Origin, store.Provider, error) {
	ctx = store.BySandbox(ctx, sessionID)
	origin, provider, err := s.store.RunningProvider(ctx, sessionID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.Origin{}, store.Provider{}, s.unprovided(ctx, sessionID)
	case err != nil:
		return store.Origin{}, store.Provider{}, failed(ctx, "look up the running turn of a session", err)
	case origin.Sandbox != id:
		return store.Origin{}, store.Provider{}, errNotTheSandbox
	case !s.at(provider.URL, what.endpoint):
		return store.Origin{}, store.Provider{}, status.Error(codes.PermissionDenied, "the value is for another endpoint than the model provider's")
	}
	if origin.TurnID == uuid.Nil {
		if err := s.store.AwaitModel(ctx, sessionID); err != nil {
			return store.Origin{}, store.Provider{}, failed(ctx, "await the model response", err)
		}
	}
	return origin, provider, nil
}

// unprovided returns why the session has no model provider whose values its
// sandbox may use.
func (s *Service) unprovided(ctx context.Context, sessionID uuid.UUID) error {
	access, err := s.store.HarnessAccess(ctx, sessionID)
	switch {
	case err != nil:
		return failed(ctx, "look up why a session has no model provider", err)
	case access.Calls && !access.Provided:
		return status.Error(codes.PermissionDenied, "the model provider that the turn uses is deleted")
	case access.Calls || access.Busy:
		// A background command cannot use the provider by itself. When it ends,
		// the agent asks its model about it, and that request can arrive before
		// the Supervisor has read that it ended, behind all that it printed, or
		// just as it saves that.
		return status.Error(codes.Unavailable, "only a background command runs in the session, as far as is known yet")
	}
	return status.Error(codes.PermissionDenied, "no turn runs in the session")
}

// mcpHeaders returns the headers of the MCP server for a request of the
// session's sandbox to the host, with their values in plain text. It returns
// none unless a turn runs in the session and the server is on in the session
// as SessionMcpServers has it then: the request goes out without them. The
// URL of a server that is on must be at the host. Its errors are gRPC
// statuses: PermissionDenied and NotFound refuse the request, and Unavailable
// means that it may succeed later.
func (s *Service) mcpHeaders(ctx context.Context, id string, sessionID uuid.UUID, named string, to sandbox.Host) ([]store.Header, error) {
	origin, server, err := s.store.RunningMcpServer(store.BySandbox(ctx, sessionID), sessionID, named)
	switch {
	case errors.Is(err, store.ErrNotFound):
		slog.InfoContext(ctx, "request to an MCP server sent without its headers, since no turn with the server on runs in the session",
			"session", sessionID, "mcp_server", named)
		return nil, nil
	case err != nil:
		return nil, failed(ctx, "look up an MCP server of the running turn of a session", err)
	case origin.Sandbox != id:
		return nil, errNotTheSandbox
	case server.Transport != store.TransportHTTP || !s.at(server.URL, endpoint(to)):
		return nil, status.Error(codes.PermissionDenied, "the request is for another endpoint than the MCP server's")
	}
	log := logger(origin)
	opened := make([]store.Header, 0, len(server.Headers)+1)
	for _, header := range server.Headers {
		value, err := s.Values.Open(store.BySandbox(ctx, origin.SessionID), store.Space{ID: server.Space, Name: origin.Space}, header.Credential, server.HeaderPlace(header.Name))
		if err != nil {
			return nil, failed(ctx, "open a value of an MCP server", err)
		}
		opened = append(opened, store.Header{Name: header.Name, Credential: store.Credential{Plain: value}})
		log.InfoContext(ctx, "value put into a request of a sandbox", "mcp_server", server.Name, "header", header.Name)
	}
	if server.Auth == store.AuthUserToken {
		token, err := s.userToken(ctx, origin, server.URL)
		if err != nil {
			return nil, err
		}
		opened = append(opened, store.Header{Name: "authorization", Credential: store.Credential{Plain: "Bearer " + token}})
		log.InfoContext(ctx, "user's token put into a request of a sandbox", "mcp_server", server.Name)
	}
	return opened, nil
}

// logger returns a logger that names the turn, and its sender if it has one.
func logger(origin store.Origin) *slog.Logger {
	log := slog.With("turn", origin.TurnID, "session", origin.SessionID, "agent", origin.Agent, "space", origin.Space)
	for name, value := range sender(origin) {
		log = log.With(name, value)
	}
	return log
}

// sender returns the fields that name who sent the turn as the log of the API's requests
// does: the person, or the key.
func sender(origin store.Origin) map[string]any {
	switch {
	case origin.Identity != (store.Identity{}):
		return map[string]any{"user": origin.Identity.Subject, "issuer": origin.Identity.Issuer}
	case origin.Key != "":
		return map[string]any{"credential": origin.Key}
	}
	return nil
}

// failed returns the error of a call that failed on the Supervisor's side.
func failed(ctx context.Context, doing string, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	if errors.Is(err, capacity.ErrBusy) {
		return status.Error(codes.ResourceExhausted, "gateway busy, retry later")
	}
	slog.ErrorContext(ctx, doing, "error", err)
	return status.Error(codes.Unavailable, "internal error")
}
