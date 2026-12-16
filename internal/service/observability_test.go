package service

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestComputeRunMetricsAndCost(t *testing.T) {
	meta := testutil.NewMemMeta()
	meta.Models["deepseekv4"] = domain.ModelConfig{ID: "deepseekv4", ModelID: "deepseek-v4-flash", InputPricePer1M: 2.0, OutputPricePer1M: 8.0, PriceCurrency: "CNY"}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	base := time.Now().UTC().Add(-5 * time.Second)
	code0 := 0
	events := []domain.RunEventRecord{
		{RunID: "req-1", Seq: 1, EventType: protocol.EventThinking, Event: protocol.BridgeEvent{Type: protocol.EventThinking, Content: "hmm"}, CreatedAt: base.Add(350 * time.Millisecond)},
		{RunID: "req-1", Seq: 2, EventType: protocol.EventToolCall, Event: protocol.BridgeEvent{Type: protocol.EventToolCall, Tool: "bash", ToolInput: `{"command":"ls"}`}, CreatedAt: base.Add(600 * time.Millisecond)},
		{RunID: "req-1", Seq: 3, EventType: protocol.EventToolResult, Event: protocol.BridgeEvent{Type: protocol.EventToolResult, Tool: "bash", Content: "ok", ExitCode: &code0}, CreatedAt: base.Add(1100 * time.Millisecond)},
		{RunID: "req-1", Seq: 4, EventType: protocol.EventDelta, Event: protocol.BridgeEvent{Type: protocol.EventDelta, Content: "hello"}, CreatedAt: base.Add(1400 * time.Millisecond)},
		{RunID: "req-1", Seq: 5, EventType: protocol.EventDone, Event: protocol.BridgeEvent{Type: protocol.EventDone, Meta: map[string]any{"model": "deepseek-v4-flash", "input_tokens": float64(5000), "output_tokens": float64(1000)}}, CreatedAt: base.Add(2000 * time.Millisecond)},
	}
	m := svc.computeRunMetrics(context.Background(), &domain.AgentRun{ID: "req-1", Atespace: "default", TaskName: "agent-a", ModelConfigID: "deepseekv4", CreatedAt: base}, events)
	if m.FirstTokenMs != 350 || m.ToolCallCount != 1 || m.InputTokens != 5000 || m.OutputTokens != 1000 || math.Abs(m.EstimatedCost-0.018) > 1e-6 || m.CostCurrency != "CNY" {
		t.Fatalf("unexpected metrics: %+v", m)
	}
}

func TestGetRunTraceParentChildTreeAndSpans(t *testing.T) {
	meta := testutil.NewMemMeta()
	base := time.Now().UTC().Add(-10 * time.Second)
	fin1, fin2, code0 := base.Add(6*time.Second), base.Add(4*time.Second), 0
	meta.Runs["run-root"] = &domain.AgentRun{ID: "run-root", TraceID: "trc-demo", Atespace: "default", TaskName: "leader", Source: domain.RunSourceAPIInvoke, Status: "completed", InputTokens: 2000, OutputTokens: 500, EstimatedCost: 0.01, CostCurrency: "CNY", CreatedAt: base, FinishedAt: &fin1, DurationMs: 6000}
	meta.Runs["run-child"] = &domain.AgentRun{ID: "run-child", TraceID: "trc-demo", ParentRunID: "run-root", Atespace: "default", TaskName: "worker-1", Source: domain.RunSourceCollab, Status: "completed", InputTokens: 1000, OutputTokens: 300, EstimatedCost: 0.005, CostCurrency: "CNY", CreatedAt: base.Add(time.Second), FinishedAt: &fin2, DurationMs: 3000}
	meta.Events["run-root"] = []domain.RunEventRecord{
		{RunID: "run-root", Seq: 1, EventType: protocol.EventToolCall, Event: protocol.BridgeEvent{Type: protocol.EventToolCall, Tool: "hub_call_agent", ToolInput: `{"prompt":"check"}`}, CreatedAt: base.Add(500 * time.Millisecond)},
		{RunID: "run-root", Seq: 2, EventType: protocol.EventToolResult, Event: protocol.BridgeEvent{Type: protocol.EventToolResult, Tool: "hub_call_agent", Content: "done", ExitCode: &code0}, CreatedAt: base.Add(4500 * time.Millisecond)},
		{RunID: "run-root", Seq: 3, EventType: protocol.EventDelta, Event: protocol.BridgeEvent{Type: protocol.EventDelta, Content: "summary"}, CreatedAt: base.Add(5000 * time.Millisecond)},
	}
	meta.Deliveries = []domain.WebhookDelivery{{ID: "dlv-1", TenantID: "default", RunID: "run-root", Event: domain.WebhookEventCompleted, URL: "https://example.com/hook", Status: "succeeded", HTTPStatus: 200, DurationMs: 120, CreatedAt: fin1.Add(150 * time.Millisecond)}}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	detail, err := svc.GetRunTrace(context.Background(), "run-child")
	if err != nil || detail.TraceID != "trc-demo" || detail.FocusRunID != "run-child" || detail.Root.Run.ID != "run-root" || len(detail.Root.Children) != 1 || detail.Root.Children[0].Run.ID != "run-child" || detail.TotalTokens != 3800 || math.Abs(detail.EstimatedCost-0.015) > 1e-6 {
		t.Fatalf("unexpected trace detail: %+v err=%v", detail, err)
	}
	kinds := map[string]bool{}
	for _, sp := range detail.Root.Spans {
		kinds[sp.Kind] = true
		if sp.Kind == "tool_call" && sp.DurationMs != 4000 {
			t.Fatalf("tool_call dur=%d want 4000", sp.DurationMs)
		}
	}
	for _, want := range []string{"queue", "tool_call", "response", "webhook"} {
		if !kinds[want] {
			t.Fatalf("missing span %q", want)
		}
	}
}

type sessionListStore struct {
	MetadataStore
	rows []domain.GlobalSessionSummary
}

func (s sessionListStore) ListGlobalSessions(_ context.Context, _, _, _, _, _ string, limit, offset int) ([]domain.GlobalSessionSummary, error) {
	return append([]domain.GlobalSessionSummary(nil), s.rows[offset:offset+limit]...), nil
}

func TestGlobalSessionsResumeOnlyOriginalCaller(t *testing.T) {
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{AuthType: "session", User: domain.User{ID: "one", Role: "admin"}})
	other := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{AuthType: "session", User: domain.User{ID: "two", Role: "admin"}})
	_, ownID, err1 := MapSmartAgentSessionID(ctx, "app", "review_12345678_notes")
	_, otherID, err2 := MapSmartAgentSessionID(other, "app", "review_12345678_notes")
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	store := sessionListStore{rows: []domain.GlobalSessionSummary{
		{SessionID: "skip"}, {TaskName: "host", SmartAgentID: "app", SessionID: ownID},
		{TaskName: "host", SmartAgentID: "app", SessionID: otherID}, {TaskName: "other", SessionID: "default"},
	}}
	rows, err := NewHubService(config.Config{}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(store).ListGlobalSessions(ctx, "default", "", "", "", "", 3, 1)
	if err != nil || len(rows) != 3 || rows[0].SessionID != ownID || rows[0].AgentSessionID != "review_12345678_notes" || rows[1].AgentSessionID != "" || rows[2].AgentSessionID != "" {
		t.Fatalf("unexpected mapped sessions: %+v err=%v", rows, err)
	}
}
