package builtin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	anthBlock struct {
		Type, Text, Thinking, Signature, Data, ID, Name string
		ToolUseID                                       string          `json:"tool_use_id"`
		Input                                           json.RawMessage `json:"input"`
		Content                                         json.RawMessage `json:"content"`
	}
	anthEvent struct {
		Type, Model string
		Index       int
		Content     []anthBlock
		Message     *struct {
			Model string
			Usage *runtime.WireUsage
		}
		Usage        *runtime.WireUsage
		ContentBlock anthBlock `json:"content_block"`
		Delta        struct {
			Type, Text, Thinking, Signature string
			PartialJSON                     string `json:"partial_json"`
		}
	}
)

var anthropicDeltaSpecs = [...]struct {
	k byte
	p []byte
}{{'k', []byte(`thinking_delta","thinking":"`)}, {'j', []byte(`input_json_delta","partial_json":"`)}, {'s', []byte(`signature_delta","signature":"`)}, {'t', []byte(`text_delta","text":"`)}}

func formatAnthropicWebSearchResult(raw json.RawMessage) (string, int) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "(no results)", 0
	}
	if trimmed[0] == '[' {
		var items []oaSearchResult
		if json.Unmarshal(trimmed, &items) == nil && len(items) > 0 {
			var uniq []oaSearchResult
			seen := map[string]struct{}{}
			for _, it := range items {
				appendUniqueSearchSource(&uniq, seen, it)
			}
			if len(uniq) > 0 {
				return formatWebSearchSources(uniq), 0
			}
		}
	} else if trimmed[0] == '{' {
		var errObj struct {
			Type      string `json:"type"`
			ErrorCode string `json:"error_code"`
		}
		if json.Unmarshal(trimmed, &errObj) == nil && strings.Contains(errObj.Type, "error") {
			return "web_search error: " + cmp.Or(errObj.ErrorCode, errObj.Type), 1
		}
	}
	s := string(trimmed)
	if len(s) > 2000 {
		s = s[:2000] + "..."
	}
	return s, 0
}

func buildAnthropicWire(msgs []chatMessage) (sysPrompt string, out []map[string]any) {
	pushUser := func(c any) {
		if n := len(out); n > 0 && out[n-1]["role"] == "user" {
			prev, ok := out[n-1]["content"].([]map[string]any)
			if !ok {
				prev = []map[string]any{{"type": "text", "text": fmt.Sprint(out[n-1]["content"])}}
			}
			cur, ok2 := c.([]map[string]any)
			out[n-1]["content"] = append(prev, runtime.If(ok2, cur, []map[string]any{{"type": "text", "text": fmt.Sprint(c)}})...)
			return
		}
		out = append(out, map[string]any{"role": "user", "content": c})
	}
	for i := 0; i < len(msgs); i++ {
		switch m := msgs[i]; m.Role {
		case "system":
			sysPrompt += runtime.If(sysPrompt != "", "\n\n", "") + m.Content
		case "user":
			pushUser(buildAnthropicUserContent(m))
		case "assistant":
			blocks := make([]map[string]any, 0, len(m.ThinkingBlocks)+1+len(m.ToolCalls))
			for _, tb := range m.ThinkingBlocks {
				if tb.Type == "redacted_thinking" {
					blocks = append(blocks, map[string]any{"type": "redacted_thinking", "data": tb.Data})
				} else if tb.Signature != "" {
					blocks = append(blocks, map[string]any{"type": "thinking", "thinking": tb.Thinking, "signature": tb.Signature})
				}
			}
			if m.Content != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				inp := map[string]any{}
				if json.Unmarshal([]byte(strings.TrimSpace(tc.Function.Arguments)), &inp) != nil || inp == nil {
					inp = map[string]any{}
				}
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": tc.ID, "name": tc.Function.Name, "input": inp})
			}
			if len(blocks) == 0 {
				blocks = append(blocks, map[string]any{"type": "text", "text": ""})
			}
			out = append(out, map[string]any{"role": "assistant", "content": blocks})
		case "tool":
			var rb []map[string]any
			for ; i < len(msgs) && msgs[i].Role == "tool"; i++ {
				rb = append(rb, map[string]any{"type": "tool_result", "tool_use_id": msgs[i].ToolCallID, "content": msgs[i].Content})
			}
			i--
			pushUser(rb)
		}
	}
	return sysPrompt, out
}

