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
		{Seq: 6, Event: protocol.BridgeEvent{Type: protocol.EventArtifact, Artifact: &protocol.ArtifactInfo{Key: "k1", Filename: "out.txt"}}},
	}
	msg, sid, lastSeq := FoldEvents(events, "Agent", "")
	if sid != "s-1" || lastSeq != 6 || msg.Runner != "acp" || msg.Content != "done" || len(msg.Steps) != 3 || msg.Steps[0].Content != "plan step" || len(msg.Artifacts) != 1 {
		t.Fatalf("unexpected folded turn: msg=%+v sid=%q seq=%d", msg, sid, lastSeq)
	}
	tb := NewBuilder("pi")
	tb.Apply(protocol.BridgeEvent{Type: protocol.EventThinking, Content: "live"})
	snap := tb.Snapshot(time.Now().UTC())
	if len(snap.Steps) != 1 || snap.Steps[0].Content != "live" || snap.Artifacts == nil {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}
