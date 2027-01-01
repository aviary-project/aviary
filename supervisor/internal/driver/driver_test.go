package driver

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "aviary/api/v1"
	"aviary/supervisor/internal/events"
	"aviary/supervisor/internal/events/eventstest"
	memorylog "aviary/supervisor/internal/events/memory"
	"aviary/supervisor/internal/gateway"
	"aviary/supervisor/internal/metrics"
	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/sandbox/runnertest"
	"aviary/supervisor/internal/sandbox/sandboxtest"
	"aviary/supervisor/internal/store"
	"aviary/supervisor/internal/store/storetest"
	"aviary/supervisor/internal/turnrecord"
)

var ctx = context.Background()

// patience is how long a test waits for what should happen. Only a test that
// fails waits for so long, so it leaves room for a busy computer.
const patience = 30 * time.Second

type installation struct {
	t        *testing.T
	database string
	store    *store.Store
	log      *memorylog.Log
	events   *events.Streams
	service  *sandboxtest.Service
	config   Config
	// space is the space of the agents.
	space uuid.UUID
}

// atespace is the atespace of the installation's space.
const atespace = "default"

// sandboxOf returns the ID of the session's sandbox.
func sandboxOf(session uuid.UUID) string {
	return sandbox.ID(atespace, session)
}

// install uses an in-memory sandbox service and event log.
func install(t *testing.T, changes ...func(*Config)) *installation {
	t.Helper()
	log := memorylog.New()
	database := storetest.New(t)
	i := &installation{
		t: t, database: database, store: storetest.Open(t, database), log: log,
		events: events.New(log, time.Hour), service: sandboxtest.New(t),
	}
	i.space = storetest.Space(t, i.store, atespace).ID
	if err := i.service.CreateAtespace(ctx, atespace); err != nil {
		t.Fatal(err)
	}
	i.config = testConfig()
	for _, change := range changes {
		change(&i.config)
	}
	return i
}

// define has the space of the installation define a sandbox so.
func (i *installation) define(of store.Definition) {
	i.t.Helper()
	storetest.Put(i.t, i.store, store.LockedSpace.PutSandbox, store.Sandbox{Space: i.space, Definition: of})
}

// opencode is the built-in sandbox of the tests, and renewed what a space defines instead.
var (
	opencode = store.Definition{Name: "opencode", Image: "registry.example.com/opencode@sha256:0123", Size: store.Size(small)}
	renewed  = store.Definition{Name: "opencode", Image: "registry.example.com/opencode@sha256:4567", Size: store.Size(small)}
)

func testConfig() Config {
	return Config{
		Builtins:   map[string]store.Definition{"opencode": opencode},
		Hosts:      []sandbox.Host{{TLS: true, Name: "*", Port: 443}},
		MaxStartup: time.Minute,
		MaxTurn:    time.Hour,
		// Short, so that a test does not wait for a sweep. A lease lasts for
		// three, though, and has to outlast the pauses of a busy computer: a
		// turn that loses it just as it is given to its runner does not start.
		Sweep: 500 * time.Millisecond,

		MaxActiveSessionsPerSender: 10,
	}
}

// dispatch runs a single pass synchronously, without the background loops.
func (d *Driver) dispatch(ctx context.Context) {
	for waiting := d.dispatchAwake(ctx, uuid.Nil); len(waiting) > 0; {
		refused := d.placeAndDispatch(ctx, waiting[0])
		if waiting = waiting[1:]; refused != nil {
			waiting = slices.DeleteFunc(waiting, refused)
		}
	}
}

// supervisor starts a driver and returns it with a function that stops it.
// The driver stops at the end of the test at the latest.
func (i *installation) supervisor() (*Driver, func()) {
	driver := New(i.config, i.service, i.store, i.events, metrics.New(nil))
	return driver, i.start(driver)
}

func (i *installation) start(driver *Driver) func() {
	running, cancel := context.WithCancel(i.t.Context())
	stopped := make(chan struct{})
	go func() {
		driver.Run(running)
		close(stopped)
	}()
	stop := func() {
		cancel()
		<-stopped
	}
	i.t.Cleanup(stop)
	return stop
}

// session returns a session of a new agent, which begins with its first
// message. The agent's model is a-model of the provider "models", and its sandbox
// opencode unless it names one.
func (i *installation) session(agent store.Agent) *store.Session {
	i.t.Helper()
	storetest.Put(i.t, i.store, store.LockedSpace.PutProvider, store.Provider{Space: i.space, Name: "models", URL: "https://models.example.com/v1/"})
	agent.Space, agent.Name, agent.Provider, agent.Model = i.space, "agent-"+strings.ToLower(rand.Text()), "models", "a-model"
	agent.Sandbox = cmp.Or(agent.Sandbox, "opencode")
	made := storetest.Put(i.t, i.store, store.LockedSpace.PutAgent, agent)
	return &store.Session{AgentID: made.ID, Owner: store.Admin.ID}
}

// principal returns the person of the name, or else store.Admin.
func (i *installation) principal(name string) store.Principal {
	i.t.Helper()
	if name == "" {
		return store.Admin
	}
	return storetest.Person(i.t, i.store, name)
}

// idle returns a session of a new agent that has begun and has no unfinished
// turn: its first message was cancelled in the queue.
func (i *installation) idle() *store.Session {
	i.t.Helper()
	return i.idleAs(store.Admin.ID)
}

func (i *installation) idleAs(owner uuid.UUID) *store.Session {
	i.t.Helper()
	session := i.session(store.Agent{})
	begun, turn, _, err := i.store.CreateSession(ctx, session.AgentID, uuid.New(), nil, 0, nil, owner)
	if err != nil {
		i.t.Fatal(err)
	}
	if _, _, err := i.store.CancelTurn(ctx, turn.ID, uuid.Nil); err != nil {
		i.t.Fatal(err)
	}
	return &begun
}

func (i *installation) sessionOf(id uuid.UUID) store.Session {
	i.t.Helper()
	session, err := i.store.Session(ctx, id)
	if err != nil {
		i.t.Fatal(err)
	}
	return session
}

// sent returns a message with the text as a client sends it, A2A's JSON.
func sent(text string) json.RawMessage {
	message, _ := json.Marshal(map[string]any{"role": "ROLE_USER", "parts": []map[string]string{{"text": text}}})
	return message
}

// send accepts the message as the session's next turn, which is the first
// of a session that has not begun.
func (i *installation) send(driver *Driver, session *store.Session, text string) store.Turn {
	i.t.Helper()
	turn, err := driver.Accept(ctx, store.Submission{AgentID: session.AgentID, SessionID: session.ID, Message: sent(text), Sender: store.Principal{ID: session.Owner}})
	if err != nil {
		i.t.Fatal(err)
	}
	session.ID = turn.SessionID
	return turn
}

func (i *installation) turn(id uuid.UUID) store.Turn {
	i.t.Helper()
	turn, err := i.store.Turn(ctx, id)
	if err != nil {
		i.t.Fatal(err)
	}
	return turn
}

// sandbox returns the name of the session's sandbox, or "" if it has none.
func (i *installation) sandbox(session *store.Session) string {
	i.t.Helper()
	return i.sessionOf(session.ID).Sandbox
}

// told returns the types of the turn's events, as clients read them.
func (i *installation) told(turn uuid.UUID) []string {
	i.t.Helper()
	var types []string
	after := events.Start
	for {
		batch, err := i.events.Read(ctx, turn, after, time.Millisecond)
		if err != nil {
			i.t.Fatal(err)
		}
		if len(batch) == 0 {
			return types
		}
		for _, event := range batch {
			types = append(types, event.Type)
		}
		after = batch[len(batch)-1].ID
	}
}

// toldAll waits for the turn's last event, which the driver tells once it
// has recorded how the turn ended, and returns the types of the turn's
// events.
func (i *installation) toldAll(turn uuid.UUID) []string {
	i.t.Helper()
	for end := time.Now().Add(patience); ; time.Sleep(5 * time.Millisecond) {
		told := i.told(turn)
		if (len(told) > 0 && events.IsLast(told[len(told)-1])) || time.Now().After(end) {
			return told
		}
	}
}

// ended waits for the turn to end and returns it.
func (i *installation) ended(id uuid.UUID) store.Turn {
	i.t.Helper()
	for end := time.Now().Add(patience); ; time.Sleep(5 * time.Millisecond) {
		if turn := i.turn(id); turn.EndedAt != nil {
			return turn
		}
		if time.Now().After(end) {
			i.t.Fatalf("turn did not end; events: %v", i.told(id))
		}
	}
}

// eventually waits until holds returns true.
func (i *installation) eventually(what string, holds func() bool) {
	i.t.Helper()
	for end := time.Now().Add(patience); !holds(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			i.t.Fatalf("timed out waiting until %s", what)
		}
	}
}

func failed(turn store.Turn, reason string) bool {
	return turn.State == store.TurnFailed && turn.Failure != nil && turn.Failure.Reason == reason
}

var (
	started  = map[string]string{"harness_session_id": "s-1"}
	finished = map[string]string{"stop_reason": "end_turn"}
)

func TestATurnRunsInTheSandboxOfItsSession(t *testing.T) {
	t.Parallel()
	i := install(t, func(config *Config) { config.Batch = 40 * time.Millisecond })
	driver, _ := i.supervisor()
	session := i.session(store.Agent{Instructions: "be kind"})
	turn := i.send(driver, session, "hello")

	// The runner gets the message, the agent's instructions, how long it is
	// to gather what the agent says, and how often it is to report the
	// resources of the sandbox that are in use.
	given := i.service.Turn(t)
	if given.ID != turn.ID.String() || given.Text != "hello" || given.Instructions != "be kind" || given.BatchMilliseconds != 40 ||
		given.SampleMilliseconds != sampling.Milliseconds() {
		t.Errorf("runner got %+v", given)
	}
	// The harness reaches the provider at its URL, and sends a placeholder in
	// place of its key.
	want := map[string]string{
		"AVIARY_LLM_BASE_URL": "https://models.example.com/v1",
		"AVIARY_LLM_MODEL":    "a-model",
		"AVIARY_LLM_API_KEY":  "aviary",
		"AVIARY_LLM_HEADERS":  "{}",
	}
	for name, value := range want {
		if given.Environment[name] != value {
			t.Errorf("harness env %s = %q, want %q", name, given.Environment[name], value)
		}
	}
	if len(given.Environment) != len(want) {
		t.Errorf("harness env = %v", given.Environment)
	}
	made := i.service.Made()[given.Sandbox]
	// The sandbox reaches the installation's hosts and the provider.
	reached := []sandbox.Host{{TLS: true, Name: "*", Port: 443}, {TLS: true, Name: "models.example.com", Port: 443}}
	if i.sandbox(session) != given.Sandbox || made.Session != session.ID || made.Definition != (sandbox.Definition{Image: opencode.Image, Size: small}) ||
		!slices.Equal(made.Egress.Hosts, reached) || len(made.Egress.Secrets) != 0 {
		t.Errorf("session sandbox = %q, turn sandbox = %q, request = %+v", i.sandbox(session), given.Sandbox, made)
	}
	if state := i.sessionOf(session.ID).SandboxState; state != store.SandboxAwake {
		t.Errorf("recorded sandbox state = %q, want awake", state)
	}

	given.Tell("started", started)
	given.Tell("message.delta", map[string]string{"text": "hi"})
	given.Tell("finished", map[string]any{"stop_reason": "end_turn", "usage": map[string]int{"total_tokens": 7, "input_tokens": 5, "output_tokens": 2}})
	ended := i.ended(turn.ID)
	if _, err := i.store.Receiver(ctx, session.ID); err != store.ErrNotFound {
		t.Fatalf("receiver without a session stream: %v", err)
	}
	if ended.State != store.TurnCompleted || ended.StopReason == nil || *ended.StopReason != "end_turn" ||
		ended.Usage == nil || ended.Usage.TotalTokens != 7 || ended.StartedAt == nil {
		t.Errorf("ended turn = %+v", ended)
	}
	if told := i.toldAll(turn.ID); !slices.Equal(told, []string{events.TurnStarted, "message.delta", events.TurnCompleted}) {
		t.Errorf("events = %v", told)
	}

	next := i.send(driver, session, "and then")
	again := i.service.Turn(t)
	if again.Sandbox != given.Sandbox || again.ID != next.ID.String() || len(i.service.Made()) != 1 {
		t.Errorf("next turn sandbox = %q, sandboxes = %v", again.Sandbox, i.service.Made())
	}
	again.Tell("started", started)
	again.Tell("finished", finished)
	i.ended(next.ID)

	// The turn of another session runs in a sandbox of its own.
	plain := i.session(store.Agent{})
	i.send(driver, plain, "hello")
	if other := i.service.Turn(t); other.Sandbox == given.Sandbox {
		t.Errorf("other session's turn = %+v", other)
	}
}

