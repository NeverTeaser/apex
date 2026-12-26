package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func srvHTTP(t *testing.T, fn http.HandlerFunc) *httptest.Server {
	s := httptest.NewServer(fn)
	t.Cleanup(s.Close)
	return s
}

func stepSrv(t *testing.T, steps ...http.HandlerFunc) *httptest.Server {
	var n atomic.Int32
	return srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		steps[min(int(n.Add(1))-1, len(steps)-1)](w, r)
	})
}

func decMap(r *http.Request) (m map[string]any) { _ = json.NewDecoder(r.Body).Decode(&m); return }

func wJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func sse(lines ...string) http.HandlerFunc {
	body := "data: " + strings.Join(lines, "\n\ndata: ") + "\n\n"
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(body))
	}
}

func TestAnthropicMessagesStreamAndNonStreaming(t *testing.T) {
	hdrs, b1, b2 := []string(nil), map[string]any(nil), map[string]any(nil)
	srv := stepSrv(t,
		func(w http.ResponseWriter, r *http.Request) {
			hdrs, b1 = append(hdrs, r.URL.Path+"|"+r.Header.Get("x-api-key")+"|"+r.Header.Get("anthropic-version")), decMap(r)
			sse(
				`{"type":"message_start","message":{"model":"claude-sonnet-4","usage":{"input_tokens":120,"output_tokens":5,"cache_read_input_tokens":40,"cache_creation_input_tokens":10}}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"inspect workspace"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_step1"}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Checking file..."}}`,
				`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"read_file"}}`,
				`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`,
				`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"note.txt\"}"}}`,
				`{"type":"message_delta","usage":{"output_tokens":35}}`,
				`[DONE]`,
			)(w, r)
		},
		func(w http.ResponseWriter, r *http.Request) {
			hdrs, b2 = append(hdrs, r.URL.Path), decMap(r)
			wJSON(w, map[string]any{
				"model":   "claude-sonnet-4",
				"content": []map[string]any{{"type": "thinking", "thinking": "summarizing"}, {"type": "text", "text": "The file says hello anthropic."}},
				"usage":   map[string]any{"input_tokens": 80, "output_tokens": 15, "cache_read_input_tokens": 20},
			})
		},
	)
	mcfg := bridgecfg.ModelConfig{BaseURL: srv.URL + "/v1", APIKey: "sk-ant-test", Model: "claude-sonnet-4", Protocol: "anthropic-messages", AuthHeaderMode: "x-api-key", MaxTokens: 8192}
	var usage runtime.TurnUsageAccumulator
	var think, delta strings.Builder
	emit := func(ev protocol.BridgeEvent) {
		switch ev.Type {
		case protocol.EventThinking:
			think.WriteString(ev.Content)
		case protocol.EventDelta:
			delta.WriteString(ev.Content)
		}
	}
	msgs := []LLMMessage{{Role: "system", Content: "sys"}, {Role: "user", Content: "read note.txt"}}
	m1, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{ReqID: "req-ant-1", SessionID: "sess-ant", ModelCfg: mcfg, WebSearch: true, Messages: msgs}, &usage, emit)
	if err != nil || len(m1.ToolCalls) != 1 || m1.ToolCalls[0].ID != "toolu_1" {
		t.Fatalf("step1 failed: err=%v msg=%+v", err, m1)
	}
	msgs = append(msgs, m1, LLMMessage{Role: "tool", ToolCallID: "toolu_1", Name: "read_file", Content: "hello anthropic"})
	m2, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{ReqID: "req-ant-1", SessionID: "sess-ant", ModelCfg: mcfg, WebSearch: true, Messages: msgs}, &usage, emit)
	tRaw, _ := json.Marshal(b1["tools"])
	mRaw, _ := json.Marshal(b2["messages"])
	meta := usage.ToDoneMeta("claude-sonnet-4")
	if err != nil || len(hdrs) != 2 || hdrs[0] != "/v1/messages|sk-ant-test|2023-06-01" || b1["system"] == nil ||
		!strings.Contains(string(tRaw), "web_search_20250305") || !strings.Contains(string(mRaw), `"tool_result"`) ||
		!strings.Contains(string(mRaw), `"toolu_1"`) || !strings.Contains(string(mRaw), `"type":"thinking"`) ||
		!strings.Contains(string(mRaw), `"inspect workspace"`) || !strings.Contains(think.String(), "inspect workspace") ||
		!strings.Contains(think.String(), "summarizing") || !strings.Contains(delta.String(), "hello anthropic") ||
		m2.Content != "The file says hello anthropic." ||
		meta["input_tokens"] != int64(200) || meta["output_tokens"] != int64(50) ||
		meta["cache_read_tokens"] != int64(60) || meta["cache_write_tokens"] != int64(10) {
		t.Fatalf("anthropic turn failed: err=%v hdrs=%v meta=%+v", err, hdrs, meta)
	}
}

