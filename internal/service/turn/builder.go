package turn

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

// Builder incrementally folds streaming BridgeEvents into a single assistant TranscriptMessage
// while preserving per-turn progress/final messages and tool_call_id correlation.
type Builder struct {
	runner                 string
	startedAt              time.Time
	currentStep            string
	toolStartsByID         map[string]time.Time
	toolStarts             map[string][]time.Time
	content, thinking      strings.Builder
	activeMsgID            string
	contentStep, thinkStep int
	hasThinking            bool
	messages               []domain.TurnMessage
	steps                  []domain.TranscriptStep
	artifacts              []protocol.ArtifactInfo
}

func NewBuilder(runner string) *Builder { return &Builder{runner: runner, startedAt: time.Now().UTC()} }

func upsertTurnMessage(dst *[]domain.TurnMessage, msg domain.TurnMessage) {
	if strings.TrimSpace(msg.Content) == "" {
		return
	}
	for i := range *dst {
		if msg.ID != "" && (*dst)[i].ID == msg.ID {
			(*dst)[i].Kind = cmp.Or(msg.Kind, (*dst)[i].Kind)
			(*dst)[i].Content = msg.Content
			if msg.Step > 0 {
				(*dst)[i].Step = msg.Step
			}
			if !msg.Timestamp.IsZero() {
				(*dst)[i].Timestamp = msg.Timestamp
			}
			return
		}
	}
	*dst = append(*dst, msg)
}

func (tb *Builder) flushThinking() {
	if tb.hasThinking {
		st := domain.TranscriptStep{Kind: "thinking", Step: tb.thinkStep, Content: tb.thinking.String()}
		st.Summary = SummarizeStep(st)
		tb.steps = append(tb.steps, st)
		tb.hasThinking = false
		tb.thinkStep = 0
		tb.thinking.Reset()
	}
}

func (tb *Builder) flushPreToolContent(fallbackStep int, ts time.Time) {
	if raw := strings.TrimSpace(tb.content.String()); raw != "" {
		step := cmp.Or(tb.contentStep, fallbackStep)
		id := cmp.Or(tb.activeMsgID, fmt.Sprintf("step-%d-p%d", step, len(tb.messages)+1))
		upsertTurnMessage(&tb.messages, domain.TurnMessage{
			ID:        id,
			Kind:      "progress",
			Content:   raw,
			Step:      step,
			Timestamp: ts,
		})
	}
	tb.content.Reset()
	tb.contentStep = 0
	tb.activeMsgID = ""
}

func upsertArtifact(dst *[]protocol.ArtifactInfo, art protocol.ArtifactInfo) {
	for i := range *dst {
		if (art.Key != "" && (*dst)[i].Key == art.Key) || (art.Key == "" && art.DownloadPath != "" && (*dst)[i].DownloadPath == art.DownloadPath) {
			(*dst)[i] = art
			return
		}
	}
	*dst = append(*dst, art)
}

func (tb *Builder) appendStepOrArtifact(ev protocol.BridgeEvent) {
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	switch ev.Type {
	case protocol.EventToolCall:
		if ev.ToolCallID != "" {
			if tb.toolStartsByID == nil {
				tb.toolStartsByID = map[string]time.Time{}
			}
			tb.toolStartsByID[ev.ToolCallID] = ts
		} else {
			if tb.toolStarts == nil {
				tb.toolStarts = map[string][]time.Time{}
			}
			tb.toolStarts[ev.Tool] = append(tb.toolStarts[ev.Tool], ts)
		}
		st := domain.TranscriptStep{Kind: "tool_call", Step: ev.Step, Tool: ev.Tool, ToolCallID: ev.ToolCallID, Input: ev.ToolInput, Summary: ev.Summary}
		st.Summary = SummarizeStep(st)
		tb.steps = append(tb.steps, st)
	case protocol.EventToolResult:
		code := 0
		if ev.ExitCode != nil {
			code = *ev.ExitCode
		}
		dur := ev.DurationMs
		if dur <= 0 {
			if ev.ToolCallID != "" && tb.toolStartsByID != nil {
				if stAt, ok := tb.toolStartsByID[ev.ToolCallID]; ok {
					delete(tb.toolStartsByID, ev.ToolCallID)
					if d := ts.Sub(stAt).Milliseconds(); d > 0 {
						dur = d
					}
				}
			} else if len(tb.toolStarts[ev.Tool]) > 0 {
				stAt := tb.toolStarts[ev.Tool][0]
				tb.toolStarts[ev.Tool] = tb.toolStarts[ev.Tool][1:]
				if d := ts.Sub(stAt).Milliseconds(); d > 0 {
					dur = d
				}
			}
		}
		st := domain.TranscriptStep{Kind: "tool_result", Step: ev.Step, Tool: ev.Tool, ToolCallID: ev.ToolCallID, Content: ev.Content, ExitCode: &code, DurationMs: dur, Summary: ev.Summary}
		st.Summary = SummarizeStep(st)
		tb.steps = append(tb.steps, st)
	case protocol.EventArtifact:
		if ev.Artifact != nil {
			upsertArtifact(&tb.artifacts, *ev.Artifact)
		}
	}
}

