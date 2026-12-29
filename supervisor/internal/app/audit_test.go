package app

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/driver"
	"aviary/supervisor/internal/spaces"
	"aviary/supervisor/internal/store/storetest"
)

// audit returns what the audit log at the path tells the token's owner, oldest
// first: who did what to which, and whose session or personal token it was.
func (s *supervisor) audit(token, path string) []string {
	s.t.Helper()
	var listed v1.Audit
	if status, _ := s.requestAs(token, "GET", path, "", &listed); status != http.StatusOK {
		s.t.Fatalf("GET %s: status %d", path, status)
	}
	var told []string
	for _, entry := range slices.Backward(listed.Entries) {
		by := entry.Resource
		if entry.By != nil {
			by = entry.By.Name
		}
		text := by + " " + entry.Action + " " + entry.Kind + "/" + entry.Name
		if entry.Owner != nil {
			text += " of " + entry.Owner.Name
		}
		if entry.Agent != "" {
			text += " with " + entry.Agent
		}
		told = append(told, text)
	}
	return told
}

// The owners of a space see who changed what in it, its editors only that of what they
// can change, and administrators that of every space, also of deleted ones. What was
// refused or changed nothing is not told.
func TestAuditLog(t *testing.T) {
	t.Parallel()
	i, issuer := signingIn(t)
	s := i.supervisor()
	as := func(name, group string) string {
		return issuer.TokenWith(t, map[string]any{"sub": name, "groups": []string{group}})
	}
	admin, owner, lead, member, stranger := as("ada", "aviary-admins"), as("ono", "owners"), as("lee", "leads"), as("mia", "members"), as("sam", "others")
	const (
		team     = "/v1/spaces/team-a"
		models   = team + "/model-providers/models"
		provider = `{"url": "https://models.example.com/v1", "api_key": {"secret": {"value": "sk-a-key"}}}`
	)
	for _, change := range []struct {
		token, method, path, body string
		status                    int
	}{
		{admin, "PUT", team, "", http.StatusCreated},
		{admin, "PUT", team, "", http.StatusOK},
		{admin, "PUT", team + "/members/groups/owners", asRole("owner"), http.StatusCreated},
		{owner, "PUT", team + "/members/groups/leads", asRole("editor"), http.StatusCreated},
		{owner, "PUT", team + "/members/groups/members", asRole("user"), http.StatusCreated},
		{owner, "PUT", team + "/members/groups/members", asRole("user"), http.StatusOK},
		{lead, "PUT", models, provider, http.StatusCreated},
		{lead, "PUT", models, strings.Replace(provider, `"value": "sk-a-key"`, `"stored": true`, 1), http.StatusOK},
		{member, "PUT", models, provider, http.StatusForbidden},
		{lead, "PUT", models, `{"url": "nowhere"}`, http.StatusBadRequest},
		{lead, "DELETE", models, "", http.StatusNoContent},
	} {
		if status, _ := s.requestAs(change.token, change.method, change.path, change.body, nil); status != change.status {
			t.Fatalf("%s %s %s: status %d, want %d", change.method, change.path, change.body, status, change.status)
		}
	}
	changes := []string{
		"ada create spaces/team-a", "ada create members/groups/owners", "ono create members/groups/leads", "ono create members/groups/members",
		"lee create model_providers/models", "lee delete model_providers/models",
	}
	for _, sees := range []struct {
		who, token string
		want       []string
	}{{"an administrator", admin, changes}, {"an owner", owner, changes}, {"an editor", lead, changes[4:]}} {
		if told := s.audit(sees.token, team+"/audit"); !slices.Equal(told, sees.want) {
			t.Errorf("the changes that %s sees = %q, want %q", sees.who, told, sees.want)
		}
	}
	var raw json.RawMessage
	var listed v1.Audit
	s.requestAs(lead, "GET", team+"/audit?kind=model_providers&name=models", "", &raw)
	if err := json.Unmarshal(raw, &listed); err != nil || len(listed.Entries) != 2 || strings.Contains(string(raw), "sk-a-key") {
		t.Fatalf("the provider's changes = %s, %v", raw, err)
	}
	made := listed.Entries[1]
	if *made.By != s.whoIs(lead) || made.Resource != "" || made.Space != "team-a" || made.At.IsZero() || len(made.Before) != 0 || len(made.After) != 2 ||
		string(made.After["url"]) != `"https://models.example.com/v1"` || string(made.After["api_key"]) != `{"secret":{"stored":true}}` {
		t.Errorf("the provider's first entry = %+v", made)
	}
	if told := s.audit(owner, team+"/audit?q=LEADS&kind=members&kind=spaces"); !slices.Equal(told, changes[2:3]) {
		t.Errorf("what was done to the leads and to spaces = %q, want %q", told, changes[2:3])
	}
	var page v1.Audit
	s.requestAs(owner, "GET", team+"/audit?limit=1", "", &page)
	if len(page.Entries) != 1 || !page.More || page.Entries[0].ID != listed.Entries[0].ID {
		t.Errorf("a page of one entry = %+v", page)
	}
	if told := s.audit(owner, team+"/audit?before="+page.Entries[0].ID); !slices.Equal(told, changes[:5]) {
		t.Errorf("the page after that = %q, want %q", told, changes[:5])
	}

	for _, test := range []struct {
		what, token, path string
		status            int
		code              string
	}{
		{"a member reads the changes of a space", member, team + "/audit", http.StatusForbidden, "forbidden"},
		{"a stranger reads them", stranger, team + "/audit", http.StatusNotFound, "not_found"},
		{"an editor reads those of the members", lead, team + "/audit?kind=agents&kind=members", http.StatusForbidden, "forbidden"},
		{"an owner reads those of every space", owner, "/v1/audit", http.StatusForbidden, "forbidden"},
		{"an unknown kind", lead, team + "/audit?kind=people", http.StatusBadRequest, "invalid_request"},
		{"too many entries", lead, team + "/audit?limit=101", http.StatusBadRequest, "invalid_request"},
		{"an ID that is none", lead, team + "/audit?before=1", http.StatusBadRequest, "invalid_request"},
		{"a NUL character", lead, team + "/audit?q=a%00", http.StatusBadRequest, "invalid_request"},
	} {
		if status, code := s.refusedAs(test.token, "GET", test.path, ""); status != test.status || code != test.code {
			t.Errorf("%s: %d %s, want %d %s", test.what, status, code, test.status, test.code)
		}
	}

	if status, _ := s.requestAs(admin, "DELETE", team, "", nil); status != http.StatusNoContent {
		t.Fatalf("delete the space: status %d", status)
	}
	if status, _ := s.refusedAs(admin, "GET", team+"/audit", ""); status != http.StatusNotFound {
		t.Errorf("the changes of a deleted space: status %d, want 404", status)
	}
	if told, want := s.audit(admin, "/v1/audit?kind=spaces&name=team-a"), []string{"ada create spaces/team-a", "ada delete spaces/team-a"}; !slices.Equal(told, want) {
		t.Errorf("the changes of the deleted space = %q, want %q", told, want)
	}
}

