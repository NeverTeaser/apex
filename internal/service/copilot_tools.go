package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

var copilotAgentNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func copilotToolSchemas(canCreateAgent bool) []map[string]any {
	fn := func(name, desc string, props map[string]any, req ...string) map[string]any {
		params := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			params["required"] = req
		}
		return map[string]any{
			"type":     "function",
			"function": map[string]any{"name": name, "description": desc, "parameters": params},
		}
	}
	strProp := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	intProp := func(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }
	boolProp := func(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
	strArrProp := func(desc string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
	}

	tools := []map[string]any{
		fn("platform_get_run_trace", "Get complete execution trace tree, timing breakdown, token usage, spans, tool calls, and errors for a run_id in the active tenant.", map[string]any{
			"run_id": strProp("The run ID to inspect, e.g. req-xxxxxxxx."),
		}, "run_id"),
		fn("platform_list_runs", "List recent agent runs in the active tenant with optional task_name, session_id, or status filters.", map[string]any{
			"task_name":  strProp("Optional agent instance name filter."),
			"session_id": strProp("Optional session ID filter."),
			"status":     strProp("Optional status filter: running, completed, failed, canceled."),
			"limit":      intProp("Max rows to return, default 15, max 40."),
		}),
		fn("platform_get_session_messages", "Read recent conversation turns and tool steps for an agent session in the active tenant.", map[string]any{
			"task_name":  strProp("Agent instance name."),
			"session_id": strProp("Session ID, defaults to 'default'."),
			"limit":      intProp("Max messages to return, default 12, max 30."),
		}, "task_name"),
		fn("platform_get_agent_config", "Inspect an agent instance configuration including runner, execution_mode, model, reasoning_effort, gateway, workspace, skills, MCP servers, collab settings, and bridge status.", map[string]any{
			"task_name": strProp("Agent instance name."),
		}, "task_name"),
		fn("platform_list_agents", "List all agent instances currently deployed in the active tenant.", map[string]any{}),
		fn("platform_list_resources", "List available models, egress gateways with allowed host rules, skills, MCP servers, workspaces, and env profiles in the active tenant.", map[string]any{}),
		fn("platform_get_lifecycle", "Get agent startup latency, readiness rate, failures, and session creation events in the active tenant.", map[string]any{
			"task_name": strProp("Optional agent instance name."),
			"range":     strProp("Time window: 24h, 7d, or 30d."),
		}),
	}
	if canCreateAgent {
		tools = append(tools, fn("platform_propose_agent", "Validate and emit an interactive Agent creation proposal card for the user to review and confirm with one click. Never silently creates resources.", map[string]any{
			"name":                  strProp("Lowercase alphanumeric/hyphen agent name, e.g. sku-analyst."),
			"goal":                  strProp("Short description of what this agent does."),
			"summary":               strProp("Concise summary of why these bindings and settings were chosen."),
			"runner":                strProp("Runtime engine: builtin-react (default), omp, or pi."),
			"model_config_id":       strProp("Model config ID from platform_list_resources."),
			"reasoning_effort":      strProp("Optional reasoning effort: none, low, medium, high, or empty for model default."),
			"gateway_name":          strProp("Egress gateway name from platform_list_resources."),
			"workspace_name":        strProp("Optional workspace environment name from platform_list_resources."),
			"skill_ids":             strArrProp("Optional skill IDs from platform_list_resources."),
			"mcp_ids":               strArrProp("Optional MCP server IDs from platform_list_resources."),
			"env_profile_ids":       strArrProp("Optional env profile IDs from platform_list_resources."),
			"system_prompt":         strProp("Optional tailored system prompt for this agent."),
			"tool_preset":           strProp("Tool preset: full (default), files, readonly, or none."),
			"web_search":            boolProp("Whether to enable native web search."),
			"enable_collab":         boolProp("Whether to enable multi-agent delegation."),
			"collab_allowed_agents": strArrProp("Optional allowed collaborator agent names when enable_collab is true."),
		}, "name", "goal"))
	}
	return tools
}

func copilotJSON(v any, maxLen int) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	if maxLen > 0 && len(raw) > maxLen {
		return string(raw[:maxLen]) + "...(truncated)"
	}
	return string(raw)
}

