package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestPrometheusMetricsOutput(t *testing.T) {
	hub := NewSessionHub()
	_, unreg := hub.RegisterBridge("default", "t1", "builtin-react")
	defer unreg()

	m := NewMetrics()
	m.ObserveHTTP("POST", "/api/v1/tasks/t1/invoke", 200, 120*time.Millisecond)
	m.ObserveHTTP("GET", "/api/v1/runs/req-123", 404, 5*time.Millisecond)
	m.ObserveRun(&domain.AgentRun{
		Status: "completed", Source: domain.RunSourceAPIInvoke,
		DurationMs: 1500, FirstTokenMs: 250, InputTokens: 120, OutputTokens: 80,
	})
	m.ObserveWebhook(true)
	m.ObserveWebhook(false)
	m.IncRateLimited()
	m.IncQuotaRejected()

	var buf bytes.Buffer
	m.WritePrometheus(&buf, hub)
	out := buf.String()

	for _, want := range []string{
		"apex_bridges_online 1",
		"apex_runs_active 0",
		`apex_http_requests_total{method="POST",route_group="/api/v1/tasks",status_class="2xx"} 1`,
		`apex_http_requests_total{method="GET",route_group="/api/v1/runs",status_class="4xx"} 1`,
		`apex_runs_total{status="completed",source="api_invoke"} 1`,
		`apex_tokens_total{kind="input"} 120`,
		`apex_tokens_total{kind="output"} 80`,
		`apex_webhooks_total{status="succeeded"} 1`,
		`apex_webhooks_total{status="failed"} 1`,
		"apex_rate_limited_total 1",
		"apex_quota_rejected_total 1",
		"apex_run_duration_seconds_count 1",
		"apex_run_ttft_seconds_count 1",
		"go_goroutines ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("prometheus output missing %q\nfull output:\n%s", want, out)
		}
	}
}

func TestOTLPTraceExporterSendsSpansAndDrainsOnShutdown(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	var received atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("X-OTel-Key")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		received.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := config.Config{
		DefaultAtespace: "default",
		OTLPEndpoint:    srv.URL,
		OTLPServiceName: "apex-test",
		OTLPHeaders:     "X-OTel-Key=secret-token",
	}
	svc := NewHubService(cfg, testutil.NewMemAX(), nil, nil, NewSessionHub(), nil, "")

	now := time.Now().UTC()
	fin := now.Add(500 * time.Millisecond)
	run := &domain.AgentRun{
		ID: "run-child", TraceID: "trace-root-1", ParentRunID: "run-parent",
		Atespace: "default", TaskName: "coder", Runner: "builtin-react",
		Source: domain.RunSourceAPIInvoke, Status: "completed", Model: "gpt-4o",
		DurationMs: 500, InputTokens: 50, OutputTokens: 25,
		CreatedAt: now, FinishedAt: &fin,
	}
	events := []domain.RunEventRecord{
		{Seq: 1, RunID: "run-child", EventType: protocol.EventToolCall, Event: protocol.BridgeEvent{Type: protocol.EventToolCall, Tool: "read_file", Timestamp: now.Add(50 * time.Millisecond)}, CreatedAt: now.Add(50 * time.Millisecond)},
		{Seq: 2, RunID: "run-child", EventType: protocol.EventToolResult, Event: protocol.BridgeEvent{Type: protocol.EventToolResult, Tool: "read_file", Timestamp: now.Add(200 * time.Millisecond)}, CreatedAt: now.Add(200 * time.Millisecond)},
		{Seq: 3, RunID: "run-child", EventType: protocol.EventDelta, Event: protocol.BridgeEvent{Type: protocol.EventDelta, Content: "done", Timestamp: now.Add(300 * time.Millisecond)}, CreatedAt: now.Add(300 * time.Millisecond)},
	}

	svc.ExportRunOTLPAsync(run, events)
	shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := svc.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	if received.Load() != 1 || gotPath != "/v1/traces" || gotAuth != "secret-token" {
		t.Fatalf("unexpected OTLP request: count=%d path=%q auth=%q", received.Load(), gotPath, gotAuth)
	}
	rs, _ := gotBody["resourceSpans"].([]any)
	if len(rs) != 1 {
		t.Fatalf("expected 1 resourceSpan, got %v", gotBody)
	}
	ss, _ := rs[0].(map[string]any)["scopeSpans"].([]any)
	spans, _ := ss[0].(map[string]any)["spans"].([]any)
	if len(spans) < 2 {
		t.Fatalf("expected root + child spans, got %d", len(spans))
	}
	root := spans[0].(map[string]any)
	if root["parentSpanId"] == "" || root["traceId"] == "" {
		t.Fatalf("expected traceId and parentSpanId set on child run root span: %+v", root)
	}
}
