package artifact

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func BenchmarkSyncOutputs_10MB_Unchanged(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(protocol.ArtifactInfo{
			Key:      "default/agent-1/" + r.URL.Query().Get("filename"),
			Filename: r.URL.Query().Get("filename"),
			Size:     n,
		})
	}))
	defer srv.Close()

	ws := b.TempDir()
	outDir := filepath.Join(ws, "outputs")
	_ = os.MkdirAll(outDir, 0o755)
	payload := bytes.Repeat([]byte("A"), 1024*1024)
	for i := 0; i < 10; i++ {
		_ = os.WriteFile(filepath.Join(outDir, fmt.Sprintf("file-%02d.bin", i)), payload, 0o644)
	}

	pub := NewPublisher(srv.URL, "tok", "default", "agent-1", ws)
	pub.httpClient = srv.Client()
	pub.SyncOutputs(context.Background(), "req-init")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pub.SyncOutputs(context.Background(), "req-bench")
	}
}
