package builtin

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/artifact"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const ToolExecRunnerName = "tool-exec"

// ToolExecutor implements a lightweight, LLM-free sandbox tool runner used by lazy sandboxes.
// It never stores chat history (session.json) on disk and never holds AI API keys (INV-H1/INV-H3).
type ToolExecutor struct {
	workspaceDir         string
	resolvedWorkspaceDir string
	internalDir          string
	platformURL          string
	bridgeToken          string
	atespace             string
	taskName             string
	httpClient           *http.Client
	publisher            *artifact.Publisher
	skillsMu             sync.Mutex
	syncedSkillsFP       string
	downloadedInputs     map[string]bool
	jobs                 *shellJobManager
	leaseMu              sync.Mutex
	activeLeaseGen       int64
}

func NewToolExecutor(cfg bridgecfg.Config, publisher *artifact.Publisher) *ToolExecutor {
	ws := filepath.Clean(cmp.Or(cfg.WorkspaceDir, "/workspace"))
	in := filepath.Join(ws, ".ax")
	_ = os.MkdirAll(in, 0o750)
	rws, _ := filepath.EvalSymlinks(ws)
	return &ToolExecutor{
		workspaceDir:         ws,
		resolvedWorkspaceDir: cmp.Or(rws, ws),
		internalDir:          in,
		platformURL:          strings.TrimRight(strings.TrimSpace(cfg.PlatformURL), "/"),
		bridgeToken:          cfg.BridgeToken,
		atespace:             cmp.Or(strings.TrimSpace(cfg.Atespace), "default"),
		taskName:             strings.TrimSpace(cfg.TaskName),
		httpClient:           &http.Client{Timeout: 45 * time.Second, Transport: runtime.NewBridgeHTTPTransport()},
		publisher:            publisher,
		jobs:                 newShellJobManager(ws),
	}
}

func (t *ToolExecutor) Name() string { return ToolExecRunnerName }

// ActiveJobCount reports the number of currently running background shell jobs so the
// control-plane lease manager keeps the sandbox pinned while jobs remain active.
func (t *ToolExecutor) ActiveJobCount() int {
	if t == nil || t.jobs == nil {
		return 0
	}
	return t.jobs.ActiveCount()
}

func (t *ToolExecutor) checkLeaseGeneration(gen int64) error {
	if gen <= 0 {
		return nil
	}
	t.leaseMu.Lock()
	defer t.leaseMu.Unlock()
	if gen < t.activeLeaseGen {
		return fmt.Errorf("stale sandbox lease generation %d rejected (active=%d)", gen, t.activeLeaseGen)
	}
	if gen > t.activeLeaseGen {
		t.activeLeaseGen = gen
	}
	return nil
}

func (t *ToolExecutor) Close() error {
	if t.jobs != nil {
		return t.jobs.Close()
	}
	return nil
}

func (t *ToolExecutor) HandleTurn(_ context.Context, _, _, _, _ string, _ runtime.EmitFunc) error {
	return fmt.Errorf("tool-exec sandbox does not run LLM turns directly")
}

// ExecuteSingleTool runs one sandboxed tool call (run_shell / file tools / publish_artifact / internal control ops),
// syncing any attached skill bundles into the sandbox workspace and returning new MinIO artifacts.
func (t *ToolExecutor) ExecuteSingleTool(ctx context.Context, m protocol.DownlinkMessage) (string, int, []protocol.ArtifactInfo) {
	return t.ExecuteSingleToolStream(ctx, m, nil)
}

// ExecuteSingleToolStream runs one sandboxed tool call and optionally streams incremental tool_output chunks via emit.
func (t *ToolExecutor) ExecuteSingleToolStream(ctx context.Context, m protocol.DownlinkMessage, emit runtime.EmitFunc) (string, int, []protocol.ArtifactInfo) {
	if err := t.checkLeaseGeneration(m.LeaseGen); err != nil {
		return err.Error(), 1, nil
	}
	toolName := strings.TrimSpace(m.ToolName)
	if toolName == InternalToolExecArgv {
		return t.execArgvStream(ctx, m, emit)
	}
	if strings.HasPrefix(toolName, "__apex_") {
		out, code := t.executeInternalOp(ctx, m, toolName)
		return out, code, nil
	}
	if len(m.SessionSkills) > 0 {
		t.syncSkills(m.SessionSkills)
	}
	if len(m.InputArtifacts) > 0 && t.publisher != nil {
		t.downloadPendingInputs(ctx, m.InputArtifacts)
	}
	out, code, pubArt := t.executeToolStream(ctx, m.SessionEnv, m.ReqID, m.ExecID, m.LogicalTask, m.SessionID, toolName, m.ToolArgs, emit)
	var arts []protocol.ArtifactInfo
	if pubArt != nil {
		arts = append(arts, *pubArt)
	}
	if t.publisher != nil && !isReadOnlySandboxTool(toolName) && toolName != "publish_artifact" {
		for _, a := range t.publisher.SyncOutputsForTask(ctx, m.ReqID, m.LogicalTask) {
			if pubArt != nil && a.Key != "" && a.Key == pubArt.Key {
				continue
			}
			arts = append(arts, a)
		}
	}
	return out, code, arts
}

func isReadOnlySandboxTool(name string) bool {
	switch name {
	case "read_file", "find_files", "grep_search":
		return true
	default:
		return false
	}
}

func skillsFingerprint(skills []protocol.BridgeRuntimeSkill) string {
	h := sha256.New()
	for _, sk := range skills {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x1e", runtime.SanitizeSkillName(sk.Name), strings.TrimSpace(sk.Content), strings.TrimSpace(sk.BundleURL))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (t *ToolExecutor) syncSkills(skills []protocol.BridgeRuntimeSkill) {
	fp := skillsFingerprint(skills)
	t.skillsMu.Lock()
	defer t.skillsMu.Unlock()
	skillsDir := filepath.Join(t.internalDir, "skills")
	if t.syncedSkillsFP == fp {
		if _, err := os.Stat(skillsDir); err == nil {
			return
		}
	}
	if err := runtime.CleanAndMaterializeSkills(skillsDir, skills); err != nil {
		return
	}
	runtime.SyncAgentsSkillsSymlinks(skillsDir, t.workspaceDir)
	if t.workspaceDir == "/workspace" {
		if uh, err := os.UserHomeDir(); err == nil && uh != "" && uh != t.workspaceDir {
			runtime.SyncAgentsSkillsSymlinks(skillsDir, uh)
		}
	}
	t.syncedSkillsFP = fp
}

func (t *ToolExecutor) downloadPendingInputs(ctx context.Context, keys []string) {
	t.skillsMu.Lock()
	if t.downloadedInputs == nil {
		t.downloadedInputs = map[string]bool{}
	}
	var pending []string
	for _, k := range keys {
		if k = strings.TrimSpace(k); k != "" && !t.downloadedInputs[k] {
			pending = append(pending, k)
		}
	}
	t.skillsMu.Unlock()
	if len(pending) == 0 {
		return
	}
	if saved := t.publisher.DownloadInputs(ctx, pending); len(saved) > 0 {
		t.skillsMu.Lock()
		for _, k := range pending {
			t.downloadedInputs[k] = true
		}
		t.skillsMu.Unlock()
	}
}