func TestOpenAINonStreamingAndStreamOptionsFallback(t *testing.T) {
	var firstSO, secondSO bool
	srv := stepSrv(t,
		func(w http.ResponseWriter, r *http.Request) {
			_, firstSO = decMap(r)["stream_options"]
			http.Error(w, `{"error":"unsupported field stream_options"}`, 400)
		},
		func(w http.ResponseWriter, r *http.Request) {
			_, secondSO = decMap(r)["stream_options"]
			wJSON(w, map[string]any{
				"model":   "compat-llm",
				"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "reasoning_content": "thinking fast", "content": "fallback worked"}}},
				"usage":   map[string]any{"prompt_tokens": 60, "completion_tokens": 12, "prompt_tokens_details": map[string]any{"cached_tokens": 5}},
			})
		},
	)
	var usage runtime.TurnUsageAccumulator
	var think, delta strings.Builder
	msg, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
		ReqID:     "req-fb-1",
		SessionID: "default",
		ModelCfg:  bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "compat-llm", Protocol: "openai-completions"},
		Messages:  []LLMMessage{{Role: "user", Content: "hello"}},
	}, &usage, func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventThinking {
			think.WriteString(ev.Content)
		} else if ev.Type == protocol.EventDelta {
			delta.WriteString(ev.Content)
		}
	})
	meta := usage.ToDoneMeta("compat-llm")
	if err != nil || !firstSO || secondSO || think.String() != "thinking fast" || delta.String() != "fallback worked" || msg.Content != "fallback worked" || meta["input_tokens"] != int64(60) || meta["cache_read_tokens"] != int64(5) {
		t.Fatalf("fallback: err=%v so=(%v,%v) think=%q delta=%q meta=%+v", err, firstSO, secondSO, think.String(), delta.String(), meta)
	}
}

func TestAnthropicDisablesWebSearchThroughProxy(t *testing.T) {
	hdr, body := "", map[string]any(nil)
	up := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		hdr, body = r.Header.Get(proxy.HeaderDisableWebSearch), decMap(r)
		wJSON(w, map[string]any{"model": "claude-sonnet-4", "content": []map[string]any{{"type": "text", "text": "offline answer"}}})
	})
	wsProxy, err := proxy.StartAIWebSearchProxy(t.Context(), up.URL+"/v1")
	if err != nil {
		t.Fatal(err)
	}
	defer wsProxy.Close()
	_, err = CallLLMStream(t.Context(), up.Client(), LLMStreamRequest{
		ReqID:           "req-nows",
		SessionID:       "default",
		ModelCfg:        bridgecfg.ModelConfig{BaseURL: wsProxy.BaseURL(), APIKey: "k", Model: "claude-sonnet-4", Protocol: "anthropic-messages"},
		WebSearch:       false,
		WebSearchForced: true,
		Messages:        []LLMMessage{{Role: "user", Content: "hi"}},
	}, nil, func(protocol.BridgeEvent) {})
	if rawT, _ := json.Marshal(body["tools"]); err != nil || hdr != "" || strings.Contains(string(rawT), "web_search") {
		t.Fatalf("err=%v hdr=%q body=%+v", err, hdr, body)
	}
}

