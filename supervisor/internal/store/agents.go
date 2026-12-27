package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"aviary/supervisor/internal/store/internal/db"
)

// agentServer is the foreign key of an agent's MCP server, as the schema
// names it.
const agentServer = "agent_mcp_servers_mcp_server_id_fkey"

// CreateAgent creates the agent. It returns ErrNoProvider if the provider of
// its model does not exist, and ErrNoMcpServer if one of its MCP servers
// does not.
func (s *Store) CreateAgent(ctx context.Context, agent Agent) (Agent, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Agent{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Agent{}, err
	}
	defer tx.Rollback(ctx)
	queries := s.queries.WithTx(tx)
	row, err := queries.CreateAgent(ctx, db.CreateAgentParams{
		ID: id, SpaceID: spaceOr(agent.Space), Name: agent.Name, Description: agent.Description, Harness: agent.Harness,
		Instructions: agent.Instructions, ProviderID: agent.Provider, Model: agent.Model, A2UI: agent.A2UI,
		Look: agent.Look, Examples: agent.Examples,
	})
	if err != nil {
		return Agent{}, missing(err)
	}
	created, err := setServers(ctx, queries, agentFrom(row), agent.McpServers)
	if err != nil {
		return Agent{}, err
	}
	return created, tx.Commit(ctx)
}

// Agent returns the agent, also if it is deleted.
func (s *Store) Agent(ctx context.Context, id uuid.UUID) (Agent, error) {
	row, err := s.queries.GetAgent(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	if err != nil {
		return Agent{}, err
	}
	servers, err := agentServers(ctx, s.queries, id)
	if err != nil {
		return Agent{}, err
	}
	return withServers(agentFrom(row), servers[id]), nil
}

// Agents returns the agents that are not deleted, in creation order.
func (s *Store) Agents(ctx context.Context, space uuid.UUID) ([]Agent, error) {
	rows, err := s.queries.ListAgents(ctx, optionalID(space))
	if err != nil {
		return nil, err
	}
	agents := make([]Agent, len(rows))
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		agents[i], ids[i] = agentFrom(row), row.ID
	}
	servers, err := agentServers(ctx, s.queries, ids...)
	if err != nil {
		return nil, err
	}
	for i := range agents {
		agents[i] = withServers(agents[i], servers[agents[i].ID])
	}
	return agents, nil
}

// OpenSessions returns the number of the sessions of each of the agents that
// have not ended, keyed by agent ID. An agent without such sessions is not
// in the map.
func (s *Store) OpenSessions(ctx context.Context, agentIDs []uuid.UUID) (map[uuid.UUID]int, error) {
	rows, err := s.queries.CountOpenSessions(ctx, agentIDs)
	if err != nil {
		return nil, err
	}
	open := make(map[uuid.UUID]int, len(rows))
	for _, row := range rows {
		open[row.AgentID] = int(row.Sessions)
	}
	return open, nil
}

// AgentUsage returns the sum of the token usage of the agent's sessions.
func (s *Store) AgentUsage(ctx context.Context, agentID uuid.UUID) (Usage, error) {
	row, err := s.queries.GetAgentUsage(ctx, agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Usage{}, nil
	}
	return Usage{
		TotalTokens: row.TotalTokens, InputTokens: row.InputTokens, OutputTokens: row.OutputTokens,
		ThoughtTokens: row.ThoughtTokens, CachedReadTokens: row.CachedReadTokens, CachedWriteTokens: row.CachedWriteTokens,
	}, err
}

// ReplaceAgent replaces the agent with the same ID, but not its harness. If
// agent.UpdatedAt is not zero, it replaces the agent only if it was last
// updated then. It returns ErrNotFound if there is no such agent,
// ErrAgentDeleted if it is deleted, ErrChanged if it was updated at another
// time, ErrNoProvider if the provider of its model does not exist, and
// ErrNoMcpServer if one of its MCP servers does not.
func (s *Store) ReplaceAgent(ctx context.Context, agent Agent) (Agent, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Agent{}, err
	}
	defer tx.Rollback(ctx)
	queries := s.queries.WithTx(tx)
	row, err := queries.ReplaceAgent(ctx, db.ReplaceAgentParams{
		ID: agent.ID, Name: agent.Name, Description: agent.Description, Instructions: agent.Instructions,
		ProviderID: agent.Provider, Model: agent.Model, A2UI: agent.A2UI, Look: agent.Look, Examples: agent.Examples,
		IfUpdatedAt: optionalTime(agent.UpdatedAt),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Rollback(ctx); err != nil {
			return Agent{}, err
		}
		had, err := s.Agent(ctx, agent.ID)
		switch {
		case err != nil:
			return Agent{}, err
		case had.DeletedAt != nil:
			return Agent{}, ErrAgentDeleted
		}
		return Agent{}, ErrChanged
	}
	if err != nil {
		return Agent{}, missing(err)
	}
	replaced, err := setServers(ctx, queries, agentFrom(row), agent.McpServers)
	if err != nil {
		return Agent{}, err
	}
	return replaced, tx.Commit(ctx)
}

