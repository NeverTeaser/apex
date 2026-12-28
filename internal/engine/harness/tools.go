package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/mcpclient"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

var (
	readSkillSchema = map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "read_skill",
			"description": "Load full SKILL.md instructions for an available Skill.",
			"parameters": map[string]any{
				"type":       "object",
				"required":   []string{"name"},
				"properties": map[string]any{"name": map[string]any{"type": "string"}},
			},
		},
	}
	readMemorySchema = map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "read_memory",
			"description": "Load full Markdown content of a mounted session Memory by slug or name.",
			"parameters": map[string]any{
				"type":       "object",
				"required":   []string{"name"},
				"properties": map[string]any{"name": map[string]any{"type": "string"}},
			},
		},
	}
	sandboxToolSchemas = []map[string]any{
		{"type": "function", "function": map[string]any{"name": "run_shell", "description": "Run a bash command (falls back to sh) inside the on-demand isolated sandbox workspace. Each call runs in a fresh stateless subshell starting at the workspace root unless workdir is specified. Uploaded inputs are under /workspace/inputs/ and files written to /workspace/outputs/ are auto-published. Default timeout is 60s (max 600s); long outputs are truncated head+tail with the full log saved under /workspace/.state/shell_out/. Set background=true for long-running builds, tests, or local servers to run asynchronously (default timeout 600s, max 1800s) and return a job_id immediately for use with shell_job.", "parameters": map[string]any{"type": "object", "required": []string{"command"}, "properties": map[string]any{"command": map[string]any{"type": "string", "description": "Shell command to execute."}, "workdir": map[string]any{"type": "string", "description": "Optional working directory relative to workspace root or inside /workspace."}, "timeout_seconds": map[string]any{"type": "integer", "description": "Optional timeout in seconds (foreground: default 60, max 600; background: default 600, max 1800)."}, "background": map[string]any{"type": "boolean", "description": "Set true to launch asynchronously in the background and return a job_id immediately."}}}}},
		{"type": "function", "function": map[string]any{"name": "shell_job", "description": "Inspect, wait on, read logs of, list, or stop asynchronous background jobs started by run_shell(background=true).", "parameters": map[string]any{"type": "object", "properties": map[string]any{"action": map[string]any{"type": "string", "enum": []string{"status", "logs", "wait", "stop", "list"}, "description": "Operation to perform (default: status)."}, "job_id": map[string]any{"type": "string", "description": "Background job ID returned by run_shell(background=true). Required except for action=list."}, "wait_seconds": map[string]any{"type": "integer", "description": "For action=wait: max seconds to wait before returning current status and latest output (default 15, max 60)."}, "tail_lines": map[string]any{"type": "integer", "description": "Max trailing log lines to include in output (default 80, max 400)."}}}}},
		{"type": "function", "function": map[string]any{"name": "read_file", "description": "Read a text file inside the sandbox workspace.", "parameters": map[string]any{"type": "object", "required": []string{"path"}, "properties": map[string]any{"path": map[string]any{"type": "string"}, "start_line": map[string]any{"type": "integer"}, "end_line": map[string]any{"type": "integer"}}}}},
		{"type": "function", "function": map[string]any{"name": "write_file", "description": "Create or overwrite a text file inside the sandbox workspace.", "parameters": map[string]any{"type": "object", "required": []string{"path", "content"}, "properties": map[string]any{"path": map[string]any{"type": "string"}, "content": map[string]any{"type": "string"}}}}},
		{"type": "function", "function": map[string]any{"name": "edit_file", "description": "Exact search-and-replace edit on a file inside the sandbox workspace.", "parameters": map[string]any{"type": "object", "required": []string{"path", "old_text", "new_text"}, "properties": map[string]any{"path": map[string]any{"type": "string"}, "old_text": map[string]any{"type": "string"}, "new_text": map[string]any{"type": "string"}, "replace_all": map[string]any{"type": "boolean"}}}}},
		{"type": "function", "function": map[string]any{"name": "find_files", "description": "Find files matching a glob pattern inside the sandbox workspace.", "parameters": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}, "pattern": map[string]any{"type": "string"}, "max_results": map[string]any{"type": "integer"}}}}},
		{"type": "function", "function": map[string]any{"name": "grep_search", "description": "Regex search text files inside the sandbox workspace.", "parameters": map[string]any{"type": "object", "required": []string{"pattern"}, "properties": map[string]any{"pattern": map[string]any{"type": "string"}, "path": map[string]any{"type": "string"}, "include": map[string]any{"type": "string"}, "case_insensitive": map[string]any{"type": "boolean"}, "max_results": map[string]any{"type": "integer"}}}}},
		{"type": "function", "function": map[string]any{"name": "publish_artifact", "description": "Persist a file from the sandbox workspace to MinIO.", "parameters": map[string]any{"type": "object", "required": []string{"path"}, "properties": map[string]any{"path": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}}}}},
	}
	sandboxToolSet = map[string]bool{
		"run_shell": true, "shell_job": true, "read_file": true, "write_file": true, "edit_file": true,
		"find_files": true, "grep_search": true, "publish_artifact": true,
	}
	sandboxAllowAliases = map[string][]string{
		"read": {"read_file"}, "read_file": {"read_file"},
		"write": {"write_file", "publish_artifact"}, "write_file": {"write_file", "publish_artifact"},
		"edit": {"edit_file"}, "edit_file": {"edit_file"},
		"grep": {"grep_search"}, "grep_search": {"grep_search"},
		"glob": {"find_files"}, "find": {"find_files"}, "ls": {"find_files"}, "find_files": {"find_files"},
		"bash": {"run_shell", "shell_job"}, "shell": {"run_shell", "shell_job"}, "run_shell": {"run_shell", "shell_job"},
		"shell_job":        {"shell_job"},
		"publish_artifact": {"publish_artifact"},
	}
	readOnlyHarnessTools = map[string]bool{
		"read_file": true, "find_files": true, "grep_search": true,
		"read_skill": true, "read_memory": true, "hub_list_agents": true,
		"hub_board_read": true, "hub_check_run": true,
		"swarm_read": true, "swarm_status": true,
		"platform_get_run_trace": true, "platform_list_runs": true,
		"platform_get_session_messages": true, "platform_get_agent_config": true,
		"platform_list_agents": true, "platform_list_resources": true,
		"platform_get_lifecycle": true,
	}
)

