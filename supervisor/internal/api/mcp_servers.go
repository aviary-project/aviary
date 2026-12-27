package api

import (
	"context"
	"time"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/credentials"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

var mcpServers = held[store.McpServer, v1.McpServer]{
	at: "mcp-servers", resource: "MCPServer", reads: memberRole, names: spaces.CheckServerName,
	one: func(from holdings, ctx context.Context, space store.Space, name string) (store.McpServer, error) {
		return from.McpServer(ctx, space.ID, name)
	},
	all: func(from holdings, ctx context.Context, space store.Space) ([]store.McpServer, error) {
		return from.McpServers(ctx, space.ID)
	},
	facts: func(server store.McpServer) (time.Time, bool) { return server.UpdatedAt, server.Declared },
	given: (*api).serverOf, check: spaces.Rules.CheckMcpServer,
	opens: func(values *credentials.Opener, ctx context.Context, space store.Space, server store.McpServer) error {
		_, err := values.McpServer(ctx, space, server)
		return err
	},
	put: store.LockedSpace.PutMcpServer, drop: store.LockedSpace.DeleteMcpServer,
	shown: func(_ *api, _ context.Context, space store.Space, all []store.McpServer) ([]v1.McpServer, error) {
		return each(all, func(server store.McpServer) v1.McpServer {
			return v1.McpServer{
				Space: space.Name, Name: server.Name, Transport: server.Transport, URL: server.URL,
				Headers: headersShown(server.Headers), Auth: authShown(server.Auth), Command: server.Command, Args: server.Args,
				Env: server.Env, Declared: server.Declared && space.Declared, CreatedAt: server.CreatedAt, UpdatedAt: server.UpdatedAt,
			}
		}), nil
	},
	listed: func(all []v1.McpServer) any { return v1.McpServers{McpServers: all} },
}

// serverOf returns the MCP server that a request gives for the name in the space,
// to create, or to replace had. The server keeps its stored secrets only while its
// URL stays the same, as a provider does.
func (a *api) serverOf(request v1.McpServer, space store.Space, name string, had *store.McpServer) (store.McpServer, error) {
	read := store.McpServer{
		Space: space.ID, Name: name, Transport: request.Transport, URL: request.URL,
		Command: request.Command, Args: request.Args, Env: request.Env,
	}
	if err := sameNames(request.Space, request.Name, space, name); err != nil {
		return read, err
	}
	if had == nil {
		had = &store.McpServer{}
	}
	var err error
	if read.Auth, err = authOf(request.Auth); err != nil {
		return read, err
	}
	read.Headers, err = a.headersOf(request.Headers, had.Headers, had.URL == request.URL, read.HeaderPlace)
	return read, err
}
