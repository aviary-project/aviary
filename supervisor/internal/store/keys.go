package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store/internal/db"
)

// ErrKeyRevoked means that the key that sends something is revoked.
var ErrKeyRevoked = errors.New("the key is revoked")

// replacedFor is how long the secrets of a key are taken after a rotation has replaced
// them, so that whatever has one can get the next.
const replacedFor = 24 * time.Hour

// Key is a key of a space: a principal of its own that calls the API, and nobody's,
// since whoever has it calls with it.
type Key struct {
	ID    uuid.UUID
	Space uuid.UUID
	// SpaceName is the name of the space, where a key is not looked up in one.
	SpaceName string
	Name      string
	// Role is RoleUser or RoleEditor.
	Role Role
	// Agents are the names of the only agents that it may use, or nil if it may use all.
	Agents []string
	// MaxActiveSessions is how many of its sessions can be at work at once, or zero for as
	// many as a person's.
	MaxActiveSessions int
	// Secrets are those with which it calls, the newest first. The others are taken only
	// for a while. A key that is given has the one to add.
	Secrets []KeySecret
	// CreatedBy is who made it, and CreatorActiveAt when a person did something last, as
	// Member.ActiveAt tells it.
	CreatedBy       Principal
	CreatorActiveAt time.Time
	CreatedAt       time.Time
	// UpdatedAt is when it was last changed or rotated.
	UpdatedAt time.Time
	// RevokedAt is set if it is revoked.
	RevokedAt *time.Time
}

// KeySecret is a secret of a key, which is kept only as its hash.
type KeySecret struct {
	Hash []byte
	// Secret is the secret itself. Only a key that was just made or rotated has it.
	Secret string
	// Begins is how it begins, by which people know which one it is.
	Begins    string
	CreatedAt time.Time
	// ExpiresAt is nil for one that does not expire, and UsedAt, which is to the minute,
	// for one that was never used.
	ExpiresAt, UsedAt *time.Time
	// Expired is set if it has expired.
	Expired bool
}

// Principal returns the principal that the key is.
func (k Key) Principal() Principal { return Principal{ID: k.ID, Kind: v1.KindKey, Name: k.Name} }

// Shown returns the key as responses show it.
func (k Key) Shown() v1.Key {
	shown := v1.Key{
		ID: k.ID.String(), Space: k.SpaceName, Name: k.Name, Role: k.Role.String(), Agents: k.Agents, MaxActiveSessions: k.MaxActiveSessions,
		CreatedBy: k.CreatedBy.Shown(), CreatedAt: k.CreatedAt, UpdatedAt: k.UpdatedAt,
	}
	if !k.CreatorActiveAt.IsZero() {
		shown.CreatorActiveAt = &k.CreatorActiveAt
	}
	for i, secret := range k.Secrets {
		if i == 0 {
			shown.KeySecret, shown.Secret = secret.shown(), secret.Secret
		} else if !secret.Expired {
			shown.Replaced = append(shown.Replaced, secret.shown())
		}
	}
	return shown
}

func (s KeySecret) shown() v1.KeySecret {
	return v1.KeySecret{Begins: s.Begins, ExpiresAt: s.ExpiresAt, UsedAt: s.UsedAt}
}

// Keys returns the keys of the space that are not revoked, in the order of their names.
func (h holdings) Keys(ctx context.Context, space uuid.UUID) ([]Key, error) {
	return h.keys(ctx, space, nil)
}

// Key returns the key of the name in the space. It returns ErrNotFound if there is none
// that is not revoked.
func (h holdings) Key(ctx context.Context, space uuid.UUID, name string) (Key, error) {
	found, err := h.keys(ctx, space, &name)
	if err == nil && len(found) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return Key{}, err
	}
	return found[0], nil
}

func (h holdings) keys(ctx context.Context, space uuid.UUID, name *string) ([]Key, error) {
	rows, err := h.queries.ListKeys(ctx, db.ListKeysParams{SpaceID: space, Name: name})
	if err != nil {
		return nil, err
	}
	keys := make([]Key, len(rows))
	for i, row := range rows {
		keys[i] = keyFrom(row.Key)
		keys[i].madeBy(row.MakerKind, row.Maker, row.MakerActiveAt)
	}
	return keys, h.withSecrets(ctx, keys)
}

// madeBy sets who made the key.
func (k *Key) madeBy(kind, name string, activeAt time.Time) {
	if k.CreatedBy.ID != uuid.Nil {
		k.CreatedBy.Kind, k.CreatedBy.Name, k.CreatorActiveAt = kind, name, activeAt
	}
}

