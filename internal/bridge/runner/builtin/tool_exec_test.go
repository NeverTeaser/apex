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

	"github.com/NeverTeaser/apex/internal/bridge/artifact"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestToolExecutorRunsSkillsEnvArtifactsWithoutSessionJSON(t *testing.T) {
	ws := t.TempDir()
	var uploadedTask, uploadedName string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uploadedTask = r.URL.Query().Get("task")
		uploadedName = r.URL.Query().Get("filename")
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
	if len(arts) != 1 || uploadedTask != "kb-bot" || uploadedName != "report.txt" {
		t.Fatalf("expected artifact attributed to logical task kb-bot, got arts=%+v task=%q name=%q", arts, uploadedTask, uploadedName)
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
