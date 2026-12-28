package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	v1 "aviary/api/v1"
)

func TestRefusals(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/spaces/team-a/agents/missing" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"code": "not_found", "message": "no such resource"}`))
			return
		}
		if r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()
	api := New(server.URL+"/", server.Client())

	_, err := api.Agents("team-a").Get(context.Background(), "missing")
	if !NotFound(err) || err.Error() != "no such resource" {
		t.Errorf("Get of a missing agent: %v", err)
	}
	_, err = api.Agents("team-a").Create(context.Background(), "a", v1.Agent{})
	if refusal, ok := err.(*Error); !ok || refusal.Status != http.StatusBadGateway || err.Error() != "Bad Gateway" {
		t.Errorf("Create behind a proxy that fails: %v", err)
	}
}

// A replacement of a resource as the client read it sends its version in
// If-Match, and a request to create one that there must be none of its name.
// Refusals because the resource changed meanwhile and because there is one are told
// apart, though the status of both is the same.
func TestCreatingAndReplacing(t *testing.T) {
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, strings.Join([]string{r.Method, r.URL.Path, r.Header.Get("If-Match"), r.Header.Get("If-None-Match")}, " "))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPreconditionFailed)
		if r.Header.Get("If-Match") != "" {
			w.Write([]byte(`{"code": "changed", "message": "it changed since you read it: read it again"}`))
			return
		}
		w.Write([]byte(`{"code": "exists", "message": "there is one of the name already"}`))
	}))
	defer server.Close()
	api := New(server.URL, server.Client())

	if _, err := api.Agents("team-a").Replace(context.Background(), "a", v1.Agent{}, time.UnixMicro(1733480000123456)); !Changed(err) {
		t.Errorf("Replace of an agent that changed: %v, want Changed", err)
	}
	if _, err := api.Providers("team-a").Create(context.Background(), "p", v1.Provider{}); err == nil || Changed(err) || err.Error() != "there is one of the name already" {
		t.Errorf("Create of a provider that there is: %v, want that there is one", err)
	}
	if want := []string{`PUT /v1/spaces/team-a/agents/a "1733480000123456" `, `PUT /v1/spaces/team-a/model-providers/p  *`}; !slices.Equal(asked, want) {
		t.Errorf("asked = %q, want %q", asked, want)
	}
}

func TestServer(t *testing.T) {
	for _, test := range []struct{ flag, environment, want string }{
		{"", "", ""},
		{"https://aviary.example.com/", "http://other.example.com", "https://aviary.example.com"},
		{"", "http://127.0.0.1:8080", "http://127.0.0.1:8080"},
	} {
		if got, err := Server(test.flag, test.environment); err != nil || got != test.want {
			t.Errorf("Server(%q, %q) = %q, %v, want %q", test.flag, test.environment, got, err, test.want)
		}
	}
	if _, err := Server("aviary.example.com", ""); err == nil {
		t.Error("Server took an address without a scheme")
	}
}

func TestLargeTurnPage(t *testing.T) {
	field := strings.Repeat("x", 3800)
	item := `{"type":"tool_call","title":"` + field + `","input":"` + field + `","output":"` + field + `"}`
	turn := `{"items":[` + strings.Repeat(item+",", 31) + item + `]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"turns":[`+turn)
		if r.URL.Query().Get("limit") == "50" {
			for range 49 {
				io.WriteString(w, ",")
				io.WriteString(w, turn)
			}
			io.WriteString(w, `]}`)
		}
	}))
	defer server.Close()
	api := New(server.URL, server.Client())
	turns, err := api.Turns(t.Context(), "s", 0, 50)
	if err != nil || len(turns) != 50 || len(turns[49].Items) != 32 || string(turns[49].Items[31]) != item {
		t.Fatalf("got %d turns, want the full page: %v", len(turns), err)
	}
	if partial, err := api.Turns(t.Context(), "s", 0, 1); err == nil || partial != nil {
		t.Fatalf("got %d turns from a truncated page: %v", len(partial), err)
	}
}

