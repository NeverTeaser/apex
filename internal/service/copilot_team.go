package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/swarmcore"
)

var copilotTrailingDigitsRe = regexp.MustCompile(`-\d+$`)

func copilotProposeTeamToolSchema() map[string]any {
	strProp := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	intProp := func(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }
	boolProp := func(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
	strArrProp := func(desc string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
	}
	expertSchema := map[string]any{
		"type":     "object",
		"required": []string{"name", "title"},
		"properties": map[string]any{
			"name":            strProp("Short lowercase callsign like architect, reviewer, tester. No trailing -digits and not 'all' or 'coordinator'."),
			"title":           strProp("Human-readable role title, e.g. 架构评审专家."),
			"description":     strProp("What this specialist owns."),
			"system_prompt":   strProp("Optional tailored system prompt for this specialist."),
			"runner":          strProp("Optional runtime engine: builtin-react, omp, or pi."),
			"model_config_id": strProp("Optional model config ID from platform_list_resources."),
			"skill_ids":       strArrProp("Optional skill IDs from platform_list_resources."),
			"mcp_ids":         strArrProp("Optional MCP server IDs from platform_list_resources."),
			"auto_join":       boolProp("Whether this specialist automatically joins every new team session."),
		},
	}
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "platform_propose_team",
			"description": "Validate and emit an interactive Agent Team creation proposal card with coordinator settings and specialist roster for the user to review and confirm with one click. Never silently creates resources.",
			"parameters": map[string]any{
				"type":     "object",
				"required": []string{"id", "name", "roster"},
				"properties": map[string]any{
					"id":              strProp("Lowercase alphanumeric/hyphen team ID, 2-41 chars, e.g. code-review-team."),
					"name":            strProp("Display name of the Agent Team."),
					"description":     strProp("Short mission description of this team."),
					"summary":         strProp("Concise summary explaining the team layout and roster roles."),
					"leader_runner":   strProp("Coordinator runtime engine: builtin-react (default), omp, or pi."),
					"model_config_id": strProp("Coordinator model config ID from platform_list_resources."),
					"gateway_name":    strProp("Egress gateway name from platform_list_resources."),
					"workspace_name":  strProp("Optional shared workspace environment name from platform_list_resources."),
					"max_subagents":   intProp("Max concurrent sub-agents, 1-20, default 4."),
					"max_calls":       intProp("Max delegation calls per round, 1-50, default 16."),
					"roster": map[string]any{
						"type":        "array",
						"items":       expertSchema,
						"description": "Specialist experts in this team, 1-8 concise distinct roles.",
					},
				},
			},
		},
	}
}

func sanitizeCopilotExpertCallsign(raw string, seen map[string]bool) string {
	s := sanitizeSlugOptional(raw, 20)
	s = strings.TrimRight(copilotTrailingDigitsRe.ReplaceAllString(s, ""), "-_")
	if s == "" || s == "all" || s == "coordinator" || strings.HasPrefix(s, "coordinator-") {
		s = "specialist"
	}
	if swarmcore.ValidMemberName(s) != "" {
		s = "specialist"
	}
	cand := s
	for _, suf := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		if !seen[cand] && swarmcore.ValidMemberName(cand) == "" {
			seen[cand] = true
			return cand
		}
		cand = clipStr(s, 18) + "-" + suf
	}
	fallback := "role-" + strings.TrimPrefix(NewReqID(), "req-")[:4]
	seen[fallback] = true
	return fallback
}

