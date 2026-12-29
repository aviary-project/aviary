package store_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// roleOf returns the role that the space gives the caller.
func (s supervisor) roleOf(space store.Space, principal uuid.UUID, names ...string) string {
	s.t.Helper()
	caller := store.Caller{Principal: principal, Names: names}
	found, access, err := s.SpaceFor(ctx, space.Name, caller)
	if err != nil || found.ID != space.ID {
		s.t.Fatalf("the space %s = %+v, %v", space.Name, found, err)
	}
	// Each way to ask answers the same.
	alone, err := s.AccessIn(ctx, space.ID, caller)
	if err != nil {
		s.t.Fatal(err)
	}
	all, err := s.AccessOf(ctx, caller)
	if err != nil {
		s.t.Fatal(err)
	}
	if !alone.Is(access) || !all[space.ID].Is(access) {
		s.t.Errorf("the space gives %v %+v, %+v and %+v", names, access, alone, all[space.ID])
	}
	return access.Role.String()
}

func (s supervisor) member(space store.Space, name string, role store.Role, resource string) store.Member {
	s.t.Helper()
	return storetest.Put(s.t, s.Store, store.LockedSpace.PutMember, store.Member{Space: space.ID, Name: name, Role: role, Resource: resource})
}

// A caller has the greatest role that a space gives to them, by their user name or by
// one of their groups.
func TestRoles(t *testing.T) {
	t.Parallel()
	st := open(t)
	team, other := storetest.Space(t, st.Store, "team"), storetest.Space(t, st.Store, "other")
	ada := st.person("ada")
	is := func(space store.Space, want string, names ...string) {
		t.Helper()
		if role := st.roleOf(space, ada, names...); role != want {
			t.Errorf("the role of %v in %s = %q, want %q", names, space.Name, role, want)
		}
	}
	is(team, "", "users/ada", "groups/leads")
	st.member(team, "groups/leads", store.RoleOwner, "")
	st.member(team, "groups/team", store.RoleEditor, "")
	st.member(team, "users/ada", store.RoleUser, "")
	st.member(other, "groups/team", store.RoleUser, "")
	is(team, "owner", "users/ada", "groups/leads", "groups/team")
	is(team, "editor", "users/ada", "groups/team", "groups/none")
	is(team, "user", "users/ada")
	is(team, "", "users/leads", "groups/ada")
	is(other, "user", "users/ada", "groups/leads", "groups/team")
	is(other, "", "users/ada", "groups/leads")
	if err := st.LockSpace(storetest.ByAdmin(), "team", func(ctx context.Context, locked store.LockedSpace) error { return locked.Delete(ctx, team.ID) }); err != nil {
		t.Fatal(err)
	}
	if access, err := st.AccessIn(ctx, team.ID, store.Caller{Principal: ada, Names: []string{"users/ada"}}); err != nil || !access.Is(store.Access{}) {
		t.Errorf("what a deleted space gives = %+v, %v", access, err)
	}
}

