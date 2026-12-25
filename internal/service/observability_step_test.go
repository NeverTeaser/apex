package service

import (
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestSessionReasoningEffortAndDownlinkEnrichment(t *testing.T) {
	ax, meta, hub := testutil.NewMemAX(), testutil.NewMemMeta(), NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, hub, nil, "").WithMetadataStore(meta)
	ctx := domain.WithAuthPrincipal(t.Context(), domain.AuthPrincipal{User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}})
	_, _ = ax.CreateTask(ctx, map[string]any{"metadata": map[string]any{"name": "eff-bot", "atespace": "default"}})

	sess, err := svc.CreateTaskSessionWithConfig(ctx, "default", "eff-bot", domain.CreateSessionRequest{
		SessionID:       "sess-eff",
		Title:           "Low Effort Session",
		ReasoningEffort: "LOW",
	})
	if err != nil || sess.ReasoningEffort != "low" {
		t.Fatalf("expected session reasoning_effort=low, got %+v err=%v", sess, err)
	}
	if _, err := svc.CreateTaskSessionWithConfig(ctx, "default", "eff-bot", domain.CreateSessionRequest{
		SessionID:       "sess-bad",
		ReasoningEffort: "turbo",
	}); err == nil {
		t.Fatal("expected invalid session reasoning_effort to fail")
	}

	dlInherit := protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, SessionID: "sess-eff"}
	svc.EnrichDownlinkForSession(ctx, "default", "eff-bot", "sess-eff", &dlInherit)
	if dlInherit.ReasoningEffort != "low" {
		t.Fatalf("expected downlink to inherit session reasoning_effort=low, got %q", dlInherit.ReasoningEffort)
	}

	dlOverride := protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, SessionID: "sess-eff", ReasoningEffort: "none"}
	svc.EnrichDownlinkForSession(ctx, "default", "eff-bot", "sess-eff", &dlOverride)
	if dlOverride.ReasoningEffort != "none" {
		t.Fatalf("expected request reasoning_effort=none to take precedence over session low, got %q", dlOverride.ReasoningEffort)
	}
}

func TestBuildTraceSpansLLMStepAndSandboxBoot(t *testing.T) {
	t0 := time.Now().UTC().Add(-5 * time.Second)
	exit0 := 0
	run := domain.AgentRun{
		ID:        "run-trace-1",
		Atespace:  "default",
		TaskName:  "sku-bot",
		Status:    "completed",
		CreatedAt: t0,
	}
	events := []domain.RunEventRecord{
		{
			Seq: 1, EventType: protocol.EventStatus, CreatedAt: t0.Add(1200 * time.Millisecond),
			Event: protocol.BridgeEvent{
				Type: protocol.EventStatus, Step: 1, Phase: "llm_step", Summary: "第 1 步 · 决策调用 1 个工具", DurationMs: 1180,
				Meta: map[string]any{"persist": true, "start_at": t0.Add(20 * time.Millisecond).Format(time.RFC3339Nano), "input_tokens": 500, "output_tokens": 40, "thinking_chars": 0, "tool_calls": 1},
			},
		},
		{
			Seq: 2, EventType: protocol.EventStatus, CreatedAt: t0.Add(2000 * time.Millisecond),
			Event: protocol.BridgeEvent{
				Type: protocol.EventStatus, Step: 1, Phase: "sandbox_boot", Summary: "执行环境就绪", DurationMs: 750,
				Meta: map[string]any{"persist": true, "start_at": t0.Add(1250 * time.Millisecond).Format(time.RFC3339Nano), "sandbox_task": "sb-1"},
			},
		},
		{
			Seq: 3, EventType: protocol.EventToolCall, CreatedAt: t0.Add(2050 * time.Millisecond),
			Event: protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 1, Tool: "run_shell", ToolInput: `{"command":"echo 1"}`},
		},
		{
			Seq: 4, EventType: protocol.EventToolResult, CreatedAt: t0.Add(2400 * time.Millisecond),
			Event: protocol.BridgeEvent{Type: protocol.EventToolResult, Step: 1, Tool: "run_shell", Content: "1", ExitCode: &exit0},
		},
	}
	spans := buildTraceSpans(run, events, nil)
	if len(spans) != 3 {
		t.Fatalf("expected 3 spans (no bogus queue span), got %d: %+v", len(spans), spans)
	}
	if spans[0].Kind != "llm_step" || spans[0].Step != 1 || spans[0].DurationMs != 1180 {
		t.Fatalf("unexpected llm_step span: %+v", spans[0])
	}
	if spans[1].Kind != "sandbox_boot" || spans[1].Step != 1 || spans[1].DurationMs != 750 {
		t.Fatalf("unexpected sandbox_boot span: %+v", spans[1])
	}
	if spans[2].Kind != "tool_call" || spans[2].Step != 1 || spans[2].Status != "ok" {
		t.Fatalf("unexpected tool_call span: %+v", spans[2])
	}
}

