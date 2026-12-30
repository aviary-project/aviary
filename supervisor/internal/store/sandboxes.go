package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"k8s.io/apimachinery/pkg/api/resource"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store/internal/db"
)

// Sandbox is what the sandboxes of the agents that name it are made of.
type Sandbox struct {
	Space uuid.UUID
	Definition
	// Declared is set if a Sandbox declares it, in a space that is declared.
	Declared  bool
	CreatedAt time.Time
	// UpdatedAt is when it was last replaced.
	UpdatedAt time.Time
}

// Definition is what a space defines a sandbox of the name to be made of.
type Definition struct {
	Name string
	// Image is the address of the image that has the harness, by its digest. It is empty
	// if the space defines none of the name.
	Image string
	// Size is what a sandbox may use.
	Size Size
}

// Size is what a sandbox may use of a worker: CPU in thousandths of a core, and
// Memory in bytes.
type Size struct{ CPU, Memory int64 }

// Sandbox returns the sandbox of the name in the space. It returns ErrNotFound if
// there is none.
func (h holdings) Sandbox(ctx context.Context, space uuid.UUID, name string) (Sandbox, error) {
	return sandboxFrom(h.queries.GetSandbox(ctx, db.GetSandboxParams{SpaceID: space, Name: name}))
}

// Sandboxes returns the sandboxes of the space, in the order of their names.
func (h holdings) Sandboxes(ctx context.Context, space uuid.UUID) ([]Sandbox, error) {
	rows, err := h.queries.ListSandboxes(ctx, space)
	return each(rows, err, sandboxFrom)
}

// PutSandbox creates the sandbox in its space, or replaces the one of its name.
func (l LockedSpace) PutSandbox(ctx context.Context, sandbox Sandbox) (Sandbox, error) {
	return put(ctx, l, sandbox, l.Sandbox, func() (Sandbox, error) {
		return sandboxFrom(l.queries.PutSandbox(ctx, db.PutSandboxParams{
			SpaceID: sandbox.Space, Name: sandbox.Name, Image: sandbox.Image, Cpu: sandbox.Size.CPU, Memory: sandbox.Size.Memory,
			Declared: sandbox.Declared,
		}))
	})
}

// DeleteSandbox deletes the sandbox of the name in the space. The agents that name it
// have the built-in one of the name then, or none.
func (l LockedSpace) DeleteSandbox(ctx context.Context, space uuid.UUID, name string) error {
	had, err := sandboxFrom(l.queries.DeleteSandbox(ctx, db.DeleteSandboxParams{SpaceID: space, Name: name}))
	return deleted(ctx, l, had, err)
}

// Shown returns the space's sandbox as responses show it.
func (s Sandbox) Shown(space Space) v1.Sandbox {
	return v1.Sandbox{
		Space: space.Name, Name: s.Name, Image: s.Image, Resources: s.Size.Shown(),
		Declared: s.Declared && space.Declared, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
}

// Shown returns the size as responses show it, without a limit that is zero.
func (s Size) Shown() v1.SandboxResources {
	var limits v1.SandboxLimits
	if s.CPU > 0 {
		limits.CPU = resource.NewMilliQuantity(s.CPU, resource.DecimalSI).String()
	}
	if s.Memory > 0 {
		limits.Memory = resource.NewQuantity(s.Memory, resource.BinarySI).String()
	}
	return v1.SandboxResources{Limits: limits}
}

func sandboxFrom(row db.Sandbox, err error) (Sandbox, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Sandbox{}, ErrNotFound
	}
	return Sandbox{
		Space: row.SpaceID, Definition: Definition{Name: row.Name, Image: row.Image, Size: Size{row.Cpu, row.Memory}},
		Declared: row.Declared, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, err
}
