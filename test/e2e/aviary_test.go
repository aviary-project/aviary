package e2e

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/coder/websocket"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	v1 "aviary/api/v1"
)

// TestAviary runs the tests on the installation that `make e2e-up` makes,
// without an identity provider. The tests under "turns" run in parallel, each
// with its own sessions.
func TestAviary(t *testing.T) {
	ready(t)
	t.Run("turns", func(t *testing.T) {
		// No more run at once than the workers have room for: these hold 16
		// sandboxes, and a test has up to three awake.
		room := make(chan struct{}, 10)
		var running sync.WaitGroup
		defer running.Wait()
		run := func(name string, test func(*testing.T)) {
			room <- struct{}{}
			running.Go(func() {
				defer func() { <-room }()
				t.Run(name, test)
			})
		}
		each := func(name string, test func(*testing.T, string)) {
			for _, harness := range harnesses {
				run(fmt.Sprintf(name, harness), func(t *testing.T) { test(t, harness) })
			}
		}
		// The Supervisors look for idle sandboxes once a minute. The tests that
		// wait for one to sleep start first, so that they wait for the same look.
		each("%s background work outlives two turns", background)
		each("idle %s session sleeps and recalls", sleeps)
		run("a terminal wakes a sleeping sandbox", terminal)
		run("a sandbox wakes from the object storage", stored)
		run("a session gets another size and goes on", resized)
		run("a session goes on once its image is right", putRight)
		run("a session restarts its sandbox with more memory", restarts)
		run("a session's workspace is read and changed", workspace)
		run("a Space makes and deletes a space", spacesFollowDeclarations)
		each("%s agent draws surfaces and waits on one", func(t *testing.T, harness string) { surfaces(t, harness, 0) })
		each("%s session continues", continues)
		each("a message to %s is edited", edits)
		each("%s session is forked", forks)
		each("%s agent uses MCP servers", mcpServers)
		each("%s agent calls an agent", agentCalls)
		each("%s session turns MCP servers on and off", sessionMcpServers)
		run("a sandbox reaches only the hosts that it may", egress)
		run("a turn is cancelled", cancel)
		run("a failed turn says why", failure)
		run("a turn keeps its model provider", keepsProvider)
		run("a session is ended", ended)
		run("a client follows a turn again", resubscribes)
		run("the CLI talks to an agent", commandLine)
		run("an agent uses the API only to call agents", onlyCalls)
		run("a space's secret store gives values by key", secretStore)
		run("a client follows a space and a session", follows)
		run("a message gives the agent a file", files)
		run("a picture and a request are whole", longValues)
		run("a long turn is read as it goes on", longTurn)
	})
}

// ready skips the test where people sign in, and ends it unless the
// installation runs turns.
func ready(t *testing.T) {
	t.Helper()
	if signingIn {
		t.Skip("people sign in: TestSignIn tests this installation")
	}
	if !t.Run("the installation runs turns", installation) {
		t.Fatal("the installation runs no turns; not running the other tests")
	}
}

// unique returns prefix with a random suffix.
func unique(prefix string) string {
	return prefix + "-" + strings.ToLower(rand.Text())[:8]
}

// In a new cluster, the first sandbox of a harness may take longer to start
// than a turn waits for it, so the first turns are retried until one of each
// harness completes.
func installation(t *testing.T) {
	// One that an update has just replaced may still be going.
	eventually(t, time.Minute, "the installation does not run 2 Supervisors: run `make e2e-up` to install Aviary", func() bool {
		return len(pods(t, system, "app.kubernetes.io/name=aviary,app.kubernetes.io/component=supervisor")) == 2
	})
	for _, harness := range harnesses {
		t.Run(harness, func(t *testing.T) {
			t.Parallel()
			agent := agentOf(t, harness)
			c := talk(t, agent)
			before := metrics(t, "supervisor")
			for deadline := time.Now().Add(5 * time.Minute); ; {
				last := c.end(c.send("say ready").ID)
				if last.State == "completed" {
					break
				}
				if last.Failure["reason"] != "startup_timed_out" || time.Now().After(deadline) {
					t.Fatalf("no %s turn completed; the last one ended as %s %v", harness, last.State, last.Failure)
				}
				t.Logf("a %s turn ended as %s %v; retrying", harness, last.State, last.Failure)
			}

			const ended, generated = `aviary_turns_ended_total{reason="",state="completed"}`, `aviary_turn_generated_bytes_sum{state="completed"}`
			started := `aviary_turn_startup_duration_seconds_count{sandbox="` + harness + `",space="default"}`
			eventually(t, soon, "the Supervisors did not report the completed turn, its output and its start", func() bool {
				after := metrics(t, "supervisor")
				return total(after, ended) > total(before, ended) && total(after, generated) > total(before, generated) && total(after, started) > total(before, started)
			})
			state := metrics(t, "state-metrics")
			if total(state, `aviary_sandboxes{state="awake"}`) == 0 {
				t.Error("no awake sandbox reported")
			}
			// One pod tells what the sandbox takes of its worker, and others how large
			// that worker is.
			_, takes, _ := strings.Cut(state, `aviary_awake_sandbox_cpu_cores{agent="`+path.Base(agent)+`",sandbox="`+harness+`",space="default",worker="`)
			worker, _, _ := strings.Cut(takes, `"`)
			if total(metrics(t, "supervisor"), `aviary_worker_cpu_cores{worker="`+worker+`"}`) == 0 {
				t.Errorf("the sandbox takes CPU of the worker %q, which no Supervisor knows", worker)
			}
		})
	}
}

// A session keeps its conversation and its files across turns in its own
// sandbox, and the agent gets its instructions in every turn.
func continues(t *testing.T, harness string) {
	word, content, file := unique("plum"), unique("content"), unique("note")+".txt"
	agent := agentOf(t, harness, func(a *v1.Agent) { a.Instructions = "The word of the day is " + word + "." })
	c := talk(t, agent)
	write := fmt.Sprintf("run printf %s > %s", content, file)
	first := c.run(write)
	// A harness reports the usage of one model response or of all of them,
	// and every mock-llm response reports the same usage.
	answers := first.Usage["total_tokens"] / 18
	if answers < 1 || first.Usage["input_tokens"] != 11*answers || first.Usage["output_tokens"] != 7*answers {
		t.Errorf("first turn usage = %v, want 11 input and 7 output tokens per model response", first.Usage)
	}
	if second := c.run("recall"); !strings.Contains(second.said(), write) {
		t.Errorf("the second turn did not recall the first: said %q", second.said())
	}
	third := c.run("run cat " + file)
	if !strings.Contains(third.said(), content) || !strings.Contains(third.tools(), content) {
		t.Errorf("the third turn did not read the file of the first: said %q, tool calls %s", third.said(), third.tools())
	}
	checkTimes(t, third)
	if fourth := c.run("find " + word); !strings.Contains(fourth.said(), "present") {
		t.Errorf("the model was not sent the agent's instructions: said %q", fourth.said())
	}
}

// An edited message takes the place of an earlier one and of what came after it. The agent
// forgets them, and its files stay. Every harness can begin anew for the first message.
func edits(t *testing.T, harness string) {
	c := talk(t, agentOf(t, harness))
	first, file := "say "+unique("first"), unique("kept")+".txt"
	begun := c.run(first)
	second := c.run("run touch " + file)
	c.run("say " + unique("third"))
	for _, turn := range c.listed() {
		if can := turn.Seq == begun.Seq || tracks(harness); turn.Replaceable != can {
			t.Errorf("turn %d is replaceable: %t, want %t", turn.Seq, turn.Replaceable, can)
		}
	}
	if tracks(harness) {
		edited := c.end(c.edit(second.ID, "recall").ID)
		if edited.State != "completed" || edited.said() != first {
			t.Errorf("the turn of the edited message ended as %s %v, and recalled %q, want %q", edited.State, edited.Failure, edited.said(), first)
		}
		if next := c.run("run ls"); !strings.Contains(next.said(), file) {
			t.Errorf("the agent's files are %q, want %s among them", next.said(), file)
		}
		// Nobody goes back to before the agent has summed up the conversation.
		c.run("/compact")
		last := c.run("say " + unique("last"))
		if shown := c.turns(); !slices.Equal(shown, []int{begun.Seq, edited.Seq, edited.Seq + 1, edited.Seq + 2, last.Seq}) {
			t.Errorf("turns = %v", shown)
		}
		for _, turn := range c.listed() {
			if can := turn.Seq == begun.Seq || turn.Seq == last.Seq; turn.Replaceable != can {
				t.Errorf("after a compaction, turn %d is replaceable: %t, want %t", turn.Seq, turn.Replaceable, can)
			}
		}
	}
	anew := c.end(c.edit(begun.ID, "recall").ID)
	if anew.State != "completed" || anew.said() != "nothing" {
		t.Errorf("the turn of the edited first message ended as %s %v, and recalled %q", anew.State, anew.Failure, anew.said())
	}
	if shown := c.turns(); !slices.Equal(shown, []int{anew.Seq}) {
		t.Errorf("turns = %v, want %d", shown, anew.Seq)
	}
	var session v1.Session
	if request(t, "GET", "/v1/sessions/"+c.session, "", &session); session.Turns != 1 {
		t.Errorf("the session has %d turns, want 1", session.Turns)
	}
}

