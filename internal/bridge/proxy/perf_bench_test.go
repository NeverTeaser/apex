package proxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func makeLargeChatPayload(urlPath string, targetBytes int) []byte {
	msgBody := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 256)
	var msgs []map[string]any
	for total := 0; total < targetBytes; total += len(msgBody) {
		msgs = append(msgs, map[string]any{"role": "user", "content": msgBody})
	}
	payload := map[string]any{
		"model":    "gpt-5",
		"messages": msgs,
		"tools":    []map[string]any{{"type": "function", "name": "read_file", "description": "read a file"}},
	}
	b, _ := json.Marshal(payload)
	_ = urlPath
	return b
}

func BenchmarkInjectNativeWebSearch_1MB_Completions(b *testing.B) {
	body := makeLargeChatPayload("/v1/chat/completions", 1024*1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req, _ := http.NewRequest(http.MethodPost, "http://upstream/v1/chat/completions", bytes.NewReader(body))
		injectNativeWebSearch(req)
		_, _ = io.ReadAll(req.Body)
	}
}

func BenchmarkInjectNativeWebSearch_1MB_Messages(b *testing.B) {
	body := makeLargeChatPayload("/v1/messages", 1024*1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req, _ := http.NewRequest(http.MethodPost, "http://upstream/v1/messages", bytes.NewReader(body))
		injectNativeWebSearch(req)
		_, _ = io.ReadAll(req.Body)
	}
}

func BenchmarkFilterJSONToolsList_200Tools(b *testing.B) {
	tools := make([]map[string]any, 200)
	for i := range tools {
		tools[i] = map[string]any{
			"name":        fmt.Sprintf("tool_%03d", i),
			"description": strings.Repeat("Detailed schema description ", 12),
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":    map[string]any{"type": "string", "description": "file path"},
					"options": map[string]any{"type": "object", "properties": map[string]any{"limit": map[string]any{"type": "integer"}}},
				},
			},
		}
	}
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"tools": tools}})
	allowed := map[string]bool{"tool_001": true, "tool_050": true, "tool_199": true}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := filterJSONToolsList(raw, allowed)
		if len(out) == 0 {
			b.Fatal("empty output")
		}
	}
}
