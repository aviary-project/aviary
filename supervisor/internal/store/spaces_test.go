package store_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"aviary/supervisor/internal/capacity"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

func TestSpaces(t *testing.T) {
	t.Parallel()
	st := open(t)
	other := storetest.Space(t, st.Store, "other")
	spaces, err := st.Spaces(ctx)
	if err != nil || len(spaces) != 2 || spaces[0].ID != st.space || spaces[1].ID != other.ID || spaces[1].Atespace != "other" {
		t.Errorf("Spaces = %+v, %v, want both by name", spaces, err)
	}
	if named, err := st.SpaceNamed(ctx, "other"); err != nil || named.ID != other.ID {
		t.Errorf("SpaceNamed(other) = %+v, %v", named, err)
	}
	if _, err := st.SpaceNamed(ctx, "nowhere"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SpaceNamed(nowhere): %v, want ErrNotFound", err)
	}
}

// One Supervisor at a time changes a space, so that each finds what the one
// before it has made of the space.
func TestLockSpace(t *testing.T) {
	t.Parallel()
	st := open(t)
	supervisors := st.supervisors(3)
	ctx := storetest.ByAdmin()
	var created atomic.Int32
	atOnce(3, func(i int) {
		if err := supervisors[i].LockSpace(ctx, "team", func(ctx context.Context, locked store.LockedSpace) error {
			_, err := locked.Space(ctx)
			if errors.Is(err, store.ErrNotFound) {
				created.Add(1)
				_, err = locked.Create(ctx, fmt.Sprintf("team-%d", i), false, nil)
			}
			return err
		}); err != nil {
			t.Error(err)
		}
	})
	team, err := st.SpaceNamed(ctx, "team")
	if err != nil || team.Declared || created.Load() != 1 {
		t.Fatalf("the space = %+v, %v, created %d times, want once", team, err, created.Load())
	}
	if err := st.LockSpace(ctx, "team", func(ctx context.Context, locked store.LockedSpace) error {
		return locked.Declare(ctx, team, true, []string{})
	}); err != nil {
		t.Fatal(err)
	}
	if declared, err := st.SpaceNamed(ctx, "team"); err != nil || declared.ID != team.ID || !declared.Declared || declared.Editable == nil {
		t.Errorf("the space once a Space declares it = %+v, %v", declared, err)
	}
	// Another does not wait for long.
	if err := st.LockSpace(ctx, "team", func(ctx context.Context, _ store.LockedSpace) error {
		return supervisors[0].LockSpace(ctx, "team", func(context.Context, store.LockedSpace) error { return nil })
	}); !errors.Is(err, capacity.ErrBusy) {
		t.Errorf("LockSpace of a space that another holds = %v, want ErrBusy", err)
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

// A space is deleted with all that it holds, and is in use until the sessions of
// its agents have ended.
func TestDeleteSpace(t *testing.T) {
	t.Parallel()
	st := open(t)
	team := storetest.Space(t, st.Store, "team")
	agents := map[uuid.UUID]store.Agent{}
	for _, space := range []uuid.UUID{st.space, team.ID} {
		storetest.Put(t, st.Store, store.LockedSpace.PutProvider, store.Provider{Space: space, Name: "models", URL: "https://models.example.com/v1"})
		storetest.Put(t, st.Store, store.LockedSpace.PutMcpServer, store.McpServer{Space: space, Name: "tools", Transport: store.TransportStdio, Command: "uvx"})
		storetest.Put(t, st.Store, store.LockedSpace.PutSandbox, store.Sandbox{Space: space, Definition: store.Definition{
			Name: "codex", Image: "codex@sha256:0123", Size: store.Size{CPU: 1000, Memory: 1 << 30},
		}})
		agents[space] = storetest.Put(t, st.Store, store.LockedSpace.PutAgent, store.Agent{Space: space, Name: "agent", Sandbox: "codex", Provider: "models", Model: "m"})
	}
	if err := st.LockSpace(storetest.ByAdmin(), "team", func(ctx context.Context, locked store.LockedSpace) error {
		return locked.Delete(ctx, team.ID)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SpaceNamed(ctx, "team"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SpaceNamed of a deleted space: %v, want ErrNotFound", err)
	}
	for space, want := range map[uuid.UUID]int{st.space: 1, team.ID: 0} {
		providers, err := st.Providers(ctx, space)
		servers, failure := st.McpServers(ctx, space)
		sandboxes, wrong := st.Sandboxes(ctx, space)
		listed, other := st.Agents(ctx, space)
		if err := errors.Join(err, failure, wrong, other); err != nil || len(providers) != want || len(servers) != want || len(sandboxes) != want || len(listed) != want {
			t.Errorf("a space holds %d providers, %d servers, %d sandboxes and %d agents, %v, want %d of each",
				len(providers), len(servers), len(sandboxes), len(listed), err, want)
		}
	}
	if used, err := st.SpaceInUse(ctx, team.ID); err != nil || !used {
		t.Errorf("SpaceInUse = %t, %v, want true before its agent is emptied", used, err)
	}
	if _, err := st.EmptyAgent(ctx, agents[team.ID].ID); err != nil {
		t.Fatal(err)
	}
	if used, err := st.SpaceInUse(ctx, team.ID); err != nil || used {
		t.Errorf("SpaceInUse = %t, %v, want false", used, err)
	}
}
