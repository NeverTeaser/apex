package service

import (
	"fmt"
	"io"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

type promHistogram struct {
	bounds []float64
	counts []atomic.Uint64
	sumNs  atomic.Uint64 // total duration in nanoseconds
	count  atomic.Uint64
}

func newPromHistogram(bounds []float64) *promHistogram {
	return &promHistogram{
		bounds: bounds,
		counts: make([]atomic.Uint64, len(bounds)),
	}
}

func (h *promHistogram) ObserveSeconds(sec float64) {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		sec = 0
	}
	h.count.Add(1)
	h.sumNs.Add(uint64(sec * 1e9))
	for i, b := range h.bounds {
		if sec <= b {
			h.counts[i].Add(1)
		}
	}
}

func (h *promHistogram) WritePrometheus(w io.Writer, name, help string) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s histogram\n", name, help, name)
	for i, b := range h.bounds {
		fmt.Fprintf(w, "%s_bucket{le=\"%g\"} %d\n", name, b, h.counts[i].Load())
	}
	cnt := h.count.Load()
	fmt.Fprintf(w, "%s_bucket{le=\"+Inf\"} %d\n", name, cnt)
	fmt.Fprintf(w, "%s_sum %.6f\n", name, float64(h.sumNs.Load())/1e9)
	fmt.Fprintf(w, "%s_count %d\n", name, cnt)
}

type httpMetricKey struct {
	method      string
	routeGroup  string
	statusClass string
}

type runMetricKey struct {
	status string
	source string
}

// Metrics collects lightweight lock-minimal Prometheus metrics for Apex Hub.
type Metrics struct {
	mu           sync.RWMutex
	httpReqs     map[httpMetricKey]*atomic.Uint64
	runsByStatus map[runMetricKey]*atomic.Uint64

	httpDur  *promHistogram
	runDur   *promHistogram
	runTTFT  *promHistogram
	inTok    atomic.Uint64
	outTok   atomic.Uint64
	whOK     atomic.Uint64
	whFail   atomic.Uint64
	rlHits   atomic.Uint64
	qRejects atomic.Uint64
	otlpOK   atomic.Uint64
	otlpFail atomic.Uint64
}

func NewMetrics() *Metrics {
	return &Metrics{
		httpReqs:     map[httpMetricKey]*atomic.Uint64{},
		runsByStatus: map[runMetricKey]*atomic.Uint64{},
		httpDur:      newPromHistogram([]float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}),
		runDur:       newPromHistogram([]float64{0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300}),
		runTTFT:      newPromHistogram([]float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}),
	}
}

func classifyRouteGroup(path string) string {
	switch {
	case path == "/healthz" || path == "/metrics":
		return path
	case strings.HasPrefix(path, "/api/v1/tasks"):
		return "/api/v1/tasks"
	case strings.HasPrefix(path, "/api/v1/agents"):
		return "/api/v1/agents"
	case strings.HasPrefix(path, "/api/v1/runs"):
		return "/api/v1/runs"
	case strings.HasPrefix(path, "/api/v1/auth"), strings.HasPrefix(path, "/api/v1/users"), strings.HasPrefix(path, "/api/v1/api-keys"):
		return "/api/v1/auth"
	case strings.HasPrefix(path, "/api/v1/tenants"):
		return "/api/v1/tenants"
	case strings.HasPrefix(path, "/api/v1/webhooks"):
		return "/api/v1/webhooks"
	case strings.HasPrefix(path, "/api/v1/"):
		return "/api/v1/other"
	case strings.HasPrefix(path, "/a2a/"):
		return "/a2a"
	case strings.HasPrefix(path, "/v1/"):
		return "/v1"
	case strings.HasPrefix(path, "/internal/"):
		return "/internal"
	default:
		return "/other"
	}
}

func statusClassOf(code int) string {
	switch {
	case code >= 500:
		return "5xx"
	case code >= 400:
		return "4xx"
	case code >= 300:
		return "3xx"
	case code >= 200:
		return "2xx"
	default:
		return "1xx"
	}
}

