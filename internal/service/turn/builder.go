package turn

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

// Builder incrementally folds streaming BridgeEvents into a single assistant TranscriptMessage.
type Builder struct {
	runner            string
	content, thinking strings.Builder
	hasThinking       bool
	steps             []domain.TranscriptStep
	artifacts         []protocol.ArtifactInfo
}

func NewBuilder(runner string) *Builder { return &Builder{runner: runner} }

func (tb *Builder) flushThinking() {
	if tb.hasThinking {
		tb.steps = append(tb.steps, domain.TranscriptStep{Kind: "thinking", Content: tb.thinking.String()})
		tb.hasThinking = false
		tb.thinking.Reset()
	}
}

func appendStepOrArtifact(steps *[]domain.TranscriptStep, arts *[]protocol.ArtifactInfo, ev protocol.BridgeEvent) {
	switch ev.Type {
	case protocol.EventToolCall:
		*steps = append(*steps, domain.TranscriptStep{Kind: "tool_call", Tool: ev.Tool, Input: ev.ToolInput})
	case protocol.EventToolResult:
		code := 0
		if ev.ExitCode != nil {
			code = *ev.ExitCode
		}
		*steps = append(*steps, domain.TranscriptStep{Kind: "tool_result", Tool: ev.Tool, Content: ev.Content, ExitCode: &code})
	case protocol.EventArtifact:
		if ev.Artifact != nil {
			*arts = append(*arts, *ev.Artifact)
		}
	}
}

func (tb *Builder) Apply(ev protocol.BridgeEvent) {
	tb.runner = cmp.Or(ev.Runner, tb.runner)
	switch ev.Type {
	case protocol.EventThinking:
		tb.hasThinking = true
		tb.thinking.WriteString(ev.Content)
	case protocol.EventDelta:
		tb.content.WriteString(ev.Content)
	case protocol.EventError:
		tb.content.WriteString("\n\n**执行出错**：" + ev.Error)
	default:
		if ev.Type == protocol.EventToolCall || ev.Type == protocol.EventToolResult {
			tb.flushThinking()
		}
		appendStepOrArtifact(&tb.steps, &tb.artifacts, ev)
	}
}

func (tb *Builder) Build(ts time.Time) domain.TranscriptMessage {
	tb.flushThinking()
	return domain.TranscriptMessage{
		Role:      "assistant",
		Runner:    tb.runner,
		Content:   tb.content.String(),
		Steps:     tb.steps,
		Artifacts: tb.artifacts,
		Timestamp: ts,
	}
}

func (tb *Builder) Snapshot(ts time.Time) domain.TranscriptMessage {
	steps := append(make([]domain.TranscriptStep, 0, len(tb.steps)+1), tb.steps...)
	if tb.hasThinking {
		steps = append(steps, domain.TranscriptStep{Kind: "thinking", Content: tb.thinking.String()})
	}
	arts := slices.Clone(tb.artifacts)
	if arts == nil {
		arts = []protocol.ArtifactInfo{}
	}
	return domain.TranscriptMessage{
		Role:      "assistant",
		Runner:    tb.runner,
		Content:   tb.content.String(),
		Steps:     steps,
		Artifacts: arts,
		Timestamp: ts,
	}
}

func FoldEvents(events []domain.RunEventRecord, runner, sessionID string) (domain.TranscriptMessage, string, int) {
	tb := NewBuilder(runner)
	sid := cmp.Or(strings.TrimSpace(sessionID), "default")
	lastSeq := 0
	for i := range events {
		rec := &events[i]
		tb.Apply(rec.Event)
		if rec.Event.SessionID != "" && sessionID == "" {
			sid = rec.Event.SessionID
		}
		lastSeq = max(lastSeq, rec.Seq)
	}
	return tb.Build(time.Now().UTC()), sid, lastSeq
}

func ApplyEvent(turn *domain.TranscriptMessage, ev protocol.BridgeEvent) {
	turn.Runner = cmp.Or(ev.Runner, turn.Runner)
	switch ev.Type {
	case protocol.EventThinking:
		if n := len(turn.Steps); n > 0 && turn.Steps[n-1].Kind == "thinking" {
			turn.Steps[n-1].Content += ev.Content
		} else {
			turn.Steps = append(turn.Steps, domain.TranscriptStep{Kind: "thinking", Content: ev.Content})
		}
	case protocol.EventDelta:
		turn.Content += ev.Content
	case protocol.EventError:
		turn.Content += "\n\n**执行出错**：" + ev.Error
	default:
		appendStepOrArtifact(&turn.Steps, &turn.Artifacts, ev)
	}
}