// A member who was added by hand is the person who had the user name first from then
// on, and not whoever has it later. One that a resource declares is whoever has it.
func TestMembersArePeople(t *testing.T) {
	t.Parallel()
	st := open(t)
	team := storetest.Space(t, st.Store, "team")
	st.member(team, "users/ada", store.RoleEditor, "")
	st.member(team, "users/kai", store.RoleEditor, "kai")
	is := func(person store.Principal, username, want string) {
		t.Helper()
		if role := st.roleOf(team, person.ID, "users/"+username); role != want {
			t.Errorf("the role of %s, who is %s = %q, want %q", person.Name, username, role, want)
		}
	}
	first := st.met(signingIn("one", "1", "ada", 0))
	is(first, "ada", "editor")
	if member, err := st.Member(ctx, team.ID, "users/ada"); err != nil || member.Person != first {
		t.Errorf("the member = %+v, %v, want %+v", member, err, first)
	}
	// She keeps her role with another user name, and the next who has hers has none.
	first = st.met(signingIn("one", "1", "ada.kim", 10))
	next := st.met(signingIn("one", "2", "ada", 20))
	is(first, "ada.kim", "editor")
	is(next, "ada", "")

	kai := st.met(signingIn("one", "3", "kai", 0))
	is(kai, "kai", "editor")
	kai = st.met(signingIn("one", "3", "kai.ito", 10))
	is(kai, "kai.ito", "")
	is(st.met(signingIn("one", "4", "kai", 20)), "kai", "editor")

	// Someone who takes the name of a member that nobody has been yet is it, too.
	st.member(team, "users/mia", store.RoleUser, "")
	mia := st.met(signingIn("one", "5", "m", 0))
	is(mia, "m", "")
	mia = st.met(signingIn("one", "5", "mia", 10))
	is(mia, "mia", "user")
	if member, err := st.Member(ctx, team.ID, "users/mia"); err != nil || member.Person != mia {
		t.Errorf("the member = %+v, %v, want %+v", member, err, mia)
	}

	// Who signed in last under a name has it.
	for _, test := range []struct {
		any  []store.Username
		want uuid.UUID
	}{
		{[]store.Username{{Issuer: "one", Name: "ada"}}, next.ID},
		{[]store.Username{{Issuer: "two", Name: "ada"}, {Issuer: "one", Name: "ada.kim"}}, first.ID},
		{[]store.Username{{Issuer: "two", Name: "ada"}}, uuid.Nil},
		{nil, uuid.Nil},
	} {
		if person, err := st.PersonKnownAs(ctx, test.any); err != nil || person.ID != test.want {
			t.Errorf("the person known as %+v = %+v, %v, want %s", test.any, person, err, test.want)
		}
	}
}

// issuers are the identity providers of the tests, of which one has a prefix.
var issuers = []store.Issuer{{URL: "one"}, {URL: "two", Prefix: "Partner:"}}

// named returns the names of the people, in their order.
func named(people []store.Principal) string {
	var names []string
	for _, person := range people {
		names = append(names, person.Name)
	}
	return strings.Join(names, ", ")
}

// Of the members of a space, people are told of each by its name, and of each role, in
// which everyone counts once, by the greatest that they have.
func TestPeopleOfMembers(t *testing.T) {
	t.Parallel()
	st := open(t)
	team, other := storetest.Space(t, st.Store, "team"), storetest.Space(t, st.Store, "other")
	at := func(minutes int) time.Time {
		return time.Unix(1_700_000_000, 0).Add(time.Duration(minutes) * time.Minute)
	}
	signsIn := func(issuer, username string, minutes int, groups ...string) store.Principal {
		t.Helper()
		by := signingIn(issuer, username, username, 0, groups...)
		by.Name, by.Issued = username, at(minutes)
		return st.met(by)
	}
	ada := signsIn("one", "ada", 10, "leads", "everyone")
	signsIn("one", "ben", 30, "everyone")
	signsIn("one", "cho", 20, "leads", "everyone")
	signsIn("two", "dee", 40, "leads", "Everyone")
	signsIn("one", "eve", 50)

	storetest.Put(t, st.Store, store.LockedSpace.PutMember, store.Member{Space: team.ID, Name: "users/ada", Role: store.RoleOwner, Person: ada})
	st.member(team, "users/nobody", store.RoleEditor, "")
	st.member(team, "users/partner:dee", store.RoleUser, "dee")
	st.member(team, "groups/leads", store.RoleEditor, "")
	st.member(team, "groups/everyone", store.RoleUser, "")
	st.member(team, "groups/Partner:Everyone", store.RoleUser, "")
	st.member(team, "groups/none", store.RoleUser, "")
	st.member(other, "users/eve", store.RoleOwner, "")

	told := func(name string, most int) []string {
		t.Helper()
		people, err := st.PeopleOf(ctx, team.ID, name, most, issuers)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for whose, of := range people {
			minutes := int(of.ActiveAt.Sub(at(0)).Minutes())
			lines = append(lines, fmt.Sprintf("%s: %d, %d, %s", whose, of.Count, minutes, named(of.Latest)))
		}
		slices.Sort(lines)
		return lines
	}
	same(t, "the people of the members", told("", 2), []string{
		"editor: 1, 20, cho",
		"groups/Partner:Everyone: 1, 40, dee",
		"groups/everyone: 3, 30, ben, cho",
		"groups/leads: 2, 20, cho, ada",
		"owner: 1, 10, ada",
		"user: 2, 40, dee, ben",
		"users/ada: 1, 10, ada",
		"users/partner:dee: 1, 40, dee",
	})
	same(t, "the people of one member", told("groups/everyone", 5), []string{"groups/everyone: 3, 30, ben, cho, ada", "user: 3, 30, ben, cho, ada"})

	owners, err := st.Owners(ctx, team.ID, other.ID)
	if err != nil || len(owners) != 2 || len(owners[team.ID]) != 1 || owners[team.ID][0].Person != ada || owners[other.ID][0].Name != "users/eve" {
		t.Errorf("the owners = %+v, %v", owners, err)
	}
}

