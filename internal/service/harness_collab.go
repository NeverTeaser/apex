package service

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/collab"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func parseHarnessMCPJSON(raw string) []protocol.BridgeRuntimeMCPServer {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(trimmed), &root); err != nil {
		return nil
	}
	entries := root
	if nested, ok := root["mcpServers"].(map[string]any); ok && len(nested) > 0 {
		entries = nested
	}
	var out []protocol.BridgeRuntimeMCPServer
	for slug, val := range entries {
		m, ok := val.(map[string]any)
		if !ok {
			continue
		}
		ep := strings.TrimSpace(firstNonEmpty(strVal(m["url"]), strVal(m["endpoint"])))
		tr := strings.ToLower(strings.TrimSpace(firstNonEmpty(strVal(m["transport"]), strVal(m["type"]))))
		if tr == "" && ep != "" {
			tr = "http"
		}
		if (tr != "http" && tr != "sse") || ep == "" {
			continue
		}
		var hdrs map[string]string
		if rawHdrs, ok := m["headers"].(map[string]any); ok && len(rawHdrs) > 0 {
			hdrs = make(map[string]string, len(rawHdrs))
			for hk, hv := range rawHdrs {
				if hs := strings.TrimSpace(strVal(hv)); hk != "" && hs != "" {
					hdrs[hk] = hs
				}
			}
		}
		var allowed []string
		if rawAllowed, ok := m["allowed_tools"].([]any); ok {
			for _, item := range rawAllowed {
				if s := strings.TrimSpace(strVal(item)); s != "" {
					allowed = append(allowed, s)
				}
			}
		}
		out = append(out, protocol.BridgeRuntimeMCPServer{
			Slug:         strings.TrimSpace(slug),
			Transport:    tr,
			Endpoint:     ep,
			Headers:      hdrs,
			AllowedTools: allowed,
		})
	}
	return out
}

func mergeHarnessPermissions(ha domain.HarnessAgent) (approvalTools, deniedTools []string) {
	approvalTools = slices.Clone(ha.ApprovalTools)
	for tool, action := range ha.ToolPermissions {
		t := strings.ToLower(strings.TrimSpace(tool))
		if t == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(action)) {
		case "ask":
			approvalTools = append(approvalTools, t)
		case "deny":
			deniedTools = append(deniedTools, t)
		}
	}
	return dedupeTrimStrings(approvalTools), dedupeTrimStrings(deniedTools)
}

type collabPolicy struct {
	enabled bool
	denyAll bool
	allow   map[string]bool
}

func (p collabPolicy) allows(key string) bool {
	if !p.enabled || p.denyAll {
		return false
	}
	return p.allow == nil || p.allow[strings.ToLower(strings.TrimSpace(key))]
}

func parseCollabAllowSlice(items []string, callerTask string) (map[string]bool, bool) {
	if len(items) == 0 {
		return nil, false
	}
	allow := map[string]bool{}
	hadNonEmpty := false
	for _, raw := range items {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		if item == "*" {
			return nil, false
		}
		hadNonEmpty = true
		if callerTask != "" && strings.EqualFold(item, callerTask) {
			continue
		}
		allow[strings.ToLower(item)] = true
	}
	if !hadNonEmpty {
		return nil, false
	}
	if len(allow) == 0 {
		return nil, true
	}
	return allow, false
}

func combineCollabPolicy(baseEnabled bool, callerTask string, agentAllow map[string]bool, sessEnabled *bool, sessAllowed []string) collabPolicy {
	if !baseEnabled {
		return collabPolicy{enabled: false, denyAll: true}
	}
	if sessEnabled != nil && !*sessEnabled {
		return collabPolicy{enabled: false, denyAll: true}
	}
	sessAllow, sessDenyAll := parseCollabAllowSlice(sessAllowed, callerTask)
	if sessDenyAll {
		return collabPolicy{enabled: true, denyAll: true}
	}
	if agentAllow == nil {
		return collabPolicy{enabled: true, allow: sessAllow}
	}
	if sessAllow == nil {
		return collabPolicy{enabled: true, allow: agentAllow}
	}
	inter := make(map[string]bool, min(len(agentAllow), len(sessAllow)))
	for k := range sessAllow {
		if agentAllow[k] {
			inter[k] = true
		}
	}
	if len(inter) == 0 {
		return collabPolicy{enabled: true, denyAll: true}
	}
	return collabPolicy{enabled: true, allow: inter}
}

