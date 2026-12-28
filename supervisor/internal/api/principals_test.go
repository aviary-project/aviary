package api

import (
	"testing"

	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// A person is the same principal whenever they call, and the store is asked who
// they are only once.
func TestPersonOf(t *testing.T) {
	t.Parallel()
	database := storetest.New(t)
	a := &api{store: storetest.Open(t, database)}
	person := func(issuer, subject string) store.Principal {
		t.Helper()
		found, err := a.personOf(t.Context(), auth.Caller{Issuer: issuer, Subject: subject})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	ada := person("one", "ada")
	// A token without a name is known by its subject.
	if ada.Name != "ada" {
		t.Errorf("ada is %+v", ada)
	}
	if namesake := person("two", "ada"); namesake.ID == ada.ID {
		t.Error("the same subject of another issuer is taken for ada")
	}
	storetest.Exec(t, database, "alter table identities rename to gone")
	if again := person("one", "ada"); again != ada {
		t.Errorf("ada is %+v, and then %+v", ada, again)
	}
}