// A session runs one turn at a time: the messages that come while a turn
// runs wait in the queue, and leave it one by one, in the order in which they
// came, once the turn before each has ended.
func TestTheTurnsOfASessionRunOneAfterAnother(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	first := i.send(driver, session, "one")
	given := i.service.Turn(t)
	given.Tell("started", started)
	waiting := []store.Turn{i.send(driver, session, "two"), i.send(driver, session, "three")}
	for n, text := range []string{"two", "three"} {
		// The messages woke the dispatcher, which left them in the queue.
		time.Sleep(100 * time.Millisecond)
		for _, turn := range waiting[n:] {
			if kept := i.turn(turn.ID); kept.State != store.TurnQueued {
				t.Errorf("a turn while the turn before it runs = %+v, want queued", kept)
			}
		}
		given.Tell("finished", finished)
		next := i.service.Turn(t)
		if next.ID != waiting[n].ID.String() || next.Text != text || next.Sandbox != given.Sandbox {
			t.Errorf("the turn given once the one before it ended = %+v, want %s", next, waiting[n].ID)
		}
		given = next
		given.Tell("started", started)
	}
	given.Tell("finished", finished)
	for _, turn := range append([]store.Turn{first}, waiting...) {
		if ended := i.ended(turn.ID); ended.State != store.TurnCompleted {
			t.Errorf("turn %s = %+v, want completed", turn.ID, ended)
		}
	}
}

func TestASessionWhoseSandboxIsGoneGetsANewOne(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	first := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("finished", finished)
	i.ended(first.ID)

	// The new sandbox gets the same name.
	i.service.Lose(given.Sandbox)
	second := i.send(driver, session, "are you there")
	again := i.service.Turn(t)
	if i.sandbox(session) != again.Sandbox || len(i.service.Made()) != 1 {
		t.Errorf("turn sandbox = %q, session sandbox = %q, sandboxes = %v", again.Sandbox, i.sandbox(session), i.service.Made())
	}
	again.Tell("started", started)
	again.Tell("finished", finished)
	if ended := i.ended(second.ID); ended.State != store.TurnCompleted {
		t.Errorf("ended turn = %+v", ended)
	}
}

func TestATurnWhoseSandboxIsLostFails(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	// The sandbox is gone, or is being deleted.
	for _, lose := range []func(string){i.service.Lose, i.service.Terminate} {
		session := i.session(store.Agent{})
		turn := i.send(driver, session, "hello")
		given := i.service.Turn(t)
		given.Tell("started", started)
		i.eventually("the turn has started", func() bool { return i.turn(turn.ID).StartedAt != nil })

		lose(given.Sandbox)
		given.Cut()
		if ended := i.ended(turn.ID); !failed(ended, store.FailureSandboxLost) {
			t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
		}
		if state := i.sessionOf(session.ID).SandboxState; state != store.SandboxLost {
			t.Errorf("recorded sandbox state = %q, want lost", state)
		}

		// The next turn gets a new sandbox.
		next := i.send(driver, session, "and then")
		again := i.service.Turn(t)
		if kept := i.sessionOf(session.ID); again.ID != next.ID.String() || kept.Sandbox != again.Sandbox || kept.SandboxState != store.SandboxAwake {
			t.Errorf("next turn = %+v, session sandbox = %q, recorded as %q", again, kept.Sandbox, kept.SandboxState)
		}
		if state := i.service.State(again.Sandbox); state != sandbox.Running {
			t.Errorf("state of the new sandbox = %s, want Running", state)
		}
	}
}

