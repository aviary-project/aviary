package api

import (
	"testing"
	"time"

	"aviary/supervisor/internal/auth"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// A person is the same principal whenever they call, with the name of their latest
// token. The store is asked who they are only for a token that is newer than the last.
func TestPersonOf(t *testing.T) {
	t.Parallel()
	database := storetest.New(t)
	a := &api{store: storetest.Open(t, database)}
	at := func(minutes int) time.Time {
		return time.Unix(1_700_000_000, 0).Add(time.Duration(minutes) * time.Minute)
	}
	person := func(token auth.Caller, name string) store.Principal {
		t.Helper()
		token.Subject, token.Username, token.Name = "1", name, name
		found, err := a.personOf(t.Context(), token)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	ada := person(auth.Caller{Issuer: "one", Issued: at(0)}, "ada")
	if ada.Name != "ada" {
		t.Errorf("ada is %+v", ada)
	}
	renamed := person(auth.Caller{Issuer: "one", Issued: at(10)}, "ada.kim")
	if renamed.ID != ada.ID || renamed.Name != "ada.kim" {
		t.Errorf("ada is %+v, and with a newer token %+v", ada, renamed)
	}
	// The provider does not tell when it issued a token, but when each ends.
	kai := person(auth.Caller{Issuer: "two", Expiry: at(60)}, "kai")
	if kai.ID == ada.ID {
		t.Error("the same subject of another issuer is taken for ada")
	}
	kai = person(auth.Caller{Issuer: "two", Expiry: at(70)}, "kai.ito")
	if kai.Name != "kai.ito" {
		t.Errorf("kai with a newer token = %+v", kai)
	}
	storetest.Exec(t, database, "alter table identities rename to gone")
	for _, minutes := range []int{10, 0, 5} {
		if again := person(auth.Caller{Issuer: "one", Issued: at(minutes)}, "ada"); again != renamed {
			t.Errorf("ada with a token from before = %+v, want %+v", again, renamed)
		}
		if again := person(auth.Caller{Issuer: "two", Expiry: at(60 + minutes)}, "kai"); again != kai {
			t.Errorf("kai with a token from before = %+v, want %+v", again, kai)
		}
	}
}
