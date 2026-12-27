package api

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// The most that an agent has of what clients show of it: the characters of its
// display name, examples, the characters of one, and the bytes of its look.
const (
	maxDisplayName = 100
	maxExamples    = 6
	maxExample     = 500
	maxLook        = 64
)

// agents are the agents that are not deleted. Deleting one stops its turns, ends
// its sessions and deletes their sandboxes.
var agents = held[store.Agent, v1.Agent]{
	at: "agents", reads: memberRole, names: spaces.CheckHeldName,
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
	facts: func(agent store.Agent) (time.Time, bool) { return agent.UpdatedAt, false },
	given: (*api).agentOf,
	put:   store.LockedSpace.PutAgent, drop: store.LockedSpace.DeleteAgent,
	shown: func(a *api, ctx context.Context, space store.Space, all []store.Agent) ([]v1.Agent, error) {
		ids := each(all, func(agent store.Agent) uuid.UUID { return agent.ID })
		open, err := a.store.OpenSessions(ctx, ids)
		return each(all, func(agent store.Agent) v1.Agent {
			return v1.Agent{
				Space: space.Name, Name: agent.Name, DisplayName: agent.DisplayName, Description: agent.Description,
				Harness: agent.Harness, Instructions: agent.Instructions, Provider: agent.Provider, Model: agent.Model,
				McpServers: agent.McpServers, A2UI: agent.A2UI, Examples: agent.Examples, Look: agent.Look,
				OpenSessions: open[agent.ID], CreatedAt: agent.CreatedAt, UpdatedAt: agent.UpdatedAt,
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

// agentOf validates an agent that a request gives for the name in the space, to
// create, or to replace had, whose harness does not change. That the space has
// the provider and the MCP servers that it names shows as a turn begins.
func (a *api) agentOf(_ context.Context, request v1.Agent, space store.Space, name string, had *store.Agent) (store.Agent, error) {
	read := store.Agent{
		Space: space.ID, Name: name, DisplayName: strings.TrimSpace(request.DisplayName), Description: request.Description,
		Harness: request.Harness, Instructions: request.Instructions, Provider: request.Provider, Model: request.Model,
		McpServers: request.McpServers, A2UI: request.A2UI, Examples: request.Examples, Look: request.Look,
	}
	if err := sameNames(request.Space, request.Name, space, name); err != nil {
		return read, err
	}
	switch {
	case had != nil && request.Harness != "" && request.Harness != had.Harness:
		return read, invalid("harness cannot change: create another agent")
	case had != nil:
		read.Harness = had.Harness
	case len(a.driver.Harnesses()) == 0:
		return read, invalid("the installation has no harness for agents: its chart values name none")
	case !a.driver.HasHarness(request.Harness):
		return read, invalid(fmt.Sprintf("harness must be one of %s", strings.Join(a.driver.Harnesses(), ", ")))
	}
	switch {
	case utf8.RuneCountInString(read.DisplayName) > maxDisplayName:
		return read, invalid(fmt.Sprintf("display_name must have at most %d characters", maxDisplayName))
	case spaces.CheckHeldName(request.Provider) != nil:
		return read, invalid("provider must be the name of a model provider")
	case strings.TrimSpace(request.Model) == "":
		return read, invalid("model is required")
	case len(request.Look) > maxLook:
		return read, invalid(fmt.Sprintf("look must have at most %d bytes", maxLook))
	case len(request.Examples) > maxExamples:
		return read, invalid(fmt.Sprintf("an agent has at most %d examples", maxExamples))
	}
	for i, example := range request.Examples {
		if strings.TrimSpace(example) == "" || utf8.RuneCountInString(example) > maxExample {
			return read, invalid(fmt.Sprintf("examples[%d] must be a text of at most %d characters", i, maxExample))
		}
	}
	for i, server := range request.McpServers {
		if spaces.CheckServerName(server) != nil {
			return read, invalid(fmt.Sprintf("mcp_servers[%d] must be the name of an MCP server", i))
		}
		if slices.Contains(request.McpServers[:i], server) {
			return read, invalid("mcp_servers must not name a server twice")
		}
	}
	return read, nil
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
