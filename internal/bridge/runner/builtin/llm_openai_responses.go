package builtin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	respAction struct {
		Type    string           `json:"type"`
		Query   string           `json:"query"`
		URL     string           `json:"url"`
		Sources []oaSearchResult `json:"sources"`
	}
	respContentPart struct {
		Type        string         `json:"type"`
		Text        string         `json:"text"`
		Annotations []oaAnnotation `json:"annotations"`
	}
	respOutputItem struct {
		ID        string            `json:"id"`
		Type      string            `json:"type"`
		Status    string            `json:"status"`
		Role      string            `json:"role"`
		CallID    string            `json:"call_id"`
		Name      string            `json:"name"`
		Arguments string            `json:"arguments"`
		Action    *respAction       `json:"action"`
		Content   []respContentPart `json:"content"`
		Summary   []respContentPart `json:"summary"`
	}
	respObject struct {
		Model  string             `json:"model"`
		Status string             `json:"status"`
		Output []respOutputItem   `json:"output"`
		Usage  *runtime.WireUsage `json:"usage"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	respSSEEvent struct {
		Type        string          `json:"type"`
		OutputIndex int             `json:"output_index"`
		Delta       string          `json:"delta"`
		Item        *respOutputItem `json:"item"`
		Response    *respObject     `json:"response"`
	}
)

func buildOpenAIResponsesWire(msgs []chatMessage) (instructions string, input []map[string]any) {
	input = make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case "system":
			instructions += runtime.If(instructions != "", "\n\n", "") + m.Content
		case "user":
			input = append(input, map[string]any{"type": "message", "role": "user", "content": buildResponsesUserContent(m)})
		case "assistant":
			if m.Content != "" {
				input = append(input, map[string]any{
					"type": "message", "role": "assistant",
					"content": []map[string]any{{"type": "output_text", "text": m.Content}},
				})
			}
			for _, tc := range m.ToolCalls {
				input = append(input, map[string]any{
					"type": "function_call", "call_id": tc.ID,
					"name": tc.Function.Name, "arguments": cmp.Or(strings.TrimSpace(tc.Function.Arguments), "{}"),
				})
			}
		case "tool":
			input = append(input, map[string]any{
				"type": "function_call_output", "call_id": m.ToolCallID, "output": m.Content,
			})
		}
	}
	return instructions, input
}

func formatRespWebSearchInput(act *respAction) string {
	m := map[string]any{}
	if act != nil {
		if q := strings.TrimSpace(act.Query); q != "" {
			m["query"] = q
		}
		if u := strings.TrimSpace(act.URL); u != "" {
			m["url"] = u
		}
		if t := strings.TrimSpace(act.Type); t != "" && t != "search" {
			m["action"] = t
		}
	}
	if len(m) == 0 {
		return "{}"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func formatRespWebSearchResult(item *respOutputItem) (string, int) {
	if item == nil {
		return "(no results)", 0
	}
	if strings.EqualFold(item.Status, "failed") || strings.EqualFold(item.Status, "incomplete") {
		return "web_search status: " + item.Status, 1
	}
	var uniq []oaSearchResult
	seen := map[string]struct{}{}
	if item.Action != nil {
		for _, s := range item.Action.Sources {
			appendUniqueSearchSource(&uniq, seen, s)
		}
		if len(uniq) == 0 && strings.TrimSpace(item.Action.URL) != "" {
			appendUniqueSearchSource(&uniq, seen, oaSearchResult{URL: item.Action.URL})
		}
	}
	if len(uniq) > 0 {
		return formatWebSearchSources(uniq), 0
	}
	if item.Action != nil && strings.TrimSpace(item.Action.Query) != "" {
		return "search completed: " + strings.TrimSpace(item.Action.Query), 0
	}
	return "search completed", 0
}

func (c *llmClient) callOpenAIResponsesStream(ctx context.Context, reqID string, msgs []chatMessage, opts *llmTurnOpts, usage *runtime.TurnUsageAccumulator, emit runtime.EmitFunc, includeReasoning bool) (chatMessage, error) {
	tools := make([]map[string]any, 0, len(opts.openAITools)+1)
	for _, t := range opts.openAITools {
		if fn, _ := t["function"].(map[string]any); fn != nil {
			tools = append(tools, map[string]any{"type": "function", "name": fn["name"], "description": fn["description"], "parameters": fn["parameters"]})
		}
	}
	if opts.webSearch {
		tools = append(tools, map[string]any{"type": "web_search"})
	}
	instructions, input := buildOpenAIResponsesWire(msgs)
	reqBody := map[string]any{"model": opts.model, "input": input, "stream": true}
	if tf := buildResponsesTextFormat(opts.responseFormat); tf != nil {
		reqBody["text"] = tf
	}
	if hint := formatResponseFormatPrompt(opts.responseFormat); hint != "" {
		if instructions != "" {
			instructions += "\n\n" + hint
		} else {
			instructions = hint
		}
	}
	if instructions != "" {
		reqBody["instructions"] = instructions
	}
	if len(tools) > 0 {
		reqBody["tools"] = tools
	}
	if c.modelCfg.MaxTokens > 0 {
		reqBody["max_output_tokens"] = c.modelCfg.MaxTokens
	}
	if eff := strings.TrimSpace(c.modelCfg.ReasoningEffort); eff != "" && includeReasoning {
		reqBody["reasoning"] = map[string]any{"effort": eff}
	}
	resp, err := c.doLLMPost(ctx, c.modelCfg.EffectiveBaseURLForWebSearch(opts.webSearch)+"/responses", reqBody, opts, false)
	if err != nil {
		if includeReasoning && strings.TrimSpace(c.modelCfg.ReasoningEffort) != "" && isReasoningParamErr(err) {
			return c.callOpenAIResponsesStream(ctx, reqID, msgs, opts, usage, emit, false)
		}
		return chatMessage{}, err
	}
	defer resp.Body.Close()

	var fullText, fullThink strings.Builder
	fl, toolMap := runtime.NewStreamCoalescer(reqID, opts.sessionID, c.runner(), emit), map[int]*blockAcc{}
	gate := newPreToolTextGate(shouldGatePreToolText(opts), fl)
	wsStarted, wsFinished := map[string]bool{}, map[string]bool{}
	wsKey := func(idx int, item *respOutputItem) string {
		if item != nil && item.ID != "" {
			return item.ID
		}
		return fmt.Sprintf("idx-%d", idx)
	}
	emitWSStart := func(idx int, item *respOutputItem) {
		k := wsKey(idx, item)
		if wsStarted[k] {
			return
		}
		wsStarted[k] = true
		gate.DemotePending()
		fl.FlushAll()
		emit(protocol.BridgeEvent{
			ReqID: reqID, Type: protocol.EventToolCall, Tool: "web_search", ToolCallID: k,
			ToolInput: formatRespWebSearchInput(item.Action), SessionID: opts.sessionID, Runner: c.runner(),
		})
	}
	emitWSDone := func(idx int, item *respOutputItem) {
		k := wsKey(idx, item)
		if !wsStarted[k] {
			emitWSStart(idx, item)
		}
		if wsFinished[k] {
			return
		}
		wsFinished[k] = true
		fl.FlushAll()
		body, code := formatRespWebSearchResult(item)
		emit(protocol.BridgeEvent{
			ReqID: reqID, Type: protocol.EventToolResult, Tool: "web_search", ToolCallID: k,
			Content: body, ExitCode: &code, SessionID: opts.sessionID, Runner: c.runner(),
		})
	}
	handleCompletedItem := func(idx int, item *respOutputItem, isStream bool) {
		if item == nil {
			return
		}
		switch item.Type {
		case "web_search_call":
			emitWSDone(idx, item)
		case "function_call":
			gate.MarkToolCall()
			tc := toolMap[idx]
			if tc == nil {
				tc = &blockAcc{id: cmp.Or(item.CallID, item.ID), typ: "function"}
				toolMap[idx] = tc
			}
			if tc.id == "" {
				tc.id = cmp.Or(item.CallID, item.ID)
			}
			if tc.a.Len() == 0 && item.Name != "" {
				tc.a.WriteString(item.Name)
			}
			if tc.b.Len() == 0 && item.Arguments != "" {
				tc.b.WriteString(item.Arguments)
			}
		case "reasoning":
			if !isStream || fullThink.Len() == 0 {
				for _, p := range append(slices.Clone(item.Content), item.Summary...) {
					if p.Text != "" {
						fullThink.WriteString(p.Text)
						fl.Push(false, []byte(p.Text))
					}
				}
			}
		case "message":
			if !isStream {
				for _, p := range item.Content {
					if p.Text != "" {
						fullText.WriteString(p.Text)
						gate.PushText([]byte(p.Text), false)
					}
				}
			}
		}
	}

	var respErr error
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		var res respObject
		if err = json.NewDecoder(resp.Body).Decode(&res); err != nil {
			return chatMessage{}, fmt.Errorf("decode Responses API response: %w", err)
		}
		if res.Usage != nil {
			res.Usage.Record(usage, cmp.Or(res.Model, opts.model))
		}
		if res.Status == "failed" && res.Error != nil {
			return chatMessage{}, fmt.Errorf("AI gateway response failed: %s", res.Error.Message)
		}
		for i := range res.Output {
			handleCompletedItem(i, &res.Output[i], false)
		}
	} else {
		err = runtime.ScanSSE(resp.Body, func(_, payload []byte) bool {
			if bytes.Equal(payload, []byte("[DONE]")) {
				return false
			}
			var ev respSSEEvent
			if json.Unmarshal(payload, &ev) != nil {
				return true
			}
			switch ev.Type {
			case "response.output_item.added":
				if ev.Item != nil {
					switch ev.Item.Type {
					case "web_search_call":
						emitWSStart(ev.OutputIndex, ev.Item)
					case "function_call":
						gate.MarkToolCall()
						tc := &blockAcc{id: cmp.Or(ev.Item.CallID, ev.Item.ID), typ: "function"}
						tc.a.WriteString(ev.Item.Name)
						toolMap[ev.OutputIndex] = tc
					}
				}
			case "response.reasoning_summary_text.delta", "response.reasoning_text.delta", "response.reasoning.delta":
				if ev.Delta != "" {
					fullThink.WriteString(ev.Delta)
					fl.Push(false, []byte(ev.Delta))
				}
			case "response.output_text.delta":
				if ev.Delta != "" {
					fullText.WriteString(ev.Delta)
					gate.PushText([]byte(ev.Delta), true)
				}
			case "response.function_call_arguments.delta":
				if tc := toolMap[ev.OutputIndex]; tc != nil && ev.Delta != "" {
					tc.b.WriteString(ev.Delta)
				}
			case "response.output_item.done":
				handleCompletedItem(ev.OutputIndex, ev.Item, true)
			case "response.completed":
				if ev.Response != nil && ev.Response.Usage != nil {
					ev.Response.Usage.Record(usage, cmp.Or(ev.Response.Model, opts.model))
				}
			case "response.failed":
				if ev.Response != nil && ev.Response.Error != nil {
					respErr = fmt.Errorf("AI gateway response failed: %s", ev.Response.Error.Message)
				} else {
					respErr = fmt.Errorf("AI gateway response failed")
				}
				return false
			}
			return true
		})
	}
	if len(toolMap) > 0 {
		gate.MarkToolCall()
	}
	gate.FlushFinal()
	if respErr != nil {
		return chatMessage{}, respErr
	}
	if err != nil {
		return chatMessage{}, fmt.Errorf("read AI stream: %w", err)
	}
	return chatMessage{Role: "assistant", Content: fullText.String(), ReasoningContent: fullThink.String(), ToolCalls: finalizeToolCalls(toolMap, "call")}, nil
}
