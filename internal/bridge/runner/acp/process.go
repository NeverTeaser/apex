package acp

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
)

func (r *Runner) ensureProcess(ctx context.Context) (*acpProcess, error) {
	r.procMu.Lock()
	defer r.procMu.Unlock()
	if r.proc != nil {
		select {
		case <-r.proc.done:
			r.proc = nil
		default:
			return r.proc, nil
		}
	}
	if r.cmdTemplate == "" {
		return nil, fmt.Errorf("cli_command is required when runner=acp (e.g. `opencode acp`)")
	}

	// Subprocess lifetime is managed by Runner (survives across turns), canceled on Close/shutdown.
	procCtx, procCancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, "sh", "-c", r.cmdTemplate)
	cmd.Dir = runtime.EffectiveWorkDir(r.workspaceDir)
	skillsDir := filepath.Join(r.internalDir, "acp-skills")
	_ = runtime.MaterializeSkills(skillsDir, r.cfg.SkillsJSON)
	syncManagedSkillsSymlinks(skillsDir, r.workspaceDir)
	cmd.Env = r.buildSubprocessEnv(skillsDir)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		procCancel()
		return nil, fmt.Errorf("acp stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		procCancel()
		_ = stdin.Close()
		return nil, fmt.Errorf("acp stdout pipe: %w", err)
	}
	stderrBuf := runtime.NewLimitedBuffer(16 * 1024)
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		procCancel()
		_ = stdin.Close()
		return nil, fmt.Errorf("start acp command %q: %w", r.cmdTemplate, err)
	}

	p := &acpProcess{
		runner:         r,
		cmd:            cmd,
		stdin:          stdin,
		stdinBuf:       bufio.NewWriterSize(stdin, 32*1024),
		stderr:         stderrBuf,
		pending:        map[int64]chan rpcResponse{},
		activeTurns:    map[string]*activeTurn{},
		loadedSessions: map[string]string{},
		procCancel:     procCancel,
		done:           make(chan struct{}),
	}
	go p.readLoop(stdout)

	initCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	initRes, err := p.call(initCtx, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientInfo":      map[string]any{"name": "apex-agent-bridge", "version": "1.0.0"},
		"clientCapabilities": map[string]any{
			"fs": map[string]any{"readTextFile": true, "writeTextFile": true},
		},
	})
	if err != nil {
		p.shutdown()
		if se := strings.TrimSpace(stderrBuf.String()); se != "" {
			return nil, fmt.Errorf("acp initialize failed: %w (stderr: %s)", err, se)
		}
		return nil, fmt.Errorf("acp initialize failed: %w", err)
	}

	var initObj struct {
		AgentCapabilities struct {
			LoadSession     bool `json:"loadSession"`
			MCPCapabilities struct {
				HTTP bool `json:"http"`
				SSE  bool `json:"sse"`
			} `json:"mcpCapabilities"`
		} `json:"agentCapabilities"`
	}
	if json.Unmarshal(initRes, &initObj) == nil {
		p.loadSupported = initObj.AgentCapabilities.LoadSession
		p.mcpHTTP = initObj.AgentCapabilities.MCPCapabilities.HTTP
		p.mcpSSE = initObj.AgentCapabilities.MCPCapabilities.SSE
	}

	r.proc = p
	return p, nil
}

