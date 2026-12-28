package store

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store/internal/db"
)

// Principal is who calls the API. It owns sessions, sends their turns and
// cancels them, and stays the same whatever it calls with. What is stored of
// each names it by its ID, which is uuid.Nil for no one.
type Principal struct {
	ID uuid.UUID
	// Kind is v1.KindPerson or v1.KindAdmin.
	Kind string
	// Name is what clients show.
	Name string
}

// Admin is the administrator who calls where no one signs in. The first
// migration adds it.
var Admin = Principal{ID: uuid.MustParse("00000000-0000-0000-0000-000000000001"), Kind: v1.KindAdmin, Name: "Administrator"}

// Limited reports whether the limits for one sender apply to the principal.
// They are to leave room for others, of whom an installation where no one
// signs in knows none.
func Limited(principal uuid.UUID) bool {
	return principal != Admin.ID
}

// Shown returns the principal as clients are told of it, or nil for no one.
func (p Principal) Shown() *v1.Principal {
	if p.ID == uuid.Nil {
		return nil
	}
	return &v1.Principal{ID: p.ID.String(), Kind: p.Kind, Name: p.Name}
}

// Identity is by what an identity provider knows a person or a service: the
// issuer of its tokens, and its subject there.
type Identity struct {
	Issuer, Subject string
}

// Person returns the principal of the identity, which it adds if there is none,
// with the name from now on.
func (s *Store) Person(ctx context.Context, who Identity, name string) (Principal, error) {
	name = strings.ReplaceAll(name, "\x00", "")
	for {
		row, err := s.queries.FindPerson(ctx, db.FindPersonParams{Issuer: who.Issuer, Subject: who.Subject})
		if err == nil {
			if row.Name != name {
				err = s.queries.RenamePrincipal(ctx, db.RenamePrincipalParams{ID: row.ID, Name: name})
			}
			return Principal{ID: row.ID, Kind: v1.KindPerson, Name: name}, err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Principal{}, err
		}
		id, err := uuid.NewV7()
		if err != nil {
			return Principal{}, err
		}
		added, err := s.queries.AddPerson(ctx, db.AddPersonParams{Issuer: who.Issuer, Subject: who.Subject, ID: id, Name: name})
		if err != nil {
			return Principal{}, err
		}
		if added != 0 {
			return Principal{ID: id, Kind: v1.KindPerson, Name: name}, nil
		}
		// Another request has added the person since. No one is ever removed.
	}
}

// Principals returns the principals with the IDs, by ID. uuid.Nil has none.
func (s *Store) Principals(ctx context.Context, ids ...uuid.UUID) (map[uuid.UUID]Principal, error) {
	found := map[uuid.UUID]Principal{}
	var unread []uuid.UUID
	for _, id := range ids {
		switch {
		case id == Admin.ID:
			found[id] = Admin
		case id != uuid.Nil && !slices.Contains(unread, id):
			unread = append(unread, id)
		}
	}
	if len(unread) == 0 {
		return found, nil
	}
	rows, err := s.queries.GetPrincipals(ctx, unread)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		found[row.ID] = Principal(row)
	}
	return found, nil
}

// TokenPlace is where the principal's token is kept: a token that was sealed
// for it opens only there.
func TokenPlace(principal uuid.UUID) string {
	return "tokens/" + principal.String()
}