func TestAnthropicThinkingSignatureAndRedactedPassback(t *testing.T) {
	srv := stepSrv(t,
		sse(
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"step one "}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"reasoning"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_abc"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"_123"}}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"enc_blob_xyz"}}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_think_1","name":"read_file"}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a.txt\"}"}}`,
			`[DONE]`,
		),
		func(w http.ResponseWriter, r *http.Request) {
			msgs, _ := decMap(r)["messages"].([]any)
			c, _ := msgs[1].(map[string]any)["content"].([]any)
			b0, b1, b2 := c[0].(map[string]any), c[1].(map[string]any), c[2].(map[string]any)
			if len(msgs) < 3 || len(c) < 3 || b0["type"] != "thinking" || b0["thinking"] != "step one reasoning" || b0["signature"] != "sig_abc_123" || b1["type"] != "redacted_thinking" || b1["data"] != "enc_blob_xyz" || b2["type"] != "tool_use" {
				http.Error(w, `{"error":"invalid thinking"}`, 400)
				return
			}
			wJSON(w, map[string]any{"model": "deepseek-flash", "content": []map[string]any{{"type": "text", "text": "all good"}}})
		},
	)
	mcfg := bridgecfg.ModelConfig{BaseURL: srv.URL + "/v1", APIKey: "k", Model: "deepseek-flash", Protocol: "anthropic-messages"}
	msgs := []LLMMessage{{Role: "user", Content: "read a.txt"}}
	m1, e1 := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{ReqID: "req-t1", SessionID: "s1", ModelCfg: mcfg, Messages: msgs}, nil, func(protocol.BridgeEvent) {})
	msgs = append(msgs, m1, LLMMessage{Role: "tool", ToolCallID: "toolu_think_1", Name: "read_file", Content: "hello"})
	m2, e2 := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{ReqID: "req-t1", SessionID: "s1", ModelCfg: mcfg, Messages: msgs}, nil, func(protocol.BridgeEvent) {})
	if e1 != nil || e2 != nil || m2.Content != "all good" {
		t.Fatalf("thinking passback failed: e1=%v e2=%v m2=%+v", e1, e2, m2)
	}
}

func TestOpenAIReasoningContentPassbackAndINV22WireGuards(t *testing.T) {
	var seen2 []any
	srv := stepSrv(t,
		sse(
			`{"choices":[{"delta":{"reasoning_content":"let me check file"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_r1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"x.txt\"}"}}]}}]}`,
			`[DONE]`,
		),
		func(w http.ResponseWriter, r *http.Request) {
			seen2, _ = decMap(r)["messages"].([]any)
			wJSON(w, map[string]any{"model": "deepseek-reasoner", "choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "done"}}}})
		},
	)
	mcfg := bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "deepseek-reasoner", Protocol: "openai-completions"}
	msgs := []LLMMessage{{Role: "user", Content: "check x.txt"}}
	m1, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{ReqID: "req-oai-r", SessionID: "s1", ModelCfg: mcfg, Messages: msgs}, nil, func(protocol.BridgeEvent) {})
	if err == nil {
		msgs = append(msgs, m1, LLMMessage{Role: "tool", ToolCallID: "call_r1", Name: "read_file", Content: "ok"})
		_, err = CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{ReqID: "req-oai-r", SessionID: "s1", ModelCfg: mcfg, Messages: msgs}, nil, func(protocol.BridgeEvent) {})
	}
	found, leaked := false, false
	for _, it := range seen2 {
		m := it.(map[string]any)
		_, l := m["thinking_blocks"]
		leaked, found = leaked || l, found || (m["role"] == "assistant" && m["reasoning_content"] == "let me check file")
	}
	_, wire := buildAnthropicWire([]chatMessage{
		{Role: "user", Content: "hi"},
		{
			Role:             "assistant",
			ReasoningContent: "unsigned legacy thought",
			ThinkingBlocks: []thinkingBlock{
				{Type: "thinking", Thinking: "no sig here"},
				{Type: "thinking", Thinking: "signed thought", Signature: "sig_ok"},
				{Type: "redacted_thinking", Data: "enc_data"},
			},
			ToolCalls: []toolCall{
				{ID: "t1", Function: toolFunction{Name: "a", Arguments: "null"}},
				{ID: "t2", Function: toolFunction{Name: "b", Arguments: "[1,2,3]"}},
				{ID: "t3", Function: toolFunction{Name: "c", Arguments: "123"}},
			},
		},
	})
	raw, _ := json.Marshal(wire)
	srvS := srvHTTP(t, sse(
		`{"type":"content_block_start","index":-1,"content_block":{"type":"tool_use","id":"neg","name":"read_file"}}`,
		`{"type":"content_block_start","index":1000000000,"content_block":{"type":"tool_use","id":"huge","name":"find_files"}}`,
		`[DONE]`,
	))
	msg, eS := CallLLMStream(context.Background(), srvS.Client(), LLMStreamRequest{
		ReqID:    "req-idx",
		ModelCfg: bridgecfg.ModelConfig{BaseURL: srvS.URL, APIKey: "k", Model: "m", Protocol: "anthropic-messages"},
		Messages: []LLMMessage{{Role: "user", Content: "go"}},
	}, nil, func(protocol.BridgeEvent) {})
	if s := string(raw); err != nil || leaked || !found || strings.Contains(s, "no sig here") || strings.Contains(s, "unsigned legacy thought") || !strings.Contains(s, `"signature":"sig_ok"`) || !strings.Contains(s, `"redacted_thinking"`) || strings.Count(s, `"input":{}`) != 3 || eS != nil || len(msg.ToolCalls) != 2 || msg.ToolCalls[0].ID != "neg" || msg.ToolCalls[1].ID != "huge" {
		t.Fatalf("wire guards failed: err=%v leaked=%v found=%v eS=%v", err, leaked, found, eS)
	}
}

func TestProp_BUG20_OpenAIStreamOptionsRetryExactness(t *testing.T) {
	var mu sync.Mutex
	mode, msg, so := 0, "", []bool(nil)
	srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		_, hasSO := decMap(r)["stream_options"]
		m, n, em := 0, 0, ""
		runtime.WithLock(&mu, func() { so = append(so, hasSO); m, n, em = mode, len(so), msg })
		if m == 0 && n > 1 {
			wJSON(w, map[string]any{"model": "m", "choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "ok"}}}})
		} else {
			http.Error(w, em, runtime.If(m == 3, 500, 400))
		}
	})
	casings := []string{"stream_options", "STREAM_OPTIONS", "Stream_Options"}
	mcfg := bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "m", Protocol: "openai-completions"}
	testutil.Check(t, "BUG-20 OpenAI stream_options 400 retry exactness", 320, 60, func(rng *rand.Rand) [2]string {
		m, s := rng.Intn(4), testutil.RandIdent(rng, 3, 12)
		return [2]string{fmt.Sprint(m), runtime.If(m == 2, s, "bad "+casings[rng.Intn(3)]+": "+s)}
	}, nil, func(tr [2]string) error {
		m := int(tr[0][0] - '0')
		runtime.WithLock(&mu, func() { mode, msg, so = m, tr[1], nil })
		_, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ReqID:    "req",
			ModelCfg: mcfg,
			Messages: []LLMMessage{{Role: "user", Content: "hi"}},
		}, new(runtime.TurnUsageAccumulator), func(protocol.BridgeEvent) {})
		var got []bool
		runtime.WithLock(&mu, func() { got = slices.Clone(so) })
		if (err == nil) != (m == 0) || !slices.Equal(got, runtime.If(m <= 1, []bool{true, false}, []bool{true})) {
			return fmt.Errorf("mode=%d err=%w gotSO=%v", m, err, got)
		}
		return nil
	})
}

func TestProp_BUG26_AnthropicThinkingPreservedAndUsersMerged(t *testing.T) {
	badArgs, roles := []string{`{"k":1}`, `null`, `[1]`, `not-json`}, []string{"system", "user", "user", "assistant", "tool"}
	testutil.Check(t, "BUG-26 Anthropic thinking preserved & users merged", 326, 150, func(rng *rand.Rand) []chatMessage {
		msgs := make([]chatMessage, 2+rng.Intn(14))
		for i := range msgs {
			r := roles[rng.Intn(5)]
			m := chatMessage{Role: r, Content: fmt.Sprintf("%s%d", r[:1], i), ToolCallID: fmt.Sprintf("tu_%d", i)}
			if r == "assistant" {
				m.ReasoningContent = "raw-unsigned"
				for range rng.Intn(4) {
					m.ThinkingBlocks = append(m.ThinkingBlocks, []thinkingBlock{
						{Type: "thinking", Thinking: testutil.RandIdent(rng, 2, 6), Signature: "sig_" + testutil.RandIdent(rng, 2, 6)},
						{Type: "thinking", Thinking: "UNSIG"},
						{Type: "redacted_thinking", Data: "enc_" + testutil.RandIdent(rng, 2, 6)},
					}[rng.Intn(3)])
				}
				if rng.Intn(2) == 0 {
					m.ToolCalls = []toolCall{{ID: fmt.Sprintf("tu_%d", i), Function: toolFunction{Name: "read_file", Arguments: badArgs[rng.Intn(4)]}}}
				}
			}
			msgs[i] = m
		}
		return msgs
	}, nil, func(msgs []chatMessage) error {
		_, wire := buildAnthropicWire(msgs)
		ai := 0
		for i, w := range wire {
			if w["role"] == "system" || (i > 0 && w["role"] == "user" && wire[i-1]["role"] == "user") {
				return fmt.Errorf("wire[%d] bad role=%v", i, w["role"])
			}
			if w["role"] != "assistant" {
				continue
			}
			for ; msgs[ai].Role != "assistant"; ai++ {
			}
			blks, k := w["content"].([]map[string]any), 0
			for _, tb := range msgs[ai].ThinkingBlocks {
				if tb.Type == "redacted_thinking" || tb.Signature != "" {
					if k >= len(blks) || blks[k]["type"] != tb.Type || (tb.Type == "redacted_thinking" && blks[k]["data"] != tb.Data) || (tb.Type == "thinking" && (blks[k]["thinking"] != tb.Thinking || blks[k]["signature"] != tb.Signature)) {
						return fmt.Errorf("thinking mismatch at %d", k)
					}
					k++
				}
			}
			for _, b := range blks {
				if _, ok := b["input"].(map[string]any); (b["type"] == "thinking" && b["signature"] == "") || (b["type"] == "tool_use" && !ok) {
					return fmt.Errorf("invalid block: %+v", b)
				}
			}
			ai++
		}
		return nil
	})
}

func TestProp_BUG27_OpenAIWireReasoningAndNoThinkingBlocks(t *testing.T) {
	roles := []string{"system", "user", "assistant", "tool"}
	testutil.Check(t, "BUG-27 buildOpenAIWireMessages reasoning & no thinking_blocks", 327, 200, func(rng *rand.Rand) []chatMessage {
		msgs := make([]chatMessage, 1+rng.Intn(20))
		for i := range msgs {
			msgs[i] = chatMessage{
				Role:             roles[rng.Intn(4)],
				Content:          testutil.RandString(rng, testutil.AlphaLower, 0, 6),
				ReasoningContent: runtime.If(rng.Intn(2) == 0, testutil.RandIdent(rng, 2, 10), ""),
				ThinkingBlocks:   []thinkingBlock{{Type: "thinking", Thinking: "t", Signature: "s"}},
			}
		}
		return msgs
	}, nil, func(msgs []chatMessage) error {
		lastU := -1
		for i, m := range msgs {
			if m.Role == "user" {
				lastU = i
			}
		}
		for i, w := range buildOpenAIWireMessages(msgs) {
			_, leaked := w["thinking_blocks"]
			rc, hasRC := w["reasoning_content"]
			if wantRC := msgs[i].Role == "assistant" && i > lastU && msgs[i].ReasoningContent != ""; leaked || hasRC != wantRC || (wantRC && rc != msgs[i].ReasoningContent) {
				return fmt.Errorf("msg %d leaked=%v hasRC=%v/%v", i, leaked, hasRC, wantRC)
			}
		}
		return nil
	})
}

func TestNativeWebSearchEventsAcrossProtocols(t *testing.T) {
	t.Run("openai-responses", func(t *testing.T) {
		var paths []string
		var sawFunctionOutput bool
		srv := stepSrv(t,
			func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				sse(
					`{"type":"response.reasoning_summary_text.delta","delta":"checking weather"}`,
					`{"type":"response.output_item.added","output_index":1,"item":{"id":"ws_1","type":"web_search_call","status":"in_progress","action":{"type":"search","query":"杭州明天天气"}}}`,
					`{"type":"response.output_item.done","output_index":1,"item":{"id":"ws_1","type":"web_search_call","status":"completed","action":{"type":"search","query":"杭州明天天气","sources":[{"type":"url","url":"https://www.weather.com.cn/101210101.shtml","title":"中国天气网"}]}}}`,
					`{"type":"response.output_item.added","output_index":2,"item":{"id":"fc_1","type":"function_call","call_id":"call_r1","name":"read_file","status":"in_progress"}}`,
					`{"type":"response.function_call_arguments.delta","output_index":2,"delta":"{\"path\":\"note.txt\"}"}`,
					`{"type":"response.output_item.done","output_index":2,"item":{"id":"fc_1","type":"function_call","call_id":"call_r1","name":"read_file","arguments":"{\"path\":\"note.txt\"}"}}`,
					`{"type":"response.completed","response":{"model":"deepseek-v4","usage":{"input_tokens":120,"output_tokens":30,"input_tokens_details":{"cached_tokens":40}}}}`,
				)(w, r)
			},
			func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				raw, _ := io.ReadAll(r.Body)
				sawFunctionOutput = strings.Contains(string(raw), `"function_call_output"`) && strings.Contains(string(raw), "local note")
				sse(
					`{"type":"response.output_text.delta","delta":"杭州明天小雨 3~6℃"}`,
					`{"type":"response.completed","response":{"model":"deepseek-v4","usage":{"input_tokens":80,"output_tokens":20}}}`,
				)(w, r)
			},
		)
		mcfg := bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "deepseek-v4", Protocol: "openai-responses"}
		var usage runtime.TurnUsageAccumulator
		var evs []protocol.BridgeEvent
		msgs := []LLMMessage{{Role: "user", Content: "明天杭州天气"}}
		m1, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{ReqID: "req-resp", SessionID: "s-resp", ModelCfg: mcfg, WebSearch: true, Messages: msgs}, &usage, func(ev protocol.BridgeEvent) { evs = append(evs, ev) })
		if err != nil || len(m1.ToolCalls) != 1 || m1.ToolCalls[0].Function.Name != "read_file" {
			t.Fatalf("step1 failed: err=%v msg=%+v", err, m1)
		}
		msgs = append(msgs, m1, LLMMessage{Role: "tool", ToolCallID: "call_r1", Name: "read_file", Content: "local note"})
		_, err = CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{ReqID: "req-resp", SessionID: "s-resp", ModelCfg: mcfg, WebSearch: true, Messages: msgs}, &usage, func(ev protocol.BridgeEvent) { evs = append(evs, ev) })
		if err != nil || len(paths) != 2 || paths[0] != "/responses" || !sawFunctionOutput {
			t.Fatalf("responses turn failed: err=%v paths=%v sawOut=%v", err, paths, sawFunctionOutput)
		}
		var sawWSCall, sawWSRes bool
		for _, ev := range evs {
			if ev.Type == protocol.EventToolCall && ev.Tool == "web_search" && strings.Contains(ev.ToolInput, "杭州明天天气") {
				sawWSCall = true
			}
			if ev.Type == protocol.EventToolResult && ev.Tool == "web_search" && strings.Contains(ev.Content, "weather.com.cn") {
				sawWSRes = true
			}
		}
		meta := usage.ToDoneMeta("deepseek-v4")
		if !sawWSCall || !sawWSRes || meta["input_tokens"] != int64(200) || meta["cache_read_tokens"] != int64(40) {
			t.Fatalf("missing web_search events or usage: wsCall=%v wsRes=%v meta=%+v", sawWSCall, sawWSRes, meta)
		}
	})

	t.Run("anthropic-messages", func(t *testing.T) {
		srv := srvHTTP(t, sse(
			`{"type":"message_start","message":{"model":"claude-sonnet-4","usage":{"input_tokens":50}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"go 1.26 release\"}"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","title":"Go 1.26 Release Notes","url":"https://go.dev/doc/go1.26","page_age":"2d"}]}}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Go 1.26 is out."}}`,
			`{"type":"message_delta","usage":{"output_tokens":15}}`,
		))
		var sawCall, sawRes bool
		_, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ReqID:     "req-anth",
			SessionID: "s-anth",
			ModelCfg:  bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "claude-sonnet-4", Protocol: "anthropic-messages"},
			WebSearch: true,
			Messages:  []LLMMessage{{Role: "user", Content: "go 1.26"}},
		}, nil, func(ev protocol.BridgeEvent) {
			if ev.Type == protocol.EventToolCall && ev.Tool == "web_search" && strings.Contains(ev.ToolInput, "go 1.26 release") {
				sawCall = true
			}
			if ev.Type == protocol.EventToolResult && ev.Tool == "web_search" && strings.Contains(ev.Content, "https://go.dev/doc/go1.26") {
				sawRes = true
			}
		})
		if err != nil || !sawCall || !sawRes {
			t.Fatalf("anthropic server web_search failed: err=%v call=%v res=%v", err, sawCall, sawRes)
		}
	})

	t.Run("openai-completions-fallback-and-sources", func(t *testing.T) {
		calls := 0
		srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			raw, _ := io.ReadAll(r.Body)
			if calls == 1 && strings.Contains(string(raw), `"search_options"`) {
				http.Error(w, `{"error":"unknown field search_options"}`, http.StatusBadRequest)
				return
			}
			sse(
				`{"model":"qwen","search_info":{"search_results":[{"title":"杭州天气","url":"https://tianqi.example/hz","site_name":"墨迹天气"}]},"choices":[{"delta":{"content":"明天有雨"}}]}`,
				`[DONE]`,
			)(w, r)
		})
		var sawCall, sawRes bool
		_, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ReqID:     "req-oa",
			SessionID: "s-oa",
			ModelCfg:  bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "qwen", Protocol: "openai-completions"},
			WebSearch: true,
			Messages:  []LLMMessage{{Role: "user", Content: "明天杭州天气"}},
		}, nil, func(ev protocol.BridgeEvent) {
			if ev.Type == protocol.EventToolCall && ev.Tool == "web_search" {
				sawCall = true
			}
			if ev.Type == protocol.EventToolResult && ev.Tool == "web_search" && strings.Contains(ev.Content, "墨迹天气") {
				sawRes = true
			}
		})
		if err != nil || calls != 2 || !sawCall || !sawRes {
			t.Fatalf("openai completions search_info failed: err=%v calls=%d call=%v res=%v", err, calls, sawCall, sawRes)
		}
	})
}

