// Package sandboxtest provides an in-memory fake of the session sandboxes,
// with a fake runner in each.
package sandboxtest

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/sandbox/runnertest"
)

// Service implements driver.Sandboxes in memory, as sandbox.Client does with
// Substrate: see Contract. A sandbox is created asleep. One that is put to
// sleep wakes up with a runner that has no turn, unless KeepProcesses is
// called, and one that is reverted always does.
type Service struct {
	*runnertest.Runners
	// server serves the runner of each sandbox under /{name}/.
	server *httptest.Server

	mu        sync.Mutex
	sandboxes map[string]*made
	// slow holds up the calls that wake a sandbox up or put it to sleep until
	// it is closed, unless it is nil.
	slow chan struct{}
	// draining are the sandboxes whose workers go away.
	draining map[string]bool
	// workers are where the sandboxes are placed, on the first with room.
	workers []sandbox.Worker
	// broken has why no sandbox wakes that has the image.
	broken map[string]string
	// keeps makes the snapshots keep the processes.
	keeps bool
	// held keeps the snapshots of sandboxes that go to sleep on their nodes.
	held bool
	// refuses keeps the sandboxes with the templates that they have.
	refuses bool
	// atespaces are the atespaces of spaces that exist.
	atespaces map[string]bool
	// tags are the tags for forks, by the names of these.
	tags map[string]bool
	// interrupted has the calls that Interrupt has fail, and whether they are done first.
	interrupted map[string]bool
}

type made struct {
	request    sandbox.Request
	uid        string
	version    int64
	generation int32
	state      sandbox.State
	message    string
	crashedAt  time.Time
	created    time.Time
	// of is what it wakes as.
	of      sandbox.Definition
	halfway bool
	// woken counts the resumes, durable the durable suspensions, and cut the
	// calls for either that were cut short.
	woken, durable, cut int
	// operating counts operations that will find the sandbox busy.
	operating int
	// stranded is why the sandbox crashes whenever it goes on from its memory.
	stranded string
	// unstored means that only the node has the last snapshot, and borrows that the
	// last one in object storage is that of a tag.
	unstored, borrows bool
	// worker is where the sandbox was placed last.
	worker string
	// busy means that a call wakes the sandbox up or puts it to sleep.
	busy   bool
	runner *runnertest.Runner
}

func (m *made) crash(why string) {
	m.state, m.message, m.crashedAt = sandbox.Crashed, why, time.Now()
}

// placed reports whether the sandbox holds a place on a worker.
func (m *made) placed() bool {
	return m.state == sandbox.Running || m.state == sandbox.Waking || m.state == sandbox.FallingAsleep
}

// New returns a Service without sandboxes.
func New(t testing.TB) *Service {
	s := &Service{
		Runners: runnertest.New(t), sandboxes: map[string]*made{}, draining: map[string]bool{}, atespaces: map[string]bool{},
		broken: map[string]string{}, tags: map[string]bool{}, interrupted: map[string]bool{},
	}
	s.Room(0)
	mux := http.NewServeMux()
	mux.HandleFunc("/{sandbox}/", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("sandbox")
		s.mu.Lock()
		var runner *runnertest.Runner
		if made := s.sandboxes[name]; made != nil && made.state == sandbox.Running {
			runner = made.runner
		}
		s.mu.Unlock()
		if runner == nil {
			http.Error(w, "sandbox is not running", http.StatusServiceUnavailable)
			return
		}
		// The ID of a sandbox has a slash, which the path carries escaped.
		inner := r.Clone(r.Context())
		inner.URL.Path, inner.URL.RawPath = strings.TrimPrefix(r.URL.Path, "/"+name), ""
		runner.ServeHTTP(w, inner)
	})
	s.server = httptest.NewServer(mux)
	t.Cleanup(s.server.Close)
	return s
}

