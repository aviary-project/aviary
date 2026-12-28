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

// Admin is the administrator who calls with a master key. The first migration
// adds it.
var Admin = Principal{ID: uuid.MustParse("00000000-0000-0000-0000-000000000001"), Kind: v1.KindAdmin, Name: "Administrator"}

// Limited reports whether the limits for one sender apply to the principal. They
// are to leave room for others, and not for Admin.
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

// SignIn is what a token of an identity provider tells of a person.
type SignIn struct {
	Identity
	// Username and Groups are the person's user name and groups there, and Name is
	// what clients show.
	Username, Name string
	Groups         []string
	Issued         time.Time
	// Member is the name of the members that are the user.
	Member string
	// Replaces is the issuer in whose place the token's is, or empty.
	Replaces string
}

// Person returns the principal whose token tells the sign-in, which it adds if there
// is none. What the token tells replaces what an earlier one did.
func (s *Store) Person(ctx context.Context, by SignIn) (Principal, error) {
	groups := append([]string{}, by.Groups...)
	for {
		row, err := s.queries.SignIn(ctx, db.SignInParams{
			Issuer: by.Issuer, Subject: by.Subject, Username: by.Username, Name: by.Name, Groups: groups, IssuedAt: by.Issued, Member: by.Member,
		})
		if !errors.Is(err, pgx.ErrNoRows) {
			return Principal{ID: row.ID, Kind: v1.KindPerson, Name: row.Name}, err
		}
		id, err := uuid.NewV7()
		if err != nil {
			return Principal{}, err
		}
		id, err = s.queries.AddPerson(ctx, db.AddPersonParams{
			Issuer: by.Issuer, Subject: by.Subject, ID: id, Username: by.Username, Name: by.Name, Groups: groups, IssuedAt: by.Issued,
			Member: by.Member, Replaces: by.Replaces,
		})
		if !errors.Is(err, pgx.ErrNoRows) {
			return Principal{ID: id, Kind: v1.KindPerson, Name: by.Name}, err
		}
		// Another request has added the person since. No one is ever removed.
	}
}

// Username is a user name at an identity provider.
type Username struct{ Issuer, Name string }

// PersonKnownAs returns who signed in last under one of the user names, or a zero
// principal if no one did.
func (h holdings) PersonKnownAs(ctx context.Context, any []Username) (Principal, error) {
	var issuers, usernames []string
	for _, one := range any {
		issuers, usernames = append(issuers, one.Issuer), append(usernames, one.Name)
	}
	row, err := h.queries.PersonKnownAs(ctx, db.PersonKnownAsParams{Issuers: issuers, Usernames: usernames})
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, nil
	}
	return Principal(row), err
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
