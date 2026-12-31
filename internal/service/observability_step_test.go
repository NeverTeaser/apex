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

func TestBuildTraceSpansDeduplicatesLLMStepAndMessageCommit(t *testing.T) {
	t0 := time.Now().UTC().Add(-10 * time.Second)
	exit0 := 0
	run := domain.AgentRun{
		ID:        "run-dedup-commit",
		Atespace:  "default",
		TaskName:  "diag-bot",
		Status:    "completed",
		CreatedAt: t0,
	}
	longFinal := "本地沙箱工作区检查结果："
	for range 40 {
		longFinal += "这是完整回复内容段落。"
	}
	truncatedPreview, _ := truncateRunes(longFinal, 120)

	persistedEvents := []domain.RunEventRecord{
		{
			Seq: 4, EventType: protocol.EventStatus, CreatedAt: t0.Add(1 * time.Second),
			Event: protocol.BridgeEvent{
				Type: protocol.EventStatus, Step: 1, Phase: "llm_step", Summary: "第 1 步 · 决策调用 1 个工具", DurationMs: 900,
				Meta: map[string]any{
					"persist": true, "start_at": t0.Add(20 * time.Millisecond).Format(time.RFC3339Nano),
					"input_tokens": 300, "output_tokens": 30, "tool_calls": 1,
					"response_chars": 13, "response_preview": "我先查看沙箱工作区里的内容。",
				},
			},
		},
		{
			Seq: 5, EventType: protocol.EventMessageCommit, CreatedAt: t0.Add(1010 * time.Millisecond),
			Event: protocol.BridgeEvent{
				Type: protocol.EventMessageCommit, Step: 1, MessageID: "run-dedup-commit-m1", MessageKind: "progress",
				Content: "我先查看沙箱工作区里的内容。",
			},
		},
		{
			Seq: 6, EventType: protocol.EventToolCall, CreatedAt: t0.Add(1020 * time.Millisecond),
			Event: protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 1, Tool: "run_shell", ToolCallID: "call_1", ToolInput: `{"command":"ls"}`},
		},
		{
			Seq: 10, EventType: protocol.EventToolResult, CreatedAt: t0.Add(2 * time.Second),
			Event: protocol.BridgeEvent{Type: protocol.EventToolResult, Step: 1, Tool: "run_shell", ToolCallID: "call_1", Content: "AGENTS.md", ExitCode: &exit0},
		},
		{
			Seq: 59, EventType: protocol.EventStatus, CreatedAt: t0.Add(4 * time.Second),
			Event: protocol.BridgeEvent{
				Type: protocol.EventStatus, Step: 2, Phase: "llm_step", Summary: "第 2 步 · 生成最终回复", DurationMs: 1800,
				Meta: map[string]any{
					"persist": true, "start_at": t0.Add(2200 * time.Millisecond).Format(time.RFC3339Nano),
					"input_tokens": 600, "output_tokens": 180, "tool_calls": 0,
					"response_chars": len([]rune(longFinal)), "response_preview": truncatedPreview,
				},
			},
		},
		{
			Seq: 60, EventType: protocol.EventMessageCommit, CreatedAt: t0.Add(4010 * time.Millisecond),
			Event: protocol.BridgeEvent{
				Type: protocol.EventMessageCommit, Step: 2, MessageID: "run-dedup-commit-m2", MessageKind: "final",
				Content: longFinal,
			},
		},
		{
			Seq: 61, EventType: protocol.EventDone, CreatedAt: t0.Add(4020 * time.Millisecond),
			Event: protocol.BridgeEvent{Type: protocol.EventDone, Step: 2},
		},
	}

	spans := buildTraceSpans(run, persistedEvents, nil)
	if len(spans) != 3 {
		t.Fatalf("expected 3 deduplicated spans (llm_step, tool_call, response), got %d: %+v", len(spans), spans)
	}
	if spans[0].Kind != "llm_step" || spans[0].Output != "我先查看沙箱工作区里的内容。" || spans[0].DurationMs != 900 || spans[0].Meta["message_kind"] != "progress" || spans[0].Meta["message_id"] != "run-dedup-commit-m1" {
		t.Fatalf("unexpected step 1 span: %+v", spans[0])
	}
	if spans[1].Kind != "tool_call" || spans[1].Name != "run_shell" {
		t.Fatalf("unexpected tool span: %+v", spans[1])
	}
	if spans[2].Kind != "response" || spans[2].Name != "第 2 步 · 生成最终回复" || spans[2].Output != longFinal || spans[2].DurationMs != 1800 || spans[2].Meta["message_kind"] != "final" || spans[2].Meta["message_id"] != "run-dedup-commit-m2" {
		t.Fatalf("expected single enriched final response span with full content, got %+v", spans[2])
	}
	if spans[2].Meta["input_tokens"] != 600 || spans[2].Meta["output_tokens"] != 180 {
		t.Fatalf("expected final response span to retain token metadata, got %+v", spans[2].Meta)
	}

	// Full in-memory stream (with EventDelta before llm_step and message_commit, as in OTLP export) must also avoid duplicates.
	fullEvents := append([]domain.RunEventRecord{
		{Seq: 1, EventType: protocol.EventDelta, CreatedAt: t0.Add(20 * time.Millisecond), Event: protocol.BridgeEvent{Type: protocol.EventDelta, Step: 1, Content: "我先查看沙箱工作区里的内容。"}},
	}, persistedEvents[:4]...)
	fullEvents = append(fullEvents,
		domain.RunEventRecord{Seq: 50, EventType: protocol.EventDelta, CreatedAt: t0.Add(3 * time.Second), Event: protocol.BridgeEvent{Type: protocol.EventDelta, Step: 2, Content: longFinal}},
	)
	fullEvents = append(fullEvents, persistedEvents[4:]...)
	fullSpans := buildTraceSpans(run, fullEvents, nil)
	if len(fullSpans) != 3 || fullSpans[0].Kind != "llm_step" || fullSpans[1].Kind != "tool_call" || fullSpans[2].Kind != "response" {
		t.Fatalf("expected 3 deduplicated spans with deltas present, got %d: %+v", len(fullSpans), fullSpans)
	}

	// Mid-step native tool call (progress commit BEFORE tool_call, then llm_step + final commit) keeps both distinct spans in order.
	midStepEvents := []domain.RunEventRecord{
		{Seq: 1, EventType: protocol.EventMessageCommit, CreatedAt: t0.Add(20 * time.Millisecond), Event: protocol.BridgeEvent{Type: protocol.EventMessageCommit, Step: 1, MessageID: "m1-1", MessageKind: "progress", Content: "先检索资料。"}},
		{Seq: 2, EventType: protocol.EventToolCall, CreatedAt: t0.Add(300 * time.Millisecond), Event: protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 1, Tool: "web_search", ToolCallID: "ws_1"}},
		{Seq: 3, EventType: protocol.EventToolResult, CreatedAt: t0.Add(900 * time.Millisecond), Event: protocol.BridgeEvent{Type: protocol.EventToolResult, Step: 1, Tool: "web_search", ToolCallID: "ws_1", Content: "results", ExitCode: &exit0}},
		{Seq: 4, EventType: protocol.EventStatus, CreatedAt: t0.Add(1500 * time.Millisecond), Event: protocol.BridgeEvent{Type: protocol.EventStatus, Step: 1, Phase: "llm_step", DurationMs: 1400, Meta: map[string]any{"persist": true, "start_at": t0.Add(20 * time.Millisecond).Format(time.RFC3339Nano), "tool_calls": 0, "response_chars": 6, "response_preview": "先检索资料。最终结果。"}}},
		{Seq: 5, EventType: protocol.EventMessageCommit, CreatedAt: t0.Add(1510 * time.Millisecond), Event: protocol.BridgeEvent{Type: protocol.EventMessageCommit, Step: 1, MessageID: "m1-2", MessageKind: "final", Content: "最终结果。"}},
	}
	midSpans := buildTraceSpans(run, midStepEvents, nil)
	if len(midSpans) != 3 || midSpans[0].Kind != "response" || midSpans[0].Output != "先检索资料。" || midSpans[1].Kind != "tool_call" || midSpans[2].Kind != "response" || midSpans[2].Output != "最终结果。" {
		t.Fatalf("unexpected mid-step spans: %+v", midSpans)
	}
}

func TestLiveCatchupSkipsDuplicateDeltaAfterFinalCommit(t *testing.T) {
	ax, meta, hub := testutil.NewMemAX(), testutil.NewMemMeta(), NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, hub, nil, "").WithMetadataStore(meta)
	tb := NewTurnBuilder("builtin-react")
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventMessageCommit, Step: 1, MessageID: "r1-m1", MessageKind: "progress", Content: "先查一下"})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventMessageCommit, Step: 2, MessageID: "r1-m2", MessageKind: "final", Content: "最终答案"})
	svc.activeTurnCache.Set("r1", &cachedRunTurn{lastSeq: 10, lastActivity: time.Now().UTC(), tb: tb}, time.Minute)

	evts := svc.liveCatchupEvents(t.Context(), "r1")
	for _, rec := range evts {
		if rec.EventType == protocol.EventDelta {
			t.Fatalf("expected no duplicate trailing EventDelta when final message is already committed: %+v", evts)
		}
	}
	if len(evts) != 2 || evts[0].Event.MessageKind != "progress" || evts[1].Event.MessageKind != "final" {
		t.Fatalf("expected only progress + final message_commit catchup events, got %+v", evts)
	}
}
