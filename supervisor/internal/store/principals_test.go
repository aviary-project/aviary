package store_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store"
)

// signingIn is a sign-in of the person at the issuer with a token that was issued so
// many seconds after the first.
func signingIn(issuer, subject, username string, after int, groups ...string) store.SignIn {
	return store.SignIn{
		Identity: store.Identity{Issuer: issuer, Subject: subject}, Username: username, Name: "The " + username, Groups: groups,
		Issued: time.Unix(1_700_000_000+int64(after), 0), Member: v1.Users + username,
	}
}

// met returns whom the sign-in is of.
func (s supervisor) met(by store.SignIn) store.Principal {
	s.t.Helper()
	person, err := s.Person(ctx, by)
	if err != nil {
		s.t.Fatal(err)
	}
	return person
}

func TestPerson(t *testing.T) {
	t.Parallel()
	st := open(t)
	ada := st.met(signingIn("one", "a", "ada", 0, "leads", "team"))
	if ada.ID == uuid.Nil || ada.Kind != v1.KindPerson || ada.Name != "The ada" {
		t.Errorf("a person met for the first time = %+v", ada)
	}
	// The same subject of another issuer is someone else, with the same user name too.
	if other := st.met(signingIn("two", "a", "ada", 0)); other.ID == ada.ID {
		t.Error("two issuers name one person")
	}
	kept := func(want string) {
		t.Helper()
		if got := rows(t, st.database, "select username || ' ' || groups::text from identities where issuer = 'one'"); got[0] != want {
			t.Errorf("the names of the person = %s, want %s", got[0], want)
		}
	}
	// A later token has the names from then on, in whatever order the tokens come.
	renamed := st.another().met(signingIn("one", "a", "ada.kim", 20, "team"))
	if found, err := st.Principals(ctx, ada.ID); err != nil || renamed.ID != ada.ID || renamed.Name != "The ada.kim" || found[ada.ID] != renamed {
		t.Errorf("the person with another name = %+v, read as %+v, %v", renamed, found, err)
	}
	kept("ada.kim {team}")
	for _, after := range []int{0, 10, 20} {
		if again := st.met(signingIn("one", "a", "ada", after, "leads", "team")); again != renamed {
			t.Errorf("the person of a token from before = %+v, want %+v", again, renamed)
		}
	}
	kept("ada.kim {team}")
	// A token without groups has none.
	st.met(signingIn("one", "a", "ada.kim", 30))
	kept("ada.kim {}")
}

// Several Supervisors can meet a person at the same time.
func TestPersonMetAtOnce(t *testing.T) {
	t.Parallel()
	st := open(t)
	supervisors := st.supervisors(8)
	met := make([]store.Principal, len(supervisors))
	atOnce(len(supervisors), func(i int) {
		var err error
		if met[i], err = supervisors[i].Person(ctx, signingIn("one", "a", "ada", 0)); err != nil {
			t.Error(err)
		}
	})
	for _, person := range met {
		if person != met[0] {
			t.Errorf("one person is %+v and %+v", met[0], person)
		}
	}
	if got := rows(t, st.database, "select count(*) from principals where kind = 'person'"); got[0] != "1" {
		t.Errorf("%s principals for one person", got[0])
	}
}

// At an issuer in place of another, whoever comes first with a user name is the person
// who had it last at that one, and only they.
func TestPersonOfAnIssuerInPlaceOfAnother(t *testing.T) {
	t.Parallel()
	st := open(t)
	before := st.met(signingIn("old", "1", "ada", 0))
	ada := st.met(signingIn("old", "2", "ada", 10))
	kai := st.met(signingIn("old", "3", "kai", 10))
	moved := func(subject, username string, after int) store.Principal {
		t.Helper()
		by := signingIn("new", subject, username, after)
		by.Replaces = "old"
		return st.met(by)
	}
	if again := moved("a", "ada", 20); again.ID != ada.ID {
		t.Errorf("ada is %+v at the new issuer, and was %+v", again, ada)
	}
	// She stays who she is, also with another user name.
	if again := moved("a", "ada.kim", 30); again.ID != ada.ID || again.Name != "The ada.kim" {
		t.Errorf("ada with another name is %+v, and was %+v", again, ada)
	}
	// Who gets her user name next is someone new.
	if next := moved("b", "ada", 40); next.ID == ada.ID || next.ID == before.ID {
		t.Errorf("the next ada is %+v, one of the earlier", next)
	}
	if someone := moved("c", "mia", 20); someone.ID == kai.ID || someone.ID == ada.ID {
		t.Errorf("someone new is %+v", someone)
	}
	// An issuer that is in place of none has only people of its own.
	if other := st.met(signingIn("third", "k", "kai", 20)); other.ID == kai.ID {
		t.Error("the user name alone made someone the person of another issuer")
	}
}

func TestPrincipals(t *testing.T) {
	t.Parallel()
	st := open(t)
	ada, unknown := st.person("ada"), uuid.New()
	found, err := st.Principals(ctx, ada, store.Admin.ID, uuid.Nil, ada, unknown)
	if err != nil || len(found) != 2 || found[ada].Name != "ada" || found[store.Admin.ID] != store.Admin {
		t.Errorf("Principals = %+v, %v, want ada and the administrator", found, err)
	}
	// The migration adds the administrator, whom sessions can name.
	if got := rows(t, st.database, "select kind || ' ' || name from principals where id = $1", store.Admin.ID); len(got) != 1 || got[0] != store.Admin.Kind+" "+store.Admin.Name {
		t.Errorf("the administrator is stored as %q", got)
	}
}
