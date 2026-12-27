// Package spaces creates and deletes an installation's spaces: by hand, and as
// Space resources declare them.
package spaces

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"

	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

// maxName limits the name of a space, which its atespace's name extends.
const maxName = 56

// changing limits how long a Supervisor holds a space to create or delete it.
const changing = 10 * time.Second

var (
	// ErrName means that a space cannot have the name.
	ErrName = fmt.Errorf("the name of a space has only lowercase letters, digits and hyphens, begins and ends with a letter or a digit, and has at most %d characters", maxName)
	// ErrDeclared means that a Space declares the space.
	ErrDeclared = errors.New("a Space declares the space")
)

// Atespaces creates and deletes the atespaces of spaces. It is implemented
// by *sandbox.Client.
type Atespaces interface {
	CreateAtespace(ctx context.Context, atespace string) error
	DeleteAtespace(ctx context.Context, atespace string) error
}

// Agents stops the turns of the deleted agents and ends their sessions. It is
// implemented by *driver.Driver, which also does so by itself, only later.
type Agents interface {
	EmptyAgents(ctx context.Context)
}

// Registry creates and deletes spaces, each with an atespace of its own. Every
// Supervisor has one: a lock in the database lets one of them at a time change
// a space, and every step can be taken again.
type Registry struct {
	store     *store.Store
	atespaces Atespaces
	agents    Agents
	// every is how often the atespaces of the spaces are looked at again, and
	// what is left of deleted spaces deleted.
	every time.Duration
	// deleted signals that a space is deleted.
	deleted chan struct{}
}

// New returns the registry of the spaces in the store.
func New(st *store.Store, atespaces Atespaces, agents Agents, every time.Duration) *Registry {
	return &Registry{store: st, atespaces: atespaces, agents: agents, every: every, deleted: make(chan struct{}, 1)}
}

// Run keeps the atespaces of the spaces that are managed by hand, and deletes
// what is left of deleted spaces, until ctx is done.
func (r *Registry) Run(ctx context.Context) {
	ticker := time.NewTicker(r.every)
	defer ticker.Stop()
	for {
		r.keep(ctx)
		r.emptySpaces(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-r.deleted:
			r.agents.EmptyAgents(ctx)
		}
	}
}

// Create creates the space by hand, unless there is one of the name, and
// returns the space and whether it created it.
func (r *Registry) Create(ctx context.Context, name string) (store.Space, bool, error) {
	if !named(name) {
		return store.Space{}, false, ErrName
	}
	ctx, done := context.WithTimeout(ctx, changing)
	defer done()
	var space store.Space
	var created bool
	err := r.store.LockSpace(ctx, name, func(ctx context.Context, locked store.LockedSpace) (err error) {
		space, created, err = create(ctx, locked, name, false)
		return err
	})
	if err != nil || !created {
		return space, false, err
	}
	slog.InfoContext(ctx, "space created", "space", name, "atespace", space.Atespace)
	if err := r.atespaces.CreateAtespace(ctx, space.Atespace); err != nil {
		// The next look creates it.
		slog.WarnContext(ctx, "create the atespace of a space", "space", name, "error", err)
	}
	return space, true, nil
}

// Delete deletes the space by hand, with its agents. What is left of it goes
// next. It returns store.ErrNotFound if there is no such space, and ErrDeclared
// if a Space declares it.
func (r *Registry) Delete(ctx context.Context, name string) error {
	ctx, done := context.WithTimeout(ctx, changing)
	defer done()
	err := r.store.LockSpace(ctx, name, func(ctx context.Context, locked store.LockedSpace) error {
		space, err := locked.Space(ctx)
		if err != nil {
			return err
		}
		if space.Declared {
			return ErrDeclared
		}
		return locked.Delete(ctx, space.ID)
	})
	if err == nil {
		slog.InfoContext(ctx, "space deleted", "space", name)
		r.wake()
	}
	return err
}

// named reports whether a space can have the name.
func named(name string) bool {
	return len(name) <= maxName && len(validation.IsDNS1123Label(name)) == 0
}

// create returns the space of the locked name, and creates it unless there is
// one.
func create(ctx context.Context, locked store.LockedSpace, name string, declared bool) (store.Space, bool, error) {
	space, err := locked.Space(ctx)
	if !errors.Is(err, store.ErrNotFound) {
		return space, false, err
	}
	// A space's atespace is never used again, since a request that Substrate
	// authorized for an atespace that was deleted could act on a new one of the
	// same name.
	space, err = locked.Create(ctx, name+"-"+suffix(), declared)
	return space, err == nil, err
}

// suffix returns six random lowercase letters and digits.
func suffix() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	random := make([]byte, 6)
	_, _ = rand.Read(random)
	for i, b := range random {
		random[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(random)
}

// wake has Run delete what is left of a space that was just deleted.
func (r *Registry) wake() {
	select {
	case r.deleted <- struct{}{}:
	default:
		// The look that is due covers this space too.
	}
}

// keep creates the atespaces that spaces lack, as when Substrate did not answer
// when the space was created. A declared space's Reconciler does so for it.
func (r *Registry) keep(ctx context.Context) {
	spaces, err := r.store.Spaces(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list spaces", "error", err)
		return
	}
	for _, space := range spaces {
		if space.Declared {
			continue
		}
		if err := r.atespaces.CreateAtespace(ctx, space.Atespace); err != nil {
			slog.ErrorContext(ctx, "create the atespace of a space", "space", space.Name, "error", err)
			return
		}
	}
}

// emptySpaces deletes what is left of the deleted spaces.
func (r *Registry) emptySpaces(ctx context.Context) {
	deleted, err := r.store.DeletedSpaces(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list deleted spaces", "error", err)
		return
	}
	for _, space := range deleted {
		if err := r.emptySpace(ctx, space); err != nil {
			slog.InfoContext(ctx, "deleting what is left of a space", "space", space.Name, "atespace", space.Atespace, "left", err)
		}
	}
}

// errLeft means that a deleted space still has something to delete, which a
// later look deletes.
var errLeft = errors.New("something is left")

// emptySpace deletes what is left of a deleted space once the sessions of its
// agents have ended and their sandboxes are gone: its MCP servers and model
// providers, and last its atespace. It returns errLeft until then.
func (r *Registry) emptySpace(ctx context.Context, space store.Space) error {
	// One may have been registered while the space was being deleted.
	if err := r.store.DeleteAgentsOf(ctx, space.ID); err != nil {
		return err
	}
	if used, err := r.store.SpaceInUse(ctx, space.ID); err != nil {
		return err
	} else if used {
		return errLeft
	}
	servers, err := r.store.McpServers(ctx, space.ID)
	if err != nil {
		return err
	}
	for _, server := range servers {
		if err := r.store.DeleteMcpServer(ctx, server.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	providers, err := r.store.Providers(ctx, space.ID)
	if err != nil {
		return err
	}
	for _, provider := range providers {
		if err := r.store.DeleteProvider(ctx, provider.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	if err := r.atespaces.DeleteAtespace(ctx, space.Atespace); errors.Is(err, sandbox.ErrNotEmpty) {
		return errLeft
	} else if err != nil {
		return err
	}
	if err := r.store.EmptySpace(ctx, space.ID); err != nil {
		return err
	}
	slog.InfoContext(ctx, "space emptied", "space", space.Name, "atespace", space.Atespace)
	return nil
}