// Whom a space can have for members is found by a part of their names among those who
// have signed in, with the role that they have there already.
func TestCandidates(t *testing.T) {
	t.Parallel()
	st := open(t)
	team := storetest.Space(t, st.Store, "team")
	signsIn := func(issuer, username, name string, after int, groups ...string) store.Principal {
		t.Helper()
		by := signingIn(issuer, username, username, after, groups...)
		by.Name = name
		return st.met(by)
	}
	signsIn("one", "hana.yoon", "Hana Yoon", 0, "oncall", "change-advisory")
	signsIn("one", "jiwoo.han", "Jiwoo", 20, "oncall")
	signsIn("two", "han", "Han 100%", 10, "Change")
	ada := signsIn("one", "ada", "Ada Kim", 30, "change-advisory", "oncall")
	storetest.Put(t, st.Store, store.LockedSpace.PutMember, store.Member{Space: team.ID, Name: "users/ada", Role: store.RoleUser, Person: ada})
	st.member(team, "groups/oncall", store.RoleEditor, "")
	st.member(team, "users/jiwoo.han", store.RoleEditor, "jiwoo")

	for search, want := range map[string][]string{
		"HAN": {
			"users/partner:han, Han 100%, 0, , ", "users/hana.yoon, Hana Yoon, 0, editor, groups/oncall", "users/jiwoo.han, Jiwoo, 0, editor, users/jiwoo.han",
			"groups/change-advisory, , 2, , ", "groups/Partner:Change, , 1, , ",
		},
		"ada k":    {"users/ada, Ada Kim, 0, editor, groups/oncall"},
		"oncall":   {"groups/oncall, , 3, editor, groups/oncall"},
		"partner:": {"users/partner:han, Han 100%, 0, , ", "groups/Partner:Change, , 1, , "},
		"%":        {"users/partner:han, Han 100%, 0, , "},
		"nobody":   nil,
	} {
		found, err := st.Candidates(ctx, team.ID, search, 5, issuers)
		if err != nil {
			t.Fatal(err)
		}
		var told []string
		for _, one := range found {
			told = append(told, fmt.Sprintf("%s, %s, %d, %s, %s", one.Name, one.Person.Name, one.People, one.Role, one.By))
		}
		same(t, "who is found by "+search, told, want)
	}
	if found, err := st.Candidates(ctx, team.ID, "", 1, issuers); err != nil || len(found) != 2 || found[0].Name != "users/ada" || found[1].Name != "groups/oncall" {
		t.Errorf("who is found by nothing = %+v, %v, want who was active last and the greatest group", found, err)
	}
	if found, err := st.Candidates(ctx, team.ID, "han", 5, issuers[:1]); err != nil || len(found) != 3 {
		t.Errorf("who is found of one issuer = %+v, %v", found, err)
	}

	// A user name finds whoever has it now, as it would add them, and not who had it before.
	who := func(search string) string {
		t.Helper()
		found, err := st.Candidates(ctx, team.ID, search, 5, issuers[:1])
		if err != nil {
			t.Fatal(err)
		}
		var told []string
		for _, one := range found {
			told = append(told, one.Name+" "+one.Person.Name)
		}
		return strings.Join(told, ", ")
	}
	was, is := signingIn("one", "s-1", "sofia", 0), signingIn("one", "s-2", "sofia", 5)
	was.Name, is.Name = "Sofia Rossi", "Sofia Lind"
	st.met(was)
	st.met(is)
	if got := who("rossi") + "; " + who("sofia"); got != "; users/sofia Sofia Lind" {
		t.Errorf("who has had the user name sofia = %q", got)
	}
	was.Username, was.Issued = "s.rossi", is.Issued.Add(time.Minute)
	st.met(was)
	if got := who("rossi"); got != "users/s.rossi Sofia Rossi" {
		t.Errorf("Sofia Rossi with another user name = %q", got)
	}
}
