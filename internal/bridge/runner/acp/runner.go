package acp

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/collab"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/mcpclient"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func New(cfg bridgecfg.Config) *Runner {
	return NewWithOptions(cfg, Options{})
}

func NewWithOptions(cfg bridgecfg.Config, opts Options) *Runner {
	ws := cmp.Or(strings.TrimSpace(cfg.WorkspaceDir), "/workspace")
	in := filepath.Join(ws, ".ax")
	sd := filepath.Join(in, "acp-sessions")
	_ = os.MkdirAll(sd, 0o750)
	var cfgMCP []protocol.BridgeRuntimeMCPServer
	if strings.TrimSpace(cfg.MCPJSON) != "" {
		cfgMCP = mcpclient.ParseServersFromJSON(cfg.MCPJSON)
		if len(cfgMCP) == 0 {
			cfgMCP = parseMCPJSONToServers(cfg.MCPJSON)
		}
	}
	return &Runner{
		cfg:          cfg,
		opts:         opts,
		runnerName:   cmp.Or(strings.TrimSpace(opts.RunnerName), "acp"),
		workspaceDir: ws,
		internalDir:  in,
		sessDir:      sd,
		cmdTemplate:  strings.TrimSpace(cfg.CLICommand),
		cfgMCP:       cfgMCP,
	}
}

func (r *Runner) Name() string { return r.runnerName }

// Close shuts down the underlying ACP subprocess if running.
func (r *Runner) Close() error {
	r.procMu.Lock()
	p := r.proc
	r.proc = nil
	r.procMu.Unlock()
	if p != nil {
		p.shutdown()
	}
	return nil
}

func (r *Runner) sessionFile(lockKey string) string {
	sum := sha256.Sum256([]byte(lockKey))
	return filepath.Join(r.sessDir, hex.EncodeToString(sum[:8]))
}

func (r *Runner) buildMCPServersForSession(ctx context.Context, p *acpProcess, prof *protocol.BridgeRuntimeProfile, sid string, sc runtime.SessionTurnConfig) []any {
	rawServers := r.cfgMCP
	scopeID := "task:" + r.cfg.TaskName
	if len(sc.MCPServers) > 0 {
		rawServers = sc.MCPServers
		scopeID = "session:" + cmp.Or(sid, r.cfg.TaskName)
	} else if prof != nil {
		scopeID = cmp.Or(strings.TrimSpace(prof.ProfileID), scopeID)
		if len(prof.MCPServers) > 0 {
			rawServers = prof.MCPServers
		}
	}
	selfExe := runtime.ResolveSelfExecutable()
	out := make([]any, 0, len(rawServers)+1)
	seen := make(map[string]bool, len(rawServers)+1)
	for _, s := range rawServers {
		slug := cmp.Or(runtime.SanitizeSkillName(s.Slug), strings.TrimSpace(s.Slug))
		if slug == "" || seen[slug] {
			continue
		}
		tr := strings.ToLower(strings.TrimSpace(s.Transport))
		switch tr {
		case "http":
			if !p.mcpHTTP || strings.TrimSpace(s.Endpoint) == "" {
				continue
			}
			u, hdrs := s.Endpoint, s.Headers
			if len(s.AllowedTools) > 0 {
				if fp := proxy.EnsureMCPFilterHTTPProxy(); fp != nil {
					u, hdrs = fp.Register(scopeID, s), nil
				}
			}
			out = append(out, acpHTTPMCPServer{Type: "http", Name: slug, URL: u, Headers: mapToNameVals(hdrs)})
			seen[slug] = true
		case "sse":
			if !p.mcpSSE || strings.TrimSpace(s.Endpoint) == "" {
				continue
			}
			u, hdrs := s.Endpoint, s.Headers
			if len(s.AllowedTools) > 0 {
				if fp := proxy.EnsureMCPFilterHTTPProxy(); fp != nil {
					u, hdrs = fp.Register(scopeID, s), nil
				}
			}
			out = append(out, acpHTTPMCPServer{Type: "sse", Name: slug, URL: u, Headers: mapToNameVals(hdrs)})
			seen[slug] = true
		default:
			if strings.TrimSpace(s.Command) == "" {
				continue
			}
			cmd, args := s.Command, s.Args
			if len(s.AllowedTools) > 0 && selfExe != "" {
				cmd, args = selfExe, append([]string{"mcp-filter", "--allow=" + strings.Join(s.AllowedTools, ","), "--", s.Command}, s.Args...)
			}
			if args == nil {
				args = []string{}
			}
			out = append(out, acpStdioMCPServer{Name: slug, Command: cmd, Args: args, Env: mapToNameVals(s.Env)})
			seen[slug] = true
		}
	}
	// Inject built-in Apex multi-agent collaboration MCP server (`ax-hub`) whenever effective collab is enabled.
	if selfExe != "" && !seen["ax-hub"] {
		if collabEnabled, collabAllowedCSV := runtime.EffectiveSessionCollab(r.cfg, prof, sc); collabEnabled {
			mcpEnv := map[string]string{}
			if sid != "" {
				mcpEnv["AX_SESSION_ID"] = sid
			}
			if collabAllowedCSV != "" {
				mcpEnv["AX_ALLOWED_COLLAB_AGENTS"] = collabAllowedCSV
			}
			cc := runtime.CollabFrom(ctx)
			if cc.SwarmID != "" {
				mcpEnv["AX_SWARM_ID"] = cc.SwarmID
			}
			if cc.SwarmMember != "" {
				mcpEnv["AX_SWARM_MEMBER"] = cc.SwarmMember
			}
			if cc.TeamID != "" {
				mcpEnv["AX_TEAM_ID"] = cc.TeamID
			}
			out = append(out, acpStdioMCPServer{Name: "ax-hub", Command: selfExe, Args: []string{"mcp-server"}, Env: mapToNameVals(mcpEnv)})
		}
	}
	return out
}