func checkCollabBranchAllowed(pol collabPolicy, spawnFromTemplate bool, taskName, targetTemplate, callerTask string) error {
	if !pol.enabled || pol.denyAll {
		return errForbid("当前会话未启用多 Agent 协作或无可用协作目标")
	}
	return firstErr(
		forbidIf(!spawnFromTemplate && taskName != "" && !pol.allows(taskName), "实例 %q 不在 %q 允许协作的 Agent 列表中", taskName, callerTask),
		forbidIf(spawnFromTemplate && !pol.allows(targetTemplate), "运行时 %q 不在 %q 允许协作的 Agent 列表中", targetTemplate, callerTask),
	)
}

func (s *HubService) callerCollabBase(ctx context.Context, atespace, callerTask string) (known, enabled bool, allow map[string]bool) {
	if callerTask = strings.TrimSpace(callerTask); callerTask == "" {
		return false, true, nil
	}
	if s.harness != nil {
		if ha, err := s.getHarnessAgent(ctx, atespace, callerTask); err == nil && ha != nil {
			a, _ := parseCollabAllowSlice(ha.CollabTargets, callerTask)
			return true, ha.CollabEnabled, a
		}
	}
	if s.ax == nil {
		return false, true, nil
	}
	taskObj, err := s.ax.GetTask(ctx, atespace, callerTask)
	if err != nil || taskObj == nil {
		return false, true, nil
	}
	ev := strings.ToLower(strings.TrimSpace(taskEnvValue(taskObj, "AX_ENABLE_COLLAB")))
	en := ev == "1" || ev == "true" || mapStr(taskObj, "metadata", "labels", "collab") == "enabled"
	allow = map[string]bool{}
	for part := range strings.SplitSeq(firstNonEmpty(taskEnvValue(taskObj, "AX_COLLAB_ALLOWED_AGENTS"), taskEnvValue(taskObj, "AX_ALLOWED_COLLAB_AGENTS")), ",") {
		if item := strings.TrimSpace(part); item == "*" {
			return true, en, nil
		} else if item != "" {
			allow[strings.ToLower(item)] = true
		}
	}
	return true, en, pick(len(allow) > 0, allow, nil)
}

func (s *HubService) resolveAuthoritativeSessionID(ctx context.Context, ns, callerTask, callerSessionID, parentRunID string) string {
	if pid := strings.TrimSpace(parentRunID); pid != "" && s.meta != nil {
		if run, err := s.meta.GetRun(ctx, pid); err == nil && run != nil {
			if (ns == "" || strings.EqualFold(run.Atespace, ns)) && (callerTask == "" || strings.EqualFold(run.TaskName, callerTask)) {
				if rsid := strings.TrimSpace(run.SessionID); rsid != "" {
					return rsid
				}
			}
		}
	}
	return strings.TrimSpace(callerSessionID)
}

func (s *HubService) resolveSessionCollabPolicy(ctx context.Context, ns, teamID, callerTask, callerSessionID, parentRunID string) collabPolicy {
	known, agentEnabled, agentAllow := s.callerCollabBase(ctx, ns, callerTask)
	baseEnabled := !known || agentEnabled || strings.TrimSpace(teamID) != ""
	var sessEnabled *bool
	var sessAllowed []string
	if sid := s.resolveAuthoritativeSessionID(ctx, ns, callerTask, callerSessionID, parentRunID); sid != "" && strings.TrimSpace(callerTask) != "" {
		if scStore, ok := s.meta.(sessionConfigStore); ok {
			if sc, err := scStore.GetSessionConfig(ctx, ns, callerTask, sid); err == nil && sc != nil {
				sessEnabled = sc.CollabEnabled
				sessAllowed = sc.CollabAllowedAgents
			}
		}
	}
	return combineCollabPolicy(baseEnabled, callerTask, agentAllow, sessEnabled, sessAllowed)
}

