package omp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/collab"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/mcpclient"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runner/acp"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type Runner struct {
	cfgMu                                     sync.Mutex
	locks                                     runtime.SessionLockMap
	cfg                                       bridgecfg.Config
	workspaceDir, ompHome, sessionDir, ompBin string

	acpProbeMu sync.Mutex
	acpProbed  bool
	acpCapable bool
	acpMu      sync.Mutex
	acpRunners map[string]*acp.Runner
}

var (
	ompToolAliases = map[string][]string{"read_file": {"read"}, "write_file": {"write"}, "edit_file": {"edit"}, "grep_search": {"grep"}, "find_files": {"glob"}, "run_shell": {"bash"}}
	ompSkipTools   = map[string]bool{"find": true, "ls": true, "publish_artifact": true}
)

func New(cfg bridgecfg.Config) *Runner {
	c, ws, home, sess, bin := runtime.InitCLIRunner(cfg, cfg.OMPBin, "omp")
	return &Runner{cfg: c, workspaceDir: ws, ompHome: home, sessionDir: sess, ompBin: bin, acpRunners: map[string]*acp.Runner{}}
}

func (r *Runner) Name() string { return "omp" }

// Close shuts down any persistent `omp --mode=acp` subprocesses.
func (r *Runner) Close() error {
	r.acpMu.Lock()
	list := make([]*acp.Runner, 0, len(r.acpRunners))
	for k, ar := range r.acpRunners {
		list = append(list, ar)
		delete(r.acpRunners, k)
	}
	r.acpMu.Unlock()
	for _, ar := range list {
		_ = ar.Close()
	}
	return nil
}

func (r *Runner) supportsACP(bin string) bool {
	if os.Getenv("OMP_DISABLE_ACP") == "1" || bin == "" {
		return false
	}
	r.acpProbeMu.Lock()
	defer r.acpProbeMu.Unlock()
	if r.acpProbed {
		return r.acpCapable
	}
	r.acpProbed = true
	pctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := runtime.ProbeBinaryHelp(pctx, bin)
	if err != nil && len(out) == 0 {
		return false
	}
	s := string(out)
	r.acpCapable = strings.Contains(s, ", acp,") || strings.Contains(s, "acp, or") || strings.Contains(s, "--mode=acp")
	return r.acpCapable
}

func (r *Runner) effectiveWebSearch(prof *protocol.BridgeRuntimeProfile) bool {
	return runtime.EffectiveWebSearch(r.cfg, prof)
}

func registerMCPServers(dst map[string]any, scopeID string, servers []protocol.BridgeRuntimeMCPServer, selfExe string) {
	for _, ms := range servers {
		slug := runtime.SanitizeSkillName(ms.Slug)
		if slug == "" {
			continue
		}
		if ms.Transport == "http" || ms.Transport == "sse" {
			u := ms.Endpoint
			if len(ms.AllowedTools) > 0 {
				if fp := proxy.EnsureMCPFilterHTTPProxy(); fp != nil {
					u = fp.Register(scopeID, ms)
				}
			}
			entry := map[string]any{"type": ms.Transport, "url": u}
			if len(ms.AllowedTools) == 0 && len(ms.Headers) > 0 {
				entry["headers"] = ms.Headers
			}
			dst[slug] = entry
		} else if ms.Transport == "stdio" {
			entry := map[string]any{"command": ms.Command, "args": ms.Args}
			if len(ms.AllowedTools) > 0 {
				entry["command"], entry["args"] = selfExe, append([]string{"mcp-filter", "--allow=" + strings.Join(ms.AllowedTools, ","), "--", ms.Command}, ms.Args...)
			}
			if len(ms.Env) > 0 {
				entry["env"] = ms.Env
			}
			dst[slug] = entry
		}
	}
}

func (r *Runner) ensureConfig(homeDir, sessRoot, model, baseURL string, webSearch bool, prof *protocol.BridgeRuntimeProfile) (bool, error) {
	return r.ensureConfigMode(homeDir, sessRoot, "", model, baseURL, webSearch, prof, runtime.SessionTurnConfig{}, true)
}

