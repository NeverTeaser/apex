package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type CLIAgentSpec struct {
	Name, MissingBinErr, StaticCollabHint, WebSearchHint, WorkspaceDir, DefaultHome, DefaultSessDir, ConfiguredBin string
	Cfg                                                                                                            bridgecfg.Config
	CfgMu                                                                                                          *sync.Mutex
	Locks                                                                                                          *SessionLockMap
	Bin                                                                                                            *string
	PrepareConfig                                                                                                  func(homeDir, sessRoot, sid, model, baseURL string, webSearch bool, prof *protocol.BridgeRuntimeProfile, sc SessionTurnConfig) (bool, error)
	ObserveBaseURL                                                                                                 func(baseURL, reqID, sessionID string, emit EmitFunc) (string, func())
	BuildArgs                                                                                                      func(sessDir, model, toolMode string, enabledTools []string, hasMCP bool, sysPrompt string, override, hasSess bool, userMsg string) []string
	ExtraEnv                                                                                                       func(homeDir string, prof *protocol.BridgeRuntimeProfile) []string
}

func ResolveSelfExecutable() string {
	exe, _ := os.Executable()
	return cmp.Or(exe, "/workspace/.ax/bin/agent-bridge")
}

func ResolveBinary(cfgBin, name, ws string) string {
	for _, c := range []string{cfgBin, "/usr/local/bin/" + name, "/usr/bin/" + name, filepath.Join(ws, ".ax", "bin", name)} {
		if st, err := os.Stat(c); c != "" && err == nil && !st.IsDir() {
			return c
		}
	}
	p, _ := exec.LookPath(name)
	return p
}

func InitCLIRunner(cfg bridgecfg.Config, cfgBin, name string) (bridgecfg.Config, string, string, string, string) {
	ws := cmp.Or(cfg.WorkspaceDir, "/workspace")
	cfg.Model.APIKey, cfg.Model.Model, cfg.Model.BaseURL = cmp.Or(cfg.Model.APIKey, "placeholder"), cmp.Or(cfg.Model.Model, "gpt-4o-mini"), strings.TrimRight(cfg.Model.BaseURL, "/")
	in := filepath.Join(ws, ".ax")
	_ = os.MkdirAll(in, 0o750)
	return cfg, ws, filepath.Join(in, name+"-home"), filepath.Join(in, name+"-sessions"), ResolveBinary(cfgBin, name, ws)
}

// EffectiveWorkDir returns the default working directory inside workspaceDir.
// When workspaceDir itself is not a git repo and contains exactly one non-hidden,
// non-platform git repository subdirectory (e.g. /workspace/my-repo), agents start
// directly inside that repo while platform directories (/workspace/outputs, /workspace/.ax)
// remain isolated at the workspace root.
func EffectiveWorkDir(workspaceDir string) string {
	ws := filepath.Clean(cmp.Or(strings.TrimSpace(workspaceDir), "/workspace"))
	if _, err := os.Stat(filepath.Join(ws, ".git")); err == nil {
		return ws
	}
	entries, err := os.ReadDir(ws)
	if err != nil {
		return ws
	}
	var gitSubdir string
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || name == "outputs" || name == "inputs" {
			continue
		}
		if _, gerr := os.Stat(filepath.Join(ws, name, ".git")); gerr == nil {
			if gitSubdir != "" {
				return ws
			}
			gitSubdir = name
		} else {
			return ws
		}
	}
	if gitSubdir != "" {
		return filepath.Join(ws, gitSubdir)
	}
	return ws
}

func EffectiveWebSearch(cfg bridgecfg.Config, prof *protocol.BridgeRuntimeProfile) bool {
	if prof != nil && prof.WebSearch != nil {
		return *prof.WebSearch
	}
	return cfg.WebSearch
}

func AllowedCollabTargets(prof *protocol.BridgeRuntimeProfile) string {
	if prof == nil {
		return ""
	}
	var out []string
	for _, ca := range prof.CallableAgents {
		out = append(out, strings.TrimSpace(ca.AgentID), strings.TrimSpace(ca.TaskName))
	}
	return strings.Join(slices.DeleteFunc(out, func(s string) bool { return s == "" }), ",")
}

