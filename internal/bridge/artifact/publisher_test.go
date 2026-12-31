package artifact

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestPublisherAllScenarios(t *testing.T) {
	var tries, uploads atomic.Int32
	var tok, ct, fn, body string
	var fail502, briefOnly bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/bridge/artifacts" {
			if fail502 && tries.Add(1) == 1 {
				http.Error(w, "outage", http.StatusBadGateway)
				return
			}
			uploads.Add(1)
			tok, ct, fn = r.Header.Get("X-Bridge-Token"), r.Header.Get("Content-Type"), r.URL.Query().Get("filename")
			raw, _ := io.ReadAll(r.Body)
			body = string(raw)
			_ = json.NewEncoder(w).Encode(protocol.ArtifactInfo{Key: "tasks/default/agent-1/" + fn, Task: "agent-1", Atespace: "default", Filename: fn, Size: int64(len(raw)), SHA256: r.URL.Query().Get("sha256"), DownloadPath: "/api/v1/artifacts/download?key=k1"})
			return
		}
		if key := r.URL.Query().Get("key"); briefOnly && !strings.HasSuffix(key, "brief.txt") {
			http.NotFound(w, r)
		} else if briefOnly {
			_, _ = w.Write([]byte("upstream brief"))
		} else {
			_, _ = w.Write([]byte("body:" + key))
		}
	}))
	defer srv.Close()
	mkPub := func(tok, ws string) *Publisher {
		p := NewPublisher(srv.URL, tok, "default", "agent-1", ws)
		p.httpClient = srv.Client()
		return p
	}
	// 1. PublishFile + 502 retry + Content-Type + path traversal / dir rejection
	fail502 = true
	ws1 := t.TempDir()
	p1, rp := mkPub("secret-tok", ws1), filepath.Join(ws1, "outputs/sub/report.md")
	_ = os.MkdirAll(filepath.Dir(rp), 0o755)
	_ = os.WriteFile(rp, []byte("# Report\nhello\n"), 0o644)
	art, err := p1.PublishFile(context.Background(), "req-1", rp, "")
	_, eEsc := p1.PublishFile(context.Background(), "req-1", "../../etc/passwd", "")
	_, eDir := p1.PublishFile(context.Background(), "req-1", "outputs", "")
	if err != nil || tries.Load() != 2 || tok != "secret-tok" || ct != "text/markdown; charset=utf-8" || fn != "sub/report.md" || body != "# Report\nhello\n" || art.Size != int64(len(body)) || eEsc == nil || eDir == nil {
		t.Fatalf("publish failed: err=%v tries=%d tok=%q ct=%q fn=%q esc=%v dir=%v", err, tries.Load(), tok, ct, fn, eEsc, eDir)
	}
	// 2. SyncOutputs dedup across restart + re-upload on edit + DownloadInputs
	fail502, briefOnly = false, true
	uploads.Store(0)
	ws2 := t.TempDir()
	p2a := mkPub("tok", ws2)
	_ = os.WriteFile(filepath.Join(ws2, "outputs/result.json"), []byte(`{"ok":true}`), 0o644)
	_ = os.WriteFile(filepath.Join(ws2, "outputs/.hidden"), []byte("skip"), 0o644)
	p2a.SyncOutputs(context.Background(), "req-1")
	p2 := mkPub("tok", ws2)
	p2.SyncOutputs(context.Background(), "req-2")
	u1 := uploads.Load()
	_ = os.WriteFile(filepath.Join(ws2, "outputs/result.json"), []byte(`{"ok":false}`), 0o644)
	p2.SyncOutputs(context.Background(), "req-3")
	saved := p2.DownloadInputs(context.Background(), []string{"tasks/default/upstream/outputs/brief.txt", "tasks/default/upstream/outputs/missing.txt"})
	content, err := os.ReadFile(saved[0])
	if u1 != 1 || uploads.Load() != 2 || len(saved) != 1 || filepath.Base(saved[0]) != "brief.txt" || err != nil || string(content) != "upstream brief" {
		t.Fatalf("sync/download: u1=%d u2=%d saved=%v body=%q err=%v", u1, uploads.Load(), saved, content, err)
	}
	// 3. Symlink escape + duplicate basename disambiguation + concurrent SyncOutputs
	briefOnly = false
	uploads.Store(0)
	secret, ws3 := filepath.Join(t.TempDir(), "secret.txt"), t.TempDir()
	_ = os.WriteFile(secret, []byte("topsecret"), 0o644)
	_ = os.Symlink(secret, filepath.Join(ws3, "leak.txt"))
	p3 := mkPub("tok", ws3)
	_, eSym := p3.PublishFile(context.Background(), "req-1", "leak.txt", "")
	saved2 := p3.DownloadInputs(context.Background(), []string{"tasks/default/a/outputs/report.md", "tasks/default/b/outputs/report.md"})
	_ = os.WriteFile(filepath.Join(ws3, "outputs/same.txt"), []byte("data"), 0o644)
	done := make(chan struct{}, 2)
	for range 2 {
		go func() { p3.SyncOutputs(context.Background(), "req-c"); done <- struct{}{} }()
	}
	<-done
	<-done
	if eSym == nil || !strings.Contains(eSym.Error(), "symlink") || len(saved2) != 2 || filepath.Base(saved2[0]) != "report.md" || filepath.Base(saved2[1]) != "report_2.md" || uploads.Load() != 1 {
		t.Fatalf("symlink/dup/concurrent: err=%v saved=%v uploads=%d", eSym, saved2, uploads.Load())
	}
	// 4. SyncOutputs skips __pycache__, hidden dirs, node_modules, and bytecode/temp files
	uploads.Store(0)
	ws4 := t.TempDir()
	p4 := mkPub("tok", ws4)
	for rel, content := range map[string]string{
		"outputs/keep.py":                           "print(1)\n",
		"outputs/sub/report.md":                     "# ok\n",
		"outputs/__pycache__/keep.cpython-312.pyc":  "bytecode",
		"outputs/sub/__pycache__/x.cpython-312.pyo": "bytecode",
		"outputs/.pytest_cache/v/cache/stepwise":    "cache",
		"outputs/node_modules/pkg/index.js":         "module.exports={}",
		"outputs/orphan.pyc":                        "bytecode",
		"outputs/editor.swp":                        "swap",
		"outputs/backup~":                           "tilde",
		"outputs/Thumbs.db":                         "win",
	} {
		full := filepath.Join(ws4, rel)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		_ = os.WriteFile(full, []byte(content), 0o644)
	}
	p4.SyncOutputs(context.Background(), "req-filter")
	if uploads.Load() != 2 {
		t.Fatalf("expected exactly 2 clean artifacts uploaded (keep.py, sub/report.md), got %d", uploads.Load())
	}
}

func TestPublisherRejectsFIFO(t *testing.T) {
	ws := t.TempDir()
	fifoPath := filepath.Join(ws, "outputs", "pipe.fifo")
	_ = os.MkdirAll(filepath.Dir(fifoPath), 0o755)
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	p := NewPublisher("http://127.0.0.1:1", "tok", "default", "agent-1", ws)
	_, err := p.PublishFile(context.Background(), "req-fifo", "outputs/pipe.fifo", "")
	if err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("expected FIFO to be rejected as non-regular file without blocking, got %v", err)
	}
}
