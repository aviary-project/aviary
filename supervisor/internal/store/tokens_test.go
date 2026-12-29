package store_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// A person's tokens are known by their hashes, each has a name of its own, and what is done
// to them is told by nobody's space.
func TestPersonalTokens(t *testing.T) {
	t.Parallel()
	st := open(t)
	ada, bob := storetest.Person(t, st.Store, "ada"), storetest.Person(t, st.Store, "bob")
	as := store.WithAuthor(ctx, store.Author{Principal: ada})
	add := func(whose store.Principal, name string, after time.Duration) (store.PersonalToken, error) {
		return st.AddPersonalToken(as, store.PersonalToken{Person: whose, Name: name, Role: store.RoleEditor, Secret: secretOf(whose.Name+"-"+name, after)})
	}
	made, err := add(ada, "laptop", 0)
	if err != nil || made.Secret.Text != "ada-laptop" || made.Person != ada || made.Role != store.RoleEditor {
		t.Fatalf("the token that was added = %+v, %v", made, err)
	}
	if _, err := add(ada, "laptop", time.Hour); !errors.Is(err, store.ErrTokenExists) {
		t.Errorf("another of the name: %v", err)
	}
	if _, err := add(bob, "laptop", time.Hour); err != nil {
		t.Errorf("one of the name for someone else: %v", err)
	}
	if _, err := add(ada, "old", -time.Hour); err != nil {
		t.Fatal(err)
	}
	for hash, want := range map[string]error{"ada-laptop": nil, "bob-laptop": nil, "ada-old": nil, "none": store.ErrNotFound} {
		used, err := st.UsePersonalToken(ctx, []byte(hash))
		if !errors.Is(err, want) || used.Secret.Expired != (hash == "ada-old") || used.RevokedAt != nil {
			t.Errorf("the token %s = %+v, %v", hash, used, err)
		}
	}
	names := func(tokens []store.PersonalToken, err error) (names []string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, token := range tokens {
			name := token.Person.Name + "/" + token.Name
			if token.Paused {
				name += " paused"
			}
			names = append(names, name)
		}
		return names
	}
	if got := names(st.PersonalTokens(ctx, ada.ID)); !slices.Equal(got, []string{"/laptop", "/old"}) {
		t.Errorf("Ada's tokens = %q", got)
	}
	storetest.Exec(t, st.database, "update identities set issued_at = now() - interval '2 days' where subject = 'bob'")
	issuers := []string{"https://idp.example.com"}
	for search, want := range map[string][]string{
		"": {"ada/old", "bob/laptop paused", "ada/laptop"}, "LAP": {"bob/laptop paused", "ada/laptop"}, "Bob": {"bob/laptop paused"}, "ada-": {"ada/old", "ada/laptop"}, "none": nil,
	} {
		if got := names(st.FindPersonalTokens(ctx, search, uuid.Max, 10, issuers, 24*time.Hour)); !slices.Equal(got, want) {
			t.Errorf("the tokens with %q = %q, want %q", search, got, want)
		}
	}
	if got := names(st.FindPersonalTokens(ctx, "laptop", uuid.Max, 10, nil, 24*time.Hour)); !slices.Equal(got, []string{"bob/laptop paused", "ada/laptop paused"}) {
		t.Errorf("the tokens of people whose provider is gone = %q", got)
	}

	if err := st.RevokePersonalTokenOf(as, bob.ID, "old"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("revoke a token of someone else by its name: %v", err)
	}
	bobs, err := st.UsePersonalToken(ctx, []byte("bob-laptop"))
	if err := errors.Join(err, st.RevokePersonalTokenOf(as, ada.ID, "laptop"), st.RevokePersonalToken(as, bobs.ID)); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokePersonalToken(as, made.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("revoke a token again: %v", err)
	}
	if used, err := st.UsePersonalToken(ctx, []byte("ada-laptop")); err != nil || used.RevokedAt == nil {
		t.Errorf("a revoked token = %+v, %v", used, err)
	}
	if _, err := add(ada, "laptop", 0); err == nil {
		t.Error("a token has the hash of another")
	}
	entries, _, err := st.Audit(ctx, store.AuditListing{Kinds: []string{"tokens"}, Before: uuid.Max, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	for _, entry := range slices.Backward(entries) {
		told = append(told, entry.Action+" "+map[uuid.UUID]string{ada.ID: "ada", bob.ID: "bob"}[entry.Owner]+"/"+entry.Name+entry.Space)
		if text := fmt.Sprintf("%s %s", entry.Before, entry.After); strings.Contains(text, "-laptop") || strings.Contains(text, "-old") {
			t.Errorf("the audit log tells the secret: %s", text)
		}
	}
	if want := []string{"create ada/laptop", "create bob/laptop", "create ada/old", "delete ada/laptop", "delete bob/laptop"}; !slices.Equal(told, want) {
		t.Errorf("the audit log tells %q, want %q", told, want)
	}
}

// A person has ten tokens at most that are not revoked, also if they add more at once. One
// that has expired is still there to revoke, and counts.
func TestMostPersonalTokens(t *testing.T) {
	t.Parallel()
	st := open(t)
	ada, bob := storetest.Person(t, st.Store, "ada"), storetest.Person(t, st.Store, "bob")
	add := func(whose store.Principal, name string, after time.Duration) error {
		_, err := st.AddPersonalToken(store.WithAuthor(ctx, store.Author{Principal: whose}), store.PersonalToken{
			Person: whose, Name: name, Role: store.RoleUser, Secret: secretOf(whose.Name+"-"+name, after),
		})
		return err
	}
	if err := add(ada, "old", -time.Hour); err != nil {
		t.Fatal(err)
	}
	var made atomic.Int32
	atOnce(12, func(i int) {
		if err := add(ada, fmt.Sprintf("script-%d", i), 0); err == nil {
			made.Add(1)
		} else if !errors.Is(err, store.ErrTokensFull) {
			t.Error(err)
		}
	})
	if made.Load() != 9 {
		t.Errorf("%d tokens were added beside one, want 9", made.Load())
	}
	if err := add(bob, "laptop", 0); err != nil {
		t.Errorf("the first token of someone else: %v", err)
	}
	if err := st.RevokePersonalTokenOf(storetest.ByAdmin(), ada.ID, "old"); err != nil {
		t.Fatal(err)
	}
	if err := add(ada, "next", 0); err != nil {
		t.Errorf("add one once one is revoked: %v", err)
	}
	if err := add(ada, "one-more", 0); !errors.Is(err, store.ErrTokensFull) {
		t.Errorf("add another after that: %v, want ErrTokensFull", err)
	}
}