func TestCallLLMStreamSendsStableOpenCodeSessionHeader(t *testing.T) {
	var sessions, uas []string
	srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		sessions = append(sessions, r.Header.Get(proxy.HeaderOpenCodeSession))
		uas = append(uas, r.Header.Get("User-Agent"))
		sse(`{"choices":[{"delta":{"content":"ok"}}]}`, `[DONE]`)(w, r)
	})
	mcfg := bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "test-model", Protocol: "openai-completions"}
	for _, sid := range []string{"conv-a", "conv-a", "conv-b"} {
		upSID := proxy.BuildUpstreamSessionID("default", "opencode-agent", "", sid)
		if _, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ReqID:             "req-1",
			SessionID:         sid,
			UpstreamSessionID: upSID,
			Atespace:          "default",
			TaskName:          "opencode-agent",
			ModelCfg:          mcfg,
			Messages:          []LLMMessage{{Role: "user", Content: "hi"}},
		}, nil, func(protocol.BridgeEvent) {}); err != nil {
			t.Fatal(err)
		}
	}
	if len(sessions) != 3 || sessions[0] == "" || sessions[0] != sessions[1] || sessions[0] == sessions[2] {
		t.Fatalf("expected stable per-session x-opencode-session, got %v", sessions)
	}
	if uas[0] != proxy.DefaultUserAgent {
		t.Fatalf("expected User-Agent=%q, got %q", proxy.DefaultUserAgent, uas[0])
	}
}