// A fork goes on from where the session is, in a sandbox of its own: the agent remembers what
// was said and has its files, and nothing that ran runs again. A person can use the sandbox
// before the fork has got a message. Neither changes the other, nor needs it any more. A fork
// can go on from an earlier turn too, and then the agent remembers nothing of what came after.
func forks(t *testing.T, harness string) {
	agent, content := agentOf(t, harness), unique("content")
	c := talk(t, agent)
	said := "run cat /home/.attachments/1/notes.txt > kept.txt; touch /tmp/ran"
	if begun := c.end(c.send(said, &a2a.Part{Content: a2a.URL(uploaded(t, agent, content))}).ID); begun.State != "completed" {
		t.Fatalf("the first turn ended as %s %v", begun.State, begun.Failure)
	}
	fork := c.fork("")
	reach := `node -e "fetch(process.argv[1]).then(r => console.log('status', r.status), () => console.log('failed'))" ` +
		"http://" + mockHost + "/healthz"
	output, status := execute(t, fork.session, false, "sh", "-c", "cat kept.txt; test -e /tmp/ran || echo ' anew'; "+reach)
	if output != content+" anew\nstatus 200\n" {
		t.Errorf("in the fork's sandbox a command prints %q and ends with %s", output, status)
	}
	if recalled := fork.run("recall"); strings.TrimSpace(recalled.said()) != said {
		t.Errorf("the fork recalls %q, want %q", recalled.said(), said)
	}
	fork.run("run printf another > kept.txt")
	if recalled := c.run("recall"); strings.TrimSpace(recalled.said()) != said {
		t.Errorf("the session recalls %q, want %q", recalled.said(), said)
	}
	if read := c.run("run cat kept.txt"); !strings.Contains(read.said(), content) {
		t.Errorf("the session's file is %q, want %q", read.said(), content)
	}
	var earlier *conversation
	if tracks(harness) {
		c.run("run printf later > kept.txt")
		earlier = c.fork(c.listed()[3].ID)
	}
	for _, path := range []string{"", "/record"} {
		if status := request(t, "DELETE", "/v1/sessions/"+c.session+path, "", nil); status != http.StatusOK && status != http.StatusNoContent {
			t.Fatalf("delete the session%s: status %d", path, status)
		}
	}
	c.session = ""
	if read := fork.run("run cat kept.txt"); !strings.Contains(read.said(), "another") {
		t.Errorf("the fork's file is %q", read.said())
	}
	turns := fork.listed()
	var first a2a.Message
	if err := json.Unmarshal(turns[len(turns)-1].Message, &first); err != nil || len(turns) != 4 || len(first.Parts) != 2 {
		t.Fatalf("the fork has %d turns, and its first message is %+v, %v", len(turns), first, err)
	}
	named, _ := first.Parts[1].Content.(a2a.URL)
	if body := downloaded(t, string(named)); body != content {
		t.Errorf("the file of the fork's first message has %q, want %q", body, content)
	}
	for _, turn := range turns {
		if turn.ForgottenAt != nil {
			t.Errorf("turn %d of the fork is marked forgotten at %s", turn.Seq, turn.ForgottenAt)
		}
	}
	if earlier == nil {
		return
	}
	if recalled := earlier.run("recall"); strings.TrimSpace(recalled.said()) != said {
		t.Errorf("the fork at the first turn recalls %q, want %q", recalled.said(), said)
	}
	if read := earlier.run("run cat kept.txt"); !strings.Contains(read.said(), "later") {
		t.Errorf("the file of the fork at the first turn is %q, want it as it was by the last", read.said())
	}
	if shown := earlier.turns(); !slices.Equal(shown, []int{1, 5, 6}) {
		t.Errorf("the turns of the fork at the first turn are %v", shown)
	}
}

// A client uploads a file for a message, which the object storage keeps.
// The message that names the file has it written into the sandbox of its
// turn, where the agent reads it, and the client reads the file back at its
// URL.
func files(t *testing.T) {
	agent := agentOf(t, harnesses[0])
	content := unique("content")
	file := uploaded(t, agent, content)
	c := talk(t, agent)
	read := c.end(c.send("run cat /home/.attachments/1/notes.txt", &a2a.Part{Content: a2a.URL(file)}).ID)
	if read.State != "completed" || !strings.Contains(read.tools(), content) {
		t.Errorf("the turn that names the file ended as %s %v, with tool calls %s; want the file read", read.State, read.Failure, read.tools())
	}
	if body := downloaded(t, file); body != content {
		t.Errorf("downloaded %q, want the file", body)
	}
}

// uploaded uploads notes.txt with the content for a message to the agent, and returns its URL.
func uploaded(t *testing.T, agent, content string) string {
	t.Helper()
	upload, err := http.NewRequestWithContext(ctx, "POST", apiURL+"/v1"+agent+"/files?name=notes.txt", strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	upload.Header.Set("Content-Type", "text/plain")
	response, err := http.DefaultClient.Do(upload)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var file v1.File
	if err = json.NewDecoder(response.Body).Decode(&file); response.StatusCode != http.StatusCreated || err != nil || file.URL == "" {
		t.Fatalf("upload: status %d, %+v, %v", response.StatusCode, file, err)
	}
	return file.URL
}

// downloaded returns what is at the URL of a file.
func downloaded(t *testing.T, address string) string {
	t.Helper()
	response, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK || err != nil {
		t.Fatalf("download %s: status %d, %v", address, response.StatusCode, err)
	}
	return string(body)
}

// Whoever watches a turn reads all of its items once, and from then on only
// those that have changed. However fast the turn goes on, they end up with what
// one who reads it afterwards has.
func longTurn(t *testing.T) {
	c := talk(t, agentOf(t, harnesses[0]))
	c.run("say ready")
	task := c.send("chain 40 say done")
	read := func(query string, after int) v1.ItemPage {
		t.Helper()
		path := "/v1/sessions/" + c.session + "/turns/" + string(task.ID) + "/items?" + query
		if after > 0 {
			path += fmt.Sprintf("&after=%d", after)
		}
		var page v1.ItemPage
		if status := request(t, "GET", path, "", &page); status != http.StatusOK {
			t.Fatalf("GET %s: status %d", path, status)
		}
		return page
	}
	var items []json.RawMessage
	var revision int64
	// The turn can change from page to page. What changed after the first of
	// them comes with the next round.
	round := func() {
		next := int64(-1)
		for after, more := 0, true; more; {
			page := read(fmt.Sprintf("since=%d", revision), after)
			if next < 0 {
				next = page.Revision
			}
			for i, at := range page.Positions {
				for len(items) < at {
					items = append(items, nil)
				}
				items[at-1] = page.Items[i]
			}
			after, more = page.NextItem, page.NextItem != 0
		}
		revision = next
	}
	watched, deadline := 0, time.Now().Add(patience)
	for ended := false; !ended; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after %s, the turn did not end", patience)
		}
		current, err := c.remote.GetTask(ctx, &a2a.GetTaskRequest{ID: task.ID})
		if err != nil {
			t.Fatal(err)
		}
		ended = current.Status.State.Terminal()
		if round(); !ended && len(items) > 32 {
			watched++
		}
	}
	if watched < 2 {
		t.Errorf("the turn went on for %d rounds with more than a page of items", watched)
	}
	var whole []json.RawMessage
	for after, more := 0, true; more; {
		page := read(fmt.Sprintf("revision=%d", revision), after)
		whole = append(whole, page.Items...)
		after, more = page.NextItem, page.NextItem != 0
	}
	same := func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }
	if len(whole) <= 32 || !slices.EqualFunc(items, whole, same) {
		t.Errorf("watched %d items:\n%s\nthe turn has %d:\n%s", len(items), items, len(whole), whole)
	}
}

// What is too long for the record of a turn is at an address of its own: a
// picture that the agent looks at, and a command that it asks a person to
// allow, which runs as it was shown.
func longValues(t *testing.T) {
	// This harness gives a picture as its file has it, and asks before it runs
	// a command if a file of the workspace says so.
	const harness = "opencode"
	if !slices.Contains(harnesses, harness) {
		t.Skipf("the installation has no %s", harness)
	}
	agent := agentOf(t, harness)
	c := talk(t, agent)
	c.run("say ready")
	write := func(name string, content []byte) {
		t.Helper()
		if status, _, answer := asked(t, "PUT", c.session, "/content?path="+name, content); status != http.StatusCreated {
			t.Fatalf("write %s: %d %s", name, status, answer)
		}
	}
	record := func(id string) v1.Turn {
		t.Helper()
		var listed v1.Turns
		if status := request(t, "GET", "/v1/sessions/"+c.session+"/turns?turn="+id, "", &listed); status != http.StatusOK || len(listed.Turns) != 1 {
			t.Fatalf("read turn %s: status %d, %d turns", id, status, len(listed.Turns))
		}
		return listed.Turns[0]
	}
	// The value at the place in one of the turn's items.
	value := func(of v1.Turn, place, query string) []byte {
		t.Helper()
		for _, each := range of.Excerpts {
			if strings.HasSuffix(each.At, place) {
				status, body := exchange(t, "", "GET", fmt.Sprintf("/v1/sessions/%s/turns/%s/bodies/%s?end=%d%s", c.session, of.ID, each.ID, each.End, query), "")
				if status != http.StatusOK {
					t.Fatalf("read %+v: %d %.200s", each, status, body)
				}
				return body
			}
		}
		t.Fatalf("the turn ended as %s with no long value at %s: %+v", of.State, place, of.Excerpts)
		return nil
	}

	noise := image.NewNRGBA(image.Rect(0, 0, 800, 800))
	if _, err := rand.Read(noise.Pix); err != nil {
		t.Fatal(err)
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, noise); err != nil {
		t.Fatal(err)
	}
	write("noise.png", picture.Bytes())
	looked := c.run("read /home/workspace/noise.png")
	if shown := value(record(looked.ID), "/data", "&decode=base64"); !bytes.Equal(shown, picture.Bytes()) {
		t.Errorf("the turn shows a picture of %d bytes, want the file of %d", len(shown), picture.Len())
	}

	// A harness reads its settings as it starts, and other instructions of its
	// agent start another one.
	write("opencode.json", []byte(`{"permission": {"bash": "ask"}}`))
	instruct(t, agent, "Ask first.")
	command := "echo '" + strings.Repeat("a long line of a command\n", 4000) + "the end' | wc -c"
	task := c.send("run " + command)
	var asking v1.Turn
	eventually(t, patience, "the agent did not ask before it ran the command", func() bool {
		asking = record(string(task.ID))
		return asking.Waiting || asking.EndedAt != nil
	})
	if shown := value(asking, "/tool_call/input/command", ""); string(shown) != command {
		t.Errorf("the request shows %d bytes of the command, want %d", len(shown), len(command))
	}
	c.tell(a2a.NewMessageForTask(a2a.MessageRoleUser, task, a2a.NewTextPart("allow once")))
	if allowed := c.end(task.ID); allowed.State != "completed" || !strings.Contains(allowed.said(), "100008") {
		t.Errorf("the turn whose command was allowed ended as %s %v, and said %q", allowed.State, allowed.Failure, allowed.said())
	}
}

// What a turn leaves running goes on beside the next turns. A client follows it
// over the API and stops one piece alone, and the agent goes on by itself when
// another has ended, if its harness has it do so. Work that goes on keeps its
// sandbox awake, while those of the sessions whose work is over sleep.
func background(t *testing.T, harness string) {
	goesOn := harness == "claude-code"
	agent := agentOf(t, harness)
	busy := talk(t, agent)
	busy.run("say ready")
	if tracked := workOf(t, busy.session, false).Tracked; tracked == nil || *tracked != tracks(harness) {
		t.Fatalf("whether the session of %s reports its background work: %v", harness, tracked)
	}
	if !tracks(harness) {
		t.Skip("the harness does not tell of background work")
	}
	const lasts = "until test -e over; do sleep 0.2; done"
	busy.run("background run " + lasts)
	busy.run("terminal " + lasts)
	c, shell := talk(t, agent), talk(t, agent)
	last := followCommand(t, shell, "")
	if goesOn {
		eventually(t, soon, "the agent did not go on after its command", func() bool { return wentOn(t, shell.session, last) })
	}

	word := unique("child")
	children := twoSubagents(t, c, word)
	words := unique("talk") + strings.Repeat(" word", 12)
	task := c.send("drawl " + words)
	eventually(t, patience, "the next turn did not begin to answer", func() bool {
		began, err := c.remote.GetTask(ctx, &a2a.GetTaskRequest{ID: task.ID})
		return err == nil && len(began.Artifacts) > 0
	})
	stopFirst(t, c, children)
	if next := c.end(task.ID); next.State != "completed" || strings.Join(strings.Fields(next.said()), " ") != words {
		t.Fatalf("the turn during which a subagent was stopped: %+v", next)
	}
	finishSecond(t, c, children, word)
	if goesOn {
		eventually(t, soon, "the agent did not go on after its subagent", func() bool { return wentOn(t, c.session, string(task.ID)) })
	}

	for _, idle := range []*conversation{c, shell} {
		eventually(t, 2*time.Minute, "a sandbox stayed awake after its work ended", func() bool {
			return sessionOf(t, idle.session).Sandbox == "asleep"
		})
		if session := sessionOf(t, idle.session); session.Background != nil {
			t.Errorf("work goes on in a session that sleeps: %+v", session.Background)
		}
	}
	if session := sessionOf(t, busy.session); session.Sandbox != "awake" || session.Background == nil {
		t.Fatalf("the sandbox with work that goes on is %s, and its work %+v", session.Sandbox, session.Background)
	}
	execute(t, busy.session, false, "touch", "over")
	eventually(t, soon, "the work that went on did not end", func() bool { return sessionOf(t, busy.session).Background == nil })
}