func (m *Metrics) ObserveHTTP(method, path string, status int, dur time.Duration) {
	if m == nil {
		return
	}
	k := httpMetricKey{method: method, routeGroup: classifyRouteGroup(path), statusClass: statusClassOf(status)}
	m.mu.RLock()
	c := m.httpReqs[k]
	m.mu.RUnlock()
	if c == nil {
		m.mu.Lock()
		c = m.httpReqs[k]
		if c == nil {
			c = &atomic.Uint64{}
			m.httpReqs[k] = c
		}
		m.mu.Unlock()
	}
	c.Add(1)
	m.httpDur.ObserveSeconds(dur.Seconds())
}

func (m *Metrics) ObserveRun(run *domain.AgentRun) {
	if m == nil || run == nil {
		return
	}
	k := runMetricKey{status: defaultStr(run.Status, "unknown"), source: defaultStr(run.Source, "unknown")}
	m.mu.RLock()
	c := m.runsByStatus[k]
	m.mu.RUnlock()
	if c == nil {
		m.mu.Lock()
		c = m.runsByStatus[k]
		if c == nil {
			c = &atomic.Uint64{}
			m.runsByStatus[k] = c
		}
		m.mu.Unlock()
	}
	c.Add(1)
	if run.DurationMs > 0 {
		m.runDur.ObserveSeconds(float64(run.DurationMs) / 1000.0)
	}
	if run.FirstTokenMs > 0 {
		m.runTTFT.ObserveSeconds(float64(run.FirstTokenMs) / 1000.0)
	}
	if run.InputTokens > 0 {
		m.inTok.Add(uint64(run.InputTokens))
	}
	if run.OutputTokens > 0 {
		m.outTok.Add(uint64(run.OutputTokens))
	}
}

func (m *Metrics) ObserveWebhook(succeeded bool) {
	if m == nil {
		return
	}
	if succeeded {
		m.whOK.Add(1)
	} else {
		m.whFail.Add(1)
	}
}

func (m *Metrics) IncRateLimited() {
	if m != nil {
		m.rlHits.Add(1)
	}
}

func (m *Metrics) IncQuotaRejected() {
	if m != nil {
		m.qRejects.Add(1)
	}
}

func (m *Metrics) ObserveOTLPExport(succeeded bool) {
	if m == nil {
		return
	}
	if succeeded {
		m.otlpOK.Add(1)
	} else {
		m.otlpFail.Add(1)
	}
}

func promEscape(v string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
}

