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
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/artifact"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestToolExecutorRunsSkillsEnvArtifactsWithoutSessionJSON(t *testing.T) {
	ws := t.TempDir()
	var uploadedTask, uploadedName, uploadedEmit string
	var uploadCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uploadCount++
		uploadedTask = r.URL.Query().Get("task")
		uploadedName = r.URL.Query().Get("filename")
		uploadedEmit = r.URL.Query().Get("emit")
		_ = json.NewEncoder(w).Encode(protocol.ArtifactInfo{
			Key: "default/" + uploadedTask + "/" + uploadedName, Task: uploadedTask, Atespace: "default", Filename: uploadedName, Size: 12,
		})
	}))
	defer srv.Close()

	pub := artifact.NewPublisher(srv.URL, "tok", "default", "sbe-ephem-1", ws)
	te := NewToolExecutor(bridgecfg.Config{WorkspaceDir: ws, Runner: ToolExecRunnerName}, pub)
	if te.Name() != ToolExecRunnerName {
		t.Fatalf("unexpected runner name %q", te.Name())
	}

	// 1. Sync a skill and execute run_shell with session env + write an output artifact.
	args, _ := json.Marshal(map[string]any{
		"command": "cat .agents/skills/demo-skill/SKILL.md && echo ENV=$CUSTOM_TAG && echo 'hello-out' > outputs/report.txt",
	})
	out, code, arts := te.ExecuteSingleTool(context.Background(), protocol.DownlinkMessage{
		Type:        protocol.DownlinkExecTool,
		ReqID:       "req-99",
		ExecID:      "exec-1",
		LogicalTask: "kb-bot",
		ToolName:    "run_shell",
		ToolArgs:    string(args),
		SessionSkills: []protocol.BridgeRuntimeSkill{
			{Name: "demo-skill", Content: "SKILL-CONTENT-OK"},
		},
		SessionEnv: map[string]string{"CUSTOM_TAG": "v42"},
	})
	if code != 0 || !strings.Contains(out, "SKILL-CONTENT-OK") || !strings.Contains(out, "ENV=v42") {
		t.Fatalf("unexpected tool-exec result code=%d out=%q", code, out)
	}
	if len(arts) != 1 || uploadedTask != "kb-bot" || uploadedName != "report.txt" || uploadedEmit != "0" {
		t.Fatalf("expected artifact attributed to logical task kb-bot with emit=0, got arts=%+v task=%q name=%q emit=%q", arts, uploadedTask, uploadedName, uploadedEmit)
	}

	// Read-only tool must skip SyncOutputsForTask even if a new file exists in outputs/.
	_ = os.WriteFile(filepath.Join(ws, "outputs", "later.txt"), []byte("x"), 0o644)
	uploadsBeforeRead := uploadCount
	_, roCode, roArts := te.ExecuteSingleTool(context.Background(), protocol.DownlinkMessage{
		Type: protocol.DownlinkExecTool, ReqID: "req-99", ExecID: "exec-ro", LogicalTask: "kb-bot", ToolName: "read_file", ToolArgs: `{"path":"outputs/report.txt"}`,
	})
	if roCode != 0 || uploadCount != uploadsBeforeRead || len(roArts) != 0 {
		t.Fatalf("read_file should skip output sync: code=%d uploads=%d->%d arts=%+v", roCode, uploadsBeforeRead, uploadCount, roArts)
	}

	// publish_artifact must upload under LogicalTask with emit=0 and return the artifact once.
	pubOut, pubCode, pubArts := te.ExecuteSingleTool(context.Background(), protocol.DownlinkMessage{
		Type: protocol.DownlinkExecTool, ReqID: "req-99", ExecID: "exec-pub", LogicalTask: "kb-bot", ToolName: "publish_artifact", ToolArgs: `{"path":"outputs/later.txt"}`,
	})
	if pubCode != 0 || len(pubArts) != 1 || pubArts[0].Task != "kb-bot" || uploadedTask != "kb-bot" || uploadedEmit != "0" || !strings.Contains(pubOut, "default/kb-bot/later.txt") {
		t.Fatalf("publish_artifact mismatch: code=%d out=%q arts=%+v task=%q emit=%q", pubCode, pubOut, pubArts, uploadedTask, uploadedEmit)
	}

	// Background child holding stdout open must finish via WaitDelay instead of hanging until 45s timeout.
	t0 := time.Now()
	bgOut, bgCode, _ := te.ExecuteSingleTool(context.Background(), protocol.DownlinkMessage{
		Type: protocol.DownlinkExecTool, ReqID: "req-99", ExecID: "exec-bg", LogicalTask: "kb-bot", ToolName: "run_shell", ToolArgs: `{"command":"(sleep 15 &); echo bg-ok","timeout_seconds":20}`,
	})
	if bgCode != 0 || !strings.Contains(bgOut, "bg-ok") || time.Since(t0) > 6*time.Second {
		t.Fatalf("expected background child to finish promptly via WaitDelay, got code=%d out=%q elapsed=%v", bgCode, bgOut, time.Since(t0))
	}

	// 2. Verify path guard rejects .ax access.
	badArgs, _ := json.Marshal(map[string]any{"path": ".ax/artifacts-state.json"})
	_, badCode, _ := te.ExecuteSingleTool(context.Background(), protocol.DownlinkMessage{
		Type: protocol.DownlinkExecTool, ReqID: "req-99", ExecID: "exec-2", ToolName: "read_file", ToolArgs: string(badArgs),
	})
	if badCode == 0 {
		t.Fatal("expected read_file on .ax to be rejected")
	}

	// 3. INV-H1: zero session.json files may exist anywhere under workspace.
	_ = filepath.WalkDir(ws, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == "session.json" {
			t.Fatalf("found forbidden session.json in tool-exec sandbox: %s", p)
		}
		return nil
	})
}

