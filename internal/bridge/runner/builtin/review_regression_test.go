package builtin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestReview_AnthropicStreamingToolUseWithEmptyInputPlaceholder(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"type":"message_start","message":{"model":"claude-sonnet","usage":{"input_tokens":10,"output_tokens":0}}}`,
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_1","name":"read_file","input":{}}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a.txt\"}"}}`,
		`data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu_2","name":"hub_list_agents","input":{}}}`,
		`data: {"type":"message_delta","usage":{"output_tokens":20}}`,
		`data: {"type":"message_stop"}`,
	}, "\n\n") + "\n\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(sse))
	}))
	defer srv.Close()

	r := New(bridgecfg.Config{WorkspaceDir: t.TempDir(), Model: bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "claude-sonnet", Protocol: "anthropic"}}, nil)
	r.httpClient = srv.Client()
	var usage runtime.TurnUsageAccumulator
	msg, err := r.callAnthropicMessagesStream(context.Background(), "req-1", &persistedSession{SessionID: "s1", Messages: []chatMessage{{Role: "user", Content: "hi"}}}, &turnRuntime{model: "claude-sonnet"}, &usage, func(protocol.BridgeEvent) {})
	if err != nil {
		t.Fatalf("callAnthropicMessagesStream: %v", err)
	}
	if len(msg.ToolCalls) != 2 {
		t.Fatalf("expected 2 tool calls, got %d", len(msg.ToolCalls))
	}
	var args map[string]string
	if err := json.Unmarshal([]byte(msg.ToolCalls[0].Function.Arguments), &args); err != nil || args["path"] != "a.txt" {
		t.Fatalf("corrupted streaming tool_use arguments: %q err=%v", msg.ToolCalls[0].Function.Arguments, err)
	}
	if msg.ToolCalls[1].Function.Arguments != "{}" {
		t.Fatalf("zero-arg streaming tool_use arguments = %q, want {}", msg.ToolCalls[1].Function.Arguments)
	}
}

func TestReview_ParseAnthropicDeltaFastShortSliceNoPanic(t *testing.T) {
	for _, sample := range []string{
		`{"type":"content_block_delta","index":1,"delta":{"type":"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi\\"}}`,
	} {
		if _, _, _, ok := parseAnthropicDeltaFast([]byte(sample)); ok {
			t.Fatalf("expected fast-path rejection for %s", sample)
		}
	}
}

func TestReview_ExecGrepSearchAnchorsCRLFAndTrailingNewline(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "sample.txt"), []byte("alpha\r\nfoo\r\nbar\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := New(bridgecfg.Config{WorkspaceDir: ws}, nil)

	out, code := r.execGrepSearch("^foo$", ".", "", false, 50)
	if code != 0 || !strings.Contains(out, "sample.txt:2: foo") {
		t.Fatalf("expected anchored CRLF match on line 2, got code=%d out=%q", code, out)
	}
	out2, code2 := r.execGrepSearch("^$", ".", "", false, 50)
	if code2 != 0 || strings.Contains(out2, "sample.txt:4:") {
		t.Fatalf("unexpected phantom line N+1 on trailing newline: code=%d out=%q", code2, out2)
	}
}
