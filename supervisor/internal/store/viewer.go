package store

import (
	"slices"

	"github.com/google/uuid"
)

// Viewer is who looks at the sessions of a space. What is told of sessions, and of what
// was said in them, is told only of those that the viewer sees. The zero Viewer sees
// none.
type Viewer struct {
	// Owner is whose sessions the viewer sees, and Everyone is set if it sees those of
	// everyone.
	Owner    uuid.UUID
	Everyone bool
	// Agents, if not nil, are the only agents of whose sessions the viewer sees any, as
	// Access has them.
	Agents []uuid.UUID
	// Agent, if not nil, is the session whose agent looks. Of the sessions it sees only
	// those of its conversation: with the same root, or opened by itself, also after the
	// record of the root is deleted.
	Agent *Session
}

// Sees reports whether the viewer sees the session. TaskWindow decides the same in the
// database.
func (v Viewer) Sees(session Session) bool {
	if v.Agent != nil && session.RootID() != v.Agent.RootID() && session.Parent != v.Agent.ID {
		return false
	}
	return (v.Everyone || session.Owner == v.Owner) && v.SeesAgent(session.AgentID)
}

// SeesAgent reports whether the viewer can see any sessions of the agent.
func (v Viewer) SeesAgent(agent uuid.UUID) bool { return Access{Agents: v.Agents}.Uses(agent) }

// among returns those of the agents of whose sessions the viewer can see any.
func (v Viewer) among(agents []uuid.UUID) []uuid.UUID {
	if v.Agents == nil {
		return agents
	}
	return slices.DeleteFunc(slices.Clone(agents), func(agent uuid.UUID) bool { return !v.SeesAgent(agent) })
}

// whose returns the owner of the sessions that a list has, only the viewer's own if
// mine, or nil if it has those of everyone.
func (v Viewer) whose(mine bool) *uuid.UUID {
	if v.Everyone && !mine {
		return nil
	}
	return &v.Owner
}
