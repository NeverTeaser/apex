package builtin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func sampleOpenAIToolDef() []map[string]any {
	return []map[string]any{{
		"type": "function",
		"function": map[string]any{
			"name":        "run_shell",
			"description": "run command",
			"parameters":  map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}}},
		},
	}}
}

func TestPreToolTextGateStreamsProgressByDefaultAndGatesStructuredOutput(t *testing.T) {
	t.Run("openai-responses-streams-progress", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, strings.Join([]string{
				`data: {"type":"response.output_text.delta","delta":"我先查询一下车型配置表。"}`,
				`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"run_shell"}}`,
				`data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"command\":\"echo hi\"}"}`,
				`data: {"type":"response.output_item.done","output_index":1,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"run_shell","arguments":"{\"command\":\"echo hi\"}"}}`,
				`data: {"type":"response.completed","response":{"model":"deepseek-v4.1-flash-1214","usage":{"input_tokens":10,"output_tokens":8}}}`,
				`data: [DONE]`,
			}, "\n\n")+"\n\n")
		}))
		defer srv.Close()

		var events []protocol.BridgeEvent
		var usage runtime.TurnUsageAccumulator
		msg, err := CallLLMStream(t.Context(), srv.Client(), LLMStreamRequest{
			ReqID:      "r-gate-resp",
			SessionID:  "s1",
			RunnerName: "builtin-react",
			ModelCfg:   bridgecfg.ModelConfig{Protocol: "openai-responses", BaseURL: srv.URL, APIKey: "sk-test", Model: "deepseek-v4.1-flash-1214", ReasoningEffort: "none"},
			Messages:   []LLMMessage{{Role: "user", Content: "查 A10 配置"}},
			Tools:      sampleOpenAIToolDef(),
		}, &usage, func(ev protocol.BridgeEvent) { events = append(events, ev) })
		if err != nil {
			t.Fatalf("CallLLMStream failed: %v", err)
		}
		if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Function.Name != "run_shell" {
			t.Fatalf("expected 1 run_shell tool call, got %+v", msg.ToolCalls)
		}
		var deltas, thinks strings.Builder
		for _, ev := range events {
			if ev.Type == protocol.EventDelta {
				deltas.WriteString(ev.Content)
			}
			if ev.Type == protocol.EventThinking {
				thinks.WriteString(ev.Content)
			}
		}
		if !strings.Contains(deltas.String(), "我先查询一下车型配置表") {
			t.Fatalf("expected pre-tool progress text streamed as EventDelta, got %q", deltas.String())
		}
		if thinks.Len() != 0 {
			t.Fatalf("expected zero EventThinking demotion in normal mode, got %q", thinks.String())
		}
	})

	t.Run("openai-completions-gates-structured-json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, strings.Join([]string{
				`data: {"model":"qwen-plus","choices":[{"delta":{"content":"好的，我来执行脚本。"}}]}`,
				`data: {"model":"qwen-plus","choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run_shell","arguments":"{\"command\":\"ls\"}"}}]}}]}`,
				`data: [DONE]`,
			}, "\n\n")+"\n\n")
		}))
		defer srv.Close()

		var events []protocol.BridgeEvent
		var usage runtime.TurnUsageAccumulator
		msg, err := CallLLMStream(t.Context(), srv.Client(), LLMStreamRequest{
			ReqID:          "r-gate-chat",
			ModelCfg:       bridgecfg.ModelConfig{Protocol: "openai-completions", BaseURL: srv.URL, APIKey: "sk-test", Model: "qwen-plus", ReasoningEffort: "none"},
			Messages:       []LLMMessage{{Role: "user", Content: "ls"}},
			Tools:          sampleOpenAIToolDef(),
			ResponseFormat: &protocol.ResponseFormat{Type: "json_object"},
		}, &usage, func(ev protocol.BridgeEvent) { events = append(events, ev) })
		if err != nil {
			t.Fatalf("CallLLMStream failed: %v", err)
		}
		if len(msg.ToolCalls) != 1 {
			t.Fatalf("expected 1 tool call, got %+v", msg.ToolCalls)
		}
		for _, ev := range events {
			if ev.Type == protocol.EventDelta {
				t.Fatalf("unexpected EventDelta during structured-output tool step: %q", ev.Content)
			}
		}
	})

	t.Run("anthropic-messages-streams-progress", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, strings.Join([]string{
				`data: {"type":"message_start","message":{"model":"claude-sonnet-4-5","usage":{"input_tokens":12}}}`,
				`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"我先读取配置表。"}}`,
				`data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"run_shell"}}`,
				`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"cat a.csv\"}"}}`,
				`data: [DONE]`,
			}, "\n\n")+"\n\n")
		}))
		defer srv.Close()

		var events []protocol.BridgeEvent
		var usage runtime.TurnUsageAccumulator
		msg, err := CallLLMStream(t.Context(), srv.Client(), LLMStreamRequest{
			ReqID:    "r-gate-anth",
			ModelCfg: bridgecfg.ModelConfig{Protocol: "anthropic-messages", BaseURL: srv.URL, APIKey: "sk-test", Model: "claude-sonnet-4-5", ReasoningEffort: "none"},
			Messages: []LLMMessage{{Role: "user", Content: "read"}},
			Tools:    sampleOpenAIToolDef(),
		}, &usage, func(ev protocol.BridgeEvent) { events = append(events, ev) })
		if err != nil {
			t.Fatalf("CallLLMStream failed: %v", err)
		}
		if len(msg.ToolCalls) != 1 {
			t.Fatalf("expected 1 tool call, got %+v", msg.ToolCalls)
		}
		var deltas strings.Builder
		for _, ev := range events {
			if ev.Type == protocol.EventDelta {
				deltas.WriteString(ev.Content)
			}
		}
		if !strings.Contains(deltas.String(), "我先读取配置表") {
			t.Fatalf("expected anthropic pre-tool progress delta, got %q", deltas.String())
		}
	})

	t.Run("responses-web-search-preserves-pre-search-and-final-delta", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, strings.Join([]string{
				`data: {"type":"response.output_text.delta","delta":"我先搜索一下。"}`,
				`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"web_search_call","id":"ws_1","action":{"query":"A10"}}}`,
				`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"web_search_call","id":"ws_1","status":"completed"}}`,
				`data: {"type":"response.output_text.delta","delta":"最终结论：A10 有 5 款车型。"}`,
				`data: [DONE]`,
			}, "\n\n")+"\n\n")
		}))
		defer srv.Close()

		var evs []protocol.BridgeEvent
		var usage runtime.TurnUsageAccumulator
		_, err := CallLLMStream(t.Context(), srv.Client(), LLMStreamRequest{
			ReqID:     "r-gate-ws",
			ModelCfg:  bridgecfg.ModelConfig{Protocol: "openai-responses", BaseURL: srv.URL, APIKey: "sk-test", Model: "gpt-4o"},
			WebSearch: true,
			Messages:  []LLMMessage{{Role: "user", Content: "A10"}},
			Tools:     sampleOpenAIToolDef(),
		}, &usage, func(ev protocol.BridgeEvent) { evs = append(evs, ev) })
		if err != nil {
			t.Fatalf("CallLLMStream failed: %v", err)
		}
		var sawPre, sawWS, sawFinal bool
		for _, ev := range evs {
			if ev.Type == protocol.EventDelta && strings.Contains(ev.Content, "我先搜索一下") {
				sawPre = true
			}
			if ev.Type == protocol.EventToolCall && ev.Tool == "web_search" && ev.ToolCallID == "ws_1" {
				sawWS = true
			}
			if ev.Type == protocol.EventDelta && strings.Contains(ev.Content, "最终结论") {
				sawFinal = true
			}
		}
		if !sawPre || !sawWS || !sawFinal {
			t.Fatalf("expected pre-search delta, web_search tool_call with id, and final delta; got pre=%v ws=%v final=%v", sawPre, sawWS, sawFinal)
		}
	})
}
