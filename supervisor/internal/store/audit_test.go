package store_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
)

// audit returns the entries of the audit log that the listing asks for, all if it
// gives no limit, and whether there are more.
func (s supervisor) audit(listing store.AuditListing) ([]store.AuditEntry, bool) {
	s.t.Helper()
	if listing.Before == uuid.Nil {
		listing.Before = uuid.Max
	}
	if listing.Limit == 0 {
		listing.Limit = 1000
	}
	entries, more, err := s.Audit(ctx, listing)
	if err != nil {
		s.t.Fatal(err)
	}
	return entries, more
}

// told returns the entries as text, oldest first: what was done, by whom, and the
// fields before and after.
func told(entries []store.AuditEntry) []string {
	var texts []string
	for _, e := range slices.Backward(entries) {
		by := e.Resource
		if e.Principal == store.Admin.ID {
			by = "admin"
		} else if e.Principal != uuid.Nil {
			by = e.Principal.String()
		}
		text := by + " " + e.Action + " " + e.Kind + "/" + e.Name
		for _, fields := range []map[string]json.RawMessage{e.Before, e.After} {
			// The database has its own order.
			sorted := map[string]any{}
			for field, value := range fields {
				var decoded any
				if err := json.Unmarshal(value, &decoded); err != nil {
					panic(err)
				}
				sorted[field] = decoded
			}
			encoded, err := json.Marshal(sorted)
			if err != nil {
				panic(err)
			}
			text += " " + strings.ReplaceAll(string(encoded), "{}", "-")
		}
		texts = append(texts, text)
	}
	return texts
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The audit log tells what changed from what to what, for everything that a space
// holds, and nothing where nothing did. Of a value that can be secret it tells
// only that it changed.
func TestAuditOfWhatASpaceHolds(t *testing.T) {
	t.Parallel()
	st := open(t)
	space := storetest.Space(t, st.Store, "team").ID
	secret := func(value string) store.Credential { return store.Credential{Sealed: []byte("sealed " + value)} }
	plain := func(value string) store.Credential { return store.Credential{Plain: "plain " + value} }
	header := func(name string, value store.Credential) store.Header {
		return store.Header{Name: name, Credential: value}
	}

	put, drop := store.LockedSpace.PutProvider, store.LockedSpace.DeleteProvider
	provider := store.Provider{Space: space, Name: "models", URL: "https://a.example.com/v1", APIKey: secret("one")}
	storetest.Put(t, st.Store, put, provider)
	storetest.Put(t, st.Store, put, provider)
	provider.APIKey = secret("two")
	storetest.Put(t, st.Store, put, provider)
	provider.URL, provider.Headers = "https://b.example.com/v1", []store.Header{header("x-team", plain("three"))}
	storetest.Put(t, st.Store, put, provider)
	provider.APIKey, provider.Headers = plain("four"), []store.Header{header("x-team", plain("five"))}
	storetest.Put(t, st.Store, put, provider)
	storetest.Drop(t, st.Store, drop, space, "models")
	storetest.Drop(t, st.Store, drop, space, "models")

	server := store.McpServer{Space: space, Name: "tools", Transport: store.TransportStdio, Command: "uvx", Env: map[string]string{"TOKEN": "plain six"}}
	storetest.Put(t, st.Store, store.LockedSpace.PutMcpServer, server)
	server.Env = map[string]string{"TOKEN": "plain seven"}
	storetest.Put(t, st.Store, store.LockedSpace.PutMcpServer, server)
	server = store.McpServer{
		Space: space, Name: "tools", Transport: store.TransportHTTP, URL: "https://mcp.example.com",
		Headers: []store.Header{header("x-key", store.Credential{Store: &store.KeyRef{Name: "vault", Key: "mcp"}})},
	}
	storetest.Put(t, st.Store, store.LockedSpace.PutMcpServer, server)
	storetest.Drop(t, st.Store, store.LockedSpace.DeleteMcpServer, space, "tools")

	vault := store.SecretStore{Space: space, Name: "vault", Address: "https://vault.example.com", Mount: "secret", Path: "a", Token: plain("eight")}
	storetest.Put(t, st.Store, store.LockedSpace.PutSecretStore, vault)
	vault.Token = plain("nine")
	storetest.Put(t, st.Store, store.LockedSpace.PutSecretStore, vault)
	storetest.Drop(t, st.Store, store.LockedSpace.DeleteSecretStore, space, "vault")

	member := store.Member{Space: space, Name: "users/ada", Role: store.RoleUser}
	storetest.Put(t, st.Store, store.LockedSpace.PutMember, member)
	member.Role, member.Person = store.RoleOwner, storetest.Person(t, st.Store, "ada")
	storetest.Put(t, st.Store, store.LockedSpace.PutMember, member)
	storetest.Drop(t, st.Store, store.LockedSpace.DeleteMember, space, "users/ada")

	sandbox := store.Sandbox{Space: space, Definition: store.Definition{Name: "codex", Image: "codex@sha256:0123", Size: store.Size{CPU: 500, Memory: 2 << 30}}}
	storetest.Put(t, st.Store, store.LockedSpace.PutSandbox, sandbox)
	storetest.Put(t, st.Store, store.LockedSpace.PutSandbox, sandbox)
	sandbox.Size.Memory = 8 << 30
	storetest.Put(t, st.Store, store.LockedSpace.PutSandbox, sandbox)
	storetest.Drop(t, st.Store, store.LockedSpace.DeleteSandbox, space, "codex")

	agent := store.Agent{Space: space, Name: "reviewer", Sandbox: "codex", Provider: "models", Model: "small", Instructions: "Review <this>."}
	storetest.Put(t, st.Store, store.LockedSpace.PutAgent, agent)
	agent.Model, agent.Instructions, agent.McpServers = "large", "", []string{"tools"}
	storetest.Put(t, st.Store, store.LockedSpace.PutAgent, agent)
	storetest.Drop(t, st.Store, store.LockedSpace.DeleteAgent, space, "reviewer")
	// The next of the name is another agent.
	storetest.Put(t, st.Store, store.LockedSpace.PutAgent, store.Agent{Space: space, Name: "reviewer", Sandbox: "codex", Provider: "models", Model: "small"})

	const stored = `{"secret":{"stored":true}}`
	ada := `{"id":"` + member.Person.ID.String() + `","kind":"person","name":"ada"}`
	entries, _ := st.audit(store.AuditListing{Space: space})
	same(t, "the audit log", told(entries), []string{
		`admin create spaces/team - -`,
		`admin create model_providers/models - {"api_key":` + stored + `,"url":"https://a.example.com/v1"}`,
		`admin update model_providers/models {"api_key":` + stored + `} {"api_key":` + stored + `}`,
		`admin update model_providers/models {"url":"https://a.example.com/v1"} {"headers":[{"name":"x-team","value":"…"}],"url":"https://b.example.com/v1"}`,
		`admin update model_providers/models {"api_key":` + stored + `,"headers":[{"name":"x-team","value":"…"}]} {"api_key":{"value":"…"},"headers":[{"name":"x-team","value":"…"}]}`,
		`admin delete model_providers/models {"api_key":{"value":"…"},"headers":[{"name":"x-team","value":"…"}],"url":"https://b.example.com/v1"} -`,
		`admin create mcp_servers/tools - {"command":"uvx","env":{"TOKEN":"…"},"transport":"stdio"}`,
		`admin update mcp_servers/tools {"env":{"TOKEN":"…"}} {"env":{"TOKEN":"…"}}`,
		`admin update mcp_servers/tools {"command":"uvx","env":{"TOKEN":"…"},"transport":"stdio"} ` +
			`{"headers":[{"name":"x-key","store_ref":{"key":"mcp","name":"vault"}}],"transport":"http","url":"https://mcp.example.com"}`,
		`admin delete mcp_servers/tools {"headers":[{"name":"x-key","store_ref":{"key":"mcp","name":"vault"}}],"transport":"http","url":"https://mcp.example.com"} -`,
		`admin create secret_stores/vault - {"vault":{"address":"https://vault.example.com","mount":"secret","path":"a","token":` + stored + `}}`,
		`admin update secret_stores/vault {"vault":{"address":"https://vault.example.com","mount":"secret","path":"a","token":` + stored + `}} ` +
			`{"vault":{"address":"https://vault.example.com","mount":"secret","path":"a","token":` + stored + `}}`,
		`admin delete secret_stores/vault {"vault":{"address":"https://vault.example.com","mount":"secret","path":"a","token":` + stored + `}} -`,
		`admin create members/users/ada - {"role":"user"}`,
		`admin update members/users/ada {"role":"user"} {"role":"owner"}`,
		`admin delete members/users/ada {"person":` + ada + `,"role":"owner"} -`,
		`admin create sandboxes/codex - {"image":"codex@sha256:0123","resources":{"limits":{"cpu":"500m","memory":"2Gi"}}}`,
		`admin update sandboxes/codex {"resources":{"limits":{"cpu":"500m","memory":"2Gi"}}} {"resources":{"limits":{"cpu":"500m","memory":"8Gi"}}}`,
		`admin delete sandboxes/codex {"image":"codex@sha256:0123","resources":{"limits":{"cpu":"500m","memory":"8Gi"}}} -`,
		`admin create agents/reviewer - {"instructions":"Review \u003cthis\u003e.","model":"small","provider":"models","sandbox":"codex"}`,
		`admin update agents/reviewer {"instructions":"Review \u003cthis\u003e.","model":"small"} {"mcp_servers":["tools"],"model":"large"}`,
		`admin delete agents/reviewer {"mcp_servers":["tools"],"model":"large","provider":"models","sandbox":"codex"} -`,
		`admin create agents/reviewer - {"model":"small","provider":"models","sandbox":"codex"}`,
	})
	// Whatever the log shows, the database has no more.
	if left := rows(t, st.database, `select name from audit where audit::text ~ 'plain|sealed|c2VhbGVk'`); len(left) != 0 {
		t.Errorf("the audit log has the values of %v", left)
	}
}

// What resources change is told of them, with whether they declare it. That is
// not told of what someone changes by hand, who has no say in it.
func TestAuditOfResources(t *testing.T) {
	t.Parallel()
	st := open(t)
	team := storetest.Space(t, st.Store, "team")
	by := func(resource string, change func(context.Context, store.LockedSpace) error) {
		t.Helper()
		if err := st.LockSpace(store.WithAuthor(ctx, store.Author{Resource: resource}), "team", change); err != nil {
			t.Fatal(err)
		}
	}
	agent := store.Agent{Space: team.ID, Name: "reviewer", Sandbox: "codex", Provider: "models", Model: "small"}
	storetest.Put(t, st.Store, store.LockedSpace.PutAgent, agent)
	by("Space/space", func(ctx context.Context, locked store.LockedSpace) error {
		return locked.Declare(ctx, team, true, []string{"agents"})
	})
	agent.Declared = true
	by("Agent/reviewer", func(ctx context.Context, locked store.LockedSpace) error {
		_, err := locked.PutAgent(ctx, agent)
		return err
	})
	by("Agent/reviewer", func(ctx context.Context, locked store.LockedSpace) error {
		return locked.ReleaseAgent(ctx, team.ID, "reviewer")
	})
	provider := store.Provider{Space: team.ID, Name: "models", URL: "https://a.example.com/v1", Declared: true}
	by("ModelProvider/models", func(ctx context.Context, locked store.LockedSpace) error {
		_, err := locked.PutProvider(ctx, provider)
		return err
	})
	by("Space/space", func(ctx context.Context, locked store.LockedSpace) error {
		declared, err := locked.Space(ctx)
		return errors.Join(err, locked.Declare(ctx, declared, false, nil))
	})
	provider.URL, provider.Declared = "https://b.example.com/v1", false
	storetest.Put(t, st.Store, store.LockedSpace.PutProvider, provider)

	entries, _ := st.audit(store.AuditListing{Space: team.ID})
	same(t, "the audit log", told(entries)[2:], []string{
		`Space/space update spaces/team - {"declared":true,"editable":["agents"]}`,
		`Agent/reviewer update agents/reviewer - {"declared":true}`,
		`Agent/reviewer update agents/reviewer {"declared":true} -`,
		`ModelProvider/models create model_providers/models - {"declared":true,"url":"https://a.example.com/v1"}`,
		`Space/space update spaces/team {"declared":true,"editable":["agents"]} -`,
		`admin update model_providers/models {"url":"https://a.example.com/v1"} {"url":"https://b.example.com/v1"}`,
	})
}

// A deleted space leaves an entry for each of what it held, and for itself, which
// only the whole log still shows.
func TestAuditOfADeletedSpace(t *testing.T) {
	t.Parallel()
	st := open(t)
	team := storetest.Space(t, st.Store, "team")
	storetest.Put(t, st.Store, store.LockedSpace.PutMember, store.Member{Space: team.ID, Name: "groups/all", Role: store.RoleUser})
	storetest.Put(t, st.Store, store.LockedSpace.PutSecretStore, store.SecretStore{Space: team.ID, Name: "vault", Token: store.Credential{Plain: "t"}})
	storetest.Put(t, st.Store, store.LockedSpace.PutMcpServer, store.McpServer{Space: team.ID, Name: "tools", Transport: store.TransportStdio, Command: "uvx"})
	storetest.Put(t, st.Store, store.LockedSpace.PutSandbox, store.Sandbox{Space: team.ID, Definition: store.Definition{
		Name: "codex", Image: "codex@sha256:0123", Size: store.Size{CPU: 1000, Memory: 1 << 30},
	}})
	for _, name := range []string{"a", "b"} {
		storetest.Put(t, st.Store, store.LockedSpace.PutProvider, store.Provider{Space: team.ID, Name: name, URL: "https://example.com/v1"})
		storetest.Put(t, st.Store, store.LockedSpace.PutAgent, store.Agent{Space: team.ID, Name: name, Sandbox: "codex", Provider: name, Model: "m"})
	}
	made, _ := st.audit(store.AuditListing{Space: team.ID, Limit: 1})
	if err := st.LockSpace(storetest.ByAdmin(), "team", func(ctx context.Context, locked store.LockedSpace) error {
		err := locked.Delete(ctx, team.ID)
		if err == nil {
			_, err = locked.Create(ctx, "another", false, nil)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	entries, _ := st.audit(store.AuditListing{Space: team.ID})
	var gone []string
	for _, entry := range entries {
		if entry.ID == made[0].ID {
			break
		}
		if entry.Space != "team" || entry.Action != "delete" || len(entry.After) > 0 {
			t.Errorf("an entry of the deleted space = %+v", entry)
		}
		gone = append(gone, entry.Kind+"/"+entry.Name)
	}
	if gone[0] != "spaces/team" {
		t.Errorf("the newest entry is of %s, want the space's own", gone[0])
	}
	slices.Sort(gone)
	same(t, "what is gone", gone, []string{
		"agents/a", "agents/b", "mcp_servers/tools", "members/groups/all", "model_providers/a", "model_providers/b", "sandboxes/codex", "secret_stores/vault", "spaces/team",
	})
	whole, _ := st.audit(store.AuditListing{Kinds: []string{"spaces"}, Name: "team"})
	same(t, "the spaces of the name", told(whole), []string{"admin create spaces/team - -", "admin delete spaces/team - -", "admin create spaces/team - -"})
}

// An entry is there if and only if what it tells of is.
func TestAuditIsPartOfTheChange(t *testing.T) {
	t.Parallel()
	st := open(t)
	before, _ := st.audit(store.AuditListing{})
	provider := store.Provider{Space: st.space, Name: "more", URL: "https://more.example.com/v1"}
	failure := errors.New("the cluster does not answer")
	for what, change := range map[string]struct {
		ctx context.Context
		err error
	}{
		"a change that fails after it is written": {storetest.ByAdmin(), failure},
		"a change by no one":                      {ctx, nil},
	} {
		err := st.LockSpace(change.ctx, "default", func(ctx context.Context, locked store.LockedSpace) error {
			_, err := locked.PutProvider(ctx, provider)
			return errors.Join(err, change.err)
		})
		if err == nil || change.err != nil && !errors.Is(err, change.err) {
			t.Errorf("%s: %v", what, err)
		}
		if _, err := st.Provider(ctx, st.space, "more"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s left the provider: %v", what, err)
		}
	}
	if after, _ := st.audit(store.AuditListing{}); len(after) != len(before) {
		t.Errorf("changes that were not made have the entries %v", told(after[:len(after)-len(before)]))
	}
}

// The log tells what someone does to the session of another, and to one's own
// nothing, nor what Aviary does itself.
func TestAuditOfSessions(t *testing.T) {
	t.Parallel()
	st := open(t)
	ada, operator := storetest.Person(t, st.Store, "ada"), storetest.Person(t, st.Store, "operator")
	as := func(who store.Principal) context.Context { return store.WithAuthor(ctx, store.Author{Principal: who}) }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	agent := st.agentOf("opencode")
	begin := func() (uuid.UUID, store.Turn) {
		t.Helper()
		session, turn, _, err := st.CreateSession(ctx, agent.ID, uuid.New(), nil, 0, nil, ada.ID)
		must(err)
		return session.ID, turn
	}
	finish := func(ctx context.Context, by uuid.UUID) uuid.UUID {
		t.Helper()
		session, turn := begin()
		for range 2 {
			_, _, err := st.CancelTurn(ctx, turn.ID, by)
			must(err)
		}
		for range 2 {
			_, err := st.EndSession(ctx, session, "")
			must(err)
		}
		must(st.DeleteSession(ctx, session))
		return session
	}
	finish(as(ada), ada.ID)
	finish(ctx, uuid.Nil)
	session := finish(as(operator), operator.ID)

	// What cannot be done is not told.
	busy, turn := begin()
	if _, err := st.EndSession(as(operator), busy, ""); !errors.Is(err, store.ErrSessionBusy) {
		t.Errorf("end a session with a turn: %v", err)
	}
	if err := st.DeleteSession(as(operator), busy); !errors.Is(err, store.ErrSessionOpen) {
		t.Errorf("delete a session that is open: %v", err)
	}
	// An agent's deletion stops its turns at no one's request.
	if _, _, err := st.CancelTurn(as(operator), turn.ID, uuid.Nil); err != nil {
		t.Fatal(err)
	}

	entries, _ := st.audit(store.AuditListing{Kinds: []string{"sessions"}})
	var texts []string
	for _, entry := range slices.Backward(entries) {
		if entry.Space != "default" || entry.Principal != operator.ID || entry.Owner != ada.ID || entry.Agent != agent.Name || entry.Before != nil || entry.After != nil {
			t.Errorf("an entry of a session = %+v", entry)
		}
		texts = append(texts, entry.Action+" "+entry.Name)
	}
	same(t, "what was done to the session", texts, []string{"stop " + session.String(), "end " + session.String(), "delete " + session.String()})
}

func TestAuditOfBackgroundWork(t *testing.T) {
	t.Parallel()
	st := open(t)
	alice, operator := st.person("alice"), storetest.Person(t, st.Store, "operator")
	session, _, _ := st.asked(alice)
	open, err := st.OpenWork(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := st.CancelWork(store.WithAuthor(ctx, store.Author{Principal: operator}), open[0].ActivityID, operator.ID, true, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := st.audit(store.AuditListing{Kinds: []string{"sessions"}})
	if len(entries) != 1 || entries[0].Action != "stop" || entries[0].Name != session.String() || entries[0].Owner != alice {
		t.Errorf("the work stopped by another has the entries %+v, want one", entries)
	}
}

// A page has the newest entries, as many as were asked for and there is room for,
// of what the listing narrows them to.
func TestAuditPages(t *testing.T) {
	t.Parallel()
	st := open(t)
	other := storetest.Space(t, st.Store, "other")
	ada := storetest.Person(t, st.Store, "Ada Kim")
	for _, name := range []string{"one", "two", "Three%"} {
		if err := st.LockSpace(store.WithAuthor(ctx, store.Author{Principal: ada, Credential: "laptop of " + name}), "default", func(ctx context.Context, locked store.LockedSpace) error {
			_, err := locked.PutProvider(ctx, store.Provider{Space: st.space, Name: name, URL: "https://example.com/v1"})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	names := func(entries []store.AuditEntry) (names []string) {
		for _, entry := range entries {
			names = append(names, entry.Name)
		}
		return names
	}
	first, more := st.audit(store.AuditListing{Space: st.space, Limit: 2})
	if !more {
		t.Error("the first page has no more after it")
	}
	same(t, "the first page", names(first), []string{"Three%", "two"})
	second, more := st.audit(store.AuditListing{Space: st.space, Limit: 3, Before: first[1].ID})
	if more {
		t.Error("the last page has more after it")
	}
	same(t, "the second page", names(second), []string{"one", "models", "default"})
	for what, test := range map[string]struct {
		listing store.AuditListing
		want    []string
	}{
		"another space":        {store.AuditListing{Space: other.ID}, []string{"other"}},
		"every space":          {store.AuditListing{}, []string{"Three%", "two", "one", "other", "models", "default"}},
		"some kinds":           {store.AuditListing{Kinds: []string{"spaces", "agents"}}, []string{"other", "default"}},
		"a name":               {store.AuditListing{Name: "two"}, []string{"two"}},
		"a name of a kind":     {store.AuditListing{Kinds: []string{"agents"}, Name: "two"}, nil},
		"part of a name":       {store.AuditListing{Search: "TH"}, []string{"Three%", "other"}},
		"a pattern's sign":     {store.AuditListing{Search: "%"}, []string{"Three%"}},
		"part of who did it":   {store.AuditListing{Search: "da k"}, []string{"Three%", "two", "one"}},
		"what they had":        {store.AuditListing{Search: "LAPTOP OF T"}, []string{"Three%", "two"}},
		"what no name has":     {store.AuditListing{Search: "nothing"}, nil},
		"a space and its kind": {store.AuditListing{Space: st.space, Kinds: []string{"spaces"}}, []string{"default"}},
	} {
		entries, _ := st.audit(test.listing)
		same(t, what, names(entries), test.want)
	}
	// Long fields leave a page fewer entries, but always one.
	for i := range 3 {
		storetest.Put(t, st.Store, store.LockedSpace.PutAgent, store.Agent{
			Space: other.ID, Name: fmt.Sprintf("long-%d", i), Sandbox: "codex", Provider: "models", Model: "m", Instructions: strings.Repeat("x", 700<<10),
		})
	}
	long, more := st.audit(store.AuditListing{Space: other.ID, Limit: 10})
	if !more {
		t.Error("a page with a long field has no more after it")
	}
	same(t, "a page of long fields", names(long), []string{"long-2"})
}

func TestForgetAudit(t *testing.T) {
	t.Parallel()
	st := open(t)
	storetest.Exec(t, st.database, `insert into audit (id, at, space_id, resource, action, kind, name)
		select lpad(to_hex(i), 32, '0')::uuid, now() - interval '3 hours', $1, 'Agent/a', 'update', 'agents', 'old' from generate_series(1, 2500) as i`, st.space)
	if err := st.ForgetAudit(ctx, 4*time.Hour); err != nil {
		t.Fatal(err)
	}
	if kept, _ := st.audit(store.AuditListing{Name: "old", Limit: 5000}); len(kept) != 2500 {
		t.Errorf("%d entries are left, want those that are not too old", len(kept))
	}
	if err := st.ForgetAudit(ctx, 2*time.Hour); err != nil {
		t.Fatal(err)
	}
	if left, _ := st.audit(store.AuditListing{}); len(left) != 2 {
		t.Errorf("%d entries are left, want the two of the space and its provider", len(left))
	}
}

// Each entry is also a line of the log, once its change is committed, which names
// a person as the lines of requests do and has no long field.
func TestAuditLines(t *testing.T) {
	st := open(t)
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))
	defer slog.SetDefault(before)
	ada := store.Author{
		Principal: storetest.Person(t, st.Store, "ada"), Identity: store.Identity{Issuer: "https://idp.example.com", Subject: "f3b1"},
	}
	agent := store.Agent{Space: st.space, Name: "reviewer", Sandbox: "codex", Provider: "models", Model: "small", Instructions: strings.Repeat("x", 5000)}
	change := func(author store.Author, failure error) {
		if err := st.LockSpace(store.WithAuthor(ctx, author), "default", func(ctx context.Context, locked store.LockedSpace) error {
			_, err := locked.PutAgent(ctx, agent)
			return errors.Join(err, failure)
		}); !errors.Is(err, failure) {
			t.Fatal(err)
		}
	}
	change(ada, errors.New("never mind"))
	change(ada, nil)
	agent.Model, agent.Declared = "large", true
	change(store.Author{Resource: "Agent/reviewer"}, nil)
	entries, _ := st.audit(store.AuditListing{Name: "reviewer"})
	var lines []string
	for line := range strings.Lines(logged.String()) {
		_, line, _ = strings.Cut(line, `"level":"INFO",`)
		lines = append(lines, strings.TrimSpace(line))
	}
	same(t, "the log", lines, []string{
		`"msg":"audit","id":"` + entries[1].ID.String() + `","space":"default","action":"create","kind":"agents","name":"reviewer",` +
			`"by":{"id":"` + ada.Principal.ID.String() + `","kind":"person","name":"ada"},"user":"f3b1","issuer":"https://idp.example.com",` +
			`"after":{"instructions":"…","model":"small","provider":"models","sandbox":"codex"}}`,
		`"msg":"audit","id":"` + entries[0].ID.String() + `","space":"default","action":"update","kind":"agents","name":"reviewer","resource":"Agent/reviewer",` +
			`"before":{"model":"small"},"after":{"declared":true,"model":"large"}}`,
	})
}
