package telemetry

import (
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var defaultMetrics atomic.Pointer[Metrics]

// Metrics bundles low-cardinality Prometheus collectors registered into an
// isolated registry so gateway metrics never collide with global registries.
type Metrics struct {
	registry *prometheus.Registry

	HTTPRequestsTotal            *prometheus.CounterVec
	HTTPRequestDurationSeconds   *prometheus.HistogramVec
	HTTPInflightRequests         prometheus.Gauge
	SandboxAcquireDuration       *prometheus.HistogramVec
	SandboxTerminationsTotal     *prometheus.CounterVec
	SandboxReaperActionsTotal    *prometheus.CounterVec
	RunnerControlRequestsTotal   *prometheus.CounterVec
	RunnerControlDurationSeconds *prometheus.HistogramVec
}

// NewMetrics constructs Metrics registered into a fresh, isolated Registry.
func NewMetrics() *Metrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	m := &Metrics{
		registry: reg,
		HTTPRequestsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "buddy_http_requests_total",
			Help: "Total HTTP requests handled, labeled by method, route template, and status code.",
		}, []string{"method", "route", "code"}),
		HTTPRequestDurationSeconds: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "buddy_http_request_duration_seconds",
			Help:    "HTTP request duration in seconds.",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 60, 180},
		}, []string{"method", "route", "code"}),
		HTTPInflightRequests: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "buddy_http_inflight_requests",
			Help: "Number of HTTP requests currently in flight.",
		}),
		SandboxAcquireDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "buddy_sandbox_acquire_duration_seconds",
			Help:    "Sandbox acquisition latency in seconds by mode.",
			Buckets: []float64{.05, .1, .25, .5, 1, 2.5, 5, 10, 20, 30, 60},
		}, []string{"mode"}),
		SandboxTerminationsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "buddy_sandbox_terminations_total",
			Help: "Observed unexpected sandbox container terminations by reason and exit code.",
		}, []string{"reason", "exit_code"}),
		SandboxReaperActionsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "buddy_sandbox_reaper_actions_total",
			Help: "Sandbox cleanup actions executed by action and result.",
		}, []string{"action", "result"}),
		RunnerControlRequestsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "buddy_runner_control_requests_total",
			Help: "Direct runner control channel requests by endpoint and result.",
		}, []string{"endpoint", "result"}),
		RunnerControlDurationSeconds: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "buddy_runner_control_duration_seconds",
			Help:    "Direct runner control channel request duration in seconds.",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
		}, []string{"endpoint"}),
	}
	reg.MustRegister(
		m.HTTPRequestsTotal,
		m.HTTPRequestDurationSeconds,
		m.HTTPInflightRequests,
		m.SandboxAcquireDuration,
		m.SandboxTerminationsTotal,
		m.SandboxReaperActionsTotal,
		m.RunnerControlRequestsTotal,
		m.RunnerControlDurationSeconds,
	)
	return m
}

// SetDefaultMetrics installs m as the process-wide metrics recorder.
func SetDefaultMetrics(m *Metrics) {
	defaultMetrics.Store(m)
}

// Registry returns the underlying isolated Prometheus registry.
func (m *Metrics) Registry() *prometheus.Registry {
	return m.registry
}

// Handler returns the HTTP scrape handler for this registry.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

func normalizeHTTPMethod(method string) string {
	switch method {
	case http.MethodGet,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
		http.MethodHead,
		http.MethodOptions,
		http.MethodConnect:
		return method
	default:
		return "OTHER"
	}
}

// HTTPMiddleware records request count, duration, and inflight gauge using
// route-template and HTTP-method normalization to avoid high-cardinality labels.
func (m *Metrics) HTTPMiddleware(routePattern RoutePatternFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if SkipHealthAndMetrics(r) {
				next.ServeHTTP(w, r)
				return
			}
			m.HTTPInflightRequests.Inc()
			defer m.HTTPInflightRequests.Dec()

			start := time.Now()
			rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)

			method := normalizeHTTPMethod(r.Method)
			route := resolveRoutePattern(r, routePattern)
			code := strconv.Itoa(rec.status)
			m.HTTPRequestsTotal.WithLabelValues(method, route, code).Inc()
			m.HTTPRequestDurationSeconds.WithLabelValues(method, route, code).Observe(time.Since(start).Seconds())
		})
	}
}

// RecordReaperAction increments buddy_sandbox_reaper_actions_total if default metrics are installed.
func RecordReaperAction(action, result string) {
	if m := defaultMetrics.Load(); m != nil {
		m.SandboxReaperActionsTotal.WithLabelValues(action, result).Inc()
	}
}

// RecordSandboxTermination increments buddy_sandbox_terminations_total if default metrics are installed.
func RecordSandboxTermination(reason string, exitCode int32) {
	if m := defaultMetrics.Load(); m != nil {
		if reason == "" {
			reason = "unknown"
		}
		m.SandboxTerminationsTotal.WithLabelValues(reason, strconv.Itoa(int(exitCode))).Inc()
	}
}

// RecordRunnerControl records a direct runner control call outcome and duration.
func RecordRunnerControl(endpoint string, d time.Duration, err error) {
	if m := defaultMetrics.Load(); m != nil {
		result := "ok"
		if err != nil {
			result = "error"
		}
		m.RunnerControlRequestsTotal.WithLabelValues(endpoint, result).Inc()
		m.RunnerControlDurationSeconds.WithLabelValues(endpoint).Observe(d.Seconds())
	}
}