func isReadOnlyHarnessTool(name string) bool {
	return readOnlyHarnessTools[strings.ToLower(strings.TrimSpace(name))]
}

func formatToolMessageContent(out string, exitCode int) string {
	if exitCode == 0 {
		return out
	}
	low := strings.ToLower(out)
	if strings.Contains(low, "[exit_code:") || strings.Contains(low, "exit status ") {
		return out
	}
	if strings.TrimSpace(out) == "" {
		return fmt.Sprintf("[exit_code: %d]", exitCode)
	}
	return fmt.Sprintf("%s\n[exit_code: %d]", out, exitCode)
}

func evaluateHarnessToolPolicy(req TurnRequest, toolName string) runtime.ToolPermissionAction {
	n := strings.ToLower(strings.TrimSpace(toolName))
	for _, raw := range req.DeniedTools {
		k := strings.ToLower(strings.TrimSpace(raw))
		if k == "" {
			continue
		}
		if k == "*" || k == n || slices.Contains(sandboxAllowAliases[k], n) {
			return runtime.ToolActionDeny
		}
	}
	return runtime.EvaluateToolPolicy(req.ToolPermissions, req.ApprovalTools, toolName, "", isReadOnlyHarnessTool(toolName))
}

// filterRemoteMCPServers enforces INV-H6: only HTTP/SSE MCP servers are allowed in the stateless brain.
func filterRemoteMCPServers(servers []protocol.BridgeRuntimeMCPServer) []protocol.BridgeRuntimeMCPServer {
	if len(servers) == 0 {
		return nil
	}
	out := make([]protocol.BridgeRuntimeMCPServer, 0, len(servers))
	for _, s := range servers {
		tr := strings.ToLower(strings.TrimSpace(s.Transport))
		if tr == "" && strings.TrimSpace(s.Endpoint) != "" {
			tr = "http"
		}
		if (tr == "http" || tr == "sse") && strings.TrimSpace(s.Endpoint) != "" {
			s.Transport = tr
			out = append(out, s)
		}
	}
	return out
}