func (r *Runner) ensureSession(ctx context.Context, p *acpProcess, lockKey, sid string, prof *protocol.BridgeRuntimeProfile, sc runtime.SessionTurnConfig) (acpSID string, isNew bool, err error) {
	p.sessMu.RLock()
	existing := p.loadedSessions[lockKey]
	p.sessMu.RUnlock()
	if existing != "" {
		return existing, false, nil
	}

	mcpList := r.buildMCPServersForSession(ctx, p, prof, sid, sc)
	if mcpList == nil {
		mcpList = []any{}
	}
	sf := r.sessionFile(lockKey)

	workDir := runtime.EffectiveWorkDir(r.workspaceDir)

	// Attempt `session/load` if agent supports it and we have a persisted session ID from before suspend/restart.
	if p.loadSupported {
		if b, rerr := os.ReadFile(sf); rerr == nil {
			if savedID := strings.TrimSpace(string(b)); savedID != "" {
				if _, lerr := p.call(ctx, "session/load", map[string]any{
					"sessionId":  savedID,
					"cwd":        workDir,
					"mcpServers": mcpList,
				}); lerr == nil {
					p.sessMu.Lock()
					p.loadedSessions[lockKey] = savedID
					p.sessMu.Unlock()
					return savedID, false, nil
				}
			}
		}
	}

	res, err := p.call(ctx, "session/new", map[string]any{
		"cwd":        workDir,
		"mcpServers": mcpList,
	})
	if err != nil {
		return "", false, fmt.Errorf("acp session/new failed: %w", err)
	}
	var newObj struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &newObj); err != nil || strings.TrimSpace(newObj.SessionID) == "" {
		return "", false, fmt.Errorf("acp session/new returned invalid sessionId: %s", string(res))
	}
	_ = os.WriteFile(sf, []byte(newObj.SessionID), 0o600)
	p.sessMu.Lock()
	p.loadedSessions[lockKey] = newObj.SessionID
	p.sessMu.Unlock()
	return newObj.SessionID, true, nil
}