func (s *Service) Create(_ context.Context, request sandbox.Request) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.atespaces[request.Atespace] {
		return "", fmt.Errorf("create sandbox in atespace %s, which does not exist", request.Atespace)
	}
	name := sandbox.ID(request.Atespace, request.Session)
	if s.sandboxes[name] != nil {
		return "", nil
	}
	uid := uuid.NewString()
	s.sandboxes[name] = &made{
		request: request, uid: uid, version: 1, state: sandbox.Asleep, created: time.Now(),
		of: request.Definition, runner: s.Runners.Runner(name),
	}
	return uid, nil
}

// Template returns another name for each definition.
func (s *Service) Template(of sandbox.Definition) string { return fmt.Sprint(of) }

func (s *Service) Follows(seen sandbox.Sandbox, of sandbox.Definition) bool {
	return seen.Template == s.Template(of)
}

// Refuse has Substrate let no sandbox go to another template, or not any more.
func (s *Service) Refuse(refuses bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuses = refuses
}

// Retemplate has the sandbox, which sleeps, wake as it is defined now, with a runner that
// has no turn, or as it was if it is no longer defined.
func (s *Service) Retemplate(ctx context.Context, seen sandbox.Sandbox, of sandbox.Definition, anew bool) (sandbox.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := seen.Name
	m := s.sandboxes[name]
	if err := s.take(ctx, name, m); err != nil {
		return sandbox.Sandbox{}, err
	}
	m.busy = false
	if m.state != sandbox.Asleep || m.version != seen.Version {
		return sandbox.Sandbox{}, fmt.Errorf("sandbox %s: %w", name, sandbox.ErrOperating)
	}
	m.version++
	m.halfway = false
	if s.refuses && anew {
		return sandbox.Sandbox{}, fmt.Errorf("sandbox %s: %w", name, sandbox.ErrRefused)
	}
	if of != (sandbox.Definition{}) && (anew || m.of != of) && !s.refuses {
		m.of, m.runner, m.stranded = of, s.Runners.Runner(name), ""
	}
	return s.seen(name, m), nil
}

// Tag keeps what a fork of the name is made of, once the sandbox sleeps.
func (s *Service) Tag(ctx context.Context, name, fork string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.sandboxes[name]
	if err := s.take(ctx, name, m); err != nil {
		return err
	}
	m.busy = false
	if m.state != sandbox.Asleep || m.generation == 0 {
		return fmt.Errorf("sandbox %s: %w", name, sandbox.ErrRefused)
	}
	if s.tags[fork] {
		return fmt.Errorf("tag %s exists", fork)
	}
	return s.interruptible("Tag", func() error {
		m.unstored = false
		s.tags[fork] = true
		return nil
	})
}

// Fork creates the sandbox from the tag of its name, with a runner that has no turn.
func (s *Service) Fork(_ context.Context, name, source string, of sandbox.Definition) (sandbox.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	atespace, sessionName, _ := strings.Cut(name, "/")
	session, found := sandbox.SessionOf(sessionName)
	from := s.sandboxes[source]
	if !s.tags[name] || !found || from == nil || s.sandboxes[name] != nil {
		return sandbox.Sandbox{}, fmt.Errorf("fork sandbox %s as %s", source, name)
	}
	m := &made{
		request: sandbox.Request{Session: session, Atespace: atespace, Definition: of, Egress: from.request.Egress},
		uid:     uuid.NewString(), version: 1, generation: 1, state: sandbox.Asleep, created: time.Now(), of: of, borrows: true, halfway: s.refuses,
		runner: s.Runners.Runner(name),
	}
	err := s.interruptible("Fork", func() error {
		s.sandboxes[name] = m
		if s.refuses {
			return fmt.Errorf("sandbox %s: %w", name, sandbox.ErrRefused)
		}
		return nil
	})
	return s.seen(name, m), err
}

// DeleteTag deletes the tag, if there is one of the name.
func (s *Service) DeleteTag(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.interruptible("DeleteTag", func() error { delete(s.tags, name); return nil })
}

// Tags returns the names of the tags.
func (s *Service) Tags() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.tags))
}

