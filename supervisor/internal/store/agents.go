package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store/internal/db"
)

// Agent returns the agent, also if it is deleted.
func (s *Store) Agent(ctx context.Context, id uuid.UUID) (Agent, error) {
	return agentFrom(s.queries.GetAgent(ctx, id))
}

// AgentNamed returns the agent of the name in the space, or if there is none now,
// the one that was deleted last. It returns ErrNotFound if there never was one.
func (h holdings) AgentNamed(ctx context.Context, space uuid.UUID, name string) (Agent, error) {
	return agentFrom(h.queries.GetAgentNamed(ctx, db.GetAgentNamedParams{SpaceID: space, Name: name}))
}

// Agents returns the agents of the space that are not deleted, in the order of
// their names.
func (h holdings) Agents(ctx context.Context, space uuid.UUID) ([]Agent, error) {
	rows, err := h.queries.ListAgents(ctx, space)
	return each(rows, err, agentFrom)
}

// PutAgent creates the agent in its space, or replaces the one of its name, but
// not its harness.
func (l LockedSpace) PutAgent(ctx context.Context, agent Agent) (Agent, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Agent{}, err
	}
	return put(ctx, l, agent, l.agent, func() (Agent, error) {
		return agentFrom(l.queries.PutAgent(ctx, db.PutAgentParams{
			ID: id, SpaceID: agent.Space, Name: agent.Name, DisplayName: agent.DisplayName, Description: agent.Description,
			Harness: agent.Harness, Instructions: agent.Instructions, Provider: agent.Provider, Model: agent.Model,
			McpServers: agent.McpServers, A2UI: agent.A2UI, Look: agent.Look, Examples: agent.Examples, Declared: agent.Declared,
		}))
	})
}

// agent returns the agent of the name in the space, or ErrNotFound if there is
// none now.
func (l LockedSpace) agent(ctx context.Context, space uuid.UUID, name string) (Agent, error) {
	agent, err := l.AgentNamed(ctx, space, name)
	if err == nil && agent.DeletedAt != nil {
		err = ErrNotFound
	}
	return agent, err
}

// ReleaseAgent has the agent of the name in the space managed by hand, which a
// resource declared.
func (l LockedSpace) ReleaseAgent(ctx context.Context, space uuid.UUID, name string) error {
	_, err := put(ctx, l, Agent{Space: space, Name: name}, l.agent, func() (Agent, error) {
		return agentFrom(l.queries.ReleaseAgent(ctx, db.ReleaseAgentParams{SpaceID: space, Name: name}))
	})
	return err
}

// Shown returns the space's agent as responses show it, but for what they tell of
// its sessions.
func (a Agent) Shown(space Space) v1.Agent {
	return v1.Agent{
		Space: space.Name, Name: a.Name, DisplayName: a.DisplayName, Description: a.Description,
		Harness: a.Harness, Instructions: a.Instructions, Provider: a.Provider, Model: a.Model,
		McpServers: a.McpServers, A2UI: a.A2UI, Examples: a.Examples, Look: a.Look,
		Declared: a.Declared && space.Declared, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
}

// AgentName names an agent as clients do.
type AgentName struct {
	Space, Name string
}

// AgentNames returns the names of the agents, by their IDs, also of deleted ones.
// It reads each only once, since they never change.
func (s *Store) AgentNames(ctx context.Context, ids ...uuid.UUID) (map[uuid.UUID]AgentName, error) {
	names := make(map[uuid.UUID]AgentName, len(ids))
	var unknown []uuid.UUID
	for _, id := range ids {
		if name, known := s.names.Load(id); known {
			names[id] = name.(AgentName)
		} else {
			unknown = append(unknown, id)
		}
	}
	if len(unknown) == 0 {
		return names, nil
	}
	rows, err := s.queries.AgentNames(ctx, unknown)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		names[row.ID] = AgentName{Space: row.Space, Name: row.Name}
		s.names.Store(row.ID, names[row.ID])
	}
	return names, nil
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

// DeleteAgent deletes the agent of the name in the space: from now on it is not
// listed, takes no session and no message, and leaves its name to another.
// EmptyAgent then ends its sessions.
func (l LockedSpace) DeleteAgent(ctx context.Context, space uuid.UUID, name string) error {
	had, err := agentFrom(l.queries.DeleteAgent(ctx, db.DeleteAgentParams{SpaceID: space, Name: name}))
	return deleted(ctx, l, had, err)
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
// sandboxes. Once none is left, the agent is no longer among DeletedAgents.
// EmptyAgent leaves an agent that is not deleted alone.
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

func agentFrom(row db.Agent, err error) (Agent, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	return Agent{
		ID: row.ID, Space: row.SpaceID, Name: row.Name, DisplayName: row.DisplayName, Description: row.Description,
		Harness: row.Harness, Instructions: row.Instructions, Provider: row.Provider, Model: row.Model,
		McpServers: some(row.McpServers), A2UI: row.A2UI, Look: row.Look, Examples: some(row.Examples), Declared: row.Declared,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, DeletedAt: row.DeletedAt,
	}, err
}

// some returns the items, or nil if there are none.
func some[T any](items []T) []T {
	if len(items) == 0 {
		return nil
	}
	return items
}
