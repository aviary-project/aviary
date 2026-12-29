package api

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store"
)

// members are the people, services and groups with a role in a space. Its owners
// decide who they are.
var members = held[store.Member, v1.Member]{
	at: "members", resource: "Member", reads: run, changes: run, named: "{kind}/{name}", nameOf: memberIn,
	names: func(string) error { return nil },
	one: func(from holdings, ctx context.Context, space store.Space, name string) (store.Member, error) {
		return from.Member(ctx, space.ID, name)
	},
	all: func(from holdings, ctx context.Context, space store.Space) ([]store.Member, error) {
		return from.Members(ctx, space.ID)
	},
	facts: func(member store.Member) (time.Time, bool) { return member.UpdatedAt, member.Resource != "" },
	given: memberOf, check: spaces.Rules.CheckMember, settle: (*api).settleMember,
	put: store.LockedSpace.PutMember, drop: store.LockedSpace.DeleteMember,
	shown: (*api).memberShown, lists: (*api).listMembers,
}

const (
	// faces is how many people a list has at most of each group and each role, and
	// alone of a group by itself.
	faces, alone = 5, 100
	// maxCandidates is how many users and how many groups a search finds at most.
	maxCandidates = 8
)

// memberIn returns the name of the member that the path names.
func memberIn(r *http.Request) (string, error) {
	switch name := r.PathValue("name"); r.PathValue("kind") + "/" {
	case v1.Users:
		return spaces.MemberName(name, "")
	case v1.Groups:
		return spaces.MemberName("", name)
	}
	return "", errNotFound
}

// memberOf returns the member that a request gives for the name in the space, and as its
// person whom the request means, if it says so.
func memberOf(_ *api, request v1.Member, space store.Space, name string, _ *store.Member) (store.Member, error) {
	given := store.Member{Space: space.ID, Name: name, Role: store.RoleNamed(request.Role)}
	if request.User != "" || request.Group != "" {
		if named, err := spaces.MemberName(request.User, request.Group); err != nil || named != name {
			return given, invalid("user and group cannot change: the path names the one or the other")
		}
	}
	if request.Person != nil {
		id, err := uuid.Parse(request.Person.ID)
		if err != nil {
			return given, invalid("the id of person must be a UUID")
		}
		given.Person.ID = id
	}
	return given, nil
}

// settleMember has a user who has signed in be the member as that person, whoever has
// the name later and whatever changes of the member, and keeps an owner in the space.
func (a *api) settleMember(ctx context.Context, from holdings, had, given *store.Member) error {
	if had != nil && had.Role == store.RoleOwner && (given == nil || given.Role != store.RoleOwner) {
		if err := a.keepsAnOwner(ctx, from, *had); err != nil {
			return err
		}
	}
	if given == nil {
		return nil
	}
	meant := given.Person.ID
	given.Person = store.Principal{}
	if had != nil {
		given.Person = had.Person
	}
	if username, isUser := strings.CutPrefix(given.Name, v1.Users); isUser && a.signingIn() {
		person, err := from.PersonKnownAs(ctx, each(a.callers.People.Known(username), func(known auth.Known) store.Username { return store.Username(known) }))
		if err != nil {
			return err
		}
		if given.Person.ID != uuid.Nil && given.Person.ID != person.ID {
			return anotherPerson("the member is " + given.Person.Name + ", who had the user name before: remove the member first to add whoever has it now")
		}
		given.Person = person
	}
	if meant != uuid.Nil && meant != given.Person.ID {
		return anotherPerson("the user name belongs to " + cmp.Or(given.Person.Name, "nobody") + " now")
	}
	return nil
}

// anotherPerson refuses to have a user be a member who is not whom the request means.
func anotherPerson(why string) error {
	return refusal(http.StatusConflict, "another_person", why)
}

var errLastOwner = refusal(http.StatusForbidden, "forbidden", "only an administrator can remove the last owner")

// keepsAnOwner refuses to take the space its last owner, but for administrators.
func (a *api) keepsAnOwner(ctx context.Context, from holdings, last store.Member) error {
	if callerOf(ctx).admin {
		return nil
	}
	all, err := from.Members(ctx, last.Space)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(all, func(other store.Member) bool { return other.Role == store.RoleOwner && other.Name != last.Name }) {
		return nil
	}
	return errLastOwner
}

// issuers returns the identity providers of those who sign in, if they do.
func (a *api) issuers() []store.Issuer {
	if !a.signingIn() {
		return nil
	}
	return each(a.callers.People.Issuers(), func(issuer auth.Issuer) store.Issuer { return store.Issuer{URL: issuer.URL, Prefix: issuer.Prefix} })
}