// tracks reports whether the harness tells of what goes on beside a turn, for
// which it has to speak ACP v2.
func tracks(harness string) bool { return harness != "opencode" }

// followCommand has the agent leave a command running, and follows it beside the
// next turn, whose ID it returns, until the command has ended. Before its last
// line, the command does what prints has it do. Codex tells what a command prints
// at once only as it ends, and then all of its output again.
func followCommand(t *testing.T, c *conversation, prints string) string {
	t.Helper()
	began := c.run("terminal sleep 1; echo up; until test -e ready; do sleep 0.2; done; " + prints + "echo down")
	var command v1.Work
	var read int64
	eventually(t, soon, "the output of the background command is not listed", func() bool {
		work := workOf(t, c.session, false).Work
		if len(work) != 1 {
			return false
		}
		command = work[0]
		var printed string
		printed, read = toldBy(t, c.session, command, 0)
		return strings.Contains(printed, "up")
	})
	if command.Kind != v1.WorkTerminal || command.State != v1.WorkRunning || command.TurnID != began.ID || !strings.Contains(command.Title, "echo up") {
		t.Errorf("the background command is listed as %+v", command)
	}
	reply := c.run("say second")
	if strings.TrimSpace(reply.said()) != "second" {
		t.Fatalf("unexpected reply during terminal work: %+v", reply)
	}
	execute(t, c.session, false, "touch", "ready")
	eventually(t, soon, "the background command did not end", func() bool {
		ended := workOf(t, c.session, true).Work
		return len(ended) == 1 && ended[0].ID == command.ID
	})
	if printed, _ := toldBy(t, c.session, command, read); !strings.Contains(printed, "down") {
		t.Errorf("the command then printed %d bytes, up to %q", len(printed), printed[max(0, len(printed)-100):])
	}
	return reply.ID
}

// wentOn reports whether the agent answered by itself after the turn, when
// something that it had left running was over.
func wentOn(t *testing.T, session, turn string) bool {
	t.Helper()
	var turns v1.Turns
	request(t, "GET", "/v1/sessions/"+session+"/turns?turn="+turn, "", &turns)
	return len(turns.Turns) == 1 && slices.ContainsFunc(turns.Turns[0].FollowUps, func(w v1.Work) bool {
		return w.EndedAt != nil && w.StopReason == "end_turn" && w.Events != nil && len(w.Events.Events) > 0
	})
}

// subagentsOf returns the subagents of the session that are at work, or those that
// have ended. A command that one of them has to wait for is listed as work too.
func subagentsOf(t *testing.T, session string, ended bool) []v1.Work {
	t.Helper()
	return slices.DeleteFunc(workOf(t, session, ended).Work, func(w v1.Work) bool { return w.Kind != v1.WorkSubagent })
}

// twoSubagents has the agent start a subagent in each of two turns, and
// returns them as the session lists them. The first runs until it is stopped,
// and the second until finishSecond, and then says the word.
func twoSubagents(t *testing.T, c *conversation, word string) []v1.Work {
	t.Helper()
	turns := []turn{
		c.run("background run until test -e never; do sleep 0.2; done"),
		c.run("background run until test -e ready; do sleep 0.2; done; echo " + word),
	}
	var work []v1.Work
	eventually(t, soon, "the subagents are not listed", func() bool {
		work = subagentsOf(t, c.session, false)
		return len(work) == 2
	})
	for i, child := range work {
		if child.State != v1.WorkRunning || child.TurnID != turns[i].ID || !child.Cancellable {
			t.Fatalf("subagent %d is listed as %+v", i+1, child)
		}
		if began := itemsOf(t, turns[i], "subagent"); len(began) != 1 || began[0]["id"] != child.SubagentID {
			t.Errorf("the turn that gave subagent %s its work has the subagents %v", child.SubagentID, began)
		}
	}
	return work
}

// stopFirst stops the first subagent alone, which every client is told.
func stopFirst(t *testing.T, c *conversation, children []v1.Work) {
	t.Helper()
	events := follow(t, "/v1/sessions/"+c.session+"/events")
	toldOf(t, events, "background", children[0].ID)
	var stopped v1.Work
	if status := request(t, "POST", "/v1/sessions/"+c.session+"/work/"+children[0].ID+"/cancel", "", &stopped); status != http.StatusOK || stopped.Cancel == nil {
		t.Fatalf("stop a subagent: status %d, %+v", status, stopped)
	}
	toldOf(t, events, "work", `"stop_reason":"cancelled"`)
	if ended := subagentsOf(t, c.session, true); len(ended) != 1 || ended[0].ID != children[0].ID || ended[0].State != v1.WorkEnded {
		t.Fatalf("after the first subagent was stopped, the session lists as ended: %+v", ended)
	}
	if left := subagentsOf(t, c.session, false); len(left) != 1 || left[0].ID != children[1].ID || left[0].State != v1.WorkRunning {
		t.Fatalf("after the first subagent was stopped, the session lists: %+v", left)
	}
}

// finishSecond lets the second subagent end, and reads what it said.
func finishSecond(t *testing.T, c *conversation, children []v1.Work, word string) {
	t.Helper()
	_, read := toldBy(t, c.session, children[1], 0)
	// The command of the first goes on by itself if it had run for long when that was stopped.
	execute(t, c.session, false, "touch", "ready", "never")
	eventually(t, soon, "the second subagent did not end", func() bool {
		ended := subagentsOf(t, c.session, true)
		return len(ended) == 2 && ended[0].ID == children[1].ID && ended[0].StopReason == "end_turn"
	})
	if said, _ := toldBy(t, c.session, children[1], read); !strings.Contains(said, word) {
		t.Fatalf("the second subagent said %q, want %s", said, word)
	}
}

// A session whose sandbox has slept recalls its conversation when it wakes,
// from the snapshot of its sandbox, and the turn from before is not marked
// forgotten.
func sleeps(t *testing.T, harness string) {
	c := talk(t, agentOf(t, harness))
	said := "say " + unique("before")
	c.run(said)
	eventually(t, 2*time.Minute, "the idle session's sandbox did not sleep", func() bool {
		return sessionOf(t, c.session).Sandbox == "asleep"
	})
	if recalled := c.run("recall"); !strings.Contains(recalled.said(), said) {
		t.Errorf("the session did not recall its turn before it slept: said %q", recalled.said())
	}
	var turns v1.Turns
	request(t, "GET", "/v1/sessions/"+c.session+"/turns", "", &turns)
	for _, turn := range turns.Turns {
		if turn.ForgottenAt != nil {
			t.Errorf("turn %d of the session is marked forgotten at %s", turn.Seq, turn.ForgottenAt)
		}
	}
}

// A sandbox that has slept for longer than its snapshot stays on the node
// wakes from the object storage, with its files and a clock that is right.
func stored(t *testing.T) {
	c := talk(t, agentOf(t, harnesses[0]))
	content := unique("content")
	c.run("run printf " + content + " > note.txt")
	eventually(t, 2*time.Minute, "the idle session's sandbox did not sleep", func() bool {
		return sessionOf(t, c.session).Sandbox == "asleep"
	})
	// The detachDelay of values.yaml, and what it takes to delete the snapshot.
	time.Sleep(15 * time.Second)
	read := c.run("run cat note.txt")
	if !strings.Contains(read.said(), content) {
		t.Errorf("the turn after the sandbox woke did not read the file from before: said %q", read.said())
	}
	checkTimes(t, read)
}

// A session gets the size that its sandbox has been given the next time that it wakes, and
// goes on with its conversation and its files.
func resized(t *testing.T) {
	image := imageOf(t, harnesses[0])
	name := create(t, "default", "sandboxes", "resized", sandboxOf(image, "1Gi"))
	agent := agentOf(t, harnesses[0], func(agent *v1.Agent) { agent.Sandbox = name })
	c := talk(t, agent)
	// runs has the agent run the command once it has seen what the sandbox takes: when the
	// turn has ended, the sandbox may sleep at once, for another to have its room.
	runs := func(command, memory string) turn {
		t.Helper()
		task := c.send("run until test -e seen; do sleep 0.2; done; rm seen; " + command)
		eventually(t, patience, "no awake sandbox takes "+memory+" bytes", func() bool {
			_, taken, _ := strings.Cut(metrics(t, "state-metrics"), `aviary_awake_sandbox_memory_bytes{agent="`+path.Base(agent)+`",sandbox="`+name+`",space="default",`)
			_, bytes, _ := strings.Cut(taken, "} ")
			return strings.HasPrefix(bytes, memory+"\n")
		})
		execute(t, c.session, false, "touch", "seen")
		return c.end(task.ID)
	}
	asleep := func() {
		t.Helper()
		eventually(t, 2*time.Minute, "the idle session's sandbox did not sleep", func() bool {
			return sessionOf(t, c.session).Sandbox == "asleep"
		})
	}
	content := unique("content")
	written := "printf " + content + " > note.txt"
	runs(written, "1.073741824e+09")
	asleep()
	redefine(t, name, sandboxOf(image, "2Gi"))
	if recalled := c.run("recall"); !strings.Contains(recalled.said(), written) {
		t.Errorf("the session did not recall its turn before it got another size: said %q", recalled.said())
	}
	var made v1.SessionSandbox
	if status := request(t, "GET", "/v1/sessions/"+c.session+"/sandbox", "", &made); status != http.StatusOK || made.Current == nil {
		t.Fatalf("what the sandbox is made of: status %d, %+v", status, made)
	}
	// A sandbox whose snapshot takes more than 30 seconds to store wakes as it was, and has
	// its new size the next time.
	if made.Current.Resources.Limits.Memory != "2Gi" {
		asleep()
		time.Sleep(2 * time.Minute)
		c.run("say awake")
	}
	if read := runs("cat note.txt", "2.147483648e+09"); !strings.Contains(read.said(), content) {
		t.Errorf("the session does not have its file with another size: said %q", read.said())
	}
}

