package acp

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func (p *acpProcess) handleSessionUpdate(params json.RawMessage) {
	var payload acpSessionUpdateParams
	if json.Unmarshal(params, &payload) != nil || payload.Update.SessionUpdate == "" {
		return
	}
	p.turnMu.RLock()
	turn := p.activeTurns[payload.SessionID]
	p.turnMu.RUnlock()
	if turn == nil {
		return
	}

	evRunner := "acp"
	if p.runner != nil {
		evRunner = p.runner.Name()
	}
	u := &payload.Update
	switch u.SessionUpdate {
	case "agent_message_chunk":
		if text := string(u.Content); text != "" {
			turn.pushStream(true, text)
		}
	case "agent_thought_chunk":
		if text := string(u.Content); text != "" {
			turn.pushStream(false, text)
		}
	case "tool_call":
		tcID := u.ToolCallID
		name := cmp.Or(strings.TrimSpace(u.Title), strings.TrimSpace(u.Name), strings.TrimSpace(u.Kind), "tool")
		input := rawJSONToString(u.RawInput)
		status := strings.ToLower(strings.TrimSpace(u.Status))
		if tcID != "" {
			turn.toolMu.Lock()
			turn.toolNames[tcID] = name
			// OpenCode sends an initial `pending` tool_call with placeholder rawInput (`{"cwd":...}`)
			// followed immediately by `in_progress` with the real command/args. Defer emission until
			// `in_progress` (or completion) so the UI shows the full tool arguments without duplicates.
			if status == "pending" {
				turn.pendingTools[tcID] = pendingToolCall{name: name, input: input}
				turn.toolMu.Unlock()
				return
			}
			turn.toolMu.Unlock()
		}
		turn.flushAndEmit(protocol.BridgeEvent{ReqID: turn.reqID, SessionID: turn.sid, Runner: evRunner, Type: protocol.EventToolCall, Tool: name, ToolInput: input})
	case "tool_call_update":
		status := strings.ToLower(strings.TrimSpace(u.Status))
		tcID := u.ToolCallID
		if status == "in_progress" {
			if tcID == "" {
				return
			}
			turn.toolMu.Lock()
			pt, hadPending := turn.pendingTools[tcID]
			if hadPending {
				delete(turn.pendingTools, tcID)
				name := cmp.Or(strings.TrimSpace(u.Title), strings.TrimSpace(u.Name), pt.name, "tool")
				turn.toolNames[tcID] = name
				input := cmp.Or(rawJSONToString(u.RawInput), pt.input)
				turn.toolMu.Unlock()
				turn.flushAndEmit(protocol.BridgeEvent{ReqID: turn.reqID, SessionID: turn.sid, Runner: evRunner, Type: protocol.EventToolCall, Tool: name, ToolInput: input})
				return
			}
			turn.toolMu.Unlock()
			return
		}
		if status != "completed" && status != "failed" && status != "error" {
			return
		}
		var flushPending *pendingToolCall
		var name string
		if tcID != "" {
			turn.toolMu.Lock()
			if pt, ok := turn.pendingTools[tcID]; ok {
				delete(turn.pendingTools, tcID)
				flushPending = &pt
			}
			name = cmp.Or(strings.TrimSpace(u.Title), strings.TrimSpace(u.Name), turn.toolNames[tcID])
			turn.toolMu.Unlock()
		} else {
			name = cmp.Or(strings.TrimSpace(u.Title), strings.TrimSpace(u.Name))
		}
		name = cmp.Or(name, "tool")
		if flushPending != nil {
			turn.flushAndEmit(protocol.BridgeEvent{ReqID: turn.reqID, SessionID: turn.sid, Runner: evRunner, Type: protocol.EventToolCall, Tool: cmp.Or(flushPending.name, name), ToolInput: flushPending.input})
		}
		// Prefer extracted human-readable text from `content` (OpenCode puts tool stdout there
		// while `rawOutput` only contains metadata); fall back to `rawOutput` when `content` is empty.
		out := string(u.Content)
		if out == "" {
			out = rawJSONToString(u.RawOutput)
		}
		code := 0
		if status == "failed" || status == "error" {
			code = 1
		}
		turn.flushAndEmit(protocol.BridgeEvent{ReqID: turn.reqID, SessionID: turn.sid, Runner: evRunner, Type: protocol.EventToolResult, Tool: name, Content: out, ExitCode: &code})
	case "usage_update":
		var up acpUsageUpdateParams
		if json.Unmarshal(params, &up) == nil {
			recordACPUsageStruct(turn.usage, &up.Update)
		}
	}
}

