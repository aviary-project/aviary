package api

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// maxServerHeaders limits the headers of an MCP server.
const maxServerHeaders = 20

// envName matches the names of environment variables.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var mcpServers = held[store.McpServer, v1.McpServer]{
	at: "mcp-servers", reads: memberRole, names: spaces.CheckServerName,
	one: func(from holdings, ctx context.Context, space store.Space, name string) (store.McpServer, error) {
		return from.McpServer(ctx, space.ID, name)
	},
	all: func(from holdings, ctx context.Context, space store.Space) ([]store.McpServer, error) {
		return from.McpServers(ctx, space.ID)
	},
	facts: func(server store.McpServer) (time.Time, bool) { return server.UpdatedAt, false },
	given: (*api).serverOf,
	put:   store.LockedSpace.PutMcpServer, drop: store.LockedSpace.DeleteMcpServer,
	shown: func(_ *api, _ context.Context, space store.Space, all []store.McpServer) ([]v1.McpServer, error) {
		return each(all, func(server store.McpServer) v1.McpServer {
			return v1.McpServer{
				Space: space.Name, Name: server.Name, Transport: server.Transport, URL: server.URL,
				Headers: headersShown(server.Headers), Auth: authShown(server.Auth), Command: server.Command, Args: server.Args,
				Env: server.Env, CreatedAt: server.CreatedAt, UpdatedAt: server.UpdatedAt,
			}
		}), nil
	},
	listed: func(all []v1.McpServer) any { return v1.McpServers{McpServers: all} },
}

// serverOf validates an MCP server that a request gives for the name in the
// space, to create, or to replace had. The server keeps its stored secrets only
// while its URL stays the same, as a provider does.
func (a *api) serverOf(ctx context.Context, request v1.McpServer, space store.Space, name string, had *store.McpServer) (store.McpServer, error) {
	read := store.McpServer{Space: space.ID, Name: name, Transport: request.Transport}
	if err := sameNames(request.Space, request.Name, space, name); err != nil {
		return read, err
	}
	if had == nil {
		had = &store.McpServer{}
	}
	switch request.Transport {
	case v1.TransportHTTP:
		if request.Command != "" || len(request.Args) > 0 || len(request.Env) > 0 {
			return read, invalid("command, args and env are for a server over stdio")
		}
		if err := a.endpoint(request.URL, "set credentials in headers"); err != nil {
			return read, err
		}
		keeps := had.Transport == store.TransportHTTP && had.URL == request.URL
		var err error
		if read.Headers, err = a.headersOf(ctx, request.Headers, maxServerHeaders, true, had.Headers, keeps, read.HeaderPlace, space); err != nil {
			return read, err
		}
		read.URL = request.URL
		switch request.Auth {
		case "":
			read.Auth = store.AuthFixed
		case v1.AuthUserToken:
			if slices.ContainsFunc(read.Headers, func(header store.Header) bool { return header.Name == "authorization" }) {
				return read, invalid("headers must not have authorization: the requests carry the user's token")
			}
			if err := a.userTokens(request.URL); err != nil {
				return read, err
			}
			read.Auth = store.AuthUserToken
		default:
			return read, invalid("auth must be user_token, or left out")
		}
	case v1.TransportStdio:
		if request.URL != "" || len(request.Headers) > 0 || request.Auth != "" {
			return read, invalid("url, headers and auth are for a server over http")
		}
		read.Auth = store.AuthFixed
		if err := command(request.Command, request.Env); err != nil {
			return read, err
		}
		read.Command, read.Args, read.Env = request.Command, request.Args, request.Env
	default:
		return read, invalid("transport must be http or stdio")
	}
	return read, nil
}

// command validates the command of a server over stdio, which the harness
// runs in the sandbox.
func command(name string, env map[string]string) error {
	if strings.TrimSpace(name) == "" {
		return invalid("command is required")
	}
	for variable := range env {
		if !envName.MatchString(variable) {
			return invalid("env must name variables with letters, digits and underscores, not beginning with a digit: " + variable)
		}
	}
	return nil
}
