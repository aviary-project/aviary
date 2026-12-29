package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store/internal/db"
)

// MaxPersonalTokens is how many personal tokens a person can have that are not revoked.
const MaxPersonalTokens = 10

var (
	// ErrTokenExists means that the person has a personal token of the name.
	ErrTokenExists = errors.New("the person has a personal token of the name")
	// ErrTokensFull means that the person has MaxPersonalTokens.
	ErrTokensFull = errors.New("the person has as many personal tokens as one can have")
)

// PersonalToken is a token that a person made, with which their scripts and tools call the
// API as them.
type PersonalToken struct {
	ID     uuid.UUID
	Person Principal
	// Name is one of its own among the person's tokens that are not revoked.
	Name string
	// Role is the most that the token lets the person do in each space, and Admin is set if
	// it lets an administrator do everything.
	Role   Role
	Admin  bool
	Secret Secret
	// Paused is set, in a list of everyone's, if the person signed in too long ago for the
	// token to be taken.
	Paused    bool
	CreatedAt time.Time
	RevokedAt *time.Time
}

// Shown returns the token as responses show it to the person.
func (t PersonalToken) Shown() v1.Token {
	return v1.Token{
		ID: t.ID.String(), Name: t.Name, Role: t.role(), Secret: t.Secret.Text, SecretInfo: t.Secret.shown(), Paused: t.Paused, CreatedAt: t.CreatedAt,
	}
}

func (t PersonalToken) role() string {
	if t.Admin {
		return v1.RoleAdmin
	}
	return t.Role.String()
}

// UsePersonalToken returns the token of the hash, and notes that it is used. It returns
// ErrNotFound if there never was one. It also returns one that is revoked or has expired,
// which nobody may call with.
func (s *Store) UsePersonalToken(ctx context.Context, hash []byte) (PersonalToken, error) {
	row, err := s.queries.UsePersonalToken(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return PersonalToken{}, ErrNotFound
	}
	return tokenFrom(row.PersonalToken, row.Expired), err
}

// PersonalTokens returns the tokens of the person that are not revoked, in the order of
// their names.
func (s *Store) PersonalTokens(ctx context.Context, person uuid.UUID) ([]PersonalToken, error) {
	rows, err := s.queries.PersonalTokens(ctx, person)
	return each(rows, err, func(row db.PersonalTokensRow, err error) (PersonalToken, error) {
		return tokenFrom(row.PersonalToken, row.Expired), err
	})
}

// FindPersonalTokens returns a page of everyone's tokens that are not revoked, the newest
// first: those before the token with the ID, or from the newest on for uuid.Max, whose
// names, or those of whose they are, have the text, or which begin so. Of those whose person
// signed in at none of the issuers within the time, it tells that they are paused.
func (s *Store) FindPersonalTokens(ctx context.Context, search string, before uuid.UUID, limit int, issuers []string, signedIn time.Duration) ([]PersonalToken, error) {
	rows, err := s.queries.FindPersonalTokens(ctx, db.FindPersonalTokensParams{
		Search: search, Before: before, Count: int32(limit), Issuers: issuers, Seconds: signedIn.Seconds(),
	})
	return each(rows, err, func(row db.FindPersonalTokensRow, err error) (PersonalToken, error) {
		token := tokenFrom(row.PersonalToken, row.Expired)
		token.Person.Name, token.Paused = row.Person, row.Paused
		return token, err
	})
}

// AddPersonalToken adds the token of its person, and returns it with its secret. It returns
// ErrTokenExists if they have one of the name, and ErrTokensFull if they have as many as one
// can have.
func (s *Store) AddPersonalToken(ctx context.Context, token PersonalToken) (PersonalToken, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return PersonalToken{}, err
	}
	err = s.audited(ctx, func(_ pgx.Tx, trail *trail) error {
		// Those that are added at the same time wait for each other, so that each counts
		// the ones before it.
		if err := trail.queries.LockPrincipal(ctx, token.Person.ID); err != nil {
			return err
		}
		had, err := trail.queries.PersonalTokens(ctx, token.Person.ID)
		if err != nil {
			return err
		}
		if len(had) >= MaxPersonalTokens {
			return ErrTokensFull
		}
		row, err := trail.queries.AddPersonalToken(ctx, db.AddPersonalTokenParams{
			ID: id, PersonID: token.Person.ID, Name: token.Name, Hash: token.Secret.Hash, Begins: token.Secret.Begins, ExpiresAt: token.Secret.ExpiresAt,
			Role: db.SpaceRole(token.Role.String()), Admin: token.Admin,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTokenExists
		}
		if err != nil {
			return err
		}
		made := tokenFrom(row, false)
		made.Person, made.Secret.Text = token.Person, token.Secret.Text
		token = made
		return trail.changed(ctx, "", nil, new(token.object()))
	})
	return token, err
}

// RevokePersonalToken revokes the token of the ID: from now on nobody calls with it. What it
// did stays, and so do the person's sessions. It returns ErrNotFound if there is no such
// token that is not revoked.
func (s *Store) RevokePersonalToken(ctx context.Context, id uuid.UUID) error {
	return s.revoked(ctx, func(queries *db.Queries) (db.PersonalToken, error) { return queries.RevokePersonalToken(ctx, id) })
}

// RevokePersonalTokenOf does so with the token of the name that the person has.
func (s *Store) RevokePersonalTokenOf(ctx context.Context, person uuid.UUID, name string) error {
	return s.revoked(ctx, func(queries *db.Queries) (db.PersonalToken, error) {
		return queries.RevokePersonalTokenOf(ctx, db.RevokePersonalTokenOfParams{PersonID: person, Name: name})
	})
}

func (s *Store) revoked(ctx context.Context, revoke func(*db.Queries) (db.PersonalToken, error)) error {
	return s.audited(ctx, func(_ pgx.Tx, trail *trail) error {
		row, err := revoke(trail.queries)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return trail.changed(ctx, "", new(tokenFrom(row, false).object()), nil)
	})
}

func (t PersonalToken) object() object {
	return object{owner: t.Person.ID, kind: "tokens", name: t.Name, shown: struct {
		Role      string     `json:"role"`
		Begins    string     `json:"begins"`
		ExpiresAt *time.Time `json:"expires_at,omitempty"`
	}{t.role(), t.Secret.Begins, t.Secret.ExpiresAt}}
}

func tokenFrom(row db.PersonalToken, expired bool) PersonalToken {
	return PersonalToken{
		ID: row.ID, Person: Principal{ID: row.PersonID, Kind: v1.KindPerson}, Name: row.Name,
		Role: RoleNamed(string(row.Role)), Admin: row.Admin,
		Secret:    Secret{Begins: row.Begins, CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt, UsedAt: row.UsedAt, Expired: expired},
		CreatedAt: row.CreatedAt, RevokedAt: row.RevokedAt,
	}
}