func (r *Runner) HandleTurn(ctx context.Context, reqID, sessionID, userMsg, modelOverride string, emit runtime.EmitFunc) error {
	sid := runtime.NormalizeSessionKey(sessionID)
	prof := runtime.RuntimeProfileFrom(ctx)
	lockKey := sid
	if prof != nil && strings.TrimSpace(prof.ProfileID) != "" {
		lockKey = prof.ProfileID + ":" + sid
	}
	defer r.locks.Lock(lockKey)()

	p, err := r.ensureProcess(ctx)
	if err != nil {
		return err
	}
	sc := runtime.SessionTurnConfigFrom(ctx)
	if len(sc.Skills) > 0 {
		skillsDir := filepath.Join(r.internalDir, "acp-skills")
		_ = runtime.CleanAndMaterializeSkills(skillsDir, sc.Skills)
		syncManagedSkillsSymlinks(skillsDir, r.workspaceDir)
	} else if prof != nil && len(prof.Skills) > 0 {
		skillsDir := filepath.Join(r.internalDir, "acp-skills")
		_ = runtime.CleanAndMaterializeSkills(skillsDir, prof.Skills)
		syncManagedSkillsSymlinks(skillsDir, r.workspaceDir)
	}

	acpSID, isNew, err := r.ensureSession(ctx, p, lockKey, sid, prof, sc)
	if err != nil {
		return err
	}

	effectiveModel := cmp.Or(strings.TrimSpace(modelOverride), r.cfg.Model.Model)
	if prof != nil && strings.TrimSpace(prof.Model) != "" && strings.TrimSpace(modelOverride) == "" {
		effectiveModel = strings.TrimSpace(prof.Model)
	}

	var memHint string
	if len(sc.Memories) > 0 {
		memDir, memErr := runtime.SyncSessionMemories(r.workspaceDir, sid, sc.Memories)
		if memErr != nil {
			return memErr
		}
		defer func() { _ = runtime.RemoveSessionMemories(r.workspaceDir, sid) }()

		memHint = runtime.BuildSessionMemoriesHint(sc.Memories, memDir, false)
	}
	promptText := userMsg
	if isNew {
		sysPrompt := strings.TrimSpace(r.cfg.SystemPrompt)
		if prof != nil && strings.TrimSpace(prof.SystemPrompt) != "" {
			if prof.PromptMode == "override" || sysPrompt == "" {
				sysPrompt = strings.TrimSpace(prof.SystemPrompt)
			} else {
				sysPrompt += "\n\n" + strings.TrimSpace(prof.SystemPrompt)
			}
		}
		sysPrompt, _ = runtime.MergeSessionSystemPrompt(sysPrompt, false, sc)
		if collabEnabled, _ := runtime.EffectiveSessionCollab(r.cfg, prof, sc); collabEnabled && !strings.Contains(sysPrompt, "hub_call_agent") && !strings.Contains(sysPrompt, "swarm_post") {
			hint := collab.SystemHint
			if runtime.CollabFrom(ctx).SwarmID != "" {
				hint = collab.SwarmSystemHint
			} else if prof != nil && len(prof.CallableAgents) > 0 {
				hint = runtime.BuildCallableAgentsHint(prof.CallableAgents)
			}
			if hint != "" {
				if sysPrompt != "" {
					sysPrompt += "\n\n" + hint
				} else {
					sysPrompt = hint
				}
			}
		}
		if memHint != "" {
			if sysPrompt != "" {
				sysPrompt += "\n\n" + memHint
			} else {
				sysPrompt = memHint
			}
		}
		if sysPrompt != "" {
			promptText = "[System Instructions]\n" + sysPrompt + "\n\n[User Request]\n" + userMsg
		}
	} else if memHint != "" {
		promptText = "[Mounted Session Memories]\n" + memHint + "\n\n[User Request]\n" + userMsg
	}

	usage := &runtime.TurnUsageAccumulator{}
	coalescer := runtime.NewStreamCoalescer(reqID, sid, r.Name(), emit)
	turn := &activeTurn{
		ctx:          ctx,
		reqID:        reqID,
		sid:          sid,
		prof:         prof,
		emit:         emit,
		coalescer:    coalescer,
		usage:        usage,
		toolNames:    map[string]string{},
		pendingTools: map[string]pendingToolCall{},
	}
	p.turnMu.Lock()
	p.activeTurns[acpSID] = turn
	p.turnMu.Unlock()
	defer func() {
		p.turnMu.Lock()
		delete(p.activeTurns, acpSID)
		p.turnMu.Unlock()
		turn.flushStream()
	}()
	ws := runtime.EffectiveWebSearch(r.cfg, prof)
	if cleanup := proxy.AttachDefaultObserver(r.cfg.Model.EffectiveBaseURLForWebSearch(ws), reqID, sid, r.Name(), turn.flushAndEmit); cleanup != nil {
		defer cleanup()
	}

	// Send `session/cancel` automatically if caller cancels the turn mid-flight.
	cancelDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = p.notify("session/cancel", struct {
				SessionID string `json:"sessionId"`
			}{SessionID: acpSID})
		case <-cancelDone:
		}
	}()

	type promptTextItem struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	promptRes, err := p.call(ctx, "session/prompt", struct {
		SessionID string           `json:"sessionId"`
		Prompt    []promptTextItem `json:"prompt"`
	}{
		SessionID: acpSID,
		Prompt:    []promptTextItem{{Type: "text", Text: promptText}},
	})
	close(cancelDone)
	if err != nil {
		return err
	}

	turn.flushStream()
	var resObj acpPromptResult
	if json.Unmarshal(promptRes, &resObj) == nil && resObj.Usage != nil {
		recordACPUsageStruct(usage, resObj.Usage)
	}
	turn.flushAndEmit(protocol.BridgeEvent{
		ReqID:     reqID,
		Type:      protocol.EventDone,
		SessionID: sid,
		Runner:    r.Name(),
		Meta:      usage.ToDoneMeta(effectiveModel),
	})
	return nil
}