// Any image can be a sandbox's. A turn in one that is no harness image says so, and the
// session goes on once the image is right, although the first ran as another user.
func putRight(t *testing.T) {
	supervisor := pods(t, system, "app.kubernetes.io/name=aviary,app.kubernetes.io/component=supervisor")[0].Spec.Containers[0]
	runner := supervisor.Env[slices.IndexFunc(supervisor.Env, func(env corev1.EnvVar) bool { return env.Name == "AVIARY_RUNNER_IMAGE" })].Value
	name := create(t, "default", "sandboxes", "ours", sandboxOf(runner, "1Gi"))
	c := talk(t, agentOf(t, harnesses[0], func(agent *v1.Agent) { agent.Sandbox = name }))
	why, _ := c.end(c.send("say hello").ID).Failure["message"].(string)
	if !strings.Contains(why, "no harness image") {
		t.Fatalf("a turn in the runner's own image failed with %q, want it to say that this is no harness image", why)
	}
	eventually(t, soon, "the sandbox of the failed turn did not sleep", func() bool { return sessionOf(t, c.session).Sandbox == "asleep" })
	redefine(t, name, sandboxOf(imageOf(t, harnesses[0]), "1Gi"))
	content := unique("content")
	if read := c.run("run printf " + content + " > note.txt; cat note.txt"); !strings.Contains(read.said(), content) {
		t.Errorf("the session does not write its files with the right image: said %q", read.said())
	}
}

// The owner of a session gives it more memory than its agent does, and restarts the sandbox
// to have it at once. The conversation and the files of its home go on, and what ran in the
// background ends. It boots anew also where nothing about it has changed.
func restarts(t *testing.T) {
	c := talk(t, agentOf(t, harnesses[0]))
	content := unique("content")
	written := "run printf " + content + " > note.txt; touch /tmp/note"
	c.run(written)
	works := tracks(harnesses[0])
	if works {
		c.run("terminal until test -e over; do sleep 0.2; done")
	}
	ask := func(method, path, body string) v1.SessionSandbox {
		t.Helper()
		var sandbox v1.SessionSandbox
		if status := request(t, method, "/v1/sessions/"+c.session+"/sandbox"+path, body, &sandbox); status != http.StatusOK || sandbox.Current == nil || sandbox.BootedAt == nil {
			t.Fatalf("%s %s: status %d, %+v", method, path, status, sandbox)
		}
		return sandbox
	}
	was := ask("GET", "", "")
	ask("PUT", "", `{"resources": {"limits": {"memory": "1536Mi"}}}`)
	is := ask("POST", "/restart", "")
	if size := is.Current.Resources.Limits; size.Memory != "1536Mi" || size.CPU != was.Current.Resources.Limits.CPU || !is.BootedAt.After(*was.BootedAt) {
		t.Errorf("the sandbox restarted as %+v at %s, and was %+v since %s", size, is.BootedAt, was.Current.Resources.Limits, was.BootedAt)
	}
	if again := ask("POST", "/restart", ""); *again.Current != *is.Current || !again.BootedAt.After(*is.BootedAt) {
		t.Errorf("restarted once more, the sandbox is %+v since %s, and was %+v since %s", again.Current, again.BootedAt, is.Current, is.BootedAt)
	}
	// Booted anew, it may sleep at once, for another to have its room.
	if session := sessionOf(t, c.session); session.Sandbox == "lost" || session.Background != nil {
		t.Errorf("after its restart the sandbox is %s, and in the background goes on %+v", session.Sandbox, session.Background)
	}
	if ended := workOf(t, c.session, true).Work; works && (len(ended) != 1 || ended[0].StopReason != "restarted") {
		t.Errorf("the background work of before = %+v, want it ended by the restart", ended)
	}
	if recalled := c.run("recall"); !strings.Contains(recalled.said(), written) {
		t.Errorf("the session does not recall its turn from before the restart: said %q", recalled.said())
	}
	read := c.run("run cat note.txt; test -e /tmp/note || echo anew; head -n 1 /proc/meminfo").said()
	if !strings.Contains(read, content) || !strings.Contains(read, "anew") || !strings.Contains(read, "1572864 kB") {
		t.Errorf("in its sandbox the session reads %q, want %s, a new boot and 1536Mi of memory", read, content)
	}
}

// sandboxOf returns a sandbox of the image, with a CPU and the memory.
func sandboxOf(image, memory string) v1.Sandbox {
	return v1.Sandbox{Image: image, Resources: v1.SandboxResources{Limits: v1.SandboxLimits{CPU: "1", Memory: memory}}}
}

// redefine replaces the sandbox of the name in the space default.
func redefine(t *testing.T, name string, sandbox v1.Sandbox) {
	t.Helper()
	encoded, err := json.Marshal(sandbox)
	if err != nil {
		t.Fatal(err)
	}
	if status := request(t, "PUT", "/v1/spaces/default/sandboxes/"+name, string(encoded), nil); status != http.StatusOK {
		t.Fatalf("replace the sandbox: status %d, want 200", status)
	}
}

// imageOf returns the address of the image of the built-in sandbox of the harness.
func imageOf(t *testing.T, harness string) string {
	t.Helper()
	var builtin v1.Sandbox
	if status := request(t, "GET", "/v1/spaces/default/sandboxes/"+harness, "", &builtin); status != http.StatusOK || !builtin.Builtin {
		t.Fatalf("GET the built-in sandbox %s: status %d, %+v", harness, status, builtin)
	}
	return builtin.Image
}

// An agent uses the tools of an MCP server over HTTP, whose requests carry
// the server's headers, and of one over stdio, which the harness runs in the
// sandbox. The sandbox holds neither the provider's key nor the values of
// the headers: the egress gateway puts them into the requests.
func mcpServers(t *testing.T, harness string) {
	probe, word := unique("probe"), unique("word")
	key := "Bearer " + mockKey
	web := create(t, "default", "mcp-servers", "web", v1.McpServer{
		Transport: v1.TransportHTTP, URL: "http://" + mcpHost + "/mcp",
		Headers: []v1.Header{{Name: "authorization", Credential: *secret(key)}, {Name: "x-probe", Credential: v1.Credential{Value: probe}}},
	})
	local := create(t, "default", "mcp-servers", "local", v1.McpServer{
		Transport: v1.TransportStdio, Command: "uvx",
		Args: []string{"--no-index", "--with", probeURL, "python", "-m", "aviary_probe.mcp"},
		Env:  map[string]string{"PROBE_WORD": word},
	})
	c := talk(t, agentOf(t, harness, func(a *v1.Agent) { a.McpServers = []string{web, local} }))
	if heard := c.run("use " + web + ` headers {"names": ["x-probe"]}`); !strings.Contains(heard.said(), "x-probe: "+probe) {
		t.Errorf("the server over HTTP did not get the header: said %q", heard.said())
	}
	if heard := c.run("use " + local + ` variables {"names": ["PROBE_WORD"]}`); !strings.Contains(heard.said(), "PROBE_WORD: "+word) {
		t.Errorf("the server over stdio did not get its environment: said %q", heard.said())
	}
	environment := c.run("run env")
	seen := environment.said() + environment.tools()
	if !strings.Contains(seen, "AVIARY_LLM_BASE_URL="+mockURL) || strings.Contains(seen, mockKey) || strings.Contains(seen, probe) {
		t.Errorf("the sandbox's environment = %s, want the provider's URL and neither its key nor a header's value", seen)
	}
}

// A session turns an MCP server of its space on, and off, for its next
// turns, which its harness takes as it starts again, and its events tell the
// servers that are on.
func sessionMcpServers(t *testing.T, harness string) {
	probe := unique("probe")
	web := create(t, "default", "mcp-servers", "web", v1.McpServer{
		Transport: v1.TransportHTTP, URL: "http://" + mcpHost + "/mcp",
		Headers: []v1.Header{{Name: "authorization", Credential: *secret("Bearer " + mockKey)}, {Name: "x-probe", Credential: v1.Credential{Value: probe}}},
	})
	c := talk(t, agentOf(t, harness))
	use := "use " + web + ` headers {"names": ["x-probe"]}`
	if without := c.run(use); strings.Contains(without.said(), probe) {
		t.Fatalf("the session reached the server before it turned it on: said %q", without.said())
	}
	told := follow(t, "/v1/sessions/"+c.session+"/events")
	turn := func(enabled bool) {
		t.Helper()
		if status := request(t, "PUT", "/v1/sessions/"+c.session+"/mcp-servers/"+web, fmt.Sprintf(`{"enabled": %t}`, enabled), nil); status != http.StatusOK {
			t.Fatalf("PUT of the session's server: status %d", status)
		}
	}
	turn(true)
	toldOf(t, told, "session", `"mcp_servers":["`+web+`"]`)
	if with := c.run(use); !strings.Contains(with.said(), "x-probe: "+probe) {
		t.Errorf("the server that the session turned on did not get its header: said %q", with.said())
	}
	turn(false)
	if off := c.run(use); strings.Contains(off.said(), "x-probe: "+probe) {
		t.Errorf("the session reached the server that it turned off: said %q", off.said())
	}
}

// A client follows a space and a session as they change, by any client: the
// space's agents and the sessions of its agents, and a session's title. A
// session also tells how much of its sandbox is in use while a turn runs.
func follows(t *testing.T) {
	space := follow(t, "/v1/spaces/default/events")
	agent := agentOf(t, harnesses[0])
	toldOf(t, space, "agent", `"name":"`+path.Base(agent)+`"`)
	c := talk(t, agent)
	c.run("say hello")
	toldOf(t, space, "session", `"id":"`+c.session+`"`)
	session := follow(t, "/v1/sessions/"+c.session+"/events")
	toldOf(t, session, "session", `"id":"`+c.session+`"`)
	title := unique("title")
	if status := request(t, "PUT", "/v1/sessions/"+c.session, `{"title": "`+title+`"}`, nil); status != http.StatusOK {
		t.Fatalf("PUT of the session's title: status %d", status)
	}
	toldOf(t, session, "session", title)
	toldOf(t, space, "session", title)
	c.run("run sleep 5")
	toldOf(t, session, "resources", `"memory":{"used":`)
}

// fetch is the instruction that has the agent get a URL in its sandbox and
// print the response's status, or that it failed.
const fetch = `run node -e "fetch(process.argv[1]).then(r => console.log('status', r.status), () => console.log('failed'))" `

// openSocket runs a command that asks for a WebSocket at the URL that follows,
// and prints the status of the response.
const openSocket = `run node -e "const ask = require('http').get(process.argv[1], ` +
	`{headers: {connection: 'upgrade', upgrade: 'websocket', 'sec-websocket-version': 13, 'sec-websocket-key': 'dGhlIHNhbXBsZSBub25jZQ=='}}); ` +
	`for (const how of ['response', 'upgrade']) ask.on(how, r => process.exit(console.log('status', r.statusCode)))" `

