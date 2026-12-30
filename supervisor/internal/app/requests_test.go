package app

import (
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
)

// registered returns the requests under /v1 that the API registers, as its code has them.
// held has the paths of the kinds of what spaces hold, by their names there, each with that
// of the one that the test has.
func registered(t *testing.T, held map[string][2]string) []string {
	t.Helper()
	code, err := os.ReadFile("../api/api.go")
	if err != nil {
		t.Fatal(err)
	}
	var requests []string
	for _, found := range regexp.MustCompile(`\.Handle\("([A-Z]+ /v1/[^"]+)"`).FindAllSubmatch(code, -1) {
		requests = append(requests, string(found[1]))
	}
	for _, found := range regexp.MustCompile(`\bserve(Held|Checks)\(mux, a, (\w+)`).FindAllSubmatch(code, -1) {
		kind, known := held[string(found[2])]
		if !known {
			t.Fatalf("the test has none of the %s", found[2])
		}
		all := "/v1/spaces/{space}/" + kind[0]
		one := all + "/" + kind[1]
		if string(found[1]) == "Checks" {
			requests = append(requests, "POST "+one+"/check", "POST "+all+"/check")
		} else {
			requests = append(requests, "GET "+all, "GET "+one, "PUT "+one, "DELETE "+one)
		}
	}
	return requests
}

// Every request of the API but those that are for anyone is refused to a person whom no
// space gives a role: what is in a space, as if there were none. A request that is added
// without asking who may make it fails here.
func TestRequestsWithoutARole(t *testing.T) {
	t.Parallel()
	i, as, _ := readers(t)
	b := i.background()
	s := i.supervisor()
	admin, mia, sam := as("ada", "aviary-admins"), as("mia", "users"), as("sam")
	agent := s.agentAs(admin)
	s.createAs(admin, "mcp-servers", `{"name": "tools", "transport": "http", "url": "https://tools.example.com/mcp"}`)
	s.createAs(admin, "secret-stores", `{"name": "vault", "vault": {"address": "https://vault.example.com", "path": "team", "token": {"value": "a-token"}}}`)
	s.createAs(admin, "sandboxes", sandboxOf(opencodeImage, "2", "4Gi", `"name": "large"`))
	s.keyAs(admin, "bot", `{"role": "user"}`)

	// Mia has a session with all that one can have.
	var file v1.File
	if status, _ := s.requestAs(mia, "POST", "/v1"+agent+"/files?name=notes.txt", "to do", &file); status != http.StatusCreated {
		t.Fatalf("upload: status %d", status)
	}
	turn := tell(t, s.remoteAs(agent, mia), naming("", "read the file", file.URL))
	runner := s.service.TurnWith(t, string(turn.ID))
	runner.Tell("started", b.started())
	child := b.tell(0, turn.ID, "subagent.update", `{"sessionId":"child","title":"Check the docs","state":{"state":"running"}}`)
	runner.Tell("finished", b.finished())
	b.tell(child, turn.ID, "approval.requested", `{"id":"2","tool_call":{"id":"t","title":"rm -r build"},"options":[{"id":"once","name":"Allow"}]}`)
	var work v1.SessionWork
	eventually(t, "the subagent asks", func() bool {
		s.requestAs(mia, "GET", "/v1/sessions/"+turn.ContextID+"/work", "", &work)
		return len(work.Approvals) == 1
	})
	s.service.Put(runner.Sandbox, "a/notes.txt", "done")

	values := strings.NewReplacer(
		"/keys/{name}", "/keys/bot", "/secret-stores/{name}", "/secret-stores/vault", "{space}", "default", "{agent}", nameIn(agent),
		"{session}", turn.ContextID, "{turn}", string(turn.ID), "{file}", file.ID, "{server}", "tools", "{body}", "1",
		"{work}", work.Work[0].ID, "{approval}", work.Approvals[0].ID, "{token}", uuid.NewString(),
	)
	anyones := []string{
		"GET /v1/auth", "GET /v1/me", "GET /v1/me/tokens", "POST /v1/me/tokens", "DELETE /v1/me/tokens/{name}", "GET /v1/spaces",
	}
	requests := registered(t, map[string][2]string{
		"members": {"members", "groups/users"}, "keys": {"keys", "bot"}, "secretStores": {"secret-stores", "vault"},
		"providers": {"model-providers", "models"}, "mcpServers": {"mcp-servers", "tools"}, "sandboxes": {"sandboxes", "large"},
		"agents": {"agents", nameIn(agent)},
	})
	if len(requests) < 70 {
		t.Fatalf("found only %d requests in the code: %q", len(requests), requests)
	}
	for _, request := range requests {
		if slices.Contains(anyones, request) {
			continue
		}
		method, path, _ := strings.Cut(values.Replace(request), " ")
		if strings.ContainsAny(path, "{}") {
			t.Errorf("the test has no value for %s", request)
			continue
		}
		want := http.StatusNotFound
		if !strings.Contains(request, "{space}/") && !strings.Contains(request, "{session}") && !strings.Contains(request, "{file}") {
			want = http.StatusForbidden
		}
		body := ""
		if method == "POST" || method == "PUT" {
			body = "{}"
		}
		// What some look at before who asks is as it should be.
		if status := s.statusOf(sam, method, path+"?name=a&path=a&query=a&end=1&command=true", body, "", ""); status != want {
			t.Errorf("%s by who has no role: status %d, want %d", request, status, want)
		}
	}
}
