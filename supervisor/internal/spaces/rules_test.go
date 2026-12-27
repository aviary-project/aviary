package spaces

import (
	"strings"
	"testing"

	"aviary/supervisor/internal/store"
)

// An agent keeps its harness, also when the installation has it no longer, and a new
// one has one of the installation's.
func TestCheckHarness(t *testing.T) {
	t.Parallel()
	rules := Rules{Harnesses: []string{"codex", "opencode"}}
	had := &store.Agent{Name: "reviewer", Harness: "gone"}
	for _, test := range []struct {
		rules   Rules
		had     *store.Agent
		harness string
		why     string
	}{
		{rules, nil, "codex", ""},
		{rules, nil, "gone", "harness must be one of codex, opencode"},
		{Rules{}, nil, "codex", "the installation has no harness"},
		{rules, had, "gone", ""},
		{rules, had, "codex", "that of reviewer is gone"},
	} {
		err := test.rules.CheckHarness(test.had, store.Agent{Name: "reviewer", Harness: test.harness})
		if (err == nil) != (test.why == "") || err != nil && !strings.Contains(err.Error(), test.why) {
			t.Errorf("an agent of %s in place of %+v: %v, want %q", test.harness, test.had, err, test.why)
		}
	}
}
