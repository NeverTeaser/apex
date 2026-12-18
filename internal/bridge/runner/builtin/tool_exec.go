package builtin

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/NeverTeaser/apex/internal/bridge/artifact"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const ToolExecRunnerName = "tool-exec"

// ToolExecutor implements a lightweight, LLM-free sandbox tool runner used by lazy sandboxes.
// It never stores chat history (session.json) on disk and never holds AI API keys (INV-H1/INV-H3).
type ToolExecutor struct {
	runner   *Runner
	skillsMu sync.Mutex
}

func NewToolExecutor(cfg bridgecfg.Config, publisher *artifact.Publisher) *ToolExecutor {
	ws := filepath.Clean(cmp.Or(cfg.WorkspaceDir, "/workspace"))
	in := filepath.Join(ws, ".ax")
	_ = os.MkdirAll(in, 0o750)
	rws, _ := filepath.EvalSymlinks(ws)
	return &ToolExecutor{
		runner: &Runner{
			cfg:                  cfg,
			workspaceDir:         ws,
			resolvedWorkspaceDir: cmp.Or(rws, ws),
			internalDir:          in,
			publisher:            publisher,
		},
	}
}

func (t *ToolExecutor) Name() string { return ToolExecRunnerName }

func (t *ToolExecutor) HandleTurn(_ context.Context, _, _, _, _ string, _ runtime.EmitFunc) error {
	return fmt.Errorf("tool-exec sandbox does not run LLM turns directly")
}

// ExecuteSingleTool runs one sandboxed tool call (run_shell / file tools / publish_artifact),
// syncing any attached skill bundles into the sandbox workspace and returning new MinIO artifacts.
func (t *ToolExecutor) ExecuteSingleTool(ctx context.Context, m protocol.DownlinkMessage) (string, int, []protocol.ArtifactInfo) {
	if len(m.SessionSkills) > 0 {
		t.syncSkills(m.SessionSkills)
	}
	allowed := map[string]bool{
		"run_shell": true, "read_file": true, "write_file": true, "edit_file": true,
		"find_files": true, "grep_search": true, "publish_artifact": true,
	}
	rt := &turnRuntime{
		allowedBuiltins: allowed,
		sessionEnv:      m.SessionEnv,
	}
	toolName := strings.TrimSpace(m.ToolName)
	out, code := t.runner.executeTool(ctx, rt, m.ReqID, toolName, m.ToolArgs)
	var arts []protocol.ArtifactInfo
	if t.runner.publisher != nil {
		arts = t.runner.publisher.SyncOutputsForTask(ctx, m.ReqID, m.LogicalTask)
	}
	return out, code, arts
}

func (t *ToolExecutor) syncSkills(skills []protocol.BridgeRuntimeSkill) {
	t.skillsMu.Lock()
	defer t.skillsMu.Unlock()
	skillsDir := filepath.Join(t.runner.internalDir, "skills")
	_ = runtime.CleanAndMaterializeSkills(skillsDir, skills)
	runtime.SyncAgentsSkillsSymlinks(skillsDir, t.runner.workspaceDir)
	if t.runner.workspaceDir == "/workspace" {
		if uh, err := os.UserHomeDir(); err == nil && uh != "" && uh != t.runner.workspaceDir {
			runtime.SyncAgentsSkillsSymlinks(skillsDir, uh)
		}
	}
}