func resolveAllowedSandboxTools(toolMode string, enabledTools, deniedTools []string, toolPerms map[string]string, approvalTools []string, hasSandbox bool) map[string]bool {
	if !hasSandbox {
		return nil
	}
	mode := strings.ToLower(strings.TrimSpace(toolMode))
	if mode == "none" {
		return nil
	}
	var out map[string]bool
	if mode == "allowlist" {
		out = map[string]bool{}
		for _, raw := range enabledTools {
			for _, mapped := range sandboxAllowAliases[strings.ToLower(strings.TrimSpace(raw))] {
				out[mapped] = true
			}
		}
	} else {
		out = make(map[string]bool, len(sandboxToolSet))
		for k := range sandboxToolSet {
			out[k] = true
		}
	}
	for _, raw := range deniedTools {
		k := strings.ToLower(strings.TrimSpace(raw))
		if k == "*" {
			return nil
		}
		delete(out, k)
		for _, mapped := range sandboxAllowAliases[k] {
			delete(out, mapped)
		}
	}
	if len(toolPerms) > 0 {
		for name := range out {
			if runtime.EvaluateToolPolicy(toolPerms, approvalTools, name, "", isReadOnlyHarnessTool(name)) == runtime.ToolActionDeny {
				delete(out, name)
			}
		}
	}
	if !out["run_shell"] {
		delete(out, "shell_job")
	}
	return out
}

func buildHarnessTools(hasSkills, hasMemories bool, collabTools, customTools []map[string]any, mcpSess *mcpclient.TurnSession, allowedSandbox map[string]bool, toolPerms map[string]string, approvalTools []string) []map[string]any {
	var tools []map[string]any
	if len(allowedSandbox) > 0 {
		for _, schema := range sandboxToolSchemas {
			if fn, _ := schema["function"].(map[string]any); fn != nil {
				if name, _ := fn["name"].(string); allowedSandbox[name] {
					tools = append(tools, schema)
				}
			}
		}
	}
	if hasSkills {
		tools = append(tools, readSkillSchema)
	}
	if hasMemories {
		tools = append(tools, readMemorySchema)
	}
	if len(collabTools) > 0 {
		tools = append(tools, collabTools...)
	}
	if len(customTools) > 0 {
		tools = append(tools, customTools...)
	}
	if mcpSess != nil {
		for _, schema := range mcpSess.OpenAIToolsSchema() {
			if len(toolPerms) > 0 {
				if fn, _ := schema["function"].(map[string]any); fn != nil {
					if name, _ := fn["name"].(string); name != "" &&
						runtime.EvaluateToolPolicy(toolPerms, approvalTools, name, "", false) == runtime.ToolActionDeny {
						continue
					}
				}
			}
			tools = append(tools, schema)
		}
	}
	return tools
}

