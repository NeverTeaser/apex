package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestSnapshotSaveRestoreAndStartupScript(t *testing.T) {
	var (
		mu       sync.Mutex
		snapshot []byte
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Bridge-Token") != "tok-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			snapshot = b
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"saved":true}`))
		case http.MethodGet:
			if len(snapshot) == 0 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(snapshot)
		}
	}))
	defer srv.Close()

	ws1 := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws1, "notes.txt"), []byte("hello snapshot"), 0o600)
	_ = os.MkdirAll(filepath.Join(ws1, "src"), 0o750)
	_ = os.WriteFile(filepath.Join(ws1, "src", "main.go"), []byte("package main\n"), 0o600)
	_ = os.MkdirAll(filepath.Join(ws1, "node_modules", "pkg"), 0o750)
	_ = os.WriteFile(filepath.Join(ws1, "node_modules", "pkg", "skip.js"), []byte("ignored"), 0o600)

	exec1 := NewToolExecutor(bridgecfg.Config{
		WorkspaceDir: ws1, PlatformURL: srv.URL, BridgeToken: "tok-1", Atespace: "default", TaskName: "sb-1",
	}, nil)
	out, code, _ := exec1.ExecuteSingleTool(t.Context(), protocol.DownlinkMessage{
		LogicalTask: "agent-a", SessionID: "sess-1", ToolName: InternalToolSnapshotSave, ToolArgs: `{}`,
	})
	if code != 0 || !strings.Contains(out, `"saved":true`) {
		t.Fatalf("snapshot save failed: code=%d out=%s", code, out)
	}

	ws2 := t.TempDir()
	exec2 := NewToolExecutor(bridgecfg.Config{
		WorkspaceDir: ws2, PlatformURL: srv.URL, BridgeToken: "tok-1", Atespace: "default", TaskName: "sb-2",
	}, nil)
	outR, codeR, _ := exec2.ExecuteSingleTool(t.Context(), protocol.DownlinkMessage{
		LogicalTask: "agent-a", SessionID: "sess-1", ToolName: InternalToolSnapshotRestore, ToolArgs: `{}`,
	})
	if codeR != 0 || !strings.Contains(outR, `"restored":true`) {
		t.Fatalf("snapshot restore failed: code=%d out=%s", codeR, outR)
	}
	got, err := os.ReadFile(filepath.Join(ws2, "notes.txt"))
	if err != nil || string(got) != "hello snapshot" {
		t.Fatalf("restored file mismatch: %q err=%v", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(ws2, "node_modules", "pkg", "skip.js")); err == nil {
		t.Fatalf("expected node_modules to be excluded from snapshot")
	}

	// Startup script runs once per container boot and is cached on second call.
	scriptArgs, _ := json.Marshal(map[string]any{"script": "echo ran >> startup_count.log"})
	o1, c1, _ := exec2.ExecuteSingleTool(t.Context(), protocol.DownlinkMessage{
		ToolName: InternalToolRunStartup, ToolArgs: string(scriptArgs),
	})
	if c1 != 0 || !strings.Contains(o1, `"ran":true`) {
		t.Fatalf("first startup_script failed: code=%d out=%s", c1, o1)
	}
	o2, c2, _ := exec2.ExecuteSingleTool(t.Context(), protocol.DownlinkMessage{
		ToolName: InternalToolRunStartup, ToolArgs: string(scriptArgs),
	})
	if c2 != 0 || !strings.Contains(o2, `"cached":true`) {
		t.Fatalf("second startup_script should be cached: code=%d out=%s", c2, o2)
	}
	logRaw, _ := os.ReadFile(filepath.Join(ws2, "startup_count.log"))
	if strings.Count(string(logRaw), "ran") != 1 {
		t.Fatalf("startup script executed multiple times: %q", string(logRaw))
	}
}

func TestRunShellStreamingAndWorkspaceProbes(t *testing.T) {
	ws := t.TempDir()
	execTool := NewToolExecutor(bridgecfg.Config{WorkspaceDir: ws}, nil)

	var (
		mu     sync.Mutex
		chunks []protocol.BridgeEvent
	)
	out, code, _ := execTool.ExecuteSingleToolStream(context.Background(), protocol.DownlinkMessage{
		ReqID: "req-1", ExecID: "exec-1", SessionID: "s1",
		ToolName: "run_shell",
		ToolArgs: `{"command":"echo line-one; echo err-line 1>&2; echo $CI"}`,
	}, func(ev protocol.BridgeEvent) {
		mu.Lock()
		chunks = append(chunks, ev)
		mu.Unlock()
	})
	if code != 0 || !strings.Contains(out, "line-one") || !strings.Contains(out, "true") {
		t.Fatalf("run_shell stream unexpected output: code=%d out=%q", code, out)
	}
	mu.Lock()
	var combined bytes.Buffer
	for _, ev := range chunks {
		if ev.Type == protocol.EventToolOutput {
			combined.WriteString(ev.Content)
		}
	}
	mu.Unlock()
	if !strings.Contains(combined.String(), "line-one") || !strings.Contains(combined.String(), "err-line") {
		t.Fatalf("expected streamed tool_output events, got %q", combined.String())
	}

	// Initialize git repo and test tree / read / diff probes.
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@example.com")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v %s", args, err, string(b))
		}
	}
	runGit("init")
	_ = os.WriteFile(filepath.Join(ws, "app.txt"), []byte("v1\n"), 0o600)
	runGit("add", "app.txt")
	runGit("commit", "-m", "init")
	_ = os.WriteFile(filepath.Join(ws, "app.txt"), []byte("v1\nv2\n"), 0o600)

	treeOut, treeCode, _ := execTool.ExecuteSingleTool(t.Context(), protocol.DownlinkMessage{ToolName: InternalToolWSTree, ToolArgs: `{}`})
	if treeCode != 0 || !strings.Contains(treeOut, `"app.txt"`) || !strings.Contains(treeOut, `"is_git":true`) {
		t.Fatalf("ws_tree failed: code=%d out=%s", treeCode, treeOut)
	}
	readOut, readCode, _ := execTool.ExecuteSingleTool(t.Context(), protocol.DownlinkMessage{ToolName: InternalToolWSRead, ToolArgs: `{"path":"app.txt"}`})
	if readCode != 0 || !strings.Contains(readOut, `v2`) {
		t.Fatalf("ws_read failed: code=%d out=%s", readCode, readOut)
	}
	diffOut, diffCode, _ := execTool.ExecuteSingleTool(t.Context(), protocol.DownlinkMessage{ToolName: InternalToolWSDiff, ToolArgs: `{}`})
	if diffCode != 0 || !strings.Contains(diffOut, `+v2`) {
		t.Fatalf("ws_diff failed: code=%d out=%s", diffCode, diffOut)
	}
}