// Interrupt has the next call of the method, one that makes or removes a fork, fail: once it
// is done if only the reply is lost, or else before it does anything.
func (s *Service) Interrupt(method string, replyLost bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.interrupted[method] = replyLost
}

func (s *Service) interruptible(method string, do func() error) error {
	replyLost, interrupted := s.interrupted[method]
	delete(s.interrupted, method)
	if interrupted && !replyLost {
		return errors.New("the connection is lost")
	}
	if err := do(); err != nil {
		return err
	}
	if interrupted {
		return errors.New("the reply is lost")
	}
	return nil
}

// GiveUp has the sandbox, which wakes, let its worker go. It has then crashed.
func (s *Service) GiveUp(ctx context.Context, seen sandbox.Sandbox) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.sandboxes[seen.Name]
	if err := s.take(ctx, seen.Name, m); err != nil {
		return err
	}
	m.busy = false
	if m.state != sandbox.Waking || m.version != seen.Version {
		return fmt.Errorf("sandbox %s: %w", seen.Name, sandbox.ErrOperating)
	}
	m.version++
	m.crash("it was given up on")
	m.halfway = true
	return nil
}

// Break has no sandbox wake that has the image: each crashes for the reason.
func (s *Service) Break(image, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broken[image] = why
}

func (s *Service) SetEgress(_ context.Context, name string, egress sandbox.Egress) error {
	return s.change(name, func(m *made) { m.request.Egress = egress })
}

func (s *Service) Sandbox(_ context.Context, name string) (sandbox.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.sandboxes[name]
	if m == nil {
		return sandbox.Sandbox{}, fmt.Errorf("sandbox %s: %w", name, sandbox.ErrNotFound)
	}
	return s.seen(name, m), nil
}

func (s *Service) WalkSandboxes(ctx context.Context, atespaces []string, visit func(sandbox.Sandbox)) error {
	s.mu.Lock()
	var listed []sandbox.Sandbox
	for name, m := range s.sandboxes {
		if slices.Contains(atespaces, m.request.Atespace) {
			listed = append(listed, s.seen(name, m))
		}
	}
	s.mu.Unlock()
	for _, made := range listed {
		if err := ctx.Err(); err != nil {
			return err
		}
		visit(made)
	}
	return nil
}

// CreateAtespace creates the atespace unless it exists.
func (s *Service) CreateAtespace(_ context.Context, atespace string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.atespaces[atespace] = true
	return nil
}

// DeleteAtespace deletes the atespace of a space, which must hold no
// sandboxes.
func (s *Service) DeleteAtespace(_ context.Context, atespace string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, m := range s.sandboxes {
		if m.request.Atespace == atespace {
			return fmt.Errorf("atespace %s holds %s: %w", atespace, name, sandbox.ErrNotEmpty)
		}
	}
	for tag := range s.tags {
		if sandbox.AtespaceOf(tag) == atespace {
			return fmt.Errorf("atespace %s holds the tag %s: %w", atespace, tag, sandbox.ErrNotEmpty)
		}
	}
	delete(s.atespaces, atespace)
	return nil
}

// Atespace reports whether the atespace of a space exists.
func (s *Service) Atespace(atespace string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.atespaces[atespace]
}

func (s *Service) seen(name string, m *made) sandbox.Sandbox {
	seen := sandbox.Sandbox{
		Name: name, UID: m.uid, Version: m.version, LastAssignedGeneration: m.generation, Session: m.request.Session.String(),
		State: m.state, Message: m.message, CrashedAt: m.crashedAt, Created: m.created, Template: s.Template(m.of), Halfway: m.halfway,
		Unstored: (m.state == sandbox.Asleep || m.state == sandbox.Waking) && m.unstored, Borrows: m.borrows,
	}
	if m.placed() {
		seen.Worker = m.worker
	}
	if m.generation > 0 {
		seen.Snapshots = []sandbox.Snapshot{{Generation: m.generation, Durable: !m.unstored}}
	}
	return seen
}

