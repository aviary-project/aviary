package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/capacity"
	"aviary/supervisor/internal/store/internal/db"
)

// Spaces returns the spaces that are not deleted, in the order of their
// names.
func (s *Store) Spaces(ctx context.Context) ([]Space, error) {
	rows, err := s.queries.ListSpaces(ctx)
	return each(rows, err, spaceWithAccess)
}

// Space returns the space, also if it is deleted.
func (s *Store) Space(ctx context.Context, id uuid.UUID) (Space, error) {
	return spaceWithAccess(s.queries.GetSpace(ctx, id))
}

// SpaceNamed returns the space with the name that is not deleted. It returns
// ErrNotFound if there is none.
func (s *Store) SpaceNamed(ctx context.Context, name string) (Space, error) {
	return spaceWithAccess(s.queries.GetSpaceNamed(ctx, name))
}

// LockedSpace is the space of a name, or that there is none, while no other
// Supervisor changes it.
type LockedSpace struct {
	name string
	holdings
	trail *trail
}

// LockSpace calls change while no other Supervisor changes the space of the
// name, whether there is one or not, and commits what change wrote once it
// returns without an error, with what the audit log tells of it. change must not
// use the Store, whose connections it holds one of, and needs a context
// WithAuthor to write. LockSpace returns capacity.ErrBusy if others do not let go
// of the space in time.
func (s *Store) LockSpace(ctx context.Context, name string, change func(context.Context, LockedSpace) error) error {
	return busy(s.audited(ctx, func(_ pgx.Tx, trail *trail) error {
		if err := trail.queries.LockSpace(ctx, name); err != nil {
			return err
		}
		return change(ctx, LockedSpace{name, holdings{trail.queries}, trail})
	}))
}

// busy returns capacity.ErrBusy in place of the error that a lock was not had in
// time.
func busy(err error) error {
	var failure *pgconn.PgError
	if errors.As(err, &failure) && failure.Code == "55P03" {
		return capacity.ErrBusy
	}
	return err
}

// Space returns the space. It returns ErrNotFound if there is none.
func (l LockedSpace) Space(ctx context.Context) (Space, error) {
	return spaceWithAccess(l.queries.GetSpaceNamed(ctx, l.name))
}

// Create creates the space, if there is none, with an atespace that no space
// has had. Declare says what declared and editable are.
func (l LockedSpace) Create(ctx context.Context, atespace string, declared bool, editable []string) (Space, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Space{}, err
	}
	space, err := spaceFrom(l.queries.CreateSpace(ctx, db.CreateSpaceParams{
		ID: id, Name: l.name, Atespace: atespace, Declared: declared, Editable: editable,
	}))
	if err != nil {
		return Space{}, err
	}
	return space, l.trail.changed(ctx, l.name, nil, new(space.object()))
}

// Declare records whether a Space declares the space, and as it says, which kinds
// of what the space holds can be changed by hand: all if editable is nil.
func (l LockedSpace) Declare(ctx context.Context, space Space, declared bool, editable []string) error {
	had := func(context.Context, uuid.UUID, string) (Space, error) { return space, nil }
	_, err := put(ctx, l, space, had, func() (Space, error) {
		return spaceFrom(l.queries.DeclareSpace(ctx, db.DeclareSpaceParams{ID: space.ID, Declared: declared, Editable: editable}))
	})
	return err
}

// accessRule returns the access rule of the name in the space, or ErrNotFound.
func (l LockedSpace) accessRule(ctx context.Context, space uuid.UUID, name string) (AccessRule, error) {
	return accessRuleFrom(l.queries.GetAccessRule(ctx, db.GetAccessRuleParams{SpaceID: space, Name: name}))
}

// PutAccessRule creates the access rule in its space, or replaces the one of its
// name.
func (l LockedSpace) PutAccessRule(ctx context.Context, rule AccessRule) (AccessRule, error) {
	return put(ctx, l, rule, l.accessRule, func() (AccessRule, error) {
		return accessRuleFrom(l.queries.PutAccessRule(ctx, db.PutAccessRuleParams{
			SpaceID: rule.Space, Name: rule.Name, Role: rule.Role, Claim: rule.Claim, ClaimValues: rule.Values, Declared: rule.Declared,
		}))
	})
}

// DeleteAccessRule deletes the access rule of the name in the space.
func (l LockedSpace) DeleteAccessRule(ctx context.Context, space uuid.UUID, name string) error {
	had, err := accessRuleFrom(l.queries.DeleteAccessRule(ctx, db.DeleteAccessRuleParams{SpaceID: space, Name: name}))
	return deleted(ctx, l, had, err)
}

func accessRuleFrom(row db.AccessRule, err error) (AccessRule, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return AccessRule{}, ErrNotFound
	}
	return AccessRule{
		Space: row.SpaceID, Name: row.Name, Role: row.Role, Claim: row.Claim, Values: row.ClaimValues, Declared: row.Declared,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, err
}

