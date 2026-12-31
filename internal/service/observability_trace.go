package service

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func truncateRunes(s string, maxRunes int) (string, int) {
	count := utf8.RuneCountInString(s)
	if count > maxRunes {
		for i, n := 0, 0; i < len(s); n++ {
			if n == maxRunes {
				return s[:i] + "…", count
			}
			_, w := utf8.DecodeRuneInString(s[i:])
			i += w
		}
	}
	return s, count
}

func parseMetaTime(meta map[string]any, key string) (time.Time, bool) {
	if meta == nil {
		return time.Time{}, false
	}
	if raw, _ := meta[key].(string); raw != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

func eventStartTime(rec domain.RunEventRecord, base time.Time) time.Time {
	endTs := nonZeroTime(rec.CreatedAt, nonZeroTime(rec.Event.Timestamp, base))
	if parsed, ok := parseMetaTime(rec.Event.Meta, "start_at"); ok {
		return parsed
	}
	if rec.Event.DurationMs > 0 {
		if start := endTs.Add(-time.Duration(rec.Event.DurationMs) * time.Millisecond); !start.Before(base) {
			return start
		}
	}
	return endTs
}

func resolveLLMStepSplitTime(meta map[string]any, stStart, stEnd time.Time, durMs, thinkChars, respChars int64, isToolStep bool) time.Time {
	if respStart, ok := parseMetaTime(meta, "response_start_at"); ok && respStart.After(stStart) && respStart.Before(stEnd) {
		return respStart
	}
	if thinkDur := anyInt64(meta["thinking_duration_ms"]); thinkDur > 0 && thinkDur < durMs {
		if cand := stStart.Add(time.Duration(thinkDur) * time.Millisecond); cand.After(stStart) && cand.Before(stEnd) {
			return cand
		}
	}
	if durMs < 2 {
		return stEnd
	}
	var thinkMs int64
	if isToolStep && respChars <= 0 {
		thinkMs = max(int64(1), (durMs*4)/5)
	} else {
		totalChars := max(int64(1), thinkChars) + max(int64(1), respChars)
		thinkMs = max(int64(1), (durMs*max(int64(1), thinkChars))/totalChars)
	}
	thinkMs = min(thinkMs, durMs-1)
	return stStart.Add(time.Duration(thinkMs) * time.Millisecond)
}

func buildTraceSpans(run domain.AgentRun, events []domain.RunEventRecord, deliveries []domain.WebhookDelivery) []domain.TraceSpan {
	type burst struct {
		buf        strings.Builder
		step       int
		start, end time.Time
	}
	spans, base, spanIdx := make([]domain.TraceSpan, 0, 8), run.CreatedAt, 0
	addSpan := func(id, kind, name, status string, step int, start, end time.Time, dur int64, in, out string, meta map[string]any) {
		if !strings.HasPrefix(id, "wh-") {
			spanIdx++
			id = fmt.Sprintf("%s-%s-%d", run.ID, id, spanIdx)
		}
		spans = append(spans, domain.TraceSpan{ID: id, Kind: kind, Step: step, Name: name, Status: status, StartAt: start, EndAt: end, OffsetMs: max(int64(0), start.Sub(base).Milliseconds()), DurationMs: dur, Input: in, Output: out, Meta: meta})
	}
	if len(events) > 0 {
		firstStart := eventStartTime(events[0], base)
		if waitMs := firstStart.Sub(base).Milliseconds(); waitMs >= 50 {
			addSpan("queue", "queue", "等待响应", "ok", 0, base, firstStart, waitMs, "", "", nil)
		}
	}
	var think, delta burst
	streamedThinkSteps := map[int]bool{}
	streamedRespIdx := map[int]int{}
	llmStepRespIdx := map[int]int{}
	llmStepToolIdx := map[int]int{}
	addBurst := func(b *burst, step int, ts time.Time, text string) {
		b.start, b.end = nonZeroTime(b.start, ts), ts
		if step > 0 {
			b.step = step
		}
		b.buf.WriteString(text)
	}
	flushBurstWithMeta := func(b *burst, prefix, kind string, isResp bool, trackStreamed bool, meta map[string]any) {
		if b.start.IsZero() {
			return
		}
		raw := b.buf.String()
		if !isResp {
			raw = strings.TrimSpace(raw)
			streamedThinkSteps[b.step] = true
		}
		preview, charLen := truncateRunes(raw, 2000)
		addSpan(prefix, kind, pick(isResp, fmt.Sprintf("生成回复 · %d 字", charLen), "模型思考"), "ok", b.step, b.start, b.end, max(int64(1), b.end.Sub(b.start).Milliseconds()), "", preview, meta)
		if isResp && trackStreamed {
			streamedRespIdx[b.step] = len(spans) - 1
		}
		b.buf.Reset()
		b.step, b.start, b.end = 0, time.Time{}, time.Time{}
	}
	flushBurst := func(b *burst, prefix, kind string, isResp bool) {
		flushBurstWithMeta(b, prefix, kind, isResp, true, nil)
	}
	flushAll := func() { flushBurst(&think, "think", "thinking", false); flushBurst(&delta, "resp", "response", true) }
	emitLLMStep := func(rec domain.RunEventRecord, ts time.Time) {
		ev := rec.Event
		stStart := eventStartTime(rec, base)
		dur := max(int64(1), cmp.Or(ev.DurationMs, ts.Sub(stStart).Milliseconds()))
		stepNum := max(1, ev.Step)
		thinkPreview := strings.TrimSpace(strVal(ev.Meta["thinking_preview"]))
		respPreview := strings.TrimSpace(strVal(ev.Meta["response_preview"]))
		thinkChars := anyInt64(ev.Meta["thinking_chars"])
		respChars := anyInt64(ev.Meta["response_chars"])
		toolCalls := anyInt64(ev.Meta["tool_calls"])
		baseMeta := map[string]any{}
		for _, k := range []string{"model", "input_tokens", "output_tokens", "cache_read_tokens"} {
			if v, ok := ev.Meta[k]; ok {
				baseMeta[k] = v
			}
		}
		hasThink := (thinkPreview != "" || thinkChars > 0) && !streamedThinkSteps[ev.Step]
		hasResp := respPreview != "" || respChars > 0
		thinkName := fmt.Sprintf("第 %d 步 · 模型思考", stepNum)
		addThinkSpan := func(start, end time.Time, extraMeta map[string]any) {
			tm := maps.Clone(extraMeta)
			if tm == nil {
				tm = map[string]any{}
			}
			if thinkChars > 0 {
				tm["thinking_chars"] = thinkChars
			}
			addSpan("think", "thinking", thinkName, "ok", ev.Step, start, end, max(int64(1), end.Sub(start).Milliseconds()), "", thinkPreview, pick(len(tm) > 0, tm, nil))
		}
		if toolCalls == 0 && hasResp {
			respMeta := maps.Clone(baseMeta)
			if respChars > 0 {
				respMeta["response_chars"] = respChars
			}
			respName := fmt.Sprintf("第 %d 步 · 生成最终回复", stepNum)
			if idx, ok := streamedRespIdx[ev.Step]; ok && idx >= 0 && idx < len(spans) {
				spans[idx].Name = respName
				if len(respMeta) > 0 {
					spans[idx].Meta = respMeta
				}
				llmStepRespIdx[ev.Step] = idx
				return
			}
			if hasThink {
				splitAt := resolveLLMStepSplitTime(ev.Meta, stStart, ts, dur, thinkChars, respChars, false)
				addThinkSpan(stStart, splitAt, nil)
				addSpan("resp", "response", respName, "ok", ev.Step, splitAt, ts, max(int64(1), ts.Sub(splitAt).Milliseconds()), "", respPreview, pick(len(respMeta) > 0, respMeta, nil))
				llmStepRespIdx[ev.Step] = len(spans) - 1
				return
			}
			addSpan("resp", "response", respName, "ok", ev.Step, stStart, ts, dur, "", respPreview, pick(len(respMeta) > 0, respMeta, nil))
			llmStepRespIdx[ev.Step] = len(spans) - 1
			return
		}
		if toolCalls > 0 {
			toolMeta := maps.Clone(baseMeta)
			toolMeta["tool_calls"] = toolCalls
			if respChars > 0 {
				toolMeta["response_chars"] = respChars
			}
			toolName := defaultStr(ev.Summary, fmt.Sprintf("第 %d 步 · 决策调用 %d 个工具", stepNum, toolCalls))
			if hasThink {
				splitAt := resolveLLMStepSplitTime(ev.Meta, stStart, ts, dur, thinkChars, respChars, true)
				addThinkSpan(stStart, splitAt, nil)
				addSpan("llm", "llm_step", toolName, "ok", ev.Step, splitAt, ts, max(int64(1), ts.Sub(splitAt).Milliseconds()), "", respPreview, toolMeta)
				llmStepToolIdx[ev.Step] = len(spans) - 1
				return
			}
			addSpan("llm", "llm_step", toolName, "ok", ev.Step, stStart, ts, dur, "", respPreview, toolMeta)
			llmStepToolIdx[ev.Step] = len(spans) - 1
			return
		}
		if hasThink {
			addThinkSpan(stStart, ts, baseMeta)
			return
		}
		addSpan("llm", "llm_step", defaultStr(ev.Summary, fmt.Sprintf("第 %d 步 · 模型推理", stepNum)), "ok", ev.Step, stStart, ts, dur, "", firstNonEmpty(respPreview, thinkPreview), pick(len(baseMeta) > 0, baseMeta, nil))
	}
	var openTools []openToolSpan
	artSpanIdx := map[string]int{}
	for _, rec := range events {
		ev, ts := rec.Event, nonZeroTime(rec.CreatedAt, nonZeroTime(rec.Event.Timestamp, base))
		switch ev.Type {
		case protocol.EventStatus:
			switch ev.Phase {
			case "llm_step":
				flushBurst(&think, "think", "thinking", false)
				if anyInt64(ev.Meta["tool_calls"]) > 0 && !delta.start.IsZero() && delta.step == ev.Step {
					delta.buf.Reset()
					delta.step, delta.start, delta.end = 0, time.Time{}, time.Time{}
				} else {
					flushBurst(&delta, "resp", "response", true)
				}
				emitLLMStep(rec, ts)
			case "sandbox_boot":
				flushAll()
				stStart := eventStartTime(rec, base)
				dur := max(int64(1), cmp.Or(ev.DurationMs, ts.Sub(stStart).Milliseconds()))
				meta := map[string]any{}
				if sb := strVal(ev.Meta["sandbox_task"]); sb != "" {
					meta["sandbox_task"] = sb
				}
				addSpan("boot", "sandbox_boot", defaultStr(ev.Summary, "准备执行环境"), "ok", ev.Step, stStart, ts, dur, "", "", pick(len(meta) > 0, meta, nil))
			case "compaction":
				flushAll()
				outText := firstNonEmpty(strVal(ev.Meta["summary"]), ev.Content)
				addSpan("cmp", "compaction", defaultStr(ev.Summary, defaultStr(ev.Content, "上下文压缩")), "ok", ev.Step, ts, ts, max(int64(1), ev.DurationMs), "", outText, nil)
			}
		case protocol.EventThinking:
			flushBurst(&delta, "resp", "response", true)
			addBurst(&think, ev.Step, ts, ev.Content)
		case protocol.EventDelta:
			flushBurst(&think, "think", "thinking", false)
			addBurst(&delta, ev.Step, ts, ev.Content)
		case protocol.EventMessageCommit:
			flushBurst(&think, "think", "thinking", false)
			kind := cmp.Or(strings.TrimSpace(ev.MessageKind), "progress")
			mergeCommitMeta := func(sp *domain.TraceSpan) {
				if sp.Meta == nil {
					sp.Meta = map[string]any{}
				}
				sp.Meta["message_kind"] = kind
				if ev.MessageID != "" {
					sp.Meta["message_id"] = ev.MessageID
				}
			}
			if kind == "progress" {
				if idx, ok := llmStepToolIdx[ev.Step]; ok && idx >= 0 && idx < len(spans) {
					if raw := strings.TrimSpace(ev.Content); raw != "" {
						preview, _ := truncateRunes(raw, 2000)
						spans[idx].Output = preview
					}
					mergeCommitMeta(&spans[idx])
					delta.buf.Reset()
					delta.step, delta.start, delta.end = 0, time.Time{}, time.Time{}
					break
				}
			} else if idx, ok := llmStepRespIdx[ev.Step]; ok && idx >= 0 && idx < len(spans) {
				if raw := strings.TrimSpace(ev.Content); raw != "" {
					preview, _ := truncateRunes(raw, 2000)
					spans[idx].Output = preview
				}
				mergeCommitMeta(&spans[idx])
				delta.buf.Reset()
				delta.step, delta.start, delta.end = 0, time.Time{}, time.Time{}
				break
			}
			if delta.start.IsZero() && strings.TrimSpace(ev.Content) != "" {
				addBurst(&delta, ev.Step, ts, ev.Content)
			}
			commitMeta := map[string]any{"message_kind": kind}
			if ev.MessageID != "" {
				commitMeta["message_id"] = ev.MessageID
			}
			flushBurstWithMeta(&delta, "resp", "response", true, kind != "progress", commitMeta)
		case protocol.EventToolCall:
			flushAll()
			delete(streamedRespIdx, ev.Step)
			tName := defaultStr(ev.Tool, "tool")
			openTools = append(openTools, openToolSpan{len(spans), ev.Step, tName, ev.ToolCallID, ts})
			meta := map[string]any(nil)
			if ev.ToolCallID != "" {
				meta = map[string]any{"tool_call_id": ev.ToolCallID}
			}
			addSpan("tool", "tool_call", tName, "running", ev.Step, ts, ts, 0, ev.ToolInput, "", meta)
		case protocol.EventToolResult:
			flushAll()
			// Prefer exact ToolCallID matching for parallel tool calls, falling back to same-step FIFO.
			if m := matchOpenToolSpan(openTools, ev.Step, ev.Tool, ev.ToolCallID); m >= 0 || len(openTools) > 0 {
				m = max(0, m)
				ot := openTools[m]
				openTools = slices.Delete(openTools, m, m+1)
				sp := &spans[ot.idx]
				sp.EndAt, sp.DurationMs, sp.ExitCode, sp.Status = ts, max(int64(1), ts.Sub(ot.startAt).Milliseconds()), ev.ExitCode, pick(ev.ExitCode != nil && *ev.ExitCode != 0, "error", "ok")
				sp.Output, _ = truncateRunes(ev.Content, 4000)
			}
		case protocol.EventArtifact:
			flushAll()
			if ev.Artifact != nil {
				dedupKey := cmp.Or(ev.Artifact.Key, ev.Artifact.DownloadPath, ev.Artifact.Filename)
				meta := map[string]any{"size": ev.Artifact.Size, "download_path": ev.Artifact.DownloadPath}
				if idx, exists := artSpanIdx[dedupKey]; exists && idx >= 0 && idx < len(spans) {
					spans[idx].Name = "产出文件: " + ev.Artifact.Filename
					spans[idx].EndAt = ts
					spans[idx].Output = ev.Artifact.Key
					spans[idx].Meta = meta
				} else {
					artSpanIdx[dedupKey] = len(spans)
					addSpan("art", "artifact", "产出文件: "+ev.Artifact.Filename, "ok", ev.Step, ts, ts, 1, "", ev.Artifact.Key, meta)
				}
			}
		case protocol.EventError:
			flushAll()
			addSpan("err", "error", "执行异常", "error", ev.Step, ts, ts, 1, "", ev.Error, nil)
		case protocol.EventDone:
			flushAll()
		}
	}
	flushAll()
	endTs := ptrOr(run.FinishedAt, time.Now().UTC())
	for _, ot := range openTools {
		sp := &spans[ot.idx]
		sp.EndAt, sp.DurationMs = endTs, max(sp.DurationMs, endTs.Sub(ot.startAt).Milliseconds())
		sp.Status = pick(run.Status == "failed" || run.Status == "canceled", "error", pick(run.Status == "completed", "ok", sp.Status))
	}
	for _, d := range deliveries {
		start := pick(d.DurationMs > 0, d.CreatedAt.Add(-time.Duration(d.DurationMs)*time.Millisecond), d.CreatedAt)
		addSpan("wh-"+d.ID, "webhook", fmt.Sprintf("回调通知 (%s)", d.Event), pick(d.Status == "succeeded", "ok", "error"), 0, start, d.CreatedAt, d.DurationMs, d.URL, firstNonEmpty(d.ErrorMessage, d.ResponseBody, fmt.Sprintf("HTTP %d", d.HTTPStatus)), map[string]any{"http_status": d.HTTPStatus, "attempts": d.Attempts, "webhook_id": d.WebhookID})
	}
	return spans
}