func (s *HubService) ListCollabAgents(ctx context.Context, atespace, teamID, callerTask, callerAgentID string) []domain.CollabAgentCard {
	return s.ListCollabAgentsForSession(ctx, atespace, teamID, callerTask, callerAgentID, "", "")
}

func allowSetContains(allow map[string]bool, key string) bool {
	return allow == nil || allow[strings.ToLower(strings.TrimSpace(key))]
}

func (s *HubService) listHarnessCollabCards(ctx context.Context, ns, callerTask string, callerAllow map[string]bool) []domain.CollabAgentCard {
	hs, ok := s.harnessStore()
	if !ok || s.harness == nil {
		return nil
	}
	agents, err := hs.ListHarnessAgents(ctx, ns)
	if err != nil {
		return nil
	}
	var cards []domain.CollabAgentCard
	for _, a := range agents {
		if a.Name == "" || a.Name == callerTask || !allowSetContains(callerAllow, a.Name) {
			continue
		}
		cards = append(cards, domain.CollabAgentCard{
			Kind:        "online_task",
			ID:          a.Name,
			Name:        a.Name,
			Description: defaultStr(a.Description, "Ready harness agent (builtin-react)"),
			Runner:      "builtin-react",
		})
	}
	return cards
}

func (s *HubService) buildHarnessCollab(ha domain.HarnessAgent, dl protocol.DownlinkMessage) ([]map[string]any, string, func(context.Context, string, string) (string, int)) {
	return s.buildHarnessCollabWithSession(ha, dl, dl.SessionCollabEnabled, dl.SessionCollabAllowedAgents)
}