func TestReasoningEffortAcrossProtocolsAndFallback(t *testing.T) {
	t.Run("openai-responses sends reasoning.effort and parses reasoning item", func(t *testing.T) {
		var gotBody map[string]any
		srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			sse(
				`{"type":"response.output_item.done","output_index":0,"item":{"id":"rs_1","type":"reasoning","summary":[{"type":"summary_text","text":"brief think"}]}}`,
				`{"type":"response.output_text.delta","delta":"42"}`,
				`{"type":"response.completed","response":{"model":"deepseek-v4.1-flash-1214","usage":{"input_tokens":10,"output_tokens":5}}}`,
			)(w, r)
		})
		var think strings.Builder
		msg, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ReqID: "req-re1", SessionID: "s1",
			ModelCfg: bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "deepseek-v4.1-flash-1214", Protocol: "openai-responses", ReasoningEffort: "low"},
			Messages: []LLMMessage{{Role: "user", Content: "hi"}},
		}, nil, func(ev protocol.BridgeEvent) {
			if ev.Type == protocol.EventThinking {
				think.WriteString(ev.Content)
			}
		})
		rm, _ := gotBody["reasoning"].(map[string]any)
		if err != nil || rm["effort"] != "low" || msg.Content != "42" || think.String() != "brief think" {
			t.Fatalf("unexpected responses reasoning result: err=%v body=%v msg=%+v think=%q", err, gotBody, msg, think.String())
		}
	})

	t.Run("openai-responses retries without reasoning on 400", func(t *testing.T) {
		var calls int
		srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, has := body["reasoning"]; has {
				http.Error(w, `{"error":{"message":"unknown parameter: reasoning.effort"}}`, http.StatusBadRequest)
				return
			}
			sse(`{"type":"response.output_text.delta","delta":"ok"}`, `{"type":"response.completed","response":{"model":"m1"}}`)(w, r)
		})
		msg, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ReqID: "req-re2", SessionID: "s1",
			ModelCfg: bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "m1", Protocol: "openai-responses", ReasoningEffort: "none"},
			Messages: []LLMMessage{{Role: "user", Content: "hi"}},
		}, nil, func(protocol.BridgeEvent) {})
		if err != nil || calls != 2 || msg.Content != "ok" {
			t.Fatalf("expected 400 fallback without reasoning, got err=%v calls=%d msg=%+v", err, calls, msg)
		}
	})

	t.Run("openai-completions sends reasoning_effort and enable_thinking=false for bailian", func(t *testing.T) {
		var bodies []map[string]any
		srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			bodies = append(bodies, b)
			if _, has := b["enable_thinking"]; has {
				http.Error(w, `{"error":{"message":"extra_forbidden: enable_thinking"}}`, http.StatusBadRequest)
				return
			}
			sse(`{"choices":[{"delta":{"content":"fast"}}]}`, `[DONE]`)(w, r)
		})
		msg, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ReqID: "req-re3", SessionID: "s1",
			ModelCfg: bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "deepseek-v4.1-flash-1214-aliyunbailian", Protocol: "openai-completions", ReasoningEffort: "none"},
			Messages: []LLMMessage{{Role: "user", Content: "hi"}},
		}, nil, func(protocol.BridgeEvent) {})
		if err != nil || len(bodies) != 2 || bodies[0]["enable_thinking"] != false || bodies[0]["reasoning_effort"] != "none" || bodies[1]["reasoning_effort"] != "none" || msg.Content != "fast" {
			t.Fatalf("unexpected chat completions reasoning fallback: err=%v bodies=%v msg=%+v", err, bodies, msg)
		}
	})

	t.Run("anthropic-messages sends thinking disabled and enabled budget", func(t *testing.T) {
		var got []map[string]any
		srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			got = append(got, b)
			sse(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`)(w, r)
		})
		for _, eff := range []string{"none", "low"} {
			if _, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
				ReqID: "req-anth-" + eff, SessionID: "s1",
				ModelCfg: bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "claude-sonnet-4", Protocol: "anthropic-messages", ReasoningEffort: eff},
				Messages: []LLMMessage{{Role: "user", Content: "hi"}},
			}, nil, func(protocol.BridgeEvent) {}); err != nil {
				t.Fatalf("anthropic effort=%s failed: %v", eff, err)
			}
		}
		t0, _ := got[0]["thinking"].(map[string]any)
		t1, _ := got[1]["thinking"].(map[string]any)
		if t0["type"] != "disabled" || t1["type"] != "enabled" || t1["budget_tokens"] != float64(2048) {
			t.Fatalf("unexpected anthropic thinking bodies: %v", got)
		}
	})
}

func TestAnthropicPromptCacheBreakpointsAndFallback(t *testing.T) {
	t.Run("attaches ephemeral cache_control to system, last standard tool, and final user block", func(t *testing.T) {
		var got map[string]any
		srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
			got = decMap(r)
			wJSON(w, map[string]any{"model": "claude-sonnet-4", "content": []map[string]any{{"type": "text", "text": "cached ok"}}})
		})
		tools := []map[string]any{
			{"type": "function", "function": map[string]any{"name": "read_file", "description": "read", "parameters": map[string]any{"type": "object"}}},
			{"type": "function", "function": map[string]any{"name": "run_shell", "description": "shell", "parameters": map[string]any{"type": "object"}}},
		}
		msgs := []LLMMessage{
			{Role: "system", Content: "You are a helpful coding agent."},
			{Role: "user", Content: "inspect repo"},
			{Role: "assistant", ToolCalls: []LLMToolCall{{ID: "toolu_1", Function: LLMToolFunction{Name: "run_shell", Arguments: `{"command":"ls"}`}}}},
			{Role: "tool", ToolCallID: "toolu_1", Name: "run_shell", Content: "README.md"},
		}
		msg, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ReqID:     "req-cache-1",
			SessionID: "s1",
			ModelCfg:  bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "claude-sonnet-4", Protocol: "anthropic-messages"},
			WebSearch: true,
			Tools:     tools,
			Messages:  msgs,
		}, nil, func(protocol.BridgeEvent) {})
		if err != nil || msg.Content != "cached ok" {
			t.Fatalf("unexpected result: err=%v msg=%+v", err, msg)
		}
		sysBlocks, ok := got["system"].([]any)
		if !ok || len(sysBlocks) != 1 {
			t.Fatalf("expected system block array with cache_control, got %#v", got["system"])
		}
		sys0, _ := sysBlocks[0].(map[string]any)
		if cc, _ := sys0["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
			t.Fatalf("expected ephemeral cache_control on system block, got %#v", sys0)
		}
		wireTools, _ := got["tools"].([]any)
		if len(wireTools) != 3 {
			t.Fatalf("expected 2 standard tools + 1 web_search tool, got %d", len(wireTools))
		}
		lastStdTool, _ := wireTools[1].(map[string]any)
		wsTool, _ := wireTools[2].(map[string]any)
		if cc, _ := lastStdTool["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
			t.Fatalf("expected cache_control on last standard tool, got %#v", lastStdTool)
		}
		if _, hasWSCC := wsTool["cache_control"]; hasWSCC {
			t.Fatalf("did not expect cache_control on server web_search tool: %#v", wsTool)
		}
		wireMsgs, _ := got["messages"].([]any)
		lastMsg, _ := wireMsgs[len(wireMsgs)-1].(map[string]any)
		lastContent, _ := lastMsg["content"].([]any)
		lastBlock, _ := lastContent[len(lastContent)-1].(map[string]any)
		if cc, _ := lastBlock["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
			t.Fatalf("expected cache_control on last user/tool_result block, got %#v", lastBlock)
		}
	})

	t.Run("falls back to plain system and no cache_control on 400 error", func(t *testing.T) {
		var bodies []map[string]any
		srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
			b := decMap(r)
			bodies = append(bodies, b)
			raw, _ := json.Marshal(b)
			if strings.Contains(string(raw), "cache_control") {
				http.Error(w, `{"error":{"message":"unsupported field cache_control"}}`, http.StatusBadRequest)
				return
			}
			wJSON(w, map[string]any{"model": "compat-anth", "content": []map[string]any{{"type": "text", "text": "fallback ok"}}})
		})
		msg, err := CallLLMStream(context.Background(), srv.Client(), LLMStreamRequest{
			ReqID:     "req-cache-fb",
			SessionID: "s1",
			ModelCfg:  bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "compat-anth", Protocol: "anthropic-messages"},
			Messages:  []LLMMessage{{Role: "system", Content: "sys prompt"}, {Role: "user", Content: "hello"}},
		}, nil, func(protocol.BridgeEvent) {})
		if err != nil || msg.Content != "fallback ok" || len(bodies) != 2 {
			t.Fatalf("expected graceful cache_control fallback: err=%v msg=%+v calls=%d", err, msg, len(bodies))
		}
		if s, ok := bodies[1]["system"].(string); !ok || s != "sys prompt" {
			t.Fatalf("expected plain string system on fallback retry, got %#v", bodies[1]["system"])
		}
	})
}
