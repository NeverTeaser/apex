package builtin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	oaSearchInfo struct {
		SearchResults []oaSearchResult `json:"search_results"`
	}
	oaMsg struct {
		chatMessage
		ReasoningContent string `json:"reasoning_content"`
		Reasoning        string
		Annotations      []oaAnnotation `json:"annotations"`
	}
	oaPayload struct {
		Model         string
		Choices       []struct{ Message, Delta oaMsg }
		Usage         *runtime.WireUsage
		SearchInfo    *oaSearchInfo     `json:"search_info"`
		SearchResults []oaSearchResult  `json:"search_results"`
		WebSearch     []oaSearchResult  `json:"web_search"`
		Citations     []json.RawMessage `json:"citations"`
	}
)

func buildOpenAIWireMessages(msgs []chatMessage) []map[string]any {
	lastUser, out := -1, make([]map[string]any, len(msgs))
	for i, m := range msgs {
		if m.Role == "user" {
			lastUser = i
		}
	}
	for i, m := range msgs {
		item := map[string]any{"role": m.Role}
		if m.Role == "user" && len(m.Attachments) > 0 {
			item["content"] = buildOpenAIUserContent(m)
		} else if m.Content != "" || m.Role != "assistant" || len(m.ToolCalls) == 0 {
			item["content"] = m.Content
		}
		if len(m.ToolCalls) > 0 {
			item["tool_calls"] = m.ToolCalls
		}
		for k, v := range map[string]string{"tool_call_id": m.ToolCallID, "name": m.Name, "reasoning_content": runtime.If(m.Role == "assistant" && i > lastUser, m.ReasoningContent, "")} {
			if v != "" {
				item[k] = v
			}
		}
		out[i] = item
	}
	return out
}

func collectOpenAISearchSources(dst *[]oaSearchResult, seen map[string]struct{}, p *oaPayload, m oaMsg) {
	if p.SearchInfo != nil {
		for _, it := range p.SearchInfo.SearchResults {
			appendUniqueSearchSource(dst, seen, it)
		}
	}
	for _, it := range p.SearchResults {
		appendUniqueSearchSource(dst, seen, it)
	}
	for _, it := range p.WebSearch {
		appendUniqueSearchSource(dst, seen, it)
	}
	for _, raw := range p.Citations {
		var u string
		if json.Unmarshal(raw, &u) == nil && strings.TrimSpace(u) != "" {
			appendUniqueSearchSource(dst, seen, oaSearchResult{URL: u})
			continue
		}
		var obj oaSearchResult
		if json.Unmarshal(raw, &obj) == nil {
			appendUniqueSearchSource(dst, seen, obj)
		}
	}
	for _, ann := range m.Annotations {
		if ann.URLCitation != nil {
			appendUniqueSearchSource(dst, seen, oaSearchResult{Title: ann.URLCitation.Title, URL: ann.URLCitation.URL})
		}
	}
}

type oaChatStreamFlags struct {
	includeUsage          bool
	includeSearchSource   bool
	includeReasoning      bool
	includeEnableThinking bool
	includeResponseFormat bool
}