func (p *acpProcess) handleAgentRequest(rawID json.RawMessage, method string, params json.RawMessage) {
	switch method {
	case "session/request_permission":
		p.handlePermissionRequest(rawID, params)
	case "fs/read_text_file":
		p.handleFSRead(rawID, params)
	case "fs/write_text_file":
		p.handleFSWrite(rawID, params)
	default:
		p.replyError(rawID, -32601, "method not supported: "+method)
	}
}

func (p *acpProcess) handlePermissionRequest(rawID json.RawMessage, params json.RawMessage) {
	var req struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			ToolCallID string          `json:"toolCallId"`
			Title      string          `json:"title"`
			Kind       string          `json:"kind"`
			RawInput   json.RawMessage `json:"rawInput"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		p.replyError(rawID, -32602, "invalid permission params: "+err.Error())
		return
	}

	var allowOnce, allowAny, rejectOnce, rejectAny string
	for _, opt := range req.Options {
		switch opt.Kind {
		case "allow_once":
			if allowOnce == "" {
				allowOnce = opt.OptionID
			}
		case "allow_always":
			if allowAny == "" {
				allowAny = opt.OptionID
			}
		case "reject_once":
			if rejectOnce == "" {
				rejectOnce = opt.OptionID
			}
		case "reject_always":
			if rejectAny == "" {
				rejectAny = opt.OptionID
			}
		}
	}
	allowID := cmp.Or(allowOnce, allowAny)
	rejectID := cmp.Or(rejectOnce, rejectAny)
	if allowID == "" && len(req.Options) > 0 {
		allowID = req.Options[0].OptionID
	}

	p.turnMu.RLock()
	turn := p.activeTurns[req.SessionID]
	p.turnMu.RUnlock()

	toolName := cmp.Or(strings.TrimSpace(req.ToolCall.Title), strings.TrimSpace(req.ToolCall.Kind), "tool")
	approved := true

	// Evaluate per-tool allow / ask / deny policy.
	if turn != nil {
		switch p.runner.evaluateToolPolicy(toolName, req.ToolCall.Kind, turn.prof) {
		case runtime.ToolActionDeny:
			approved = false
		case runtime.ToolActionAsk:
			if broker := runtime.ApprovalBrokerFrom(turn.ctx); broker != nil {
				var rb [6]byte
				_, _ = rand.Read(rb[:])
				aprID := "apr-" + hex.EncodeToString(rb[:])
				rawIn := rawJSONToString(req.ToolCall.RawInput)
				dec, err := broker.Request(turn.ctx, aprID, 10*time.Minute, func() {
					turn.flushAndEmit(protocol.BridgeEvent{
						ReqID:      turn.reqID,
						SessionID:  turn.sid,
						Runner:     p.runner.Name(),
						Type:       protocol.EventApprovalRequest,
						ApprovalID: aprID,
						Tool:       toolName,
						ToolInput:  rawIn,
					})
				})
				if err != nil {
					p.replyResult(rawID, map[string]any{"outcome": map[string]any{"outcome": acpOutcomeCancelled}})
					return
				}
				approved = dec.Approved
			}
		}
	}

	if approved && allowID != "" {
		p.replyResult(rawID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": allowID}})
		return
	}
	if !approved && rejectID != "" {
		p.replyResult(rawID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": rejectID}})
		return
	}
	p.replyResult(rawID, map[string]any{"outcome": map[string]any{"outcome": acpOutcomeCancelled}})
}

func (p *acpProcess) resolveWorkspacePath(raw string) (string, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", errors.New("empty path")
	}
	if !filepath.IsAbs(cleaned) {
		cleaned = filepath.Join(runtime.EffectiveWorkDir(p.runner.workspaceDir), cleaned)
	}
	cleaned = filepath.Clean(cleaned)
	wsClean := filepath.Clean(p.runner.workspaceDir)
	rel, err := filepath.Rel(wsClean, cleaned)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes workspace %q", raw, wsClean)
	}
	return cleaned, nil
}

func (p *acpProcess) activeProfileForSession(sessionID string) *protocol.BridgeRuntimeProfile {
	if sessionID == "" {
		return nil
	}
	p.turnMu.RLock()
	turn := p.activeTurns[sessionID]
	p.turnMu.RUnlock()
	if turn != nil {
		return turn.prof
	}
	return nil
}

func (p *acpProcess) handleFSRead(rawID json.RawMessage, params json.RawMessage) {
	var req struct {
		SessionID string `json:"sessionId"`
		Path      string `json:"path"`
		Line      int    `json:"line"`
		Limit     int    `json:"limit"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		p.replyError(rawID, -32602, err.Error())
		return
	}
	if p.runner != nil && p.runner.evaluateToolPolicy("read_file", "read", p.activeProfileForSession(req.SessionID)) == runtime.ToolActionDeny {
		p.replyError(rawID, -32000, "fs/read_text_file denied by tool permission policy")
		return
	}
	target, err := p.resolveWorkspacePath(req.Path)
	if err != nil {
		p.replyError(rawID, -32602, err.Error())
		return
	}
	data, err := os.ReadFile(target)
	if err != nil {
		p.replyError(rawID, -32000, err.Error())
		return
	}
	content := sliceLines(data, req.Line, req.Limit)
	p.replyResult(rawID, struct {
		Content string `json:"content"`
	}{Content: content})
}

