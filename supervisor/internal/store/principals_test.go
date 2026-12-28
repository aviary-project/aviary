package store_test

import (
	"testing"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store"
)

func TestPerson(t *testing.T) {
	t.Parallel()
	st := open(t)
	person := func(st supervisor, issuer, subject, name string) store.Principal {
		t.Helper()
		found, err := st.Person(ctx, store.Identity{Issuer: issuer, Subject: subject}, name)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	ada := person(st, "one", "ada", "Ada")
	if ada.ID == uuid.Nil || ada.Kind != v1.KindPerson || ada.Name != "Ada" {
		t.Errorf("a person met for the first time = %+v", ada)
	}
	// The same subject of another issuer is someone else.
	if other := person(st, "two", "ada", "Ada"); other.ID == ada.ID {
		t.Error("two issuers name one person")
	}
	// The name follows the person's token, and may be anything.
	for _, name := range []string{"Ada L.", "\x00Ada\x00 Lovelace"} {
		renamed := person(st.another(), "one", "ada", name)
		if found, err := st.Principals(ctx, ada.ID); err != nil || renamed.ID != ada.ID || found[ada.ID] != renamed {
			t.Errorf("the person named %q = %+v, read as %+v, %v", name, renamed, found, err)
		}
	}
}

// Several Supervisors can meet a person at the same time.
func TestPersonMetAtOnce(t *testing.T) {
	t.Parallel()
	st := open(t)
	supervisors := st.supervisors(8)
	met := make([]store.Principal, len(supervisors))
	atOnce(len(supervisors), func(i int) {
		var err error
		if met[i], err = supervisors[i].Person(ctx, store.Identity{Issuer: "one", Subject: "ada"}, "Ada"); err != nil {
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