// withSecrets sets the secrets of the keys.
func (h holdings) withSecrets(ctx context.Context, keys []Key) error {
	if len(keys) == 0 {
		return nil
	}
	ids, at := make([]uuid.UUID, len(keys)), make(map[uuid.UUID]int, len(keys))
	for i, key := range keys {
		ids[i], at[key.ID] = key.ID, i
	}
	rows, err := h.queries.KeySecrets(ctx, ids)
	for _, row := range rows {
		of := &keys[at[row.KeyID]]
		of.Secrets = append(of.Secrets, KeySecret{
			Begins: row.Begins, CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt, UsedAt: row.UsedAt, Expired: row.Expired,
		})
	}
	return err
}

// FindKeys returns a page of the keys of all spaces that are not revoked, the newest
// first: those before the key with the ID, or from the newest on for uuid.Max, whose names
// have the text or whose secrets begin so.
func (s *Store) FindKeys(ctx context.Context, search string, before uuid.UUID, limit int) ([]Key, error) {
	rows, err := s.queries.FindKeys(ctx, db.FindKeysParams{Search: search, Before: before, Count: int32(limit)})
	if err != nil {
		return nil, err
	}
	keys := make([]Key, len(rows))
	for i, row := range rows {
		keys[i] = keyFrom(row.Key)
		keys[i].SpaceName = row.Space
		keys[i].madeBy(row.MakerKind, row.Maker, row.MakerActiveAt)
	}
	return keys, s.withSecrets(ctx, keys)
}

