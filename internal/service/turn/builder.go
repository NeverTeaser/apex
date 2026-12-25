package turn

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

// Builder incrementally folds streaming BridgeEvents into a single assistant TranscriptMessage.
type Builder struct {
	runner                 string
	startedAt              time.Time
	currentStep            string
	toolStarts             map[string][]time.Time
	content, thinking      strings.Builder
	contentStep, thinkStep int
	hasThinking            bool
	steps                  []domain.TranscriptStep
	artifacts              []protocol.ArtifactInfo
}

func NewBuilder(runner string) *Builder { return &Builder{runner: runner, startedAt: time.Now().UTC()} }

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

func (tb *Builder) flushPreToolContent(fallbackStep int) {
	if raw := strings.TrimSpace(tb.content.String()); raw != "" {
		st := domain.TranscriptStep{
			Kind:    "thinking",
			Step:    cmp.Or(tb.contentStep, fallbackStep),
			Content: raw,
			Summary: fmt.Sprintf("步骤说明 · %d 字", utf8.RuneCountInString(raw)),
		}
		tb.steps = append(tb.steps, st)
	}
	tb.content.Reset()
	tb.contentStep = 0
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
		if tb.toolStarts == nil {
			tb.toolStarts = map[string][]time.Time{}
		}
		tb.toolStarts[ev.Tool] = append(tb.toolStarts[ev.Tool], ts)
		st := domain.TranscriptStep{Kind: "tool_call", Step: ev.Step, Tool: ev.Tool, Input: ev.ToolInput, Summary: ev.Summary}
		st.Summary = SummarizeStep(st)
		tb.steps = append(tb.steps, st)
	case protocol.EventToolResult:
		code := 0
		if ev.ExitCode != nil {
			code = *ev.ExitCode
		}
		dur := ev.DurationMs
		if dur <= 0 && len(tb.toolStarts[ev.Tool]) > 0 {
			stAt := tb.toolStarts[ev.Tool][0]
			tb.toolStarts[ev.Tool] = tb.toolStarts[ev.Tool][1:]
			if d := ts.Sub(stAt).Milliseconds(); d > 0 {
				dur = d
			}
		}
		st := domain.TranscriptStep{Kind: "tool_result", Step: ev.Step, Tool: ev.Tool, Content: ev.Content, ExitCode: &code, DurationMs: dur, Summary: ev.Summary}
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
	switch ev.Type {
	case protocol.EventThinking:
		tb.hasThinking = true
		if ev.Step > 0 {
			tb.thinkStep = ev.Step
		}
		tb.thinking.WriteString(ev.Content)
	case protocol.EventDelta:
		if ev.Step > 0 {
			tb.contentStep = ev.Step
		}
		tb.content.WriteString(ev.Content)
	case protocol.EventError:
		tb.content.WriteString("\n\n**执行出错**：" + ev.Error)
	default:
		if ev.Type == protocol.EventToolCall {
			tb.flushThinking()
			tb.flushPreToolContent(ev.Step)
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
	return domain.TranscriptMessage{
		Role:        "assistant",
		Runner:      tb.runner,
		Content:     tb.content.String(),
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
	case protocol.EventError:
		turn.Content += "\n\n**执行出错**：" + ev.Error
	case protocol.EventToolCall:
		if raw := strings.TrimSpace(turn.Content); raw != "" {
			turn.Steps = append(turn.Steps, domain.TranscriptStep{
				Kind:    "thinking",
				Step:    ev.Step,
				Content: raw,
				Summary: fmt.Sprintf("步骤说明 · %d 字", utf8.RuneCountInString(raw)),
			})
			turn.Content = ""
		}
		st := domain.TranscriptStep{Kind: "tool_call", Step: ev.Step, Tool: ev.Tool, Input: ev.ToolInput, Summary: ev.Summary}
		st.Summary = SummarizeStep(st)
		turn.Steps = append(turn.Steps, st)
	case protocol.EventToolResult:
		code := 0
		if ev.ExitCode != nil {
			code = *ev.ExitCode
		}
		st := domain.TranscriptStep{Kind: "tool_result", Step: ev.Step, Tool: ev.Tool, Content: ev.Content, ExitCode: &code, DurationMs: ev.DurationMs, Summary: ev.Summary}
		st.Summary = SummarizeStep(st)
		turn.Steps = append(turn.Steps, st)
	case protocol.EventArtifact:
		if ev.Artifact != nil {
			upsertArtifact(&turn.Artifacts, *ev.Artifact)
		}
	}
}
