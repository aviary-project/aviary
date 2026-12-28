package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
	"aviary/supervisor/internal/turnrecord"
)

// secretOf returns a secret for a key, whose hash is the text, and which expires after
// the time, or never if it is zero.
func secretOf(text string, after time.Duration) store.KeySecret {
	secret := store.KeySecret{Hash: []byte(text), Secret: text, Begins: text[:min(4, len(text))]}
	if after != 0 {
		secret.ExpiresAt = new(time.Now().Add(after).Truncate(time.Second))
	}
	return secret
}

// key makes a key of the space with the secret of its own name, or changes the one that
// there is.
func (s supervisor) key(key store.Key) store.Key {
	s.t.Helper()
	if key.Space == uuid.Nil {
		key.Space = s.space
	}
	if key.Role == store.NoRole {
		key.Role = store.RoleUser
	}
	if key.Secrets == nil {
		key.Secrets = []store.KeySecret{secretOf(key.Name, 0)}
	}
	return storetest.Put(s.t, s.Store, store.LockedSpace.PutKey, key)
}

func (s supervisor) rotate(name string, secret store.KeySecret, endNow bool) (key store.Key) {
	s.t.Helper()
	if err := s.LockSpace(storetest.ByAdmin(), "default", func(ctx context.Context, locked store.LockedSpace) (err error) {
		key, err = locked.RotateKey(ctx, s.space, name, secret, endNow)
		return err
	}); err != nil {
		s.t.Fatal(err)
	}
	return key
}

// taken returns which of the secrets a key calls with, with its name.
func (s supervisor) taken(secrets ...string) []string {
	s.t.Helper()
	var taken []string
	for _, secret := range secrets {
		key, err := s.UseKey(ctx, []byte(secret))
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			s.t.Fatal(err)
		}
		if key.RevokedAt == nil && !key.Secrets[0].Expired {
			taken = append(taken, secret+" "+key.SpaceName+"/"+key.Name)
		}
	}
	return taken
}

