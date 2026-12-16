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
		if m.Content != "" || m.Role != "assistant" || len(m.ToolCalls) == 0 {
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

func (r *Runner) callOpenAICompletionsStream(ctx context.Context, reqID string, sess *persistedSession, rt *turnRuntime, usage *runtime.TurnUsageAccumulator, emit runtime.EmitFunc, includeUsage, includeSearchSource bool) (chatMessage, error) {
	reqBody := map[string]any{"model": rt.model, "messages": buildOpenAIWireMessages(sess.Messages), "stream": true}
	if includeUsage {
		reqBody["stream_options"] = map[string]any{"include_usage": true}
	}
	if len(rt.openAITools) > 0 {
		reqBody["tools"] = rt.openAITools
	}
	if rt.webSearchForced || rt.webSearch {
		reqBody["enable_search"] = rt.webSearch
		if rt.webSearch && includeSearchSource {
			reqBody["search_options"] = map[string]any{"enable_source": true}
		}
	}
	resp, err := r.doLLMPost(ctx, r.cfg.Model.EffectiveBaseURLForWebSearch(rt.webSearch)+"/chat/completions", reqBody, rt, false)
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 400:") {
			lowErr := strings.ToLower(err.Error())
			if includeUsage && strings.Contains(lowErr, "stream_options") {
				return r.callOpenAICompletionsStream(ctx, reqID, sess, rt, usage, emit, false, includeSearchSource)
			}
			if includeSearchSource && (strings.Contains(lowErr, "search_options") || strings.Contains(lowErr, "enable_source") || strings.Contains(lowErr, "unknown") || strings.Contains(lowErr, "unrecognized") || strings.Contains(lowErr, "invalid")) {
				return r.callOpenAICompletionsStream(ctx, reqID, sess, rt, usage, emit, includeUsage, false)
			}
		}
		return chatMessage{}, err
	}
	defer resp.Body.Close()
	var fullText, fullThink strings.Builder
	var searchSources []oaSearchResult
	seenSources, searchEmitted := map[string]struct{}{}, false
	fl, toolMap := runtime.NewStreamCoalescer(reqID, sess.SessionID, r.Name(), emit), map[int]*blockAcc{}
	emitNativeSearch := func() {
		if searchEmitted || len(searchSources) == 0 {
			return
		}
		searchEmitted = true
		fl.FlushAll()
		inp, _ := json.Marshal(map[string]any{"query": lastUserQuery(sess.Messages), "source": "ai_gateway"})
		emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventToolCall, Tool: "web_search", ToolInput: string(inp), SessionID: sess.SessionID, Runner: r.Name()})
		zero := 0
		emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventToolResult, Tool: "web_search", Content: formatWebSearchSources(searchSources), ExitCode: &zero, SessionID: sess.SessionID, Runner: r.Name()})
	}
	feed := func(p *oaPayload, fb string, m oaMsg) {
		p.Usage.Record(usage, cmp.Or(p.Model, fb))
		collectOpenAISearchSources(&searchSources, seenSources, p, m)
		if !searchEmitted && len(searchSources) > 0 && fullText.Len() == 0 && fullThink.Len() == 0 {
			emitNativeSearch()
		}
		if think := cmp.Or(m.ReasoningContent, m.Reasoning, m.chatMessage.ReasoningContent); think != "" {
			fullThink.WriteString(think)
			fl.Push(false, []byte(think))
		}
		if m.Content != "" {
			fullText.WriteString(m.Content)
			fl.Push(true, []byte(m.Content))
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
		feed(&res, rt.model, res.Choices[0].Message)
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
				feed(&chunk, "", m)
			}
			return true
		})
	}
	fl.FlushAll()
	emitNativeSearch()
	if err != nil {
		return chatMessage{}, fmt.Errorf("read AI stream: %w", err)
	}
	return chatMessage{Role: "assistant", Content: fullText.String(), ReasoningContent: fullThink.String(), ToolCalls: finalizeToolCalls(toolMap, "call")}, nil
}
