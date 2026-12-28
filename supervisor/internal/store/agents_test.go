package store_test

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// An agent names its model provider and its MCP servers, whether its space has
// them or not. Its own name is one agent's in the space.
func TestAgents(t *testing.T) {
	t.Parallel()
	st := open(t)
	made := storetest.Put(t, st.Store, store.LockedSpace.PutAgent, store.Agent{
		Space: st.space, Name: "reviewer", DisplayName: "The reviewer", Description: "Reviews changes", Harness: "codex",
		Instructions: "Be brief.", Provider: "models", Model: "a-model", McpServers: []string{"two", "one"}, A2UI: true,
		Look: "wren", Examples: []string{"Review this", "Say hello"},
	})
	want := made
	if made.ID == uuid.Nil || made.CreatedAt.IsZero() || !made.UpdatedAt.Equal(made.CreatedAt) || made.DeletedAt != nil ||
		made.DisplayName != "The reviewer" || made.Description != "Reviews changes" || made.Instructions != "Be brief." ||
		made.Harness != "codex" || made.Provider != "models" || made.Model != "a-model" || !made.A2UI || made.Look != "wren" ||
		!slices.Equal(made.McpServers, []string{"two", "one"}) || !slices.Equal(made.Examples, []string{"Review this", "Say hello"}) {
		t.Errorf("made = %+v", made)
	}
	if kept, err := st.AgentNamed(ctx, st.space, "reviewer"); err != nil || !reflect.DeepEqual(kept, want) {
		t.Errorf("AgentNamed = %+v, %v, want %+v", kept, err, want)
	}
	if kept, err := st.Agent(ctx, made.ID); err != nil || !reflect.DeepEqual(kept, want) {
		t.Errorf("Agent = %+v, %v, want %+v", kept, err, want)
	}

	// The same name in another space is another agent's.
	other := storetest.Space(t, st.Store, "other")
	twin := storetest.Put(t, st.Store, store.LockedSpace.PutAgent, store.Agent{Space: other.ID, Name: "reviewer", Harness: "opencode", Provider: "models", Model: "a-model"})
	first := storetest.Put(t, st.Store, store.LockedSpace.PutAgent, store.Agent{Space: st.space, Name: "auditor", Harness: "opencode", Provider: "models", Model: "a-model"})
	if listed, err := st.Agents(ctx, st.space); err != nil || len(listed) != 2 || listed[0].ID != first.ID || listed[1].ID != made.ID ||
		listed[0].McpServers != nil || listed[0].Examples != nil || !reflect.DeepEqual(listed[1], want) {
		t.Errorf("Agents = %+v, %v, want the two of the space by name", listed, err)
	}
	for range 2 {
		names, err := st.AgentNames(ctx, made.ID, twin.ID)
		if err != nil || !maps.Equal(names, map[uuid.UUID]store.AgentName{
			made.ID: {Space: "default", Name: "reviewer"}, twin.ID: {Space: "other", Name: "reviewer"},
		}) {
			t.Errorf("AgentNames = %v, %v", names, err)
		}
	}
	if _, err := st.Agent(ctx, uuid.New()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Agent of none: %v, want ErrNotFound", err)
	}
	if _, err := st.AgentNamed(ctx, other.ID, "auditor"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("AgentNamed of a name that none has had: %v, want ErrNotFound", err)
	}
}

