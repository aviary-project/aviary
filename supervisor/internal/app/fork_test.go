package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/sandbox"
)

// The owner of a session forks it over the API. The fork is a session like any other, in the
// API and over A2A: it has what was said, with a file of its own for each that a message
// names, and goes on in a sandbox of its own.
func TestForkingASession(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	agent := s.agent()
	remote := s.remote(agent, a2a.TransportProtocolJSONRPC)
	_, file := s.upload(agent, "notes.txt", "text/plain", strings.NewReader("to do"), 5)
	run := func(message *a2a.Message) (*a2a.Task, string) {
		t.Helper()
		sent := tell(t, remote, message)
		given := s.service.TurnWith(t, string(sent.ID))
		given.Tell("started", started)
		given.Tell("message.delta", map[string]any{"text": "It is short."})
		given.Tell("finished", finished)
		eventually(t, "the task completes", func() bool { return task(t, remote, sent.ID).Status.State == a2a.TaskStateCompleted })
		return sent, given.Sandbox
	}
	first, home := run(naming("", "Read it.", file.URL))
	at := "/v1/sessions/" + first.ContextID
	s.request("PUT", at, `{"title": "The notes"}`, nil)
	told := s.followSpace("", "default")

	var fork, was v1.Session
	if status := s.request("POST", at+"/fork", "", &fork); status != http.StatusCreated {
		t.Fatalf("fork: status %d, %+v", status, fork)
	}
	s.request("GET", at, "", &was)
	if fork.ID == was.ID || fork.Agent != was.Agent || fork.Space != was.Space || fork.Title != "The notes" || fork.Owner != was.Owner || fork.Sandbox != "asleep" ||
		fork.Turns != 1 || fork.LastTurn == nil || fork.LastTurn.ID == was.LastTurn.ID || fork.LastTurn.State != "completed" || !fork.CreatedAt.After(was.CreatedAt) || fork.Usage != (v1.Usage{}) {
		t.Errorf("the fork is %+v, with the turn %+v, of %+v", fork, fork.LastTurn, was)
	}
	eventually(t, "those who follow the space hear of it", func() bool {
		select {
		case event := <-told:
			return strings.Contains(string(event.data), fork.ID)
		default:
			return false
		}
	})
	var listed v1.Sessions
	if s.request("GET", "/v1"+agent+"/sessions?order=active", "", &listed); len(listed.Sessions) != 2 || listed.Sessions[0].ID != fork.ID {
		t.Errorf("the agent's sessions are %+v", listed.Sessions)
	}

	// The same was said in both.
	texts := func(context string) (said []string) {
		t.Helper()
		tasks, err := remote.ListTasks(t.Context(), &a2a.ListTasksRequest{ContextID: context})
		if err != nil {
			t.Fatal(err)
		}
		for _, listed := range slices.Backward(tasks.Tasks) {
			read := task(t, remote, listed.ID)
			if read.ContextID != context {
				t.Errorf("the task %s is of the context %s, want %s", read.ID, read.ContextID, context)
			}
			for _, message := range read.History {
				if message.TaskID != read.ID || message.ContextID != context {
					t.Errorf("a message of the task %s names %s in %s", read.ID, message.TaskID, message.ContextID)
				}
				said = append(said, message.Parts[0].Text())
			}
		}
		return said
	}
	if got, want := texts(fork.ID), []string{"Read it.", "It is short."}; !slices.Equal(got, want) {
		t.Errorf("in the fork was said %q, want %q", got, want)
	}
	var turns v1.Turns
	s.request("GET", "/v1/sessions/"+fork.ID+"/turns", "", &turns)
	var message a2a.Message
	if len(turns.Turns) != 1 || json.Unmarshal(turns.Turns[0].Message, &message) != nil || len(message.Parts) != 2 {
		t.Fatalf("the turns of the fork are %+v", turns.Turns)
	}
	copied, _ := message.Parts[1].Content.(a2a.URL)
	if _, body := s.download(string(copied), ""); string(copied) == file.URL || body != "to do" {
		t.Errorf("the file of the fork at %s has %q", copied, body)
	}

	// Each goes on by itself, whatever becomes of the other.
	if _, in := run(saying(fork.ID, "And in the fork?")); in == home {
		t.Errorf("the fork runs in the sandbox of the session")
	}
	if _, in := run(saying(was.ID, "And here?")); in != home {
		t.Errorf("the session runs in %s, want %s", in, home)
	}
	for _, step := range []string{at, at + "/record"} {
		if status := s.request("DELETE", step, "", nil); status != http.StatusOK && status != http.StatusNoContent {
			t.Fatalf("delete %s: status %d", step, status)
		}
	}
	if got, want := texts(fork.ID), []string{"Read it.", "It is short.", "And in the fork?", "It is short."}; !slices.Equal(got, want) {
		t.Errorf("in the fork was said %q, want %q", got, want)
	}
	if _, body := s.download(string(copied), ""); body != "to do" {
		t.Errorf("without the session, the file of the fork has %q", body)
	}
	s.refused(http.StatusNotFound, "POST", at+"/fork", "")

	// It can go on from an earlier turn, and has as many tasks as that leaves.
	again := "/v1/sessions/" + fork.ID + "/fork"
	var earlier v1.Session
	if status := s.request("POST", again, `{"turn": "`+fork.LastTurn.ID+`"}`, &earlier); status != http.StatusCreated || earlier.Turns != 1 {
		t.Fatalf("fork at the first turn: status %d, %+v", status, earlier)
	}
	run(saying(earlier.ID, "And before that?"))
	if got, want := texts(earlier.ID), []string{"Read it.", "It is short.", "And before that?", "It is short."}; !slices.Equal(got, want) {
		t.Errorf("in the fork at the first turn was said %q, want %q", got, want)
	}
	if tasks, err := remote.ListTasks(t.Context(), &a2a.ListTasksRequest{ContextID: earlier.ID}); err != nil || tasks.TotalSize != 2 {
		t.Errorf("the fork at the first turn has %d tasks, %v", tasks.TotalSize, err)
	}
	for _, turn := range []string{"first", uuid.Nil.String(), earlier.LastTurn.ID} {
		if code := s.refused(http.StatusNotFound, "POST", again, `{"turn": "`+turn+`"}`); code != "not_found" {
			t.Errorf("fork at the turn %q: %s", turn, code)
		}
	}

	// It can have a title of its own.
	var titled v1.Session
	if status := s.request("POST", again, `{"title": "What if"}`, &titled); status != http.StatusCreated || titled.Title != "What if" {
		t.Errorf("fork under a title: status %d, %+v", status, titled)
	}
	for _, title := range []string{"  ", strings.Repeat("a", 201)} {
		if code := s.refused(http.StatusBadRequest, "POST", again, `{"title": "`+title+`"}`); code != "invalid_request" {
			t.Errorf("fork under the title %q: %s", title, code)
		}
	}
}