func truncCopilotStr(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes]) + "..."
}

func summarizeTraceNode(n domain.TraceRunNode, depth int) map[string]any {
	r := n.Run
	spans := make([]map[string]any, 0, min(len(n.Spans), 40))
	for i, sp := range n.Spans {
		if i >= 40 {
			break
		}
		item := map[string]any{
			"kind": sp.Kind, "name": sp.Name, "status": sp.Status,
			"offset_ms": sp.OffsetMs, "duration_ms": sp.DurationMs,
		}
		if sp.Step > 0 {
			item["step"] = sp.Step
		}
		if sp.ExitCode != nil {
			item["exit_code"] = *sp.ExitCode
		}
		if sp.Input != "" {
			item["input"] = truncCopilotStr(sp.Input, 260)
		}
		if sp.Output != "" {
			item["output"] = truncCopilotStr(sp.Output, 360)
		}
		if len(sp.Meta) > 0 {
			item["meta"] = sp.Meta
		}
		spans = append(spans, item)
	}
	children := make([]map[string]any, 0, len(n.Children))
	if depth < 4 {
		for _, ch := range n.Children {
			children = append(children, summarizeTraceNode(ch, depth+1))
		}
	}
	return map[string]any{
		"run_id": r.ID, "task_name": r.TaskName, "session_id": r.SessionID,
		"source": r.Source, "status": r.Status, "runner": r.Runner,
		"model": r.Model, "model_config_id": r.ModelConfigID,
		"duration_ms": r.DurationMs, "first_token_ms": r.FirstTokenMs,
		"input_tokens": r.InputTokens, "output_tokens": r.OutputTokens,
		"tool_call_count": r.ToolCallCount, "estimated_cost": r.EstimatedCost,
		"error_message": r.ErrorMessage,
		"prompt":        truncCopilotStr(r.Prompt, 300),
		"content":       truncCopilotStr(r.Content, 400),
		"span_count":    len(n.Spans), "spans": spans, "children": children,
	}
}

