package harness

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type stepPhaseClock struct {
	firstThink, lastThink time.Time
	firstDelta, lastDelta time.Time
}

func (c *stepPhaseClock) observe(ev protocol.BridgeEvent) {
	now := time.Now()
	switch ev.Type {
	case protocol.EventThinking:
		if c.firstThink.IsZero() {
			c.firstThink = now
		}
		c.lastThink = now
	case protocol.EventDelta:
		if c.firstDelta.IsZero() {
			c.firstDelta = now
		}
		c.lastDelta = now
	}
}

func wrapStepPhaseEmit(clock *stepPhaseClock, emit runtime.EmitFunc) runtime.EmitFunc {
	if emit == nil || clock == nil {
		return emit
	}
	return func(ev protocol.BridgeEvent) {
		clock.observe(ev)
		emit(ev)
	}
}

func wrapStepEmit(stepNum int, emit runtime.EmitFunc) runtime.EmitFunc {
	if emit == nil || stepNum <= 0 {
		return emit
	}
	return func(ev protocol.BridgeEvent) {
		if ev.Step == 0 {
			ev.Step = stepNum
		}
		emit(ev)
	}
}

func truncatePreview(s string, maxRunes int) (string, int) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n <= maxRunes {
		return s, n
	}
	for i, c := 0, 0; i < len(s); c++ {
		if c == maxRunes {
			return s[:i] + "…", n
		}
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	return s, n
}

func emitLLMStepEvent(emit runtime.EmitFunc, reqID, sid, model string, stepNum int, start time.Time, clock stepPhaseClock, before, after runtime.TurnUsageAccumulator, msg builtin.LLMMessage) {
	if emit == nil {
		return
	}
	now := time.Now()
	durMs := max(int64(1), now.Sub(start).Milliseconds())
	inTok := max(int64(0), after.InputTokens-before.InputTokens)
	outTok := max(int64(0), after.OutputTokens-before.OutputTokens)
	cacheRead := max(int64(0), after.CacheReadTokens-before.CacheReadTokens)
	thinkPreview, thinkChars := truncatePreview(msg.ReasoningContent, 2000)
	respPreview, respChars := truncatePreview(msg.Content, 1200)
	summary := fmt.Sprintf("第 %d 步 · 模型推理", stepNum)
	if len(msg.ToolCalls) > 0 {
		summary = fmt.Sprintf("第 %d 步 · 决策调用 %d 个工具", stepNum, len(msg.ToolCalls))
	} else if respChars > 0 {
		summary = fmt.Sprintf("第 %d 步 · 生成最终回复", stepNum)
	}
	meta := map[string]any{
		"persist":        true,
		"start_at":       start.UTC().Format(time.RFC3339Nano),
		"model":          model,
		"input_tokens":   inTok,
		"output_tokens":  outTok,
		"tool_calls":     len(msg.ToolCalls),
		"thinking_chars": thinkChars,
		"response_chars": respChars,
	}
	if cacheRead > 0 {
		meta["cache_read_tokens"] = cacheRead
	}
	if thinkPreview != "" {
		meta["thinking_preview"] = thinkPreview
	}
	if respPreview != "" {
		meta["response_preview"] = respPreview
	}
	if thinkChars > 0 && !clock.firstThink.IsZero() {
		thinkEnd := clock.lastThink
		if !clock.firstDelta.IsZero() && clock.firstDelta.After(thinkEnd) {
			thinkEnd = clock.firstDelta
		}
		meta["thinking_start_at"] = clock.firstThink.UTC().Format(time.RFC3339Nano)
		meta["thinking_duration_ms"] = max(int64(1), thinkEnd.Sub(clock.firstThink).Milliseconds())
	}
	if respChars > 0 && !clock.firstDelta.IsZero() {
		respEnd := now
		if clock.lastDelta.After(respEnd) {
			respEnd = clock.lastDelta
		}
		meta["response_start_at"] = clock.firstDelta.UTC().Format(time.RFC3339Nano)
		meta["response_duration_ms"] = max(int64(1), respEnd.Sub(clock.firstDelta).Milliseconds())
	}
	emit(protocol.BridgeEvent{
		ReqID:      reqID,
		Type:       protocol.EventStatus,
		Step:       stepNum,
		Phase:      "llm_step",
		Summary:    summary,
		DurationMs: durMs,
		SessionID:  sid,
		Runner:     RunnerName,
		Meta:       meta,
	})
}
