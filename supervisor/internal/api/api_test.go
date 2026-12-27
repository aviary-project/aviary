package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"

	v1 "aviary/api/v1"
)

// patience is how long a test waits for what should happen. It leaves room for
// a busy computer.
const patience = 30 * time.Second

// gone is the connection of a client that went away.
type gone struct{ http.ResponseWriter }

func (gone) Write([]byte) (int, error) {
	return 0, &net.OpError{Op: "write", Err: syscall.EPIPE}
}

// The characters of markup and code take a byte each.
func TestResponseKeepsCode(t *testing.T) {
	t.Parallel()
	w := httptest.NewRecorder()
	code := `if a < b && b > c {}`
	respond(w, http.StatusOK, v1.WorkEvent{Type: code, Data: json.RawMessage(`{"text":"` + code + `"}`)})
	if got := strings.Count(w.Body.String(), code); got != 2 {
		t.Errorf("%d of 2 texts are as they were: %s", got, w.Body)
	}
}

// A client that goes away is no failure of the server, as what fails for a
// client that waits is.
func TestClientLeaves(t *testing.T) {
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })

	ctx, leave := context.WithCancel(t.Context())
	answer := httptest.NewRecorder()
	handler(func(_ http.ResponseWriter, r *http.Request) error {
		leave()
		return fmt.Errorf("list agents: %w", r.Context().Err())
	}).ServeHTTP(answer, httptest.NewRequestWithContext(ctx, "GET", "/v1/spaces/default/agents", nil))
	if answer.Code != statusClientLeft {
		t.Errorf("a request whose client left has the status %d, want %d", answer.Code, statusClientLeft)
	}
	respond(gone{httptest.NewRecorder()}, http.StatusOK, "too late")
	if logged.Len() > 0 {
		t.Errorf("logged for a client that left: %s", &logged)
	}

	answer = httptest.NewRecorder()
	handler(func(http.ResponseWriter, *http.Request) error {
		return errors.New("the database is out of order")
	}).ServeHTTP(answer, httptest.NewRequest("GET", "/v1/spaces/default/agents", nil))
	if answer.Code != http.StatusInternalServerError || !strings.Contains(logged.String(), "out of order") {
		t.Errorf("a request that failed has the status %d, and the log says %q", answer.Code, &logged)
	}
	logged.Reset()
	respond(httptest.NewRecorder(), http.StatusOK, func() {})
	if !strings.Contains(logged.String(), "unsupported type") {
		t.Errorf("a response that is no JSON is logged as %q", &logged)
	}
}