// A key keeps who it is while its secret changes. A secret that was replaced is taken for
// a while, unless it ends at once, and a key whose secret has expired comes back with
// another. A revoked key leaves its name to another, who is somebody else.
func TestKeys(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent := st.agentOf("opencode")
	made := st.key(store.Key{Name: "slack-bot", Agents: []string{agent.Name}, Secrets: []store.KeySecret{secretOf("one", time.Hour)}})
	if made.Secrets[0].Secret != "one" || made.CreatedBy != store.Admin || made.Principal() != (store.Principal{ID: made.ID, Kind: v1.KindKey, Name: "slack-bot"}) {
		t.Errorf("the key that was made = %+v", made)
	}
	if who, err := st.Principals(ctx, made.ID); err != nil || who[made.ID] != made.Principal() {
		t.Errorf("the principal that the key is = %+v, %v", who, err)
	}
	st.key(store.Key{Name: "slack-bot", Role: store.RoleEditor, MaxActiveSessions: 3, Secrets: []store.KeySecret{secretOf("never", 0)}})
	same(t, "after a change", st.taken("one", "never"), []string{"one default/slack-bot"})

	second := st.rotate("slack-bot", secretOf("two", 48*time.Hour), false)
	if second.ID != made.ID || second.Secrets[0].Secret != "two" || len(second.Secrets) != 2 || !second.Secrets[1].ExpiresAt.Equal(*made.Secrets[0].ExpiresAt) {
		t.Errorf("the key that was rotated = %+v", second)
	}
	third := st.rotate("slack-bot", secretOf("three", 0), false)
	if left := time.Until(*third.Secrets[1].ExpiresAt); len(third.Secrets) != 3 || left < 23*time.Hour || left > 24*time.Hour {
		t.Errorf("the key that was rotated again = %+v", third)
	}
	same(t, "after two rotations", st.taken("one", "two", "three"), []string{"one default/slack-bot", "two default/slack-bot", "three default/slack-bot"})
	storetest.Exec(t, st.database, "update key_secrets set expires_at = now() - interval '1 second' where hash = 'one'")
	same(t, "after the first has expired", st.taken("one", "two", "three"), []string{"two default/slack-bot", "three default/slack-bot"})
	st.rotate("slack-bot", secretOf("four", 0), true)
	same(t, "after a rotation that ends the others", st.taken("one", "two", "three", "four"), []string{"four default/slack-bot"})
	storetest.Exec(t, st.database, "update key_secrets set expires_at = now() - interval '1 second'")
	same(t, "after all have expired", st.taken("four"), nil)
	if listed, err := st.Keys(ctx, st.space); err != nil || len(listed) != 1 || !listed[0].Secrets[0].Expired {
		t.Errorf("the keys of the space = %+v, %v", listed, err)
	}
	st.rotate("slack-bot", secretOf("five", 0), false)
	same(t, "after a key has come back", st.taken("four", "five"), []string{"five default/slack-bot"})

	storetest.Drop(t, st.Store, store.LockedSpace.RevokeKey, st.space, "slack-bot")
	storetest.Drop(t, st.Store, store.LockedSpace.RevokeKey, st.space, "slack-bot")
	same(t, "after it is revoked", st.taken("five"), nil)
	if used, err := st.UseKey(ctx, []byte("five")); err != nil || used.RevokedAt == nil || used.Name != "slack-bot" {
		t.Errorf("the revoked key = %+v, %v", used, err)
	}
	if _, err := st.Key(ctx, st.space, "slack-bot"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the revoked key is found: %v", err)
	}
	if another := st.key(store.Key{Name: "slack-bot", Secrets: []store.KeySecret{secretOf("six", 0)}}); another.ID == made.ID {
		t.Error("the next key of the name is the one before")
	}

	entries, _ := st.audit(store.AuditListing{Kinds: []string{"keys"}, Before: uuid.Max})
	var texts []string
	for _, text := range told(entries) {
		if strings.Contains(text, "Secret") || strings.Contains(text, `"secret"`) || strings.Contains(text, "used_at") {
			t.Errorf("the audit log tells %s", text)
		}
		texts = append(texts, strings.Join(strings.Fields(text)[:3], " "))
	}
	same(t, "what the audit log tells", texts, []string{
		"admin create keys/slack-bot", "admin update keys/slack-bot", "admin update keys/slack-bot", "admin update keys/slack-bot",
		"admin update keys/slack-bot", "admin update keys/slack-bot", "admin delete keys/slack-bot", "admin create keys/slack-bot",
	})
	if change := told(entries)[1]; !strings.HasSuffix(change, `{"agents":["`+agent.Name+`"],"role":"user"} {"max_active_sessions":3,"role":"editor"}`) {
		t.Errorf("the audit log tells of the change: %s", change)
	}
	if rotation := told(entries)[4]; !strings.Contains(rotation, `"begins":"thre"`) || !strings.Contains(rotation, `"begins":"four"`) {
		t.Errorf("the audit log tells of a rotation: %s", rotation)
	}
}

// When a key was used is known to the minute, and only of one that was taken.
func TestUseOfKeys(t *testing.T) {
	t.Parallel()
	st := open(t)
	st.key(store.Key{Name: "bot"})
	used := func() *time.Time {
		t.Helper()
		key, err := st.Key(ctx, st.space, "bot")
		if err != nil {
			t.Fatal(err)
		}
		return key.Secrets[0].UsedAt
	}
	if at := used(); at != nil {
		t.Errorf("a new key was used at %s", at)
	}
	st.taken("bot")
	first := used()
	st.taken("bot")
	if second := used(); first == nil || !second.Equal(*first) {
		t.Errorf("a key was used at %v and %v within a minute", first, second)
	}
	storetest.Exec(t, st.database, "update key_secrets set used_at = used_at - interval '2 minutes'")
	st.taken("bot")
	if at := used(); time.Since(*at) > time.Minute {
		t.Errorf("the key was used last at %s", at)
	}
	storetest.Exec(t, st.database, "update key_secrets set used_at = null, expires_at = now()")
	st.taken("bot")
	if at := used(); at != nil {
		t.Errorf("a secret that has expired was used at %s", at)
	}
}