func TestBuildTraceSpansSplitsLLMStepThinkingAndFinalResponse(t *testing.T) {
	t0 := time.Now().UTC().Add(-10 * time.Second)
	run := domain.AgentRun{ID: "run-split-1", Atespace: "default", TaskName: "reason-bot", Status: "completed", CreatedAt: t0}
	step1Start := t0.Add(10 * time.Millisecond)
	step2Start := t0.Add(2000 * time.Millisecond)
	step2RespStart := t0.Add(4200 * time.Millisecond)
	step2End := t0.Add(5500 * time.Millisecond)
	events := []domain.RunEventRecord{
		{
			Seq: 1, EventType: protocol.EventStatus, CreatedAt: t0.Add(1510 * time.Millisecond),
			Event: protocol.BridgeEvent{
				Type: protocol.EventStatus, Step: 1, Phase: "llm_step", Summary: "第 1 步 · 决策调用 1 个工具", DurationMs: 1500,
				Meta: map[string]any{
					"persist": true, "start_at": step1Start.Format(time.RFC3339Nano),
					"input_tokens": 400, "output_tokens": 90, "tool_calls": 1,
					"thinking_chars": 120, "thinking_preview": "先检查文件列表再下结论",
				},
			},
		},
		{
			Seq: 2, EventType: protocol.EventStatus, CreatedAt: step2End,
			Event: protocol.BridgeEvent{
				Type: protocol.EventStatus, Step: 2, Phase: "llm_step", Summary: "第 2 步 · 生成最终回复", DurationMs: 3500,
				Meta: map[string]any{
					"persist": true, "start_at": step2Start.Format(time.RFC3339Nano),
					"response_start_at": step2RespStart.Format(time.RFC3339Nano),
					"input_tokens":      800, "output_tokens": 220, "tool_calls": 0,
					"thinking_chars": 300, "thinking_preview": "整理工具输出并核对字段",
					"response_chars": 180, "response_preview": "最终结论：共 3 项改动。",
				},
			},
		},
	}

	spans := buildTraceSpans(run, events, nil)
	if len(spans) != 4 {
		t.Fatalf("expected 4 split spans (think+tool_step, think+final_response), got %d: %+v", len(spans), spans)
	}
	if spans[0].Kind != "thinking" || spans[0].Name != "第 1 步 · 模型思考" || spans[0].Output != "先检查文件列表再下结论" {
		t.Fatalf("unexpected step 1 thinking span: %+v", spans[0])
	}
	if spans[1].Kind != "llm_step" || spans[1].Name != "第 1 步 · 决策调用 1 个工具" || spans[1].Output != "" {
		t.Fatalf("step 1 tool decision span must not mix thinking text: %+v", spans[1])
	}
	if spans[2].Kind != "thinking" || spans[2].Name != "第 2 步 · 模型思考" || spans[2].Output != "整理工具输出并核对字段" || spans[2].DurationMs != 2200 {
		t.Fatalf("unexpected step 2 thinking span: %+v", spans[2])
	}
	if spans[3].Kind != "response" || spans[3].Name != "第 2 步 · 生成最终回复" || spans[3].Output != "最终结论：共 3 项改动。" || spans[3].DurationMs != 1300 {
		t.Fatalf("unexpected step 2 response span: %+v", spans[3])
	}
	if spans[3].Meta["input_tokens"] != 800 || spans[3].Meta["output_tokens"] != 220 || spans[3].Meta["thinking_chars"] != nil {
		t.Fatalf("unexpected step 2 response meta: %+v", spans[3].Meta)
	}

	// Historical run without response_start_at still splits proportionally and keeps previews clean.
	delete(events[1].Event.Meta, "response_start_at")
	histRun := run
	histRun.CreatedAt = step2Start
	histSpans := buildTraceSpans(histRun, events[1:], nil)
	if len(histSpans) != 2 || histSpans[0].Kind != "thinking" || histSpans[1].Kind != "response" || histSpans[0].Output != "整理工具输出并核对字段" || histSpans[1].Output != "最终结论：共 3 项改动。" {
		t.Fatalf("historical fallback split failed: %+v", histSpans)
	}
	if histSpans[0].DurationMs+histSpans[1].DurationMs != 3500 {
		t.Fatalf("expected split durations to sum to 3500, got %d + %d", histSpans[0].DurationMs, histSpans[1].DurationMs)
	}
}

func TestRunProgressPhaseAndStepCount(t *testing.T) {
	ax, meta, hub := testutil.NewMemAX(), testutil.NewMemMeta(), NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, hub, nil, "").WithMetadataStore(meta)
	ctx := domain.WithAuthPrincipal(t.Context(), domain.AuthPrincipal{User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}})

	hub.PublishEvent(protocol.BridgeEvent{
		Atespace: "default", Task: "bot-1", ReqID: "run-prog-1",
		Type: protocol.EventToolCall, Step: 3, Tool: "run_shell", ToolInput: `{"command":"ls"}`,
	})
	run := &domain.AgentRun{ID: "run-prog-1", Status: "running"}
	svc.enrichRunStepSummary(ctx, run)
	if run.CurrentPhase != "tool_call" || run.StepCount != 3 || run.CurrentStep == "" {
		t.Fatalf("expected live phase=tool_call step_count=3, got phase=%q step=%q count=%d", run.CurrentPhase, run.CurrentStep, run.StepCount)
	}
}