func (tb *Builder) Apply(ev protocol.BridgeEvent) {
	tb.runner = cmp.Or(ev.Runner, tb.runner)
	if _, sum := SummarizeEvent(ev); sum != "" {
		tb.currentStep = sum
	}
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	switch ev.Type {
	case protocol.EventThinking:
		tb.hasThinking = true
		if ev.Step > 0 {
			tb.thinkStep = ev.Step
		}
		tb.thinking.WriteString(ev.Content)
	case protocol.EventDelta:
		if ev.MessageID != "" && tb.activeMsgID != "" && ev.MessageID != tb.activeMsgID && strings.TrimSpace(tb.content.String()) != "" {
			tb.flushPreToolContent(ev.Step, ts)
		}
		if ev.MessageID != "" {
			tb.activeMsgID = ev.MessageID
		}
		if ev.Step > 0 {
			tb.contentStep = ev.Step
		}
		tb.content.WriteString(ev.Content)
	case protocol.EventMessageCommit:
		kind := cmp.Or(strings.TrimSpace(ev.MessageKind), "progress")
		step := cmp.Or(ev.Step, tb.contentStep)
		content := ev.Content
		if strings.TrimSpace(content) == "" {
			content = tb.content.String()
		}
		if kind == "progress" {
			content = strings.TrimSpace(content)
		}
		id := cmp.Or(ev.MessageID, tb.activeMsgID, fmt.Sprintf("step-%d-%s-%d", step, kind, len(tb.messages)+1))
		upsertTurnMessage(&tb.messages, domain.TurnMessage{
			ID:        id,
			Kind:      kind,
			Content:   content,
			Step:      step,
			Timestamp: ts,
		})
		if kind == "progress" {
			tb.content.Reset()
			tb.contentStep = 0
			tb.activeMsgID = ""
		} else if kind == "final" && content != "" {
			tb.content.Reset()
			tb.content.WriteString(content)
			tb.activeMsgID = id
		}
	case protocol.EventError:
		tb.content.WriteString("\n\n**执行出错**：" + ev.Error)
	default:
		if ev.Type == protocol.EventToolCall {
			tb.flushThinking()
			tb.flushPreToolContent(ev.Step, ts)
		} else if ev.Type == protocol.EventToolResult {
			tb.flushThinking()
		}
		tb.appendStepOrArtifact(ev)
	}
}

func (tb *Builder) CurrentStep() string { return tb.currentStep }

func (tb *Builder) Build(ts time.Time) domain.TranscriptMessage {
	tb.flushThinking()
	durMs := int64(0)
	if !tb.startedAt.IsZero() && ts.After(tb.startedAt) {
		durMs = ts.Sub(tb.startedAt).Milliseconds()
	}
	msgs := slices.Clone(tb.messages)
	content := tb.content.String()
	if strings.TrimSpace(content) != "" && len(msgs) > 0 && msgs[len(msgs)-1].Kind != "final" {
		upsertTurnMessage(&msgs, domain.TurnMessage{
			ID:        cmp.Or(tb.activeMsgID, fmt.Sprintf("step-%d-final", tb.contentStep)),
			Kind:      "final",
			Content:   content,
			Step:      tb.contentStep,
			Timestamp: ts,
		})
	}
	return domain.TranscriptMessage{
		Role:        "assistant",
		Runner:      tb.runner,
		Content:     content,
		Messages:    msgs,
		CurrentStep: tb.currentStep,
		StepSummary: SummarizeTurn(tb.steps, tb.artifacts, durMs),
		Steps:       tb.steps,
		Artifacts:   tb.artifacts,
		Timestamp:   ts,
	}
}

