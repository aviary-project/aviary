package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"

	"aviary/supervisor/internal/gateway"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

// setup is what the turn's harness is given, and what its sandbox may
// reach.
type setup struct {
	// provider is the agent's model provider, which the harness uses until it
	// is set up anew.
	provider     string
	instructions string
	environment  map[string]string
	servers      []sandbox.McpServer
	egress       sandbox.Egress
	// surfaces reports whether the agent draws surfaces in the turn: the
	// agent may, and the sender of the turn's message shows them.
	surfaces bool
}

// errHostNotAllowed fails a turn whose agent's model provider is at a host
// that the installation does not let sandboxes reach.
var errHostNotAllowed = errors.New("the installation does not let sandboxes reach the model provider at")

// These fail a turn whose agent names what its space does not have.
var (
	errNoProvider = errors.New("the agent's space has no model provider named")
	errNoSandbox  = errors.New("the agent's space has no sandbox named")
)

// setUp returns what the turn's harness is given: the agent's model at its
// provider's URL, and the MCP servers on in the turn's session, with
// placeholders in place of the provider's key and of the values of headers.
// The sandbox reaches only the installation's hosts, so the provider and the
// servers must be at hosts that they allow: the turn fails if the provider is
// not, and leaves out a server that is not. The gateway reads the requests to
// every server of the agent's space at an allowed host, so that the session
// turns servers on and off without changing the sandbox's egress. The egress
// gateway puts the key and the values into the requests.
//
// The gateway puts the provider's key and headers into every request to its
// host that has their headers. Servers can share a host, and a path, with
// each other and with the provider, so a server with headers is given
// gateway.ServerHeader with its name, and the gateway asks the Supervisor for
// the server's headers for each request that names it. The Supervisor gives
// them only while the server is on in the session.
func (d *Driver) setUp(ctx context.Context, turn store.FollowedTurn) (setup, error) {
	agent, err := d.store.Agent(ctx, turn.AgentID)
	if err != nil {
		return setup{}, fmt.Errorf("get the turn's agent: %w", err)
	}
	// Also for one that is awake: what the agent names is what its turns run in.
	if _, _, err := d.madeOf(ctx, turn.SessionID); err != nil {
		return setup{}, err
	}
	provider, err := d.store.Provider(ctx, agent.Space, agent.Provider)
	if errors.Is(err, store.ErrNotFound) {
		return setup{}, fmt.Errorf("%w %s", errNoProvider, agent.Provider)
	}
	if err != nil {
		return setup{}, fmt.Errorf("get the model provider of the turn's agent: %w", err)
	}
	address, err := sandbox.Reached(provider.URL, d.config.Localhost)
	if err != nil {
		return setup{}, fmt.Errorf("the model provider's URL: %w", err)
	}
	host, err := sandbox.HostOf(address)
	if err != nil {
		return setup{}, err
	}
	if !d.Allows(host) {
		return setup{}, fmt.Errorf("%w %s: an administrator adds its host to egress.allowedHosts", errHostNotAllowed, address)
	}
	set := setup{
		provider: provider.Name, instructions: agent.Instructions,
		egress:   sandbox.Egress{Hosts: slices.Clone(d.config.Hosts)},
		surfaces: agent.A2UI && Shows(turn.Message),
	}
	headers := map[string]string{}
	// The gateway puts the provider's key, or the token of the turn's sender,
	// into the requests' authorization header.
	if !provider.APIKey.IsZero() || provider.Auth == store.AuthUserToken {
		set.egress.Secrets = append(set.egress.Secrets, sandbox.Secret{
			Host: host, Header: "authorization", Prefix: "Bearer ", URI: gateway.ModelKey(host),
		})
	}
	for _, header := range provider.Headers {
		headers[header.Name] = gateway.Placeholder
		set.egress.Secrets = append(set.egress.Secrets, sandbox.Secret{
			Host: host, Header: header.Name, URI: gateway.ModelHeader(host, header.Name),
		})
	}
	// A provider without secrets is reached at its host, which the
	// installation's hosts may not name, as the host in place of localhost.
	if len(set.egress.Secrets) == 0 {
		set.egress.Hosts = append(set.egress.Hosts, host)
	}
	if d.config.SandboxAPI != "" {
		api, err := sandbox.HostOf(d.config.SandboxAPI)
		if err != nil {
			return setup{}, fmt.Errorf("the URL at which sandboxes reach the API: %w", err)
		}
		set.egress.Secrets = append(set.egress.Secrets, sandbox.Secret{
			Host: api, Header: "authorization", Prefix: "Bearer ", Audience: d.config.SandboxAPI,
		})
	}
	encoded, err := json.Marshal(headers)
	if err != nil {
		return setup{}, err
	}
	set.environment = map[string]string{
		"AVIARY_LLM_BASE_URL": strings.TrimSuffix(address, "/"),
		"AVIARY_LLM_MODEL":    agent.Model,
		// The egress gateway puts the provider's key, if it has one, in its
		// place.
		"AVIARY_LLM_API_KEY": gateway.Placeholder,
		"AVIARY_LLM_HEADERS": string(encoded),
	}
	if d.config.SandboxAPI != "" {
		// The agents at this address take the placeholder as a bearer token,
		// which the egress gateway replaces with the sandbox's token.
		set.environment["AVIARY_A2A_URL"] = strings.TrimSuffix(d.config.SandboxAPI, "/") + "/a2a"
		set.environment["AVIARY_A2A_TOKEN"] = gateway.Placeholder
	}
	on, err := d.store.SessionMcpServers(ctx, []uuid.UUID{turn.SessionID})
	if err != nil {
		return setup{}, fmt.Errorf("get the MCP servers of the turn's session: %w", err)
	}
	spaceServers, err := d.store.McpServers(ctx, agent.Space)
	if err != nil {
		return setup{}, fmt.Errorf("get the MCP servers of the agent's space: %w", err)
	}
	for _, server := range spaceServers {
		isOn := slices.Contains(on[turn.SessionID], server.Name)
		given := sandbox.McpServer{Name: server.Name, Transport: server.Transport}
		if server.Transport == store.TransportStdio {
			if isOn {
				given.Command, given.Args, given.Env = server.Command, server.Args, server.Env
				set.servers = append(set.servers, given)
			}
			continue
		}
		address, host, err := d.at(server)
		allowed := err == nil && d.Allows(host)
		if allowed {
			// The gateway reads the requests to every server that sandboxes may
			// reach, whether it is on or not, to put in the headers of those that
			// are.
			set.egress.Read = append(set.egress.Read, host)
		}
		if !isOn {
			continue
		}
		if !allowed {
			slog.WarnContext(ctx, "MCP server left out of a turn: the installation does not let sandboxes reach its host",
				"turn", turn.ID, "mcp_server", server.Name, "error", err)
			continue
		}
		given.URL = address
		for _, header := range server.Headers {
			given.Headers = append(given.Headers, sandbox.McpHeader{Name: header.Name, Value: gateway.Placeholder})
		}
		if server.Auth == store.AuthUserToken {
			given.Headers = append(given.Headers, sandbox.McpHeader{Name: "authorization", Value: gateway.Placeholder})
		}
		if len(given.Headers) > 0 {
			given.Headers = append(given.Headers, sandbox.McpHeader{Name: gateway.ServerHeader, Value: server.Name})
		}
		set.servers = append(set.servers, given)
	}
	return set, nil
}

// at returns the URL at which sandboxes reach the MCP server, and its host.
func (d *Driver) at(server store.McpServer) (string, sandbox.Host, error) {
	address, err := sandbox.Reached(server.URL, d.config.Localhost)
	if err != nil {
		return "", sandbox.Host{}, err
	}
	host, err := sandbox.HostOf(address)
	return address, host, err
}
