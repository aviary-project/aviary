package api

import (
	"cmp"
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// agents are the agents that are not deleted. Deleting one stops its turns, ends
// its sessions and deletes their sandboxes.
var agents = held[store.Agent, v1.Agent]{
	at: "agents", resource: "Agent", reads: memberRole, names: spaces.CheckHeldName,
	one: func(from holdings, ctx context.Context, space store.Space, name string) (store.Agent, error) {
		agent, err := from.AgentNamed(ctx, space.ID, name)
		if err == nil && agent.DeletedAt != nil {
			err = store.ErrNotFound
		}
		return agent, err
	},
	all: func(from holdings, ctx context.Context, space store.Space) ([]store.Agent, error) {
		return from.Agents(ctx, space.ID)
	},
	facts: func(agent store.Agent) (time.Time, bool) { return agent.UpdatedAt, agent.Declared },
	given: (*api).agentOf, check: spaces.Rules.CheckAgent,
	put: store.LockedSpace.PutAgent, drop: store.LockedSpace.DeleteAgent,
	shown: func(a *api, ctx context.Context, space store.Space, all []store.Agent) ([]v1.Agent, error) {
		ids := each(all, func(agent store.Agent) uuid.UUID { return agent.ID })
		open, err := a.store.OpenSessions(ctx, ids)
		return each(all, func(agent store.Agent) v1.Agent {
			return v1.Agent{
				Space: space.Name, Name: agent.Name, DisplayName: agent.DisplayName, Description: agent.Description,
				Harness: agent.Harness, Instructions: agent.Instructions, Provider: agent.Provider, Model: agent.Model,
				McpServers: agent.McpServers, A2UI: agent.A2UI, Examples: agent.Examples, Look: agent.Look,
				OpenSessions: open[agent.ID], Declared: agent.Declared && space.Declared,
				CreatedAt: agent.CreatedAt, UpdatedAt: agent.UpdatedAt,
			}
		}), err
	},
	listed: func(all []v1.Agent) any { return v1.Agents{Agents: all} },
	alone: func(a *api, ctx context.Context, agent store.Agent, shown *v1.Agent) error {
		usage, err := a.store.AgentUsage(ctx, agent.ID)
		shown.Usage = v1.Usage(usage)
		return err
	},
	dropped: func(a *api, ctx context.Context, agent store.Agent) { a.driver.EmptyAgent(ctx, agent.ID) },
}

// agentOf returns the agent that a request gives for the name in the space, to
// create, or to replace had, whose harness does not change.
func (a *api) agentOf(request v1.Agent, space store.Space, name string, had *store.Agent) (store.Agent, error) {
	read := store.Agent{
		Space: space.ID, Name: name, DisplayName: strings.TrimSpace(request.DisplayName), Description: request.Description,
		Harness: request.Harness, Instructions: request.Instructions, Provider: request.Provider, Model: request.Model,
		McpServers: request.McpServers, A2UI: request.A2UI, Examples: request.Examples, Look: request.Look,
	}
	err := sameNames(request.Space, request.Name, space, name)
	if had != nil {
		read.Harness = cmp.Or(read.Harness, had.Harness)
	}
	if err == nil {
		err = cannotHold(a.spaces.Rules.CheckHarness(had, read))
	}
	return read, err
}

// called returns what clients call the agent.
func called(agent store.Agent) string { return cmp.Or(agent.DisplayName, agent.Name) }

// agent returns the agent that the path names, if the caller has the role in its
// space. If there is none now, it returns the one of the name that was deleted
// last.
func (a *api) agent(r *http.Request, need role) (store.Agent, error) {
	space, err := a.spaceAs(r, need)
	if err != nil {
		return store.Agent{}, err
	}
	return a.store.AgentNamed(r.Context(), space.ID, r.PathValue("agent"))
}
