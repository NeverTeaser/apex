package turn

import (
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestSummarizeEventAndBuilderStepSummaries(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tb := NewBuilder("builtin-react")
	tb.startedAt = t0

	tb.Apply(protocol.BridgeEvent{Type: protocol.EventStatus, Content: "正在按需准备执行环境…", Timestamp: t0.Add(100 * time.Millisecond)})
	if !strings.Contains(tb.CurrentStep(), "执行环境") {
		t.Fatalf("expected sandbox status summary, got %q", tb.CurrentStep())
	}

	tb.Apply(protocol.BridgeEvent{Type: protocol.EventToolCall, Tool: "run_shell", ToolInput: `{"command":"go test ./internal/service/..."}`, Timestamp: t0.Add(200 * time.Millisecond)})
	if !strings.Contains(tb.CurrentStep(), "执行命令：go test ./internal/service/...") {
		t.Fatalf("unexpected tool_call summary: %q", tb.CurrentStep())
	}

	code := 0
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventToolResult, Tool: "run_shell", Content: "PASS", ExitCode: &code, Timestamp: t0.Add(650 * time.Millisecond)})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventArtifact, Artifact: &protocol.ArtifactInfo{Filename: "report.md", Key: "default/bot/report.md"}, Timestamp: t0.Add(700 * time.Millisecond)})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventDelta, Content: "All green.", Timestamp: t0.Add(800 * time.Millisecond)})

	msg := tb.Build(t0.Add(1200 * time.Millisecond))
	if len(msg.Steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(msg.Steps))
	}
	if !strings.Contains(msg.Steps[0].Summary, "执行命令：go test") {
		t.Fatalf("missing tool_call summary: %+v", msg.Steps[0])
	}
	if msg.Steps[1].DurationMs != 450 || !strings.Contains(msg.Steps[1].Summary, "450ms") {
		t.Fatalf("expected computed tool duration 450ms in summary, got %+v", msg.Steps[1])
	}
	if !strings.Contains(msg.StepSummary, "工具调用 1 次") || !strings.Contains(msg.StepSummary, "生成产物 1 个") {
		t.Fatalf("unexpected turn step_summary: %q", msg.StepSummary)
	}
}