// A sandbox reaches only the hosts that it may: the installation's, its
// agent's provider and its space's MCP servers. The egress gateway logs each
// request with the turn, session and agent that it is for. It refuses a
// WebSocket, which would keep the secrets of its first request.
func egress(t *testing.T) {
	agent := agentOf(t, harnesses[0])
	c := talk(t, agent)
	allowed := c.run(fetch + "http://" + mockHost + "/healthz")
	if !strings.Contains(allowed.said(), "status 200") {
		t.Errorf("fetch of an allowed host: said %q, want status 200", allowed.said())
	}
	refused := c.run(fetch + "http://example.com/")
	if said := refused.said(); !strings.Contains(said, "failed") && !strings.Contains(said, "status 403") {
		t.Errorf("fetch of a host that is not allowed: said %q, want it failed or refused", said)
	}
	if said := c.run(openSocket + "http://" + mockHost + "/healthz").said(); !strings.Contains(said, "status 403") {
		t.Errorf("a WebSocket to an allowed host: said %q, want status 403", said)
	}
	var logged map[string]any
	eventually(t, soon, "the egress gateway did not log the request to "+mockHost, func() bool {
		for _, line := range egressLog(t) {
			if line["turn"] == allowed.ID && line["authority"] == mockHost && line["path"] == "/healthz" {
				logged = line
				return true
			}
		}
		return false
	})
	if logged["session"] != c.session || logged["agent"] != path.Base(agent) || logged["space"] != "default" {
		t.Errorf("the log of the request = %v, want the session %s, the agent %s and the space default", logged, c.session, agent)
	}
}

// The instructions that have the agent call the API from its sandbox, at the
// address that it is given, and print the response: a message to the agent whose
// path follows, with the placeholder that the egress gateway replaces with the
// sandbox's token; the list of agents under /v1, with it; and the card of the
// agent whose path follows, without it.
const (
	call = `run node -e "fetch(process.env.AVIARY_A2A_URL + process.argv[1], {method: 'POST', ` +
		`headers: {'content-type': 'application/json', 'a2a-version': '1.0', authorization: 'Bearer ' + process.env.AVIARY_A2A_TOKEN}, ` +
		`body: JSON.stringify({jsonrpc: '2.0', id: 1, method: 'SendMessage', params: {message: {messageId: 'call-' + Date.now(), role: 'ROLE_USER', parts: [{text: 'say pong'}]}}})})` +
		`.then(r => r.text().then(b => console.log('status', r.status, b)), e => console.log('failed', e.message))" `
	listAgents = `run node -e "fetch(process.env.AVIARY_A2A_URL.replace(/a2a$/, 'v1/spaces/default/agents'), {headers: {authorization: 'Bearer ' + process.env.AVIARY_A2A_TOKEN}})` +
		`.then(r => console.log('status', r.status), e => console.log('failed', e.message))"`
	tokenless = `run node -e "fetch(process.env.AVIARY_A2A_URL + process.argv[1] + '/.well-known/agent-card.json')` +
		`.then(r => console.log('status', r.status), e => console.log('failed', e.message))" `
)

// An agent calls another agent over A2A from its sandbox, and the turn and
// the session that it opens name the ones from which it called. The harness
// starts again for a sender that shows surfaces, and can tell of its session
// before the turn, which must not hide the turn that calls.
func agentCalls(t *testing.T, harness string) {
	callee := agentOf(t, harnesses[0])
	c := talk(t, agentOf(t, harness, func(a *v1.Agent) { a.A2UI = true }))
	c.run("say hello")
	task := c.tell(showing(call + callee)).ID
	// Two harnesses start during the turn, one after the other: that of the agent, and that
	// of the agent that it calls.
	var made v1.Calls
	eventually(t, patience, "the agent did not call the other one", func() bool {
		return request(t, "GET", "/v1/sessions/"+c.session+"/calls", "", &made) == http.StatusOK && len(made.Calls) > 0
	})
	calling := c.end(task)
	if said := calling.said(); !strings.Contains(said, "status 200") || !strings.Contains(said, "pong") {
		t.Errorf("a call of another agent: said %q, want status 200 and the other agent's answer", said)
	}
	if status := request(t, "GET", "/v1/sessions/"+c.session+"/calls", "", &made); status != http.StatusOK || len(made.Calls) != 1 {
		t.Fatalf("the calls that the session's agent made: status %d, %+v, want one", status, made)
	}
	turn, opened := made.Calls[0].Turn, made.Calls[0].Session
	t.Cleanup(func() { request(t, "DELETE", "/v1/sessions/"+opened.ID, "", nil) })
	if turn.ParentTurn != calling.ID || agentPath(opened.Space, opened.Agent) != callee ||
		opened.ParentSession != c.session || opened.RootSession != c.session {
		t.Errorf("the turn %s called %+v in %+v, want a turn of its own in a session with %s as its parent and its root", calling.ID, turn, opened, c.session)
	}
}

// The rest of the API refuses agents, a sandbox's request without the token
// is refused, and a turn can leave its own session messages, but not wait for
// their answers.
func onlyCalls(t *testing.T) {
	agent := agentOf(t, harnesses[0])
	c := talk(t, agent)
	if said := c.run(listAgents).said(); !strings.Contains(said, "status 403") {
		t.Errorf("an agent's request under /v1: said %q, want status 403", said)
	}
	if said := c.run(tokenless + agent).said(); !strings.Contains(said, "status 401") {
		t.Errorf("a sandbox's request without the token: said %q, want status 401", said)
	}

	const delegate = `run node -e "(async () => {for (let id = 0; id < 4; id++) {` +
		`const message = {messageId: 'child-' + id, contextId: process.argv[2], role: 'ROLE_USER', parts: [{text: 'say child'}]};` +
		`const reply = await fetch(process.env.AVIARY_A2A_URL + process.argv[1], {method: 'POST', ` +
		`headers: {'content-type': 'application/json', 'a2a-version': '1.0', authorization: 'Bearer ' + process.env.AVIARY_A2A_TOKEN}, ` +
		`body: JSON.stringify({jsonrpc: '2.0', id, method: 'SendMessage', params: {message, configuration: {returnImmediately: id > 0}}})});` +
		`const body = await reply.json(); if (body.error) console.log('refused', id, JSON.stringify(body.error))}})()" `
	parent := c.run(delegate + agent + " " + c.session)
	if said := parent.said(); strings.Count(said, "refused") != 1 || !strings.Contains(said, "refused 0") || !strings.Contains(said, "delegation_deadlock") {
		t.Fatalf("unexpected delegation result %q", said)
	}
	if next := c.run("say next"); next.Seq != parent.Seq+4 || strings.TrimSpace(next.said()) != "next" {
		t.Fatalf("unexpected turn after delegated work: %+v", next)
	}
}

// A turn that is cancelled stops, and the session takes its next message.
func cancel(t *testing.T) {
	c := talk(t, agentOf(t, harnesses[0]))
	task := c.send("drawl " + strings.Repeat("word ", 200))
	eventually(t, patience, "the turn did not begin to say something", func() bool {
		read, err := c.remote.GetTask(ctx, &a2a.GetTaskRequest{ID: task.ID})
		return err == nil && len(read.Artifacts) > 0
	})
	cancelled, err := c.remote.CancelTask(ctx, &a2a.CancelTaskRequest{ID: task.ID})
	if err != nil || cancelled.Status.State != a2a.TaskStateCanceled {
		t.Fatalf("cancel: %v, %v", cancelled, err)
	}
	if next := c.run("say next"); !strings.Contains(next.said(), "next") {
		t.Errorf("the turn after the cancelled one said %q", next.said())
	}
}

// A turn whose model refuses fails with the harness's error, and the session
// takes its next message.
func failure(t *testing.T) {
	c := talk(t, agentOf(t, harnesses[0]))
	failed := c.end(c.send("fail the model is out of order").ID)
	if failed.State != "failed" || failed.Failure["reason"] != "harness_error" {
		t.Errorf("the turn ended as %s %v, want failed with harness_error", failed.State, failed.Failure)
	}
	c.run("say again")
}

// A turn goes on with the model provider with which it began when its agent
// gets another, which the next turn uses.
func keepsProvider(t *testing.T) {
	agent := agentOf(t, harnesses[0])
	c := talk(t, agent)
	// The model is asked again once the command has ended.
	task := c.send("run sleep 5 && echo done")
	eventually(t, patience, "the turn did not run its command", func() bool {
		read, err := c.remote.GetTask(ctx, &a2a.GetTaskRequest{ID: task.ID})
		return err == nil && turnOf(t, read).tools() != ""
	})
	// The model server refuses the key of the new provider.
	change(t, agent, func(a *v1.Agent) { a.Provider = provider(t, a.Space, "a wrong key") })
	if turn := c.end(task.ID); turn.State != "completed" || !strings.Contains(turn.said(), "done") {
		t.Errorf("the turn ended as %s %v and said %q, want it to go on with its provider", turn.State, turn.Failure, turn.said())
	}
	if next := c.end(c.send("say hello").ID); next.State != "failed" {
		t.Errorf("the next turn ended as %s and said %q, want the new provider's key refused", next.State, next.said())
	}
}

func ended(t *testing.T) {
	c := talk(t, agentOf(t, harnesses[0]))
	c.run("say hello")
	var session v1.Session
	if status := request(t, "DELETE", "/v1/sessions/"+c.session, "", &session); status != http.StatusOK || session.EndedAt == nil ||
		session.Sandbox != "" {
		t.Fatalf("end the session: status %d, %+v; want its sandbox gone", status, session)
	}
	message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("say hello"))
	message.ContextID = c.session
	if _, err := c.remote.SendMessage(ctx, &a2a.SendMessageRequest{Message: message}); codeOf(err) != "session_ended" {
		t.Errorf("a message to an ended session: %v", err)
	}
}

// A client that follows a turn again gets what the agent has said, and what
// follows.
func resubscribes(t *testing.T) {
	c := talk(t, agentOf(t, harnesses[0]))
	words := strings.Repeat("word ", 20)
	task := c.send("drawl " + words)
	eventually(t, patience, "the turn did not begin to say something", func() bool {
		read, err := c.remote.GetTask(ctx, &a2a.GetTaskRequest{ID: task.ID})
		return err == nil && len(read.Artifacts) > 0
	})
	var said strings.Builder
	var last a2a.TaskState
	for event, err := range c.remote.SubscribeToTask(ctx, &a2a.SubscribeToTaskRequest{ID: task.ID}) {
		if err != nil {
			t.Fatal(err)
		}
		switch event := event.(type) {
		case *a2a.Task:
			for _, artifact := range event.Artifacts {
				for _, part := range artifact.Parts {
					said.WriteString(part.Text())
				}
			}
		case *a2a.TaskArtifactUpdateEvent:
			for _, part := range event.Artifact.Parts {
				said.WriteString(part.Text())
			}
		case *a2a.TaskStatusUpdateEvent:
			last = event.Status.State
		}
	}
	if last != a2a.TaskStateCompleted || strings.Join(strings.Fields(said.String()), " ") != strings.TrimSpace(words) {
		t.Errorf("following the turn again: ended as %s, said %q", last, said.String())
	}
}

