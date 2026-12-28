package store

import (
	"context"
	"errors"
	"maps"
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
	// Kind is v1.KindPerson, v1.KindKey or v1.KindAdmin.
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

// PrincipalFor returns the principal of the ID, and of a person what the latest of their
// tokens told that one of the issuers gave, which is zero if none of them gave any.
func (s *Store) PrincipalFor(ctx context.Context, id uuid.UUID, issuers []string) (Principal, SignIn, error) {
	row, err := s.queries.GetPrincipalFor(ctx, db.GetPrincipalForParams{PrincipalID: id, Issuers: issuers})
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, SignIn{}, ErrNotFound
	}
	principal := Principal{ID: row.ID, Kind: row.Kind, Name: row.Name}
	if row.Issuer == "" {
		return principal, SignIn{}, err
	}
	return principal, SignIn{
		Identity: Identity{Issuer: row.Issuer, Subject: row.Subject}, Username: row.Username, Name: row.Name, Groups: row.Groups, Issued: row.IssuedAt,
	}, err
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

// Issuer is an identity provider, with the prefix with which the names of its users
// and groups begin in the installation.
type Issuer struct{ URL, Prefix string }

// apart returns the URLs and the prefixes of the issuers.
func apart(issuers []Issuer) (urls, prefixes []string) {
	for _, one := range issuers {
		urls, prefixes = append(urls, one.URL), append(prefixes, one.Prefix)
	}
	return urls, prefixes
}

// People are those who have signed in of some whom a space names: how many they are,
// when one of them was active last, and who was.
type People struct {
	Count    int
	ActiveAt time.Time
	Latest   []Principal
}

// PeopleOf returns who has signed in of those whom the members of the space are, or of
// only the member of the name if it is not empty: by the name of the member, and by the
// name of the role that they have, in which everyone counts once, by the greatest. Of
// each it returns the most who were active last.
func (s *Store) PeopleOf(ctx context.Context, space uuid.UUID, name string, most int, issuers []Issuer) (map[string]People, error) {
	urls, prefixes := apart(issuers)
	rows, err := s.queries.PeopleOf(ctx, db.PeopleOfParams{SpaceID: space, Name: name, Most: int32(most), Issuers: urls, Prefixes: prefixes})
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for _, row := range rows {
		ids = append(ids, row.Latest...)
	}
	principals, err := s.Principals(ctx, ids...)
	people := make(map[string]People, len(rows))
	for _, row := range rows {
		of := People{Count: int(row.People), ActiveAt: row.ActiveAt}
		for _, id := range row.Latest {
			of.Latest = append(of.Latest, principals[id])
		}
		people[row.Whose] = of
	}
	return people, err
}

// Candidate is a user or a group, by the name of a member, whom a space can have for
// one: the person, or how many people of the group have signed in, and the greatest role
// that the space gives them already, by the member of the name By.
type Candidate struct {
	Name   string
	Person Principal
	People int
	Role   Role
	By     string
}

// Candidates finds whom the space can have for members, by a part of their names, among
// those who have signed in and their groups: first the most of the users, and then the
// most of the groups.
func (s *Store) Candidates(ctx context.Context, space uuid.UUID, search string, most int, issuers []Issuer) ([]Candidate, error) {
	urls, prefixes := apart(issuers)
	people, err := s.queries.FindPeople(ctx, db.FindPeopleParams{SpaceID: space, Search: search, Most: int32(most), Issuers: urls, Prefixes: prefixes})
	if err != nil {
		return nil, err
	}
	groups, err := s.queries.FindGroups(ctx, db.FindGroupsParams{SpaceID: space, Search: search, Most: int32(most), Issuers: urls, Prefixes: prefixes})
	if err != nil {
		return nil, err
	}
	var found []Candidate
	for _, row := range people {
		found = append(found, Candidate{
			Name: v1.Users + row.Username, Person: Principal{ID: row.PrincipalID, Kind: v1.KindPerson, Name: row.Name}, Role: RoleNamed(row.Role), By: row.By,
		})
	}
	for _, row := range groups {
		group := Candidate{Name: v1.Groups + row.Name, People: int(row.People), Role: RoleNamed(row.Role)}
		if group.Role != NoRole {
			group.By = group.Name
		}
		found = append(found, group)
	}
	return found, nil
}

// Principals returns the principals with the IDs, by ID. uuid.Nil has none.
func (s *Store) Principals(ctx context.Context, ids ...uuid.UUID) (map[uuid.UUID]Principal, error) {
	found, unread := map[uuid.UUID]Principal{}, map[uuid.UUID]bool{}
	for _, id := range ids {
		switch id {
		case uuid.Nil:
		case Admin.ID:
			found[id] = Admin
		default:
			unread[id] = true
		}
	}
	if len(unread) == 0 {
		return found, nil
	}
	rows, err := s.queries.GetPrincipals(ctx, slices.Collect(maps.Keys(unread)))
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