// WritePrometheus writes all collected metrics in Prometheus 0.0.4 text exposition format.
func (m *Metrics) WritePrometheus(w io.Writer, hub *SessionHub) {
	bridgesOnline, runsActive := 0, 0
	if hub != nil {
		bridgesOnline = hub.OnlineBridgeCount()
		runsActive = hub.TotalActiveRuns()
	}

	fmt.Fprintf(w, "# HELP apex_bridges_online Number of connected sandbox agent bridges.\n# TYPE apex_bridges_online gauge\napex_bridges_online %d\n", bridgesOnline)
	fmt.Fprintf(w, "# HELP apex_runs_active Number of currently active agent runs.\n# TYPE apex_runs_active gauge\napex_runs_active %d\n", runsActive)

	m.mu.RLock()
	httpKeys := make([]httpMetricKey, 0, len(m.httpReqs))
	for k := range m.httpReqs {
		httpKeys = append(httpKeys, k)
	}
	runKeys := make([]runMetricKey, 0, len(m.runsByStatus))
	for k := range m.runsByStatus {
		runKeys = append(runKeys, k)
	}
	m.mu.RUnlock()

	slices.SortFunc(httpKeys, func(a, b httpMetricKey) int {
		if a.routeGroup != b.routeGroup {
			return strings.Compare(a.routeGroup, b.routeGroup)
		}
		if a.method != b.method {
			return strings.Compare(a.method, b.method)
		}
		return strings.Compare(a.statusClass, b.statusClass)
	})
	fmt.Fprint(w, "# HELP apex_http_requests_total Total HTTP requests handled by Apex Hub.\n# TYPE apex_http_requests_total counter\n")
	m.mu.RLock()
	for _, k := range httpKeys {
		fmt.Fprintf(w, "apex_http_requests_total{method=\"%s\",route_group=\"%s\",status_class=\"%s\"} %d\n",
			promEscape(k.method), promEscape(k.routeGroup), promEscape(k.statusClass), m.httpReqs[k].Load())
	}
	m.mu.RUnlock()
	m.httpDur.WritePrometheus(w, "apex_http_request_duration_seconds", "HTTP request latency in seconds.")

	slices.SortFunc(runKeys, func(a, b runMetricKey) int {
		if a.status != b.status {
			return strings.Compare(a.status, b.status)
		}
		return strings.Compare(a.source, b.source)
	})
	fmt.Fprint(w, "# HELP apex_runs_total Completed/failed/canceled agent runs.\n# TYPE apex_runs_total counter\n")
	m.mu.RLock()
	for _, k := range runKeys {
		fmt.Fprintf(w, "apex_runs_total{status=\"%s\",source=\"%s\"} %d\n",
			promEscape(k.status), promEscape(k.source), m.runsByStatus[k].Load())
	}
	m.mu.RUnlock()
	m.runDur.WritePrometheus(w, "apex_run_duration_seconds", "Agent run total duration in seconds.")
	m.runTTFT.WritePrometheus(w, "apex_run_ttft_seconds", "Agent run time-to-first-token in seconds.")

	fmt.Fprintf(w, "# HELP apex_tokens_total Cumulative LLM tokens consumed by agent runs.\n# TYPE apex_tokens_total counter\napex_tokens_total{kind=\"input\"} %d\napex_tokens_total{kind=\"output\"} %d\n", m.inTok.Load(), m.outTok.Load())
	fmt.Fprintf(w, "# HELP apex_webhooks_total Webhook delivery attempts by terminal status.\n# TYPE apex_webhooks_total counter\napex_webhooks_total{status=\"succeeded\"} %d\napex_webhooks_total{status=\"failed\"} %d\n", m.whOK.Load(), m.whFail.Load())
	fmt.Fprintf(w, "# HELP apex_rate_limited_total Total requests rejected by tenant RPM rate limiter.\n# TYPE apex_rate_limited_total counter\napex_rate_limited_total %d\n", m.rlHits.Load())
	fmt.Fprintf(w, "# HELP apex_quota_rejected_total Total runs or tasks rejected by tenant concurrency/cost quotas.\n# TYPE apex_quota_rejected_total counter\napex_quota_rejected_total %d\n", m.qRejects.Load())
	fmt.Fprintf(w, "# HELP apex_otlp_exports_total OTLP/HTTP trace export batches.\n# TYPE apex_otlp_exports_total counter\napex_otlp_exports_total{status=\"succeeded\"} %d\napex_otlp_exports_total{status=\"failed\"} %d\n", m.otlpOK.Load(), m.otlpFail.Load())

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Fprintf(w, "# HELP go_goroutines Number of goroutines that currently exist.\n# TYPE go_goroutines gauge\ngo_goroutines %d\n", runtime.NumGoroutine())
	fmt.Fprintf(w, "# HELP go_memstats_alloc_bytes Number of bytes allocated and still in use.\n# TYPE go_memstats_alloc_bytes gauge\ngo_memstats_alloc_bytes %d\n", ms.Alloc)
	fmt.Fprintf(w, "# HELP go_memstats_sys_bytes Number of bytes obtained from system.\n# TYPE go_memstats_sys_bytes gauge\ngo_memstats_sys_bytes %d\n", ms.Sys)
	fmt.Fprintf(w, "# HELP go_gc_completed_cycles_total Total number of completed GC cycles.\n# TYPE go_gc_completed_cycles_total counter\ngo_gc_completed_cycles_total %d\n", ms.NumGC)
}