func TestSessionEvents(t *testing.T) {
	var resumed string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sessions/s1/events" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		resumed = r.Header.Get("Last-Event-ID")
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("event: session\ndata: {\"id\": \"s1\", \"sandbox\": \"asleep\"}\n\n" +
			": keep-alive\n\nid: 1-0\nevent: task\ndata: {\"task\": \"t1\", \"seq\": 1}\n\n" +
			": keep-alive\n\nid: 2-0\nevent: task\ndata: {\"task\": \"t2\", \"seq\": 2, \"sender\": {\"issuer\": \"i\", \"subject\": \"mia\", \"name\": \"Mia\"}}\n\n" +
			"id: 3-0\nevent: other\ndata: {}\n\nid: 4-0\nevent: context\ndata: {\"used\": 18342, \"size\": 258400}\n\n" +
			"id: 5-0\nevent: sandbox\ndata: {\"task\": \"t3\", \"state\": \"waking\"}\n\n"))
	}))
	defer server.Close()
	api := New(server.URL, server.Client())

	stream, err := api.SessionEvents(context.Background(), "s1", "0-1")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if resumed != "0-1" {
		t.Errorf("Last-Event-ID = %q, want 0-1", resumed)
	}
	// The session as it is comes first, without an ID.
	if session, err := stream.Next(); err != nil || session.Session == nil || session.Session.Sandbox != "asleep" || stream.Last() != "0-1" {
		t.Errorf("the session event = %+v after %q, %v", session, stream.Last(), err)
	}
	first, err := stream.Next()
	if err != nil || first.Task == nil || first.Task.Task != "t1" || first.Task.Seq != 1 || stream.Last() != "1-0" {
		t.Errorf("the first event = %+v after %q, %v", first, stream.Last(), err)
	}
	second, err := stream.Next()
	if err != nil || second.Task == nil || second.Task.Task != "t2" || second.Task.Sender == nil || second.Task.Sender.Name != "Mia" ||
		stream.Last() != "2-0" {
		t.Errorf("the second event = %+v after %q, %v", second, stream.Last(), err)
	}
	// An event that the client does not know is skipped.
	third, err := stream.Next()
	if err != nil || third.Context == nil || *third.Context != (v1.ContextWindow{Used: 18342, Size: 258400}) || stream.Last() != "4-0" {
		t.Errorf("the third event = %+v after %q, %v", third, stream.Last(), err)
	}
	fourth, err := stream.Next()
	if err != nil || fourth.Sandbox == nil || *fourth.Sandbox != (v1.SandboxEvent{Task: "t3", State: "waking"}) || stream.Last() != "5-0" {
		t.Errorf("the fourth event = %+v after %q, %v", fourth, stream.Last(), err)
	}
	if _, err := stream.Next(); err != io.EOF {
		t.Errorf("the end of the stream = %v, want io.EOF", err)
	}

	if _, err := api.SessionEvents(context.Background(), "missing", ""); !NotFound(err) {
		t.Errorf("the events of a missing session: %v", err)
	}
}

// A space's stream tells what changes in it, each as it is now, and what is
// gone. Events that the client does not know are skipped.
func TestSpaceEvents(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/spaces/team-a/events" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("event: agent\ndata: {\"name\": \"reviewer\"}\n\n: keep-alive\n\n" +
			"event: other\ndata: {}\n\n" +
			"event: session\ndata: {\"id\": \"s1\", \"agent\": \"reviewer\", \"sandbox\": \"asleep\"}\n\n" +
			"event: deleted\ndata: {\"kind\": \"mcp_server\", \"name\": \"docs\"}\n\n"))
	}))
	defer server.Close()
	api := New(server.URL, server.Client())
	stream, err := api.SpaceEvents(context.Background(), "team-a")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if event, err := stream.Next(); err != nil || event.Agent == nil || event.Agent.Name != "reviewer" {
		t.Errorf("the first event = %+v, %v, want the agent", event, err)
	}
	if event, err := stream.Next(); err != nil || event.Session == nil || event.Session.Sandbox != "asleep" {
		t.Errorf("the second event = %+v, %v, want the session", event, err)
	}
	if event, err := stream.Next(); err != nil || event.Deleted == nil || *event.Deleted != (v1.Deleted{Kind: "mcp_server", Name: "docs"}) {
		t.Errorf("the third event = %+v, %v, want what is gone", event, err)
	}
	if _, err := stream.Next(); err != io.EOF {
		t.Errorf("the end of the stream = %v, want io.EOF", err)
	}
	if _, err := api.SpaceEvents(context.Background(), "missing"); !NotFound(err) {
		t.Errorf("the events of a missing space: %v", err)
	}
}

func TestHistoryAcrossShortPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RawQuery {
		case "limit=3":
			io.WriteString(w, `{"turns":[{"seq":4}]}`)
		case "before=4&limit=2":
			io.WriteString(w, `{"turns":[{"seq":3},{"seq":2}]}`)
		default:
			t.Errorf("unexpected query %q", r.URL.RawQuery)
			http.Error(w, "unexpected query", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	turns, err := New(server.URL, server.Client()).History(t.Context(), "s", 3)
	if err != nil || len(turns) != 3 || turns[0].Seq != 4 || turns[1].Seq != 3 || turns[2].Seq != 2 {
		t.Fatalf("history = %+v, %v", turns, err)
	}
}
