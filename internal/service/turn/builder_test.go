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

func TestBuilderDemotesPreToolDeltaToStep(t *testing.T) {
	exit0 := 0
	tb := NewBuilder("builtin-react")
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventDelta, Step: 1, Content: "我先核对一下配置表数据。"})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 1, Tool: "run_shell", ToolInput: `{"command":"echo ok"}`})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventToolResult, Step: 1, Tool: "run_shell", Content: "ok", ExitCode: &exit0})
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventDelta, Step: 2, Content: "最终答复：共 5 款车型。"})
	built := tb.Build(time.Now().UTC())
	if built.Content != "最终答复：共 5 款车型。" {
		t.Fatalf("expected final answer only in content, got %q", built.Content)
	}
	if len(built.Steps) != 3 || built.Steps[0].Kind != "thinking" || built.Steps[0].Step != 1 || built.Steps[0].Content != "我先核对一下配置表数据。" || built.Steps[1].Step != 1 {
		t.Fatalf("expected pre-tool delta demoted to step 1 note, got %+v", built.Steps)
	}

	var live domain.TranscriptMessage
	ApplyEvent(&live, protocol.BridgeEvent{Type: protocol.EventDelta, Step: 1, Content: "先查一下"})
	ApplyEvent(&live, protocol.BridgeEvent{Type: protocol.EventToolCall, Step: 1, Tool: "read_skill", ToolInput: `{"name":"sku"}`})
	ApplyEvent(&live, protocol.BridgeEvent{Type: protocol.EventDelta, Step: 2, Content: "已完成"})
	if live.Content != "已完成" || len(live.Steps) != 2 || live.Steps[0].Content != "先查一下" {
		t.Fatalf("expected ApplyEvent to demote pre-tool delta, got content=%q steps=%+v", live.Content, live.Steps)
	}
}