func TestToolExecutorWorkspaceToolsSymlinkGuardsAndPublishArtifact(t *testing.T) {
	dir, outside, ctx := t.TempDir(), t.TempDir(), context.Background()
	_ = os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	writeFiles := func(root string, files map[string][]byte) {
		for p, b := range files {
			fp := filepath.Join(root, p)
			_ = os.MkdirAll(filepath.Dir(fp), 0o755)
			_ = os.WriteFile(fp, b, 0o644)
		}
	}
	writeFiles(outside, map[string][]byte{"host.secret": []byte("secret")})
	writeFiles(dir, map[string][]byte{
		".ax/session.json":          []byte(`{"secret":true}`),
		".git/config":               []byte("secret-git"),
		"node_modules/pkg/index.js": []byte("foo bar"),
		"src/main.go":               []byte("package main\n\nfunc hello() string {\n\treturn \"foo\"\n}\n\nfunc world() string {\n\treturn \"foo\"\n}\n"),
		"README.md":                 []byte("Alpha\nBeta\nGamma\nDelta\n"),
		"empty.txt":                 nil,
		"bin.dat":                   {0x89, 0x50, 0x4e, 0x00, 0x01},
		"short.txt":                 []byte("line1\nline2\n"),
		"big.txt":                   []byte(strings.Repeat("row content\n", 450)),
		"one.txt":                   []byte("match-1\nmatch-2\nmatch-3\n"),
		"summary.md":                []byte("# Done\n"),
	})
	_ = os.Symlink(filepath.Join(outside, "host.secret"), filepath.Join(dir, "escape.txt"))
	_ = os.Symlink(outside, filepath.Join(dir, "escape-dir"))
	_ = os.Symlink(filepath.Join(dir, ".ax/session.json"), filepath.Join(dir, "ax-link.json"))

	te0 := NewToolExecutor(bridgecfg.Config{WorkspaceDir: dir}, nil)
	type toolCase struct {
		tool, args, has, notHas string
		ok                      bool
	}
	for _, tc := range []toolCase{
		{"write_file", `{"path":"hello.txt","content":"hello ax"}`, "wrote", "", true},
		{"read_file", `{"path":"hello.txt"}`, "1: hello ax", "", true},
		{"read_file", `{"path":"../../etc/passwd"}`, "", "", false},
		{"run_shell", `{"command":"cat hello.txt"}`, "hello ax", "", true},
		{"read_file", `{"path":"README.md","start_line":2,"end_line":3}`, "2: Beta\n3: Gamma", "1: Alpha", true},
		{"find_files", `{"pattern":"**/*.go"}`, "src/main.go", "", true},
		{"find_files", `{}`, "README.md", ".git", true},
		{"grep_search", `{"pattern":"FOO","include":"*.go","case_insensitive":true}`, "src/main.go:8:", "node_modules", true},
		{"edit_file", `{"path":"src/main.go","old_text":"foo","new_text":"bar"}`, "", "", false},
		{"edit_file", `{"path":"src/main.go","old_text":"foo","new_text":"bar","replace_all":true}`, "2 replacement", "", true},
		{"read_file", `{"path":"sub"}`, "is a directory", "", false},
		{"read_file", `{"path":"bin.dat"}`, "binary", "", false},
		{"read_file", `{"path":"empty.txt"}`, "(empty file)", "", true},
		{"read_file", `{"path":"short.txt","start_line":5}`, "exceeds total lines", "", false},
		{"read_file", `{"path":"short.txt","start_line":2,"end_line":1}`, "less than start_line", "", false},
		{"read_file", `{"path":"big.txt"}`, "showing lines 1-400 of 450", "", true},
		{"edit_file", `{"path":"short.txt","old_text":"","new_text":"x"}`, "non-empty old_text", "", false},
		{"edit_file", `{"path":"bin.dat","old_text":"P","new_text":"Q"}`, "binary", "", false},
		{"edit_file", `{"path":"short.txt","old_text":"missing","new_text":"x"}`, "not found", "", false},
		{"edit_file", `{"path":"short.txt","old_text":"line2","new_text":"line-two"}`, "1 replacement", "", true},
		{"grep_search", `{"pattern":"match","path":"one.txt","max_results":2}`, "capped at 2 matches", "", true},
		{"grep_search", `{"pattern":"[unclosed"}`, "invalid regex", "", false},
		{"find_files", `{"path":"one.txt"}`, "one.txt", "", true},
		{"nonexistent_tool", `{}`, "unknown tool", "", false},
		{"publish_artifact", `{"path":"summary.md"}`, "not configured", "", false},
	} {
		out, code := te0.executeTool(ctx, nil, "req-1", tc.tool, tc.args)
		if (code == 0) != tc.ok || (tc.has != "" && !strings.Contains(out, tc.has)) || (tc.notHas != "" && strings.Contains(out, tc.notHas)) {
			t.Fatalf("%s %s: code=%d out=%q", tc.tool, tc.args, code, out)
		}
	}
	// INV-06: symlink escape & .ax access guards.
	for _, bad := range []string{"escape.txt", "escape-dir/new.txt", ".ax/session.json", "ax-link.json"} {
		if _, err := te0.resolvePath(bad); err == nil {
			t.Fatalf("resolvePath(%q) should fail", bad)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "src/main.go")); strings.Contains(string(b), "foo") || strings.Count(string(b), "bar") != 2 {
		t.Fatalf("edit_file did not update src/main.go properly")
	}

	// Verify publish_artifact with configured publisher.
	artSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"key": "tasks/default/t1/outputs/summary.md", "size": 7, "download_path": "/rpc/v1/files/artifacts/download?key=summary.md"})
	}))
	defer artSrv.Close()
	tePub := NewToolExecutor(bridgecfg.Config{WorkspaceDir: dir}, artifact.NewPublisher(artSrv.URL, "tok-1", "default", "t1", dir))
	if out, code := tePub.executeTool(ctx, nil, "req-1", "publish_artifact", `{"path":"summary.md"}`); code != 0 || !strings.Contains(out, "tasks/default/t1/outputs/summary.md") {
		t.Fatalf("publish_artifact failed: code=%d out=%q", code, out)
	}
}