// Whoever looks for a key finds it by its name or by how its secret begins, in any space.
func TestFindKeys(t *testing.T) {
	t.Parallel()
	st := open(t)
	team := storetest.Space(t, st.Store, "team").ID
	st.key(store.Key{Name: "slack-bot", Secrets: []store.KeySecret{secretOf("avk_1", 0)}})
	st.key(store.Key{Name: "ci", Space: team, Secrets: []store.KeySecret{secretOf("abcd1", 0)}})
	st.key(store.Key{Name: "slack-two", Space: team, Secrets: []store.KeySecret{secretOf("zyx", 0)}})
	st.key(store.Key{Name: "old", Secrets: []store.KeySecret{secretOf("old", 0)}})
	storetest.Drop(t, st.Store, store.LockedSpace.RevokeKey, st.space, "old")
	find := func(search string, before uuid.UUID, limit int) (names []string, last uuid.UUID) {
		t.Helper()
		found, err := st.FindKeys(ctx, search, before, limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range found {
			names, last = append(names, key.SpaceName+"/"+key.Name), key.ID
			if len(key.Secrets) != 1 || key.CreatedBy != store.Admin {
				t.Errorf("a key that was found = %+v", key)
			}
		}
		return names, last
	}
	all := []string{"team/slack-two", "team/ci", "default/slack-bot"}
	page, last := find("", uuid.Max, 2)
	same(t, "the first page", page, all[:2])
	page, _ = find("", last, 2)
	same(t, "the second page", page, all[2:])
	for search, want := range map[string][]string{
		"Slack": {all[0], all[2]}, "avk_": {all[2]}, "abcd": {all[1]}, "bcd": nil, "%": nil, "old": nil,
	} {
		found, _ := find(search, uuid.Max, 10)
		same(t, "the keys for "+search, found, want)
	}
}

// A key may do in its space what it says, and nothing in another. One that is narrowed to
// agents may use those that have the names by now.
func TestAccessOfKeys(t *testing.T) {
	t.Parallel()
	st := open(t)
	space, team := store.Space{ID: st.space, Name: "default"}, storetest.Space(t, st.Store, "team")
	reviewer, other := st.agentOf("opencode"), st.agentOf("codex")
	key := st.key(store.Key{Name: "bot"})
	access := func() store.Access {
		t.Helper()
		if role := st.roleOf(team, key.ID); role != "" {
			t.Errorf("another space gives the key the role %q", role)
		}
		st.roleOf(space, key.ID)
		access, err := st.AccessIn(ctx, st.space, store.Caller{Principal: key.ID})
		if err != nil {
			t.Fatal(err)
		}
		return access
	}
	is := func(when string, want store.Access) {
		t.Helper()
		if got := access(); !got.Is(want) {
			t.Errorf("%s the key has %+v, want %+v", when, got, want)
		}
	}
	is("at first", store.Access{Role: store.RoleUser})
	st.key(store.Key{Name: "bot", Role: store.RoleEditor})
	is("as an editor", store.Access{Role: store.RoleEditor})
	st.key(store.Key{Name: "bot", Agents: []string{reviewer.Name}})
	is("narrowed", store.Access{Role: store.RoleUser, Agents: []uuid.UUID{reviewer.ID}})
	if got := access(); !got.Uses(reviewer.ID) || got.Uses(other.ID) || !(store.Access{}).Uses(other.ID) {
		t.Errorf("a key that is narrowed to an agent uses %+v", got)
	}
	// What was said to an agent before stays the key's to read.
	storetest.Drop(t, st.Store, store.LockedSpace.DeleteAgent, st.space, reviewer.Name)
	is("without the agent", store.Access{Role: store.RoleUser, Agents: []uuid.UUID{reviewer.ID}})
	reviewer.ID = uuid.Nil
	next := storetest.Put(t, st.Store, store.LockedSpace.PutAgent, reviewer)
	if got := access(); len(got.Agents) != 2 || !got.Uses(next.ID) {
		t.Errorf("with another agent of the name the key has %+v", got)
	}
	storetest.Exec(t, st.database, "update keys set agents = '{gone}'")
	if got := access(); got.Agents == nil || len(got.Agents) != 0 || got.Uses(other.ID) {
		t.Errorf("narrowed to an agent that never was, the key has %+v, want none", got)
	}
	storetest.Drop(t, st.Store, store.LockedSpace.RevokeKey, st.space, "bot")
	is("once it is revoked", store.Access{})
}

// Once a key is revoked, what it sent stops, its sessions end, and nothing that it was
// sending gets in. What others do goes on.
func TestEmptyKey(t *testing.T) {
	t.Parallel()
	st := open(t)
	agent, ada := st.agentOf("opencode").ID, st.person("ada")
	key, another := st.key(store.Key{Name: "bot"}), st.key(store.Key{Name: "another"})
	idle, theirs, hers := st.ownedSession(agent, key.ID), st.ownedSession(agent, another.ID), st.ownedSession(agent, ada)
	busy, waiting, _, err := st.CreateSession(ctx, agent, uuid.New(), nil, 0, nil, key.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ended, err := st.EmptyKey(ctx, key.ID); err != nil || len(ended) != 0 {
		t.Fatalf("a key that is not revoked loses %+v, %v", ended, err)
	}

	// A message that was on its way as the key was revoked is there before EmptyKey looks.
	_, release := storetest.Stall(t, st.database, "turn_messages")
	late := make(chan store.Turn, 1)
	go func() {
		_, turn, _, err := st.another().Submit(ctx, uuid.New(), store.Submission{SessionID: idle, Sender: key.Principal()}, store.Limits{})
		if err != nil {
			t.Errorf("a message that came before the key was revoked: %v", err)
		}
		late <- turn
	}()
	waits := func(query string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); rows(t, st.database, `select count(*) from pg_stat_activity
			where datname = current_database() and wait_event_type = 'Lock' and query like '-- name: `+query+` %'`)[0] == "0"; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s does not wait", query)
			}
		}
	}
	waits("CreateTurn")
	storetest.Drop(t, st.Store, store.LockedSpace.RevokeKey, st.space, "bot")
	emptied := make(chan []store.Session, 1)
	go func() {
		ended, err := st.EmptyKey(ctx, key.ID)
		if err != nil {
			t.Error(err)
		}
		emptied <- ended
	}()
	waits("LockKey")
	release()
	sent := <-late
	if ended := <-emptied; len(ended) != 0 {
		t.Fatalf("the sessions %+v end, although the key sent a message to each", ended)
	}
	// None gets in after that.
	for _, in := range []store.Submission{{SessionID: idle, Sender: key.Principal()}, {AgentID: agent, Sender: key.Principal()}} {
		if _, _, _, err := st.Submit(ctx, uuid.New(), in, store.Limits{}); !errors.Is(err, store.ErrKeyRevoked) {
			t.Errorf("a message of a revoked key: %v", err)
		}
	}

	revoked, err := st.RevokedKeys(ctx)
	if err != nil || !slices.Equal(revoked, []uuid.UUID{key.ID}) {
		t.Fatalf("the revoked keys = %v, %v", revoked, err)
	}
	turns, err := st.UnfinishedTurnsOfKey(ctx, key.ID)
	if err != nil || len(turns) != 2 || !slices.Contains(turns, waiting.ID) || !slices.Contains(turns, sent.ID) {
		t.Fatalf("the turns of the key = %v, %v", turns, err)
	}
	if _, _, err := st.CancelTurn(ctx, sent.ID, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	ended, err := st.EmptyKey(ctx, key.ID)
	if err != nil || len(ended) != 1 || ended[0].ID != idle || ended[0].EndReason != store.EndKeyRevoked {
		t.Fatalf("the sessions that end = %+v, %v", ended, err)
	}
	if revoked, _ = st.RevokedKeys(ctx); len(revoked) != 1 {
		t.Fatal("the key is done with while a turn of its is left")
	}
	if _, _, err := st.CancelTurn(ctx, waiting.ID, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	if ended, err := st.EmptyKey(ctx, key.ID); err != nil || len(ended) != 1 || ended[0].ID != busy.ID {
		t.Fatalf("the sessions that end next = %+v, %v", ended, err)
	}
	if revoked, _ = st.RevokedKeys(ctx); len(revoked) != 0 {
		t.Error("the key still has something to end")
	}
	for _, id := range []uuid.UUID{theirs, hers} {
		if session, err := st.Session(ctx, id); err != nil || session.EndedAt != nil {
			t.Errorf("the session of someone else = %+v, %v", session, err)
		}
	}
}

// With its space, a key is revoked, too.
func TestKeysOfDeletedSpaces(t *testing.T) {
	t.Parallel()
	st := open(t)
	st.key(store.Key{Name: "bot"})
	if err := st.LockSpace(storetest.ByAdmin(), "default", func(ctx context.Context, locked store.LockedSpace) error { return locked.Delete(ctx, st.space) }); err != nil {
		t.Fatal(err)
	}
	same(t, "the keys of a deleted space", st.taken("bot"), nil)
	if revoked, err := st.RevokedKeys(ctx); err != nil || len(revoked) != 1 {
		t.Errorf("the revoked keys = %v, %v", revoked, err)
	}
	entries, _ := st.audit(store.AuditListing{Kinds: []string{"keys"}})
	if last := told(entries); !strings.HasPrefix(last[len(last)-1], "admin delete keys/bot ") {
		t.Errorf("the audit log tells %q", last)
	}
}

// A key's sessions may hold as many places as a person's, or as many as the key says, and
// never the last one. Only the installation lets any number, and not to a key that says
// its own.
func TestPlacesOfKeys(t *testing.T) {
	t.Parallel()
	st := open(t)
	ada, plain, few, many := st.person("ada"), st.key(store.Key{Name: "plain"}), st.key(store.Key{Name: "few", MaxActiveSessions: 2}), st.key(store.Key{Name: "many", MaxActiveSessions: 500})
	for _, test := range []struct{ anyones, most, ada, plain, few, many int }{
		{10, 100, 10, 10, 2, 100}, {10, 5, 5, 5, 2, 5}, {10, 1, 1, 1, 1, 1}, {0, 100, 0, 0, 2, 100}, {1, 100, 1, 1, 2, 100},
	} {
		for sender, want := range map[uuid.UUID]int{ada: test.ada, plain.ID: test.plain, few.ID: test.few, many.ID: test.many} {
			if got, err := st.PlacesOf(ctx, sender, test.anyones, test.most); err != nil || got != want {
				t.Errorf("with %d for anyone and at most %d, a sender has %d places, %v, want %d", test.anyones, test.most, got, err, want)
			}
		}
	}

	// The queue passes over whoever has no place left, by their own number.
	agent := st.agentOf("opencode").ID
	queue := func(owner uuid.UUID, count int) (sessions []uuid.UUID) {
		for range count {
			session, _, _, err := st.CreateSession(ctx, agent, uuid.New(), nil, 0, nil, owner)
			if err != nil {
				t.Fatal(err)
			}
			sessions = append(sessions, session.ID)
		}
		return sessions
	}
	for _, owner := range []uuid.UUID{ada, plain.ID, few.ID} {
		sessions := queue(owner, 4)
		for _, session := range sessions[:2] {
			storetest.Exec(t, st.database, `insert into worker_places (token, session_id, principal_id, workspace_uid, expires_at)
				values (gen_random_uuid(), $1, $2, null, now() + interval '1 hour')`, session, owner)
			storetest.Exec(t, st.database, "update turns set state = 'cancelled', ended_at = now() where session_id = $1", session)
		}
	}
	for _, test := range []struct {
		anyones int
		want    []uuid.UUID
	}{{3, []uuid.UUID{ada, plain.ID}}, {2, nil}, {0, []uuid.UUID{ada, plain.ID}}} {
		next, err := st.NextTurns(ctx, 10, test.anyones, 100)
		if err != nil {
			t.Fatal(err)
		}
		senders := map[uuid.UUID]bool{}
		for _, turn := range next {
			senders[turn.Sender] = true
		}
		for _, sender := range []uuid.UUID{ada, plain.ID, few.ID} {
			if senders[sender] != slices.Contains(test.want, sender) {
				t.Errorf("with %d for anyone, the queue has a turn of a sender: %t, want %t", test.anyones, senders[sender], !senders[sender])
			}
		}
	}
}

// Someone else may answer what a session of a key asks, which the audit log tells, and
// nobody does for a person.
func TestAnswersForKeys(t *testing.T) {
	t.Parallel()
	s := open(t)
	ada, oda, key := s.person("ada"), s.person("oda"), s.key(store.Key{Name: "bot"})
	by := func(person uuid.UUID) context.Context {
		return store.WithAuthor(ctx, store.Author{Principal: store.Principal{ID: person, Kind: v1.KindPerson, Name: "Oda"}})
	}
	for _, owner := range []uuid.UUID{ada, key.ID} {
		session, _, _ := s.asked(owner)
		approvals, err := s.OpenApprovals(ctx, session)
		if err != nil {
			t.Fatal(err)
		}
		of := approvals[0]
		err = s.AnswerActivity(by(oda), of.ActivityID, oda, "once", time.Minute)
		if owner == ada {
			if !errors.Is(err, store.ErrNotFound) {
				t.Errorf("someone answers for a person: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("someone answers for a key: %v", err)
		}
		// To say it again, while the harness has not heard, is no other answer.
		if err := s.AnswerActivity(by(ada), of.ActivityID, ada, "once", time.Minute); err != nil {
			t.Fatal(err)
		}
		if answered, err := s.WorkApproval(ctx, session, of.ID); err != nil || answered.AnsweredBy.ID != oda || answered.Option != "once" {
			t.Errorf("the request = %+v, %v", answered, err)
		}
		entries, _ := s.audit(store.AuditListing{Kinds: []string{"sessions"}})
		same(t, "what the audit log tells", told(entries), []string{oda.String() + " answer sessions/" + session.String() + " - -"})
		if entries[0].Owner != key.ID {
			t.Errorf("the entry is about %s's session", entries[0].Owner)
		}
	}
}

// The same goes for what a turn asks.
func TestTurnAnswersForKeys(t *testing.T) {
	t.Parallel()
	s := open(t)
	oda, key := s.person("oda"), s.key(store.Key{Name: "bot"})
	author := store.WithAuthor(ctx, store.Author{Principal: store.Principal{ID: oda, Kind: v1.KindPerson, Name: "Oda"}})
	for _, owner := range []uuid.UUID{s.person("ada"), key.ID} {
		turn, writer := s.running(s.sessionAs(owner)), uuid.New()
		s.claim(turn.ID, writer)
		s.request(turn.ID, writer, turnrecord.ApprovalRequested, `{"id":"9","tool_call":{"id":"t"},"options":[{"id":"once"}]}`)
		_, _, err := s.AnswerTurnRequest(author, turn.ID, "9", turnrecord.Answer{
			Message: []byte(`{"messageId":"m1","parts":[{"text":"once"}]}`), By: &v1.Principal{ID: oda.String(), Kind: v1.KindPerson, Name: "Oda"}, OptionID: "once",
		})
		entries, _ := s.audit(store.AuditListing{Kinds: []string{"sessions"}})
		if owner != key.ID {
			if !errors.Is(err, store.ErrNotOwner) || len(entries) != 0 {
				t.Errorf("someone answers for a person: %v, and the audit log tells %q", err, told(entries))
			}
			continue
		}
		if err != nil {
			t.Fatalf("someone answers for a key: %v", err)
		}
		same(t, "what the audit log tells", told(entries), []string{oda.String() + " answer sessions/" + turn.SessionID.String() + " - -"})
	}
}