// The CLI makes a space, registers an agent in it, talks to the agent, runs
// commands in its session's sandbox, copies a folder out of it, and deletes the
// space.
func commandLine(t *testing.T) {
	command := filepath.Join(t.TempDir(), "aviary")
	build := exec.Command("go", "build", "-o", command, "aviary/cli")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the CLI: %v: %s", err, out)
	}
	team, credential := unique("team"), filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(credential, []byte(masterKey), 0o600); err != nil {
		t.Fatal(err)
	}
	environment := append(os.Environ(), "AVIARY_SERVER=", "AVIARY_TOKEN_FILE="+credential, "AVIARY_SPACE="+team)
	aviary := func(args ...string) string {
		t.Helper()
		run := exec.CommandContext(context.WithoutCancel(ctx), command, append([]string{"--server", apiURL}, args...)...)
		run.Env = environment
		out, err := run.Output()
		if err != nil {
			var stderr []byte
			if failed, ok := err.(*exec.ExitError); ok {
				stderr = failed.Stderr
			}
			t.Fatalf("aviary %s: %v: %s", strings.Join(args, " "), err, stderr)
		}
		return string(out)
	}
	key := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(key, []byte(mockKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	aviary("spaces", "create", team)
	t.Cleanup(func() { request(t, "DELETE", "/v1/spaces/"+team, "", nil) })
	name := unique("cli")
	aviary("providers", "create", name, "--url", mockURL, "--api-key-file", key)
	agent := strings.TrimSpace(aviary("agents", "create", name, "--sandbox", harnesses[0], "--provider", name, "--model", "mock", "-o", "yaml"))
	if !strings.Contains(agent, "name: "+name) {
		t.Fatalf("created agent = %s", agent)
	}
	if said := aviary("chat", name, "-m", "say hello from the CLI"); strings.TrimSpace(said) != "hello from the CLI" {
		t.Errorf("chat said %q", said)
	}
	listed := aviary("sessions", "list", name, "-o", "json")
	var sessions v1.Sessions
	if err := json.Unmarshal([]byte(listed), &sessions); err != nil || len(sessions.Sessions) != 1 {
		t.Fatalf("sessions of the agent = %s, %v", listed, err)
	}
	// Continuing the session shows its turns first.
	if shown := aviary("chat", name, "--session", sessions.Sessions[0].ID); strings.TrimSpace(shown) != "hello from the CLI" {
		t.Errorf("continuing the session showed %q", shown)
	}
	// The CLI must print the full answer once, even when the stream switches to a preview.
	session := sessions.Sessions[0].ID
	reply := strings.Repeat("한글 and text ", 640) + "end"
	if got := strings.TrimSpace(aviary("chat", name, "--session", session, "-m", "say "+reply)); got != reply {
		t.Errorf("the CLI did not reproduce the answer: got %d bytes, want %d", len(got), len(reply))
	}
	// A command runs in the session's sandbox with the CLI's input, and the
	// CLI exits with its exit code.
	if ran := aviary("shell", session, "--", "pwd"); ran != "/home/workspace\n" {
		t.Errorf("shell -- pwd printed %q", ran)
	}
	// It runs confined: the runner is out of sight, and its state read-only,
	// but the home is the agent's, where pip installs.
	if ran := aviary("shell", session, "--", "sh", "-c", "cat /proc/1/comm; (echo x > /home/.aviary/probe) 2>/dev/null || echo state read-only; mkdir -p /home/.local && echo x > /home/.local/probe && echo home"); ran != "bwrap\nstate read-only\nhome\n" {
		t.Errorf("a confined command printed %q", ran)
	}
	shell := exec.CommandContext(context.WithoutCancel(ctx), command, "--server", apiURL, "shell", session, "--", "sh", "-c", "cat; exit 3")
	shell.Env = environment
	shell.Stdin = strings.NewReader("typed")
	var exited *exec.ExitError
	if out, err := shell.Output(); string(out) != "typed" || !errors.As(err, &exited) || exited.ExitCode() != 3 {
		t.Errorf("shell -- sh = %q, %v; want typed, and the exit code 3", out, err)
	}
	// cp copies a folder out of the sandbox, without its links.
	aviary("shell", session, "--", "sh", "-c", "mkdir -p out/sub && echo one > out/a.txt && echo two > out/sub/b.txt && ln -s /etc/passwd out/link")
	copied := filepath.Join(t.TempDir(), "copied")
	aviary("cp", session+":out", copied)
	a, _ := os.ReadFile(filepath.Join(copied, "a.txt"))
	b, _ := os.ReadFile(filepath.Join(copied, "sub", "b.txt"))
	_, link := os.Lstat(filepath.Join(copied, "link"))
	if string(a) != "one\n" || string(b) != "two\n" || !os.IsNotExist(link) {
		t.Errorf("cp copied %q and %q, and the link (%v)", a, b, link)
	}
	aviary("sessions", "delete", session)
	aviary("spaces", "delete", team)
	if left := aviary("spaces", "list"); strings.Contains(left, team) {
		t.Errorf("the deleted space is still listed:\n%s", left)
	}
}

// A command in a terminal has the terminal under gVisor and bubblewrap. The
// sandbox sleeps once the command is over, and the next command wakes it. A
// command reaches out through the runner's proxy and not around it, and the
// Supervisor logs its requests.
func terminal(t *testing.T) {
	c := talk(t, agentOf(t, harnesses[0]))
	c.run("say hello")
	inTerminal := func() {
		t.Helper()
		output, status := execute(t, c.session, true, "sh", "-c", "test -t 0 && test -t 1 && echo terminal")
		if !strings.HasPrefix(output, "terminal") || !strings.Contains(status, `"Success"`) {
			t.Errorf("the command printed %q and ended with %s; want a terminal", output, status)
		}
	}
	inTerminal()
	eventually(t, 2*time.Minute, "the sandbox did not sleep after the command", func() bool {
		return sessionOf(t, c.session).Sandbox == "asleep"
	})
	inTerminal()
	reach := `node -e "fetch(process.argv[1]).then(r => console.log('status', r.status), () => console.log('failed'))" ` +
		"http://" + mockHost + "/healthz"
	output, status := execute(t, c.session, false, "sh", "-c", reach+"; env -u HTTP_PROXY -u http_proxy "+reach)
	if output != "status 200\nfailed\n" {
		t.Errorf("the fetches through the proxy and around it printed %q and ended with %s; want status 200, then failed", output, status)
	}
	var logged map[string]any
	eventually(t, soon, "the Supervisor did not log the command's request to "+mockHost, func() bool {
		for _, line := range supervisorLog(t) {
			if line["msg"] == "request of a command in a sandbox" && line["session"] == c.session && line["host"] == mockHost {
				logged = line
				return true
			}
		}
		return false
	})
	if logged["method"] != "GET" || logged["path"] != "/healthz" || logged["status"] != float64(200) ||
		logged["space"] != "default" || logged["sandbox"] == "" {
		t.Errorf("the log of the command's request = %v, want a GET of /healthz that the host answered with 200, in the space default", logged)
	}
	c.run("say again")
}

// execute runs the command in the session's sandbox, in a terminal if tty,
// and returns its output and the status with which it ended. While the sandbox
// cannot be woken, as when its snapshot is not stored yet or no worker has
// room, the API answers 503 for the caller to try again.
func execute(t *testing.T, session string, tty bool, command ...string) (output, status string) {
	t.Helper()
	query := url.Values{"command": command, "tty": {strconv.FormatBool(tty)}}
	var conn *websocket.Conn
	eventually(t, patience, "the sandbox took no command", func() bool {
		opened, answer, err := websocket.Dial(ctx, apiURL+"/v1/sessions/"+session+"/exec?"+query.Encode(),
			&websocket.DialOptions{Subprotocols: []string{"v5.channel.k8s.io"}})
		if err != nil && (answer == nil || answer.StatusCode != http.StatusServiceUnavailable) {
			t.Fatal(err)
		}
		conn = opened
		return err == nil
	})
	defer conn.CloseNow()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return output, status
		}
		switch data[0] {
		case 1:
			output += string(data[1:])
		case 3:
			status = string(data[1:])
		}
	}
}