// A session is not forked while something goes on in it, and says what that is.
func TestForkingABusySession(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	agent := s.agent()
	remote := s.remote(agent, a2a.TransportProtocolJSONRPC)
	sent := tell(t, remote, saying("", "hello"))
	at := "/v1/sessions/" + sent.ContextID
	refused := func(when, code, says string) {
		t.Helper()
		var why v1.Error
		if status := s.request("POST", at+"/fork", "", &why); status != http.StatusConflict || why.Code != code || !strings.Contains(why.Message, says) || strings.Contains(why.Message, "not forked") {
			t.Errorf("%s: status %d, %+v, want 409 %s that tells of %q", when, status, why, code, says)
		}
	}
	given := s.service.TurnWith(t, string(sent.ID))
	given.Tell("started", started)
	refused("while a turn runs", "session_busy", "turn")
	given.Tell("finished", finished)
	eventually(t, "the task completes", func() bool { return task(t, remote, sent.ID).Status.State == a2a.TaskStateCompleted })

	terminal, err := s.opened(sent.ContextID, "command=sleep&command=60")
	if err != nil {
		t.Fatal(err)
	}
	refused("with a terminal", "session_busy", "terminal")
	terminal.CloseNow()

	if status := s.request("PUT", "/v1"+agent, `{"sandbox": "mine", "provider": "models", "model": "a-model"}`, nil); status != http.StatusOK {
		t.Fatalf("name a sandbox that the space does not have: status %d", status)
	}
	refused("as what the space does not have", "not_forked", "mine")
	if status := s.request("DELETE", at, "", nil); status != http.StatusOK {
		t.Fatalf("end the session: status %d", status)
	}
	refused("once it has ended", "session_ended", "ended")
}

// A client that leaves gets no fork, whatever it sent, and the session is free again.
func TestLeavingAFork(t *testing.T) {
	t.Parallel()
	i := install(t)
	s := i.supervisor()
	session := s.sessionThatRan()
	name := sandbox.ID("default", uuid.MustParse(session))
	i.service.Slow(true)
	defer i.service.Slow(false)
	asks, leave := context.WithCancel(t.Context())
	request, err := http.NewRequestWithContext(asks, "POST", s.api+"/v1/sessions/"+session+"/fork", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	left := make(chan error, 1)
	go func() {
		_, err := httpClient.Do(request)
		left <- err
	}()
	eventually(t, "the sandbox falls asleep", func() bool { return i.service.State(name) == sandbox.FallingAsleep })
	leave()
	if err := <-left; !errors.Is(err, context.Canceled) {
		t.Fatal("the request ended with", err)
	}
	eventually(t, "the session is free again", func() bool {
		reserved, err := i.store.SandboxReserved(t.Context(), uuid.MustParse(session))
		return err == nil && !reserved
	})
}