// Strand has the sandbox crash for the reason whenever it goes on from its memory, until it
// boots anew.
func (s *Service) Strand(name, why string) {
	_ = s.change(name, func(m *made) { m.stranded = why })
}

// Resume wakes the sandbox up, unless it has crashed. If its worker has begun
// to go away since an earlier call was cut short, the sandbox crashes.
func (s *Service) Resume(ctx context.Context, name string) (sandbox.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.sandboxes[name]
	if m != nil && m.state == sandbox.Running {
		return s.seen(name, m), nil
	}
	if err := s.take(ctx, name, m); err != nil {
		return sandbox.Sandbox{}, err
	}
	defer func() { m.busy = false }()
	if m.state == sandbox.FallingAsleep {
		if err := s.work(ctx, name, m); err != nil {
			return sandbox.Sandbox{}, err
		}
		s.sleep(name, m)
	}
	switch {
	case m.state == sandbox.Waking && s.draining[name]:
		m.version++
		m.crash("assigned worker is draining")
		return sandbox.Sandbox{}, fmt.Errorf("sandbox %s: %w", name, sandbox.ErrOperating)
	case m.state == sandbox.Asleep:
		workers := s.occupied()
		room := slices.IndexFunc(workers, func(w sandbox.Worker) bool { return !m.halfway && w.Free.Holds(w.Takes(m.of.Size)) })
		if room < 0 {
			return sandbox.Sandbox{}, fmt.Errorf("sandbox %s: %w", name, sandbox.ErrNoWorker)
		}
		m.worker = workers[room].Name
		delete(s.draining, name)
		m.version++
		m.woken++
		m.state = sandbox.Waking
	}
	if err := s.work(ctx, name, m); err != nil {
		return sandbox.Sandbox{}, err
	}
	m.version++
	if why := cmp.Or(s.broken[m.of.Image], m.stranded); why != "" {
		m.crash(why)
		return sandbox.Sandbox{}, &sandbox.CrashError{Name: name, Message: why}
	}
	m.state = sandbox.Running
	m.runner.Back()
	return s.seen(name, m), nil
}

// take claims the sandbox for a call that wakes it up or puts it to sleep.
// The caller holds mu, here and below.
func (s *Service) take(ctx context.Context, name string, m *made) error {
	why := ctx.Err()
	switch {
	case why != nil:
		// Such a call is not even sent.
	case m == nil:
		why = sandbox.ErrNotFound
	case m.busy:
		why = sandbox.ErrOperating
	case m.operating > 0:
		m.operating--
		why = sandbox.ErrOperating
	case m.state == sandbox.Crashed:
		return &sandbox.CrashError{Name: name, Message: m.message}
	case m.state == sandbox.Lost:
		why = errors.New("it is being deleted")
	default:
		m.busy = true
		return nil
	}
	return fmt.Errorf("sandbox %s: %w", name, why)
}

// work takes as long as the service is slow. The sandbox may crash, or be
// deleted, meanwhile.
func (s *Service) work(ctx context.Context, name string, m *made) error {
	slow, state := s.slow, m.state
	if slow == nil {
		return nil
	}
	s.mu.Unlock()
	var err error
	select {
	case <-slow:
	case <-ctx.Done():
		err = ctx.Err()
	}
	s.mu.Lock()
	switch {
	case err != nil:
		m.cut++
	case s.sandboxes[name] != m || m.state != state:
		err = errors.New("it is no longer there")
	default:
		return nil
	}
	return fmt.Errorf("sandbox %s: %w", name, err)
}

// Operate makes the next attempts to wake, suspend or delete the sandbox
// return sandbox.ErrOperating.
func (s *Service) Operate(name string, attempts int) {
	s.change(name, func(m *made) { m.operating = attempts })
}

// endless is more room than any test takes.
const endless = 1 << 40

// Room has one worker, which holds at most n sandboxes at once, or any number if
// n is 0: a sandbox that wakes up beyond them finds no worker with room.
func (s *Service) Room(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n == 0 {
		n = endless
	}
	s.workers = []sandbox.Worker{{Name: "worker", Total: sandbox.Room{Sandboxes: int64(n), CPU: endless, Memory: endless}}}
}

