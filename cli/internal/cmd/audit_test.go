package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	v1 "aviary/api/v1"
)

// audit follows the pages until it has as many entries as were asked for, and
// shows each with who did it and what changed.
func TestAudit(t *testing.T) {
	t.Setenv("AVIARY_SPACE", "")
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	entries := []v1.AuditEntry{
		{ID: "4", At: at, Space: "team-a", By: &v1.Principal{Name: "Ada Kim"}, Action: "update", Kind: "agents", Name: "reviewer",
			Before: map[string]json.RawMessage{"model": json.RawMessage(`"small"`)},
			After:  map[string]json.RawMessage{"model": json.RawMessage(`"large"`), "instructions": json.RawMessage(`"Review."`)}},
		{ID: "3", At: at, Space: "team-a", Resource: "ModelProvider/openai", Action: "create", Kind: "model_providers", Name: "openai",
			After: map[string]json.RawMessage{"url": json.RawMessage(`"https://api.openai.com/v1"`)}},
		{ID: "2", At: at, Space: "team-a", By: &v1.Principal{Name: "Ada Kim"}, Action: "end", Kind: "sessions", Name: "0193",
			Owner: &v1.Principal{Name: "Kai Ito"}, Agent: "reviewer"},
		{ID: "1", At: at, Space: "team-a", By: &v1.Principal{Name: "Administrator"}, Credential: "pipeline", Action: "create", Kind: "spaces", Name: "team-a"},
	}
	token := v1.AuditEntry{ID: "5", At: at, By: &v1.Principal{Name: "Ada Kim"}, Action: "delete", Kind: "tokens", Name: "laptop", Owner: &v1.Principal{Name: "Kai Ito"}}
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		// The API can have fewer on a page than were asked for.
		page := v1.Audit{Entries: entries[:2], More: true}
		switch query := r.URL.Query(); {
		case query.Get("kind") == "tokens":
			page = v1.Audit{Entries: []v1.AuditEntry{token}}
		case query.Get("before") == "3":
			page = v1.Audit{Entries: entries[2:]}
		}
		json.NewEncoder(w).Encode(page)
	}))
	defer server.Close()
	spaces := regexp.MustCompile(` {2,}`)
	for _, test := range []struct {
		args  []string
		asked []string
		want  []string
	}{
		{[]string{"--space", "team-a", "--limit", "150"},
			[]string{"/v1/spaces/team-a/audit?limit=100", "/v1/spaces/team-a/audit?before=3&limit=100"},
			[]string{
				"AT|BY|ACTION|KIND|NAME|DETAILS",
				"Ada Kim|update|agents|reviewer|instructions, model",
				"ModelProvider/openai|create|model_providers|openai|-",
				"Ada Kim|end|sessions|0193|of Kai Ito, with reviewer",
				"Administrator (pipeline)|create|spaces|team-a|-",
			}},
		{[]string{"--all-spaces", "--kind", "agents", "--kind", "spaces", "--name", "reviewer", "--search", "ada k", "--limit", "2"},
			[]string{"/v1/audit?kind=agents&kind=spaces&limit=2&name=reviewer&q=ada+k"},
			[]string{"SPACE|AT|BY|ACTION|KIND|NAME|DETAILS", "Ada Kim|update|agents|reviewer|instructions, model", "ModelProvider/openai|create|model_providers|openai|-"}},
		// A personal token is in no space.
		{[]string{"--all-spaces", "--kind", "tokens"},
			[]string{"/v1/audit?kind=tokens&limit=20"},
			[]string{"SPACE|AT|BY|ACTION|KIND|NAME|DETAILS", "-|" + at.Local().Format(time.DateTime) + "|Ada Kim|delete|tokens|laptop|of Kai Ito"}},
	} {
		asked = nil
		out, err := run(t, server.URL, append([]string{"audit"}, test.args...)...)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(asked) != fmt.Sprint(test.asked) {
			t.Errorf("audit %v asks for %v, want %v", test.args, asked, test.asked)
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) != len(test.want) {
			t.Fatalf("audit %v shows\n%s", test.args, out)
		}
		for i, line := range lines {
			if line = spaces.ReplaceAllString(strings.TrimSpace(line), "|"); !strings.HasSuffix(line, test.want[i]) {
				t.Errorf("audit %v shows %q, want %q", test.args, line, test.want[i])
			}
		}
	}
	out, err := run(t, server.URL, "audit", "--limit", "1", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var shown v1.Audit
	if err := json.Unmarshal([]byte(out), &shown); err != nil || !shown.More || string(shown.Entries[0].After["model"]) != `"large"` {
		t.Errorf("audit in JSON = %s, %v", out, err)
	}
	if _, err := run(t, server.URL, "audit", "--limit", "0"); err == nil {
		t.Error("no entries were asked for, and that was taken")
	}
}
