package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type (
	traceIDCtxKey struct{}
	PortalMetrics struct {
		startedAt                                                  time.Time
		totalRequests, errorRequests, activeStreams, totalDuration atomic.Int64
	}
	PortalMetricsSnapshot struct {
		TotalRequests int64 `json:"total_requests"`
		ErrorRequests int64 `json:"error_requests"`
		ActiveStreams int64 `json:"active_streams"`
		AvgLatencyMs  int64 `json:"avg_latency_ms"`
		UptimeSeconds int64 `json:"uptime_seconds"`
	}
	statusRecorder struct {
		http.ResponseWriter
		status int
	}
)

func (sr *statusRecorder) Unwrap() http.ResponseWriter { return sr.ResponseWriter }
func (sr *statusRecorder) Flush()                      { _ = http.NewResponseController(sr.ResponseWriter).Flush() }
func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}
func hdrID(r *http.Request, h, p string) string {
	return cmp.Or(strings.TrimSpace(r.Header.Get(h)), p+"-"+rand.Text()[:12])
}
func (m *PortalMetrics) Snapshot() PortalMetricsSnapshot {
	if m == nil {
		return PortalMetricsSnapshot{}
	}
	tot := m.totalRequests.Load()
	return PortalMetricsSnapshot{tot, m.errorRequests.Load(), m.activeStreams.Load(), m.totalDuration.Load() / max(tot, 1), int64(time.Since(m.startedAt).Seconds())}
}
func (s *Server) withObservability(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID, traceID := hdrID(r, "X-Request-ID", "prt"), hdrID(r, "X-Trace-Id", "trc")
		w.Header().Set("X-Request-ID", reqID)
		w.Header().Set("X-Trace-Id", traceID)
		r = r.WithContext(context.WithValue(r.Context(), traceIDCtxKey{}, traceID))
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/chat") {
			s.metrics.activeStreams.Add(1)
			defer s.metrics.activeStreams.Add(-1)
		}
		rec, start := &statusRecorder{w, 200}, time.Now()
		defer func() {
			if pv := recover(); pv != nil {
				s.logger.Error("portal http panic recovered", "req_id", reqID, "trace_id", traceID, "method", r.Method, "path", r.URL.Path, "panic", pv)
				writeJSON(rec, 500, M{"error": "服务内部错误，请稍后重试"})
			}
			dur := time.Since(start).Milliseconds()
			if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/portal/api/") {
				s.metrics.totalRequests.Add(1)
				s.metrics.totalDuration.Add(dur)
				s.metrics.errorRequests.Add(map[bool]int64{true: 1}[rec.status >= 400])
			}
			if r.URL.Path != "/healthz" && r.URL.Path != "/portal/healthz" {
				s.logger.Log(r.Context(), map[int]slog.Level{4: slog.LevelWarn, 5: slog.LevelError}[rec.status/100], "portal http request", "req_id", reqID, "trace_id", traceID, "method", r.Method, "path", r.URL.Path, "status", rec.status, "duration_ms", dur)
			}
		}()
		next.ServeHTTP(rec, r)
	})
}