func executeHarnessTool(
	ctx context.Context,
	req TurnRequest,
	sid string,
	skillMap map[string]SkillDoc,
	memoryMap map[string]protocol.BridgeRuntimeMemory,
	mcpSess *mcpclient.TurnSession,
	allowedSandbox map[string]bool,
	name, toolCallID, rawArgs string,
	emit runtime.EmitFunc,
) (string, int, []protocol.ArtifactInfo) {
	if mcpSess != nil && mcpSess.HasTool(name) {
		out, code := mcpSess.Execute(ctx, name, rawArgs)
		return out, code, nil
	}
	if strings.HasPrefix(name, "hub_") || strings.HasPrefix(name, "swarm_") {
		if req.CollabExec == nil {
			return "dynamic collaboration is not enabled on this agent", 1, nil
		}
		out, code := req.CollabExec(ctx, name, rawArgs)
		return out, code, nil
	}
	if strings.HasPrefix(name, "platform_") {
		if req.CustomExec == nil {
			return "platform tool is not enabled on this agent", 1, nil
		}
		out, code := req.CustomExec(ctx, name, rawArgs)
		return out, code, nil
	}
	if sandboxToolSet[name] {
		if req.SandboxExec == nil || !allowedSandbox[name] {
			return fmt.Sprintf("tool %q is not enabled for this agent", name), 1, nil
		}
		return req.SandboxExec.ExecuteTool(ctx, SandboxToolCall{
			ReqID: req.ReqID, Atespace: req.Atespace, TaskName: req.TaskName, SessionID: sid,
			ToolName: name, ToolCallID: toolCallID, ToolArgs: rawArgs, Skills: req.Skills, Env: req.SessionEnv,
			InputArtifacts: req.InputArtifacts,
			OnStatus: func(msg string) {
				emit(protocol.BridgeEvent{ReqID: req.ReqID, Type: protocol.EventStatus, SessionID: sid, Runner: RunnerName, Content: msg})
			},
			OnPhase: func(ev protocol.BridgeEvent) {
				ev.ReqID, ev.SessionID, ev.Runner = req.ReqID, sid, RunnerName
				emit(ev)
			},
			OnToolOutput: func(stream, chunk string) {
				if chunk == "" {
					return
				}
				emit(protocol.BridgeEvent{
					ReqID: req.ReqID, Type: protocol.EventToolOutput, SessionID: sid,
					Runner: RunnerName, Tool: name, ToolCallID: toolCallID, Content: chunk,
					Meta: map[string]any{"stream": stream},
				})
			},
		})
	}
	var a struct {
		Name string `json:"name"`
	}
	if strings.TrimSpace(rawArgs) != "" && json.Unmarshal([]byte(rawArgs), &a) != nil {
		return "invalid arguments for " + name, 1, nil
	}
	switch name {
	case "read_skill":
		k := strings.ToLower(strings.TrimSpace(a.Name))
		if sk, ok := skillMap[k]; ok {
			body := runtime.TruncateToolText(sk.Content, 32*1024)
			if req.SandboxExec != nil {
				if slug := runtime.SanitizeSkillName(sk.Name); slug != "" {
					body += fmt.Sprintf("\n\n[Sandbox skill directory: /workspace/.agents/skills/%s/ — run scripts and read bundled data directly from this path without searching /]", slug)
				}
			}
			return body, 0, nil
		}
		avail := make([]string, 0, len(skillMap))
		for _, sk := range skillMap {
			avail = append(avail, sk.Name)
		}
		slices.Sort(avail)
		return fmt.Sprintf("skill %q not found (available: %s)", a.Name, strings.Join(avail, ", ")), 1, nil
	case "read_memory":
		k := strings.ToLower(strings.TrimSpace(a.Name))
		m, ok := memoryMap[k]
		if !ok {
			for _, cand := range memoryMap {
				if strings.EqualFold(cand.Name, a.Name) || strings.EqualFold(cand.Slug, a.Name) {
					m, ok = cand, true
					break
				}
			}
		}
		if !ok {
			return fmt.Sprintf("memory %q not found", a.Name), 1, nil
		}
		if strings.TrimSpace(m.Content) != "" {
			return runtime.TruncateToolText(m.Content, 32*1024), 0, nil
		}
		if m.ReadKey != "" && req.MemoryLoader != nil {
			body, err := req.MemoryLoader(ctx, m.ReadKey)
			if err != nil {
				return fmt.Sprintf("read memory %q failed: %v", m.Slug, err), 1, nil
			}
			return runtime.TruncateToolText(body, 32*1024), 0, nil
		}
		return fmt.Sprintf("memory %q has no readable content", m.Slug), 1, nil
	default:
		return fmt.Sprintf("unknown or disabled tool %q", name), 1, nil
	}
}
