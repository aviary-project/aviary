package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"aviary/supervisor/internal/store/internal/db"
)

// McpServer returns the MCP server of the name in the space. It returns
// ErrNotFound if there is none.
func (h holdings) McpServer(ctx context.Context, space uuid.UUID, name string) (McpServer, error) {
	return mcpServerFrom(h.queries.GetMcpServer(ctx, db.GetMcpServerParams{SpaceID: space, Name: name}))
}

// McpServers returns the MCP servers of the space, in the order of their names.
func (h holdings) McpServers(ctx context.Context, space uuid.UUID) ([]McpServer, error) {
	rows, err := h.queries.ListMcpServers(ctx, space)
	return each(rows, err, mcpServerFrom)
}

// PutMcpServer creates the MCP server in its space, or replaces the one of its
// name.
func (l LockedSpace) PutMcpServer(ctx context.Context, server McpServer) (McpServer, error) {
	put := db.PutMcpServerParams{
		SpaceID: server.Space, Name: server.Name, Transport: server.Transport, Auth: authOr(server.Auth), Declared: server.Declared,
	}
	var err error
	if server.Transport == TransportStdio {
		put.Command = &server.Command
		if len(server.Args) > 0 {
			if put.Args, err = json.Marshal(server.Args); err != nil {
				return McpServer{}, err
			}
		}
		if len(server.Env) > 0 {
			put.Env, err = json.Marshal(server.Env)
		}
	} else {
		put.Url = &server.URL
		put.Headers, err = headersIn(server.Headers)
	}
	if err != nil {
		return McpServer{}, err
	}
	return mcpServerFrom(l.queries.PutMcpServer(ctx, put))
}

// DeleteMcpServer deletes the MCP server of the name in the space. The agents and
// the sessions that name it do without it then.
func (l LockedSpace) DeleteMcpServer(ctx context.Context, space uuid.UUID, name string) error {
	return l.queries.DeleteMcpServer(ctx, db.DeleteMcpServerParams{SpaceID: space, Name: name})
}

func mcpServerFrom(row db.McpServer, err error) (McpServer, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return McpServer{}, ErrNotFound
	}
	if err != nil {
		return McpServer{}, err
	}
	server := McpServer{
		Space: row.SpaceID, Name: row.Name, Transport: row.Transport, Auth: row.Auth, Declared: row.Declared,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
	if row.Url != nil {
		server.URL = *row.Url
	}
	if row.Command != nil {
		server.Command = *row.Command
	}
	if server.Headers, err = headersFrom(row.Headers); err != nil {
		return McpServer{}, err
	}
	if row.Args != nil {
		if err := json.Unmarshal(row.Args, &server.Args); err != nil {
			return McpServer{}, err
		}
	}
	if row.Env != nil {
		if err := json.Unmarshal(row.Env, &server.Env); err != nil {
			return McpServer{}, err
		}
	}
	return server, nil
}
