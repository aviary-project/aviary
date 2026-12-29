package metrics

import (
	"context"
	"testing"
	"time"

	"aviary/supervisor/internal/store"
)

// counts is a store that holds the given sandboxes and unfinished turns.
type counts struct {
	awake []store.AwakeSandboxes
	turns []store.UnfinishedTurn
}

func (counts) SandboxCounts(context.Context) (map[string]int, error) {
	return map[string]int{store.SandboxAwake: 3}, nil
}

func (c counts) AwakeSandboxes(context.Context) ([]store.AwakeSandboxes, error) { return c.awake, nil }

func (c counts) UnfinishedTurns(context.Context) ([]store.UnfinishedTurn, error) { return c.turns, nil }

// Turns are counted by how far they have come, with the age of the oldest of each
// kind.
func TestStateCountsTurns(t *testing.T) {
	expect(t, scrape(t, NewState(counts{turns: []store.UnfinishedTurn{
		{State: store.TurnQueued, Age: 90 * time.Second},
		{State: store.TurnQueued, Age: 30 * time.Second},
		// Starting: dispatched, and followed before the harness has the
		// message.
		{State: store.TurnDispatching, Age: 2 * time.Second},
		{State: store.TurnRunning, Age: 5 * time.Second},
		{State: store.TurnRunning, Started: true, Age: 10 * time.Minute},
		{State: store.TurnRunning, Started: true, Waiting: true, Age: 45 * time.Second},
		{State: store.TurnRunning, Started: true, Waiting: true, Age: 20 * time.Second},
	}})),
		`aviary_turns{state="queued"} 2`,
		`aviary_turns_oldest_age_seconds{state="queued"} 90`,
		`aviary_turns{state="starting"} 2`,
		`aviary_turns_oldest_age_seconds{state="starting"} 5`,
		`aviary_turns{state="running"} 1`,
		`aviary_turns_oldest_age_seconds{state="running"} 600`,
		`aviary_turns{state="awaiting_approval"} 2`,
		`aviary_turns_oldest_age_seconds{state="awaiting_approval"} 45`,
		`aviary_turns{state="quarantined"} 0`,
		`aviary_turns_oldest_age_seconds{state="quarantined"} 0`,
	)
	expect(t, scrape(t, NewState(counts{turns: []store.UnfinishedTurn{{State: store.TurnRunning, Started: true, Quarantined: true, Age: 2 * time.Minute}}})),
		`aviary_turns{state="quarantined"} 1`, `aviary_turns_oldest_age_seconds{state="quarantined"} 120`, `aviary_turns{state="running"} 0`)
}

func TestStateTellsWhatSandboxesTake(t *testing.T) {
	expect(t, scrape(t, NewState(counts{awake: []store.AwakeSandboxes{
		{SandboxName: store.SandboxName{Space: "team-a", Name: "codex"}, Agent: "coder", Worker: "worker-a", Count: 2, Size: store.Size{CPU: 3500, Memory: 5 << 30}},
		{SandboxName: store.SandboxName{Space: "team-a", Name: "codex"}, Agent: "coder", Worker: "worker-b", Count: 1, Size: store.Size{CPU: 1000, Memory: 1 << 30}},
	}})),
		`aviary_sandboxes{state="awake"} 3`,
		`aviary_awake_sandboxes{agent="coder",sandbox="codex",space="team-a",worker="worker-a"} 2`,
		`aviary_awake_sandbox_cpu_cores{agent="coder",sandbox="codex",space="team-a",worker="worker-a"} 3.5`,
		`aviary_awake_sandbox_memory_bytes{agent="coder",sandbox="codex",space="team-a",worker="worker-a"} 5.36870912e+09`,
		`aviary_awake_sandboxes{agent="coder",sandbox="codex",space="team-a",worker="worker-b"} 1`,
	)
}
