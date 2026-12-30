package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1 "aviary/api/v1"
)

// TestReliability runs the tests that put the installation of TestAviary under
// load, break something on purpose or wait for long. `make e2e-reliability` runs
// it, and `make e2e` does not.
func TestReliability(t *testing.T) {
	ready(t)
	t.Run("a turn outlives its Supervisor", handoff)
	t.Run("more sessions have turns than the workers hold", crowd)
	t.Run("turns", func(t *testing.T) {
		for _, harness := range harnesses {
			t.Run(harness+" waits on a surface for longer than on a tool", func(t *testing.T) {
				t.Parallel()
				surfaces(t, harness, awake)
			})
			t.Run(harness+" harness that hangs is ended alone", func(t *testing.T) {
				t.Parallel()
				hung(t, harness)
			})
			t.Run(harness+" background command prints 50 MB", func(t *testing.T) {
				t.Parallel()
				loud(t, harness)
			})
		}
		t.Run("a sandbox that runs out of memory says so", func(t *testing.T) {
			t.Parallel()
			outOfMemory(t)
		})
	})
}

// Some harnesses time out a tool call after a minute of awake time.
const awake = 65 * time.Second

// Run alone so the followed turn identifies exactly one pod.
func handoff(t *testing.T) {
	const supervisors = "app.kubernetes.io/name=aviary,app.kubernetes.io/component=supervisor"
	eventually(t, soon, "expected a budget for one Supervisor eviction", func() bool {
		budget, err := cluster.PolicyV1().PodDisruptionBudgets(system).Get(ctx, "aviary-supervisor", metav1.GetOptions{})
		return err == nil && budget.Status.CurrentHealthy == 2 && budget.Status.DisruptionsAllowed == 1
	})
	// Background work outlives the Supervisor too, where a harness reports it.
	var c *conversation
	var children []v1.Work
	word := unique("child")
	for _, harness := range harnesses {
		c = talk(t, agentOf(t, harness))
		// A harness can make an additional model request to name a new session.
		c.run("say ready")
		if tracked := workOf(t, c.session, false).Tracked; tracked != nil && *tracked {
			children = twoSubagents(t, c, word)
			break
		}
	}
	words := unique("start") + strings.Repeat(" word", 24) + " " + unique("end")
	message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("drawl "+words))
	task := c.tell(message)
	eventually(t, patience, "no partial output before handoff", func() bool {
		read, err := c.remote.GetTask(ctx, &a2a.GetTaskRequest{ID: task.ID})
		return err == nil && read.Status.State == a2a.TaskStateWorking && len(read.Artifacts) > 0
	})

	var owner *corev1.Pod
	for _, pod := range pods(t, system, supervisors) {
		count := total(podMetrics(t, pod.Name), "aviary_turns_followed ")
		if count == 0 {
			continue
		}
		if count != 1 || owner != nil {
			t.Fatal("cannot identify a single follower")
		}
		owner = &pod
	}
	if owner == nil {
		t.Fatal("no Supervisor follows the running turn")
	}
	start := time.Now()
	t.Logf("replacing %s while it follows %s", owner.Name, task.ID)
	if err := cluster.CoreV1().Pods(system).EvictV1(ctx, &policyv1.Eviction{
		ObjectMeta:    metav1.ObjectMeta{Name: owner.Name, Namespace: system},
		DeleteOptions: &metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &owner.UID}},
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, patience, "the replacement Supervisors did not become ready", func() bool {
		ready := 0
		for _, pod := range pods(t, system, supervisors) {
			if pod.UID == owner.UID {
				return false
			}
			for _, condition := range pod.Status.Conditions {
				if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
					ready++
				}
			}
		}
		return ready == 2
	})
	// A sender that missed the first reply retries against a surviving replica.
	if retry := c.tell(message); retry.ID != task.ID || retry.ContextID != task.ContextID {
		t.Fatalf("retry after replacement returned %s in %s, want %s in %s", retry.ID, retry.ContextID, task.ID, task.ContextID)
	}
	end := c.end(task.ID)
	if end.State != "completed" || end.Incomplete || strings.Join(strings.Fields(end.said()), " ") != words {
		t.Fatalf("after replacement: %s %v, said %q", end.State, end.Failure, end.said())
	}
	eventually(t, soon, "no surviving Supervisor recorded the end of the turn", func() bool {
		for _, line := range supervisorLog(t) {
			if line["msg"] == "turn ended" && line["turn"] == end.ID {
				return true
			}
		}
		return false
	})
	calls := 0
	for _, line := range logOf(t, "aviary-e2e", "app.kubernetes.io/name=mock-llm", "mock-llm") {
		if line["msg"] == "answered" && line["text"] == words {
			calls++
		}
	}
	if calls != 1 {
		t.Fatalf("the model received %d requests for %q, want 1", calls, words)
	}
	t.Logf("completed %s after %s with one model call", task.ID, time.Since(start))
	if children != nil {
		stopFirst(t, c, children)
		finishSecond(t, c, children, word)
	}
	if next := c.run("say next"); next.Seq != end.Seq+1 || strings.TrimSpace(next.said()) != "next" {
		t.Fatalf("unexpected next turn: %+v", next)
	}
}

