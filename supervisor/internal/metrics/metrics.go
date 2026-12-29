// Package metrics defines the Supervisor's Prometheus metrics.
package metrics

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"aviary/supervisor/internal/store"
)

// Metrics counts and times the turns. Each Supervisor reports only its own
// work, so that the metrics of all replicas add up. State that exists only in
// the database, such as the number of queued turns, is left to State, since
// every replica would report the same value.
type Metrics struct {
	registry  *prometheus.Registry
	queue     prometheus.Histogram
	followed  prometheus.Gauge
	ended     *prometheus.CounterVec
	waited    prometheus.Histogram
	sandboxes *bySandbox
	ran       *prometheus.HistogramVec
	events    *prometheus.HistogramVec
	bytes     *prometheus.HistogramVec
	tokens    *prometheus.CounterVec
	refused   *prometheus.CounterVec
	approved  *prometheus.HistogramVec
	open      prometheus.Gauge
	busy      prometheus.Counter
	unknown   *prometheus.CounterVec
	held      prometheus.Counter
}

// Reasons for Refused.
const (
	StorageFull        = "storage_full"
	StorageRate        = "storage_rate"
	QueueFull          = "queue_full"
	SenderQueueFull    = "sender_queue_full"
	DelegationLimit    = "delegation_limit"
	DelegationDeadlock = "delegation_deadlock"
)

// Reasons for Unauthenticated.
const (
	NoCredential = "missing"
	WrongToken   = "token"
	WrongKey     = "key"
	AppKey       = "app_key"
	WrongSandbox = "sandbox_token"
)

var (
	refusals = []string{QueueFull, SenderQueueFull, DelegationLimit, DelegationDeadlock, StorageFull, StorageRate}
	// The states in which a turn that ran can end.
	ranStates  = []string{store.TurnCompleted, store.TurnFailed, store.TurnCancelled}
	tokenKinds = []string{"input", "output", "thought", "cached_read", "cached_write"}
	// The option kinds of the Agent Client Protocol, and the other recorded
	// outcomes.
	approvalOutcomes = []string{"allow_once", "allow_always", "reject_once", "reject_always", "cancelled", "other"}
)

// New returns the metrics with every series at zero, also those of each sandbox
// that the function lists, if there is one. A series that appears with its first
// event would not count that event in rate() or increase().
func New(sandboxes func(context.Context) ([]store.SandboxName, error)) *Metrics {
	m := &Metrics{
		registry:  prometheus.NewRegistry(),
		sandboxes: newBySandbox(sandboxes),
		queue: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "aviary_turn_queue_length",
			Help:    "Number of queued turns when a turn is accepted, including that turn.",
			Buckets: []float64{0, 1, 2, 5, 10, 20, 50, 100, 200, 500, 1000},
		}),
		followed: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "aviary_turns_followed",
			Help: "Number of turns that this Supervisor follows.",
		}),
		ended: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "aviary_turns_ended_total",
			Help: "Number of turns that have ended, by state and, for failed turns, reason.",
		}, []string{"state", "reason"}),
		waited: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "aviary_turn_queue_duration_seconds",
			Help:    "Time that a turn waited in the queue, from its message or from the end of the turns before it in its session until dispatch, in seconds.",
			Buckets: []float64{0.1, 0.5, 1, 2, 5, 10, 30, 60, 120, 300, 600, 1200, 1800, 3600},
		}),
		ran: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "aviary_turn_run_duration_seconds",
			Help:    "Time from a turn's harness being ready for the message until the turn ended, in seconds.",
			Buckets: []float64{1, 2, 5, 10, 30, 60, 120, 300, 600, 1800, 3600, 7200, 14400, 43200, 86400},
		}, []string{"state"}),
		events: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "aviary_turn_recorded_events",
			Help:    "Runner events through the final checkpoint of each turn with recorded events, including hidden reports.",
			Buckets: prometheus.ExponentialBuckets(1, 4, 11),
		}, []string{"state"}),
		bytes: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "aviary_turn_generated_bytes",
			Help:    "Bytes in Runner event names and serialized JSON through the final checkpoint of each turn with recorded events.",
			Buckets: prometheus.ExponentialBuckets(256, 4, 12),
		}, []string{"state"}),
		tokens: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "aviary_turn_tokens_total",
			Help: "Number of tokens used by turns, as reported by their harnesses. Not a measurement: harnesses differ in what they count.",
		}, []string{"kind"}),
		refused: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "aviary_messages_refused_total",
			Help: "Number of messages that were not accepted as turns, by reason.",
		}, []string{"reason"}),
		approved: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "aviary_approval_wait_seconds",
			Help:    "Time that a turn waited for a person to answer the approval requests of its harness, in seconds. outcome is the kind of the option selected for the request that the wait ended with, cancelled if the request was cancelled before anyone answered, or other for a kind that the Agent Client Protocol does not define.",
			Buckets: []float64{1, 5, 15, 30, 60, 120, 300, 600, 1200, 1800, 3600},
		}, []string{"outcome"}),
		open: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "aviary_open_connections",
			Help: "Number of event streams, terminals, file transfers, calls waiting for their task and requests waiting for a sandbox that this Supervisor holds open.",
		}),
		busy: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "aviary_requests_refused_total",
			Help: "Number of requests that this Supervisor refused with request_busy.",
		}),
		unknown: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "aviary_auth_refused_total",
			Help: "Number of requests that this Supervisor refused for want of a credential that it takes, by reason.",
		}, []string{"reason"}),
		held: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "aviary_output_held_seconds_total",
			Help: "Time for which turns and background work that this Supervisor follows had more output than their pace lets through.",
		}),
	}
	m.registry.MustRegister(
		m.queue, m.followed, m.ended, m.waited, m.sandboxes, m.ran, m.events, m.bytes, m.tokens, m.refused, m.approved, m.open, m.busy, m.unknown, m.held,
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	for _, reason := range refusals {
		m.refused.WithLabelValues(reason)
	}
	for _, reason := range []string{NoCredential, WrongToken, WrongKey, AppKey, WrongSandbox} {
		m.unknown.WithLabelValues(reason)
	}
	for _, state := range []string{store.TurnCompleted, store.TurnCancelled, store.TurnExpired} {
		m.ended.WithLabelValues(state, "")
	}
	for _, reason := range store.FailureReasons {
		m.ended.WithLabelValues(store.TurnFailed, reason)
	}
	for _, state := range ranStates {
		m.ran.WithLabelValues(state)
		m.events.WithLabelValues(state)
		m.bytes.WithLabelValues(state)
	}
	for _, kind := range tokenKinds {
		m.tokens.WithLabelValues(kind)
	}
	for _, outcome := range approvalOutcomes {
		m.approved.WithLabelValues(outcome)
	}
	return m
}

