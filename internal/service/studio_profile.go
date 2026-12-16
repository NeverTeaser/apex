package service

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

// --- Runtime Profile Compiler ---

func resolveToolPreset(preset string, custom []string) (string, []string) {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "none":
		return "none", nil
	case "readonly":
		return "allowlist", []string{"read", "grep", "glob"}
	case "files":
		return "allowlist", []string{"read", "grep", "glob", "write", "edit"}
	case "custom":
		if cleaned := dedupeTrimStrings(custom); len(cleaned) > 0 {
			return "allowlist", cleaned
		}
		return "none", nil
	default:
		return "default", nil
	}
}

// intersectAllowlists computes the meet in the tool-permission lattice (nil = ⊤ allow-all; [__none__] = ⊥ deny-all) (INV-18a).
func intersectAllowlists(adminDefault, bindingAllowed []string) []string {
	a, b := dedupeTrimStrings(adminDefault), dedupeTrimStrings(bindingAllowed)
	if len(a) == 0 {
		return b
	} else if len(b) == 0 {
		return a
	}
	out := slices.DeleteFunc(slices.Clone(b), func(x string) bool { return !slices.Contains(a, x) })
	return pick(len(out) == 0, []string{denyAllToolSentinel}, out)
}

func (s *HubService) ResolveMCPServerForProxy(ctx context.Context, id string) (string, map[string]string, error) {
	if err := s.requireMeta(""); err != nil {
		return "", nil, err
	}
	m, err := mustGet(ctx, id, s.meta.GetMCPServer, "MCP 服务不存在或已禁用")
	if err = firstErr(err, rejectf(m != nil && !m.Enabled, errNF, "MCP 服务不存在或已禁用"), invalidIf(m != nil && m.Transport != "http" && m.Transport != "sse", "仅 HTTP/SSE MCP 支持控制面代理")); err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(m.Endpoint), s.buildMCPHeaders(ctx, *m, nil, false), nil
}

func (s *HubService) buildSandboxMCPServer(ctx context.Context, m domain.MCPServer, effectiveAllowed []string) protocol.BridgeRuntimeMCPServer {
	sandboxEndpoint, isHTTP, platformHost := m.Endpoint, m.Transport == "http" || m.Transport == "sse", strings.TrimSpace(s.cfg.PlatformHost)
	var headers map[string]string
	if isHTTP && platformHost != "" {
		sandboxEndpoint = fmt.Sprintf("http://%s:%d/internal/bridge/mcp/%s", platformHost, pick(s.cfg.PlatformPort > 0, s.cfg.PlatformPort, 8080), url.PathEscape(m.ID))
		if tok := strings.TrimSpace(s.cfg.BridgeToken); tok != "" {
			headers = map[string]string{"X-Bridge-Token": tok}
		}
	} else if isHTTP {
		sandboxEndpoint = rewriteEndpointForSandbox(m.Endpoint, s.EgressAliasDomain())
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(m.Endpoint)), "http://") {
			if h := s.buildMCPHeaders(ctx, m, nil, false); len(h) > 0 {
				headers = h
			}
		} else if len(m.Headers) > 0 {
			headers = maps.Clone(m.Headers)
		}
	} else if len(m.Headers) > 0 {
		headers = maps.Clone(m.Headers)
	}
	return protocol.BridgeRuntimeMCPServer{Slug: m.Slug, Transport: m.Transport, Endpoint: sandboxEndpoint, Command: m.Command, Args: m.Args, Env: m.Env, Headers: headers, AllowedTools: effectiveAllowed}
}