func splitCollabCSV(items []string) ([]string, bool) {
	var out []string
	seen := map[string]bool{}
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if s == "*" {
			return nil, true
		}
		low := strings.ToLower(s)
		if !seen[low] {
			seen[low] = true
			out = append(out, s)
		}
	}
	return out, false
}

// EffectiveSessionCollab resolves whether multi-agent collaboration is enabled and the effective
// comma-separated allowlist (empty = inherit/unrestricted) after applying monotonic session narrowing.
func EffectiveSessionCollab(cfg bridgecfg.Config, prof *protocol.BridgeRuntimeProfile, sc SessionTurnConfig) (bool, string) {
	baseEnabled := cfg.Collab.Enabled
	if prof != nil {
		baseEnabled = len(prof.CallableAgents) > 0 || strings.TrimSpace(prof.TeamID) != ""
	}
	if !baseEnabled {
		return false, ""
	}
	if sc.CollabEnabled != nil && !*sc.CollabEnabled {
		return false, ""
	}
	var baseTargets []string
	if prof != nil {
		if raw := AllowedCollabTargets(prof); raw != "" {
			baseTargets, _ = splitCollabCSV(strings.Split(raw, ","))
		}
	} else if len(cfg.Collab.AllowedAgents) > 0 {
		baseTargets, _ = splitCollabCSV(cfg.Collab.AllowedAgents)
	}
	sessTargets, sessStar := splitCollabCSV(sc.CollabAllowedAgents)
	if sessStar || len(sessTargets) == 0 {
		return true, strings.Join(baseTargets, ",")
	}
	if len(baseTargets) == 0 {
		return true, strings.Join(sessTargets, ",")
	}
	baseSet := make(map[string]bool, len(baseTargets))
	for _, t := range baseTargets {
		baseSet[strings.ToLower(t)] = true
	}
	var inter []string
	for _, t := range sessTargets {
		if baseSet[strings.ToLower(t)] {
			inter = append(inter, t)
		}
	}
	if len(inter) == 0 {
		return false, ""
	}
	return true, strings.Join(inter, ",")
}

// MergeSessionSystemPrompt applies session system prompt append/override semantics onto base.
func MergeSessionSystemPrompt(base string, baseOverride bool, sc SessionTurnConfig) (string, bool) {
	b := strings.TrimSpace(base)
	sp := strings.TrimSpace(sc.SystemPrompt)
	if sp == "" {
		return b, baseOverride
	}
	if strings.EqualFold(strings.TrimSpace(sc.SystemPromptMode), "append") {
		if b != "" {
			return b + "\n\n" + sp, baseOverride
		}
		return sp, baseOverride
	}
	return sp, true
}

func BuildCLIAgentArgs(eq bool, base []string, offline bool, toolMode string, enabled []string, aliases map[string][]string, skip map[string]bool, hasMCP bool, mcpTool, sysPrompt string, override, hasSess bool, msg string) []string {
	addKV := func(k, v string) { base = append(base, If(eq, []string{k + "=" + v}, []string{k, v})...) }
	if offline {
		base = append(base, "--offline")
	}
	if toolMode == "none" && hasMCP && mcpTool != "" {
		addKV("--tools", mcpTool)
	} else if toolMode == "none" {
		base = append(base, "--no-tools")
	} else if toolMode == "allowlist" {
		seen, tools := map[string]bool{}, make([]string, 0, len(enabled))
		for _, raw := range enabled {
			if t := strings.TrimSpace(raw); t != "" && !skip[t] {
				for _, n := range If(aliases[t] != nil || skip == nil, aliases[t], []string{t}) {
					if !seen[n] {
						seen[n], tools = true, append(tools, n)
					}
				}
			}
		}
		if len(tools) > 0 {
			addKV("--tools", strings.Join(tools, ","))
		} else if !hasMCP {
			base = append(base, "--no-tools")
		}
	}
	if sysPrompt != "" {
		addKV(If(override, "--system-prompt", "--append-system-prompt"), sysPrompt)
	}
	if hasSess {
		base = append(base, "--continue")
	}
	return append(base, msg)
}