func (s *HubService) buildHarnessCollabWithSession(ha domain.HarnessAgent, dl protocol.DownlinkMessage, sessCollabEnabled *bool, sessCollabAllowed []string) ([]map[string]any, string, func(context.Context, string, string) (string, int)) {
	if strings.TrimSpace(dl.SwarmID) != "" {
		return s.buildHarnessSwarmTools(ha, dl)
	}
	teamID := strings.TrimSpace(dl.TeamID)
	agentAllow, _ := parseCollabAllowSlice(ha.CollabTargets, ha.Name)
	pol := combineCollabPolicy(ha.CollabEnabled || teamID != "", ha.Name, agentAllow, sessCollabEnabled, sessCollabAllowed)
	if !pol.enabled || pol.denyAll {
		return nil, "", nil
	}
	ns := ha.Atespace
	sid := defaultStr(dl.SessionID, "default")
	boardTeam := defaultStr(teamID, standaloneBoardID(ns))
	execFn := func(ctx context.Context, name, rawArgs string) (string, int) {
		switch name {
		case "hub_list_agents":
			cards := s.ListCollabAgentsForSession(ctx, ns, teamID, ha.Name, "", sid, dl.ReqID)
			b, _ := json.MarshalIndent(map[string]any{"agents": cards}, "", "  ")
			return string(b), 0
		case "hub_call_agent":
			var a collab.CallArgs
			if err := json.Unmarshal([]byte(rawArgs), &a); err != nil {
				return fmt.Sprintf("invalid hub_call_agent args: %v", err), 1
			}
			res, err := s.CallSubAgent(ctx, domain.CollabCallRequest{
				Atespace:           ns,
				TeamID:             teamID,
				CallerTask:         ha.Name,
				CallerSessionID:    sid,
				ParentRunID:        dl.ReqID,
				TraceID:            dl.TraceID,
				CallDepth:          dl.CallDepth,
				TargetAgentID:      a.TargetAgentID,
				TargetTemplate:     a.TargetTemplate,
				TaskName:           a.TaskName,
				WorkspaceName:      a.WorkspaceName,
				WorkspacePath:      a.WorkspacePath,
				Prompt:             a.Prompt,
				InputArtifacts:     a.InputArtifacts,
				TimeoutSeconds:     a.TimeoutSeconds,
				IdleTimeoutSeconds: a.IdleTimeoutSeconds,
				Async:              a.Async,
			})
			if err != nil {
				return fmt.Sprintf("hub_call_agent failed: %v", err), 1
			}
			b, _ := json.MarshalIndent(res, "", "  ")
			return runtime.TruncateToolText(string(b), 32*1024), 0
		case "hub_check_run":
			var a struct {
				RunID string `json:"run_id"`
			}
			if err := json.Unmarshal([]byte(rawArgs), &a); err != nil || strings.TrimSpace(a.RunID) == "" {
				return "hub_check_run requires run_id", 1
			}
			res, err := s.WaitProbeCollabRun(domain.WithActiveTenant(ctx, ns), a.RunID, 5*time.Second)
			if err != nil {
				return fmt.Sprintf("hub_check_run failed: %v", err), 1
			}
			b, _ := json.MarshalIndent(res, "", "  ")
			return runtime.TruncateToolText(string(b), 32*1024), 0
		case "hub_board_post":
			var a collab.BoardPostArgs
			if err := json.Unmarshal([]byte(rawArgs), &a); err != nil || strings.TrimSpace(a.Content) == "" {
				return "hub_board_post requires content", 1
			}
			boardSID := s.resolveBoardSessionID(ctx, dl.ReqID, "")
			arts := make([]protocol.ArtifactInfo, 0, len(a.Artifacts))
			for _, ak := range a.Artifacts {
				if k := strings.TrimSpace(ak); k != "" {
					arts = append(arts, protocol.ArtifactInfo{Key: k, Filename: path.Base(k)})
				}
			}
			msg, err := s.PostTeamBoard(ctx, boardTeam, domain.TeamBoardMessage{
				SessionID: boardSID,
				Kind:      "note",
				From:      ha.Name,
				To:        defaultStr(a.To, "all"),
				Content:   a.Content,
				Artifacts: arts,
			})
			if err != nil {
				return fmt.Sprintf("hub_board_post failed: %v", err), 1
			}
			b, _ := json.MarshalIndent(msg, "", "  ")
			return string(b), 0
		case "hub_board_read":
			var a struct {
				Limit int `json:"limit"`
			}
			_ = json.Unmarshal([]byte(rawArgs), &a)
			boardSID := s.resolveBoardSessionID(ctx, dl.ReqID, "")
			entries := s.GetTeamBoardForSession(ctx, boardTeam, boardSID, cmp.Or(a.Limit, 20))
			b, _ := json.MarshalIndent(map[string]any{"entries": entries}, "", "  ")
			return runtime.TruncateToolText(string(b), 32*1024), 0
		case "hub_fetch_artifact":
			var a collab.FetchArtifactArgs
			if err := json.Unmarshal([]byte(rawArgs), &a); err != nil || strings.TrimSpace(a.ArtifactKey) == "" {
				return "hub_fetch_artifact requires artifact_key", 1
			}
			key := strings.TrimLeft(strings.TrimSpace(a.ArtifactKey), "/")
			if !strings.HasPrefix(key, ns+"/") && !strings.HasPrefix(key, "tasks/"+ns+"/") {
				return "forbidden: artifact key outside current tenant", 1
			}
			if s.store == nil {
				return "artifact object store unavailable", 1
			}
			raw, _, err := s.store.GetObject(ctx, key)
			if err != nil {
				return fmt.Sprintf("hub_fetch_artifact failed: %v", err), 1
			}
			return runtime.TruncateToolText(string(raw), 32*1024), 0
		default:
			return fmt.Sprintf("unknown collaboration tool %q", name), 1
		}
	}
	return collab.OpenAIToolsSchema(), collab.SystemHint, execFn
}
