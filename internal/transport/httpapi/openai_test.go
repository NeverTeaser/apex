package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestOpenAICompatibleModelsAndChatCompletions(t *testing.T) {
	ax, meta, hub := testutil.NewMemAX(), testutil.NewMemMeta(), service.NewSessionHub()
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, hub, nil, "").WithMetadataStore(meta)
	ctx := t.Context()

	_ = meta.CreateUser(ctx, domain.User{ID: "u-call", Username: "caller", Role: "member"})
	_ = meta.UpsertTenantMember(ctx, "default", "u-call", "caller")
	meta.AddKey("kak_openai_invoke_key_0123456789", domain.APIKey{ID: "k-oai", UserID: "u-call", TenantID: "default", Scopes: []string{"invoke"}, AllowedAgents: []string{"*"}})
	_, _ = ax.CreateTask(ctx, map[string]any{"metadata": map[string]any{"name": "helper", "atespace": "default"}})

	sess, unreg := hub.RegisterBridge("default", "helper", "builtin-react")
	defer unreg()
	go func() {
		for dm := range sess.Downlink {
			exit0 := 0
			svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: "helper", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventToolCall, Step: 1, Tool: "run_shell", ToolInput: `{"command":"echo ok"}`})
			svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: "helper", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventToolResult, Step: 1, Tool: "run_shell", Content: "ok", ExitCode: &exit0, DurationMs: 12})
			svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: "helper", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventThinking, Step: 2, Content: "hmm"})
			svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: "helper", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventDelta, Step: 2, Content: "Hello from Apex!"})
			svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: "helper", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventDone, Step: 2, Timestamp: time.Now().UTC()})
		}
	}()

	h := NewServer(svc, nil, nil).Handler()

	// 1. GET /v1/models works with invoke-scoped API key.
	reqModels := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	reqModels.Header.Set("Authorization", "Bearer kak_openai_invoke_key_0123456789")
	rrModels := httptest.NewRecorder()
	h.ServeHTTP(rrModels, reqModels)
	if rrModels.Code != http.StatusOK || !strings.Contains(rrModels.Body.String(), `"task:helper"`) {
		t.Fatalf("GET /v1/models failed: %d %s", rrModels.Code, rrModels.Body.String())
	}

	// 2. Non-streaming POST /v1/chat/completions.
	bodyBytes, _ := json.Marshal(map[string]any{
		"model":    "task:helper",
		"user":     "enduser-42",
		"messages": []any{map[string]any{"role": "user", "content": "Say hello"}},
	})
	reqSync := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(bodyBytes))
	reqSync.Header.Set("Authorization", "Bearer kak_openai_invoke_key_0123456789")
	reqSync.Header.Set("Content-Type", "application/json")
	rrSync := httptest.NewRecorder()
	h.ServeHTTP(rrSync, reqSync)
	if rrSync.Code != http.StatusOK {
		t.Fatalf("POST /v1/chat/completions sync failed: %d %s", rrSync.Code, rrSync.Body.String())
	}
	var syncResp map[string]any
	_ = json.Unmarshal(rrSync.Body.Bytes(), &syncResp)
	if syncResp["object"] != "chat.completion" {
		t.Fatalf("unexpected object: %+v", syncResp)
	}
	choices, _ := syncResp["choices"].([]any)
	msg, _ := choices[0].(map[string]any)["message"].(map[string]any)
	if msg["content"] != "Hello from Apex!" {
		t.Fatalf("unexpected completion content: %+v", msg)
	}

	// 3. Streaming POST /v1/chat/completions with reasoning_effort and apex progress chunks.
	streamBytes, _ := json.Marshal(map[string]any{
		"model":            "task:helper",
		"stream":           true,
		"reasoning_effort": "none",
		"messages":         []any{map[string]any{"role": "user", "content": "Stream hello"}},
	})
	reqStream := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(streamBytes))
	reqStream.Header.Set("Authorization", "Bearer kak_openai_invoke_key_0123456789")
	reqStream.Header.Set("Content-Type", "application/json")
	rrStream := httptest.NewRecorder()
	h.ServeHTTP(rrStream, reqStream)
	if rrStream.Code != http.StatusOK {
		t.Fatalf("POST /v1/chat/completions stream failed: %d %s", rrStream.Code, rrStream.Body.String())
	}
	sseBody := rrStream.Body.String()
	for _, want := range []string{`"chat.completion.chunk"`, `"event":"tool_call"`, `"tool":"run_shell"`, `"step":1`, `"reasoning_content":"hmm"`, `"content":"Hello from Apex!"`, `"finish_reason":"stop"`, "data: [DONE]"} {
		if !strings.Contains(sseBody, want) {
			t.Fatalf("stream SSE missing %q\nbody:\n%s", want, sseBody)
		}
	}

	// 3b. Invalid reasoning_effort returns HTTP 400.
	badBytes, _ := json.Marshal(map[string]any{
		"model":            "task:helper",
		"reasoning_effort": "invalid-tier",
		"messages":         []any{map[string]any{"role": "user", "content": "bad"}},
	})
	reqBad := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(badBytes))
	reqBad.Header.Set("Authorization", "Bearer kak_openai_invoke_key_0123456789")
	reqBad.Header.Set("Content-Type", "application/json")
	rrBad := httptest.NewRecorder()
	h.ServeHTTP(rrBad, reqBad)
	if rrBad.Code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 for invalid reasoning_effort, got %d %s", rrBad.Code, rrBad.Body.String())
	}

	// 4. After deleting the agent, all API invocation endpoints must immediately return 404 (not 200 or 90s timeout).
	_ = ax.DeleteTask(ctx, "default", "helper")
	cases := []struct {
		name, method, path, body string
		useAuth                  bool
	}{
		{"invoke", http.MethodPost, "/rpc/v1/agent.invoke", `{"task":"helper","message":"hi"}`, true},
		{"chat_sse", http.MethodPost, "/rpc/v1/agent.invokeStream", `{"task":"helper","message":"hi"}`, true},
		{"openai_sync", http.MethodPost, "/v1/chat/completions", `{"model":"task:helper","messages":[{"role":"user","content":"hi"}]}`, true},
		{"openai_stream", http.MethodPost, "/v1/chat/completions", `{"model":"task:helper","stream":true,"messages":[{"role":"user","content":"hi"}]}`, true},
		{"get_task", http.MethodPost, "/rpc/v1/agent.get", `{"task":"helper"}`, true},
		{"create_session", http.MethodPost, "/rpc/v1/session.create", `{"task":"helper","session_id":"s1"}`, true},
		{"bridge_reconnect", http.MethodGet, "/internal/bridge/stream?atespace=default&task=helper&runner=pi", "", false},
	}
	for _, tc := range cases {
		var bodyReader *bytes.Reader
		if tc.body != "" {
			bodyReader = bytes.NewReader([]byte(tc.body))
		} else {
			bodyReader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(tc.method, tc.path, bodyReader)
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if tc.useAuth {
			req.Header.Set("Authorization", "Bearer kak_openai_invoke_key_0123456789")
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("%s on deleted agent: got HTTP %d, want 404; body=%s", tc.name, rr.Code, rr.Body.String())
		}
	}
}