func RunJSONLSubprocess(ctx context.Context, cmd *exec.Cmd, runnerName, reqID, sid string, emit EmitFunc, onObj func(obj map[string]any, rawLine string) (protocol.BridgeEvent, bool)) error {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderrBuf := NewLimitedBuffer(64 * 1024)
	cmd.Stderr = stderrBuf
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", runnerName, err)
	}
	fl := NewStreamCoalescer(reqID, sid, runnerName, emit)
	_ = ReadLinesUnlimited(stdout, 16<<20, func(raw []byte, over bool) {
		if line := strings.TrimSpace(string(raw)); !over && line != "" {
			var obj map[string]any
			if json.Unmarshal([]byte(line), &obj) != nil {
				fl.Push(true, []byte(line+"\n"))
			} else if ev, ok := onObj(obj, line); ok {
				if (ev.Type == protocol.EventDelta || ev.Type == protocol.EventThinking) && ev.Meta == nil {
					fl.Push(ev.Type == protocol.EventDelta, []byte(ev.Content))
				} else {
					fl.FlushAll()
					emit(ev)
				}
			}
		}
	})
	fl.FlushAll()
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("%s exited with error: %s", runnerName, cmp.Or(strings.TrimSpace(stderrBuf.String()), err.Error()))
	}
	return nil
}

