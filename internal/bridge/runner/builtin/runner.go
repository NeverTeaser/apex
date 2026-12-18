package builtin

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/artifact"
	"github.com/NeverTeaser/apex/internal/bridge/collab"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/mcpclient"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	thinkingBlock struct {
		Type      string `json:"type"`
		Thinking  string `json:"thinking,omitempty"`
		Signature string `json:"signature,omitempty"`
		Data      string `json:"data,omitempty"`
	}
	chatMessage struct {
		Role             string          `json:"role"`
		Content          string          `json:"content,omitempty"`
		ReasoningContent string          `json:"reasoning_content,omitempty"`
		ThinkingBlocks   []thinkingBlock `json:"thinking_blocks,omitempty"`
		ToolCalls        []toolCall      `json:"tool_calls,omitempty"`
		ToolCallID       string          `json:"tool_call_id,omitempty"`
		Name             string          `json:"name,omitempty"`
	}
	toolCall struct {
		Index    int          `json:"index,omitempty"`
		ID       string       `json:"id,omitempty"`
		Type     string       `json:"type,omitempty"`
		Function toolFunction `json:"function"`
	}
	toolFunction struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	}
	persistedSession struct {
		SessionID string        `json:"session_id"`
		Messages  []chatMessage `json:"messages"`
		UpdatedAt time.Time     `json:"updated_at"`
	}
	turnRuntime struct {
		prof                                        *protocol.BridgeRuntimeProfile
		model, systemPrompt, sessionPath, sessionID string
		authHeaderName, authHeaderPrefix            string
		sessionSystemPrompt                         string
		webSearch, webSearchForced, collabActive    bool
		allowedBuiltins                             map[string]bool
		skills                                      []runtime.ActiveSkill
		skillMap                                    map[string]runtime.ActiveSkill
		memories                                    []protocol.BridgeRuntimeMemory
		memoryMap                                   map[string]protocol.BridgeRuntimeMemory
		sessionEnv                                  map[string]string
		maxSteps                                    int
		mcpSess                                     *mcpclient.TurnSession
		openAITools                                 []map[string]any
	}
	Runner struct {
		locks                                                       runtime.SessionLockMap
		sessionsMu                                                  sync.Mutex
		sessions                                                    map[string]*persistedSession
		cfg                                                         bridgecfg.Config
		workspaceDir, resolvedWorkspaceDir, internalDir, basePrompt string
		staticMCPServers                                            []protocol.BridgeRuntimeMCPServer
		httpClient                                                  *http.Client
		publisher                                                   *artifact.Publisher
		collab                                                      *collab.Client
	}
)

const defaultSystemPrompt = "You are a capable, efficient AI engineering assistant running inside an isolated AX gVisor sandbox at /workspace. You have engineering tools to inspect, search, edit, and write files, run shell commands, and publish durable artifacts to MinIO (either by writing files into /workspace/outputs/ or calling publish_artifact). Prefer targeted read_file/grep_search/find_files/edit_file over blindly rewriting whole files. Answer concisely in the user's language."

var builtinAllowAliases = map[string][]string{
	"read": {"read_file"}, "read_file": {"read_file"}, "write": {"write_file", "publish_artifact"}, "write_file": {"write_file", "publish_artifact"},
	"edit": {"edit_file"}, "edit_file": {"edit_file"}, "grep": {"grep_search"}, "grep_search": {"grep_search"},
	"glob": {"find_files"}, "find": {"find_files"}, "ls": {"find_files"}, "find_files": {"find_files"},
	"bash": {"run_shell"}, "shell": {"run_shell"}, "run_shell": {"run_shell"}, "publish_artifact": {"publish_artifact"},
}

