package builtin

import (
	"context"
	"fmt"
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

func BenchmarkAnthropicStream_5000Chunks(b *testing.B) {
	var sse strings.Builder
	sse.WriteString("data: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-sonnet\",\"usage\":{\"input_tokens\":100,\"output_tokens\":0}}}\n\n")
	sse.WriteString("data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\n")
	for i := 0; i < 2000; i++ {
		sse.WriteString("data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"step reasoning token \"}}\n\n")
	}
	for i := 0; i < 500; i++ {
		sse.WriteString("data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"signature_delta\",\"signature\":\"sigblock1234567890\"}}\n\n")
	}
	sse.WriteString("data: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tu_1\",\"name\":\"write_file\"}}\n\n")
	sse.WriteString("data: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\\\"a.txt\\\",\\\"content\\\":\\\"\"}}\n\n")
	for i := 0; i < 2500; i++ {
		sse.WriteString("data: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"abcdefghij0123456789\"}}\n\n")
	}
	sse.WriteString("data: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"\\\"}\"}}\n\n")
	sse.WriteString("data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":5000}}\n\n")
	sse.WriteString("data: {\"type\":\"message_stop\"}\n\n")
	sseBytes := []byte(sse.String())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(sseBytes)
	}))
	defer srv.Close()

	r := New(bridgecfg.Config{
		WorkspaceDir: b.TempDir(),
		Model:        bridgecfg.ModelConfig{BaseURL: srv.URL, APIKey: "k", Model: "claude-sonnet", Protocol: "anthropic"},
	}, nil)
	r.httpClient = srv.Client()
	sess := &persistedSession{SessionID: "s1", Messages: []chatMessage{{Role: "user", Content: "hi"}}}
	rt := &turnRuntime{model: "claude-sonnet"}
	emit := func(protocol.BridgeEvent) {}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var usage runtime.TurnUsageAccumulator
		msg, err := r.callAnthropicMessagesStream(context.Background(), "req-1", sess, rt, &usage, emit)
		if err != nil || len(msg.ToolCalls) != 1 {
			b.Fatalf("stream failed: err=%v tc=%d", err, len(msg.ToolCalls))
		}
	}
}

func BenchmarkExecGrepSearch_500Files(b *testing.B) {
	ws := b.TempDir()
	line := strings.Repeat("func computeTelemetrySample(ctx context.Context) error { return nil }\n", 120)
	for i := 0; i < 500; i++ {
		dir := filepath.Join(ws, fmt.Sprintf("pkg%02d", i%20))
		_ = os.MkdirAll(dir, 0o755)
		content := line
		if i == 377 {
			content += "const UNIQUE_NEEDLE_SENTINEL_99 = 42\n"
		}
		_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("file_%03d.go", i)), []byte(content), 0o644)
	}
	r := New(bridgecfg.Config{WorkspaceDir: ws}, nil)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, code := r.execGrepSearch("UNIQUE_NEEDLE_SENTINEL_99", ".", "*.go", false, 50)
		if code != 0 || !strings.Contains(out, "file_377.go") {
			b.Fatalf("unexpected grep: code=%d out=%q", code, out)
		}
	}
}

func BenchmarkExecReadFile_4MB_Head50(b *testing.B) {
	ws := b.TempDir()
	var sb strings.Builder
	for i := 0; i < 60000; i++ {
		fmt.Fprintf(&sb, "line %06d: payload text for benchmark read_file head window check\n", i+1)
	}
	_ = os.WriteFile(filepath.Join(ws, "big.log"), []byte(sb.String()), 0o644)
	r := New(bridgecfg.Config{WorkspaceDir: ws}, nil)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, code := r.execReadFile("big.log", 1, 50)
		if code != 0 || !strings.Contains(out, "line 000050") {
			b.Fatalf("unexpected read: code=%d", code)
		}
	}
}