// DeleteAgent deletes the agent: from now on it is not listed, and takes no
// session and no message. EmptyAgent then ends its sessions. An agent that is
// already deleted is returned unchanged. DeleteAgent returns ErrNotFound if
// there is no such agent.
func (s *Store) DeleteAgent(ctx context.Context, id uuid.UUID) (Agent, error) {
	if err := s.queries.DeleteAgent(ctx, id); err != nil {
		return Agent{}, err
	}
	return s.Agent(ctx, id)
}

// DeletedAgents returns the deleted agents that may have sessions that have
// not ended.
func (s *Store) DeletedAgents(ctx context.Context) ([]uuid.UUID, error) {
	return s.queries.DeletedAgents(ctx)
}

// UnfinishedTurnsOfAgent returns the unfinished turns in the agent's sessions
// that nobody has asked to stop.
func (s *Store) UnfinishedTurnsOfAgent(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	return s.queries.UnfinishedTurnsOfAgent(ctx, id)
}

// EmptyAgent ends the sessions of the deleted agent that have no unfinished
// turn, with the reason EndAgentDeleted, and returns them with their
// sandboxes. Once none is left, the agent lets go of its provider and is no
// longer among DeletedAgents. EmptyAgent leaves an agent that is not deleted
// alone.
func (s *Store) EmptyAgent(ctx context.Context, id uuid.UUID) ([]Session, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	queries := s.queries.WithTx(tx)
	// Lock the agent, then its sessions, before looking at their turns: a
	// session or a message on its way is there by then, or finds the agent
	// deleted.
	row, err := queries.LockAgent(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (row.DeletedAt == nil || row.EmptiedAt != nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := queries.LockAgentSessions(ctx, id); err != nil {
		return nil, err
	}
	rows, err := queries.EndAgentSessions(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := queries.EmptyAgent(ctx, id); err != nil {
		return nil, err
	}
	ended := make([]Session, len(rows))
	for i, row := range rows {
		ended[i] = sessionFrom(row)
	}
	return ended, tx.Commit(ctx)
}

// missing returns ErrNoProvider or ErrNoMcpServer for the error of a
// statement that names a provider or an MCP server that does not exist, and
// any other error as it is.
func missing(err error) error {
	switch {
	case violates(err, agentsProvider):
		return ErrNoProvider
	case violates(err, agentServer):
		return ErrNoMcpServer
	}
	return err
}

// setServers makes servers the agent's MCP servers, and returns the agent
// with them in the order of the servers.
func setServers(ctx context.Context, queries *db.Queries, agent Agent, servers []uuid.UUID) (Agent, error) {
	if err := queries.ClearAgentMcpServers(ctx, agent.ID); err != nil {
		return Agent{}, err
	}
	for _, server := range servers {
		err := queries.AddAgentMcpServer(ctx, db.AddAgentMcpServerParams{AgentID: agent.ID, McpServerID: server})
		if err != nil {
			return Agent{}, missing(err)
		}
	}
	kept, err := agentServers(ctx, queries, agent.ID)
	return withServers(agent, kept[agent.ID]), err
}

// agentServers returns the MCP servers of the agents, keyed by agent ID, in
// the order of the servers.
func agentServers(ctx context.Context, queries *db.Queries, agentIDs ...uuid.UUID) (map[uuid.UUID][]McpServerName, error) {
	rows, err := queries.ListAgentMcpServers(ctx, agentIDs)
	if err != nil {
		return nil, err
	}
	servers := map[uuid.UUID][]McpServerName{}
	for _, row := range rows {
		servers[row.AgentID] = append(servers[row.AgentID], McpServerName{ID: row.McpServerID, Name: row.Name})
	}
	return servers, nil
}

// withServers returns the agent with the MCP servers.
func withServers(agent Agent, servers []McpServerName) Agent {
	agent.McpServers, agent.McpServerNames = nil, nil
	for _, server := range servers {
		agent.McpServers = append(agent.McpServers, server.ID)
		agent.McpServerNames = append(agent.McpServerNames, server.Name)
	}
	return agent
}

func agentFrom(row db.Agent) Agent {
	agent := Agent{
		ID: row.ID, Space: row.SpaceID, Name: row.Name, Description: row.Description, Harness: row.Harness,
		Instructions: row.Instructions, Model: row.Model, A2UI: row.A2UI, Look: row.Look, Examples: row.Examples,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, DeletedAt: row.DeletedAt,
	}
	if row.ProviderID != nil {
		agent.Provider = *row.ProviderID
	}
	return agent
}
