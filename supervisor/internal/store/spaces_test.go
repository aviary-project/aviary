package store_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"aviary/supervisor/internal/store"
)

// The default space holds what is registered without a space, and the list
// of a space holds only what is in it.
func TestSpaces(t *testing.T) {
	t.Parallel()
	st := open(t)
	spaces, err := st.Spaces(ctx)
	if err != nil || len(spaces) != 1 || spaces[0].ID != store.DefaultSpace || spaces[0].Name != "default" || spaces[0].Atespace != "" {
		t.Errorf("Spaces = %+v, %v, want only the default space, in the installation's atespace", spaces, err)
	}
	if named, err := st.SpaceNamed(ctx, "default"); err != nil || named.ID != store.DefaultSpace {
		t.Errorf("SpaceNamed(default) = %+v, %v", named, err)
	}
	if _, err := st.SpaceNamed(ctx, "nowhere"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SpaceNamed(nowhere): %v, want ErrNotFound", err)
	}
	provider, err := st.CreateProvider(ctx, store.Provider{Name: "models", URL: "https://models.example.com/v1"})
	if err != nil || provider.Space != store.DefaultSpace {
		t.Fatalf("CreateProvider = %+v, %v, want it in the default space", provider, err)
	}
	if listed, err := st.Providers(ctx, store.DefaultSpace); err != nil || len(listed) != 1 || listed[0].ID != provider.ID {
		t.Errorf("Providers of the default space = %+v, %v", listed, err)
	}
	if listed, err := st.Providers(ctx, uuid.New()); err != nil || len(listed) != 0 {
		t.Errorf("Providers of another space = %+v, %v, want none", listed, err)
	}
}

// One Supervisor at a time changes a space, so that each finds what the one
// before it has made of the space.
func TestLockSpace(t *testing.T) {
	t.Parallel()
	st := open(t)
	supervisors := st.supervisors(3)
	var created atomic.Int32
	atOnce(3, func(i int) {
		if err := supervisors[i].LockSpace(ctx, "team", func(ctx context.Context, locked store.LockedSpace) error {
			_, err := locked.Space(ctx)
			if errors.Is(err, store.ErrNotFound) {
				created.Add(1)
				_, err = locked.Create(ctx, fmt.Sprintf("team-%d", i))
			}
			return err
		}); err != nil {
			t.Error(err)
		}
	})
	team, err := st.SpaceNamed(ctx, "team")
	if err != nil || created.Load() != 1 {
		t.Fatalf("the space = %+v, %v, created %d times, want once", team, err, created.Load())
	}
	// Nothing of a change that fails is kept.
	failure := errors.New("the cluster does not answer")
	if err := st.LockSpace(ctx, "team", func(ctx context.Context, locked store.LockedSpace) error {
		return errors.Join(locked.Delete(ctx, team.ID), failure)
	}); !errors.Is(err, failure) {
		t.Errorf("LockSpace = %v, want the error of the change", err)
	}
	if kept, err := st.SpaceNamed(ctx, "team"); err != nil || kept.ID != team.ID {
		t.Errorf("the space after a change that failed = %+v, %v, want it as it was", kept, err)
	}
}

// A space is deleted with its agents, and is in use until their sessions have
// ended. An agent that was registered meanwhile is deleted too.
func TestDeleteSpace(t *testing.T) {
	t.Parallel()
	st := open(t)
	team := st.space("team")
	agentIn := func(space uuid.UUID) store.Agent {
		t.Helper()
		provider, err := st.CreateProvider(ctx, store.Provider{Space: space, Name: "models", URL: "https://models.example.com/v1"})
		if err != nil {
			t.Fatal(err)
		}
		agent, err := st.CreateAgent(ctx, store.Agent{Space: space, Name: "an agent", Harness: "codex", Provider: provider.ID, Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		return agent
	}
	elsewhere, agent := agentIn(uuid.Nil), agentIn(team.ID)
	if err := st.LockSpace(ctx, "team", func(ctx context.Context, locked store.LockedSpace) error {
		return locked.Delete(ctx, team.ID)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SpaceNamed(ctx, "team"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SpaceNamed of a deleted space: %v, want ErrNotFound", err)
	}
	late := agentIn(team.ID)
	if err := st.DeleteAgentsOf(ctx, team.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{agent.ID, late.ID} {
		if used, err := st.SpaceInUse(ctx, team.ID); err != nil || !used {
			t.Errorf("SpaceInUse = %t, %v, want true before its agents are emptied", used, err)
		}
		if _, err := st.EmptyAgent(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if used, err := st.SpaceInUse(ctx, team.ID); err != nil || used {
		t.Errorf("SpaceInUse = %t, %v, want false", used, err)
	}
	if kept, err := st.Agent(ctx, elsewhere.ID); err != nil || kept.DeletedAt != nil {
		t.Errorf("the agent of another space = %+v, %v, want it as it was", kept, err)
	}
}