// Pool has a worker of each of the sizes, named worker-0 and so on.
func (s *Service) Pool(sizes ...sandbox.Size) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workers = nil
	for i, size := range sizes {
		s.workers = append(s.workers, sandbox.Worker{
			Name: fmt.Sprint("worker-", i), Total: sandbox.Room{Sandboxes: endless, CPU: size.CPU, Memory: size.Memory},
		})
	}
}

func (s *Service) Workers(context.Context) ([]sandbox.Worker, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.occupied(), nil
}

// occupied returns the workers with what their sandboxes leave of them.
func (s *Service) occupied() []sandbox.Worker {
	workers := slices.Clone(s.workers)
	for i, w := range workers {
		workers[i].Free = w.Total
		for _, m := range s.sandboxes {
			if m.placed() && m.worker == w.Name {
				workers[i].Free = workers[i].Free.Less(w.Takes(m.of.Size))
			}
		}
	}
	return workers
}

// Suspend puts the sandbox to sleep, which cuts off the event streams of its
// runner, unless it is still waking up.
func (s *Service) Suspend(ctx context.Context, name string, durable bool) (sandbox.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.sandboxes[name]
	if err := s.take(ctx, name, m); err != nil {
		return sandbox.Sandbox{}, err
	}
	defer func() { m.busy = false }()
	switch m.state {
	case sandbox.Asleep:
		return s.seen(name, m), nil
	case sandbox.Waking:
		return sandbox.Sandbox{}, fmt.Errorf("sandbox %s: %w", name, sandbox.ErrOperating)
	case sandbox.Running:
		m.version++
		m.generation++
		m.state = sandbox.FallingAsleep
		m.runner.Gone()
	}
	if err := s.work(ctx, name, m); err != nil {
		return sandbox.Sandbox{}, err
	}
	if durable {
		m.durable++
	}
	m.unstored = s.held && !durable
	m.borrows = m.borrows && m.unstored
	s.sleep(name, m)
	return s.seen(name, m), nil
}

// Revert puts the sandbox to sleep with a runner that has no turn.
func (s *Service) Revert(_ context.Context, name string) (sandbox.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.sandboxes[name]
	if m == nil {
		return sandbox.Sandbox{}, sandbox.ErrNotFound
	}
	if m.busy || m.state != sandbox.Running && m.state != sandbox.Crashed && (m.state != sandbox.Asleep || !m.unstored) {
		return sandbox.Sandbox{}, fmt.Errorf("sandbox %s: %w", name, sandbox.ErrOperating)
	}
	m.message, m.crashedAt, m.unstored = "", time.Time{}, false
	s.sleep(name, m)
	m.runner = s.Runners.Runner(name)
	return s.seen(name, m), nil
}

// HoldUploads keeps the snapshots of sandboxes that are put to sleep from now
// on, unless durably, on their nodes until Upload.
func (s *Service) HoldUploads() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held = true
}

// Upload stores the last snapshot of the sandbox.
func (s *Service) Upload(name string) {
	_ = s.change(name, func(m *made) { m.version++; m.unstored, m.borrows = false, false })
}

// sleep cuts off the event streams of the sandbox's runner, which goes unless
// the snapshots keep the processes.
func (s *Service) sleep(name string, m *made) {
	m.version++
	m.state = sandbox.Asleep
	m.runner.Gone()
	if !s.keeps {
		m.runner = s.Runners.Runner(name)
	}
}

// KeepProcesses makes the snapshots keep the processes, as memory snapshots
// do: a sandbox that is put to sleep wakes up with its runner and the turn
// that the runner has.
func (s *Service) KeepProcesses() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keeps = true
}