// listMembers lists all the members of the space, and the people with each role.
func (a *api) listMembers(ctx context.Context, space store.Space, all []store.Member) (any, error) {
	people, err := a.store.PeopleOf(ctx, space.ID, "", faces, a.issuers())
	if err != nil {
		return nil, err
	}
	shown, err := a.membersWith(ctx, space, all, people)
	if err != nil {
		return nil, err
	}
	roles := map[string]v1.People{}
	for role := store.RoleUser; role <= store.RoleOwner; role++ {
		roles[role.String()] = peopleShown(people[role.String()])
	}
	for _, member := range shown {
		if member.User != "" && member.Person == nil {
			role := roles[member.Role]
			role.Count++
			roles[member.Role] = role
		}
	}
	return v1.Members{Members: shown, Roles: roles}, nil
}

// memberShown returns the one member of the space as responses show it, and of a user by
// what else they have a role.
func (a *api) memberShown(ctx context.Context, space store.Space, one []store.Member) ([]v1.Member, error) {
	people, err := a.store.PeopleOf(ctx, space.ID, one[0].Name, alone, a.issuers())
	if err != nil {
		return nil, err
	}
	shown, err := a.membersWith(ctx, space, one, people)
	if err == nil && shown[0].User != "" && len(people[one[0].Name].Latest) > 0 {
		shown[0].Also, err = a.givenBeside(ctx, one[0], people[one[0].Name].Latest[0].ID)
	}
	return shown, err
}

// givenBeside returns the greatest role that the space of the member gives the person by
// another, or nil if none does.
func (a *api) givenBeside(ctx context.Context, member store.Member, who uuid.UUID) (*v1.Grant, error) {
	_, person, err := a.signedInLast(ctx, who)
	if err != nil || person == nil {
		return nil, err
	}
	given, err := a.store.GivenBy(ctx, member.Space, store.Caller{Principal: who, Names: person.Names()})
	for _, by := range given {
		if by.Name != member.Name {
			return &v1.Grant{Role: by.Role.String(), By: by.Name}, err
		}
	}
	return nil, err
}

// membersWith returns the members of the space as responses show them, with the people
// whom they are, by their names.
func (a *api) membersWith(ctx context.Context, space store.Space, all []store.Member, people map[string]store.People) ([]v1.Member, error) {
	added, err := a.principalsShown(ctx, each(all, func(member store.Member) uuid.UUID { return member.AddedBy })...)
	return each(all, func(member store.Member) v1.Member {
		shown := v1.Member{
			Who: whoIs(member.Name, member.Person), Role: member.Role.String(), Declared: member.Resource != "" && space.Declared, AddedBy: added[member.AddedBy],
			CreatedAt: member.CreatedAt, UpdatedAt: member.UpdatedAt,
		}
		of, some := people[member.Name]
		if some {
			shown.ActiveAt = &of.ActiveAt
		}
		switch {
		case shown.Group != "":
			theirs := peopleShown(of)
			shown.People = &theirs
		case some && shown.Person == nil:
			// Whoever has the user name now.
			shown.Person = of.Latest[0].Shown()
		}
		return shown
	}), err
}

// whoIs returns the user or the group with the name of a member. person is zero unless
// it is known who the user is.
func whoIs(name string, person store.Principal) v1.Who {
	if user, is := strings.CutPrefix(name, v1.Users); is {
		return v1.Who{User: user, Person: person.Shown()}
	}
	return v1.Who{Group: strings.TrimPrefix(name, v1.Groups)}
}

func peopleShown(people store.People) v1.People {
	return v1.People{Count: people.Count, Latest: each(people.Latest, func(person store.Principal) v1.Principal { return *person.Shown() })}
}

// candidates finds whom the space can have for members, by a part of their names, among
// those who have signed in to the installation and their groups.
func (a *api) candidates(w http.ResponseWriter, r *http.Request) error {
	space, err := a.spaceAs(r, run)
	if err != nil {
		return err
	}
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	if !utf8.ValidString(search) || strings.ContainsRune(search, 0) {
		return invalid("q must be UTF-8 text without a null character")
	}
	var found []store.Candidate
	if a.signingIn() {
		if found, err = a.store.Candidates(r.Context(), space.ID, search, maxCandidates, a.issuers()); err != nil {
			return err
		}
	}
	respond(w, http.StatusOK, v1.Candidates{Candidates: each(found, func(one store.Candidate) v1.Candidate {
		return v1.Candidate{Who: whoIs(one.Name, one.Person), People: one.People, Role: one.Role.String(), By: one.By}
	})})
	return nil
}
