package turn

import (
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestBuilderAndFoldEvents(t *testing.T) {
	exit0 := 0
	events := []domain.RunEventRecord{
		{Seq: 1, Event: protocol.BridgeEvent{Type: protocol.EventThinking, Runner: "acp", SessionID: "s-1", Content: "plan "}},
		{Seq: 2, Event: protocol.BridgeEvent{Type: protocol.EventThinking, Content: "step"}},
		{Seq: 3, Event: protocol.BridgeEvent{Type: protocol.EventToolCall, Tool: "bash", ToolInput: "ls"}},
		{Seq: 4, Event: protocol.BridgeEvent{Type: protocol.EventToolResult, Tool: "bash", Content: "ok", ExitCode: &exit0}},
		{Seq: 5, Event: protocol.BridgeEvent{Type: protocol.EventDelta, Content: "done"}},
		{Seq: 6, Event: protocol.BridgeEvent{Type: protocol.EventArtifact, Artifact: &protocol.ArtifactInfo{Key: "k1", Filename: "out.txt", Size: 10}}},
		{Seq: 7, Event: protocol.BridgeEvent{Type: protocol.EventArtifact, Artifact: &protocol.ArtifactInfo{Key: "k1", Filename: "out.txt", Size: 20}}},
	}
	msg, sid, lastSeq := FoldEvents(events, "Agent", "")
	if sid != "s-1" || lastSeq != 7 || msg.Runner != "acp" || msg.Content != "done" || len(msg.Steps) != 3 || msg.Steps[0].Content != "plan step" || len(msg.Artifacts) != 1 || msg.Artifacts[0].Size != 20 {
		t.Fatalf("unexpected folded turn: msg=%+v sid=%q seq=%d", msg, sid, lastSeq)
	}
	var live domain.TranscriptMessage
	ApplyEvent(&live, protocol.BridgeEvent{Type: protocol.EventArtifact, Artifact: &protocol.ArtifactInfo{Key: "k1", Filename: "out.txt", Size: 10}})
	ApplyEvent(&live, protocol.BridgeEvent{Type: protocol.EventArtifact, Artifact: &protocol.ArtifactInfo{Key: "k1", Filename: "out.txt", Size: 20}})
	if len(live.Artifacts) != 1 || live.Artifacts[0].Size != 20 {
		t.Fatalf("expected ApplyEvent to deduplicate artifacts by key, got %+v", live.Artifacts)
	}
	tb := NewBuilder("pi")
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventThinking, Content: "live"})
	snap := tb.Snapshot(time.Now().UTC())
	if len(snap.Steps) != 1 || snap.Steps[0].Content != "live" || snap.Artifacts == nil {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}

func TestBuilderPreservesProgressMessagesAndToolCallIDs(t *testing.T) {
	exit0 := 0
	t0 := time.Now().UTC()
	tb := NewBuilder("builtin-react")
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventDelta, Step: 1, MessageID: "r1-m1", MessageKind: "pending", Content: "我先核对一下配置表数据。", Timestamp: t0})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventMessageCommit, Step: 1, MessageID: "r1-m1", MessageKind: "progress", Content: "我先核对一下配置表数据。", Timestamp: t0.Add(10 * time.Millisecond)})
	// Parallel identical tool names correlated strictly by ToolCallID.
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 1, Tool: "read_file", ToolCallID: "call-a", ToolInput: `{"path":"a.txt"}`, Timestamp: t0.Add(20 * time.Millisecond)})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 1, Tool: "read_file", ToolCallID: "call-b", ToolInput: `{"path":"b.txt"}`, Timestamp: t0.Add(25 * time.Millisecond)})
	// Out-of-order completion: call-b finishes before call-a.
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventToolResult, Step: 1, Tool: "read_file", ToolCallID: "call-b", Content: "beta", ExitCode: &exit0, Timestamp: t0.Add(45 * time.Millisecond)})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventToolResult, Step: 1, Tool: "read_file", ToolCallID: "call-a", Content: "alpha", ExitCode: &exit0, Timestamp: t0.Add(120 * time.Millisecond)})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventDelta, Step: 2, MessageID: "r1-m2", MessageKind: "pending", Content: "最终答复：共 5 款车型。", Timestamp: t0.Add(140 * time.Millisecond)})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventMessageCommit, Step: 2, MessageID: "r1-m2", MessageKind: "final", Content: "最终答复：共 5 款车型。", Timestamp: t0.Add(150 * time.Millisecond)})
	built := tb.Build(t0.Add(160 * time.Millisecond))
	if built.Content != "最终答复：共 5 款车型。" {
		t.Fatalf("expected final answer only in content, got %q", built.Content)
	}
	if len(built.Messages) != 2 || built.Messages[0].Kind != "progress" || built.Messages[0].ID != "r1-m1" || built.Messages[0].Content != "我先核对一下配置表数据。" || built.Messages[1].Kind != "final" || built.Messages[1].ID != "r1-m2" {
		t.Fatalf("expected ordered progress + final messages, got %+v", built.Messages)
	}
	if len(built.Steps) != 4 || built.Steps[0].Kind != "tool_call" || built.Steps[0].ToolCallID != "call-a" {
		t.Fatalf("expected pre-tool text NOT folded into thinking steps, got %+v", built.Steps)
	}
	if built.Steps[2].ToolCallID != "call-b" || built.Steps[2].DurationMs != 20 || built.Steps[3].ToolCallID != "call-a" || built.Steps[3].DurationMs != 100 {
		t.Fatalf("expected out-of-order durations paired by ToolCallID (20ms & 100ms), got %+v", built.Steps[2:])
	}

	// Legacy emitter without EventMessageCommit still promotes pre-tool delta to progress (not thinking).
	var live domain.TranscriptMessage
	ApplyEvent(&live, protocol.BridgeEvent{Type: protocol.EventDelta, Step: 1, Content: "先查一下"})
	ApplyEvent(&live, protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 1, Tool: "read_skill", ToolCallID: "c1", ToolInput: `{"name":"sku"}`})
	ApplyEvent(&live, protocol.BridgeEvent{Type: protocol.EventDelta, Step: 2, Content: "已完成"})
	if live.Content != "已完成" || len(live.Messages) != 1 || live.Messages[0].Kind != "progress" || live.Messages[0].Content != "先查一下" || len(live.Steps) != 1 || live.Steps[0].ToolCallID != "c1" {
		t.Fatalf("expected ApplyEvent to promote pre-tool delta to progress message, got content=%q msgs=%+v steps=%+v", live.Content, live.Messages, live.Steps)
	}
}