func (r *Runner) buildSubprocessEnv(skillsDir string) []string {
	env := os.Environ()
	hasEnv := func(k string) bool {
		prefix := k + "="
		for _, kv := range env {
			if strings.HasPrefix(kv, prefix) && len(kv) > len(prefix) {
				return true
			}
		}
		return false
	}
	setDefault := func(k, v string) {
		if v != "" && !hasEnv(k) {
			env = append(env, k+"="+v)
		}
	}

	if base := r.cfg.Model.EffectiveBaseURLForWebSearch(r.cfg.WebSearch); base != "" {
		env = append(env, "OPENAI_BASE_URL="+base, "ANTHROPIC_BASE_URL="+base)
	}
	env = append(env, "AX_SKILLS_DIR="+skillsDir)

	// Persist XDG state/data inside `/workspace/.ax/xdg-*` so agent session databases
	// (such as OpenCode SQLite state) survive AX sandbox suspend/resume cleanly.
	for _, pair := range [][2]string{
		{"XDG_DATA_HOME", filepath.Join(r.internalDir, "xdg-data")},
		{"XDG_CONFIG_HOME", filepath.Join(r.internalDir, "xdg-config")},
		{"XDG_CACHE_HOME", filepath.Join(r.internalDir, "xdg-cache")},
		{"XDG_STATE_HOME", filepath.Join(r.internalDir, "xdg-state")},
	} {
		if !hasEnv(pair[0]) {
			_ = os.MkdirAll(pair[1], 0o750)
			env = append(env, pair[0]+"="+pair[1])
		}
	}

	// Zero-config OpenCode gateway wiring: when `OPENCODE_CONFIG_CONTENT` is not explicitly set
	// and a model gateway URL is configured, provide a minimal provider config targeting Apex's
	// zero-plaintext AX egress gateway (`apiKey: "placeholder"`). Other ACP CLIs ignore this var.
	if !r.opts.SkipOpenCodeAutoConfig && !hasEnv("OPENCODE_CONFIG_CONTENT") && r.cfg.Model.EffectiveBaseURLForWebSearch(r.cfg.WebSearch) != "" {
		if cfgJSON := r.buildOpenCodeConfigJSON(skillsDir); cfgJSON != "" {
			setDefault("OPENCODE_CONFIG_CONTENT", cfgJSON)
		}
	}
	if len(r.opts.ExtraEnv) > 0 {
		env = append(env, r.opts.ExtraEnv...)
	}
	return env
}

// syncManagedSkillsSymlinks mirrors managed skills into <workspace>/.agents/skills/<slug>
// (and ~/.agents/skills/<slug> inside the sandbox when HOME isn't overridden by a wrapper runner).
func syncManagedSkillsSymlinks(skillsDir, workspaceDir string) {
	runtime.SyncAgentsSkillsSymlinks(skillsDir, workspaceDir)
	if filepath.Clean(workspaceDir) == "/workspace" {
		if uh, err := os.UserHomeDir(); err == nil && uh != "" && uh != workspaceDir {
			runtime.SyncAgentsSkillsSymlinks(skillsDir, uh)
		}
	}
}

func (r *Runner) buildOpenCodeConfigJSON(skillsDir string) string {
	modelID := cmp.Or(strings.TrimSpace(r.cfg.Model.Model), "gpt-4o-mini")
	baseURL := r.cfg.Model.EffectiveBaseURLForWebSearch(r.cfg.WebSearch)
	if baseURL == "" {
		return ""
	}
	npmPkg := "@ai-sdk/openai-compatible"
	switch strings.ToLower(strings.TrimSpace(r.cfg.Model.Protocol)) {
	case "anthropic-messages":
		npmPkg = "@ai-sdk/anthropic"
	case "openai-responses":
		npmPkg = "@ai-sdk/openai"
	}
	ctxWin := r.cfg.Model.ContextWindow
	if ctxWin <= 0 {
		ctxWin = 131072
	}
	maxTok := r.cfg.Model.MaxTokens
	if maxTok <= 0 {
		maxTok = 16384
	}
	apiKey := cmp.Or(strings.TrimSpace(r.cfg.Model.APIKey), "placeholder")
	cfg := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"model":   "apex/" + modelID,
		"skills":  map[string]any{"paths": []string{skillsDir}},
		"provider": map[string]any{
			"apex": map[string]any{
				"npm":  npmPkg,
				"name": "Apex Gateway",
				"options": map[string]any{
					"baseURL": baseURL,
					"apiKey":  apiKey,
				},
				"models": map[string]any{
					modelID: map[string]any{
						"name":      modelID,
						"reasoning": r.cfg.Model.EffectiveReasoning(false),
						"limit":     map[string]any{"context": ctxWin, "output": maxTok},
					},
				},
			},
		},
	}
	// When per-tool ask/deny policies are configured on the task, instruct OpenCode to delegate
	// permission checks through ACP `session/request_permission` -> Apex policy/ApprovalBroker.
	if runtime.HasRestrictiveToolPolicy(r.cfg.ToolPermissions, r.cfg.ApprovalTools) {
		cfg["permission"] = "ask"
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return ""
	}
	return string(b)
}

func (p *acpProcess) shutdown() {
	_ = p.stdin.Close()
	select {
	case <-p.done:
		if p.procCancel != nil {
			p.procCancel()
		}
		return
	case <-time.After(1500 * time.Millisecond):
	}
	if p.procCancel != nil {
		p.procCancel()
	}
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	<-p.done
}
