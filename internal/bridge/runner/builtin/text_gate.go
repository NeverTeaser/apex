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

// preToolTextGate holds early assistant text during tool-enabled LLM turns so short
// pre-tool narration (common when reasoning is disabled) never leaks as EventDelta
// before tool calls execute.
type preToolTextGate struct {
	enabled      bool
	fl           *runtime.StreamCoalescer
	pending      bytes.Buffer
	pendingRunes int
	firstAt      time.Time
	released     bool
	sawTool      bool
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

// MarkToolCall records that this LLM step emitted a client-side tool call, demoting any
// buffered text (and subsequent text in the same step) to thinking instead of final delta.
func (g *preToolTextGate) MarkToolCall() {
	g.sawTool = true
	g.DemotePending()
}

// DemotePending routes buffered pre-tool text to thinking without locking out final answer
// text emitted after server-side tools such as native web_search finish.
func (g *preToolTextGate) DemotePending() {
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