func (r *Runner) ensureConfigMode(homeDir, sessRoot, sid, model, baseURL string, webSearch bool, prof *protocol.BridgeRuntimeProfile, sc runtime.SessionTurnConfig, writeMCPFile bool) (bool, error) {
	agentDir := filepath.Join(homeDir, ".omp", "agent")
	if os.MkdirAll(agentDir, 0o750) != nil || os.MkdirAll(sessRoot, 0o750) != nil {
		return false, fmt.Errorf("create omp dirs failed")
	}
	m := r.cfg.Model
	if strings.TrimSpace(baseURL) == "" {
		baseURL = m.EffectiveBaseURLForWebSearch(webSearch)
	}
	modelsYML := fmt.Sprintf("providers:\n  axgateway:\n    baseUrl: %q\n    api: %s\n    apiKey: %q\n    authHeader: %t\n    models:\n      - id: %q\n        name: %q\n        reasoning: %t\n        input: [text]\n        contextWindow: %d\n        maxTokens: %d\n",
		runtime.EffectiveBaseURL(baseURL, m.Protocol), m.Protocol, m.APIKey, m.AuthHeaderMode != "x-api-key", model, model, m.EffectiveReasoning(true), m.ContextWindow, m.MaxTokens)
	if err := os.WriteFile(filepath.Join(agentDir, "models.yml"), []byte(modelsYML), 0o600); err != nil {
		return false, err
	}
	cfgPath, mcpPath := filepath.Join(agentDir, "config.yml"), filepath.Join(agentDir, "mcp.json")
	if webSearch {
		if err := os.WriteFile(cfgPath, []byte("web_search:\n  enabled: false\n"), 0o600); err != nil {
			return false, err
		}
	} else {
		_ = os.Remove(cfgPath)
	}
	collabEnabled, collabAllowedCSV := runtime.EffectiveSessionCollab(r.cfg, prof, sc)
	hasMCP := false
	if writeMCPFile {
		selfExe, mcpServers := runtime.ResolveSelfExecutable(), map[string]any{}
		if len(sc.MCPServers) > 0 {
			registerMCPServers(mcpServers, "session:"+cmp.Or(sid, r.cfg.TaskName), sc.MCPServers, selfExe)
		} else if prof != nil {
			registerMCPServers(mcpServers, prof.ProfileID, prof.MCPServers, selfExe)
		} else if r.cfg.MCPJSON != "" {
			var js map[string]any
			if err := json.Unmarshal([]byte(r.cfg.MCPJSON), &js); err != nil {
				return false, fmt.Errorf("invalid AX_MCP_JSON: %w", err)
			}
			if parsed := mcpclient.ParseServersFromJSON(r.cfg.MCPJSON); len(parsed) > 0 {
				registerMCPServers(mcpServers, "task:"+r.cfg.TaskName, parsed, selfExe)
			} else if inner, ok := js["mcpServers"].(map[string]any); ok {
				maps.Copy(mcpServers, inner)
			} else {
				maps.Copy(mcpServers, js)
			}
		}
		if collabEnabled {
			mcpEnv := map[string]string{}
			if sid != "" {
				mcpEnv["AX_SESSION_ID"] = sid
			}
			if collabAllowedCSV != "" {
				mcpEnv["AX_ALLOWED_COLLAB_AGENTS"] = collabAllowedCSV
			}
			mcpServers["ax-hub"] = map[string]any{"command": selfExe, "args": []string{"mcp-server"}, "env": mcpEnv}
		}
		if len(mcpServers) > 0 {
			hasMCP = true
			if normalized, err := json.MarshalIndent(map[string]any{"mcpServers": mcpServers}, "", "  "); err != nil || os.WriteFile(mcpPath, normalized, 0o600) != nil {
				return false, fmt.Errorf("write mcp.json failed")
			}
		} else {
			_ = os.Remove(mcpPath)
		}
	} else {
		// In `--mode=acp`, MCP servers are passed via ACP `session/new` `mcpServers` to avoid double-registration.
		_ = os.Remove(mcpPath)
		hasMCP = strings.TrimSpace(r.cfg.MCPJSON) != "" || len(sc.MCPServers) > 0 || collabEnabled || (prof != nil && len(prof.MCPServers) > 0)
	}
	skillsDir := filepath.Join(agentDir, "skills")
	var err error
	if len(sc.Skills) > 0 {
		err = runtime.CleanAndMaterializeSkills(skillsDir, sc.Skills)
	} else if prof != nil {
		err = runtime.CleanAndMaterializeSkills(skillsDir, prof.Skills)
	} else {
		err = runtime.MaterializeSkills(skillsDir, r.cfg.SkillsJSON)
	}
	if err == nil {
		runtime.SyncAgentsSkillsSymlinks(skillsDir, homeDir)
	}
	return hasMCP, err
}