// sliceLines extracts 1-based [startLine, startLine+limit) in a single O(N) byte scan without allocating a line slice.
func sliceLines(data []byte, line, limit int) string {
	if line <= 0 && limit <= 0 {
		return string(data)
	}
	startIdx, curLine := 0, 1
	targetStart := max(1, line)
	if targetStart > 1 {
		for startIdx < len(data) && curLine < targetStart {
			nl := bytes.IndexByte(data[startIdx:], '\n')
			if nl < 0 {
				return ""
			}
			startIdx += nl + 1
			curLine++
		}
	}
	if limit <= 0 {
		return string(data[startIdx:])
	}
	endIdx, taken := startIdx, 0
	for endIdx < len(data) && taken < limit {
		nl := bytes.IndexByte(data[endIdx:], '\n')
		if nl < 0 {
			endIdx = len(data)
			break
		}
		taken++
		if taken == limit {
			endIdx += nl
			break
		}
		endIdx += nl + 1
	}
	return string(data[startIdx:endIdx])
}

func (p *acpProcess) handleFSWrite(rawID json.RawMessage, params json.RawMessage) {
	var req struct {
		SessionID string `json:"sessionId"`
		Path      string `json:"path"`
		Content   string `json:"content"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		p.replyError(rawID, -32602, err.Error())
		return
	}
	if p.runner != nil && p.runner.evaluateToolPolicy("write_file", "edit", p.activeProfileForSession(req.SessionID)) == runtime.ToolActionDeny {
		p.replyError(rawID, -32000, "fs/write_text_file denied by tool permission policy")
		return
	}
	target, err := p.resolveWorkspacePath(req.Path)
	if err != nil {
		p.replyError(rawID, -32602, err.Error())
		return
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		p.replyError(rawID, -32000, err.Error())
		return
	}
	if err := os.WriteFile(target, []byte(req.Content), 0o600); err != nil {
		p.replyError(rawID, -32000, err.Error())
		return
	}
	p.replyResult(rawID, struct{}{})
}

func (r *Runner) evaluateToolPolicy(toolName, toolKind string, prof *protocol.BridgeRuntimeProfile) runtime.ToolPermissionAction {
	perms, list := r.cfg.ToolPermissions, r.cfg.ApprovalTools
	if prof != nil {
		if len(prof.ToolPermissions) > 0 {
			perms = prof.ToolPermissions
		}
		if len(prof.ApprovalTools) > 0 {
			list = prof.ApprovalTools
		}
	}
	kind := strings.ToLower(strings.TrimSpace(toolKind))
	return runtime.EvaluateToolPolicy(perms, list, toolName, kind, readOnlyACPKinds[kind])
}
