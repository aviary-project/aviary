package metrics

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

// scrape returns the lines of the metrics that the handler serves.
func scrape(t *testing.T, from interface{ Handler() http.Handler }) []string {
	t.Helper()
	answer := httptest.NewRecorder()
	from.Handler().ServeHTTP(answer, httptest.NewRequest("GET", "/metrics", nil))
	body, err := io.ReadAll(answer.Body)
	if err != nil || answer.Code != http.StatusOK {
		t.Fatalf("scrape: %d %s %v", answer.Code, body, err)
	}
	return strings.Split(string(body), "\n")
}

func expect(t *testing.T, lines []string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		if !slices.Contains(lines, want) {
			t.Errorf("metrics lack %s", want)
		}
	}
}

// The series of a sandbox are there before its first event, so that this one counts,
// and as long as an agent runs in it.
func TestSeriesOfSandboxes(t *testing.T) {
	codex, opencode := store.SandboxName{Space: "team-a", Name: "codex"}, store.SandboxName{Space: "team-a", Name: "opencode"}
	names, failure := []store.SandboxName{codex, opencode}, error(nil)
	m := New(func(context.Context) ([]store.SandboxName, error) { return names, failure })
	const started, failed = `aviary_turn_startup_duration_seconds_count{sandbox="codex",space="team-a"} `, `aviary_turn_startup_failures_total{sandbox="codex",space="team-a"} `
	const outOfMemory, other = `aviary_sandboxes_crashed_total{reason="out_of_memory",sandbox="codex",space="team-a"} `, `aviary_sandboxes_crashed_total{reason="other",sandbox="codex",space="team-a"} `
	expect(t, scrape(t, m), started+"0", failed+"0", outOfMemory+"0", other+"0")

	now := time.Now()
	m.Started(codex, time.Second)
	m.Ended(codex, store.Turn{State: store.TurnFailed, Failure: &store.Failure{Reason: store.FailureStartup}})
	// These did not fail to start.
	m.Ended(codex, store.Turn{State: store.TurnFailed, Failure: &store.Failure{Reason: store.FailureRunner}, StartedAt: &now, EndedAt: &now})
	m.Ended(codex, store.Turn{State: store.TurnFailed, Failure: &store.Failure{Reason: store.FailureRewind}})
	m.Ended(codex, store.Turn{State: store.TurnCancelled})
	m.Crashed(codex, true)
	want := []string{started + "1", failed + "1", outOfMemory + "1", other + "0"}
	expect(t, scrape(t, m), want...)

	failure = errors.New("the database is away")
	expect(t, scrape(t, m), want...)

	names, failure = []store.SandboxName{opencode}, nil
	lines := scrape(t, m)
	expect(t, lines, `aviary_turn_startup_failures_total{sandbox="opencode",space="team-a"} 0`)
	if left := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, `sandbox="codex"`) }); left >= 0 {
		t.Errorf("no agent runs in codex any more, and there is %s", lines[left])
	}
}

func TestWorkerRoom(t *testing.T) {
	workers, failure := []sandbox.Worker{{Name: "worker-a", Total: sandbox.Room{Sandboxes: 10, CPU: 7500, Memory: 16 << 30}}}, error(nil)
	m := New(nil)
	m.Workers(func(context.Context) ([]sandbox.Worker, error) { return workers, failure })
	expect(t, scrape(t, m), `aviary_worker_cpu_cores{worker="worker-a"} 7.5`, `aviary_worker_memory_bytes{worker="worker-a"} 1.7179869184e+10`)

	// Whatever else there is to tell does not depend on Substrate.
	workers, failure = nil, errors.New("Substrate is away")
	expect(t, scrape(t, m), "aviary_turns_followed 0")
}

func TestDatabaseWait(t *testing.T) {
	m := New(nil)
	waited := time.Duration(0)
	m.DatabaseWait(func() time.Duration { return waited })
	expect(t, scrape(t, m), "aviary_database_wait_seconds_total 0")
	waited = 1500 * time.Millisecond
	expect(t, scrape(t, m), "aviary_database_wait_seconds_total 1.5")
}
