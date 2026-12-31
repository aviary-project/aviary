package sandboxtest

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"aviary/supervisor/internal/sandbox"
)

func TestServiceKeepsTheContract(t *testing.T) {
	s := New(t)
	Contract(t, s, s.Slow)
}

type reader func([]byte) (int, error)

func (r reader) Read(p []byte) (int, error) { return r(p) }

// A command can be on its way to the runner as the sandbox crashes. An event stream that
// it opened afterwards would never be cut off.
func TestNoRunnerAnswersOnceItsSandboxCrashed(t *testing.T) {
	s, session := New(t), uuid.New()
	name := sandbox.ID("team-a", session)
	if err := s.CreateAtespace(t.Context(), "team-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(t.Context(), sandbox.Request{Session: session, Atespace: "team-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resume(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	command := strings.NewReader(`{"stop_earlier": {"session_id": "` + session.String() + `", "turn_seq": 1}}`)
	request := httptest.NewRequest("POST", "/"+url.PathEscape(name)+"/control", reader(func(p []byte) (int, error) {
		s.Crash(name, "its node is gone")
		return command.Read(p)
	}))
	answer := httptest.NewRecorder()
	defer func() {
		if recover() != http.ErrAbortHandler {
			t.Errorf("the runner answers %d %s", answer.Code, answer.Body)
		}
	}()
	s.server.Config.Handler.ServeHTTP(answer, request)
}