// More sessions than the workers hold have turns at once. The turns wait for
// room, for which idle sandboxes sleep at once, and each session goes on where it
// was when its sandbox wakes. Run alone, since it leaves no room to others.
func crowd(t *testing.T) {
	// The workers of values.yaml hold 16 sandboxes.
	const many = 40
	// OpenCode, the first harness, can fail a turn that begins as many sandboxes
	// wake.
	agent := agentOf(t, harnesses[len(harnesses)-1])
	var sessions []*conversation
	var said []string
	var tasks []*a2a.Task
	for range many {
		c, say := talk(t, agent), "say "+unique("before")
		sessions, said, tasks = append(sessions, c), append(said, say), append(tasks, c.send(say))
	}
	for i, c := range sessions {
		if first := c.end(tasks[i].ID); first.State != "completed" {
			t.Fatalf("the first turn of a session ended as %s %v", first.State, first.Failure)
		}
	}
	var asleep *conversation
	for _, c := range sessions {
		if sessionOf(t, c.session).Sandbox == "asleep" {
			asleep = c
		}
	}
	if asleep == nil {
		t.Fatalf("the workers hold all %d sessions", many)
	}
	for i, c := range sessions {
		tasks[i] = c.send("recall")
	}
	// Whoever looks at the files of a session waits for room too, and is told to
	// try again if its sandbox finds none.
	eventually(t, patience, "the files of a session were not listed", func() bool {
		status, _, answer := asked(t, "GET", asleep.session, "", nil)
		if status != http.StatusOK && status != http.StatusServiceUnavailable {
			t.Fatalf("list the files of a session: %d %s", status, answer)
		}
		return status == http.StatusOK
	})
	for i, c := range sessions {
		if second := c.end(tasks[i].ID); second.State != "completed" || !strings.Contains(second.said(), said[i]) {
			t.Errorf("a session recalled %q in a turn that ended as %s %v, want %q", second.said(), second.State, second.Failure, said[i])
		}
	}
}

// What a command prints is followed to its end, however much it is. The agent
// goes on as soon as the command ends, while the last of that is still on its way,
// and so does a turn that needs a new harness.
func loud(t *testing.T, harness string) {
	agent := agentOf(t, harness)
	c := talk(t, agent)
	c.run("say ready")
	if declared(t, c.session) != "2" {
		t.Skip("image does not declare that it reports commands")
	}
	last := followCommand(t, c, "yes loud | head -c 50000000; ")
	if harness == "claude-code" {
		eventually(t, soon, "the agent did not go on after its command", func() bool { return wentOn(t, c.session, last) })
	}
	instruct(t, agent, "Go on.")
	if reply := c.run("say third"); strings.TrimSpace(reply.said()) != "third" {
		t.Fatalf("unexpected reply of a new harness: %+v", reply)
	}
}

// A harness that does not hear of a cancellation is ended with what it runs,
// and only that: the session goes on with its files and its conversation.
func hung(t *testing.T, harness string) {
	c := talk(t, agentOf(t, harness))
	c.run("run echo kept > kept.txt")
	// The command stops every process of the harness but itself.
	task := c.send("run kill -STOP -1; while sleep 0.2; do echo tick >> ticks.txt; done")
	eventually(t, patience, "the command did not run", func() bool {
		output, _ := execute(t, c.session, false, "ls")
		return strings.Contains(output, "ticks.txt")
	})
	cancelled, err := c.remote.CancelTask(ctx, &a2a.CancelTaskRequest{ID: task.ID})
	if err != nil || cancelled.Status.State != a2a.TaskStateCanceled {
		t.Fatalf("cancel: %v, %v", cancelled, err)
	}
	if output, status := execute(t, c.session, false, "cat", "kept.txt"); output != "kept\n" {
		t.Errorf("the file of the turn before is %q, %s", output, status)
	}
	const quiet = `before=$(wc -l < ticks.txt); sleep 1; test "$before" = "$(wc -l < ticks.txt)" && echo quiet`
	if output, status := execute(t, c.session, false, "sh", "-c", quiet); output != "quiet\n" {
		t.Errorf("what the harness ran goes on: %q, %s", output, status)
	}
	if next := c.run("recall"); !strings.Contains(next.said(), "kept.txt") {
		t.Errorf("the next harness recalls %q", next.said())
	}
}

// Only Substrate's words tell that a sandbox crashed at its memory limit. The
// session goes back to when it last slept, even if that was just before.
func outOfMemory(t *testing.T) {
	series := `aviary_sandboxes_crashed_total{reason="out_of_memory",sandbox="` + harnesses[0] + `",space="default"}`
	c := talk(t, agentOf(t, harnesses[0]))
	c.run("run echo kept > kept.txt")
	eventually(t, 2*time.Minute, "the idle session's sandbox did not sleep", func() bool {
		return sessionOf(t, c.session).Sandbox == "asleep"
	})
	before := total(metrics(t, "supervisor"), series)
	failed := c.end(c.send(`run python3 -c "import time; held = b'x' * (3 << 30); time.sleep(600)"`).ID)
	if failed.State != "failed" || failed.Failure["reason"] != "out_of_memory" {
		t.Errorf("the turn ended as %s %v, want failed with out_of_memory", failed.State, failed.Failure)
	}
	if after := total(metrics(t, "supervisor"), series); after <= before {
		t.Errorf("%s = %v, and %v before the crash", series, after, before)
	}
	if next := c.run("recall"); !strings.Contains(next.said(), "kept.txt") {
		t.Errorf("the session recalls %q after the crash", next.said())
	}
	if output, status := execute(t, c.session, false, "cat", "kept.txt"); output != "kept\n" {
		t.Errorf("the file from before the session slept is %q, %s", output, status)
	}
}
