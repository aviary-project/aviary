package app

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/store/storetest"
)

// edit is the URI of Aviary's edit extension.
const edit = "https://github.com/baleian/aviary/blob/main/docs/src/content/docs/reference/extensions/edit/v1.md"

// editing returns a message in place of those of the tasks from replaces up to latest.
func editing(context string, replaces, latest a2a.TaskID, text string) *a2a.Message {
	message := saying(context, text)
	message.Metadata = map[string]any{edit: map[string]any{"replaces": string(replaces), "latest": string(latest)}}
	return message
}

// An edited message takes the place of an earlier one and of what came after it. Those are
// no turns of the session any more, and stay among the agent's tasks.
func TestEditingAMessage(t *testing.T) {
	t.Parallel()
	s := install(t).supervisor()
	agent := s.agent()
	remote := s.remote(agent, a2a.TransportProtocolJSONRPC)
	run := func(sent *a2a.Task) [][2]int {
		t.Helper()
		given := s.service.TurnWith(t, string(sent.ID))
		given.Tell("started", map[string]any{"harness_session_id": "s-1"})
		given.Tell("finished", map[string]any{"stop_reason": "end_turn"})
		eventually(t, "the task completes", func() bool { return task(t, remote, sent.ID).Status.State == a2a.TaskStateCompleted })
		return given.Replaced
	}
	var context string
	var tasks []a2a.TaskID
	for n := range 3 {
		sent := tell(t, remote, saying(context, fmt.Sprint("message ", n+1)))
		context, tasks = sent.ContextID, append(tasks, sent.ID)
		run(sent)
	}
	shows := func(want ...a2a.TaskID) []v1.Turn {
		t.Helper()
		var listed v1.Turns
		s.request("GET", "/v1/sessions/"+context+"/turns", "", &listed)
		var shown []a2a.TaskID
		for _, turn := range slices.Backward(listed.Turns) {
			shown = append(shown, a2a.TaskID(turn.ID))
		}
		if !slices.Equal(shown, want) {
			t.Errorf("turns = %v, want %v", shown, want)
		}
		return listed.Turns
	}
	refused := func(what string, message *a2a.Message, kind error, code string) {
		t.Helper()
		_, err := remote.SendMessage(t.Context(), &a2a.SendMessageRequest{Message: message, Config: &a2a.SendMessageConfig{ReturnImmediately: true}})
		if !errors.Is(err, kind) || codeOf(err) != code {
			t.Errorf("%s: %v (%s), want %s", what, err, codeOf(err), code)
		}
	}

	followed := s.followSession("", context, "")
	message := editing(context, tasks[1], tasks[2], "message 2, edited")
	edited := tell(t, remote, message)
	if told := nextEvent(t, followed).told; told.Task != string(edited.ID) || told.Seq != 4 || told.Replaces != 2 {
		t.Errorf("the session's stream tells %+v", told)
	}
	if edited.ContextID != context {
		t.Errorf("the edited message has context %s, want %s", edited.ContextID, context)
	}
	shows(tasks[0], edited.ID)
	refused("while a task goes on", editing(context, tasks[0], edited.ID, "no"), a2a.ErrUnsupportedOperation, "session_busy")
	// A lost answer is asked for again, now and once the task has ended.
	if again := tell(t, remote, message); again.ID != edited.ID {
		t.Errorf("sent again, the message has another task")
	}
	if replaced := run(edited); !slices.Equal(replaced, [][2]int{{2, 3}}) {
		t.Errorf("the harness forgets %v", replaced)
	}
	if again := tell(t, remote, message); again.ID != edited.ID {
		t.Errorf("sent again after its task ended, the message has another task")
	}
	listed, err := remote.ListTasks(t.Context(), &a2a.ListTasksRequest{ContextID: context})
	if err != nil || len(listed.Tasks) != 4 || listed.TotalSize != 4 {
		t.Errorf("%d tasks of %d, %v", len(listed.Tasks), listed.TotalSize, err)
	}
	if replaced := task(t, remote, tasks[1]); replaced.ID != tasks[1] || replaced.Status.State != a2a.TaskStateCompleted || replaced.Metadata != nil {
		t.Errorf("a replaced task = %+v", replaced)
	}
	s.refused(http.StatusNotFound, "GET", "/v1/sessions/"+context+"/turns?turn="+string(tasks[1]), "")
	s.refused(http.StatusNotFound, "GET", "/v1/sessions/"+context+"/turns/"+string(tasks[1])+"/follow-ups", "")

	// Those who ask are told which tasks were replaced, and which a message can replace.
	asking := s.remote(agent, a2a.TransportProtocolJSONRPC, edit, activity)
	if listed, err = asking.ListTasks(t.Context(), &a2a.ListTasksRequest{ContextID: context}); err != nil {
		t.Fatal(err)
	}
	for _, listed := range append(listed.Tasks, task(t, asking, tasks[2]), task(t, asking, edited.ID)) {
		told, _ := listed.Metadata[edit].(map[string]any)
		replaced := slices.Contains(tasks[1:], listed.ID)
		if told["replaced"] != replaced || told["replaceable"] != !replaced {
			t.Errorf("of task %d is told %v", slices.Index(tasks, listed.ID)+1, told)
		}
		if record, _ := listed.Metadata[activity].(map[string]any); (record["replaces"] == 2.0) != (listed.ID == edited.ID) {
			t.Errorf("the record of task %s replaces %v", listed.ID, record["replaces"])
		}
	}
	for _, turn := range shows(tasks[0], edited.ID) {
		if !turn.Replaceable || (turn.Replaces == 2) != (turn.Seq == 4) {
			t.Errorf("turn %d is replaceable %t, and replaces %d", turn.Seq, turn.Replaceable, turn.Replaces)
		}
	}

	elsewhere := tell(t, remote, saying("", "elsewhere"))
	run(elsewhere)
	refused("for a task that is replaced", editing(context, tasks[1], edited.ID, "no"), a2a.ErrUnsupportedOperation, "context_changed")
	refused("from before the last task", editing(context, tasks[0], tasks[2], "no"), a2a.ErrUnsupportedOperation, "context_changed")
	refused("without a context", editing("", tasks[0], edited.ID, "no"), a2a.ErrInvalidParams, "")
	refused("without the task", editing(context, "", edited.ID, "no"), a2a.ErrInvalidParams, "")
	refused("without the last task", editing(context, tasks[0], "", "no"), a2a.ErrInvalidParams, "")
	refused("for a task of another context", editing(context, elsewhere.ID, edited.ID, "no"), a2a.ErrInvalidParams, "")
	refused("for a task that is not there", editing(context, a2a.TaskID(uuid.NewString()), edited.ID, "no"), a2a.ErrInvalidParams, "")
	storetest.Exec(t, s.database, "update turns set replaceable = false where id = $1", edited.ID)
	refused("for a task that the agent cannot go back to", editing(context, edited.ID, edited.ID, "no"), a2a.ErrUnsupportedOperation, "not_replaceable")
	storetest.Exec(t, s.database, "update turns set replaceable = true where id = $1", edited.ID)
	toTask := editing(context, tasks[0], edited.ID, "no")
	toTask.TaskID = tasks[0]
	refused("to a task", toTask, a2a.ErrInvalidParams, "")
	shows(tasks[0], edited.ID)

	if replaced := run(tell(t, remote, editing(context, tasks[0], edited.ID, "message 1, edited"))); !slices.Equal(replaced, [][2]int{{1, 4}}) {
		t.Errorf("for the first message the harness forgets %v", replaced)
	}
}
