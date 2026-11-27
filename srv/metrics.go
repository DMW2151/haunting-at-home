package srv

import (
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// metrics count a space's calls and changes in a registry of their own,
// and note when each session last called. /metrics also serves
// [prometheus.DefaultGatherer], which holds QUORUM's counts, the app's
// counts and Go's runtime metrics.
type metrics struct {
	// sessions, if set, counts the sessions open now.
	sessions func() int
	calls    *prometheus.CounterVec
	seconds  *prometheus.HistogramVec
	changes  *prometheus.CounterVec
	tuples   *prometheus.GaugeVec
	active   *prometheus.GaugeVec
	serve    http.Handler
	// mu guards called. It also guards active while a scrape is served.
	mu     sync.Mutex
	called map[string]lastCall
}

// A lastCall records when a session last called and with which role.
type lastCall struct {
	at   time.Time
	role string
}

// newMetrics returns metrics that observe space.
func newMetrics(space *tuplespace.Space) *metrics {
	reg := prometheus.NewRegistry()
	f := promauto.With(reg)
	m := &metrics{called: map[string]lastCall{}}
	m.calls = f.NewCounterVec(
		prometheus.CounterOpts{
			Name: "swarm_calls_total",
			Help: "MCP tool calls, by tool, the role of the caller, and outcome.",
		},
		[]string{"tool", "role", "outcome"},
	)
	m.seconds = f.NewHistogramVec(
		prometheus.HistogramOpts{
			Name: "swarm_call_seconds",
			Help: "The time to answer an MCP tool call, by tool.",
		},
		[]string{"tool"},
	)
	m.changes = f.NewCounterVec(
		prometheus.CounterOpts{
			Name: "swarm_changes_total",
			Help: "Changes to the space, by operation.",
		},
		[]string{"op"},
	)
	m.tuples = f.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "swarm_tuples",
			Help: "Tuples stored and leased now, by tag.",
		},
		[]string{"state", "tag"},
	)
	m.active = f.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "swarm_clients_active",
			Help: "Sessions that called in the last minute, by role.",
		},
		[]string{"role"},
	)
	f.NewGaugeFunc(
		prometheus.GaugeOpts{
			Name: "swarm_sessions",
			Help: "MCP sessions open.",
		},
		func() float64 {
			if m.sessions == nil {
				return 0
			}
			return float64(m.sessions())
		},
	)
	m.serve = promhttp.HandlerFor(
		prometheus.Gatherers{reg, prometheus.DefaultGatherer},
		promhttp.HandlerOpts{},
	)
	space.Observe(m.change)
	return m
}

// change counts c and moves its tuple between the stored and leased
// gauges. A label must be valid UTF-8, and every tag is, because Out
// normalizes tags through JSON.
func (m *metrics) change(c tuplespace.Change) {
	m.changes.WithLabelValues(c.Op.String()).Inc()
	stored := m.tuples.WithLabelValues("stored", c.Tuple.Tag)
	leased := m.tuples.WithLabelValues("leased", c.Tuple.Tag)
	switch c.Op {
	case tuplespace.OpOut:
		stored.Inc()
	case tuplespace.OpIn:
		stored.Dec()
	case tuplespace.OpTake:
		stored.Dec()
		leased.Inc()
	case tuplespace.OpFinish:
		leased.Dec()
	case tuplespace.OpRelease, tuplespace.OpExpire:
		leased.Dec()
		stored.Inc()
	}
}

// call records a tool call.
func (m *metrics) call(session, tool, role, outcome string, d time.Duration) {
	m.calls.WithLabelValues(tool, role, outcome).Inc()
	m.seconds.WithLabelValues(tool).Observe(d.Seconds())
	m.mu.Lock()
	defer m.mu.Unlock()
	m.called[session] = lastCall{time.Now(), role}
}

// ServeHTTP counts the sessions that called in the last minute, forgets
// the others, and serves the metrics.
func (m *metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.active.Reset()
	for s, c := range m.called {
		if time.Since(c.at) > time.Minute {
			delete(m.called, s)
		} else {
			m.active.WithLabelValues(c.role).Inc()
		}
	}
	m.serve.ServeHTTP(w, r)
}