func New(cfg bridgecfg.Config, publisher *artifact.Publisher) *Runner {
	ws := filepath.Clean(cmp.Or(cfg.WorkspaceDir, "/workspace"))
	cfg.Model.APIKey, cfg.Model.BaseURL, cfg.MaxSteps = cmp.Or(cfg.Model.APIKey, "placeholder"), strings.TrimRight(cfg.Model.BaseURL, "/"), runtime.If(cfg.MaxSteps >= 1 && cfg.MaxSteps <= 100, cfg.MaxSteps, 30)
	in := filepath.Join(ws, ".ax")
	_ = os.MkdirAll(in, 0o750)
	skillsDir := filepath.Join(in, "skills")
	_ = runtime.MaterializeSkills(skillsDir, cfg.SkillsJSON)
	runtime.SyncAgentsSkillsSymlinks(skillsDir, ws)
	if ws == "/workspace" {
		if uh, herr := os.UserHomeDir(); herr == nil && uh != "" && uh != ws {
			runtime.SyncAgentsSkillsSymlinks(skillsDir, uh)
		}
	}
	rws, _ := filepath.EvalSymlinks(ws)
	return &Runner{
		sessions: map[string]*persistedSession{}, cfg: cfg, workspaceDir: ws, resolvedWorkspaceDir: cmp.Or(rws, ws),
		internalDir: in, basePrompt: strings.TrimSpace(cfg.SystemPrompt), staticMCPServers: mcpclient.ParseServersFromJSON(cfg.MCPJSON),
		httpClient: &http.Client{Timeout: 180 * time.Second, Transport: runtime.NewIPv4PreferredTransport()}, publisher: publisher, collab: collab.NewClient(cfg),
	}
}
func (r *Runner) Name() string { return "builtin-react" }
func (r *Runner) sessionPathFor(prof *protocol.BridgeRuntimeProfile, sid string) string {
	dir := runtime.If(sid != "default", filepath.Join(r.internalDir, "sessions"), r.internalDir)
	if prof != nil && strings.TrimSpace(prof.ProfileID) != "" {
		_, dir = runtime.ProfileIsolatedDirs(r.workspaceDir, prof.ProfileID, "builtin")
	}
	dir = runtime.If(sid != "default", filepath.Join(dir, sid), dir)
	_ = os.MkdirAll(dir, 0o750)
	return filepath.Join(dir, "session.json")
}

const maxCachedSessions = 256

func (r *Runner) evictOldestSessionLocked() {
	if len(r.sessions) < maxCachedSessions {
		return
	}
	var oldestKey string
	var oldestTime time.Time
	for k, v := range r.sessions {
		if oldestKey == "" || v.UpdatedAt.Before(oldestTime) {
			oldestKey, oldestTime = k, v.UpdatedAt
		}
	}
	if oldestKey != "" {
		delete(r.sessions, oldestKey)
	}
}

