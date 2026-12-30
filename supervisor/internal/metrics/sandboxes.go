package metrics

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"aviary/supervisor/internal/sandbox"
	"aviary/supervisor/internal/store"
)

var crashes = []string{store.FailureOutOfMemory, otherCrash}

// bySandbox are the metrics that tell sandboxes apart: those that an image or a size
// makes a difference to. The series of a sandbox begin at zero with the first scrape
// after an agent runs in it, and end once none does.
type bySandbox struct {
	list    func(context.Context) ([]store.SandboxName, error)
	startup *prometheus.HistogramVec
	failed  *prometheus.CounterVec
	crashed *prometheus.CounterVec

	mu    sync.Mutex
	known map[store.SandboxName]bool
}

func newBySandbox(list func(context.Context) ([]store.SandboxName, error)) *bySandbox {
	return &bySandbox{
		list: list, known: map[store.SandboxName]bool{},
		startup: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "aviary_turn_startup_duration_seconds",
			Help:    "Time from a turn's dispatch until its harness was ready for the message, in seconds.",
			Buckets: []float64{0.5, 1, 2, 3, 5, 10, 20, 30, 60, 90, 120},
		}, []string{"space", "sandbox"}),
		failed: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "aviary_turn_startup_failures_total",
			Help: "Number of turns that failed before their harness was ready for the message.",
		}, []string{"space", "sandbox"}),
		crashed: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "aviary_sandboxes_crashed_total",
			Help: "Number of crashed sandboxes that went back to their last snapshot, by reason: out_of_memory, or other.",
		}, []string{"space", "sandbox", "reason"}),
	}
}

// begin has all series of the sandbox, at zero unless they are there already.
func (b *bySandbox) begin(name store.SandboxName) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.startup.WithLabelValues(name.Space, name.Name)
	b.failed.WithLabelValues(name.Space, name.Name)
	for _, reason := range crashes {
		b.crashed.WithLabelValues(name.Space, name.Name, reason)
	}
	b.known[name] = true
}

func (b *bySandbox) end(name store.SandboxName) {
	b.mu.Lock()
	defer b.mu.Unlock()
	labels := prometheus.Labels{"space": name.Space, "sandbox": name.Name}
	b.startup.Delete(labels)
	b.failed.Delete(labels)
	b.crashed.DeletePartialMatch(labels)
	delete(b.known, name)
}

func (b *bySandbox) Describe(descs chan<- *prometheus.Desc) {
	b.startup.Describe(descs)
	b.failed.Describe(descs)
	b.crashed.Describe(descs)
}

func (b *bySandbox) Collect(collected chan<- prometheus.Metric) {
	if b.list != nil {
		b.look()
	}
	b.startup.Collect(collected)
	b.failed.Collect(collected)
	b.crashed.Collect(collected)
}

// look begins and ends the series of the sandboxes that came and went.
func (b *bySandbox) look() {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	names, err := b.list(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list the sandboxes of the spaces", "error", err)
		return
	}
	b.mu.Lock()
	gone := maps.Clone(b.known)
	b.mu.Unlock()
	for _, name := range names {
		b.begin(name)
		delete(gone, name)
	}
	for name := range gone {
		b.end(name)
	}
}

// Started records how long a turn in the sandbox took from dispatch until its
// harness was ready for the message.
func (m *Metrics) Started(in store.SandboxName, startup time.Duration) {
	m.sandboxes.begin(in)
	m.sandboxes.startup.WithLabelValues(in.Space, in.Name).Observe(startup.Seconds())
}

const otherCrash = "other"

// Crashed counts a crash of the sandbox, which went back to its last snapshot.
func (m *Metrics) Crashed(name store.SandboxName, outOfMemory bool) {
	reason := otherCrash
	if outOfMemory {
		reason = store.FailureOutOfMemory
	}
	m.sandboxes.begin(name)
	m.sandboxes.crashed.WithLabelValues(name.Space, name.Name, reason).Inc()
}

// Workers tells how large the workers are that list returns. All Supervisors tell
// of the same ones.
func (m *Metrics) Workers(list func(context.Context) ([]sandbox.Worker, error)) {
	m.registry.MustRegister(workers{
		list:   list,
		cpu:    prometheus.NewDesc("aviary_worker_cpu_cores", "CPU of a worker that takes sandboxes, by its pod, in cores.", []string{"worker"}, nil),
		memory: prometheus.NewDesc("aviary_worker_memory_bytes", "Memory of a worker that takes sandboxes, by its pod, in bytes.", []string{"worker"}, nil),
	})
}

type workers struct {
	list        func(context.Context) ([]sandbox.Worker, error)
	cpu, memory *prometheus.Desc
}

func (w workers) Describe(descs chan<- *prometheus.Desc) {
	descs <- w.cpu
	descs <- w.memory
}

// Collect leaves the workers out if they cannot be listed: the other metrics tell
// how the Supervisor does while Substrate is away.
func (w workers) Collect(collected chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	listed, err := w.list(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list the workers", "error", err)
		return
	}
	for _, each := range listed {
		collected <- prometheus.MustNewConstMetric(w.cpu, prometheus.GaugeValue, float64(each.Total.CPU)/1000, each.Name)
		collected <- prometheus.MustNewConstMetric(w.memory, prometheus.GaugeValue, float64(each.Total.Memory), each.Name)
	}
}