// Shown returns the space's rule as responses show it.
func (r AccessRule) Shown(space Space) v1.AccessRule {
	return v1.AccessRule{
		Name: r.Name, Role: r.Role, Claim: r.Claim, Values: r.Values, Declared: r.Declared && space.Declared,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// SecretStores returns the secret stores of the space, in the order of their
// names.
func (h holdings) SecretStores(ctx context.Context, space uuid.UUID) ([]SecretStore, error) {
	rows, err := h.queries.ListSecretStores(ctx, space)
	return each(rows, err, secretStoreFrom)
}

// SecretStore returns the secret store of the name in the space. It returns
// ErrNotFound if there is none.
func (h holdings) SecretStore(ctx context.Context, space uuid.UUID, name string) (SecretStore, error) {
	return secretStoreFrom(h.queries.GetSecretStore(ctx, db.GetSecretStoreParams{SpaceID: space, Name: name}))
}

// PutSecretStore creates the secret store in its space, or replaces the one of
// its name.
func (l LockedSpace) PutSecretStore(ctx context.Context, store SecretStore) (SecretStore, error) {
	token, err := json.Marshal(store.Token)
	if err != nil {
		return SecretStore{}, err
	}
	return put(ctx, l, store, l.SecretStore, func() (SecretStore, error) {
		return secretStoreFrom(l.queries.PutSecretStore(ctx, db.PutSecretStoreParams{
			SpaceID: store.Space, Name: store.Name, Address: store.Address, Mount: store.Mount, Path: store.Path, Token: token,
			Declared: store.Declared,
		}))
	})
}

// DeleteSecretStore deletes the secret store of the name in the space.
func (l LockedSpace) DeleteSecretStore(ctx context.Context, space uuid.UUID, name string) error {
	had, err := secretStoreFrom(l.queries.DeleteSecretStore(ctx, db.DeleteSecretStoreParams{SpaceID: space, Name: name}))
	return deleted(ctx, l, had, err)
}

// Shown returns the space's store as responses show it: without its token, unless
// that names a Kubernetes Secret.
func (s SecretStore) Shown(space Space) v1.SecretStore {
	token := v1.Credential{Secret: &v1.Secret{Stored: true}}
	if s.Token.Secret != nil {
		token = s.Token.Shown()
	}
	return v1.SecretStore{
		Name: s.Name, Vault: v1.VaultSecret{Address: s.Address, Mount: s.Mount, Path: s.Path, Token: &token},
		Declared: s.Declared && space.Declared, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
}

func secretStoreFrom(row db.SecretStore, err error) (SecretStore, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return SecretStore{}, ErrNotFound
	}
	if err != nil {
		return SecretStore{}, err
	}
	store := SecretStore{
		Space: row.SpaceID, Name: row.Name, Address: row.Address, Mount: row.Mount, Path: row.Path, Declared: row.Declared,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
	return store, json.Unmarshal(row.Token, &store.Token)
}

// Delete deletes the space with all that it holds, and its agents as DeleteAgent
// does. What is left of the space is deleted next, until EmptySpace records that
// nothing is.
func (l LockedSpace) Delete(ctx context.Context, id uuid.UUID) error {
	rules, err := l.queries.DeleteAccessRules(ctx, id)
	if err := allDeleted(ctx, l, rules, err, accessRuleFrom); err != nil {
		return err
	}
	stores, err := l.queries.DeleteSecretStores(ctx, id)
	if err := allDeleted(ctx, l, stores, err, secretStoreFrom); err != nil {
		return err
	}
	providers, err := l.queries.DeleteProviders(ctx, id)
	if err := allDeleted(ctx, l, providers, err, providerFrom); err != nil {
		return err
	}
	servers, err := l.queries.DeleteMcpServers(ctx, id)
	if err := allDeleted(ctx, l, servers, err, mcpServerFrom); err != nil {
		return err
	}
	agents, err := l.queries.DeleteAgents(ctx, id)
	if err := allDeleted(ctx, l, agents, err, agentFrom); err != nil {
		return err
	}
	space, err := spaceFrom(l.queries.DeleteSpace(ctx, id))
	return deleted(ctx, l, space, err)
}

// DeletedSpaces returns the deleted spaces in which something may be left.
func (s *Store) DeletedSpaces(ctx context.Context) ([]Space, error) {
	rows, err := s.queries.DeletedSpaces(ctx)
	return each(rows, err, spaceFrom)
}

// EmptySpace records that nothing is left of the deleted space, not even
// its atespace.
func (s *Store) EmptySpace(ctx context.Context, id uuid.UUID) error {
	return s.queries.EmptySpace(ctx, id)
}

// SpaceAtespaces returns the atespaces in which spaces may have sandboxes.
func (s *Store) SpaceAtespaces(ctx context.Context) ([]string, error) {
	return s.queries.SpaceAtespaces(ctx)
}

// SpaceInUse reports whether the deleted space has an agent whose sessions
// have not all ended, or a sandbox that is still to be deleted.
func (s *Store) SpaceInUse(ctx context.Context, id uuid.UUID) (bool, error) {
	return s.queries.IsSpaceInUse(ctx, id)
}

func spaceFrom(row db.Space, err error) (Space, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Space{}, ErrNotFound
	}
	return Space{
		ID: row.ID, Name: row.Name, Atespace: row.Atespace, Declared: row.Declared, Editable: row.Editable,
		CreatedAt: row.CreatedAt, DeletedAt: row.DeletedAt,
	}, err
}

// spaceWithAccess returns the space that a query returned, with its access
// rules, or ErrNotFound if it returned none.
func spaceWithAccess(row db.SpaceAccess, err error) (Space, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Space{}, ErrNotFound
	}
	if err != nil {
		return Space{}, err
	}
	space := Space{
		ID: row.ID, Name: row.Name, Atespace: row.Atespace, Declared: row.Declared, Editable: row.Editable,
		CreatedAt: row.CreatedAt, DeletedAt: row.DeletedAt,
	}
	return space, json.Unmarshal(row.Access, &space.Access)
}

// optionalID returns the column value for an ID that may be uuid.Nil: null
// if it is.
func optionalID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
