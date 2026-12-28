package builtin

import (
	"bytes"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
)

const (
	preToolGateMaxRunes = 240
	preToolGateMaxWait  = 1500 * time.Millisecond
)

// preToolTextGate buffers early assistant text only when structured output (response_format)
// requires suppressing non-JSON pre-tool prose. For normal conversational turns (enabled=false),
// text deltas stream immediately so users see live progress replies with zero buffering delay.
type preToolTextGate struct {
	enabled      bool
	fl           *runtime.StreamCoalescer
	pending      bytes.Buffer
	pendingRunes int
	firstAt      time.Time
	released     bool
	sawTool      bool
}

func shouldGatePreToolText(opts *llmTurnOpts) bool {
	if opts == nil || len(opts.openAITools) == 0 || opts.responseFormat == nil {
		return false
	}
	t := strings.ToLower(strings.TrimSpace(opts.responseFormat.Type))
	return t != "" && t != "text"
}

func newPreToolTextGate(enabled bool, fl *runtime.StreamCoalescer) *preToolTextGate {
	return &preToolTextGate{enabled: enabled, fl: fl}
}

func (g *preToolTextGate) PushText(p []byte, allowEarlyRelease bool) {
	if len(p) == 0 {
		return
	}
	if !g.enabled {
		g.fl.Push(true, p)
		return
	}
	if g.sawTool {
		g.fl.Push(false, p)
		return
	}
	if g.released {
		g.fl.Push(true, p)
		return
	}
	if g.firstAt.IsZero() {
		g.firstAt = time.Now()
	}
	g.pending.Write(p)
	g.pendingRunes += utf8.RuneCount(p)
	if allowEarlyRelease && (g.pendingRunes >= preToolGateMaxRunes || time.Since(g.firstAt) >= preToolGateMaxWait) {
		g.released = true
		g.fl.Push(true, g.pending.Bytes())
		g.pending.Reset()
		g.pendingRunes = 0
	}
}

// MarkToolCall records that this LLM step emitted a client-side tool call.
// When gating is enabled (structured output mode), buffered text is demoted to thinking;
// otherwise pending deltas are flushed immediately so pre-tool progress text stays visible.
func (g *preToolTextGate) MarkToolCall() {
	g.sawTool = true
	if !g.enabled {
		g.fl.FlushAll()
		return
	}
	g.DemotePending()
}

// DemotePending flushes buffered pre-tool text before server-side tools (e.g. web_search).
func (g *preToolTextGate) DemotePending() {
	if !g.enabled {
		g.fl.FlushAll()
		return
	}
	if g.pending.Len() == 0 {
		return
	}
	if strings.TrimSpace(g.pending.String()) != "" {
		g.fl.Push(false, g.pending.Bytes())
	}
	g.pending.Reset()
	g.pendingRunes = 0
	g.firstAt = time.Time{}
}

// FlushFinal releases remaining buffered text once the LLM response completes.
func (g *preToolTextGate) FlushFinal() {
	if g.pending.Len() > 0 {
		if g.sawTool {
			if strings.TrimSpace(g.pending.String()) != "" {
				g.fl.Push(false, g.pending.Bytes())
			}
		} else {
			g.fl.Push(true, g.pending.Bytes())
		}
		g.pending.Reset()
		g.pendingRunes = 0
	}
	g.fl.FlushAll()
}
