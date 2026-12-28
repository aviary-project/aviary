package store_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// roleOf returns the role that the space gives the caller.
func (s supervisor) roleOf(space store.Space, principal uuid.UUID, names ...string) string {
	s.t.Helper()
	caller := store.Caller{Principal: principal, Names: names}
	found, role, err := s.SpaceFor(ctx, space.Name, caller)
	if err != nil || found.ID != space.ID {
		s.t.Fatalf("the space %s = %+v, %v", space.Name, found, err)
	}
	// Each way to ask answers the same.
	alone, err := s.RoleIn(ctx, space.ID, caller)
	if err != nil {
		s.t.Fatal(err)
	}
	all, err := s.RolesOf(ctx, caller)
	if err != nil {
		s.t.Fatal(err)
	}
	if alone != role || all[space.ID] != role {
		s.t.Errorf("the role of %v = %q, %q and %q", names, role, alone, all[space.ID])
	}
	return role.String()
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
	if role, err := st.RoleIn(ctx, team.ID, store.Caller{Principal: ada, Names: []string{"users/ada"}}); err != nil || role != store.NoRole {
		t.Errorf("the role in a deleted space = %q, %v", role, err)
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
