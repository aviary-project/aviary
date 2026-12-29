package metrics

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"aviary/supervisor/internal/store"
)

// readTimeout limits how long a scrape waits for what it reads.
const readTimeout = 8 * time.Second

// Counts is what State reads from the store.
type Counts interface {
	SandboxCounts(ctx context.Context) (map[string]int, error)
	AwakeSandboxes(ctx context.Context) ([]store.AwakeSandboxes, error)
	UnfinishedTurns(ctx context.Context) ([]store.UnfinishedTurn, error)
}

// State reports the state of an installation, which it reads from the store
// whenever it is scraped. Every State of an installation reports the same
// values, so an installation serves one, separately from its Supervisors'
// metrics.
type State struct {
	registry *prometheus.Registry
}

// NewState returns a State that reads counts.
func NewState(counts Counts) *State {
	registry := prometheus.NewRegistry()
	taken := []string{"space", "agent", "sandbox", "worker"}
	registry.MustRegister(
		sandboxes{counts: counts, desc: prometheus.NewDesc(
			"aviary_sandboxes", "Number of sandboxes of sessions that have not ended, by state.", []string{"state"}, nil,
		)},
		awake{
			counts: counts,
			count:  prometheus.NewDesc("aviary_awake_sandboxes", "Number of awake sandboxes, by their agent and the pod of their worker.", taken, nil),
			cpu:    prometheus.NewDesc("aviary_awake_sandbox_cpu_cores", "CPU that the awake sandboxes take of the workers, which is their limit, in cores.", taken, nil),
			memory: prometheus.NewDesc("aviary_awake_sandbox_memory_bytes", "Memory that the awake sandboxes take of the workers, which is their limit, in bytes.", taken, nil),
		},
		turns{
			counts: counts,
			count: prometheus.NewDesc(
				"aviary_turns", "Number of turns that have not ended, by state.", []string{"state"}, nil,
			),
			oldest: prometheus.NewDesc(
				"aviary_turns_oldest_age_seconds",
				"Time since the oldest turn of a state left the queue or, for queued turns, since its message, in seconds. 0 without such a turn.",
				[]string{"state"}, nil,
			),
		},
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return &State{registry: registry}
}

// Handler serves the metrics. A scrape fails if the store cannot be read.
func (s *State) Handler() http.Handler {
	return promhttp.HandlerFor(s.registry, promhttp.HandlerOpts{})
}

// unread fails the scrape because the store could not be read for the metric.
// The error may name the database, so it only goes to the log.
func unread(ctx context.Context, collected chan<- prometheus.Metric, metric *prometheus.Desc, what string, err error) {
	slog.ErrorContext(ctx, what, "error", err)
	collected <- prometheus.NewInvalidMetric(metric, errors.New(what+": the store could not be read"))
}

var sandboxStates = []string{store.SandboxAwake, store.SandboxAsleep, store.SandboxLost}

// sandboxes collects the number of sandboxes in each state.
type sandboxes struct {
	counts Counts
	desc   *prometheus.Desc
}

func (s sandboxes) Describe(descs chan<- *prometheus.Desc) {
	descs <- s.desc
}

func (s sandboxes) Collect(collected chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	counts, err := s.counts.SandboxCounts(ctx)
	if err != nil {
		unread(ctx, collected, s.desc, "count sandboxes", err)
		return
	}
	// Every state is reported, so that a state without sandboxes reads 0.
	for _, state := range sandboxStates {
		collected <- prometheus.MustNewConstMetric(s.desc, prometheus.GaugeValue, float64(counts[state]), state)
	}
}

// awake collects what the awake sandboxes take of the workers.
type awake struct {
	counts             Counts
	count, cpu, memory *prometheus.Desc
}

func (a awake) Describe(descs chan<- *prometheus.Desc) {
	descs <- a.count
	descs <- a.cpu
	descs <- a.memory
}

func (a awake) Collect(collected chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	sandboxes, err := a.counts.AwakeSandboxes(ctx)
	if err != nil {
		unread(ctx, collected, a.count, "list awake sandboxes", err)
		return
	}
	for _, of := range sandboxes {
		for desc, value := range map[*prometheus.Desc]float64{
			a.count: float64(of.Count), a.cpu: float64(of.Size.CPU) / 1000, a.memory: float64(of.Size.Memory),
		} {
			collected <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, value, of.Space, of.Agent, of.Name, of.Worker)
		}
	}
}

const (
	turnQueued           = "queued"
	turnStarting         = "starting"
	turnRunning          = "running"
	turnAwaitingApproval = "awaiting_approval"
	turnQuarantined      = "quarantined"
)

var turnStates = []string{turnQueued, turnStarting, turnRunning, turnAwaitingApproval, turnQuarantined}

func stateOf(turn store.UnfinishedTurn) string {
	switch {
	case turn.State == store.TurnQueued:
		return turnQueued
	case turn.Quarantined:
		return turnQuarantined
	case turn.Waiting:
		return turnAwaitingApproval
	case turn.Started:
		return turnRunning
	}
	return turnStarting
}

// turns collects the number of unfinished turns in each state, and the age of
// the oldest of them.
type turns struct {
	counts        Counts
	count, oldest *prometheus.Desc
}

func (t turns) Describe(descs chan<- *prometheus.Desc) {
	descs <- t.count
	descs <- t.oldest
}

func (t turns) Collect(collected chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	unfinished, err := t.counts.UnfinishedTurns(ctx)
	if err != nil {
		unread(ctx, collected, t.count, "list unfinished turns", err)
		return
	}
	count, oldest := map[string]int{}, map[string]time.Duration{}
	for _, turn := range unfinished {
		state := stateOf(turn)
		count[state]++
		oldest[state] = max(oldest[state], turn.Age)
	}
	for _, state := range turnStates {
		collected <- prometheus.MustNewConstMetric(t.count, prometheus.GaugeValue, float64(count[state]), state)
		collected <- prometheus.MustNewConstMetric(t.oldest, prometheus.GaugeValue, oldest[state].Seconds(), state)
	}
}