func isEnableThinkingCompat(baseURL, model string) bool {
	s := strings.ToLower(baseURL + " " + model)
	for _, kw := range []string{"dashscope", "bailian", "aliyun", "deepseek", "qwen", "glm"} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

func (c *llmClient) callOpenAICompletionsStream(ctx context.Context, reqID string, msgs []chatMessage, opts *llmTurnOpts, usage *runtime.TurnUsageAccumulator, emit runtime.EmitFunc, flags oaChatStreamFlags) (chatMessage, error) {
	wireMsgs := buildOpenAIWireMessages(msgs)
	if hint := formatResponseFormatPrompt(opts.responseFormat); hint != "" {
		if len(wireMsgs) > 0 && wireMsgs[0]["role"] == "system" {
			if cur, _ := wireMsgs[0]["content"].(string); cur != "" {
				wireMsgs[0]["content"] = cur + "\n\n" + hint
			} else {
				wireMsgs[0]["content"] = hint
			}
		} else {
			wireMsgs = append([]map[string]any{{"role": "system", "content": hint}}, wireMsgs...)
		}
	}
	reqBody := map[string]any{"model": opts.model, "messages": wireMsgs, "stream": true}
	if flags.includeResponseFormat {
		if rf := buildOpenAIResponseFormat(opts.responseFormat); rf != nil {
			reqBody["response_format"] = rf
		}
	}
	if flags.includeUsage {
		reqBody["stream_options"] = map[string]any{"include_usage": true}
	}
	if len(opts.openAITools) > 0 {
		reqBody["tools"] = opts.openAITools
	}
	if opts.webSearchForced || opts.webSearch {
		reqBody["enable_search"] = opts.webSearch
		if opts.webSearch && flags.includeSearchSource {
			reqBody["search_options"] = map[string]any{"enable_source": true}
		}
	}
	eff := strings.TrimSpace(c.modelCfg.ReasoningEffort)
	if eff != "" {
		if flags.includeReasoning {
			reqBody["reasoning_effort"] = eff
		}
		if eff == "none" && flags.includeEnableThinking && isEnableThinkingCompat(c.modelCfg.BaseURL, opts.model) {
			reqBody["enable_thinking"] = false
		}
	}
	resp, err := c.doLLMPost(ctx, c.modelCfg.EffectiveBaseURLForWebSearch(opts.webSearch)+"/chat/completions", reqBody, opts, false)
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 400:") {
			lowErr := strings.ToLower(err.Error())
			if flags.includeUsage && strings.Contains(lowErr, "stream_options") {
				next := flags
				next.includeUsage = false
				return c.callOpenAICompletionsStream(ctx, reqID, msgs, opts, usage, emit, next)
			}
			if eff == "none" && flags.includeEnableThinking && isEnableThinkingCompat(c.modelCfg.BaseURL, opts.model) && (strings.Contains(lowErr, "enable_thinking") || strings.Contains(lowErr, "extra_forbidden") || strings.Contains(lowErr, "unknown")) {
				next := flags
				next.includeEnableThinking = false
				return c.callOpenAICompletionsStream(ctx, reqID, msgs, opts, usage, emit, next)
			}
			if eff != "" && flags.includeReasoning && isReasoningParamErr(err) {
				next := flags
				next.includeReasoning = false
				return c.callOpenAICompletionsStream(ctx, reqID, msgs, opts, usage, emit, next)
			}
			if flags.includeResponseFormat && isResponseFormatParamErr(err) {
				next := flags
				next.includeResponseFormat = false
				return c.callOpenAICompletionsStream(ctx, reqID, msgs, opts, usage, emit, next)
			}
			if flags.includeSearchSource && (strings.Contains(lowErr, "search_options") || strings.Contains(lowErr, "enable_source") || strings.Contains(lowErr, "unknown") || strings.Contains(lowErr, "unrecognized") || strings.Contains(lowErr, "invalid")) {
				next := flags
				next.includeSearchSource = false
				return c.callOpenAICompletionsStream(ctx, reqID, msgs, opts, usage, emit, next)
			}
		}
		return chatMessage{}, err
	}
	defer resp.Body.Close()
	var fullText, fullThink strings.Builder
	var searchSources []oaSearchResult
	seenSources, searchEmitted := map[string]struct{}{}, false
	fl, toolMap := runtime.NewStreamCoalescer(reqID, opts.sessionID, c.runner(), emit), map[int]*blockAcc{}
	gate := newPreToolTextGate(shouldGatePreToolText(opts), fl)
	emitNativeSearch := func() {
		if searchEmitted || len(searchSources) == 0 {
			return
		}
		searchEmitted = true
		gate.DemotePending()
		fl.FlushAll()
		wsCallID := reqID + "-ws-1"
		inp, _ := json.Marshal(map[string]any{"query": lastUserQuery(msgs), "source": "ai_gateway"})
		emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventToolCall, Tool: "web_search", ToolCallID: wsCallID, ToolInput: string(inp), SessionID: opts.sessionID, Runner: c.runner()})
		zero := 0
		emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventToolResult, Tool: "web_search", ToolCallID: wsCallID, Content: formatWebSearchSources(searchSources), ExitCode: &zero, SessionID: opts.sessionID, Runner: c.runner()})
	}
	feed := func(p *oaPayload, fb string, m oaMsg, isStream bool) {
		p.Usage.Record(usage, cmp.Or(p.Model, fb))
		collectOpenAISearchSources(&searchSources, seenSources, p, m)
		if !searchEmitted && len(searchSources) > 0 && fullText.Len() == 0 && fullThink.Len() == 0 {
			emitNativeSearch()
		}
		if len(m.ToolCalls) > 0 {
			gate.MarkToolCall()
		}
		if think := cmp.Or(m.ReasoningContent, m.Reasoning, m.chatMessage.ReasoningContent); think != "" {
			fullThink.WriteString(think)
			fl.Push(false, []byte(think))
		}
		if m.Content != "" {
			fullText.WriteString(m.Content)
			gate.PushText([]byte(m.Content), isStream)
		}
		for i, tc := range m.ToolCalls {
			idx := runtime.If(tc.Index == 0 && i > 0, i, tc.Index)
			if toolMap[idx] == nil {
				toolMap[idx] = &blockAcc{typ: "function"}
			}
			acc := toolMap[idx]
			acc.id, acc.typ = cmp.Or(tc.ID, acc.id), cmp.Or(tc.Type, acc.typ)
			acc.a.WriteString(tc.Function.Name)
			acc.b.WriteString(tc.Function.Arguments)
		}
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		var res oaPayload
		if err = json.NewDecoder(resp.Body).Decode(&res); err != nil || len(res.Choices) == 0 {
			return chatMessage{}, fmt.Errorf("decode AI response: %w", err)
		}
		feed(&res, opts.model, res.Choices[0].Message, false)
	} else {
		err = runtime.ScanSSE(resp.Body, func(_, payload []byte) bool {
			if bytes.Equal(payload, []byte("[DONE]")) {
				return false
			}
			var chunk oaPayload
			if json.Unmarshal(payload, &chunk) == nil {
				var m oaMsg
				if len(chunk.Choices) > 0 {
					m = chunk.Choices[0].Delta
				}
				feed(&chunk, "", m, true)
			}
			return true
		})
	}
	if len(toolMap) > 0 {
		gate.MarkToolCall()
	}
	gate.FlushFinal()
	emitNativeSearch()
	if err != nil {
		return chatMessage{}, fmt.Errorf("read AI stream: %w", err)
	}
	return chatMessage{Role: "assistant", Content: fullText.String(), ReasoningContent: fullThink.String(), ToolCalls: finalizeToolCalls(toolMap, "call")}, nil
}
