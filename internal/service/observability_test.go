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

func (s sessionListStore) ListGlobalSessions(_ context.Context, _, _, _, _ string, limit, offset int) ([]domain.GlobalSessionSummary, error) {
	return append([]domain.GlobalSessionSummary(nil), s.rows[offset:offset+limit]...), nil
}

func TestRootOnlyRunsAndGlobalSessionsExcludeSubAgents(t *testing.T) {
	meta := testutil.NewMemMeta()
	now := time.Now().UTC()
	meta.Runs["run-root"] = &domain.AgentRun{ID: "run-root", TraceID: "trc-1", Atespace: "default", TaskName: "leader", SessionID: "s1", Source: domain.RunSourceAPIInvoke, Status: "completed", CreatedAt: now}
	meta.Runs["run-child"] = &domain.AgentRun{ID: "run-child", TraceID: "trc-1", ParentRunID: "run-root", Atespace: "default", TaskName: "worker", SessionID: "default", Source: domain.RunSourceCollab, Status: "completed", CreatedAt: now.Add(time.Second)}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	rootOnly, err := svc.ListRuns(context.Background(), domain.RunFilter{Atespace: "default", RootOnly: true, Limit: 20})
	if err != nil || len(rootOnly.Runs) != 1 || rootOnly.Runs[0].ID != "run-root" {
		t.Fatalf("expected only root run, got %+v err=%v", rootOnly, err)
	}
	collabOnly, err := svc.ListRuns(context.Background(), domain.RunFilter{Atespace: "default", Source: domain.RunSourceCollab, RootOnly: true, Limit: 20})
	if err != nil || len(collabOnly.Runs) != 1 || collabOnly.Runs[0].ID != "run-child" {
		t.Fatalf("expected explicit collab source to remain queryable, got %+v err=%v", collabOnly, err)
	}
	store := sessionListStore{rows: []domain.GlobalSessionSummary{
		{TaskName: "leader", SessionID: "s1", Sources: []string{domain.RunSourceAPIInvoke}},
		{TaskName: "worker", SessionID: "default", Sources: []string{domain.RunSourceCollab}},
	}}
	sessSvc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(store)
	sessions, err := sessSvc.ListGlobalSessions(context.Background(), "default", "", "", "", 2, 0)
	if err != nil || len(sessions) != 1 || sessions[0].TaskName != "leader" {
		t.Fatalf("expected collab-only session excluded, got %+v err=%v", sessions, err)
	}
}

func TestGetRunTraceMergesLiveSubAgentStreamAndNotifiesParent(t *testing.T) {
	meta := testutil.NewMemMeta()
	hub := NewSessionHub()
	now := time.Now().UTC().Add(-2 * time.Second)
	meta.Runs["run-parent"] = &domain.AgentRun{ID: "run-parent", TraceID: "trc-live", Atespace: "default", TaskName: "leader", SessionID: "s1", Source: domain.RunSourceAPIInvoke, Status: "running", CreatedAt: now}
	meta.Runs["run-sub"] = &domain.AgentRun{ID: "run-sub", TraceID: "trc-live", ParentRunID: "run-parent", Atespace: "default", TaskName: "worker-alpha", SessionID: "default", Source: domain.RunSourceCollab, Status: "running", CreatedAt: now.Add(500 * time.Millisecond)}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, hub, nil, "").WithMetadataStore(meta)

	// Populate live activeTurnCache for the running sub-agent.
	tb := NewTurnBuilder("builtin-react")
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventThinking, Step: 1, Content: "正在分析架构亮点"})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventDelta, Step: 1, Content: "实时输出：控制面无状态设计"})
	svc.activeTurnCache.Set("run-sub", &cachedRunTurn{createdUnix: now.UnixNano(), lastActivity: time.Now().UTC(), tb: tb}, 5*time.Minute)

	trace, err := svc.GetRunTrace(context.Background(), "run-parent")
	if err != nil || len(trace.Root.Children) != 1 {
		t.Fatalf("unexpected live trace: %+v err=%v", trace, err)
	}
	sub := trace.Root.Children[0]
	if sub.Run.Content != "实时输出：控制面无状态设计" || sub.Run.DurationMs <= 0 {
		t.Fatalf("expected live sub-agent content and duration, got %+v", sub.Run)
	}
	hasLiveResp := false
	for _, sp := range sub.Spans {
		if sp.Kind == "response" && sp.Status == "running" {
			hasLiveResp = true
		}
	}
	if !hasLiveResp {
		t.Fatalf("expected live running response span, got %+v", sub.Spans)
	}

	// Verify notifyParentSubAgentStarted publishes child_run_id on parent stream.
	ch, unsub := hub.SubscribeRun("run-parent")
	defer unsub()
	svc.notifyParentSubAgentStarted("default", "run-parent", "run-sub", "worker-alpha", "", "", "")
	select {
	case rec := <-ch:
		if rec.Event.Phase != "subagent_start" || rec.Event.Meta["child_run_id"] != "run-sub" {
			t.Fatalf("unexpected subagent_start event: %+v", rec.Event)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subagent_start event on parent run stream")
	}
}