func RunCLIAgentTurn(ctx context.Context, sp CLIAgentSpec, reqID, sessionID, userMsg, modelOverride string, emit EmitFunc) error {
	sid, prof := NormalizeSessionKey(sessionID), RuntimeProfileFrom(ctx)
	lockKey, homeDir, sessRoot := sid, sp.DefaultHome, sp.DefaultSessDir
	if prof != nil {
		lockKey = prof.ProfileID + ":" + sid
		homeDir, sessRoot = ProfileIsolatedDirs(sp.WorkspaceDir, prof.ProfileID, sp.Name)
	}
	defer sp.Locks.Lock(lockKey)()
	sessDir := If(sid == "default", sessRoot, filepath.Join(sessRoot, sid))
	var bin, model, baseURL string
	var ws, hasMCP bool
	var err error
	var cleanupObs func()
	sc := SessionTurnConfigFrom(ctx)
	collabEnabled, collabAllowedCSV := EffectiveSessionCollab(sp.Cfg, prof, sc)
	WithLock(sp.CfgMu, func() {
		*sp.Bin = cmp.Or(*sp.Bin, ResolveBinary(sp.ConfiguredBin, sp.Name, sp.WorkspaceDir))
		bin, ws = *sp.Bin, EffectiveWebSearch(sp.Cfg, prof)
		if prof != nil {
			model = strings.TrimSpace(prof.Model)
		}
		baseURL = sp.Cfg.Model.EffectiveBaseURLForWebSearch(ws)
		if sp.ObserveBaseURL != nil {
			baseURL, cleanupObs = sp.ObserveBaseURL(baseURL, reqID, sid, emit)
		}
		if model = cmp.Or(modelOverride, model, sp.Cfg.Model.Model); bin == "" {
			err = fmt.Errorf("%s", sp.MissingBinErr)
		} else if hasMCP, err = sp.PrepareConfig(homeDir, sessRoot, sid, model, baseURL, ws, prof, sc); err == nil {
			err = os.MkdirAll(sessDir, 0o750)
		}
	})
	if cleanupObs != nil {
		defer cleanupObs()
	}
	if err != nil {
		return err
	}
	toolMode, enabled, basePrompt, baseOverride := sp.Cfg.ToolMode, sp.Cfg.EnabledTools, sp.Cfg.SystemPrompt, false
	cc := CollabFrom(ctx)
	collabHint := If(collabEnabled, sp.StaticCollabHint, "")
	if collabEnabled && cc.SwarmID != "" {
		collabHint = "You are connected to Apex Agent Swarm. Use `" + ResolveSelfExecutable() + " swarm add|post|read|wait|status|title|plan|model|kill|channel` (or ax-hub MCP tools swarm_*) to collaborate on the shared board. End your turn to park instead of polling."
	} else if prof != nil {
		toolMode, enabled, basePrompt, baseOverride = prof.ToolMode, prof.EnabledTools, prof.SystemPrompt, prof.PromptMode == "override"
		collabHint = If(collabEnabled, BuildCallableAgentsHint(prof.CallableAgents), "")
	}
	mergedPrompt, override := MergeSessionSystemPrompt(basePrompt, baseOverride, sc)
	parts := []string{mergedPrompt, collabHint}
	if len(sc.Memories) > 0 {
		memDir, err := SyncSessionMemories(sp.WorkspaceDir, sid, sc.Memories)
		if err != nil {
			return fmt.Errorf("mount memories: %w", err)
		}
		defer func() { _ = RemoveSessionMemories(sp.WorkspaceDir, sid) }()
		parts = append(parts, BuildSessionMemoriesHint(sc.Memories, memDir, false))
	}
	parts = append(parts, If(ws, sp.WebSearchHint, ""), If(toolMode != "none", sp.Cfg.EgressIPHints, ""))
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	entries, _ := os.ReadDir(sessDir)
	hasSess := slices.ContainsFunc(entries, func(e os.DirEntry) bool { return !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") })
	cmd := exec.CommandContext(ctx, bin, sp.BuildArgs(sessDir, model, toolMode, enabled, hasMCP, strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "\n\n"), override, hasSess, userMsg)...)
	cmd.Dir, cmd.Env = EffectiveWorkDir(sp.WorkspaceDir), append(MergeSessionEnv(os.Environ(), sc.Env), "HOME="+homeDir, "OPENAI_API_KEY="+sp.Cfg.Model.APIKey, "OPENAI_BASE_URL="+baseURL,
		"ANTHROPIC_API_KEY="+sp.Cfg.Model.APIKey, "ANTHROPIC_BASE_URL="+EffectiveBaseURL(baseURL, "anthropic-messages"),
		"AX_SESSION_ID="+sid, "AX_ENABLE_COLLAB="+If(collabEnabled, "1", "0"),
		"AX_PARENT_RUN_ID="+reqID, "AX_TRACE_ID="+TraceIDFrom(ctx))
	if collabEnabled && collabAllowedCSV != "" {
		cmd.Env = append(cmd.Env, "AX_ALLOWED_COLLAB_AGENTS="+collabAllowedCSV, "AX_COLLAB_ALLOWED_AGENTS="+collabAllowedCSV)
	} else if !collabEnabled {
		cmd.Env = append(cmd.Env, "AX_ALLOWED_COLLAB_AGENTS=", "AX_COLLAB_ALLOWED_AGENTS=")
	}
	for _, kv := range [][2]string{{"AX_CALLER_AGENT_ID", cc.CallerAgentID}, {"AX_CALLER_AGENT_NAME", cc.CallerAgentName}, {"AX_TEAM_ID", cc.TeamID}, {"AX_SWARM_ID", cc.SwarmID}, {"AX_SWARM_MEMBER", cc.SwarmMember}, {"AX_CALL_DEPTH", If(cc.CallDepth > 0, fmt.Sprint(cc.CallDepth), "")}} {
		if kv[1] != "" {
			cmd.Env = append(cmd.Env, kv[0]+"="+kv[1])
		}
	}
	if sp.ExtraEnv != nil {
		cmd.Env = append(cmd.Env, sp.ExtraEnv(homeDir, prof)...)
	}
	var usage TurnUsageAccumulator
	mapEvent := NewAgentJSONLMapper(reqID, sid, sp.Name)
	if err := RunJSONLSubprocess(ctx, cmd, sp.Name, reqID, sid, emit, func(obj map[string]any, _ string) (protocol.BridgeEvent, bool) {
		usage.AddFromOMPMessage(obj)
		return mapEvent(obj)
	}); err != nil {
		return err
	}
	emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventDone, SessionID: sid, Runner: sp.Name, Meta: usage.ToDoneMeta(model)})
	return nil
}