// Another agent put under the name replaces the one that has it, but for its
// harness. A deleted agent leaves its name to another, which is a new agent.
func TestPutAgent(t *testing.T) {
	t.Parallel()
	st := open(t)
	put := func(agent store.Agent) store.Agent {
		t.Helper()
		agent.Space, agent.Name = st.space, "reviewer"
		return storetest.Put(t, st.Store, store.LockedSpace.PutAgent, agent)
	}
	agent := put(store.Agent{Description: "old", Harness: "codex", Provider: "models", Model: "a-model", Examples: []string{"Say hello"}})
	replaced := put(store.Agent{DisplayName: "New", Harness: "opencode", Provider: "others", Model: "another-model", McpServers: []string{"one"}, Look: "robin"})
	if replaced.ID != agent.ID || replaced.Harness != "codex" || replaced.DisplayName != "New" || replaced.Description != "" ||
		replaced.Provider != "others" || replaced.Model != "another-model" || !slices.Equal(replaced.McpServers, []string{"one"}) ||
		replaced.Look != "robin" || replaced.Examples != nil || !replaced.CreatedAt.Equal(agent.CreatedAt) || !replaced.UpdatedAt.After(agent.UpdatedAt) {
		t.Errorf("replaced = %+v, want all but the harness, the ID and the creation time new", replaced)
	}
	var last store.Agent
	for range 2 {
		last = put(store.Agent{Harness: "opencode", Provider: "models", Model: "a-model"})
		storetest.Drop(t, st.Store, store.LockedSpace.DeleteAgent, st.space, "reviewer")
	}
	if last.ID == agent.ID || last.Harness != "opencode" {
		t.Errorf("the agent put after the deletion = %+v, want a new one", last)
	}
	if kept, err := st.AgentNamed(ctx, st.space, "reviewer"); err != nil || kept.ID != last.ID || kept.DeletedAt == nil {
		t.Errorf("AgentNamed once all are deleted = %+v, %v, want the one deleted last", kept, err)
	}
	next := put(store.Agent{Harness: "codex", Provider: "models", Model: "a-model"})
	if kept, err := st.AgentNamed(ctx, st.space, "reviewer"); err != nil || kept.ID != next.ID || kept.DeletedAt != nil {
		t.Errorf("AgentNamed = %+v, %v, want the one that is not deleted", kept, err)
	}
}

func TestOpenSessions(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent, idle := st.agentOf("codex"), st.agentOf("codex")
	var sessions []uuid.UUID
	for range 3 {
		session, turn, _, err := st.CreateSession(ctx, agent.ID, uuid.New(), nil, 0, nil, store.Person{}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.CancelTurn(ctx, turn.ID, store.Person{}, ""); err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, session.ID)
	}
	if _, err := st.EndSession(ctx, sessions[0], ""); err != nil {
		t.Fatal(err)
	}
	if open, err := st.OpenSessions(ctx, []uuid.UUID{agent.ID, idle.ID}); err != nil || !maps.Equal(open, map[uuid.UUID]int{agent.ID: 2}) {
		t.Errorf("OpenSessions = %v, %v, want 2 of the agent, and none of the other", open, err)
	}
}

