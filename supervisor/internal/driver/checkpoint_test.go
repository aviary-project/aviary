package driver

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

// What the runner tells of the conversation, as it writes it.
func TestEventsOfTheConversation(t *testing.T) {
	raw, err := os.ReadFile("../../../test/turn-control/examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples struct {
		Conversation struct{ Started, Finished, Failed json.RawMessage }
	}
	if err := json.Unmarshal(raw, &examples); err != nil {
		t.Fatal(err)
	}
	remembered, err := rememberedBy(examples.Conversation.Started)
	if want := (&store.Remembered{Turns: [][2]int32{{1, 2}, {4, 6}}, Left: true, Waiting: "2"}); err != nil || !reflect.DeepEqual(remembered, want) {
		t.Errorf("the harness has %+v, %v, want %+v", remembered, err, want)
	}
	usage := &store.Usage{TotalTokens: 30, InputTokens: 20, OutputTokens: 10}
	for name, end := range map[string]struct {
		data json.RawMessage
		want store.Outcome
	}{
		"finished": {examples.Conversation.Finished, store.Outcome{StopReason: "end_turn", Usage: usage, Fixed: [][2]int32{{2, 2}, {5, 6}}}},
		"failed":   {examples.Conversation.Failed, store.Outcome{Failure: store.Failure{Reason: store.FailureHarness, Message: "no"}, Usage: usage}},
	} {
		outcome, _, err := runnerOutcome(sandbox.Event{Name: name, Data: end.data})
		if err != nil || !reflect.DeepEqual(*outcome, end.want) {
			t.Errorf("%s: %+v, %v, want %+v", name, outcome, err, end.want)
		}
	}
}