func (s *HubService) CompileBridgeProfile(ctx context.Context, profileID, teamID string) (protocol.BridgeRuntimeProfile, error) {
	if err := s.requireMeta(""); err != nil {
		return protocol.BridgeRuntimeProfile{}, err
	}
	pid, tid := strings.TrimSpace(profileID), strings.TrimSpace(teamID)
	sa, err := mustGet(ctx, pid, s.meta.GetSmartAgent, "profile not found")
	if err != nil {
		return protocol.BridgeRuntimeProfile{}, err
	}
	mcpIDs := make([]string, 0, len(sa.MCPBindings))
	for _, bind := range sa.MCPBindings {
		mcpIDs = append(mcpIDs, bind.MCPID)
	}
	callableIDs := make([]string, 0, len(sa.CallableAgents))
	for _, c := range sa.CallableAgents {
		if aid := strings.TrimSpace(c.AgentID); aid != "" && !strings.EqualFold(aid, sa.ID) {
			callableIDs = append(callableIDs, aid)
		}
	}
	var (
		skillMap map[string]domain.Skill
		mcpMap   map[string]domain.MCPServer
		agentMap map[string]domain.SmartAgent
		mc       *domain.ModelConfig
		team     *domain.AgentTeam
		wg       sync.WaitGroup
	)
	if len(sa.SkillIDs) > 0 {
		wg.Go(func() { skillMap = s.fetchSkillsByIDs(ctx, sa.SkillIDs) })
	}
	if len(mcpIDs) > 0 {
		wg.Go(func() { mcpMap = s.fetchMCPServersByIDs(ctx, mcpIDs) })
	}
	if len(callableIDs) > 0 {
		wg.Go(func() { agentMap = s.fetchSmartAgentsByIDs(ctx, callableIDs) })
	}
	if sa.ModelConfigID != "" {
		wg.Go(func() { mc, _ = s.meta.GetModelConfig(ctx, sa.ModelConfigID) })
	}
	if tid != "" {
		wg.Go(func() { team = s.findTeam(ctx, tid) })
	}
	wg.Wait()
	toolMode, enabledTools := resolveToolPreset(sa.ToolPreset, sa.EnabledTools)
	approvalTools := sa.ApprovalTools
	if len(approvalTools) == 0 {
		approvalTools = s.loadAgentApprovalTools(ctx, sa.ID)
	}
	out := protocol.BridgeRuntimeProfile{ProfileID: sa.ID, AgentName: sa.Name, ConfigVersion: sa.ConfigVersion, PromptMode: sa.PromptMode, SystemPrompt: sa.SystemPrompt, ToolMode: toolMode, EnabledTools: enabledTools, ApprovalTools: approvalTools}
	for _, sid := range sa.SkillIDs {
		if sk, ok := skillMap[strings.TrimSpace(sid)]; ok && s.canBindTenantResource(sa.Atespace, sk.TenantID, sk.IsShared) {
			out.Skills = append(out.Skills, protocol.BridgeRuntimeSkill{Name: sk.Slug, Content: sk.Content, BundleURL: s.SkillBundleDownloadURL(sk.BundleURL)})
		}
	}
	for _, bind := range sa.MCPBindings {
		if m, ok := mcpMap[strings.TrimSpace(bind.MCPID)]; ok && m.Enabled && s.canBindTenantResource(sa.Atespace, m.TenantID, m.IsShared) {
			out.MCPServers = append(out.MCPServers, s.buildSandboxMCPServer(ctx, m, intersectAllowlists(m.DefaultAllowedTools, bind.AllowedTools)))
		}
	}
	seenAID, seenTask := map[string]bool{strings.ToLower(sa.ID): true}, map[string]bool{}
	for _, c := range sa.CallableAgents {
		if aid := strings.TrimSpace(c.AgentID); aid != "" && !seenAID[strings.ToLower(aid)] {
			if target, ok := agentMap[aid]; ok && (sa.Atespace == "" || target.Atespace == "" || strings.EqualFold(sa.Atespace, target.Atespace)) {
				seenAID[strings.ToLower(aid)], out.CallableAgents = true, append(out.CallableAgents, protocol.BridgeRuntimeCallableAgent{AgentID: target.ID, AgentName: target.Name, Description: defaultStr(c.Description, target.Description)})
			}
		} else if tn := strings.TrimSpace(c.TaskName); tn != "" && !seenTask[strings.ToLower(tn)] {
			seenTask[strings.ToLower(tn)], out.CallableAgents = true, append(out.CallableAgents, protocol.BridgeRuntimeCallableAgent{TaskName: tn, Description: c.Description})
		}
	}
	if team != nil && (sa.Atespace == "" || team.Atespace == "" || strings.EqualFold(sa.Atespace, team.Atespace)) {
		out.TeamID = team.ID
		if isSmartTeam(team) {
			var missingMembers []string
			for _, mid := range team.MemberAgentIDs {
				if mid = strings.TrimSpace(mid); mid != "" && !strings.EqualFold(mid, sa.ID) {
					if _, ok := agentMap[mid]; !ok {
						missingMembers = append(missingMembers, mid)
					}
				}
			}
			if len(missingMembers) > 0 {
				if agentMap == nil {
					agentMap = map[string]domain.SmartAgent{}
				}
				maps.Copy(agentMap, s.fetchSmartAgentsByIDs(ctx, missingMembers))
			}
			var memberLines []string
			for _, mid := range team.MemberAgentIDs {
				if mid = strings.TrimSpace(mid); mid != "" && !strings.EqualFold(mid, sa.ID) {
					if memberSA, ok := agentMap[mid]; ok && (sa.Atespace == "" || memberSA.Atespace == "" || strings.EqualFold(sa.Atespace, memberSA.Atespace)) {
						if !seenAID[strings.ToLower(memberSA.ID)] {
							seenAID[strings.ToLower(memberSA.ID)], out.CallableAgents = true, append(out.CallableAgents, protocol.BridgeRuntimeCallableAgent{AgentID: memberSA.ID, AgentName: memberSA.Name, Description: strings.TrimSpace(memberSA.Description)})
						}
						desc := strings.TrimSpace(memberSA.Description)
						memberLines = append(memberLines, fmt.Sprintf("- %s (`target_agent_id=%q`)", memberSA.Name, memberSA.ID)+pick(desc != "", ": "+desc, ""))
					}
				}
			}
			if strings.EqualFold(sa.ID, team.LeaderAgentID) {
				prompt := fmt.Sprintf("你当前作为智能体协作组「%s」(team_id=%s) 的统筹智能体（Leader）执行任务。\n", team.Name, team.ID) +
					pick(len(memberLines) > 0, "本协作组的成员智能体如下：\n"+strings.Join(memberLines, "\n")+"\n", "") +
					"请根据用户目标自主拆解并协作：简单问题可直接完成；需要成员专长或并行处理时，调用 `hub_call_agent(target_agent_id=..., prompt=...)` 委派成员智能体（可设置 `async=true` 并行派发后用 `hub_check_run` 汇总），必要时用 `hub_board_post` / `hub_board_read` 在团队共享消息板同步进展，最后汇总输出清晰完整的结论。"
				out.SystemPrompt = pick(strings.TrimSpace(out.SystemPrompt) != "", strings.TrimSpace(out.SystemPrompt)+"\n\n"+prompt, prompt)
			}
		}
	}
	if mc != nil && s.canBindTenantResource(sa.Atespace, mc.TenantID, mc.IsShared) {
		ws := mc.WebSearch && ptrOr(sa.WebSearch, mc.WebSearch)
		out.Model, out.WebSearch = mc.ModelID, &ws
	} else if sa.WebSearch != nil {
		ws := *sa.WebSearch
		out.WebSearch = &ws
	}
	return out, nil
}