// A deleted agent takes no session and no message from then on.
func TestDeleteAgent(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent := st.agentOf("opencode")
	busy, turn, _, err := st.CreateSession(ctx, agent.ID, uuid.New(), nil, 0, nil, store.Person{}, "")
	if err != nil {
		t.Fatal(err)
	}
	idle := st.sessionOf(agent.ID)
	st.sandbox(idle, "one", store.SandboxAsleep)
	already, err := st.EndSession(ctx, st.sessionOf(agent.ID), "")
	if err != nil {
		t.Fatal(err)
	}
	empty := func(want ...uuid.UUID) []store.Session {
		t.Helper()
		ended, err := st.EmptyAgent(ctx, agent.ID)
		var ids []uuid.UUID
		for _, session := range ended {
			ids = append(ids, session.ID)
			if session.EndReason != store.EndAgentDeleted || session.EndedAt == nil {
				t.Errorf("ended = %+v, want it ended with its agent", session)
			}
		}
		if err != nil || !slices.Equal(ids, want) {
			t.Fatalf("EmptyAgent ended %v, %v, want %v", ids, err, want)
		}
		return ended
	}
	left := func(want ...uuid.UUID) {
		t.Helper()
		if ids, err := st.DeletedAgents(ctx); err != nil || !slices.Equal(ids, want) {
			t.Errorf("DeletedAgents = %v, %v, want %v", ids, err, want)
		}
	}
	// Nothing ends with an agent that is not deleted.
	empty()
	left()

	storetest.Drop(t, st.Store, store.LockedSpace.DeleteAgent, st.space, agent.Name)
	deleted, err := st.Agent(ctx, agent.ID)
	if err != nil || deleted.DeletedAt == nil {
		t.Fatalf("the deleted agent = %+v, %v, want a deletion time", deleted, err)
	}
	left(agent.ID)
	if listed, err := st.Agents(ctx, st.space); err != nil || len(listed) != 0 {
		t.Errorf("Agents = %+v, %v, want none", listed, err)
	}
	if _, _, _, err := st.CreateSession(ctx, agent.ID, uuid.New(), nil, 0, nil, store.Person{}, ""); !errors.Is(err, store.ErrAgentDeleted) {
		t.Errorf("CreateSession of a deleted agent: %v, want ErrAgentDeleted", err)
	}
	for session, want := range map[uuid.UUID]error{busy.ID: store.ErrAgentDeleted, idle: store.ErrAgentDeleted, already.ID: store.ErrSessionEnded} {
		if _, _, err := st.CreateTurn(ctx, uuid.New(), session, nil, store.Person{}, "", 0); !errors.Is(err, want) {
			t.Errorf("CreateTurn with a deleted agent: %v, want %v", err, want)
		}
	}
	if turns, err := st.UnfinishedTurnsOfAgent(ctx, agent.ID); err != nil || !slices.Equal(turns, []uuid.UUID{turn.ID}) {
		t.Errorf("UnfinishedTurnsOfAgent = %v, %v, want the one that is queued", turns, err)
	}

	// The session with an unfinished turn waits for it.
	if ended := empty(idle); ended[0].Sandbox != "one" {
		t.Errorf("ended = %+v, want its sandbox", ended)
	}
	left(agent.ID)
	if _, _, err := st.CancelTurn(ctx, turn.ID, store.Person{}, ""); err != nil {
		t.Fatal(err)
	}
	empty(busy.ID)
	left()
	if kept, err := st.Session(ctx, already.ID); err != nil || kept.EndReason != "" {
		t.Errorf("the session that a caller ended = %+v, %v, want no end reason", kept, err)
	}

	storetest.Drop(t, st.Store, store.LockedSpace.DeleteAgent, st.space, agent.Name)
	if again, err := st.Agent(ctx, agent.ID); err != nil || !again.DeletedAt.Equal(*deleted.DeletedAt) {
		t.Errorf("the agent once its name is deleted again = %+v, %v, want it unchanged", again, err)
	}
	empty()
}

// While an agent is deleted, each message to it is either refused, or its
// turn is among those to stop and its session waits for it.
func TestConcurrentDeleteAgent(t *testing.T) {
	t.Parallel()
	st := open(t)
	for range 10 {
		agent := st.agentOf("opencode")
		open := st.sessionOf(agent.ID)
		supervisors := st.supervisors(3)
		var accepted atomic.Int32
		atOnce(3, func(i int) {
			var err error
			switch i {
			case 0:
				if err = supervisors[i].LockSpace(ctx, "default", func(ctx context.Context, locked store.LockedSpace) error {
					return locked.DeleteAgent(ctx, st.space, agent.Name)
				}); err == nil {
					_, err = supervisors[i].EmptyAgent(ctx, agent.ID)
				}
			case 1:
				_, _, _, err = supervisors[i].CreateSession(ctx, agent.ID, uuid.New(), nil, 0, nil, store.Person{}, "")
			case 2:
				_, _, err = supervisors[i].CreateTurn(ctx, uuid.New(), open, nil, store.Person{}, "", 0)
			}
			switch {
			case err == nil && i > 0:
				accepted.Add(1)
			case errors.Is(err, store.ErrAgentDeleted), errors.Is(err, store.ErrSessionEnded):
			case err != nil:
				t.Error(err)
			}
		})
		turns, err := st.UnfinishedTurnsOfAgent(ctx, agent.ID)
		if err != nil || len(turns) != int(accepted.Load()) {
			t.Fatalf("turns to stop = %v, %v, want one for each of the %d messages accepted", turns, err, accepted.Load())
		}
		for _, id := range turns {
			if session, err := st.Session(ctx, st.turn(id).SessionID); err != nil || session.EndedAt != nil {
				t.Fatalf("the session of an unfinished turn = %+v, %v, want it not to have ended", session, err)
			}
			if _, _, err := st.CancelTurn(ctx, id, store.Person{}, ""); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := st.EmptyAgent(ctx, agent.ID); err != nil {
			t.Fatal(err)
		}
		if left, err := st.DeletedAgents(ctx); err != nil || len(left) != 0 {
			t.Fatalf("agents with sessions left = %v, %v, want none", left, err)
		}
	}
}
