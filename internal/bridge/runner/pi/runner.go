package pi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type Runner struct {
	cfgMu                                   sync.Mutex
	locks                                   runtime.SessionLockMap
	cfg                                     bridgecfg.Config
	workspaceDir, piHome, sessionDir, piBin string
}

var piAliases = map[string][]string{"glob": {"find", "ls"}, "find_files": {"find", "ls"}, "read_file": {"read"}, "write_file": {"write"}, "edit_file": {"edit"}, "grep_search": {"grep"}, "run_shell": {"bash"}, "read": {"read"}, "grep": {"grep"}, "find": {"find"}, "ls": {"ls"}, "write": {"write"}, "edit": {"edit"}, "bash": {"bash"}}

func New(cfg bridgecfg.Config) *Runner {
	c, ws, home, sess, bin := runtime.InitCLIRunner(cfg, cfg.PIBin, "pi")
	return &Runner{cfg: c, workspaceDir: ws, piHome: home, sessionDir: sess, piBin: bin}
}

func (r *Runner) Name() string { return "pi" }
func (r *Runner) effectiveWebSearch(prof *protocol.BridgeRuntimeProfile) bool {
	return runtime.EffectiveWebSearch(r.cfg, prof)
}

func (r *Runner) ensureConfig(homeDir, sessRoot, model, baseURL string, ws bool, prof *protocol.BridgeRuntimeProfile) error {
	return r.ensureConfigForTurn(homeDir, sessRoot, model, baseURL, ws, prof, runtime.SessionTurnConfig{})
}

func (r *Runner) ensureConfigForTurn(homeDir, sessRoot, model, baseURL string, ws bool, prof *protocol.BridgeRuntimeProfile, sc runtime.SessionTurnConfig) error {
	agentDir, m := filepath.Join(homeDir, ".pi", "agent"), r.cfg.Model
	if os.MkdirAll(agentDir, 0o750) != nil || os.MkdirAll(sessRoot, 0o750) != nil {
		return fmt.Errorf("create pi dirs failed")
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = m.EffectiveBaseURLForWebSearch(ws)
	}
	compat := map[bool]map[string]any{false: {"supportsDeveloperRole": false, "supportsReasoningEffort": false}, true: {"supportsEagerToolInputStreaming": false}}[m.Protocol == "anthropic-messages"]
	raw, err := json.MarshalIndent(map[string]any{"providers": map[string]any{"axgateway": map[string]any{
		"baseUrl": runtime.EffectiveBaseURL(baseURL, m.Protocol), "api": m.Protocol, "apiKey": m.APIKey, "authHeader": m.AuthHeaderMode != "x-api-key", "compat": compat,
		"models": []map[string]any{{"id": model, "name": model, "reasoning": m.EffectiveReasoning(false), "input": []string{"text"}, "contextWindow": m.ContextWindow, "maxTokens": m.MaxTokens}},
	}}}, "", "  ")
	if err != nil || os.WriteFile(filepath.Join(agentDir, "models.json"), raw, 0o600) != nil {
		return fmt.Errorf("write models.json: %w", err)
	}
	skillsDir := filepath.Join(agentDir, "skills")
	if len(sc.Skills) > 0 {
		err = runtime.CleanAndMaterializeSkills(skillsDir, sc.Skills)
	} else if prof != nil {
		err = runtime.CleanAndMaterializeSkills(skillsDir, prof.Skills)
	} else {
		err = runtime.MaterializeSkills(skillsDir, r.cfg.SkillsJSON)
	}
	if err == nil {
		collabEnabled, _ := runtime.EffectiveSessionCollab(r.cfg, prof, sc)
		if collabEnabled {
			runtime.WriteCollabSkill(skillsDir)
			runtime.WriteSwarmSkill(skillsDir)
		} else {
			_ = os.RemoveAll(filepath.Join(skillsDir, "ax-hub-collab"))
			_ = os.RemoveAll(filepath.Join(skillsDir, "ax-hub-swarm"))
		}
		runtime.SyncAgentsSkillsSymlinks(skillsDir, homeDir)
	}
	return err
}

func (r *Runner) HandleTurn(ctx context.Context, reqID, sessionID, userMsg, modelOverride string, emit runtime.EmitFunc) error {
	return runtime.RunCLIAgentTurn(ctx, runtime.CLIAgentSpec{
		Name: "pi", MissingBinErr: "未在沙箱镜像中找到 pi 可执行文件", WebSearchHint: proxy.NativeWebSearchHint,
		StaticCollabHint: "Call specialist Agents via `" + runtime.ResolveSelfExecutable() + " collab list|call|board-post|board-read`.",
		Cfg:              r.cfg, WorkspaceDir: r.workspaceDir, DefaultHome: r.piHome, DefaultSessDir: r.sessionDir, CfgMu: &r.cfgMu, Locks: &r.locks, Bin: &r.piBin, ConfiguredBin: r.cfg.PIBin,
		PrepareConfig: func(h, s, _, m, baseURL string, ws bool, p *protocol.BridgeRuntimeProfile, sc runtime.SessionTurnConfig) (bool, error) {
			return false, r.ensureConfigForTurn(h, s, m, baseURL, ws, p, sc)
		},
		ObserveBaseURL: func(baseURL, reqID, sid string, emit runtime.EmitFunc) (string, func()) {
			return proxy.RegisterTurnObserver(baseURL, reqID, sid, "pi", emit)
		},
		BuildArgs: func(sd, m, tm string, en []string, _ bool, sp string, ov, hs bool, msg string) []string {
			return runtime.BuildCLIAgentArgs(false, []string{"-p", "--mode", "json", "--session-dir", sd, "--provider", "axgateway", "--model", m, "--api-key", r.cfg.Model.APIKey}, r.cfg.Offline, tm, en, piAliases, nil, false, "", sp, ov, hs, msg)
		},
		ExtraEnv: func(h string, p *protocol.BridgeRuntimeProfile) []string {
			return append([]string{"PI_CODING_AGENT_DIR=" + filepath.Join(h, ".pi", "agent"), "PI_OFFLINE=1"}, map[bool][]string{true: {"AX_ALLOWED_COLLAB_AGENTS=" + runtime.AllowedCollabTargets(p)}}[runtime.AllowedCollabTargets(p) != ""]...)
		},
	}, reqID, sessionID, userMsg, modelOverride, emit)
}