// asked sends a request about the workspace of the session: at follows the
// workspace's path, and header holds a name and a value by turns. It returns
// the status, the headers and the body of the answer. It tries again as
// execute does.
func asked(t *testing.T, method, session, at string, body []byte, header ...string) (int, http.Header, []byte) {
	t.Helper()
	var response *http.Response
	var answer []byte
	eventually(t, patience, method+" "+at+" was not answered", func() bool {
		sent, err := http.NewRequestWithContext(ctx, method, apiURL+"/v1/sessions/"+session+"/workspace"+at, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i+1 < len(header); i += 2 {
			sent.Header.Set(header[i], header[i+1])
		}
		if response, err = http.DefaultClient.Do(sent); err != nil {
			t.Fatalf("%s %s: %v", method, at, err)
		}
		defer response.Body.Close()
		if answer, err = io.ReadAll(response.Body); err != nil {
			t.Fatalf("%s %s: %v", method, at, err)
		}
		return response.StatusCode != http.StatusServiceUnavailable
	})
	return response.StatusCode, response.Header, answer
}

// The workspace of a session's sandbox is read and changed over the API.
// What a command wrote there is listed, found, read and sent as a ZIP file,
// and a command finds what the API wrote, moved and deleted. A request
// wakes a sandbox that sleeps, and a link is followed only in the
// workspace.
func workspace(t *testing.T) {
	c := talk(t, agentOf(t, harnesses[0]))
	c.run("say hello")
	made := "mkdir -p src/util && printf 'package main' > src/main.go && printf 'package util' > src/util/strings.go && " +
		"printf '# Read me' > README.md && ln -s README.md latest && ln -s /etc/passwd elsewhere && echo made"
	if output, status := execute(t, c.session, false, "sh", "-c", made); output != "made\n" {
		t.Fatalf("the command that makes the files printed %q and ended with %s", output, status)
	}
	asleep := func() bool { return sessionOf(t, c.session).Sandbox == "asleep" }
	eventually(t, 2*time.Minute, "the idle session's sandbox did not sleep", asleep)

	// A listing wakes the sandbox, whose runner answers: its directories first, and
	// each kind by name. A link is as what it names in the workspace, or a link.
	var listed v1.WorkspaceListing
	status, _, answer := asked(t, "GET", c.session, "", nil)
	if status != http.StatusOK || json.Unmarshal(answer, &listed) != nil {
		t.Fatalf("list the workspace of a sandbox that sleeps: %d %s", status, answer)
	}
	var names []string
	for _, entry := range listed.Entries {
		names = append(names, entry.Name+" "+entry.Type)
	}
	if want := "src directory, elsewhere symlink, latest file, README.md file"; strings.Join(names, ", ") != want {
		t.Errorf("the workspace lists %v, want %s", names, want)
	}
	readme := listed.Entries[len(listed.Entries)-1]
	if readme.Size == nil || *readme.Size != 9 || readme.Version == "" || time.Since(readme.ModifiedAt) > time.Hour {
		t.Errorf("the entry of README.md = %+v", readme)
	}

	var found v1.WorkspaceFound
	if status, _, answer := asked(t, "GET", c.session, "/search?query=STRINGS", nil); status != http.StatusOK ||
		json.Unmarshal(answer, &found) != nil || len(found.Entries) != 1 || found.Entries[0].Path != "src/util/strings.go" {
		t.Errorf("a search for STRINGS: %d %s", status, answer)
	}

	// A file whole, with its version, and by a range. Not one that a link
	// names outside the workspace.
	status, header, answer := asked(t, "GET", c.session, "/content?path=README.md", nil)
	if status != http.StatusOK || string(answer) != "# Read me" || header.Get("ETag") != `"`+readme.Version+`"` {
		t.Errorf("read README.md: %d %q, ETag %s, want the version %s", status, answer, header.Get("ETag"), readme.Version)
	}
	if status, header, answer := asked(t, "GET", c.session, "/content?path=src/main.go", nil, "Range", "bytes=8-"); status != http.StatusPartialContent ||
		string(answer) != "main" || header.Get("Content-Range") != "bytes 8-11/12" {
		t.Errorf("a range of src/main.go: %d %q %s", status, answer, header.Get("Content-Range"))
	}
	if status, _, answer := asked(t, "GET", c.session, "/content?path=elsewhere", nil); status != http.StatusNotFound {
		t.Errorf("read a link that leaves the workspace: %d %s", status, answer)
	}

	// A directory as a ZIP file.
	status, header, answer = asked(t, "GET", c.session, "/archive?path=src", nil)
	packed, err := zip.NewReader(bytes.NewReader(answer), int64(len(answer)))
	if status != http.StatusOK || err != nil {
		t.Fatalf("the archive of src: %d %s, %v", status, header.Get("Content-Type"), err)
	}
	contents := map[string]string{}
	for _, file := range packed.File {
		if opened, err := file.Open(); err == nil {
			content, _ := io.ReadAll(opened)
			opened.Close()
			contents[file.Name] = string(content)
		}
	}
	if contents["src/main.go"] != "package main" || contents["src/util/strings.go"] != "package util" {
		t.Errorf("the archive of src has %v", contents)
	}

	// A file is written, and replaced only as it was read. One that is
	// larger than a request to the runner at once goes through too.
	large := make([]byte, 8<<20)
	if _, err := rand.Read(large); err != nil {
		t.Fatal(err)
	}
	for at, content := range map[string][]byte{"notes/todo.md": []byte("first"), "data/large.bin": large} {
		if status, _, answer := asked(t, "PUT", c.session, "/content?path="+at, content); status != http.StatusCreated {
			t.Fatalf("write %s: %d %s", at, status, answer)
		}
	}
	if status, _, answer := asked(t, "GET", c.session, "/content?path=data/large.bin", nil); status != http.StatusOK || !bytes.Equal(answer, large) {
		t.Errorf("read the large file back: %d, %d bytes", status, len(answer))
	}
	if status, _, answer := asked(t, "PUT", c.session, "/content?path=README.md", []byte("# Mine"), "If-Match", `"`+readme.Version+`"`); status != http.StatusOK {
		t.Errorf("write README.md as it was read: %d %s", status, answer)
	}
	if status, _, answer := asked(t, "PUT", c.session, "/content?path=README.md", []byte("# Stale"), "If-Match", `"`+readme.Version+`"`); status != http.StatusPreconditionFailed {
		t.Errorf("write README.md with the version that it had: %d %s", status, answer)
	}

	// A directory is made, a file moves, and a directory goes with what it
	// holds.
	if status, _, answer := asked(t, "PUT", c.session, "/directory?path=drafts/old", nil); status != http.StatusCreated {
		t.Errorf("make a directory: %d %s", status, answer)
	}
	if status, _, answer := asked(t, "POST", c.session, "/move", []byte(`{"from": "notes/todo.md", "to": "drafts/todo.md"}`), "Content-Type", "application/json"); status != http.StatusOK {
		t.Errorf("move a file: %d %s", status, answer)
	}
	if status, _, answer := asked(t, "DELETE", c.session, "?path=src", nil); status != http.StatusNoContent {
		t.Errorf("delete a directory: %d %s", status, answer)
	}
	seen := "cat README.md; echo; cat drafts/todo.md; echo; ls -d src notes/todo.md drafts/old 2>/dev/null; wc -c < data/large.bin"
	if output, _ := execute(t, c.session, false, "sh", "-c", seen); output != "# Mine\nfirst\ndrafts/old\n8388608\n" {
		t.Errorf("a command finds %q in the workspace", output)
	}
	// The files of the agent's user are the command's to change.
	if output, _ := execute(t, c.session, false, "sh", "-c", "echo more >> drafts/todo.md && rm data/large.bin && echo changed"); output != "changed\n" {
		t.Errorf("a command that changes what the API wrote printed %q", output)
	}
}

// declare makes a namespace with a Space, which declares the space of the
// namespace's name. ready is as that of apply.
func declare(t *testing.T, name string) (ready func() (status, message string)) {
	t.Helper()
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := cluster.CoreV1().Namespaces().Create(ctx, namespace, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cluster.CoreV1().Namespaces().Delete(context.Background(), name, metav1.DeleteOptions{}) })
	// A namespace declares one space.
	if _, err := resource(name, "Space", name, nil); !apierrors.IsInvalid(err) {
		t.Fatalf("a Space that is not named space: %v, want the cluster to refuse it", err)
	}
	return apply(t, name, "Space", "space", map[string]any{})
}

// apply makes the resource of the kind in the namespace. ready returns the status
// and the message of the resource's condition Ready.
func apply(t *testing.T, namespace, kind, name string, spec map[string]any) (ready func() (status, message string)) {
	t.Helper()
	made, err := resource(namespace, kind, name, spec)
	if err != nil {
		t.Fatal(err)
	}
	return func() (string, string) {
		t.Helper()
		read, err := made.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		conditions, _, _ := unstructured.NestedSlice(read.Object, "status", "conditions")
		for _, condition := range conditions {
			if fields, _ := condition.(map[string]any); fields["type"] == "Ready" {
				return fmt.Sprint(fields["status"]), fmt.Sprint(fields["message"])
			}
		}
		return "", ""
	}
}

// resource makes the resource of the kind in the namespace, and returns the
// resources of its kind there.
func resource(namespace, kind, name string, spec map[string]any) (dynamic.ResourceInterface, error) {
	plural := strings.ToLower(kind) + "s"
	if kind == "Sandbox" {
		plural = "sandboxes"
	}
	of := resources.Resource(schema.GroupVersionResource{Group: "aviary-project.dev", Version: "v1alpha1", Resource: plural}).Namespace(namespace)
	_, err := of.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "aviary-project.dev/v1alpha1", "kind": kind, "metadata": map[string]any{"name": name}, "spec": spec,
	}}, metav1.CreateOptions{})
	return of, err
}

// becomesReady waits until the resource of ready is ready.
func becomesReady(t *testing.T, what string, ready func() (status, message string)) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(200 * time.Millisecond) {
		status, why := ready()
		if status == "True" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not become ready: %s", what, why)
		}
	}
}

// secretIn puts the Secret into the namespace, and lets the Supervisors read those
// that are there.
func secretIn(t *testing.T, namespace, name string, data map[string]string) {
	t.Helper()
	if _, err := cluster.CoreV1().Secrets(namespace).Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name}, StringData: data,
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cluster.RbacV1().RoleBindings(namespace).Create(ctx, &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "aviary-secrets"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "aviary-secrets"},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "aviary-supervisor", Namespace: system}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

// The resources of a namespace declare a space with all that is in it. Its agent
// works with the model provider and the MCP server that they declare, whose key and
// header are in a Secret there, and its sessions run, sleep and wake in the space's
// atespace. Deleting the namespace deletes the space's agents and ends their
// sessions, and the namespace goes once a Supervisor has seen to that.
func spacesFollowDeclarations(t *testing.T) {
	ctx := context.Background()
	name, probe := unique("team"), unique("probe")
	becomesReady(t, "the Space", declare(t, name))
	inSecret := func(key string) map[string]any { return map[string]any{"name": "endpoints", "key": key} }
	spec := map[string]any{"sandbox": "small", "provider": "mock", "model": "mock", "mcpServers": []any{"web"}}
	ready := apply(t, name, "Agent", "reviewer", spec)
	eventually(t, time.Minute, "the Agent did not say that its sandbox, its provider and its server are missing", func() bool {
		_, message := ready()
		return message == "the space has no sandbox small, no model provider mock, no MCP server web"
	})
	apply(t, name, "Sandbox", "small", map[string]any{"image": imageOf(t, harnesses[0]), "resources": map[string]any{"limits": map[string]any{"cpu": "500m", "memory": "1Gi"}}})
	secretIn(t, name, "endpoints", map[string]string{"model": mockKey, "authorization": "Bearer " + mockKey, "probe": probe})
	apply(t, name, "ModelProvider", "mock", map[string]any{"url": mockURL, "apiKey": map[string]any{"secretRef": inSecret("model")}})
	apply(t, name, "MCPServer", "web", map[string]any{"http": map[string]any{"url": "http://" + mcpHost + "/mcp", "headers": []any{
		map[string]any{"name": "Authorization", "secretRef": inSecret("authorization")}, map[string]any{"name": "X-Probe", "secretRef": inSecret("probe")},
	}}})
	becomesReady(t, "the Agent", ready)

	agent := agentPath(name, "reviewer")
	c := talk(t, agent)
	if heard := c.run(`use web headers {"names": ["x-probe"]}`); !strings.Contains(heard.said(), "x-probe: "+probe) {
		t.Fatalf("the MCP server was not sent the value in the Secret: said %q", heard.said())
	}
	said := "say " + unique("before")
	if answered := c.run(said); !strings.Contains(answered.said(), strings.TrimPrefix(said, "say ")) {
		t.Fatalf("the agent of the space said %q", answered.said())
	}
	if status := request(t, "DELETE", "/v1"+agent, "", nil); status != http.StatusConflict {
		t.Errorf("DELETE of the declared agent: status %d, want 409", status)
	}
	// People change by hand only what the Space leaves to them.
	spaces := resources.Resource(schema.GroupVersionResource{Group: "aviary-project.dev", Version: "v1alpha1", Resource: "spaces"}).Namespace(name)
	for editable, refused := range map[string]bool{`["agents"]`: true, `["Agent"]`: false} {
		if _, err := spaces.Patch(ctx, "space", types.MergePatchType, []byte(`{"spec": {"editable": `+editable+`}}`), metav1.PatchOptions{}); apierrors.IsInvalid(err) != refused {
			t.Fatalf("a Space with editable %s: %v, want it refused: %t", editable, err, refused)
		}
	}
	eventually(t, time.Minute, "the space's providers can still be changed by hand", func() bool {
		return request(t, "PUT", "/v1/spaces/"+name+"/model-providers/by-hand", `{"url": "`+mockURL+`"}`, nil) == http.StatusConflict
	})
	if status := request(t, "PUT", "/v1"+agentPath(name, "by-hand"), `{"sandbox": "`+harnesses[0]+`", "provider": "mock", "model": "mock"}`, nil); status != http.StatusCreated {
		t.Errorf("PUT of an agent by hand: status %d, want 201", status)
	}
	eventually(t, 2*time.Minute, "the idle session's sandbox did not sleep", func() bool {
		return sessionOf(t, c.session).Sandbox == "asleep"
	})
	if recalled := c.run("recall"); !strings.Contains(recalled.said(), said) {
		t.Errorf("the session of the space did not recall its turn before it slept: said %q", recalled.said())
	}

	namespaces := cluster.CoreV1().Namespaces()
	if err := namespaces.Delete(ctx, name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, time.Minute, "the deleted namespace is still there", func() bool {
		_, err := namespaces.Get(ctx, name, metav1.GetOptions{})
		return apierrors.IsNotFound(err)
	})
	if status := request(t, "GET", "/v1"+agent, "", nil); status != http.StatusNotFound {
		t.Errorf("GET the agent of the deleted space: status %d, want 404", status)
	}
	eventually(t, time.Minute, "the session of the deleted space did not end", func() bool {
		return sessionOf(t, c.session).EndedAt != nil
	})
	var listed v1.Spaces
	request(t, "GET", "/v1/spaces", "", &listed)
	for _, listed := range listed.Spaces {
		if listed.Name == name {
			t.Errorf("the deleted space is still listed")
		}
	}
	var told v1.Audit
	request(t, "GET", "/v1/audit?kind=spaces&name="+name, "", &told)
	var changes []string
	for _, entry := range told.Entries {
		changes = append(changes, entry.Resource+" "+entry.Action)
	}
	if want := []string{"Space/space delete", "Space/space update", "Space/space create"}; !slices.Equal(changes, want) {
		t.Errorf("the audit log tells of the space %q, want %q", changes, want)
	}
}