// UseKey returns the key that has the secret of the hash, with that alone, and notes that
// it is used. It returns ErrNotFound if there never was one. It also returns one that is
// revoked, or whose secret has expired, which nobody may call with.
func (s *Store) UseKey(ctx context.Context, hash []byte) (Key, error) {
	row, err := s.queries.UseKey(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	key := keyFrom(row.Key)
	key.SpaceName, key.Secrets = row.Space, []KeySecret{{ExpiresAt: row.ExpiresAt, Expired: row.Expired}}
	return key, err
}

// PutKey makes the key in its space with its secret, or changes the one of its name, whose
// secrets stay.
func (l LockedSpace) PutKey(ctx context.Context, key Key) (Key, error) {
	var most *int32
	if key.MaxActiveSessions > 0 {
		most = new(int32(key.MaxActiveSessions))
	}
	return put(ctx, l, key, l.Key, func() (Key, error) {
		_, err := l.queries.ChangeKey(ctx, db.ChangeKeyParams{
			SpaceID: key.Space, Name: key.Name, Role: db.SpaceRole(key.Role.String()), Agents: key.Agents, MaxActiveSessions: most,
		})
		if !errors.Is(err, pgx.ErrNoRows) {
			if err != nil {
				return Key{}, err
			}
			return l.Key(ctx, key.Space, key.Name)
		}
		id, err := uuid.NewV7()
		if err != nil {
			return Key{}, err
		}
		if _, err = l.queries.AddKey(ctx, db.AddKeyParams{
			ID: id, SpaceID: key.Space, Name: key.Name, Role: db.SpaceRole(key.Role.String()), Agents: key.Agents,
			MaxActiveSessions: most, CreatedBy: optionalID(authorOf(ctx).Principal.ID),
		}); err != nil {
			return Key{}, err
		}
		return l.giveSecret(ctx, id, key)
	})
}

// giveSecret has the key of the ID call with the secret that is given, and returns the key
// with it.
func (l LockedSpace) giveSecret(ctx context.Context, id uuid.UUID, given Key) (Key, error) {
	secret := given.Secrets[0]
	if err := l.queries.AddKeySecret(ctx, db.AddKeySecretParams{Hash: secret.Hash, KeyID: id, Begins: secret.Begins, ExpiresAt: secret.ExpiresAt}); err != nil {
		return Key{}, err
	}
	key, err := l.Key(ctx, given.Space, given.Name)
	if err == nil {
		key.Secrets[0].Secret = secret.Secret
	}
	return key, err
}

// RotateKey has the key of the name in the space call with the secret in place of those
// before, which are taken for a while after that, unless they end now. It returns
// ErrNotFound if there is no such key.
func (l LockedSpace) RotateKey(ctx context.Context, space uuid.UUID, name string, secret KeySecret, endNow bool) (Key, error) {
	return put(ctx, l, Key{Space: space, Name: name}, l.Key, func() (Key, error) {
		key, err := l.Key(ctx, space, name)
		if err != nil {
			return Key{}, err
		}
		if err := l.queries.DropKeySecrets(ctx, db.DropKeySecretsParams{KeyID: key.ID, Everything: endNow}); err != nil {
			return Key{}, err
		}
		if err := l.queries.ExpireKeySecrets(ctx, db.ExpireKeySecretsParams{KeyID: key.ID, Seconds: replacedFor.Seconds()}); err != nil {
			return Key{}, err
		}
		if _, err := l.queries.TouchKey(ctx, key.ID); err != nil {
			return Key{}, err
		}
		return l.giveSecret(ctx, key.ID, Key{Space: space, Name: name, Secrets: []KeySecret{secret}})
	})
}

// RevokeKey revokes the key of the name in the space: from now on nobody calls with it, it
// is not listed, and leaves its name to another. EmptyKey then ends its sessions.
func (l LockedSpace) RevokeKey(ctx context.Context, space uuid.UUID, name string) error {
	had, err := l.Key(ctx, space, name)
	if err == nil {
		_, err = l.queries.RevokeKey(ctx, db.RevokeKeyParams{SpaceID: space, Name: name})
	}
	return deleted(ctx, l, had, err)
}

// RevokedKeys returns the revoked keys that may have sessions that have not ended.
func (s *Store) RevokedKeys(ctx context.Context) ([]uuid.UUID, error) {
	return s.queries.RevokedKeys(ctx)
}

// UnfinishedTurnsOfKey returns the unfinished turns that the key sent and that nobody has
// asked to stop, also those that its agents began.
func (s *Store) UnfinishedTurnsOfKey(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	return s.queries.UnfinishedTurnsOfKey(ctx, id)
}

// EmptyKey ends the sessions of the revoked key that have no unfinished turn, with the
// reason EndKeyRevoked, and returns them with their sandboxes. Once none is left, the key
// is no longer among RevokedKeys. EmptyKey leaves a key that is not revoked alone.
func (s *Store) EmptyKey(ctx context.Context, id uuid.UUID) ([]Session, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	queries := s.queries.WithTx(tx)
	// As EmptyAgent does: a message on its way is there by then, or finds the key revoked.
	key, err := queries.LockKey(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (key.RevokedAt == nil || key.EmptiedAt != nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := queries.LockKeySessions(ctx, db.LockKeySessionsParams{SpaceID: key.SpaceID, KeyID: id}); err != nil {
		return nil, err
	}
	rows, err := queries.EndKeySessions(ctx, db.EndKeySessionsParams{SpaceID: key.SpaceID, KeyID: id})
	if err != nil {
		return nil, err
	}
	if err := queries.EmptyKey(ctx, db.EmptyKeyParams{SpaceID: key.SpaceID, KeyID: id}); err != nil {
		return nil, err
	}
	return sessionsFrom(rows), tx.Commit(ctx)
}

func (k Key) object() object {
	shown := struct {
		Role              string         `json:"role"`
		Agents            []string       `json:"agents,omitempty"`
		MaxActiveSessions int            `json:"max_active_sessions,omitempty"`
		Begins            string         `json:"begins"`
		ExpiresAt         *time.Time     `json:"expires_at,omitempty"`
		Replaced          []v1.KeySecret `json:"replaced,omitempty"`
	}{Role: k.Role.String(), Agents: k.Agents, MaxActiveSessions: k.MaxActiveSessions}
	for i, secret := range k.Secrets {
		// When it was used is no change of the key.
		secret.UsedAt = nil
		if i == 0 {
			shown.Begins, shown.ExpiresAt = secret.Begins, secret.ExpiresAt
		} else if !secret.Expired {
			shown.Replaced = append(shown.Replaced, secret.shown())
		}
	}
	return object{space: k.Space, kind: "keys", name: k.Name, shown: shown}
}

func keyFrom(row db.Key) Key {
	key := Key{
		ID: row.PrincipalID, Space: row.SpaceID, Name: row.Name, Role: RoleNamed(string(row.Role)), Agents: slices.Clone(row.Agents),
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, RevokedAt: row.RevokedAt,
	}
	if row.MaxActiveSessions != nil {
		key.MaxActiveSessions = int(*row.MaxActiveSessions)
	}
	if row.CreatedBy != nil {
		key.CreatedBy.ID = *row.CreatedBy
	}
	return key
}