func (r *Runner) handleTurnACP(ctx context.Context, bin, reqID, sessionID, userMsg, modelOverride string, emit runtime.EmitFunc) error {
	prof := runtime.RuntimeProfileFrom(ctx)
	sc := runtime.SessionTurnConfigFrom(ctx)
	sid := runtime.NormalizeSessionKey(sessionID)
	homeDir, sessRoot := r.ompHome, r.sessionDir
	if prof != nil {
		homeDir, sessRoot = runtime.ProfileIsolatedDirs(r.workspaceDir, prof.ProfileID, "omp")
	}
	ws := r.effectiveWebSearch(prof)
	profModel := ""
	if prof != nil {
		profModel = strings.TrimSpace(prof.Model)
	}
	model := cmp.Or(strings.TrimSpace(modelOverride), profModel, r.cfg.Model.Model)

	var prepErr error
	runtime.WithLock(&r.cfgMu, func() {
		_, prepErr = r.ensureConfigMode(homeDir, sessRoot, sid, model, "", ws, prof, sc, false)
	})
	if prepErr != nil {
		return prepErr
	}

	toolMode, enabled := r.cfg.ToolMode, r.cfg.EnabledTools
	approvalTools, toolPerms := r.cfg.ApprovalTools, r.cfg.ToolPermissions
	if prof != nil {
		toolMode, enabled = prof.ToolMode, prof.EnabledTools
		if len(prof.ApprovalTools) > 0 {
			approvalTools = prof.ApprovalTools
		}
		if len(prof.ToolPermissions) > 0 {
			toolPerms = prof.ToolPermissions
		}
	}
	args := []string{
		"--mode=acp",
		"--cwd=" + r.workspaceDir,
		"--model=axgateway/" + model,
		"--api-key=" + r.cfg.Model.APIKey,
		"--no-pty", "--no-title", "--no-lsp",
	}
	if runtime.HasRestrictiveToolPolicy(toolPerms, approvalTools) {
		args = append(args, "--approval-mode=always-ask")
	} else {
		args = append(args, "--auto-approve")
	}
	if r.cfg.Offline {
		args = append(args, "--offline")
	}
	if toolMode == "none" {
		args = append(args, "--no-tools")
	} else if toolMode == "allowlist" && len(enabled) > 0 {
		var mapped []string
		for _, t := range enabled {
			if ompSkipTools[t] {
				continue
			}
			if al, ok := ompToolAliases[t]; ok {
				mapped = append(mapped, al...)
			} else {
				mapped = append(mapped, t)
			}
		}
		slices.Sort(mapped)
		mapped = slices.Compact(mapped)
		if len(mapped) > 0 {
			args = append(args, "--tools="+strings.Join(mapped, ","))
		}
	}

	var cmdParts []string
	cmdParts = append(cmdParts, shellQuote(bin))
	for _, a := range args {
		cmdParts = append(cmdParts, shellQuote(a))
	}
	cmdLine := strings.Join(cmdParts, " ")
	collabEnabled, _ := runtime.EffectiveSessionCollab(r.cfg, prof, sc)
	cc := runtime.CollabFrom(ctx)
	key := fmt.Sprintf("%s\x00%t\x00%s\x00%s", homeDir, collabEnabled, cc.SwarmID, cmdLine)

	r.acpMu.Lock()
	ar := r.acpRunners[key]
	if ar == nil {
		subCfg := r.cfg
		subCfg.CLICommand = cmdLine
		subCfg.Model.Model = model
		// Build static hints consistently with RunCLIAgentTurn.
		parts := []string{strings.TrimSpace(r.cfg.SystemPrompt)}
		if collabEnabled {
			if cc.SwarmID != "" {
				parts = append(parts, strings.TrimSpace(collab.SwarmSystemHint))
			} else {
				parts = append(parts, strings.TrimSpace(collab.SystemHint))
			}
		}
		if ws {
			parts = append(parts, strings.TrimSpace(proxy.NativeWebSearchHint))
		}
		if toolMode != "none" && strings.TrimSpace(r.cfg.EgressIPHints) != "" {
			parts = append(parts, strings.TrimSpace(r.cfg.EgressIPHints))
		}
		subCfg.SystemPrompt = strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "\n\n")

		agentDir := filepath.Join(homeDir, ".omp", "agent")
		extraEnv := []string{
			"HOME=" + homeDir,
			"PI_CODING_AGENT_DIR=" + agentDir,
			"AI_API_PROTOCOL=" + r.cfg.Model.Protocol,
		}
		if r.cfg.Offline {
			extraEnv = append(extraEnv, "OMP_OFFLINE=1")
		}
		ar = acp.NewWithOptions(subCfg, acp.Options{
			RunnerName:             "omp",
			ExtraEnv:               extraEnv,
			SkipOpenCodeAutoConfig: true,
		})
		r.acpRunners[key] = ar
	}
	r.acpMu.Unlock()

	return ar.HandleTurn(ctx, reqID, sessionID, userMsg, model, emit)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (r *Runner) HandleTurn(ctx context.Context, reqID, sessionID, userMsg, modelOverride string, emit runtime.EmitFunc) error {
	var bin string
	runtime.WithLock(&r.cfgMu, func() {
		r.ompBin = cmp.Or(r.ompBin, runtime.ResolveBinary(r.cfg.OMPBin, "omp", r.workspaceDir))
		bin = r.ompBin
	})
	if r.supportsACP(bin) {
		return r.handleTurnACP(ctx, bin, reqID, sessionID, userMsg, modelOverride, emit)
	}
	return runtime.RunCLIAgentTurn(ctx, runtime.CLIAgentSpec{
		Name: "omp", MissingBinErr: "未在沙箱镜像中找到 omp 可执行文件（请使用包含 omp 的自定义镜像，例如 docker/Dockerfile.omp，或将 omp 放入 /usr/local/bin/omp）",
		StaticCollabHint: collab.SystemHint, WebSearchHint: proxy.NativeWebSearchHint,
		Cfg: r.cfg, WorkspaceDir: r.workspaceDir, DefaultHome: r.ompHome, DefaultSessDir: r.sessionDir,
		CfgMu: &r.cfgMu, Locks: &r.locks, Bin: &r.ompBin, ConfiguredBin: r.cfg.OMPBin,
		PrepareConfig: func(h, s, sid, m, baseURL string, ws bool, p *protocol.BridgeRuntimeProfile, sc runtime.SessionTurnConfig) (bool, error) {
			return r.ensureConfigMode(h, s, sid, m, baseURL, ws, p, sc, true)
		},
		ObserveBaseURL: func(baseURL, reqID, sid string, emit runtime.EmitFunc) (string, func()) {
			return proxy.RegisterTurnObserver(baseURL, reqID, sid, "omp", emit)
		},
		BuildArgs: func(sessDir, model, toolMode string, enabled []string, hasMCP bool, sysPrompt string, override, hasSess bool, msg string) []string {
			base := []string{"-p", "--mode=json", "--cwd=" + r.workspaceDir, "--session-dir=" + sessDir, "--model=axgateway/" + model, "--api-key=" + r.cfg.Model.APIKey, "--auto-approve", "--no-pty", "--no-title", "--no-lsp"}
			return runtime.BuildCLIAgentArgs(true, base, r.cfg.Offline, toolMode, enabled, ompToolAliases, ompSkipTools, hasMCP, "todo", sysPrompt, override, hasSess, msg)
		},
		ExtraEnv: func(_ string, _ *protocol.BridgeRuntimeProfile) []string {
			return []string{"AI_API_PROTOCOL=" + r.cfg.Model.Protocol}
		},
	}, reqID, sessionID, userMsg, modelOverride, emit)
}

func MapEvent(reqID, sessionID, runner string, obj map[string]any) (protocol.BridgeEvent, bool) {
	return runtime.MapAgentJSONLEvent(reqID, sessionID, runner, obj)
}