// What resources change is told of them, once, however many Supervisors follow
// them.
func TestAuditOfDeclaredSpaces(t *testing.T) {
	t.Parallel()
	i, client := declaring(t)
	s := i.supervisor()
	i.supervisor()
	declareReviewer(t, client, "team-a")
	apply(t, client, spaces.Agents, "team-a", "reviewer", with(reviewerSpec, map[string]any{"model": "another-model"}))
	remove(t, client, spaces.ModelProviders, "team-a", "models")
	told := func(path string, want ...string) {
		t.Helper()
		slices.Sort(want)
		var last []string
		eventually(t, "the audit log tells "+strings.Join(want, ", "), func() bool {
			last = s.audit("", path)
			slices.Sort(last)
			return len(last) >= len(want)
		})
		if !slices.Equal(last, want) {
			t.Errorf("the audit log tells %q, want %q", last, want)
		}
	}
	made := []string{
		"Space/space create spaces/team-a", "MCPServer/web create mcp_servers/web",
		"ModelProvider/models create model_providers/models", "ModelProvider/models delete model_providers/models",
		"Agent/reviewer create agents/reviewer", "Agent/reviewer update agents/reviewer",
	}
	told("/v1/spaces/team-a/audit", made...)
	undeclare(t, client, "team-a")
	told("/v1/audit?kind=spaces&kind=agents&kind=mcp_servers&kind=model_providers&name=reviewer", "Agent/reviewer create agents/reviewer",
		"Agent/reviewer update agents/reviewer", "Space/space delete agents/reviewer")
	told("/v1/audit?name=team-a", "Space/space create spaces/team-a", "Space/space delete spaces/team-a")
}

func TestOldAuditEntriesGo(t *testing.T) {
	t.Parallel()
	i := install(t, func(config *driver.Config) { config.AuditRetention = time.Hour })
	storetest.Exec(t, i.database, `insert into audit (id, at, space_id, resource, action, kind, name)
		values ('00000000-0000-7000-8000-000000000000', now() - interval '2 hours', $1, 'Agent/old', 'create', 'agents', 'old')`, i.space("default").ID)
	s := i.supervisor()
	eventually(t, "the entry that is too old is gone", func() bool {
		return slices.Equal(s.audit("", "/v1/audit"), []string{"Administrator create spaces/default"})
	})
}
