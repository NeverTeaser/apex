package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type failingStepsFinishMeta struct {
	*testutil.MemMeta
	finishAttempts int
}

func (m *failingStepsFinishMeta) FinishRun(ctx context.Context, runID, status, runner, sessionID, content string, steps []domain.TranscriptStep, artifacts []protocol.ArtifactInfo, errMsg string) (bool, error) {
	m.finishAttempts++
	if len(steps) > 0 {
		return false, errors.New(`ERROR: unsupported Unicode escape sequence (SQLSTATE 22P05)`)
	}
	return m.MemMeta.FinishRun(ctx, runID, status, runner, sessionID, content, steps, artifacts, errMsg)
}

func TestCompleteRunDegradesWhenFinishRunRejectsSteps(t *testing.T) {
	meta := &failingStepsFinishMeta{MemMeta: testutil.NewMemMeta()}
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, &fakeAXClient{}, nil, nil, hub, nil, "").
		WithMetadataStore(meta)

	now := time.Now().UTC()
	run := domain.AgentRun{
		ID: "req-nul-degrade", Atespace: "default", TaskName: "oneagent-entry",
		SessionID: "sess-1", Prompt: "杭州客户 C0007", Status: "running", CreatedAt: now.Add(-2 * time.Second),
	}
	if err := meta.CreateRun(context.Background(), run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	zero := 0
	events := []domain.RunEventRecord{
		{Seq: 1, RunID: run.ID, EventType: protocol.EventToolCall, CreatedAt: now, Event: protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 1, Tool: "run_shell", ToolInput: `{"command":"head bin"}`}},
		{Seq: 2, RunID: run.ID, EventType: protocol.EventToolResult, CreatedAt: now, Event: protocol.BridgeEvent{Type: protocol.EventToolResult, Step: 1, Tool: "run_shell", Content: "ELF\x00bad", ExitCode: &zero}},
		{Seq: 3, RunID: run.ID, EventType: protocol.EventDelta, CreatedAt: now, Event: protocol.BridgeEvent{Type: protocol.EventDelta, Step: 2, Content: "最终回复正文"}},
		{Seq: 4, RunID: run.ID, EventType: protocol.EventDone, CreatedAt: now, Event: protocol.BridgeEvent{Type: protocol.EventDone, Step: 2, Meta: map[string]any{"input_tokens": 100, "output_tokens": 50}}},
	}
	updated, finalRun, err := svc.completeRun(context.Background(), &run, events, finishRunSpec{
		status: "completed", withMetrics: true, appendTranscript: true,
	})
	if err != nil || !updated || finalRun == nil {
		t.Fatalf("expected degraded completeRun success, got updated=%v err=%v", updated, err)
	}
	if meta.finishAttempts != 2 {
		t.Fatalf("expected 2 FinishRun attempts (initial + degraded), got %d", meta.finishAttempts)
	}
	saved, err := meta.GetRun(context.Background(), run.ID)
	if err != nil || saved == nil || saved.Status != "completed" || saved.Content != "最终回复正文" {
		t.Fatalf("unexpected persisted run after degraded finish: %+v err=%v", saved, err)
	}
	if saved.InputTokens != 100 || saved.OutputTokens != 50 {
		t.Fatalf("expected metrics preserved after degraded finish, got in=%d out=%d", saved.InputTokens, saved.OutputTokens)
	}
}

func TestCollabCallSubAgentPromotesHarnessTargetAgentID(t *testing.T) {
	meta := testutil.NewMemMeta()
	axFake := &fakeCollabAXClient{tasks: map[string]map[string]any{}}
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, nil, nil, hub, nil, "").
		WithMetadataStore(meta).
		WithHarnessEngine(harness.NewEngine(16, nil))

	ctx := context.Background()
	for _, a := range []domain.HarnessAgent{
		{ID: "ha-entry", Atespace: "default", Name: "oneagent-entry", CollabEnabled: true, CollabTargets: []string{"oneagent-vehicle"}},
		{ID: "ha-veh", Atespace: "default", Name: "oneagent-vehicle"},
		{ID: "ha-ins", Atespace: "default", Name: "customer-insight"},
	} {
		if _, err := meta.UpsertHarnessAgent(ctx, a); err != nil {
			t.Fatalf("UpsertHarnessAgent %s: %v", a.Name, err)
		}
	}

	_, err := svc.CallSubAgent(ctx, domain.CollabCallRequest{
		Atespace:      "default",
		CallerTask:    "oneagent-entry",
		TargetAgentID: "customer-insight",
		Prompt:        "查询客户 C0007",
	})
	if !errors.Is(err, domain.ErrForbidden) || !strings.Contains(err.Error(), "允许协作") {
		t.Fatalf("expected ErrForbidden allowlist error for unauthorized harness agent, got %v", err)
	}
}

func TestBuildTraceSpansMissingToolResultDoesNotShiftLaterSteps(t *testing.T) {
	base := time.Date(2026, 12, 23, 8, 46, 49, 0, time.UTC)
	end := base.Add(60 * time.Second)
	zero := 0
	run := domain.AgentRun{ID: "req-shift", Status: "completed", CreatedAt: base, FinishedAt: &end}
	events := []domain.RunEventRecord{
		// Step 4 has two run_shell calls, but only one tool_result persisted.
		{Seq: 1, EventType: protocol.EventToolCall, CreatedAt: base.Add(5 * time.Second), Event: protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 4, Tool: "run_shell", ToolInput: `{"command":"cmd-4a"}`}},
		{Seq: 2, EventType: protocol.EventToolCall, CreatedAt: base.Add(5*time.Second + 10*time.Millisecond), Event: protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 4, Tool: "run_shell", ToolInput: `{"command":"cmd-4b"}`}},
		{Seq: 3, EventType: protocol.EventToolResult, CreatedAt: base.Add(6 * time.Second), Event: protocol.BridgeEvent{Type: protocol.EventToolResult, Step: 4, Tool: "run_shell", Content: "out-4", ExitCode: &zero}},
		// Step 7 has its own run_shell call + result.
		{Seq: 4, EventType: protocol.EventToolCall, CreatedAt: base.Add(10 * time.Second), Event: protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 7, Tool: "run_shell", ToolInput: `{"command":"cmd-7"}`}},
		{Seq: 5, EventType: protocol.EventToolResult, CreatedAt: base.Add(11 * time.Second), Event: protocol.BridgeEvent{Type: protocol.EventToolResult, Step: 7, Tool: "run_shell", Content: "out-7", ExitCode: &zero}},
	}
	var toolSpans []domain.TraceSpan
	for _, sp := range buildTraceSpans(run, events, nil) {
		if sp.Kind == "tool_call" {
			toolSpans = append(toolSpans, sp)
		}
	}
	if len(toolSpans) != 3 {
		t.Fatalf("expected 3 tool spans, got %d", len(toolSpans))
	}
	if toolSpans[2].Step != 7 || toolSpans[2].Output != "out-7" || toolSpans[2].DurationMs != 1000 {
		t.Fatalf("step 7 span was shifted by missing step 4 result: %+v", toolSpans[2])
	}
	if toolSpans[1].Step != 4 || toolSpans[1].Output != "" {
		t.Fatalf("expected orphaned step 4b span to stay without step 7 output, got %+v", toolSpans[1])
	}
}