func NewAgentJSONLMapper(reqID, sessionID, runner string) func(map[string]any) (protocol.BridgeEvent, bool) {
	thinkingDelta := map[int]bool{}
	textDelta := map[int]bool{}
	return func(obj map[string]any) (protocol.BridgeEvent, bool) {
		if obj["type"] == "message_update" {
			if ae, _ := obj["assistantMessageEvent"].(map[string]any); ae != nil {
				idx := int(numFloat(ae["contentIndex"]))
				switch ae["type"] {
				case "thinking_start":
					thinkingDelta[idx] = false
					return protocol.BridgeEvent{}, false
				case "thinking_delta":
					if d, _ := ae["delta"].(string); d != "" {
						thinkingDelta[idx] = true
						return protocol.BridgeEvent{ReqID: reqID, SessionID: sessionID, Runner: runner, Type: protocol.EventThinking, Content: d}, true
					}
					return protocol.BridgeEvent{}, false
				case "thinking_end":
					content, _ := ae["content"].(string)
					had := thinkingDelta[idx]
					delete(thinkingDelta, idx)
					if !had && strings.TrimSpace(content) != "" {
						return protocol.BridgeEvent{ReqID: reqID, SessionID: sessionID, Runner: runner, Type: protocol.EventThinking, Content: content}, true
					}
					return protocol.BridgeEvent{}, false
				case "text_start":
					textDelta[idx] = false
					return protocol.BridgeEvent{}, false
				case "text_delta":
					if d, _ := ae["delta"].(string); d != "" {
						textDelta[idx] = true
						return protocol.BridgeEvent{ReqID: reqID, SessionID: sessionID, Runner: runner, Type: protocol.EventDelta, Content: d}, true
					}
					return protocol.BridgeEvent{}, false
				case "text_end":
					content, _ := ae["content"].(string)
					had := textDelta[idx]
					delete(textDelta, idx)
					if !had && content != "" {
						return protocol.BridgeEvent{ReqID: reqID, SessionID: sessionID, Runner: runner, Type: protocol.EventDelta, Content: content}, true
					}
					return protocol.BridgeEvent{}, false
				}
			}
		}
		return MapAgentJSONLEvent(reqID, sessionID, runner, obj)
	}
}

func numFloat(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}

func MapAgentJSONLEvent(reqID, sessionID, runner string, obj map[string]any) (protocol.BridgeEvent, bool) {
	ev := protocol.BridgeEvent{ReqID: reqID, SessionID: sessionID, Runner: runner}
	switch obj["type"] {
	case "message_update":
		if ae, _ := obj["assistantMessageEvent"].(map[string]any); ae != nil {
			if delta, _ := ae["delta"].(string); delta != "" && (ae["type"] == "text_delta" || ae["type"] == "thinking_delta") {
				ev.Type, ev.Content = If(ae["type"] == "text_delta", protocol.EventDelta, protocol.EventThinking), delta
				return ev, true
			}
		}
	case "tool_execution_start":
		argsJSON, _ := json.Marshal(obj["args"])
		ev.Type, ev.ToolInput, ev.Tool = protocol.EventToolCall, string(argsJSON), If(obj["toolName"] != nil, fmt.Sprint(obj["toolName"]), "")
		return ev, true
	case "tool_execution_end":
		code := If(obj["isError"] == true, 1, 0)
		ev.Type, ev.ExitCode, ev.Content = protocol.EventToolResult, &code, TruncateToolText(extractAgentResultText(obj["result"]), 128*1024)
		ev.Tool, _ = obj["toolName"].(string)
		return ev, true
	case "message_end":
		if msg, _ := obj["message"].(map[string]any); msg != nil && msg["stopReason"] == "error" {
			if errMsg, _ := msg["errorMessage"].(string); errMsg != "" {
				ev.Type, ev.Error = protocol.EventError, errMsg
				return ev, true
			}
		}
	case "error":
		m1, _ := obj["error"].(string)
		m2, _ := obj["message"].(string)
		ev.Type, ev.Error = protocol.EventError, cmp.Or(m1, m2)
		return ev, true
	}
	return protocol.BridgeEvent{}, false
}

func extractAgentResultText(res any) string {
	if s, ok := res.(string); ok {
		return s
	}
	b, _ := json.Marshal(res)
	var p struct{ Content []struct{ Text string } }
	if json.Unmarshal(b, &p) == nil && len(p.Content) > 0 {
		var parts []string
		for _, c := range p.Content {
			if c.Text != "" {
				parts = append(parts, c.Text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	return string(b)
}

// ProbeBinaryHelp invokes `<bin> --help` on a resolved CLI runner binary to detect capabilities.
func ProbeBinaryHelp(ctx context.Context, bin string) ([]byte, error) {
	resolved, err := exec.LookPath(strings.TrimSpace(bin))
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, resolved, "--help").CombinedOutput()
}