// Handler serves the metrics.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// Accepted records an accepted turn and the number of queued turns, including
// it.
func (m *Metrics) Accepted(queued int) {
	m.queue.Observe(float64(queued))
}

// Following counts a turn that this Supervisor follows, until the returned
// function is called.
func (m *Metrics) Following() (left func()) {
	m.followed.Inc()
	return m.followed.Dec
}

// Dispatched records how long a dispatched turn was queued.
func (m *Metrics) Dispatched(waited time.Duration) {
	m.waited.Observe(waited.Seconds())
}

// Ended records how a turn in the sandbox ended.
func (m *Metrics) Ended(in store.SandboxName, turn store.Turn) {
	var reason string
	if turn.Failure != nil {
		reason = turn.Failure.Reason
	}
	m.ended.WithLabelValues(turn.State, reason).Inc()
	if turn.State == store.TurnFailed && turn.StartedAt == nil {
		m.sandboxes.begin(in)
		m.sandboxes.failed.WithLabelValues(in.Space, in.Name).Inc()
	}
	if turn.StartedAt != nil && turn.EndedAt != nil {
		m.ran.WithLabelValues(turn.State).Observe(turn.EndedAt.Sub(*turn.StartedAt).Seconds())
	}
	if turn.RecordedSeq > 0 {
		m.events.WithLabelValues(turn.State).Observe(float64(turn.RecordedSeq))
		m.bytes.WithLabelValues(turn.State).Observe(float64(turn.GeneratedBytes))
	}
	if usage := turn.Usage; usage != nil {
		m.tokens.WithLabelValues("input").Add(float64(usage.InputTokens))
		m.tokens.WithLabelValues("output").Add(float64(usage.OutputTokens))
		for kind, tokens := range map[string]*int64{
			"thought": usage.ThoughtTokens, "cached_read": usage.CachedReadTokens, "cached_write": usage.CachedWriteTokens,
		} {
			if tokens != nil {
				m.tokens.WithLabelValues(kind).Add(float64(*tokens))
			}
		}
	}
}

// Approved records how long a turn waited for a person to answer the
// approval requests of its harness. The outcome is the kind of the option
// chosen for the request that the wait ended with, or "cancelled". Kinds
// other than those of the Agent Client Protocol are recorded as "other",
// since the runner is not trusted.
func (m *Metrics) Approved(outcome string, waited time.Duration) {
	if !slices.Contains(approvalOutcomes, outcome) {
		outcome = "other"
	}
	m.approved.WithLabelValues(outcome).Observe(waited.Seconds())
}

// Opened counts a connection that stays open, until the returned function is
// called.
func (m *Metrics) Opened() (closed func()) {
	m.open.Inc()
	return m.open.Dec
}

// DatabaseWait tells how long uses of the database have waited for a
// connection, in all.
func (m *Metrics) DatabaseWait(waited func() time.Duration) {
	m.registry.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{
		Name: "aviary_database_wait_seconds_total",
		Help: "Time for which requests and the work of this Supervisor have waited for a connection to the database.",
	}, func() float64 { return waited().Seconds() }))
}

// Busy counts a request that found no place.
func (m *Metrics) Busy() {
	m.busy.Inc()
}

// Unauthenticated counts a request without a credential that the API takes.
func (m *Metrics) Unauthenticated(reason string) {
	m.unknown.WithLabelValues(reason).Inc()
}

// HeldBack adds a time for which the pace of a stream held back output.
func (m *Metrics) HeldBack(held time.Duration) {
	m.held.Add(held.Seconds())
}

// Refused records that a message was not accepted as a turn.
func (m *Metrics) Refused(reason string) {
	m.refused.WithLabelValues(reason).Inc()
}