func TestAReadingThatIsCutOffGoesOn(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	turn := i.send(driver, i.session(store.Agent{}), "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("message.delta", map[string]string{"text": "one"})
	i.eventually("the events are recorded", func() bool { return len(i.told(turn.ID)) == 2 })
	given.Cut()
	given.Tell("message.delta", map[string]string{"text": "two"})
	given.Cut()
	given.Tell("finished", finished)
	if ended := i.ended(turn.ID); ended.State != store.TurnCompleted {
		t.Errorf("ended turn = %+v", ended)
	}
	want := []string{events.TurnStarted, "message.delta", "message.delta", events.TurnCompleted}
	if told := i.toldAll(turn.ID); !slices.Equal(told, want) {
		t.Errorf("events = %v", told)
	}
}

func TestATurnThatDoesNotStartInTimeIsGivenUp(t *testing.T) {
	t.Parallel()
	// No sandbox can be made.
	i := install(t, func(config *Config) { config.MaxStartup = 3 * time.Second })
	if err := i.service.DeleteAtespace(ctx, atespace); err != nil {
		t.Fatal(err)
	}
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	ended := i.ended(turn.ID)
	if !failed(ended, store.FailureStartup) || !strings.Contains(ended.Failure.Message, "which does not exist") {
		t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
	}
	if len(i.service.Made()) != 0 {
		t.Errorf("sandboxes = %v", i.service.Made())
	}

	// A harness that never starts the turn is ended, and its sandbox has the
	// next one.
	i = install(t, func(config *Config) {
		config.MaxStartup = 3 * time.Second
		config.CancelGrace = 3 * time.Second
	})
	driver, _ = i.supervisor()
	session = i.session(store.Agent{})
	turn = i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Stopped(t)
	if ended := i.ended(turn.ID); !failed(ended, store.FailureStartup) || ended.OutcomeUnknown {
		t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
	}
	next := i.send(driver, session, "again")
	if again := i.service.Turn(t); again.Sandbox != given.Sandbox || again.ID != next.ID.String() || i.sandbox(session) != given.Sandbox {
		t.Errorf("next turn = %+v, session sandbox = %q", again, i.sandbox(session))
	}

	// What held up the sandbox is not why the harness did not start.
	i = install(t, func(config *Config) {
		config.MaxStartup = 4 * time.Second
		config.CancelGrace = 3 * time.Second
	})
	i.service.Slow(true)
	driver, _ = i.supervisor()
	turn = i.send(driver, i.session(store.Agent{}), "hello")
	i.eventually("the turn leaves the queue", func() bool { return i.turn(turn.ID).State == store.TurnDispatching })
	time.Sleep(200 * time.Millisecond)
	i.service.Slow(false)
	i.service.Turn(t).Stopped(t)
	if ended := i.ended(turn.ID); !failed(ended, store.FailureStartup) || ended.Failure.Message != "the harness did not start the turn" {
		t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
	}
}

func TestATurnTellsWhyItsRunnerDidNotPrepareIt(t *testing.T) {
	t.Parallel()
	i := install(t, func(config *Config) { config.MaxStartup = 3 * time.Second })
	session := i.idle()
	way := i.cutOff(session)
	way.closed.Store(true)
	driver := New(i.config, way.service, i.store, i.events, metrics.New(nil))
	i.start(driver)
	turn := i.send(driver, session, "hello")
	if ended := i.ended(turn.ID); !failed(ended, store.FailureStartup) || !strings.Contains(ended.Failure.Message, "runner control unavailable") {
		t.Errorf("ended as %s, failure = %+v", ended.State, ended.Failure)
	}
}

// A turn at its limit is told to stop as a person would tell it. Its sandbox
// lives on with the agent's files, and its record is whole.
func TestATurnThatRunsForTooLongIsStopped(t *testing.T) {
	t.Parallel()
	limited := func(t *testing.T) (*installation, *store.Session, store.Turn, *runnertest.Turn, func()) {
		i := install(t, func(config *Config) {
			config.MaxTurn = 2 * time.Second
			config.CancelGrace = 4 * time.Second
		})
		driver, leave := i.supervisor()
		session := i.session(store.Agent{})
		turn := i.send(driver, session, "hello")
		given := i.service.Turn(t)
		given.Tell("started", started)
		return i, session, turn, given, leave
	}
	check := func(t *testing.T, i *installation, session *store.Session, turn store.Turn, given *runnertest.Turn, items string) {
		t.Helper()
		ended := i.ended(turn.ID)
		if !failed(ended, store.FailureTimedOut) || !strings.Contains(ended.Failure.Message, "2s") ||
			ended.OutcomeUnknown || ended.RecordIncomplete || ended.StopReason != nil {
			t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
		}
		if i.service.State(given.Sandbox) != sandbox.Running || i.sandbox(session) != given.Sandbox {
			t.Errorf("sandbox state = %s, session sandbox = %q", i.service.State(given.Sandbox), i.sandbox(session))
		}
		if got := i.items(turn.ID); got != items {
			t.Errorf("items = %s, want %s", got, items)
		}
	}
	t.Run("the harness stops", func(t *testing.T) {
		t.Parallel()
		i, session, turn, given, _ := limited(t)
		given.Stopped(t)
		given.Tell("message.delta", map[string]string{"text": "saved my work"})
		given.Tell("finished", map[string]string{"stop_reason": "cancelled"})
		check(t, i, session, turn, given, `[{"text":"saved my work","type":"message"}]`)
		if told := i.toldAll(turn.ID); !slices.Equal(told, []string{events.TurnStarted, "message.delta", events.TurnFailed}) {
			t.Errorf("events = %v", told)
		}
	})
	t.Run("the harness does not stop", func(t *testing.T) {
		t.Parallel()
		i, session, turn, given, _ := limited(t)
		check(t, i, session, turn, given, `[]`)
	})
	t.Run("another Supervisor sees it stop", func(t *testing.T) {
		t.Parallel()
		i, session, turn, given, leave := limited(t)
		given.Stopped(t)
		leave()
		i.supervisor()
		given.Tell("finished", map[string]string{"stop_reason": "cancelled"})
		check(t, i, session, turn, given, `[]`)
	})
	t.Run("the harness is done first", func(t *testing.T) {
		t.Parallel()
		i, _, turn, given, _ := limited(t)
		given.Stopped(t)
		given.Tell("finished", finished)
		if ended := i.ended(turn.ID); ended.State != store.TurnCompleted || ended.Failure != nil {
			t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
		}
	})
}

// No number of events or bytes is too much for a turn, also where another
// Supervisor goes on with it.
func TestATurnThatTellsVeryMuch(t *testing.T) {
	t.Parallel()
	i := install(t)
	first, leave := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(first, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("message.delta", map[string]string{"text": "saved"})
	i.eventually("saved prefix", func() bool { return i.turn(turn.ID).RecordedSeq == 2 })
	leave()
	const events = 34_000
	for range events {
		given.Tell("hidden", nil)
	}
	given.Tell("message.delta", map[string]string{"text": " suffix"})
	given.Tell("finished", finished)
	i.supervisor()
	got := i.ended(turn.ID)
	if got.State != store.TurnCompleted || got.RecordedSeq != events+4 {
		t.Fatalf("end = %+v, failure = %+v", got, got.Failure)
	}
	if got := i.items(turn.ID); got != `[{"text":"saved suffix","type":"message"}]` {
		t.Fatal(got)
	}
}

func TestATurnWithAnEventTooLargeIsGivenUp(t *testing.T) {
	t.Parallel()
	i := install(t, func(config *Config) { config.CancelGrace = 400 * time.Millisecond })
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("tool.update", map[string]string{"id": "t1", "output": strings.Repeat("a", 2<<20)})
	ended := i.ended(turn.ID)
	if !failed(ended, store.FailureRunner) || !strings.Contains(ended.Failure.Message, "larger than 2 MiB") {
		t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
	}
	if told := i.toldAll(turn.ID); !slices.Equal(told, []string{events.TurnStarted, events.TurnFailed}) {
		t.Errorf("events = %v", told)
	}
	if state := i.service.State(given.Sandbox); state != sandbox.Running {
		t.Errorf("sandbox state = %s, want the harness alone ended", state)
	}
}

// cancel cancels the turn as the API does, with or without announcing it.
func (i *installation) cancel(turn uuid.UUID, announce bool) {
	i.t.Helper()
	if _, _, err := i.store.CancelTurn(ctx, turn, uuid.Nil); err != nil {
		i.t.Fatal(err)
	}
	if announce {
		if err := i.events.AnnounceCancel(ctx, turn); err != nil {
			i.t.Fatal(err)
		}
	}
}

func TestATurnIsToldToStop(t *testing.T) {
	t.Parallel()
	// The cancellation is announced, or found by a sweep.
	for _, announce := range []bool{true, false} {
		i := install(t)
		driver, _ := i.supervisor()
		turn := i.send(driver, i.session(store.Agent{}), "hello")
		given := i.service.Turn(t)
		given.Tell("started", started)
		i.cancel(turn.ID, announce)
		given.Stopped(t)
		given.Tell("finished", map[string]string{"stop_reason": "cancelled"})
		if ended := i.ended(turn.ID); ended.State != store.TurnCancelled {
			t.Errorf("ended turn = %+v", ended)
		}
		if i.service.State(given.Sandbox) != sandbox.Running {
			t.Errorf("sandbox state = %s, want Running", i.service.State(given.Sandbox))
		}
	}
}

// The runner ends a harness that does not stop. The sandbox and the record
// are whole.
func TestAHarnessThatDoesNotStopIsEnded(t *testing.T) {
	t.Parallel()
	i := install(t, func(config *Config) { config.CancelGrace = time.Second })
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("plan.update", map[string]any{"entries": []any{}})
	i.eventually("the plan is streamed", func() bool { return len(i.told(turn.ID)) == 2 })
	i.cancel(turn.ID, true)
	given.Stopped(t)
	if ended := i.ended(turn.ID); ended.State != store.TurnCancelled || ended.OutcomeUnknown || ended.RecordIncomplete {
		t.Errorf("ended turn = %+v", ended)
	}
	saved, err := storetest.ReadRecord(ctx, i.store, turn.ID)
	if err != nil || saved.Checkpoint.RecordedSeq != 3 || saved.Checkpoint.LastOutputSeq != 2 || len(saved.Items) != 1 {
		t.Fatalf("checkpoint after the harness was ended = %+v, %v", saved, err)
	}
	if i.service.State(given.Sandbox) != sandbox.Running || i.sandbox(session) != given.Sandbox {
		t.Errorf("sandbox state = %s, session sandbox = %q", i.service.State(given.Sandbox), i.sandbox(session))
	}
}

func TestATurnThatIsAskedToStopBeforeItsRunnerHasItIsNotRun(t *testing.T) {
	t.Parallel()
	// The sandbox stays starting.
	i := install(t)
	i.service.Slow(true)
	driver, _ := i.supervisor()
	turn := i.send(driver, i.session(store.Agent{}), "hello")
	i.eventually("the follower is preparing the turn", func() bool {
		followed, err := i.store.FollowTurn(ctx, turn.ID)
		return err == nil && followed.State == store.TurnDispatching && followed.Checkpoint.WriterID != uuid.Nil
	})
	i.cancel(turn.ID, true)
	if ended := i.ended(turn.ID); ended.State != store.TurnCancelled {
		t.Errorf("ended turn = %+v", ended)
	}
}

func TestAnotherSupervisorTakesUpATurn(t *testing.T) {
	t.Parallel()
	i := install(t)
	first, leave := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(first, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("message.delta", map[string]string{"text": "one"})
	i.eventually("the events are recorded", func() bool { return len(i.told(turn.ID)) == 2 })

	// While no Supervisor follows the turn, the runner sends another event
	// and the turn is cancelled.
	leave()
	given.Tell("message.delta", map[string]string{"text": "two"})
	i.cancel(turn.ID, false)
	// The next Supervisor records the event and passes the cancellation on.
	second, _ := i.supervisor()
	i.eventually("the second supervisor records the event", func() bool { return len(i.told(turn.ID)) == 3 })
	given.Stopped(t)
	given.Tell("finished", map[string]string{"stop_reason": "cancelled"})
	if ended := i.ended(turn.ID); ended.State != store.TurnCancelled {
		t.Errorf("ended turn = %+v", ended)
	}
	want := []string{events.TurnStarted, "message.delta", "message.delta", events.TurnCancelled}
	if told := i.toldAll(turn.ID); !slices.Equal(told, want) {
		t.Errorf("events = %v", told)
	}
	// The turn was given once, and the session has one sandbox.
	if len(i.service.Made()) != 1 {
		t.Errorf("sandboxes = %v", i.service.Made())
	}
	next := i.send(second, session, "and then")
	if again := i.service.Turn(t); again.ID != next.ID.String() || again.Sandbox != given.Sandbox {
		t.Errorf("next turn = %+v", again)
	}
}

func TestAnotherSupervisorRetriesTheEndOfATurn(t *testing.T) {
	t.Parallel()
	for _, last := range []string{"finished", "failed"} {
		t.Run(last, func(t *testing.T) {
			i := install(t)
			// Refuse the first Supervisor's commit after the runner has sent
			// its last event. Only the second Supervisor gets to retry it.
			storetest.Exec(t, i.database, "alter table turns add constraint refuse_end check (ended_at is null)")
			first := New(i.config, i.service, i.store, i.events, metrics.New(nil))
			first.config.Sweep = time.Minute
			session := i.session(store.Agent{})
			turn := i.send(first, session, "hello")
			first.dispatch(t.Context())
			given := i.service.Turn(t)
			given.Tell("started", started)
			given.Tell("message.delta", map[string]string{"text": "hi"})
			if last == "finished" {
				given.Tell(last, map[string]any{"stop_reason": "end_turn", "usage": store.Usage{TotalTokens: 7}})
			} else {
				given.Tell(last, store.Failure{Reason: store.FailureHarness, Message: "no model"})
			}
			i.eventually("the first Supervisor leaves the turn", func() bool {
				first.mu.Lock()
				defer first.mu.Unlock()
				return first.following[turn.ID] == nil
			})
			if open := i.turn(turn.ID); open.EndedAt != nil || open.StopReason != nil || open.Usage != nil || open.Failure != nil {
				t.Errorf("partially recorded outcome = %+v", open)
			}
			if saved, err := storetest.ReadRecord(ctx, i.store, turn.ID); err != nil || saved.Checkpoint.RecordedSeq != 2 || len(saved.Items) != 1 {
				t.Fatalf("checkpoint before %s: %+v, %v", last, saved, err)
			}

			storetest.Exec(t, i.database, "alter table turns drop constraint refuse_end")
			i.supervisor()
			ended := i.ended(turn.ID)
			want := events.TurnCompleted
			if last == "finished" {
				if ended.State != store.TurnCompleted || ended.StopReason == nil || *ended.StopReason != "end_turn" ||
					ended.Usage == nil || ended.Usage.TotalTokens != 7 || i.sessionOf(session.ID).Usage.TotalTokens != 7 {
					t.Errorf("ended turn = %+v, usage = %+v", ended, ended.Usage)
				}
			} else {
				want = events.TurnFailed
				if !failed(ended, store.FailureHarness) || ended.Failure.Message != "no model" {
					t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
				}
			}
			if told := i.toldAll(turn.ID); !slices.Equal(told, []string{events.TurnStarted, "message.delta", want}) {
				t.Errorf("events = %v", told)
			}
		})
	}
}

func TestATurnThatItsRunnerHasLostIsNotRunAgain(t *testing.T) {
	t.Parallel()
	i := install(t)
	first, leave := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(first, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	i.eventually("the turn has started", func() bool { return i.turn(turn.ID).StartedAt != nil })
	leave()

	// The runner restarts while no Supervisor follows the turn.
	i.service.Restart(given.Sandbox)
	i.supervisor()
	ended := i.ended(turn.ID)
	if !failed(ended, store.FailureRunner) || !strings.Contains(ended.Failure.Message, "no longer has the turn") {
		t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
	}
	// The sandbox is kept, with its home.
	if i.sandbox(session) != given.Sandbox || len(i.service.Made()) != 1 {
		t.Errorf("session sandbox = %q, sandboxes = %v", i.sandbox(session), i.service.Made())
	}
}

func TestCheckpointSurvivesStreamLoss(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.events = events.New(i.log, 400*time.Millisecond)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("message.delta", map[string]string{"text": "one "})
	i.eventually("the events are recorded", func() bool { return len(i.told(turn.ID)) == 2 })

	eventstest.WaitEmpty(t, i.log, turn.ID)
	given.Tell("message.delta", map[string]string{"text": "two"})
	given.Tell("finished", finished)
	if ended := i.ended(turn.ID); ended.State != store.TurnCompleted {
		t.Errorf("ended turn = %+v", ended)
	}
	// A replacement stream continues from the saved output without duplicating the prefix.
	want := []string{"message.delta", events.TurnCompleted}
	if told := i.toldAll(turn.ID); !slices.Equal(told, want) {
		t.Errorf("events = %v", told)
	}
	if said := i.items(turn.ID); said != `[{"text":"one two","type":"message"}]` {
		t.Errorf("items = %v", said)
	}
	// The turn was given once, and the session takes its next message.
	next := i.send(driver, session, "and then")
	if again := i.service.Turn(t); again.ID != next.ID.String() || again.Sandbox != given.Sandbox {
		t.Errorf("next turn = %+v", again)
	}
}

func TestFinishAfterStreamLoss(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.events = events.New(i.log, 400*time.Millisecond)
	driver, _ := i.supervisor()
	turn := i.send(driver, i.session(store.Agent{}), "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("message.delta", map[string]string{"text": "hi"})
	i.eventually("the events are recorded", func() bool { return len(i.told(turn.ID)) == 2 })
	eventstest.WaitEmpty(t, i.log, turn.ID)
	given.Tell("finished", finished)
	if ended := i.ended(turn.ID); ended.State != store.TurnCompleted || ended.RecordIncomplete {
		t.Errorf("ended turn = %+v", ended)
	}
	want := []string{events.TurnCompleted}
	if told := i.toldAll(turn.ID); !slices.Equal(told, want) {
		t.Errorf("events = %v", told)
	}
}

func TestRunnerAndStreamLossKeepCommittedPrefix(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.events = events.New(i.log, 400*time.Millisecond)
	first, leave := i.supervisor()
	turn := i.send(first, i.session(store.Agent{}), "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("message.delta", map[string]string{"text": "one"})
	i.eventually("the prefix commits", func() bool { return len(i.told(turn.ID)) == 2 })
	leave()
	i.left(first, turn.ID)
	eventstest.WaitEmpty(t, i.log, turn.ID)
	i.service.Restart(given.Sandbox)
	i.supervisor()
	ended := i.ended(turn.ID)
	if !ended.OutcomeUnknown || !ended.RecordIncomplete || !failed(ended, store.FailureRunner) || i.items(turn.ID) != `[{"text":"one","type":"message"}]` {
		t.Fatalf("turn after loss = %+v items = %s", ended, i.items(turn.ID))
	}
}

func TestBusyOnlyStopsAnEarlierEndedTurn(t *testing.T) {
	t.Parallel()
	i := install(t)
	original, leave := i.supervisor()
	session := i.session(store.Agent{})
	first := i.send(original, session, "left behind")
	given := i.service.Turn(t)
	leave()
	i.left(original, first.ID)
	d := i.driverWithLog(i.log)
	d.config.Sweep = time.Second
	held, err := i.store.FollowTurn(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := i.store.FinishTurnRecord(ctx, held.Checkpoint.WriterID, held.Checkpoint, nil, store.Outcome{Failure: store.Failure{Reason: store.FailureRunner}}); err != nil {
		t.Fatal(err)
	}
	next := i.send(d, session, "and then")
	d.dispatch(t.Context())
	given.Stopped(t)
	if t2 := i.turn(next.ID); t2.State != store.TurnDispatching || t2.ExecutionID != uuid.Nil {
		t.Fatal("busy granted a turn")
	}
	given.Tell("finished", finished)
	then := i.service.Turn(t)
	if then.ID != next.ID.String() {
		t.Fatalf("wrong turn: %s", then.ID)
	}
	then.Tell("started", started)
	then.Tell("finished", finished)
	if i.ended(next.ID).State != store.TurnCompleted {
		t.Fatal("next turn did not finish")
	}
}

func TestTwoSupervisorsMakeOneSandboxForASession(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver := New(i.config, i.service, i.store, i.events, metrics.New(nil))
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	if _, err := i.store.DispatchTurn(ctx, turn.ID); err != nil {
		t.Fatal(err)
	}
	followed, err := i.store.FollowTurn(ctx, turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Both find the session without a sandbox and create one.
	var made [2]string
	for n := range made {
		if made[n], err = driver.provide(ctx, &run{turn: followed}, sandbox.Egress{}); err != nil {
			t.Fatal(err)
		}
	}
	if made[0] != made[1] || i.sandbox(session) != made[0] {
		t.Errorf("provided sandboxes = %v, session sandbox = %q", made, i.sandbox(session))
	}
	if sandboxes := i.service.Made(); len(sandboxes) != 1 || sandboxes[made[0]].Session != session.ID {
		t.Errorf("sandboxes = %v", sandboxes)
	}
}

func TestWhatARunnerTellsIsNotTakenAtItsWord(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	// An event that only the Supervisor may send, and an unknown one.
	given.Tell(events.TurnCompleted, map[string]string{"stop_reason": "end_turn"})
	given.Tell("something.new", map[string]string{})
	given.Tell("message.delta", map[string]string{"text": "hi"})
	i.eventually("the events are recorded", func() bool { return len(i.told(turn.ID)) == 2 })
	if state := i.turn(turn.ID).State; state != store.TurnRunning {
		t.Errorf("turn state = %s, want running", state)
	}
	// A failure reason that a runner may not report, with what the harness
	// gave with its error.
	given.Tell("failed", map[string]any{"reason": "timed_out", "message": "no", "data": map[string]string{"why": "quota"}})
	ended := i.ended(turn.ID)
	if !failed(ended, store.FailureRunner) || ended.Failure.Message != "no" || !strings.Contains(string(ended.Failure.Data), "quota") {
		t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
	}
	if told := i.toldAll(turn.ID); !slices.Equal(told, []string{events.TurnStarted, "message.delta", events.TurnFailed}) {
		t.Errorf("events = %v", told)
	}
}

func TestASessionThatSleepsIsWokenForItsNextTurn(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, stop := i.supervisor()
	session := i.session(store.Agent{})
	first := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("finished", finished)
	i.ended(first.ID)
	if _, err := i.service.Suspend(ctx, given.Sandbox, false); err != nil {
		t.Fatal(err)
	}

	// Another Supervisor wakes the sandbox for the session's next turn.
	stop()
	driver, _ = i.supervisor()
	woken := i.service.Woken(given.Sandbox)
	next := i.send(driver, session, "and then")
	again := i.service.Turn(t)
	if again.ID != next.ID.String() || again.Sandbox != given.Sandbox || i.service.Woken(given.Sandbox) != woken+1 {
		t.Errorf("next turn = %+v, sandbox woken %d times", again, i.service.Woken(given.Sandbox))
	}
	again.Tell("started", started)
	again.Tell("finished", finished)
	if ended := i.ended(next.ID); ended.State != store.TurnCompleted {
		t.Errorf("ended turn = %+v", ended)
	}
}

func TestASandboxThatIsNotWokenInTimeStaysWithItsSession(t *testing.T) {
	t.Parallel()
	t.Run("woken for dispatch", func(t *testing.T) { checkNotWokenInTime(t, true) })
	t.Run("woken by its follower", func(t *testing.T) { checkNotWokenInTime(t, false) })
}

func checkNotWokenInTime(t *testing.T, recorded bool) {
	t.Parallel()
	i := install(t, func(config *Config) { config.MaxStartup = 3 * time.Second })
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	first := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("finished", finished)
	i.ended(first.ID)

	// The sandbox wakes slowly, as on a worker that is slow to restore it.
	// The turn never reaches it, so it is kept.
	if recorded {
		if err := driver.suspend(ctx, session.ID, given.Sandbox, i.service.UID(given.Sandbox)); err != nil {
			t.Fatal(err)
		}
	} else if _, err := i.service.Suspend(ctx, given.Sandbox, false); err != nil {
		t.Fatal(err)
	}
	i.service.Slow(true)
	late := i.send(driver, session, "and then")
	if ended := i.ended(late.ID); !failed(ended, store.FailureStartup) || ended.Failure.Message != errNotAwake.Error() {
		t.Errorf("ended as %s, failure = %+v", ended.State, ended.Failure)
	}
	if i.sandbox(session) != given.Sandbox || len(i.service.Made()) != 1 {
		t.Errorf("sandboxes = %v, session sandbox = %q", i.service.Made(), i.sandbox(session))
	}

	i.service.Slow(false)
	next := i.send(driver, session, "again")
	if again := i.service.Turn(t); again.ID != next.ID.String() || again.Sandbox != given.Sandbox {
		t.Errorf("next turn = %+v", again)
	}
}

func TestASessionThatIsNotAtWorkIsPutToSleep(t *testing.T) {
	t.Parallel()
	i := install(t, func(config *Config) { config.Idle = 300 * time.Millisecond })
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	first := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	// A session with a running turn is not idle, however long the turn runs.
	given.Tell("started", started)
	time.Sleep(i.config.Idle)
	other := New(i.config, i.service, i.store, i.events, metrics.New(nil))
	other.look(ctx)
	if state := i.service.State(given.Sandbox); state != sandbox.Running {
		t.Fatalf("sandbox state during the turn = %s, want Running", state)
	}
	given.Tell("finished", finished)
	ended := i.ended(first.ID)
	// The time that the turn ran does not count.
	other.look(ctx)
	i.eventually("the idle sandbox is put to sleep", func() bool {
		return i.service.State(given.Sandbox) == sandbox.Asleep
	})
	if idle := time.Since(*ended.EndedAt); idle < i.config.Idle {
		t.Errorf("sandbox put to sleep after only %s", idle)
	}
	i.eventually("the session records that its sandbox is asleep", func() bool {
		return i.sessionOf(session.ID).SandboxState == store.SandboxAsleep
	})

	woken := i.service.Woken(given.Sandbox)
	next := i.send(driver, session, "and then")
	again := i.service.Turn(t)
	if again.ID != next.ID.String() || again.Sandbox != given.Sandbox || i.service.Woken(given.Sandbox) != woken+1 {
		t.Errorf("next turn = %+v, sandbox woken %d times", again, i.service.Woken(given.Sandbox))
	}
	if state := i.sessionOf(session.ID).SandboxState; state != store.SandboxAwake {
		t.Errorf("recorded state of the woken sandbox = %q, want awake", state)
	}
}

type sandboxListing struct {
	*sandboxtest.Service
	listed []sandbox.Sandbox
	err    error
}

func (e sandboxListing) WalkSandboxes(_ context.Context, _ []string, visit func(sandbox.Sandbox)) error {
	for _, made := range e.listed {
		visit(made)
	}
	return e.err
}

// A session records whether its sandbox is awake or asleep: what a Supervisor
// does to the sandbox, and what it finds that something else has done.
func TestASessionRecordsWhetherItsSandboxIsAsleep(t *testing.T) {
	t.Parallel()
	i := install(t, func(config *Config) { config.CancelGrace = 3 * time.Second })
	driver := New(i.config, i.service, i.store, i.events, metrics.New(nil))
	session := i.idle()
	name := sandboxOf(session.ID)
	if _, err := i.service.Create(ctx, sandbox.Request{Session: session.ID, Atespace: atespace}); err != nil {
		t.Fatal(err)
	}
	if _, err := i.store.SetSandbox(ctx, session.ID, name, i.service.UID(name), store.MadeOf{}); err != nil {
		t.Fatal(err)
	}
	recorded := func(after, state string) {
		t.Helper()
		if kept := i.sessionOf(session.ID).SandboxState; kept != state {
			t.Errorf("after %s: recorded sandbox state = %q, want %q", after, kept, state)
		}
	}
	sleep := func() {
		t.Helper()
		if _, err := i.service.Suspend(ctx, name, false); err != nil {
			t.Fatal(err)
		}
	}

	// A sandbox is made asleep.
	driver.look(ctx)
	recorded("the sandbox was made", store.SandboxAsleep)
	// Something else wakes the sandbox and puts it to sleep.
	if _, err := i.service.Resume(ctx, name); err != nil {
		t.Fatal(err)
	}
	driver.look(ctx)
	recorded("something else woke the sandbox", store.SandboxAwake)
	sleep()
	driver.look(ctx)
	recorded("something else put the sandbox to sleep", store.SandboxAsleep)
	if _, err := i.service.Resume(ctx, name); err != nil {
		t.Fatal(err)
	}
	driver.look(ctx)
	recorded("something else woke the sandbox", store.SandboxAwake)

	// Another Supervisor puts the sandbox to sleep after this one has listed
	// the sandboxes. What the session records since then is kept.
	listed, err := i.service.Sandbox(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	sleep()
	seen, err := i.service.Sandbox(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if err := i.store.SetSandboxState(ctx, session.ID, seen.UID, seen.Version, store.SandboxAsleep, ""); err != nil {
		t.Fatal(err)
	}
	New(i.config, sandboxListing{Service: i.service, listed: []sandbox.Sandbox{listed}}, i.store, i.events, metrics.New(nil)).look(ctx)
	recorded("a look at sandboxes that were listed earlier", store.SandboxAsleep)

	// A turn wakes the sandbox, which sleeps again once the turn is given up before it
	// started.
	turn := i.send(driver, session, "hello")
	if _, err := i.store.DispatchTurn(ctx, turn.ID); err != nil {
		t.Fatal(err)
	}
	r := i.claim(driver, turn.ID)
	if runner, err := driver.attempt(ctx, r); runner == nil || err != nil {
		t.Fatalf("attempt on a sleeping sandbox = %v, %v, want it woken and given the turn", runner, err)
	}
	recorded("a turn woke the sandbox", store.SandboxAwake)
	driver.giveUp(ctx, r, store.Failure{Reason: store.FailureRunner})
	driver.inflight.Wait()
	recorded("the turn was given up", store.SandboxAsleep)
	if state := i.service.State(name); state != sandbox.Asleep {
		t.Errorf("sandbox state after the turn was given up = %s, want Asleep", state)
	}

	// A turn whose sandbox crashed is given up, which reverts the sandbox.
	if _, err := i.service.Resume(ctx, name); err != nil {
		t.Fatal(err)
	}
	driver.look(ctx)
	turn = i.send(driver, session, "and then")
	if _, err := i.store.DispatchTurn(ctx, turn.ID); err != nil {
		t.Fatal(err)
	}
	r = i.claim(driver, turn.ID)
	i.grant(driver, r)
	i.service.Crash(name, "out of memory")
	if runner, err := driver.attempt(ctx, r); runner != nil || err != nil || r.givenUp == nil {
		t.Fatalf("attempt on a crashed sandbox = %v, %v, failure %v; want the turn given up", runner, err, r.givenUp)
	}
	driver.giveUp(ctx, r, *r.givenUp)
	recorded("a turn was given up after its sandbox crashed", store.SandboxAsleep)
	if state := i.service.State(name); state != sandbox.Asleep {
		t.Errorf("state of the crashed sandbox after its turn was given up = %s, want Asleep", state)
	}

	// The sandbox of an idle session is put to sleep.
	if _, err := i.service.Resume(ctx, name); err != nil {
		t.Fatal(err)
	}
	driver.look(ctx)
	recorded("something else woke the sandbox again", store.SandboxAwake)
	storetest.Age(i.t, i.database, time.Hour, turn.ID)
	i.config.Idle = time.Minute
	New(i.config, i.service, i.store, i.events, metrics.New(nil)).look(ctx)
	recorded("the idle sandbox was put to sleep", store.SandboxAsleep)
	if state := i.service.State(name); state != sandbox.Asleep {
		t.Errorf("state of the idle sandbox = %s, want Asleep", state)
	}
}

// A session whose sandbox is gone records that it is lost, unless the session
// has a turn that has not ended.
func TestASessionRecordsThatItsSandboxIsLost(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver := New(i.config, i.service, i.store, i.events, metrics.New(nil))
	session := i.idle()
	name := sandboxOf(session.ID)
	create := func() {
		t.Helper()
		if _, err := i.service.Create(ctx, sandbox.Request{Session: session.ID, Atespace: atespace}); err != nil {
			t.Fatal(err)
		}
	}
	recorded := func(after, state string) {
		t.Helper()
		if kept := i.sessionOf(session.ID); kept.Sandbox != name || kept.SandboxState != state {
			t.Errorf("after %s: session sandbox = %q, recorded as %q, want %q recorded as %q", after, kept.Sandbox, kept.SandboxState, name, state)
		}
	}
	create()
	if _, err := i.store.SetSandbox(ctx, session.ID, name, i.service.UID(name), store.MadeOf{}); err != nil {
		t.Fatal(err)
	}

	// The sandbox was created after this Supervisor listed the sandboxes.
	New(i.config, sandboxListing{Service: i.service}, i.store, i.events, metrics.New(nil)).look(ctx)
	recorded("a look at sandboxes that were listed before the session's was created", store.SandboxAsleep)

	// A queued turn has not ended.
	turn := i.send(driver, session, "hello")
	i.service.Lose(name)
	driver.look(ctx)
	recorded("the sandbox was deleted while a turn had not ended", store.SandboxAsleep)
	i.cancel(turn.ID, false)
	driver.look(ctx)
	recorded("the sandbox was deleted", store.SandboxLost)
	// A sandbox that is recorded as it is found is not read again.
	settled := New(i.config, unread{i.service, t}, i.store, i.events, metrics.New(nil))
	settled.look(ctx)

	// A newly created actor must be attached under its own UID.
	previous := i.sessionOf(session.ID)
	if _, err := i.store.ClearSandbox(ctx, session.ID, name, previous.SandboxUID); err != nil {
		t.Fatal(err)
	}
	create()
	if _, err := i.store.SetSandbox(ctx, session.ID, name, i.service.UID(name), store.MadeOf{}); err != nil {
		t.Fatal(err)
	}
	driver.look(ctx)
	recorded("the sandbox was created again", store.SandboxAsleep)
	settled.look(ctx)

	// A turn is given up for another reason when its sandbox is gone.
	turn = i.send(driver, session, "and then")
	if _, err := i.store.DispatchTurn(ctx, turn.ID); err != nil {
		t.Fatal(err)
	}
	r := i.claim(driver, turn.ID)
	i.grant(driver, r)
	i.service.Lose(name)
	driver.giveUp(ctx, r, store.Failure{Reason: store.FailureTimedOut})
	recorded("a turn was given up without its sandbox", store.SandboxLost)
	if ended := i.turn(turn.ID); !failed(ended, store.FailureTimedOut) {
		t.Errorf("turn given up without its sandbox = %+v, failure = %+v", ended, ended.Failure)
	}

	create()
	driver.look(ctx)
	i.service.Terminate(name)
	driver.look(ctx)
	recorded("the sandbox began to be deleted", store.SandboxLost)
}

// unread is a sandbox service that fails the test if a single sandbox is
// read.
type unread struct {
	*sandboxtest.Service
	t *testing.T
}

func (u unread) Sandbox(_ context.Context, name string) (sandbox.Sandbox, error) {
	u.t.Errorf("sandbox %s was read", name)
	return sandbox.Sandbox{}, errors.New("not to be read")
}

// stuck is a sandbox service that cannot delete sandboxes.
type stuck struct {
	*sandboxtest.Service
}

func (stuck) Delete(context.Context, string, string) error {
	return errors.New("the cluster does not answer")
}

func TestTheSandboxOfASessionThatHasEndedIsDeleted(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver := New(i.config, i.service, i.store, i.events, metrics.New(nil))
	// housed returns a new session with a sandbox.
	housed := func() (*store.Session, string) {
		t.Helper()
		session := i.idle()
		if _, err := i.service.Create(ctx, sandbox.Request{Session: session.ID, Atespace: atespace}); err != nil {
			t.Fatal(err)
		}
		if _, err := i.store.SetSandbox(ctx, session.ID, sandboxOf(session.ID), i.service.UID(sandboxOf(session.ID)), store.MadeOf{}); err != nil {
			t.Fatal(err)
		}
		return session, sandboxOf(session.ID)
	}
	there := func(name string) bool {
		_, there := i.service.Made()[name]
		return there
	}

	// The sandbox cannot be deleted when the session is ended, nor later.
	session, name := housed()
	failing := New(i.config, stuck{i.service}, i.store, i.events, metrics.New(nil))
	if ended, err := failing.EndSession(ctx, session.ID); err != nil || ended.EndedAt == nil {
		t.Fatalf("EndSession = %+v, %v, want the ended session", ended, err)
	}
	failing.look(ctx)
	if kept := i.sessionOf(session.ID); kept.EndedAt == nil || kept.Sandbox != name || !there(name) {
		t.Fatalf("ended session = %+v, its sandbox is there: %t; want it to keep the sandbox that was not deleted", kept, there(name))
	}
	driver.look(ctx)
	if kept := i.sandbox(session); kept != "" || there(name) {
		t.Errorf("after a look, the ended session has sandbox %q, and the sandbox is there: %t; want neither", kept, there(name))
	}

	// The sandbox was deleted, and the session still records it.
	session, name = housed()
	if _, err := i.store.EndSession(ctx, session.ID, ""); err != nil {
		t.Fatal(err)
	}
	i.service.Lose(name)
	driver.look(ctx)
	if kept := i.sessionOf(session.ID); kept.Sandbox != "" || kept.SandboxState != "" {
		t.Errorf("ended session whose sandbox is gone has sandbox %q, recorded as %q; want none", kept.Sandbox, kept.SandboxState)
	}

	// The sandbox of a session that has not ended is kept.
	session, name = housed()
	driver.look(ctx)
	if kept := i.sandbox(session); kept != name || !there(name) {
		t.Errorf("session that has not ended has sandbox %q, and the sandbox is there: %t; want it kept", kept, there(name))
	}
}

// asks is the data of an approval.requested event.
var asks = map[string]any{"id": "1", "options": []map[string]string{{"id": "once", "kind": "allow_once", "name": "Once"}}}

func (i *installation) claim(d *Driver, id uuid.UUID) *run {
	i.t.Helper()
	f := &follower{turnID: id, id: uuid.New()}
	if held, err := d.events.Follow(ctx, id, f.id, d.lease()); err != nil || !held {
		i.t.Fatalf("lease = %t, %v", held, err)
	}
	turn, err := d.takeTurn(ctx, f)
	if err != nil {
		i.t.Fatal(err)
	}
	return &run{
		turn: turn, follower: f,
	}
}

// follow lets a test interleave runner events and reads of the same turn.
func (i *installation) follow(log events.Log) (*Driver, *run) {
	i.t.Helper()
	return i.followAs(log, store.Admin.ID)
}

func (i *installation) followAs(log events.Log, owner uuid.UUID) (*Driver, *run) {
	i.t.Helper()
	d := New(i.config, i.service, i.store, events.New(log, time.Hour), metrics.New(nil))
	session := i.session(store.Agent{})
	session.Owner = owner
	turn := i.send(d, session, "hello")
	storetest.Dispatch(i.t, i.store)
	r := i.claim(d, turn.ID)
	i.grant(d, r)
	return d, r
}

func (i *installation) answer(id uuid.UUID, request string, reply json.RawMessage) {
	i.t.Helper()
	message, _ := json.Marshal(map[string]string{"messageId": uuid.NewString()})
	answer := turnrecord.Answer{Reply: reply, Message: message, By: &v1.Principal{ID: i.turn(id).Sender.String()}}
	if reply == nil {
		answer.OptionID = "once"
	}
	if _, _, err := i.store.AnswerTurnRequest(ctx, id, request, answer); err != nil {
		i.t.Fatal(err)
	}
	if err := i.events.AnnounceAnswer(ctx, id); err != nil {
		i.t.Fatal(err)
	}
}

func TestATurnThatWaitsForAPersonGoesOnWhenItIsToldSomething(t *testing.T) {
	t.Parallel()
	// The request is answered, or the turn is cancelled.
	for _, answered := range []bool{true, false} {
		i := install(t)
		driver, _ := i.supervisor()
		turn := i.send(driver, i.session(store.Agent{}), "hello")
		given := i.service.Turn(t)
		given.Tell("started", started)
		given.Tell("approval.requested", asks)
		i.eventually("the request is recorded", func() bool { return len(i.told(turn.ID)) == 2 })

		if answered {
			i.answer(turn.ID, "1", nil)
			if request, option := given.Answered(t); request != "1" || option != "once" {
				t.Errorf("answered request %q with option %q", request, option)
			}
			given.Tell("approval.resolved", map[string]string{"id": "1", "outcome": "selected", "option_id": "once"})
			given.Tell("finished", finished)
		} else {
			i.cancel(turn.ID, true)
			given.Stopped(t)
			given.Tell("approval.resolved", map[string]string{"id": "1", "outcome": "cancelled"})
			given.Tell("finished", map[string]string{"stop_reason": "cancelled"})
		}
		ended := i.ended(turn.ID)
		if answered != (ended.State == store.TurnCompleted) || !answered != (ended.State == store.TurnCancelled) {
			t.Errorf("ended turn = %+v", ended)
		}
		want := []string{events.TurnStarted, "approval.requested", "approval.resolved", events.TurnCompleted}
		if !answered {
			want[3] = events.TurnCancelled
		}
		if told := i.toldAll(turn.ID); !slices.Equal(told, want) {
			t.Errorf("events = %v", told)
		}
	}
}

// A node out of reach holds up the rest of the maintenance only for a while.
func TestAStraySandboxThatCannotBeDeleted(t *testing.T) {
	t.Parallel()
	i := install(t)
	session := i.idle()
	if _, err := i.service.Create(ctx, sandbox.Request{Session: session.ID, Atespace: atespace}); err != nil {
		t.Fatal(err)
	}
	i.service.Age(sandboxOf(session.ID), time.Hour)
	stuck := &undeletable{Sandboxes: i.service, back: make(chan struct{})}
	stuck.away.Store(true)
	limited, done := context.WithTimeout(ctx, 2*storeTimeout)
	defer done()
	New(i.config, stuck, i.store, i.events, metrics.New(nil)).compare(limited, nil)
	if limited.Err() != nil {
		t.Error("waited until the node was back")
	}
}

func TestASandboxThatItsSessionDoesNotHaveIsDeleted(t *testing.T) {
	t.Parallel()
	i := install(t)
	// Before a Supervisor can give them sandboxes of their own.
	old, recent := i.idle(), i.idle()
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("finished", finished)
	i.ended(turn.ID)

	// stray creates a session's sandbox as a Supervisor that stops before
	// recording it would.
	stray := func(session uuid.UUID) string {
		if _, err := i.service.Create(ctx, sandbox.Request{Session: session, Atespace: atespace}); err != nil {
			t.Fatal(err)
		}
		return sandboxOf(session)
	}
	left, young := stray(old.ID), stray(recent.ID)
	// The sandbox of a session that the store does not know.
	foreign := stray(uuid.New())
	for _, name := range []string{given.Sandbox, left, foreign} {
		i.service.Age(name, time.Hour)
	}
	i.eventually("the orphaned sandbox is deleted", func() bool {
		_, there := i.service.Made()[left]
		return !there
	})
	made := i.service.Made()
	for what, name := range map[string]string{"the session's sandbox": given.Sandbox, "the young sandbox": young, "the unknown session's sandbox": foreign} {
		if _, there := made[name]; !there {
			t.Errorf("%s was deleted", what)
		}
	}

	// A session got its sandbox after a Supervisor read the sessions.
	New(i.config, i.service, i.store, i.events, metrics.New(nil)).compare(ctx, nil)
	if _, there := i.service.Made()[given.Sandbox]; !there {
		t.Error("the sandbox that its session got after the sessions were read was deleted")
	}
}

func TestATurnWhoseSandboxIsPutToSleepFails(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	i.eventually("the turn has started", func() bool { return i.turn(turn.ID).StartedAt != nil })

	// The snapshot does not keep the turn: the woken runner has lost it.
	if _, err := i.service.Suspend(ctx, given.Sandbox, false); err != nil {
		t.Fatal(err)
	}
	ended := i.ended(turn.ID)
	if !failed(ended, store.FailureRunner) || !strings.Contains(ended.Failure.Message, "no longer has the turn") {
		t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
	}
	// The session continues in the same sandbox.
	next := i.send(driver, session, "and then")
	if again := i.service.Turn(t); again.ID != next.ID.String() || again.Sandbox != given.Sandbox {
		t.Errorf("next turn = %+v", again)
	}
}

// ageSession moves the session and the given turns back together.
func (i *installation) ageSession(id uuid.UUID, by time.Duration, turns ...uuid.UUID) {
	i.t.Helper()
	if len(turns) != 0 {
		storetest.Age(i.t, i.database, by, turns...)
	}
	storetest.Exec(i.t, i.database, `update sessions
		set created_at = created_at - $2::interval, active_at = active_at - $2::interval where id = $1`, id, by)
}

// A message arrives and its turn ends between listing sessions and
// comparing them with their sandboxes.
func TestRetentionAfterANewMessage(t *testing.T) {
	t.Parallel()
	i, driver, session := runningSandbox(t)
	driver.config.Retention = 24 * time.Hour
	i.ageSession(session.ID, 25*time.Hour)
	listed, err := i.store.SessionsWithSandbox(ctx)
	if err != nil {
		t.Fatal(err)
	}
	next := i.send(driver, &session, "go on")
	if _, err := driver.Cancel(ctx, next.ID, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	driver.compare(ctx, listed)
	driver.look(ctx)
	if kept := i.sessionOf(session.ID); kept.EndedAt != nil || !kept.ActiveAt.Equal(next.CreatedAt) {
		t.Errorf("session that just received a message = %+v, want it still open", kept)
	}
	i.service.Lose(session.Sandbox)
	again := i.send(driver, &session, "try again")
	driver.dispatch(t.Context())
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("finished", finished)
	if ended := i.ended(again.ID); ended.State != store.TurnCompleted {
		t.Errorf("turn after a recent message = %+v, want completed", ended)
	}
}

func TestASessionThatIsNotUsedForLongerThanRetentionEnds(t *testing.T) {
	t.Parallel()
	i := install(t, func(config *Config) { config.Retention = time.Hour })
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	first := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("finished", finished)
	i.ended(first.ID)

	// If the sandbox is lost sooner, the session continues in a new one.
	i.service.Lose(given.Sandbox)
	second := i.send(driver, session, "are you there")
	again := i.service.Turn(t)
	if again.ID != second.ID.String() {
		t.Errorf("turn = %+v", again)
	}
	again.Tell("started", started)
	again.Tell("finished", finished)
	i.ended(second.ID)

	// Two hours later, the session ends, and its sandbox is deleted.
	i.ageSession(session.ID, 2*time.Hour, first.ID, second.ID)
	i.eventually("the session has ended, and its sandbox is gone", func() bool {
		return i.sessionOf(session.ID).EndedAt != nil && len(i.service.Made()) == 0
	})
	if reason := i.sessionOf(session.ID).EndReason; reason != store.EndExpired {
		t.Errorf("end reason of the session = %q, want expired", reason)
	}
	if _, err := driver.Accept(ctx, store.Submission{AgentID: session.AgentID, SessionID: session.ID, Message: sent("once more"), Sender: store.Admin}); !errors.Is(err, store.ErrSessionEnded) {
		t.Errorf("Accept on an ended session = %v, want ErrSessionEnded", err)
	}
	if len(i.service.Given()) != 2 {
		t.Errorf("given turns = %v, want two", i.service.Given())
	}
}

// A message that comes after Retention, to a session whose sandbox is gone,
// fails and ends the session if no look has ended it yet.
func TestAMessageAfterRetentionEndsASessionWhoseSandboxIsGone(t *testing.T) {
	t.Parallel()
	i := install(t, func(config *Config) {
		config.Retention = time.Hour
		// No look at the sandboxes ends the session first.
		config.Sweep = time.Hour
	})
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	first := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("finished", finished)
	i.ended(first.ID)

	i.ageSession(session.ID, 2*time.Hour, first.ID)
	i.service.Lose(given.Sandbox)
	second := i.send(driver, session, "are you there")
	const why = "the session's previous message is older than 1h0m0s and its sandbox is gone: the session has ended"
	if ended := i.ended(second.ID); !failed(ended, store.FailureSessionExpired) || ended.Failure.Message != why {
		t.Errorf("turn after Retention = %+v, failure = %+v", ended, ended.Failure)
	}
	// The driver ends the session once it has ended the turn.
	i.eventually("the session has ended", func() bool { return i.sessionOf(session.ID).EndedAt != nil })
	if kept := i.sessionOf(session.ID); kept.EndReason != store.EndExpired {
		t.Errorf("session = %+v, want it ended as expired", kept)
	}
}

// A session ends at the first look at the sandboxes after Retention, whether
// its sandbox is there or lost.
func TestASessionEndsAfterRetention(t *testing.T) {
	t.Parallel()
	i := install(t, func(config *Config) { config.Retention = time.Hour })
	// ran returns a session that has run a turn, with the turn and the name of
	// the sandbox.
	ran := func() (*store.Session, uuid.UUID, string) {
		t.Helper()
		driver, stop := i.supervisor()
		defer stop()
		session := i.session(store.Agent{})
		turn := i.send(driver, session, "hello")
		given := i.service.Turn(t)
		given.Tell("started", started)
		given.Tell("finished", finished)
		i.ended(turn.ID)
		return session, turn.ID, given.Sandbox
	}
	driver := New(i.config, i.service, i.store, i.events, metrics.New(nil))
	expired := func(session *store.Session) bool {
		kept := i.sessionOf(session.ID)
		return kept.EndedAt != nil && kept.EndReason == store.EndExpired && kept.Sandbox == ""
	}

	// The sandbox is there.
	session, turn, name := ran()
	driver.look(ctx)
	if expired(session) {
		t.Fatal("a session that was used lately expired")
	}
	i.ageSession(session.ID, 2*time.Hour, turn)
	driver.look(ctx)
	if _, there := i.service.Made()[name]; !expired(session) || there {
		t.Errorf("session not used for longer than Retention = %+v, its sandbox is there: %t; want it ended as expired, without a sandbox", i.sessionOf(session.ID), there)
	}

	// A sandbox that is gone sooner is lost. Its session ends once it has not
	// been used for Retention.
	session, turn, name = ran()
	i.service.Lose(name)
	driver.look(ctx)
	if kept := i.sessionOf(session.ID); kept.EndedAt != nil || kept.SandboxState != store.SandboxLost {
		t.Errorf("session whose sandbox is gone early = %+v, want it to go on with its sandbox recorded as lost", kept)
	}
	i.ageSession(session.ID, 2*time.Hour, turn)
	driver.look(ctx)
	if !expired(session) {
		t.Errorf("unused session whose sandbox is lost = %+v, want it ended as expired, without a sandbox", i.sessionOf(session.ID))
	}
}

// A sandbox that crashed while no turn ran is reverted to its last snapshot,
// and the session's next turn wakes it.
func TestACrashedSandboxIsRevertedAndItsSessionGoesOn(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	first := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("finished", finished)
	i.ended(first.ID)

	i.service.Crash(given.Sandbox, "out of memory")
	i.eventually("the crashed sandbox is reverted", func() bool { return i.service.State(given.Sandbox) == sandbox.Asleep })
	i.eventually("the session records that its sandbox is asleep", func() bool {
		return i.sessionOf(session.ID).SandboxState == store.SandboxAsleep
	})
	next := i.send(driver, session, "and then")
	if again := i.service.Turn(t); again.ID != next.ID.String() || again.Sandbox != given.Sandbox {
		t.Errorf("next turn = %+v", again)
	}
}

// What Substrate says of a sandbox that it ended at its memory limit.
const atMemoryLimit = "killed for exceeding its memory limit"

// A turn whose sandbox crashes fails, and the sandbox is reverted for the
// session's next turn.
func TestATurnWhoseSandboxCrashesFails(t *testing.T) {
	t.Parallel()
	t.Run("at its memory limit", func(t *testing.T) {
		turnOfACrashedSandbox(t, atMemoryLimit, store.FailureOutOfMemory, "ran out of its 2Gi of memory")
	})
	t.Run("otherwise", func(t *testing.T) {
		turnOfACrashedSandbox(t, "gVisor sandbox exited", store.FailureSandboxLost, "gVisor sandbox exited")
	})
}

func turnOfACrashedSandbox(t *testing.T, crash, reason, message string) {
	// No look at the sandboxes corrects the recorded state meanwhile.
	i := install(t, func(config *Config) {
		config.Sweep = time.Minute
		config.Builtins = map[string]store.Definition{"opencode": {Name: "opencode", Image: opencode.Image, Size: store.Size{CPU: 1000, Memory: 2 * gib}}}
	})
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	i.eventually("the turn has started", func() bool { return i.turn(turn.ID).StartedAt != nil })

	i.service.Crash(given.Sandbox, crash)
	ended := i.ended(turn.ID)
	if !failed(ended, reason) || !strings.Contains(ended.Failure.Message, message) {
		t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
	}
	if state, kept := i.service.State(given.Sandbox), i.sessionOf(session.ID).SandboxState; state != sandbox.Asleep || kept != store.SandboxAsleep {
		t.Errorf("the crashed sandbox is %s, recorded as %q; want it reverted and recorded asleep", state, kept)
	}
	next := i.send(driver, session, "and then")
	if again := i.service.Turn(t); again.ID != next.ID.String() || again.Sandbox != given.Sandbox {
		t.Errorf("next turn = %+v", again)
	}
}

// A sandbox whose worker goes away is put to sleep durably, so that its
// session goes on on another worker. That does not wait for the maintenance,
// which can take longer than the worker has.
func TestASandboxWhoseWorkerGoesAwayIsPutToSleep(t *testing.T) {
	t.Parallel()
	i := install(t)
	slow := &slowMaintenance{Service: i.service}
	driver := New(i.config, slow, i.store, i.events, metrics.New(nil))
	session := i.session(store.Agent{})
	name := sandboxOf(session.ID)
	if _, err := i.service.Create(ctx, sandbox.Request{Session: session.ID, Atespace: atespace}); err != nil {
		t.Fatal(err)
	}
	if _, err := i.service.Resume(ctx, name); err != nil {
		t.Fatal(err)
	}
	i.start(driver)
	i.eventually("maintenance has started", func() bool { return slow.calls.Load() > 0 })
	i.service.Drain(name)
	i.becomes(name, sandbox.Asleep)
	if n := i.service.Durable(name); n != 1 {
		t.Errorf("put to sleep durably %d times, want once", n)
	}
}

// MCP servers can share a host, and a path, with each other and with the
// provider. The gateway reads the requests to every server at a URL that the
// installation lets sandboxes reach, and those to a server with headers name
// their server for the Supervisor to put its headers into. A server at another
// host is left out, as is one that the space does not have. A server that the
// harness runs itself gets its command as it is.
func TestTheMcpServersOfATurn(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	storetest.Put(t, i.store, store.LockedSpace.PutProvider, store.Provider{
		Space: i.space, Name: "gateway", URL: "https://gateway.example.com/v1", APIKey: store.Credential{Plain: "sk-1"}, Headers: []store.Header{{Name: "x-team", Credential: store.Credential{Plain: "birds"}}},
	})
	header := func(name string) store.Header {
		return store.Header{Name: name, Credential: store.Credential{Plain: "a value"}}
	}
	servers := []string{"missing"}
	for _, server := range []store.McpServer{
		{Name: "token", Transport: store.TransportHTTP, URL: "https://gateway.example.com/mcp", Headers: []store.Header{header("authorization")}},
		{Name: "grafana-prod", Transport: store.TransportHTTP, URL: "https://tools.example.com/grafana", Headers: []store.Header{header("authorization"), header("x-base-url")}},
		{Name: "grafana-dev", Transport: store.TransportHTTP, URL: "https://tools.example.com/grafana", Headers: []store.Header{header("x-base-url")}},
		{Name: "open", Transport: store.TransportHTTP, URL: "https://open.example.com/mcp"},
		{Name: "files", Transport: store.TransportStdio, Command: "npx", Args: []string{"-y", "files"}, Env: map[string]string{"ROOT": "/home"}},
		{Name: "elsewhere", Transport: store.TransportHTTP, URL: "https://tools.example.com:8443/mcp"},
	} {
		server.Space = i.space
		storetest.Put(t, i.store, store.LockedSpace.PutMcpServer, server)
		servers = append(servers, server.Name)
	}
	agent := storetest.Put(t, i.store, store.LockedSpace.PutAgent, store.Agent{
		Space: i.space, Name: "agent", Sandbox: "opencode", Provider: "gateway", Model: "a-model", McpServers: servers,
	})
	i.send(driver, &store.Session{AgentID: agent.ID, Owner: store.Admin.ID}, "hello")
	given := i.service.Turn(t)
	var named []string
	for _, server := range given.McpServers {
		marked := slices.Contains(server.Headers, runnertest.McpHeader{Name: gateway.ServerHeader, Value: server.Name})
		for _, header := range server.Headers {
			if header.Name != gateway.ServerHeader && header.Value != gateway.Placeholder {
				t.Errorf("the header %s of %s has the value %q, want the placeholder", header.Name, server.Name, header.Value)
			}
		}
		named = append(named, fmt.Sprintf("%s %s %t", server.Name, server.Transport, marked))
	}
	want := []string{
		"files stdio false", "grafana-dev http true", "grafana-prod http true", "open http false", "token http true",
	}
	if !slices.Equal(named, want) {
		t.Errorf("MCP servers of the turn, and whether they name themselves = %v, want %v", named, want)
	}
	if local := given.McpServers[0]; local.Command != "npx" || !slices.Equal(local.Args, []string{"-y", "files"}) || local.Env["ROOT"] != "/home" || local.URL != "" {
		t.Errorf("the server that the harness runs = %+v", local)
	}
	if given.Environment["AVIARY_LLM_API_KEY"] != gateway.Placeholder || given.Environment["AVIARY_LLM_HEADERS"] != `{"x-team":"`+gateway.Placeholder+`"}` ||
		given.Environment["AVIARY_LLM_BASE_URL"] != "https://gateway.example.com/v1" || given.Environment["AVIARY_LLM_MODEL"] != "a-model" {
		t.Errorf("environment of the harness = %v", given.Environment)
	}
	egress := i.service.Made()[given.Sandbox].Egress
	at, tools := sandbox.Host{TLS: true, Name: "gateway.example.com", Port: 443}, sandbox.Host{TLS: true, Name: "tools.example.com", Port: 443}
	if len(egress.Secrets) != 2 || egress.Secrets[0].Header != "authorization" || egress.Secrets[0].Prefix != "Bearer " ||
		egress.Secrets[0].URI != gateway.ModelKey(at) || egress.Secrets[1].URI != gateway.ModelHeader(at, "x-team") {
		t.Errorf("what the gateway puts into the sandbox's requests = %+v, want the provider's key and header", egress.Secrets)
	}
	open := sandbox.Host{TLS: true, Name: "open.example.com", Port: 443}
	if !slices.Equal(egress.Read, []sandbox.Host{tools, tools, open, at}) || !slices.Equal(egress.Hosts, i.config.Hosts) {
		t.Errorf("egress of the sandbox = %+v, want the installation's hosts, and the allowed servers read", egress)
	}
}

// A session turns servers of its space on and off for its next turns.
func TestTheMcpServersOfASession(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	for _, name := range []string{"files", "notes", "web"} {
		storetest.Put(t, i.store, store.LockedSpace.PutMcpServer, store.McpServer{Space: i.space, Name: name, Transport: store.TransportStdio, Command: "uvx"})
	}
	session := i.session(store.Agent{McpServers: []string{"web", "files"}})
	names := func(given *runnertest.Turn) []string {
		var names []string
		for _, server := range given.McpServers {
			names = append(names, server.Name)
		}
		return names
	}
	first := i.send(driver, session, "first")
	given := i.service.Turn(t)
	if got := names(given); !slices.Equal(got, []string{"files", "web"}) {
		t.Errorf("the servers of the agent's turn = %v, want files and web", got)
	}
	given.Tell("started", started)
	given.Tell("finished", finished)
	i.ended(first.ID)
	for server, enabled := range map[string]bool{"notes": true, "web": false} {
		if err := i.store.SetSessionMcpServer(ctx, session.ID, server, enabled); err != nil {
			t.Fatal(err)
		}
	}
	second := i.send(driver, session, "second")
	if got := names(i.service.TurnWith(t, second.ID.String())); !slices.Equal(got, []string{"files", "notes"}) {
		t.Errorf("the servers of the session's next turn = %v, want files and notes", got)
	}
}

// A sandbox may reach every MCP server of its agent's space at a URL, so its
// egress stays as its session turns servers on and off. A server that is
// registered in the space joins the egress with the session's next turn.
func TestTheEgressOfASandboxHasTheServersOfItsSpace(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	storetest.Put(t, i.store, store.LockedSpace.PutMcpServer, store.McpServer{Space: i.space, Name: "web", Transport: store.TransportHTTP, URL: "https://web.example.com/mcp"})
	session := i.session(store.Agent{})
	// run runs a turn of the session, and returns the servers that its
	// harness is given and the egress of its sandbox.
	run := func(text string) ([]string, sandbox.Egress) {
		t.Helper()
		turn := i.send(driver, session, text)
		given := i.service.TurnWith(t, turn.ID.String())
		given.Tell("started", started)
		given.Tell("finished", finished)
		i.ended(turn.ID)
		var names []string
		for _, server := range given.McpServers {
			names = append(names, server.Name)
		}
		return names, i.service.Made()[given.Sandbox].Egress
	}
	webHost := sandbox.Host{TLS: true, Name: "web.example.com", Port: 443}
	names, first := run("first")
	if len(names) != 0 || !slices.Equal(first.Read, []sandbox.Host{webHost}) {
		t.Errorf("the first turn has the servers %v and the egress %+v, want none, and web read", names, first)
	}
	for _, on := range []bool{true, false} {
		if err := i.store.SetSessionMcpServer(ctx, session.ID, "web", on); err != nil {
			t.Fatal(err)
		}
		names, egress := run(fmt.Sprintf("web on: %t", on))
		if slices.Equal(names, []string{"web"}) != on || !reflect.DeepEqual(egress, first) {
			t.Errorf("with web on: %t, the turn has the servers %v and the egress %+v, want that of the first turn", on, names, egress)
		}
	}
	storetest.Put(t, i.store, store.LockedSpace.PutMcpServer, store.McpServer{Space: i.space, Name: "docs", Transport: store.TransportHTTP, URL: "https://docs.example.com/mcp"})
	if _, egress := run("after docs"); !slices.Equal(egress.Read, []sandbox.Host{{TLS: true, Name: "docs.example.com", Port: 443}, webHost}) {
		t.Errorf("the egress after docs was registered = %+v, want docs and web read", egress)
	}
}

func TestTheMessageOfATurnIsKeptInTheStore(t *testing.T) {
	t.Parallel()
	i := install(t)
	// No worker has room, so the second turn waits in the queue.
	i.service.Room(1)
	driver, _ := i.supervisor()
	busy := i.send(driver, i.session(store.Agent{}), "first")
	i.service.Turn(t).Tell("started", started)
	waiting := i.send(driver, i.session(store.Agent{}), "hello,\nagent")
	i.cancel(busy.ID, true)
	i.service.TurnWith(t, busy.ID.String()).Tell("finished", map[string]string{"stop_reason": "cancelled"})
	i.ended(busy.ID)
	if given := i.service.TurnWith(t, waiting.ID.String()); given.Text != "hello,\nagent" {
		t.Errorf("the runner was given %q", given.Text)
	}
}

// A turn whose message the store does not have fails before its runner has
// it, so that its sender sends the message again.
func TestATurnWithoutItsMessageFails(t *testing.T) {
	t.Parallel()
	i := install(t)
	// No worker has room, so the turn waits in the queue.
	i.service.Room(1)
	driver, _ := i.supervisor()
	busy := i.send(driver, i.session(store.Agent{}), "first")
	i.service.Turn(t).Tell("started", started)
	waiting := i.send(driver, i.session(store.Agent{}), "second")
	storetest.Exec(t, i.database, "delete from turn_messages where turn_id = $1", waiting.ID)
	i.cancel(busy.ID, true)
	i.service.TurnWith(t, busy.ID.String()).Tell("finished", map[string]string{"stop_reason": "cancelled"})
	i.ended(busy.ID)

	if ended := i.ended(waiting.ID); !failed(ended, store.FailureMessageLost) {
		t.Errorf("the turn without its message = %+v, failure = %+v", ended, ended.Failure)
	}
	if given := i.service.Given(); len(given) != 1 {
		t.Errorf("the runners were given %v, want only the first turn", given)
	}
}

// A turn whose agent names a model provider that its space does not have fails at
// once and says so. The session goes on once the space has it.
func TestATurnWithoutItsModelProviderFails(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	storetest.Drop(t, i.store, store.LockedSpace.DeleteProvider, i.space, "models")
	if ended := i.ended(i.send(driver, session, "first").ID); !failed(ended, store.FailureNoProvider) || !strings.Contains(ended.Failure.Message, "models") {
		t.Errorf("the turn without a provider = %+v, failure = %+v", ended, ended.Failure)
	}
	if given := i.service.Given(); len(given) != 0 {
		t.Errorf("the runners were given %v, want no turn", given)
	}
	storetest.Put(t, i.store, store.LockedSpace.PutProvider, store.Provider{Space: i.space, Name: "models", URL: "https://models.example.com/v1"})
	next := i.send(driver, session, "second")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("finished", finished)
	if ended := i.ended(next.ID); ended.State != store.TurnCompleted {
		t.Errorf("the next turn = %+v, failure = %+v", ended, ended.Failure)
	}
}

// The harness is given a content block for each part of a message, in order:
// texts as they are, a file's bytes as a picture, a sound or a resource by
// its media type, a file's URL elsewhere as a link, and data as its JSON.
func TestThePromptOfAMessage(t *testing.T) {
	t.Parallel()
	message := json.RawMessage(`{"messageId": "m-1", "role": "ROLE_USER", "parts": [
		{"text": "look at these"},
		{"text": ""},
		{"raw": "iVBORw0KGgo=", "filename": "a.png", "mediaType": "image/png"},
		{"raw": "SUQz", "mediaType": "audio/mpeg"},
		{"raw": "JVBERi0=", "filename": "the report.pdf", "mediaType": "application/pdf"},
		{"raw": "AAE="},
		{"url": "https://files.example.com/notes/b.txt", "mediaType": "text/plain"},
		{"data": {"answer": 42}}
	]}`)
	i := install(t)
	driver := New(i.config, i.service, i.store, i.events, metrics.New(nil))
	pieces, kept, err := driver.plan(ctx, message)
	want := []string{
		`{"text":"look at these","type":"text"}`,
		`{"data":"iVBORw0KGgo=","mimeType":"image/png","type":"image"}`,
		`{"data":"SUQz","mimeType":"audio/mpeg","type":"audio"}`,
		`{"resource":{"blob":"JVBERi0=","mimeType":"application/pdf","uri":"file:///the%20report.pdf"},"type":"resource"}`,
		`{"resource":{"blob":"AAE=","uri":"file:///part-6"},"type":"resource"}`,
		`{"mimeType":"text/plain","name":"b.txt","type":"resource_link","uri":"https://files.example.com/notes/b.txt"}`,
		`{"text":"{\"answer\": 42}","type":"text"}`,
	}
	var got []string
	for _, each := range pieces {
		got = append(got, string(each.block))
	}
	if err != nil || !kept || !slices.Equal(got, want) {
		t.Errorf("plan = %t, %v\n%s\nwant\n%s", kept, err, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, missing := range []json.RawMessage{nil, json.RawMessage("not JSON")} {
		if _, kept, err := driver.plan(ctx, missing); kept || err != nil {
			t.Errorf("plan(%q) is kept: %v", missing, err)
		}
	}
}

// items returns the items of the turn's record in the store, as JSON with
// the fields of each item in order.
func (i *installation) items(id uuid.UUID) string {
	i.t.Helper()
	items, err := i.store.TurnItems(ctx, id)
	if err != nil {
		i.t.Fatal(err)
	}
	decoded := make([]any, len(items))
	for n, item := range items {
		if err := json.Unmarshal(item, &decoded[n]); err != nil {
			i.t.Fatal(err)
		}
	}
	encoded, err := json.Marshal(decoded)
	if err != nil {
		i.t.Fatal(err)
	}
	return string(encoded)
}

// When a turn ends, its record is written to the store: what the agent said
// and did in it.
func TestTheRecordOfATurnIsWritten(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	turn := i.send(driver, i.session(store.Agent{}), "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("thought.delta", map[string]string{"text": "Greet back."})
	given.Tell("tool.call", map[string]string{"id": "t1", "title": "ls", "kind": "execute", "status": "pending", "started_at": "2026-12-01T09:00:04.1Z"})
	given.Tell("subagent.started", map[string]string{"id": "worker"})
	given.Tell("tool.update", map[string]string{"id": "t1", "status": "completed", "ended_at": "2026-12-01T09:00:06.3Z"})
	given.Tell("message.delta", map[string]string{"text": "Hi!"})
	given.Tell("finished", finished)

	if recorded := i.ended(turn.ID); recorded.RecordIncomplete {
		t.Error("the record of a turn whose events the log kept is incomplete")
	}
	want := `[{"text":"Greet back.","type":"thought"},` +
		`{"ended_at":"2026-12-01T09:00:06.3Z","id":"t1","kind":"execute","started_at":"2026-12-01T09:00:04.1Z","status":"completed","title":"ls","type":"tool_call"},` +
		`{"id":"worker","type":"subagent"},` +
		`{"text":"Hi!","type":"message"}]`
	if items := i.items(turn.ID); items != want {
		t.Errorf("the items of the record = %s, want %s", items, want)
	}
}

// When a turn starts, its runner tells the turn that it ran before, which is
// as far as the harness remembers the session. The turns after it that the
// harness had are marked forgotten, as after the sandbox went back to an
// earlier snapshot, and a turn that was left while it waited for an answer
// is forgotten after the approval request. A runner that tells no turn, as
// in a new sandbox, remembers none.
func TestTheTurnsThatTheAgentForgotAreMarked(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	var turns []store.Turn
	// run runs the session's next turn, whose runner tells before.
	run := func(before map[string]any) {
		t.Helper()
		turn := i.send(driver, session, "hello")
		given := i.service.TurnWith(t, turn.ID.String())
		given.Tell("started", map[string]any{"harness_session_id": "s-1", "before": before})
		given.Tell("finished", finished)
		i.ended(turn.ID)
		turns = append(turns, turn)
	}
	// forgotten returns how much the agent forgot of each turn so far.
	forgotten := func() []string {
		t.Helper()
		var forgotten []string
		for _, turn := range turns {
			read := i.turn(turn.ID)
			switch {
			case read.ForgottenAt == nil:
				forgotten = append(forgotten, "")
			case read.ForgottenAfter != nil:
				forgotten = append(forgotten, "after "+*read.ForgottenAfter)
			default:
				forgotten = append(forgotten, "all")
			}
		}
		return forgotten
	}
	has := func(turns ...[2]int) map[string]any { return map[string]any{"turns": turns} }

	run(nil)
	run(has([2]int{1, 1}))
	if got := forgotten(); !slices.Equal(got, []string{"", ""}) {
		t.Errorf("forgotten while the harness remembers = %q", got)
	}
	// The sandbox went back to a snapshot taken after the first turn.
	run(has([2]int{1, 1}))
	if got := forgotten(); !slices.Equal(got, []string{"", "all", ""}) {
		t.Errorf("forgotten after the sandbox went back = %q", got)
	}
	// The sandbox went back to a snapshot taken while the third turn waited.
	run(map[string]any{"turns": [][2]int{{1, 1}, {3, 3}}, "left": true, "waiting": "1"})
	if got := forgotten(); !slices.Equal(got, []string{"", "all", "after 1", ""}) {
		t.Errorf("forgotten after a turn was left while it waited = %q", got)
	}
	// A new sandbox.
	run(nil)
	if got := forgotten(); !slices.Equal(got, []string{"all", "all", "all", "all", ""}) {
		t.Errorf("forgotten in a new sandbox = %q", got)
	}
}

// A turn that is stopped before its harness would get the message ends without having
// started. The next goes on as if the message had not been sent.
func TestATurnStoppedBeforeItStarts(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.TurnWith(t, turn.ID.String())
	if _, err := driver.Cancel(ctx, turn.ID, session.Owner); err != nil {
		t.Fatal(err)
	}
	given.Stopped(t)
	given.Tell("finished", map[string]any{"stop_reason": "cancelled"})
	i.ended(turn.ID)
	if read := i.turn(turn.ID); read.State != store.TurnCancelled || read.StartedAt != nil {
		t.Errorf("the stopped turn = %+v", read)
	}
	next := i.send(driver, session, "hello again")
	given = i.service.TurnWith(t, next.ID.String())
	given.Tell("started", started)
	given.Tell("finished", finished)
	i.ended(next.ID)
	if read := i.turn(turn.ID); read.ForgottenAt != nil {
		t.Errorf("the agent forgot a message that it never got")
	}
}

// The harness forgets the turns whose place a message takes before it gets that, and again
// if its sandbox came back from a snapshot of before.
func TestTheRunnerIsToldTheReplacedTurns(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	var turns []store.Turn
	// run runs a message in place of the turn and those after it, or after them all, and
	// returns what its runner is told. The harness has the turns up to had by then.
	var name string
	run := func(replaces uuid.UUID, had int, end map[string]any) [][2]int {
		t.Helper()
		in := store.Submission{SessionID: session.ID, Message: sent("hello"), Sender: store.Principal{ID: session.Owner}, AgentID: session.AgentID, Replaces: replaces}
		if replaces != uuid.Nil {
			in.Latest = turns[len(turns)-1].ID
		}
		turn, err := driver.Accept(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		session.ID, turns = turn.SessionID, append(turns, turn)
		given := i.service.TurnWith(t, turn.ID.String())
		name = given.Sandbox
		if end["reason"] != "rewind_failed" {
			given.Tell("started", map[string]any{"harness_session_id": "s-1", "before": map[string]any{"turns": [][2]int{{1, had}}}})
		}
		if end["reason"] == nil {
			given.Tell("finished", end)
		} else {
			given.Tell("failed", end)
		}
		i.ended(turn.ID)
		return given.Replaced
	}
	ends := map[string]any{"stop_reason": "end_turn"}
	run(uuid.Nil, 0, ends)
	run(uuid.Nil, 1, ends)
	for had, end := range []map[string]any{{"stop_reason": "end_turn"}, {"reason": "harness_error", "message": "no"}} {
		end["fixed"], end["usage"] = [][2]int{{3, had + 3}}, store.Usage{TotalTokens: 7}
		if replaced := run(uuid.Nil, had+2, end); replaced != nil {
			t.Errorf("a message in place of none replaces %v", replaced)
		}
		last := turns[len(turns)-1].ID
		in := store.Submission{SessionID: session.ID, Message: sent("no"), Sender: store.Principal{ID: session.Owner}, Replaces: last, Latest: last}
		if _, err := driver.Accept(ctx, in); !errors.Is(err, store.ErrNotReplaceable) {
			t.Errorf("a message in place of one before which the harness cannot go back: %v", err)
		}
		if usage := i.turn(last).Usage; usage == nil || usage.TotalTokens != 7 {
			t.Errorf("the turn took %+v, %v", usage, end)
		}
	}
	refused := map[string]any{"reason": "rewind_failed", "message": "The harness could not go back in the conversation: no"}
	if replaced := run(turns[1].ID, 4, refused); !slices.Equal(replaced, [][2]int{{2, 4}}) {
		t.Errorf("a message in place of the second replaces %v", replaced)
	}
	if failure := i.turn(turns[4].ID).Failure; failure == nil || failure.Reason != store.FailureRewind || failure.Message != refused["message"] {
		t.Errorf("failure = %+v", failure)
	}
	// It did not start, so it took no place.
	if replaced := run(turns[1].ID, 1, ends); !slices.Equal(replaced, [][2]int{{2, 5}}) {
		t.Errorf("a second message in place of the second replaces %v", replaced)
	}
	if replaced := run(uuid.Nil, 1, ends); !slices.Equal(replaced, [][2]int{{2, 5}}) {
		t.Errorf("the message after it is told that %v are replaced", replaced)
	}
	last := run(uuid.Nil, 1, map[string]any{"stop_reason": "end_turn", "fixed": [][2]int{{6, 8}}})
	in := store.Submission{SessionID: session.ID, Message: sent("no"), Sender: store.Principal{ID: session.Owner}, Replaces: turns[5].ID, Latest: turns[7].ID}
	if _, err := driver.Accept(ctx, in); !errors.Is(err, store.ErrNotReplaceable) {
		t.Errorf("a message in place of one of which the harness has only a summary: %v, after %v", err, last)
	}
	if woken := i.service.Woken(name); woken != 1 {
		t.Errorf("the sandbox woke %d times, although it could take every message", woken)
	}
}

// A turn that waits for a person's answer lets its sandbox sleep, and the
// time that it waits does not count toward the time that a turn may run. An
// answer wakes the sandbox, and the turn goes on.
func TestATurnThatWaitsForAPersonSleeps(t *testing.T) {
	t.Parallel()
	i := install(t, func(config *Config) {
		config.Idle = 100 * time.Millisecond
		config.MaxTurn = 3 * time.Second
	})
	// The snapshot keeps the turn.
	i.service.KeepProcesses()
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("approval.requested", asks)
	i.eventually("the turn waits", func() bool { return i.turn(turn.ID).WaitingSince != nil })
	i.eventually("the sandbox of the waiting turn sleeps", func() bool {
		return i.service.State(given.Sandbox) == sandbox.Asleep && i.sessionOf(session.ID).SandboxState == store.SandboxAsleep
	})

	// Longer than a turn may run.
	time.Sleep(3500 * time.Millisecond)
	if waiting := i.turn(turn.ID); waiting.EndedAt != nil {
		t.Fatalf("the turn ended while it waited: %+v, failure = %+v", waiting, waiting.Failure)
	}
	if state := i.service.State(given.Sandbox); state != sandbox.Asleep {
		t.Errorf("sandbox state while the turn waits = %s, want Asleep", state)
	}

	i.answer(turn.ID, "1", nil)
	if request, option := given.Answered(t); request != "1" || option != "once" {
		t.Errorf("answered request %q with option %q", request, option)
	}
	i.eventually("the sandbox is awake again", func() bool {
		return i.service.State(given.Sandbox) == sandbox.Running && i.sessionOf(session.ID).SandboxState == store.SandboxAwake
	})
	i.eventually("the turn no longer waits", func() bool { return i.turn(turn.ID).WaitingSince == nil })
	if waited, err := i.store.Waited(ctx, turn.ID); err != nil || waited < 3*time.Second {
		t.Errorf("the turn waited %s, %v, want more than 3 seconds", waited, err)
	}
	given.Tell("approval.resolved", map[string]string{"id": "1", "outcome": "selected", "option_id": "once"})
	given.Tell("finished", finished)
	if ended := i.ended(turn.ID); ended.State != store.TurnCompleted {
		t.Errorf("ended turn = %+v, failure = %+v", ended, ended.Failure)
	}
}

// The title that a harness gives the conversation, in a turn or outside of
// one, goes to the session's stream. The session does not take it.
func TestTheTitleGoesToTheSession(t *testing.T) {
	t.Parallel()
	i := install(t)
	output := i.holdSessionEvents()
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	pos := store.SessionPosition{ID: uuid.New(), Harness: uuid.New()}
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", map[string]any{"harness_session_id": "s", "session_stream": pos})
	told := func(want string) {
		t.Helper()
		i.eventually("the title is told", func() bool {
			_, newest, err := i.events.SessionSnapshot(ctx, session.ID)
			if err != nil {
				t.Fatal(err)
			}
			return newest[events.SessionTitle].Data == `{"title":"`+want+`"}`
		})
	}
	given.Tell("session.update", map[string]string{"title": "Greetings"})
	// Nothing is told for a title that is none.
	given.Tell("session.update", map[string]string{})
	told("Greetings")
	output <- fmt.Sprintf("id: 1\nevent: session.update\ndata: "+`{"harness_id":%q,"session_id":"s","data":{"title":"Farewells"}}`+"\n\n", pos.Harness)
	told("Farewells")
	pos.Through = 1
	given.Tell("finished", map[string]any{"stop_reason": "end_turn", "session_stream": pos})
	if ended := i.ended(turn.ID); ended.State != store.TurnCompleted {
		t.Errorf("ended turn = %+v, %+v", ended, ended.Failure)
	}
	if told := i.toldAll(turn.ID); !slices.Equal(told, []string{events.TurnStarted, events.TurnCompleted}) {
		t.Errorf("the turn's events = %v", told)
	}
	if title := i.sessionOf(session.ID).Title; title != "" {
		t.Errorf("title = %q, want none", title)
	}
}

// How full its context is, as the harness tells it, goes to the session's
// stream rather than to the turn's. An event that does not tell it is
// dropped, and the turn goes on.
func TestTheContextGoesToTheSession(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("context.update", map[string]int{"used": 18342, "size": 258400})
	given.Tell("finished", finished)
	if ended := i.ended(turn.ID); ended.State != store.TurnCompleted {
		t.Errorf("ended turn = %+v", ended)
	}
	if told := i.toldAll(turn.ID); !slices.Equal(told, []string{events.TurnStarted, events.TurnCompleted}) {
		t.Errorf("the turn's events = %v", told)
	}
	held, err := i.events.ReadSession(ctx, session.ID, events.Start, 0)
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	for _, event := range held {
		if event.Type == events.SessionContext {
			told = append(told, event.Data)
		}
	}
	if !slices.Equal(told, []string{`{"used":18342,"size":258400}`}) {
		t.Errorf("the session's context events = %q", told)
	}

	turn = i.send(driver, session, "again")
	given = i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("context.update", map[string]int{"used": -1})
	given.Tell("finished", map[string]any{"stop_reason": "end_turn", "context": map[string]int{"used": -1}})
	if ended := i.ended(turn.ID); ended.State != store.TurnCompleted {
		t.Errorf("a turn with a wrong context event = %+v, %+v", ended, ended.Failure)
	}
	if held, err := i.events.ReadSession(ctx, session.ID, events.Start, 0); err != nil || held[len(held)-1].Type == events.SessionContext {
		t.Errorf("the session's stream told the wrong context: %v", err)
	}
}

// How much of the CPU and memory of its sandbox is in use, as the turn's
// runner tells it, goes to the session's stream too. An event that does not
// tell it is dropped, and the turn goes on.
func TestTheResourcesGoToTheSession(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("resources.update", json.RawMessage(`{"cpu": {"used": 0.42, "limit": 2}, "memory": {"used": 1288490188, "limit": 2147483648}}`))
	given.Tell("resources.update", json.RawMessage(`{"cpu": {"used": -1, "limit": 2}, "memory": {"used": 1288490188, "limit": 2147483648}}`))
	given.Tell("resources.update", json.RawMessage(`{"cpu": {"used": 0.42, "limit": 2}, "memory": {"used": "much", "limit": 2147483648}}`))
	given.Tell("finished", finished)
	if ended := i.ended(turn.ID); ended.State != store.TurnCompleted {
		t.Errorf("ended turn = %+v, %+v", ended, ended.Failure)
	}
	if told := i.toldAll(turn.ID); !slices.Equal(told, []string{events.TurnStarted, events.TurnCompleted}) {
		t.Errorf("the turn's events = %v", told)
	}
	held, err := i.events.ReadSession(ctx, session.ID, events.Start, 0)
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	for _, event := range held {
		if event.Type == events.SessionResources {
			use, _, _ := strings.Cut(event.Data, `,"at":`)
			told = append(told, use)
		}
	}
	if !slices.Equal(told, []string{`{"cpu":{"used":0.42,"limit":2},"memory":{"used":1288490188,"limit":2147483648}`}) {
		t.Errorf("the session's resources events = %q", told)
	}
}

// Where the harness told no context in a turn, the turn's end tells it, from
// the usage of the turn, with no size.
func TestTheContextOfATurnsEnd(t *testing.T) {
	t.Parallel()
	i := install(t)
	driver, _ := i.supervisor()
	session := i.session(store.Agent{})
	turn := i.send(driver, session, "hello")
	given := i.service.Turn(t)
	given.Tell("started", started)
	given.Tell("finished", map[string]any{"stop_reason": "end_turn", "context": map[string]int{"used": 18}})
	if ended := i.ended(turn.ID); ended.State != store.TurnCompleted {
		t.Errorf("ended turn = %+v", ended)
	}
	// It is told once the end is recorded.
	i.eventually("the session's last event is the context", func() bool {
		held, err := i.events.ReadSession(ctx, session.ID, events.Start, 0)
		return err == nil && held[len(held)-1].Type == events.SessionContext && held[len(held)-1].Data == `{"used":18}`
	})
}

// Cancel ends a queued turn at once, and tells its readers so. It asks a
// turn that runs to stop.
func TestCancel(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.service.Room(1)
	driver, _ := i.supervisor()
	running := i.send(driver, i.session(store.Agent{}), "first")
	given := i.service.Turn(t)
	given.Tell("started", started)
	queued := i.send(driver, i.session(store.Agent{}), "second")

	cancelled, err := driver.Cancel(ctx, queued.ID, uuid.Nil)
	if err != nil || cancelled.State != store.TurnCancelled || cancelled.EndedAt == nil {
		t.Errorf("Cancel of a queued turn = %+v, %v", cancelled, err)
	}
	if told := i.told(queued.ID); len(told) != 0 || i.turn(queued.ID).State != store.TurnCancelled {
		t.Errorf("events of the cancelled turn = %v", told)
	}
	asked, err := driver.Cancel(ctx, running.ID, uuid.Nil)
	if err != nil || asked.State != store.TurnRunning || asked.CancelRequestedAt == nil {
		t.Errorf("Cancel of a running turn = %+v, %v", asked, err)
	}
	given.Stopped(t)
	given.Tell("finished", map[string]string{"stop_reason": "cancelled"})
	if ended := i.ended(running.ID); ended.State != store.TurnCancelled {
		t.Errorf("ended turn = %+v", ended)
	}
	// Cancelling a turn that has ended changes nothing.
	if again, err := driver.Cancel(ctx, running.ID, uuid.Nil); err != nil || again.State != store.TurnCancelled {
		t.Errorf("Cancel of an ended turn = %+v, %v", again, err)
	}
	if _, err := driver.Cancel(ctx, uuid.New(), uuid.Nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Cancel of no turn: %v, want ErrNotFound", err)
	}
}