// Delete deletes the sandbox, with its runner, if uid is empty
// or the sandbox's.
func (s *Service) Delete(_ context.Context, name, uid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.sandboxes[name]; m != nil && (uid == "" || uid == m.uid) {
		if m.busy && uid != "" {
			return sandbox.ErrOperating
		}
		if m.operating > 0 && uid != "" {
			m.operating--
			return sandbox.ErrOperating
		}
		m.runner.Gone()
		delete(s.sandboxes, name)
		delete(s.draining, name)
	}
	return nil
}

// Draining returns the sandboxes that Drain marked, while they hold a place.
func (s *Service) Draining(context.Context, []string) ([]sandbox.Assignment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var assignments []sandbox.Assignment
	for name := range s.draining {
		if m := s.sandboxes[name]; m != nil && m.placed() {
			assignments = append(assignments, sandbox.Assignment{Name: name, UID: m.uid, Worker: m.worker})
		}
	}
	return assignments, nil
}

// Runner returns a client of the sandbox's runner.
func (s *Service) Runner(name string) *sandbox.Runner {
	return sandbox.RunnerAt(s.server.URL + "/" + url.PathEscape(name))
}

func (s *Service) change(name string, change func(*made)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.sandboxes[name]
	if m == nil {
		return fmt.Errorf("sandbox %s: %w", name, sandbox.ErrNotFound)
	}
	change(m)
	return nil
}

// Made returns the request of each sandbox by name, with its latest egress.
func (s *Service) Made() map[string]sandbox.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	requests := map[string]sandbox.Request{}
	for name, m := range s.sandboxes {
		requests[name] = m.request
	}
	return requests
}

// Slow keeps sandboxes from getting awake, or asleep, until Slow(false).
func (s *Service) Slow(slow bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case slow && s.slow == nil:
		s.slow = make(chan struct{})
	case !slow && s.slow != nil:
		close(s.slow)
		s.slow = nil
	}
}

// Age makes the sandbox older by the duration.
func (s *Service) Age(name string, by time.Duration) {
	_ = s.change(name, func(m *made) { m.created = m.created.Add(-by) })
}

// Restart replaces the sandbox's runner with one that has no turn, as when
// the sandbox crashed and was reverted and woken up again.
func (s *Service) Restart(name string) {
	_ = s.change(name, func(m *made) {
		m.runner.Gone()
		m.runner = s.Runners.Runner(name)
	})
}

// Crash makes the sandbox crash: its runner goes, and it does not run again
// until it is reverted.
func (s *Service) Crash(name, why string) {
	_ = s.change(name, func(m *made) {
		m.version++
		m.crash(why)
		m.runner.Gone()
		m.runner = s.Runners.Runner(name)
	})
}

// Drain marks the sandbox's worker as going away. A sandbox that wakes up again
// has another worker.
func (s *Service) Drain(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.draining[name] = true
}

// Lose deletes the sandbox, as if something else had deleted it.
func (s *Service) Lose(name string) {
	_ = s.Delete(context.Background(), name, "")
}

// UID returns the UID of the sandbox, or "" if there is no such sandbox.
func (s *Service) UID(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.sandboxes[name]; m != nil {
		return m.uid
	}
	return ""
}

// Terminate leaves the sandbox being deleted: lost, and still listed.
func (s *Service) Terminate(name string) {
	_ = s.change(name, func(m *made) { m.version++; m.state = sandbox.Lost })
}

// Woken returns how often the sandbox was woken up.
func (s *Service) Woken(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.sandboxes[name]; m != nil {
		return m.woken
	}
	return 0
}

// Durable returns how often the sandbox was put to sleep durably.
func (s *Service) Durable(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.sandboxes[name]; m != nil {
		return m.durable
	}
	return 0
}

// Cut returns how many calls to wake the sandbox up, or to put it to sleep,
// were cut short.
func (s *Service) Cut(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.sandboxes[name]; m != nil {
		return m.cut
	}
	return 0
}

// State returns the state of the sandbox, or "" if there is no such sandbox.
func (s *Service) State(name string) sandbox.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.sandboxes[name]; m != nil {
		return m.state
	}
	return ""
}