func (r *Runner) loadSession(cacheKey, sid, sessPath, sysPrompt string) *persistedSession {
	r.sessionsMu.Lock()
	s := r.sessions[cacheKey]
	if s == nil {
		s = &persistedSession{SessionID: sid, UpdatedAt: time.Now()}
		if data, err := os.ReadFile(sessPath); err == nil && json.Unmarshal(data, s) == nil && len(s.Messages) > 0 {
			s.SessionID, s.Messages = sid, sanitizeTrailingIncompleteTurn(s.Messages)
		}
		r.evictOldestSessionLocked()
		r.sessions[cacheKey] = s
	}
	s.UpdatedAt = time.Now()
	r.sessionsMu.Unlock()
	if len(s.Messages) == 0 || s.Messages[0].Role != "system" {
		s.Messages = append([]chatMessage{{Role: "system", Content: sysPrompt}}, s.Messages...)
	} else {
		s.Messages[0].Content = sysPrompt
	}
	return s
}
func sanitizeTrailingIncompleteTurn(msgs []chatMessage) []chatMessage {
	end := len(msgs)
	for end > 1 && (msgs[end-1].Role == "tool" || (msgs[end-1].Role == "assistant" && len(msgs[end-1].ToolCalls) > 0)) {
		end--
	}
	return msgs[:runtime.If(end > 1 && end < len(msgs) && msgs[end-1].Role == "user", end-1, end)]
}
func trimConversationMessages(msgs []chatMessage, maxNonSystem int) []chatMessage {
	maxNonSystem = cmp.Or(max(maxNonSystem, 0), 60)
	hasSys := len(msgs) > 0 && msgs[0].Role == "system"
	body := runtime.If(hasSys, msgs[min(len(msgs), 1):], msgs)
	if len(body) <= maxNonSystem {
		return msgs
	}
	cut := len(body) - maxNonSystem
	for cut < len(body) && body[cut].Role != "user" {
		cut++
	}
	if cut >= len(body) {
		cut = len(body) - maxNonSystem
		for cut > 0 && body[cut].Role != "user" {
			cut--
		}
	}
	if hasSys {
		return append(append(make([]chatMessage, 0, 1+len(body)-cut), msgs[0]), body[cut:]...)
	}
	return append([]chatMessage(nil), body[cut:]...)
}
func (r *Runner) saveSession(sessPath string, sess *persistedSession) {
	sess.UpdatedAt, sess.Messages = time.Now(), trimConversationMessages(sess.Messages, 60)
	if b, err := json.Marshal(sess); err == nil && os.WriteFile(sessPath+".tmp", b, 0o600) == nil {
		_ = os.Rename(sessPath+".tmp", sessPath)
	}
}
func resolveAllowedBuiltins(prof *protocol.BridgeRuntimeProfile, cfgMode string, cfgTools []string, hasSkills, hasMemories bool) map[string]bool {
	out, mode, enabled := map[string]bool{}, strings.ToLower(strings.TrimSpace(cfgMode)), cfgTools
	if prof != nil {
		mode, enabled = strings.ToLower(strings.TrimSpace(prof.ToolMode)), prof.EnabledTools
	}
	if mode == "none" {
		if hasMemories {
			out["read_memory"] = true
		}
		return out
	} else if mode == "allowlist" {
		for _, raw := range enabled {
			for _, t := range builtinAllowAliases[strings.ToLower(strings.TrimSpace(raw))] {
				out[t] = true
			}
		}
	} else {
		out = map[string]bool{"run_shell": true, "read_file": true, "write_file": true, "edit_file": true, "find_files": true, "grep_search": true, "publish_artifact": true}
	}
	if hasSkills {
		out["read_skill"] = true
	}
	if hasMemories {
		out["read_memory"] = true
	}
	return out
}
func (r *Runner) prepareTurnRuntime(ctx context.Context, sid, modelOverride string) *turnRuntime {
	prof, sc, mcpServers := runtime.RuntimeProfileFrom(ctx), runtime.SessionTurnConfigFrom(ctx), r.staticMCPServers
	profileID := ""
	if prof != nil {
		profileID = prof.ProfileID
	}
	rt := &turnRuntime{prof: prof, model: r.cfg.Model.Model, webSearch: r.cfg.WebSearch, collabActive: r.cfg.Collab.Enabled, skillMap: map[string]runtime.ActiveSkill{}, memoryMap: map[string]protocol.BridgeRuntimeMemory{}, sessionEnv: sc.Env, sessionSystemPrompt: strings.TrimSpace(sc.SystemPrompt), maxSteps: sc.MaxSteps, sessionPath: r.sessionPathFor(prof, sid), sessionID: proxy.BuildUpstreamSessionID(r.cfg.Atespace, r.cfg.TaskName, profileID, sid)}
	rt.memories = runtime.ResolveMemorySlugs(sc.Memories)
	// Do not copy private documents to the shared workspace. This runner can
	// always use read_memory, including for documents loaded lazily.
	for _, m := range rt.memories {
		rt.memoryMap[m.Slug] = m
	}
	for _, m := range rt.memories {
		name := strings.ToLower(strings.TrimSpace(m.Name))
		if _, used := rt.memoryMap[name]; name != "" && !used {
			rt.memoryMap[name] = m
		}
	}
	if prof != nil {
		rt.model, mcpServers, rt.collabActive = cmp.Or(strings.TrimSpace(prof.Model), rt.model), prof.MCPServers, rt.collabActive || len(prof.CallableAgents) > 0 || strings.TrimSpace(prof.TeamID) != ""
		if prof.WebSearch != nil {
			rt.webSearch, rt.webSearchForced = *prof.WebSearch, true
		}
		homeDir, _ := runtime.ProfileIsolatedDirs(r.workspaceDir, prof.ProfileID, "builtin")
		profSkillsDir := filepath.Join(homeDir, "skills")
		_ = runtime.CleanAndMaterializeSkills(profSkillsDir, prof.Skills)
		runtime.SyncAgentsSkillsSymlinks(profSkillsDir, homeDir)
		if r.workspaceDir == "/workspace" {
			if uh, herr := os.UserHomeDir(); herr == nil && uh != "" && uh != homeDir {
				runtime.SyncAgentsSkillsSymlinks(profSkillsDir, uh)
			}
		}
		rt.skills = runtime.LoadSkillsFromDir(profSkillsDir)
	} else {
		rt.skills = runtime.LoadSkillsFromDir(filepath.Join(r.internalDir, "skills"))
	}
	if len(sc.MCPServers) > 0 {
		mcpServers = sc.MCPServers
	}
	if len(sc.Skills) > 0 {
		rt.skills = make([]runtime.ActiveSkill, 0, len(sc.Skills))
		for _, sk := range sc.Skills {
			if name := strings.TrimSpace(sk.Name); name != "" {
				rt.skills = append(rt.skills, runtime.ActiveSkill{Name: name, Description: name, Content: sk.Content})
			}
		}
	}
	for _, as := range rt.skills {
		rt.skillMap[strings.ToLower(as.Name)] = as
	}
	rt.model, rt.allowedBuiltins = cmp.Or(strings.TrimSpace(modelOverride), rt.model), resolveAllowedBuiltins(prof, r.cfg.ToolMode, r.cfg.EnabledTools, len(rt.skills) > 0, len(rt.memories) > 0)
	if len(mcpServers) > 0 {
		rt.mcpSess = mcpclient.NewTurnSession(ctx, r.workspaceDir, mcpServers)
	}
	rt.openAITools, rt.systemPrompt = buildTurnOpenAITools(rt.allowedBuiltins, rt.collabActive, rt.mcpSess), r.buildTurnSystemPrompt(rt)
	return rt
}
func (r *Runner) buildTurnSystemPrompt(rt *turnRuntime) string {
	prof, mode, raw := rt.prof, r.cfg.ToolMode, []string{}
	if prof != nil {
		mode = prof.ToolMode
	}
	if prof == nil || prof.PromptMode != "override" {
		raw = append(raw, cmp.Or(r.basePrompt, defaultSystemPrompt))
		if (prof != nil && prof.ToolMode != "none") || (prof == nil && r.basePrompt == "") {
			if b, err := os.ReadFile(filepath.Join(r.workspaceDir, "AGENTS.md")); err == nil && len(bytes.TrimSpace(b)) > 0 {
				raw = append(raw, "Workspace guidelines (AGENTS.md):\n"+string(bytes.TrimSpace(b)))
			}
			if workDir := runtime.EffectiveWorkDir(r.workspaceDir); workDir != r.workspaceDir {
				raw = append(raw, fmt.Sprintf("Default project working directory: %s (workspace root: %s; save deliverables to %s/outputs/).", workDir, r.workspaceDir, r.workspaceDir))
				if b, err := os.ReadFile(filepath.Join(workDir, "AGENTS.md")); err == nil && len(bytes.TrimSpace(b)) > 0 {
					raw = append(raw, "Project guidelines ("+filepath.Join(workDir, "AGENTS.md")+"):\n"+string(bytes.TrimSpace(b)))
				}
			}
		}
	}
	if prof != nil {
		raw = append(raw, prof.SystemPrompt)
	}
	if rt.sessionSystemPrompt != "" {
		raw = append(raw, rt.sessionSystemPrompt)
	}
	if len(rt.skills) > 0 {
		var sb strings.Builder
		sb.WriteString(runtime.If(rt.allowedBuiltins["read_skill"], "Available Skills (call `read_skill(name)` to load full instructions before applying a relevant skill):\n", "Active Skills Instructions:\n"))
		for _, sk := range rt.skills {
			chunk := runtime.If(rt.allowedBuiltins["read_skill"], fmt.Sprintf("- %s: %s\n", sk.Name, sk.Description), fmt.Sprintf("\n### Skill: %s\n%s\n", sk.Name, sk.Content))
			if !rt.allowedBuiltins["read_skill"] && sb.Len()+len(chunk) > 16000 {
				sb.WriteString(chunk[:max(0, 16000-sb.Len())] + "\n...[truncated]\n")
				break
			}
			sb.WriteString(chunk)
		}
		raw = append(raw, sb.String())
	}
	if len(rt.memories) > 0 {
		raw = append(raw, runtime.BuildSessionMemoriesHint(rt.memories, "", rt.allowedBuiltins["read_memory"]))
	}
	if prof != nil && len(prof.CallableAgents) > 0 {
		raw = append(raw, runtime.BuildCallableAgentsHint(prof.CallableAgents), runtime.If(strings.TrimSpace(prof.TeamID) != "", "You are collaborating inside a Team. Use `hub_board_post` and `hub_board_read` to coordinate progress and share findings on the Team Board.", ""))
	} else if rt.collabActive {
		raw = append(raw, collab.SystemHint)
	}
	raw = append(raw, runtime.If(rt.webSearch, proxy.NativeWebSearchHint, ""), runtime.If(mode != "none", r.cfg.EgressIPHints, ""))
	for i := range raw {
		raw[i] = strings.TrimSpace(raw[i])
	}
	return strings.Join(slices.DeleteFunc(raw, func(s string) bool { return s == "" }), "\n\n")
}
func (r *Runner) HandleTurn(ctx context.Context, reqID, sessionID, userMsg, modelOverride string, emit runtime.EmitFunc) error {
	sid, prof := runtime.NormalizeSessionKey(sessionID), runtime.RuntimeProfileFrom(ctx)
	lockKey := sid
	if prof != nil && strings.TrimSpace(prof.ProfileID) != "" {
		lockKey = prof.ProfileID + ":" + sid
	}
	defer r.locks.Lock(lockKey)()
	rt := r.prepareTurnRuntime(ctx, sid, modelOverride)
	if rt.mcpSess != nil {
		defer rt.mcpSess.Close()
	}
	sess := r.loadSession(lockKey, sid, rt.sessionPath, rt.systemPrompt)
	preTurnMsgs := slices.Clone(sess.Messages)
	rollback := func() { sess.Messages = preTurnMsgs; r.saveSession(rt.sessionPath, sess) }
	sess.Messages = append(sess.Messages, chatMessage{Role: "user", Content: userMsg})
	var usage runtime.TurnUsageAccumulator
	maxSteps := cmp.Or(rt.maxSteps, r.cfg.MaxSteps, 30)
	maxSteps = min(max(maxSteps, 1), 100)
	for step := 0; step < maxSteps; step++ {
		if ctx.Err() != nil {
			rollback()
			return ctx.Err()
		}
		var msg chatMessage
		var err error
		switch r.cfg.Model.Protocol {
		case "anthropic-messages":
			msg, err = r.callAnthropicMessagesStream(ctx, reqID, sess, rt, &usage, emit)
		case "openai-responses":
			msg, err = r.callOpenAIResponsesStream(ctx, reqID, sess, rt, &usage, emit)
		default:
			msg, err = r.callOpenAICompletionsStream(ctx, reqID, sess, rt, &usage, emit, true, rt.webSearch)
		}
		if err != nil {
			rollback()
			return err
		}
		if sess.Messages = append(sess.Messages, msg); len(msg.ToolCalls) == 0 {
			r.saveSession(rt.sessionPath, sess)
			emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventDone, SessionID: sess.SessionID, Runner: r.Name(), Meta: usage.ToDoneMeta(rt.model)})
			return nil
		}
		parallel := len(msg.ToolCalls) > 1 && !slices.ContainsFunc(msg.ToolCalls, func(tc toolCall) bool {
			return !readOnlyTool[tc.Function.Name] || r.evaluateToolPolicy(tc.Function.Name, rt.prof) != runtime.ToolActionAllow
		})
		outs, codes, wg := make([]string, len(msg.ToolCalls)), make([]int, len(msg.ToolCalls)), sync.WaitGroup{}
		for i, tc := range msg.ToolCalls {
			emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventToolCall, Tool: tc.Function.Name, ToolInput: tc.Function.Arguments, SessionID: sess.SessionID, Runner: r.Name()})
			run := func() {
				switch r.evaluateToolPolicy(tc.Function.Name, rt.prof) {
				case runtime.ToolActionDeny:
					outs[i], codes[i] = fmt.Sprintf("Tool execution %q denied by tool permission policy.", tc.Function.Name), 1
					return
				case runtime.ToolActionAsk:
					if broker := runtime.ApprovalBrokerFrom(ctx); broker != nil {
						var rb [6]byte
						_, _ = rand.Read(rb[:])
						aprID := "apr-" + hex.EncodeToString(rb[:])
						dec, aerr := broker.Request(ctx, aprID, 10*time.Minute, func() {
							emit(protocol.BridgeEvent{
								ReqID: reqID, Type: protocol.EventApprovalRequest, ApprovalID: aprID,
								Tool: tc.Function.Name, ToolInput: tc.Function.Arguments, SessionID: sess.SessionID, Runner: r.Name(),
							})
						})
						if aerr != nil {
							outs[i], codes[i] = fmt.Sprintf("Tool %q canceled while awaiting approval: %v", tc.Function.Name, aerr), 1
							return
						}
						if !dec.Approved {
							reason := cmp.Or(strings.TrimSpace(dec.Reason), "rejected by reviewer")
							outs[i], codes[i] = fmt.Sprintf("Tool execution %q rejected by human reviewer: %s", tc.Function.Name, reason), 1
							return
						}
					}
				}
				outs[i], codes[i] = r.executeTool(ctx, rt, reqID, tc.Function.Name, tc.Function.Arguments)
			}
			if parallel {
				wg.Add(1)
				go func() { defer wg.Done(); run() }()
			} else {
				run()
			}
		}
		wg.Wait()
		for i, tc := range msg.ToolCalls {
			emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventToolResult, Tool: tc.Function.Name, Content: outs[i], ExitCode: &codes[i], SessionID: sess.SessionID, Runner: r.Name()})
			sess.Messages = append(sess.Messages, chatMessage{Role: "tool", ToolCallID: tc.ID, Name: tc.Function.Name, Content: outs[i]})
		}
		r.saveSession(rt.sessionPath, sess)
	}
	r.saveSession(rt.sessionPath, sess)
	emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventDone, Content: fmt.Sprintf("Reached max tool steps (%d).", maxSteps), SessionID: sess.SessionID, Runner: r.Name(), Meta: usage.ToDoneMeta(rt.model)})
	return nil
}

func (r *Runner) evaluateToolPolicy(toolName string, prof *protocol.BridgeRuntimeProfile) runtime.ToolPermissionAction {
	perms, list := r.cfg.ToolPermissions, r.cfg.ApprovalTools
	if prof != nil {
		if len(prof.ToolPermissions) > 0 {
			perms = prof.ToolPermissions
		}
		if len(prof.ApprovalTools) > 0 {
			list = prof.ApprovalTools
		}
	}
	name := strings.ToLower(strings.TrimSpace(toolName))
	return runtime.EvaluateToolPolicy(perms, list, name, "", readOnlyTool[name])
}