// A SecretStore, OpenBao with its token in a Secret that a RoleBinding lets the
// Supervisors read, gives the values of its space by their keys: a header of an
// MCP server that names one carries its value.
func secretStore(t *testing.T) {
	name, value := unique("vault"), unique("region")
	root, err := cluster.CoreV1().Secrets("openbao").Get(ctx, "openbao-root", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	token := string(root.Data["token"])
	put := cluster.CoreV1().RESTClient().Post().Namespace("openbao").Resource("services").Name("openbao:8200").
		SubResource("proxy").Suffix("v1/secret/data/e2e/"+name).SetHeader("X-Vault-Token", token).
		Body([]byte(`{"data": {"region": "` + value + `"}}`))
	if err := put.Do(ctx).Error(); err != nil {
		t.Fatalf("put the value into OpenBao: %v", err)
	}
	declare(t, name)
	ready := apply(t, name, "SecretStore", "openbao", map[string]any{"vault": map[string]any{
		"address": "http://openbao.openbao.svc.cluster.local:8200", "path": "e2e/" + name,
		"token": map[string]any{"secretRef": map[string]any{"name": "openbao", "key": "token"}},
	}})
	eventually(t, time.Minute, "the SecretStore did not say that the Supervisors may not read its Secret", func() bool {
		_, message := ready()
		return strings.Contains(message, "a RoleBinding in the namespace "+name+" must let them")
	})
	secretIn(t, name, "openbao", map[string]string{"token": token})
	becomesReady(t, "the SecretStore", ready)

	web := create(t, name, "mcp-servers", "web", v1.McpServer{
		Transport: v1.TransportHTTP, URL: "http://" + mcpHost + "/mcp",
		Headers: []v1.Header{
			{Name: "authorization", Credential: *secret("Bearer " + mockKey)},
			{Name: "x-region", Credential: v1.Credential{StoreRef: &v1.KeyRef{Name: "openbao", Key: "region"}}},
		},
	})
	agent := agentOf(t, harnesses[0], func(agent *v1.Agent) { agent.Space, agent.McpServers = name, []string{web} })
	c := talk(t, agent)
	if heard := c.run("use " + web + ` headers {"names": ["x-region"]}`); !strings.Contains(heard.said(), "x-region: "+value) {
		t.Errorf("the MCP server was not sent the value in the secret store: said %q", heard.said())
	}
}

// showing returns a message of the text whose sender shows the surfaces that
// agents draw.
func showing(text string, parts ...*a2a.Part) *a2a.Message {
	message := a2a.NewMessage(a2a.MessageRoleUser, append([]*a2a.Part{a2a.NewTextPart(text)}, parts...)...)
	message.Metadata = map[string]any{"a2uiRendererCapabilities": map[string]any{
		"1.0": map[string]any{"supportedCatalogIds": []any{"urn:aviary:a2ui:v1"}},
	}}
	return message
}

// pressing returns a part that reports the press of a button on the surface,
// as the A2A extension of A2UI has it.
func pressing(surface, name string, context map[string]any) *a2a.Part {
	part := a2a.NewDataPart([]any{map[string]any{"version": "1.0", "action": map[string]any{
		"name": name, "surfaceId": surface, "sourceComponentId": "button",
		"timestamp": time.Now().UTC().Format(time.RFC3339), "context": context,
	}}})
	part.MediaType = "application/a2ui+json"
	return part
}

// itemsOf returns the items of the turn of the type.
func itemsOf(t *testing.T, of turn, kind string) []map[string]any {
	t.Helper()
	var items []map[string]any
	for _, encoded := range of.Items {
		var item map[string]any
		if err := json.Unmarshal(encoded, &item); err != nil {
			t.Fatal(err)
		}
		if item["type"] == kind {
			items = append(items, item)
		}
	}
	return items
}

// waitsOn sends the message, whose agent waits on a surface, and returns
// the turn's task once the turn waits and its sandbox sleeps.
func (c *conversation) waitsOn(message *a2a.Message) *a2a.Task {
	c.t.Helper()
	asked := c.tell(message)
	eventually(c.t, patience, "the agent did not wait on its surface", func() bool {
		read, err := c.remote.GetTask(ctx, &a2a.GetTaskRequest{ID: asked.ID})
		return err == nil && read.Status.State == a2a.TaskStateInputRequired
	})
	eventually(c.t, 2*time.Minute, "the sandbox of the turn that waits did not sleep", func() bool {
		return sessionOf(c.t, c.session).Sandbox == "asleep"
	})
	return asked
}

// An agent draws surfaces with show, for a sender that shows them, and the
// task's history has them. A button of a surface that the agent did not wait
// on reports its press in the next message. A surface that the agent waits
// on has its sandbox sleep for as long as the person takes, and the answer
// wakes the sandbox and is the result of the call. A turn that is stopped
// while it waits ends.
func surfaces(t *testing.T, harness string, takes time.Duration) {
	c := talk(t, agentOf(t, harness, func(agent *v1.Agent) { agent.A2UI = true }))
	figures := `{"ui": "<a2ui>\nsurface(\"figures\")\nroot = Stat(\"Trials\", 42)\n</a2ui>"}`
	task := c.tell(showing("use aviary show " + figures))
	drew := c.end(task.ID)
	if drew.State != "completed" || !strings.Contains(drew.said(), "Shown.") {
		t.Fatalf("the turn that drew ended as %s %v, and said %q", drew.State, drew.Failure, drew.said())
	}
	if drawn := itemsOf(t, drew, "surface"); len(drawn) != 1 || drawn[0]["id"] != "figures" {
		t.Errorf("surfaces of the turn = %v, want figures", drawn)
	}
	read, err := c.remote.GetTask(ctx, &a2a.GetTaskRequest{ID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	shown := false
	for _, message := range read.History {
		for _, part := range message.Parts {
			shown = shown || part.MediaType == "application/a2ui+json" && message.Role == a2a.MessageRoleAgent
		}
	}
	if !shown {
		t.Errorf("the task's history has no surface: %+v", read.History)
	}

	pressed := showing("attached", pressing("figures", "win_back", map[string]any{"segment": "trial"}))
	pressed.ReferenceTasks = []a2a.TaskID{task.ID}
	next := c.end(c.tell(pressed).ID)
	if said := next.said(); next.State != "completed" || !strings.Contains(said, "win_back") || !strings.Contains(said, `"surfaceId":"figures"`) {
		t.Errorf("the model was told %q of the action, in a turn that ended as %s", said, next.State)
	}

	draft := `{"waits": "mail", "ui": "<a2ui>\nsurface(\"mail\")\n$/body = \"Hi Kim\"\nroot = Column([TextField(\"Body\", $/body), Button(Text(\"Send\"), action=Event(\"send_now\"))])\n</a2ui>"}`
	asked := c.waitsOn(showing("use aviary show " + draft))
	time.Sleep(takes)
	waiting, err := c.remote.GetTask(ctx, &a2a.GetTaskRequest{ID: asked.ID})
	if err != nil || waiting.Status.State != a2a.TaskStateInputRequired || waiting.Status.Message == nil {
		t.Fatalf("lost the question while asleep: %v, %v", waiting, err)
	}
	var target *a2a.Part
	for _, part := range waiting.Status.Message.Parts {
		if data, _ := part.Data().(map[string]any); data["surface"] != nil {
			target = part
			break
		}
	}
	if target == nil {
		t.Fatal("the waiting task has no surface target")
	}
	answer := a2a.NewMessageForTask(a2a.MessageRoleUser, asked, a2a.NewTextPart("Send it now"), target, pressing("mail", "send_now", map[string]any{"body": "Hi Kim"}))
	answer.Metadata = map[string]any{"a2uiRendererDataModel": map[string]any{
		"version": "1.0", "surfaces": map[string]any{"mail": map[string]any{"body": "Hi Kim"}},
	}}
	c.tell(answer)
	answered := c.end(asked.ID)
	if answered.State != "completed" {
		t.Fatalf("the turn that waited ended as %s %v", answered.State, answered.Failure)
	}
	if said := answered.said(); !strings.Contains(said, "Send it now") || !strings.Contains(said, "send_now") {
		t.Errorf("the agent got %q as the answer", said)
	}
	if answers := itemsOf(t, answered, "answer"); len(answers) != 1 || answers[0]["surface"] != "mail" || answers[0]["text"] != "Send it now" {
		t.Errorf("answers of the turn = %v", answers)
	}
	// The sandbox woke with a clock that is right.
	checkTimes(t, c.end(c.tell(showing("run true")).ID))

	stopped := c.waitsOn(showing("use aviary show " + draft))
	if _, err := c.remote.CancelTask(ctx, &a2a.CancelTaskRequest{ID: stopped.ID}); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if last := c.end(stopped.ID); last.State != "cancelled" {
		t.Errorf("the turn stopped while it waited ended as %s %v", last.State, last.Failure)
	}
}
