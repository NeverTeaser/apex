package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func BenchmarkMCPTurnSession_5Servers_Repeated(b *testing.B) {
	var srvs []*httptest.Server
	var specs []protocol.BridgeRuntimeMCPServer
	for i := 0; i < 5; i++ {
		idx := i
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(5 * time.Millisecond)
			var rpc struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.NewDecoder(r.Body).Decode(&rpc)
			w.Header().Set("Content-Type", "application/json")
			switch rpc.Method {
			case "initialize":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0", "id": rpc.ID,
					"result": map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}},
				})
			case "tools/list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0", "id": rpc.ID,
					"result": map[string]any{"tools": []map[string]any{
						{"name": fmt.Sprintf("query_%d", idx), "description": "mock tool", "inputSchema": map[string]any{"type": "object"}},
					}},
				})
			default:
				w.WriteHeader(http.StatusAccepted)
			}
		}))
		srvs = append(srvs, s)
		specs = append(specs, protocol.BridgeRuntimeMCPServer{
			Slug:      fmt.Sprintf("mcp-%d", idx),
			Transport: "http",
			Endpoint:  s.URL,
		})
	}
	defer func() {
		for _, s := range srvs {
			s.Close()
		}
	}()

	ws := b.TempDir()
	// Warm once so pooled implementations measure steady-state turn cost.
	warm := NewTurnSession(context.Background(), ws, specs)
	warm.Close()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sess := NewTurnSession(context.Background(), ws, specs)
		if len(sess.OpenAIToolsSchema()) != 5 {
			b.Fatalf("expected 5 tools, got %d", len(sess.OpenAIToolsSchema()))
		}
		sess.Close()
	}
}