func (tb *Builder) Snapshot(ts time.Time) domain.TranscriptMessage {
	steps := append(make([]domain.TranscriptStep, 0, len(tb.steps)+1), tb.steps...)
	if tb.hasThinking {
		st := domain.TranscriptStep{Kind: "thinking", Step: tb.thinkStep, Content: tb.thinking.String()}
		st.Summary = SummarizeStep(st)
		steps = append(steps, st)
	}
	arts := slices.Clone(tb.artifacts)
	if arts == nil {
		arts = []protocol.ArtifactInfo{}
	}
	return domain.TranscriptMessage{
		Role:        "assistant",
		Runner:      tb.runner,
		Content:     tb.content.String(),
		Messages:    slices.Clone(tb.messages),
		CurrentStep: tb.currentStep,
		StepSummary: SummarizeTurn(steps, arts, 0),
		Steps:       steps,
		Artifacts:   arts,
		Timestamp:   ts,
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
	if _, sum := SummarizeEvent(ev); sum != "" {
		turn.CurrentStep = sum
	}
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	switch ev.Type {
	case protocol.EventThinking:
		if n := len(turn.Steps); n > 0 && turn.Steps[n-1].Kind == "thinking" && (ev.Step == 0 || turn.Steps[n-1].Step == ev.Step) {
			turn.Steps[n-1].Content += ev.Content
			turn.Steps[n-1].Summary = SummarizeStep(turn.Steps[n-1])
		} else {
			st := domain.TranscriptStep{Kind: "thinking", Step: ev.Step, Content: ev.Content}
			st.Summary = SummarizeStep(st)
			turn.Steps = append(turn.Steps, st)
		}
	case protocol.EventDelta:
		turn.Content += ev.Content
	case protocol.EventMessageCommit:
		kind := cmp.Or(strings.TrimSpace(ev.MessageKind), "progress")
		content := cmp.Or(ev.Content, turn.Content)
		if kind == "progress" {
			content = strings.TrimSpace(content)
		}
		id := cmp.Or(ev.MessageID, fmt.Sprintf("step-%d-%s-%d", ev.Step, kind, len(turn.Messages)+1))
		upsertTurnMessage(&turn.Messages, domain.TurnMessage{
			ID:        id,
			Kind:      kind,
			Content:   content,
			Step:      ev.Step,
			Timestamp: ts,
		})
		if kind == "progress" {
			turn.Content = ""
		} else if kind == "final" && content != "" {
			turn.Content = content
		}
	case protocol.EventError:
		turn.Content += "\n\n**执行出错**：" + ev.Error
	case protocol.EventToolCall:
		if raw := strings.TrimSpace(turn.Content); raw != "" {
			upsertTurnMessage(&turn.Messages, domain.TurnMessage{
				ID:        fmt.Sprintf("step-%d-p%d", ev.Step, len(turn.Messages)+1),
				Kind:      "progress",
				Content:   raw,
				Step:      ev.Step,
				Timestamp: ts,
			})
			turn.Content = ""
		}
		st := domain.TranscriptStep{Kind: "tool_call", Step: ev.Step, Tool: ev.Tool, ToolCallID: ev.ToolCallID, Input: ev.ToolInput, Summary: ev.Summary}
		st.Summary = SummarizeStep(st)
		turn.Steps = append(turn.Steps, st)
	case protocol.EventToolResult:
		code := 0
		if ev.ExitCode != nil {
			code = *ev.ExitCode
		}
		st := domain.TranscriptStep{Kind: "tool_result", Step: ev.Step, Tool: ev.Tool, ToolCallID: ev.ToolCallID, Content: ev.Content, ExitCode: &code, DurationMs: ev.DurationMs, Summary: ev.Summary}
		st.Summary = SummarizeStep(st)
		turn.Steps = append(turn.Steps, st)
	case protocol.EventArtifact:
		if ev.Artifact != nil {
			upsertArtifact(&turn.Artifacts, *ev.Artifact)
		}
	}
}