func parseAnthropicDeltaFast(b []byte) (idx int, kind byte, val []byte, ok bool) {
	const pfx, mid = `{"type":"content_block_delta","index":`, `,"delta":{"type":"`
	rest, has := bytes.CutPrefix(b, []byte(pfx))
	c := bytes.IndexByte(rest, ',')
	if !has || !bytes.HasSuffix(b, []byte(`"}}`)) || c <= 0 || c+len(mid) > len(rest)-3 || !bytes.HasPrefix(rest[c:], []byte(mid)) {
		return
	}
	n, err := strconv.Atoi(string(rest[:c]))
	if err != nil {
		return
	}
	for _, sp := range anthropicDeltaSpecs {
		if val, ok = bytes.CutPrefix(rest[c+len(mid):len(rest)-3], sp.p); ok {
			return n, sp.k, val, !bytes.ContainsAny(val, "\"\\")
		}
	}
	return
}

func anthropicThinkingBudget(effort string) int {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "minimal":
		return 1024
	case "low":
		return 2048
	case "medium":
		return 4096
	case "high":
		return 8192
	case "xhigh":
		return 16384
	default:
		return 0
	}
}

type anthStreamFlags struct {
	includeReasoning    bool
	includeCacheControl bool
}

func isAnthropicCacheParamErr(err error) bool {
	if err == nil || !strings.Contains(err.Error(), "HTTP 400:") {
		return false
	}
	low := strings.ToLower(err.Error())
	for _, kw := range []string{"cache_control", "ephemeral"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return strings.Contains(low, "system") && (strings.Contains(low, "string") || strings.Contains(low, "invalid") || strings.Contains(low, "type"))
}

func isAnthropicGenericParamErr(err error) bool {
	if err == nil || !strings.Contains(err.Error(), "HTTP 400:") {
		return false
	}
	low := strings.ToLower(err.Error())
	if strings.Contains(low, "model") && !strings.Contains(low, "cache_control") {
		return false
	}
	for _, kw := range []string{"unknown", "unrecognized", "unsupported", "extra_forbidden"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// attachAnthropicCacheBreakpoints marks up to 3 ephemeral prompt-cache breakpoints:
// system prompt, the last standard tool definition, and the final user/tool_result content block.
func attachAnthropicCacheBreakpoints(reqBody map[string]any, sysPrompt string, tools []map[string]any, toolCacheIdx int, messages []map[string]any) {
	if sysPrompt != "" {
		reqBody["system"] = []map[string]any{{
			"type":          "text",
			"text":          sysPrompt,
			"cache_control": map[string]any{"type": "ephemeral"},
		}}
	}
	if toolCacheIdx >= 0 && toolCacheIdx < len(tools) {
		tools[toolCacheIdx]["cache_control"] = map[string]any{"type": "ephemeral"}
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i]["role"] != "user" {
			continue
		}
		switch c := messages[i]["content"].(type) {
		case string:
			if strings.TrimSpace(c) != "" {
				messages[i]["content"] = []map[string]any{{
					"type":          "text",
					"text":          c,
					"cache_control": map[string]any{"type": "ephemeral"},
				}}
				return
			}
		case []map[string]any:
			for j := len(c) - 1; j >= 0; j-- {
				typ, _ := c[j]["type"].(string)
				if typ == "thinking" || typ == "redacted_thinking" {
					continue
				}
				if typ == "text" {
					if txt, _ := c[j]["text"].(string); strings.TrimSpace(txt) == "" {
						continue
					}
				}
				if typ == "tool_result" {
					if s, ok := c[j]["content"].(string); ok && strings.TrimSpace(s) == "" {
						continue
					}
				}
				c[j]["cache_control"] = map[string]any{"type": "ephemeral"}
				return
			}
		}
	}
}

func (c *llmClient) callAnthropicMessagesStream(ctx context.Context, reqID string, msgs []chatMessage, opts *llmTurnOpts, usage *runtime.TurnUsageAccumulator, emit runtime.EmitFunc, flags anthStreamFlags) (chatMessage, error) {
	tools := make([]map[string]any, 0, len(opts.openAITools)+1)
	for _, t := range opts.openAITools {
		if fn, _ := t["function"].(map[string]any); fn != nil {
			tools = append(tools, map[string]any{"name": fn["name"], "description": fn["description"], "input_schema": fn["parameters"]})
		}
	}
	toolCacheIdx := len(tools) - 1
	if opts.webSearch {
		tools = append(tools, map[string]any{"type": "web_search_20250305", "name": "web_search", "max_uses": 5})
	}
	sysPrompt, messages := buildAnthropicWire(msgs)
	if hint := formatResponseFormatPrompt(opts.responseFormat); hint != "" {
		sysPrompt += runtime.If(sysPrompt != "", "\n\n", "") + hint
	}
	maxTok := runtime.If(c.modelCfg.MaxTokens > 0 && c.modelCfg.MaxTokens <= 16384, c.modelCfg.MaxTokens, 8192)
	reqBody := map[string]any{"model": opts.model, "max_tokens": maxTok, "messages": messages, "stream": true}
	if eff := strings.TrimSpace(c.modelCfg.ReasoningEffort); eff != "" && flags.includeReasoning {
		if eff == "none" {
			reqBody["thinking"] = map[string]any{"type": "disabled"}
		} else if budget := anthropicThinkingBudget(eff); budget > 0 {
			if maxTok <= budget {
				reqBody["max_tokens"] = min(budget+2048, 32768)
			}
			reqBody["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
		}
	}
	if len(tools) > 0 {
		reqBody["tools"] = tools
	}
	if flags.includeCacheControl {
		attachAnthropicCacheBreakpoints(reqBody, sysPrompt, tools, toolCacheIdx, messages)
	} else if sysPrompt != "" {
		reqBody["system"] = sysPrompt
	}
	resp, err := c.doLLMPost(ctx, runtime.EffectiveBaseURL(c.modelCfg.EffectiveBaseURLForWebSearch(opts.webSearch), "anthropic-messages")+"/v1/messages", reqBody, opts, true)
	if err != nil {
		hasReasoning := flags.includeReasoning && strings.TrimSpace(c.modelCfg.ReasoningEffort) != ""
		if flags.includeCacheControl && isAnthropicCacheParamErr(err) {
			flags.includeCacheControl = false
			return c.callAnthropicMessagesStream(ctx, reqID, msgs, opts, usage, emit, flags)
		}
		if hasReasoning && isReasoningParamErr(err) {
			flags.includeReasoning = false
			return c.callAnthropicMessagesStream(ctx, reqID, msgs, opts, usage, emit, flags)
		}
		if flags.includeCacheControl && isAnthropicGenericParamErr(err) {
			flags.includeCacheControl = false
			return c.callAnthropicMessagesStream(ctx, reqID, msgs, opts, usage, emit, flags)
		}
		return chatMessage{}, err
	}
	defer resp.Body.Close()
	var fullText, fullThink strings.Builder
	var st runtime.WireUsage
	stepModel, fl, toolMap, serverToolMap, thinkMap := "", runtime.NewStreamCoalescer(reqID, opts.sessionID, c.runner(), emit), map[int]*blockAcc{}, map[int]*blockAcc{}, map[int]*blockAcc{}
	gate := newPreToolTextGate(shouldGatePreToolText(opts), fl)
	emitServerToolCall := func(st *blockAcc) {
		if st == nil || st.emitted {
			return
		}
		st.emitted = true
		gate.DemotePending()
		fl.FlushAll()
		emit(protocol.BridgeEvent{
			ReqID: reqID, Type: protocol.EventToolCall, Tool: cmp.Or(st.typ, "web_search"), ToolCallID: st.id,
			ToolInput: cmp.Or(strings.TrimSpace(st.b.String()), "{}"), SessionID: opts.sessionID, Runner: c.runner(),
		})
	}
	apply := func(idx int, kind byte, val []byte, allowEarlyRelease bool) {
		if len(val) == 0 {
			return
		}
		if kind == 't' {
			fullText.Write(val)
			gate.PushText(val, allowEarlyRelease)
		} else if kind == 'j' {
			if toolMap[idx] != nil {
				toolMap[idx].b.Write(val)
			} else if serverToolMap[idx] != nil {
				serverToolMap[idx].b.Write(val)
			}
		} else if kind == 'k' || kind == 's' {
			if thinkMap[idx] == nil {
				thinkMap[idx] = &blockAcc{typ: "thinking"}
			}
			if kind == 'k' {
				thinkMap[idx].a.Write(val)
				fl.Push(false, val)
			} else {
				thinkMap[idx].b.Write(val)
			}
		}
	}
	addBlock := func(idx int, cb anthBlock, isStream bool) {
		switch cb.Type {
		case "thinking":
			thinkMap[idx] = &blockAcc{typ: "thinking"}
			apply(idx, 'k', []byte(cb.Thinking), isStream)
			apply(idx, 's', []byte(cb.Signature), isStream)
		case "redacted_thinking":
			thinkMap[idx] = &blockAcc{typ: "redacted_thinking", data: cb.Data}
		case "text":
			apply(idx, 't', []byte(cb.Text), isStream)
		case "tool_use":
			gate.MarkToolCall()
			tc := &blockAcc{id: cb.ID, typ: "function"}
			tc.a.WriteString(cb.Name)
			// Anthropic streaming content_block_start sends placeholder "input":{}, while real args arrive via input_json_delta.
			if !isStream {
				tc.b.Write(cb.Input)
			}
			toolMap[idx] = tc
		case "server_tool_use":
			gate.DemotePending()
			st := &blockAcc{id: cb.ID, typ: cmp.Or(cb.Name, "web_search")}
			if !isStream {
				st.b.Write(cb.Input)
				emitServerToolCall(st)
			}
			serverToolMap[idx] = st
		case "web_search_tool_result":
			gate.DemotePending()
			fl.FlushAll()
			body, code := formatAnthropicWebSearchResult(cb.Content)
			emit(protocol.BridgeEvent{
				ReqID: reqID, Type: protocol.EventToolResult, Tool: "web_search", ToolCallID: cb.ToolUseID,
				Content: body, ExitCode: &code, SessionID: opts.sessionID, Runner: c.runner(),
			})
		}
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		var res anthEvent
		if err = json.NewDecoder(resp.Body).Decode(&res); err != nil {
			return chatMessage{}, fmt.Errorf("decode Anthropic response: %w", err)
		}
		if stepModel = res.Model; res.Usage != nil {
			st = *res.Usage
		}
		for i, b := range res.Content {
			addBlock(i, b, false)
		}
	} else {
		err = runtime.ScanSSE(resp.Body, func(_, payload []byte) bool {
			if bytes.Equal(payload, []byte("[DONE]")) {
				return false
			}
			if idx, kind, val, ok := parseAnthropicDeltaFast(payload); ok {
				apply(idx, kind, val, true)
				return true
			}
			var ev anthEvent
			if json.Unmarshal(payload, &ev) != nil {
				return true
			}
			switch ev.Type {
			case "message_start":
				if ev.Message != nil {
					stepModel = cmp.Or(ev.Message.Model, stepModel)
					if ev.Message.Usage != nil {
						st = *ev.Message.Usage
					}
				}
			case "message_delta":
				if ev.Usage != nil {
					st.InputTokens, st.OutputTokens = cmp.Or(ev.Usage.InputTokens, st.InputTokens), cmp.Or(ev.Usage.OutputTokens, st.OutputTokens)
				}
			case "content_block_start":
				addBlock(ev.Index, ev.ContentBlock, true)
			case "content_block_delta":
				d := ev.Delta
				apply(ev.Index, map[string]byte{"text_delta": 't', "thinking_delta": 'k', "signature_delta": 's', "input_json_delta": 'j'}[d.Type], []byte(cmp.Or(d.Text, d.Thinking, d.Signature, d.PartialJSON)), true)
			case "content_block_stop":
				emitServerToolCall(serverToolMap[ev.Index])
			}
			return true
		})
	}
	for _, idx := range slices.Sorted(maps.Keys(serverToolMap)) {
		emitServerToolCall(serverToolMap[idx])
	}
	if len(toolMap) > 0 {
		gate.MarkToolCall()
	}
	gate.FlushFinal()
	st.Record(usage, cmp.Or(stepModel, opts.model))
	if err != nil {
		return chatMessage{}, fmt.Errorf("read Anthropic stream: %w", err)
	}
	var thinkBlocks []thinkingBlock
	for _, idx := range slices.Sorted(maps.Keys(thinkMap)) {
		x := thinkMap[idx]
		thinkBlocks = append(thinkBlocks, thinkingBlock{x.typ, x.a.String(), x.b.String(), x.data})
		if x.typ == "thinking" {
			fullThink.WriteString(x.a.String())
		}
	}
	return chatMessage{Role: "assistant", Content: fullText.String(), ReasoningContent: fullThink.String(), ThinkingBlocks: thinkBlocks, ToolCalls: finalizeToolCalls(toolMap, "toolu")}, nil
}
