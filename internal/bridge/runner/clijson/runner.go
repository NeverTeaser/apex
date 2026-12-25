package clijson

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type Runner struct {
	locks                                                          runtime.SessionLockMap
	cmdTemplate, workspaceDir, internalDir, sessFile, defaultModel string
}

func New(cfg bridgecfg.Config) *Runner {
	ws := cmp.Or(cfg.WorkspaceDir, "/workspace")
	in := filepath.Join(ws, ".ax")
	_ = os.MkdirAll(in, 0o750)
	return &Runner{cmdTemplate: cmp.Or(strings.TrimSpace(cfg.CLICommand), `sh -c 'printf "{\"type\":\"delta\",\"content\":\"[cli-json] received: %s\\n\"}\n" "$AGENT_PROMPT"'`), workspaceDir: ws, internalDir: in, sessFile: filepath.Join(in, "cli-session"), defaultModel: strings.TrimSpace(cfg.Model.Model)}
}

func (r *Runner) Name() string { return "cli-json" }

func (r *Runner) HandleTurn(ctx context.Context, reqID, sessionID, userMsg, modelOverride string, emit runtime.EmitFunc) error {
	sid := runtime.NormalizeSessionKey(sessionID)
	defer r.locks.Lock(sid)()
	sc := runtime.SessionTurnConfigFrom(ctx)
	if len(sc.Memories) > 0 {
		memDir, memErr := runtime.SyncSessionMemories(r.workspaceDir, sid, sc.Memories)
		if memErr != nil {
			return memErr
		}
		defer func() { _ = runtime.RemoveSessionMemories(r.workspaceDir, sid) }()

		userMsg = runtime.BuildSessionMemoriesHint(sc.Memories, memDir, false) + "\n\n[User Request]\n" + userMsg
	}
	sessFile := r.sessFile
	if sid != "default" {
		dir := filepath.Join(r.internalDir, "cli-sessions")
		_ = os.MkdirAll(dir, 0o750)
		sessFile = filepath.Join(dir, sid)
	}
	b, _ := os.ReadFile(sessFile)
	var usage runtime.TurnUsageAccumulator
	recordUsage := func(raw any, model string) {
		if raw == nil {
			return
		}
		var w runtime.WireUsage
		if jb, err := json.Marshal(raw); err == nil && json.Unmarshal(jb, &w) == nil {
			w.Record(&usage, model)
		}
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", r.cmdTemplate)
	env := append(runtime.MergeSessionEnv(os.Environ(), sc.Env), "AGENT_PROMPT="+userMsg, "AX_SESSION_ID="+sid, "AGENT_SESSION_ID="+strings.TrimSpace(string(b)), "AGENT_MODEL_OVERRIDE="+modelOverride)
	if sp := strings.TrimSpace(sc.SystemPrompt); sp != "" {
		mergedPrompt, _ := runtime.MergeSessionSystemPrompt(os.Getenv("AGENT_SYSTEM_PROMPT"), false, sc)
		env = append(env, "AGENT_SYSTEM_PROMPT="+mergedPrompt, "AGENT_SESSION_SYSTEM_PROMPT="+sp, "AGENT_SESSION_SYSTEM_PROMPT_MODE="+cmp.Or(strings.TrimSpace(sc.SystemPromptMode), "override"))
	}
	cmd.Dir, cmd.Env = runtime.EffectiveWorkDir(r.workspaceDir), env
	if err := runtime.RunJSONLSubprocess(ctx, cmd, r.Name(), reqID, sid, emit, func(obj map[string]any, rawLine string) (protocol.BridgeEvent, bool) {
		if csid, ok := obj["session_id"].(string); ok && csid != "" {
			_ = os.WriteFile(sessFile, []byte(csid), 0o600)
		}
		model, _ := obj["model"].(string)
		if uObj, ok := obj["usage"]; ok {
			recordUsage(uObj, model)
		}
		ev := protocol.BridgeEvent{ReqID: reqID, SessionID: sid, Runner: r.Name(), Type: protocol.EventDelta}
		switch obj["type"] {
		case "session":
			return protocol.BridgeEvent{}, false
		case "usage":
			if _, ok := obj["usage"]; !ok {
				recordUsage(obj, model)
			}
			return protocol.BridgeEvent{}, false
		case "thinking":
			ev.Type = protocol.EventThinking
			ev.Content, _ = obj["content"].(string)
			return ev, ev.Content != ""
		case "delta", "text", "assistant", "result":
			for _, k := range []string{"content", "result", "text"} {
				if c, ok := obj[k].(string); ok && c != "" {
					ev.Content = c
					return ev, true
				}
			}
		case "tool_use", "tool_call":
			n1, _ := obj["name"].(string)
			n2, _ := obj["tool"].(string)
			jb, _ := json.Marshal(obj["input"])
			ev.Type, ev.Tool, ev.ToolInput = protocol.EventToolCall, cmp.Or(n1, n2), string(jb)
			return ev, true
		case "tool_result":
			ev.Type = protocol.EventToolResult
			ev.Tool, _ = obj["tool"].(string)
			ev.Content, _ = obj["content"].(string)
			if ec, ok := obj["exit_code"].(float64); ok {
				code := int(ec)
				ev.ExitCode = &code
			}
			return ev, true
		}
		ev.Content, ev.Meta = rawLine+"\n", obj
		return ev, true
	}); err != nil {
		return err
	}
	emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventDone, SessionID: sid, Runner: r.Name(), Meta: usage.ToDoneMeta(cmp.Or(modelOverride, r.defaultModel))})
	return nil
}