func (s *HubService) executeCopilotTool(
	ctx context.Context,
	ns string,
	canCreateAgent bool,
	onProposal func(domain.CopilotAgentProposal),
	name, rawArgs string,
) (string, int) {
	switch name {
	case "platform_get_run_trace":
		var a struct {
			RunID string `json:"run_id"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &a); err != nil || strings.TrimSpace(a.RunID) == "" {
			return "run_id is required", 1
		}
		trace, err := s.GetRunTrace(ctx, strings.TrimSpace(a.RunID))
		if err != nil {
			return err.Error(), 1
		}
		return copilotJSON(map[string]any{
			"trace_id": trace.TraceID, "focus_run_id": trace.FocusRunID,
			"total_runs": trace.TotalRuns, "total_duration_ms": trace.TotalDuration,
			"total_tokens": trace.TotalTokens, "estimated_cost": trace.EstimatedCost,
			"cost_currency": trace.CostCurrency,
			"root":          summarizeTraceNode(trace.Root, 0),
		}, 28*1024), 0

	case "platform_list_runs":
		var a struct {
			TaskName  string `json:"task_name"`
			SessionID string `json:"session_id"`
			Status    string `json:"status"`
			Limit     int    `json:"limit"`
		}
		_ = json.Unmarshal([]byte(rawArgs), &a)
		limit := min(max(a.Limit, 15), 40)
		if a.Limit > 0 && a.Limit < 15 {
			limit = a.Limit
		}
		res, err := s.ListRuns(ctx, domain.RunFilter{
			Atespace: ns, TaskName: strings.TrimSpace(a.TaskName),
			SessionID: strings.TrimSpace(a.SessionID), Status: strings.TrimSpace(a.Status),
			Limit: limit,
		})
		if err != nil {
			return err.Error(), 1
		}
		items := make([]map[string]any, 0, len(res.Runs))
		for _, r := range res.Runs {
			items = append(items, map[string]any{
				"run_id": r.ID, "task_name": r.TaskName, "session_id": r.SessionID,
				"status": r.Status, "source": r.Source, "model": r.Model,
				"duration_ms": r.DurationMs, "first_token_ms": r.FirstTokenMs,
				"input_tokens": r.InputTokens, "output_tokens": r.OutputTokens,
				"tool_call_count": r.ToolCallCount, "error_message": truncCopilotStr(r.ErrorMessage, 200),
				"prompt": truncCopilotStr(r.Prompt, 120), "created_at": r.CreatedAt,
			})
		}
		return copilotJSON(map[string]any{"total": res.Total, "runs": items}, 20*1024), 0

	case "platform_get_session_messages":
		var a struct {
			TaskName  string `json:"task_name"`
			SessionID string `json:"session_id"`
			Limit     int    `json:"limit"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &a); err != nil || strings.TrimSpace(a.TaskName) == "" {
			return "task_name is required", 1
		}
		if err := s.requireTaskAccess(ctx, ns, strings.TrimSpace(a.TaskName)); err != nil {
			return err.Error(), 1
		}
		sid := defaultStr(strings.TrimSpace(a.SessionID), "default")
		msgs := s.LoadTranscript(ctx, ns, strings.TrimSpace(a.TaskName), sid)
		limit := pick(a.Limit > 0 && a.Limit <= 30, a.Limit, 12)
		if len(msgs) > limit {
			msgs = msgs[len(msgs)-limit:]
		}
		out := make([]map[string]any, 0, len(msgs))
		for _, m := range msgs {
			out = append(out, map[string]any{
				"role": m.Role, "content": truncCopilotStr(m.Content, 400),
				"step_count": len(m.Steps), "step_summary": m.StepSummary,
				"artifact_count": len(m.Artifacts), "timestamp": m.Timestamp,
			})
		}
		return copilotJSON(map[string]any{"task_name": a.TaskName, "session_id": sid, "messages": out}, 20*1024), 0

	case "platform_get_agent_config":
		var a struct {
			TaskName string `json:"task_name"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &a); err != nil || strings.TrimSpace(a.TaskName) == "" {
			return "task_name is required", 1
		}
		task, err := s.GetTask(ctx, ns, strings.TrimSpace(a.TaskName))
		if err != nil {
			return err.Error(), 1
		}
		return copilotJSON(task, 20*1024), 0

	case "platform_list_agents":
		resp, err := s.ListTasks(ctx, ns)
		if err != nil {
			return err.Error(), 1
		}
		var out []map[string]any
		eachAXItem(resp, "tasks", func(m map[string]any, tname string) {
			out = append(out, map[string]any{
				"name": tname, "execution_mode": m["execution_mode"],
				"runner":       mapStr(m, "metadata", "labels", "runner"),
				"gateway":      mapStr(m, "spec", "gateway", "name"),
				"workspace":    mapStr(m, "spec", "workspace", "name"),
				"description":  truncCopilotStr(mapStr(m, "spec", "goal", "text"), 140),
				"bridge_state": m["bridge"],
			})
		})
		return copilotJSON(map[string]any{"tenant": ns, "agents": out}, 18*1024), 0

	case "platform_list_resources":
		return s.copilotListResources(ctx, ns), 0

	case "platform_get_lifecycle":
		var a struct {
			TaskName string `json:"task_name"`
			Range    string `json:"range"`
		}
		_ = json.Unmarshal([]byte(rawArgs), &a)
		rep, err := s.Lifecycle(ctx, ns, strings.TrimSpace(a.TaskName), defaultStr(a.Range, "7d"), "", 20, 0)
		if err != nil {
			return err.Error(), 1
		}
		return copilotJSON(rep, 18*1024), 0

	case "platform_propose_agent":
		if !canCreateAgent {
			return "forbidden: developer or admin role is required in this tenant to create agents", 1
		}
		return s.copilotProposeAgent(ctx, ns, rawArgs, onProposal)

	default:
		return fmt.Sprintf("unknown platform tool %q", name), 1
	}
}

func (s *HubService) copilotListResources(ctx context.Context, ns string) string {
	models := s.ListModelConfigs(ctx)
	modelList := make([]map[string]any, 0, len(models))
	for _, m := range models {
		modelList = append(modelList, map[string]any{
			"id": m.ID, "name": m.Name, "model_id": m.ModelID,
			"api_protocol": m.APIProtocol, "reasoning": m.Reasoning,
			"reasoning_effort": m.ReasoningEffort, "web_search": m.WebSearch,
			"is_default": m.IsDefault, "is_shared": m.IsShared,
		})
	}
	var gateways []map[string]any
	if resp, err := s.ListGateways(ctx, ns); err == nil {
		eachAXItem(resp, "gateways", func(m map[string]any, gname string) {
			var egress any
			if spec := mapObj(m, "spec"); spec != nil {
				egress = spec["egress"]
			}
			gateways = append(gateways, map[string]any{
				"name": gname, "egress": egress,
			})
		})
	}
	var workspaces []string
	if resp, err := s.ListWorkspaces(ctx, ns); err == nil {
		eachAXItem(resp, "workspaces", func(_ map[string]any, wname string) {
			if !strings.HasPrefix(wname, "sys-") {
				workspaces = append(workspaces, wname)
			}
		})
	}
	var skillList []map[string]any
	if skills, err := s.ListSkills(ctx, ns); err == nil {
		for _, sk := range skills {
			skillList = append(skillList, map[string]any{
				"id": sk.ID, "name": sk.Name, "slug": sk.Slug,
				"description": truncCopilotStr(sk.Description, 140),
			})
		}
	}
	var mcpList []map[string]any
	if mcps, err := s.ListMCPServers(ctx, ns); err == nil {
		for _, m := range mcps {
			mcpList = append(mcpList, map[string]any{
				"id": m.ID, "name": m.Name, "transport": m.Transport, "enabled": m.Enabled,
			})
		}
	}
	var envList []map[string]any
	if profiles, err := s.ListEnvProfiles(ctx, ns); err == nil {
		for _, p := range profiles {
			envList = append(envList, map[string]any{"id": p.ID, "name": p.Name, "description": truncCopilotStr(p.Description, 120)})
		}
	}
	return copilotJSON(map[string]any{
		"tenant": ns, "default_gateway": s.DefaultGatewayName(),
		"models": modelList, "gateways": gateways, "workspaces": workspaces,
		"skills": skillList, "mcp_servers": mcpList, "env_profiles": envList,
	}, 24*1024)
}

func (s *HubService) copilotProposeAgent(ctx context.Context, ns, rawArgs string, onProposal func(domain.CopilotAgentProposal)) (string, int) {
	var a struct {
		Name                string   `json:"name"`
		Goal                string   `json:"goal"`
		Summary             string   `json:"summary"`
		Runner              string   `json:"runner"`
		ModelConfigID       string   `json:"model_config_id"`
		ReasoningEffort     string   `json:"reasoning_effort"`
		GatewayName         string   `json:"gateway_name"`
		WorkspaceName       string   `json:"workspace_name"`
		SkillIDs            []string `json:"skill_ids"`
		MCPIDs              []string `json:"mcp_ids"`
		EnvProfileIDs       []string `json:"env_profile_ids"`
		SystemPrompt        string   `json:"system_prompt"`
		ToolPreset          string   `json:"tool_preset"`
		WebSearch           *bool    `json:"web_search"`
		EnableCollab        bool     `json:"enable_collab"`
		CollabAllowedAgents []string `json:"collab_allowed_agents"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &a); err != nil {
		return fmt.Sprintf("invalid proposal args: %v", err), 1
	}
	name := sanitizeSlug(a.Name, 40)
	if name == "" || !copilotAgentNameRe.MatchString(name) {
		name = "agent-" + strings.TrimPrefix(NewReqID(), "req-")[:6]
	}
	runner := defaultStr(strings.TrimSpace(a.Runner), "builtin-react")
	gw := defaultStr(strings.TrimSpace(a.GatewayName), s.DefaultGatewayName())
	var warnings []string

	// Validate model against tenant-visible models; fall back to tenant default model.
	models := s.ListModelConfigs(ctx)
	var chosenModel *domain.ModelConfig
	for i := range models {
		if a.ModelConfigID != "" && (models[i].ID == a.ModelConfigID || strings.EqualFold(models[i].Name, a.ModelConfigID) || strings.EqualFold(models[i].ModelID, a.ModelConfigID)) {
			chosenModel = &models[i]
			break
		}
	}
	if chosenModel == nil {
		if a.ModelConfigID != "" {
			warnings = append(warnings, fmt.Sprintf("未找到模型 %s，已回退到当前租户默认模型", a.ModelConfigID))
		}
		for i := range models {
			if models[i].IsDefault {
				chosenModel = &models[i]
				break
			}
		}
		if chosenModel == nil && len(models) > 0 {
			chosenModel = &models[0]
		}
	}

	// Validate skills & MCP servers strictly inside current tenant.
	var validSkillIDs, skillNames []string
	if len(a.SkillIDs) > 0 {
		if skills, err := s.ListSkills(ctx, ns); err == nil {
			byID := make(map[string]domain.Skill, len(skills))
			for _, sk := range skills {
				byID[sk.ID] = sk
			}
			for _, id := range a.SkillIDs {
				if sk, ok := byID[strings.TrimSpace(id)]; ok && !slices.Contains(validSkillIDs, sk.ID) {
					validSkillIDs = append(validSkillIDs, sk.ID)
					skillNames = append(skillNames, sk.Name)
				} else {
					warnings = append(warnings, fmt.Sprintf("跳过不可用技能 %s", id))
				}
			}
		}
	}
	var mcpBindings []domain.MCPBinding
	var mcpNames []string
	if len(a.MCPIDs) > 0 {
		if mcps, err := s.ListMCPServers(ctx, ns); err == nil {
			byID := make(map[string]domain.MCPServer, len(mcps))
			for _, m := range mcps {
				byID[m.ID] = m
			}
			for _, id := range a.MCPIDs {
				if m, ok := byID[strings.TrimSpace(id)]; ok {
					mcpBindings = append(mcpBindings, domain.MCPBinding{MCPID: m.ID})
					mcpNames = append(mcpNames, m.Name)
				} else {
					warnings = append(warnings, fmt.Sprintf("跳过不可用 MCP %s", id))
				}
			}
		}
	}
	if existing, err := s.GetTask(ctx, ns, name); err == nil && existing != nil {
		warnings = append(warnings, fmt.Sprintf("Agent 名称 %s 已存在，创建前请修改名称", name))
	}
	toolPreset := strings.ToLower(strings.TrimSpace(a.ToolPreset))
	switch toolPreset {
	case "", "all", "default":
		toolPreset = "full"
	case "full", "files", "readonly", "none":
	default:
		warnings = append(warnings, fmt.Sprintf("不支持的工具策略 %s，已调整为 full", a.ToolPreset))
		toolPreset = "full"
	}

	autoResume := true
	req := domain.CreateTaskRequest{
		Name: name, Atespace: ns, Runner: runner, GatewayName: gw,
		WorkspaceName: strings.TrimSpace(a.WorkspaceName),
		Goal:          strings.TrimSpace(a.Goal),
		SystemPrompt:  strings.TrimSpace(a.SystemPrompt),
		ToolPreset:    toolPreset,
		SkillIDs:      validSkillIDs, MCPBindings: mcpBindings,
		EnvProfileIDs: a.EnvProfileIDs, WebSearch: a.WebSearch,
		EnableCollab: a.EnableCollab, CollabAllowedAgents: a.CollabAllowedAgents,
		AutoResume: &autoResume,
	}
	modelName := ""
	if chosenModel != nil {
		req.ModelConfigID = chosenModel.ID
		req.Model = chosenModel.ModelID
		modelName = chosenModel.Name
	}
	if eff, err := normalizeReasoningEffort(a.ReasoningEffort); err == nil && eff != "" {
		req.ReasoningEffort = &eff
	}
	proposal := domain.CopilotAgentProposal{
		ProposalID: "prop-" + strings.TrimPrefix(NewReqID(), "req-")[:8],
		Summary:    strings.TrimSpace(a.Summary),
		Request:    req, ModelName: modelName, SkillNames: skillNames, MCPNames: mcpNames,
		Warnings: warnings, CanCreateNow: true,
	}
	if onProposal != nil {
		onProposal(proposal)
	}
	return copilotJSON(map[string]any{
		"status": "proposal_emitted", "proposal_id": proposal.ProposalID,
		"name": req.Name, "model": modelName, "gateway": req.GatewayName,
		"warnings": warnings,
	}, 4096), 0
}