func (s *HubService) copilotProposeTeam(ctx context.Context, ns, rawArgs string, onTeamProposal func(domain.CopilotTeamProposal)) (string, int) {
	var a struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Description   string `json:"description"`
		Summary       string `json:"summary"`
		LeaderRunner  string `json:"leader_runner"`
		ModelConfigID string `json:"model_config_id"`
		GatewayName   string `json:"gateway_name"`
		WorkspaceName string `json:"workspace_name"`
		MaxSubagents  int    `json:"max_subagents"`
		MaxCalls      int    `json:"max_calls"`
		Roster        []struct {
			Name          string   `json:"name"`
			Title         string   `json:"title"`
			Description   string   `json:"description"`
			SystemPrompt  string   `json:"system_prompt"`
			Runner        string   `json:"runner"`
			ModelConfigID string   `json:"model_config_id"`
			SkillIDs      []string `json:"skill_ids"`
			MCPIDs        []string `json:"mcp_ids"`
			AutoJoin      bool     `json:"auto_join"`
		} `json:"roster"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &a); err != nil {
		return fmt.Sprintf("invalid team proposal args: %v", err), 1
	}

	id := sanitizeSlugOptional(a.ID, 40)
	if id == "" {
		id = sanitizeSlugOptional(a.Name, 40)
	}
	if len(id) < 2 || !templateIDRegexp.MatchString(id) {
		id = "team-" + strings.TrimPrefix(NewReqID(), "req-")[:6]
	}
	displayName := defaultStr(strings.TrimSpace(a.Name), id)
	leaderRunner := defaultStr(strings.TrimSpace(a.LeaderRunner), "builtin-react")
	gw := defaultStr(strings.TrimSpace(a.GatewayName), s.DefaultGatewayName())
	maxSub := pick(a.MaxSubagents > 0 && a.MaxSubagents <= 20, a.MaxSubagents, 4)
	maxCalls := pick(a.MaxCalls > 0 && a.MaxCalls <= 50, a.MaxCalls, 16)
	var warnings []string

	if existing := s.findTeam(ctx, id); existing != nil {
		warnings = append(warnings, fmt.Sprintf("团队 ID %s 已存在，创建前请修改 ID", id))
	}

	models := s.ListModelConfigs(ctx)
	resolveModel := func(want string, fallbackDefault bool) *domain.ModelConfig {
		w := strings.TrimSpace(want)
		for i := range models {
			if w != "" && (models[i].ID == w || strings.EqualFold(models[i].Name, w) || strings.EqualFold(models[i].ModelID, w)) {
				return &models[i]
			}
		}
		if !fallbackDefault {
			return nil
		}
		for i := range models {
			if models[i].IsDefault {
				return &models[i]
			}
		}
		if len(models) > 0 {
			return &models[0]
		}
		return nil
	}

	chosenLeaderModel := resolveModel(a.ModelConfigID, true)
	if a.ModelConfigID != "" && chosenLeaderModel != nil && chosenLeaderModel.ID != a.ModelConfigID && !strings.EqualFold(chosenLeaderModel.ModelID, a.ModelConfigID) {
		warnings = append(warnings, fmt.Sprintf("未找到协调者模型 %s，已回退到当前租户默认模型", a.ModelConfigID))
	}

	skillByID := map[string]domain.Skill{}
	if skills, err := s.ListSkills(ctx, ns); err == nil {
		for _, sk := range skills {
			skillByID[sk.ID] = sk
		}
	}
	mcpByID := map[string]domain.MCPServer{}
	if mcps, err := s.ListMCPServers(ctx, ns); err == nil {
		for _, m := range mcps {
			mcpByID[m.ID] = m
		}
	}

	seenCallsigns := map[string]bool{}
	roster := make([]domain.TeamExpert, 0, min(len(a.Roster), maxTeamRosterSize))
	for _, rawEx := range a.Roster {
		if len(roster) >= maxTeamRosterSize {
			break
		}
		callsign := sanitizeCopilotExpertCallsign(rawEx.Name, seenCallsigns)
		var exSkills []string
		for _, sid := range rawEx.SkillIDs {
			if sk, ok := skillByID[strings.TrimSpace(sid)]; ok && !slices.Contains(exSkills, sk.ID) {
				exSkills = append(exSkills, sk.ID)
			}
		}
		var exMCPs []domain.MCPBinding
		for _, mid := range rawEx.MCPIDs {
			if m, ok := mcpByID[strings.TrimSpace(mid)]; ok {
				exMCPs = append(exMCPs, domain.MCPBinding{MCPID: m.ID})
			}
		}
		exMC := resolveModel(rawEx.ModelConfigID, false)
		exModelID, exModelCfgID := "", ""
		if exMC != nil {
			exModelCfgID, exModelID = exMC.ID, exMC.ModelID
		}
		exRunner := strings.TrimSpace(rawEx.Runner)
		if exRunner != "" && !s.isKnownTemplateForAtespace(ctx, ns, exRunner) {
			exRunner = ""
		}
		roster = append(roster, domain.TeamExpert{
			Name:          callsign,
			Title:         clipStr(defaultStr(strings.TrimSpace(rawEx.Title), callsign), 64),
			Description:   clipStr(strings.TrimSpace(rawEx.Description), 300),
			SystemPrompt:  strings.TrimSpace(rawEx.SystemPrompt),
			Runner:        exRunner,
			ModelConfigID: exModelCfgID,
			Model:         exModelID,
			SkillIDs:      exSkills,
			MCPBindings:   exMCPs,
			AutoJoin:      rawEx.AutoJoin,
		})
	}

	req := domain.CreateTeamRequest{
		ID:            id,
		Name:          displayName,
		Description:   strings.TrimSpace(a.Description),
		Atespace:      ns,
		GatewayName:   gw,
		WorkspaceName: strings.TrimSpace(a.WorkspaceName),
		LeaderRunner:  leaderRunner,
		Roster:        roster,
		MaxSubagents:  maxSub,
		MaxCalls:      maxCalls,
	}
	modelName := ""
	if chosenLeaderModel != nil {
		req.ModelConfigID = chosenLeaderModel.ID
		req.LeaderModel = chosenLeaderModel.ModelID
		modelName = chosenLeaderModel.Name
	}

	proposal := domain.CopilotTeamProposal{
		ProposalID:   "tprop-" + strings.TrimPrefix(NewReqID(), "req-")[:8],
		Summary:      strings.TrimSpace(a.Summary),
		Request:      req,
		ModelName:    modelName,
		Warnings:     warnings,
		CanCreateNow: true,
	}
	if onTeamProposal != nil {
		onTeamProposal(proposal)
	}
	return copilotJSON(map[string]any{
		"status": "team_proposal_emitted", "proposal_id": proposal.ProposalID,
		"id": req.ID, "name": req.Name, "model": modelName, "roster_count": len(roster),
		"warnings": warnings,
	}, 4096), 0
}
