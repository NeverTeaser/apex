package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	toolApprovalStore interface {
		CreateToolApproval(ctx context.Context, a domain.ToolApproval) error
		GetToolApproval(ctx context.Context, id string) (*domain.ToolApproval, error)
		ListToolApprovals(ctx context.Context, atespace, status, runID string, limit int) ([]domain.ToolApproval, error)
		DecideToolApproval(ctx context.Context, id, status, decisionBy, reason string) (bool, error)
	}
	approvalRunCanceler interface {
		CancelPendingApprovalsForRun(ctx context.Context, runID, reason string) (int64, error)
	}
	smartAgentVersionStore interface {
		SaveSmartAgentVersion(ctx context.Context, v domain.SmartAgentVersion) error
		ListSmartAgentVersions(ctx context.Context, agentID string, limit int) ([]domain.SmartAgentVersion, error)
		GetSmartAgentVersion(ctx context.Context, agentID string, version int64) (*domain.SmartAgentVersion, error)
	}
	approvalPolicyStore interface {
		GetAgentApprovalTools(ctx context.Context, agentID string) ([]string, error)
		UpsertAgentApprovalTools(ctx context.Context, agentID string, tools []string) error
	}
)

func normalizeToolPermissions(raw map[string]string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		pat := strings.TrimSpace(k)
		if pat == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "allow":
			out[pat] = "allow"
		case "ask", "approve", "approval":
			out[pat] = "ask"
		case "deny", "reject", "block":
			out[pat] = "deny"
		default:
			return nil, errInvalid("tool_permissions[%q] 的策略值 %q 不合法，仅支持 allow / ask / deny", pat, v)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func (s *HubService) recordApprovalRequest(ctx context.Context, ev protocol.BridgeEvent) {
	as, ok := s.meta.(toolApprovalStore)
	if !ok || strings.TrimSpace(ev.ApprovalID) == "" {
		return
	}
	smartAgentID := ""
	var run *domain.AgentRun
	if s.meta != nil && ev.ReqID != "" {
		if r, err := s.meta.GetRun(ctx, ev.ReqID); err == nil && r != nil {
			run = r
			smartAgentID = r.SmartAgentID
		}
	}
	now := nonZeroTime(ev.Timestamp, time.Now().UTC())
	ap := domain.ToolApproval{
		ID:           strings.TrimSpace(ev.ApprovalID),
		RunID:        ev.ReqID,
		Atespace:     s.normalizeAtespace(ev.Atespace),
		TaskName:     ev.Task,
		SmartAgentID: smartAgentID,
		ToolName:     ev.Tool,
		ToolInput:    ev.ToolInput,
		Status:       "pending",
		ExpiresAt:    now.Add(10 * time.Minute),
		CreatedAt:    now,
	}
	s.warnErr("persist tool approval request failed", as.CreateToolApproval(ctx, ap), "approval_id", ap.ID, "run_id", ap.RunID)
	s.DispatchApprovalCallback(ap, run)
}

func (s *HubService) cancelPendingApprovalsForRun(ctx context.Context, runID, reason string) {
	if strings.TrimSpace(runID) == "" {
		return
	}
	ac, ok := s.meta.(approvalRunCanceler)
	if !ok {
		return
	}
	if _, err := ac.CancelPendingApprovalsForRun(ctx, runID, strings.TrimSpace(reason)); err != nil {
		s.warnErr("cancel pending tool approvals for run failed", err, "run_id", runID)
	}
}

func (s *HubService) ListToolApprovals(ctx context.Context, atespace, status, runID string, limit int) ([]domain.ToolApproval, error) {
	if err := s.requireMeta("PostgreSQL 未启用，无法查询工具审批记录"); err != nil {
		return nil, err
	}
	as, ok := s.meta.(toolApprovalStore)
	if !ok {
		return nil, errUnavail("当前存储不支持工具审批")
	}
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) ([]domain.ToolApproval, error) {
		items, err := wrapUp(as.ListToolApprovals(ctx, ns, strings.TrimSpace(status), strings.TrimSpace(runID), limit))
		if err != nil {
			return nil, err
		}
		if p, hasP := domain.AuthPrincipalFrom(ctx); hasP && !domain.PrincipalAllowsAllAgents(p) {
			items = slices.DeleteFunc(items, func(a domain.ToolApproval) bool {
				return !domain.PrincipalAllowsAgent(p, a.TaskName) && (a.SmartAgentID == "" || !domain.PrincipalAllowsAgent(p, a.SmartAgentID))
			})
		}
		return nonNil(items), nil
	})
}

func (s *HubService) DecideToolApproval(ctx context.Context, approvalID string, req domain.ApprovalDecisionRequest) (domain.ToolApproval, error) {
	if err := s.requireMeta("PostgreSQL 未启用，无法处理工具审批"); err != nil {
		return domain.ToolApproval{}, err
	}
	as, ok := s.meta.(toolApprovalStore)
	if !ok {
		return domain.ToolApproval{}, errUnavail("当前存储不支持工具审批")
	}
	ap, err := mustGet(ctx, approvalID, as.GetToolApproval, "审批请求不存在")
	if err != nil {
		return domain.ToolApproval{}, err
	}
	if err := s.requireTaskManage(ctx, ap.Atespace, ap.TaskName); err != nil {
		return domain.ToolApproval{}, err
	}
	nextStatus := pick(req.Approved, "approved", "rejected")
	_, actorName := domain.OwnerFromContext(ctx)
	actorName = defaultStr(actorName, "reviewer")
	reason := strings.TrimSpace(req.Reason)

	updated, err := wrapUp(as.DecideToolApproval(ctx, ap.ID, nextStatus, actorName, reason))
	if err != nil {
		return domain.ToolApproval{}, err
	}
	if !updated {
		return domain.ToolApproval{}, errWrap(domain.ErrConflict, "审批请求 %q 已被处理（当前状态：%s）", ap.ID, ap.Status)
	}

	approved := req.Approved
	if s.harnessApprovals == nil || !s.harnessApprovals.Resolve(ap.ID, runtime.ApprovalDecision{Approved: approved, Reason: reason}) {
		if derr := s.hub.DispatchAsync(ap.Atespace, ap.TaskName, protocol.DownlinkMessage{
			Type:       protocol.DownlinkApprovalResp,
			ReqID:      ap.RunID,
			ApprovalID: ap.ID,
			Approved:   &approved,
			Reason:     reason,
		}); derr != nil {
			s.warnErr("dispatch approval_resp downlink failed", derr, "approval_id", ap.ID, "task", ap.TaskName)
		}
	}
	s.RecordAudit(ctx, ap.Atespace, "tool_approval."+nextStatus, "tool_approval", ap.ID, "ok", map[string]any{"run_id": ap.RunID, "tool": ap.ToolName, "reason": reason})

	if fresh, gerr := as.GetToolApproval(ctx, ap.ID); gerr == nil && fresh != nil {
		return *fresh, nil
	}
	now := time.Now().UTC()
	ap.Status, ap.DecisionBy, ap.DecisionReason, ap.DecidedAt = nextStatus, actorName, reason, &now
	return *ap, nil
}

func (s *HubService) loadAgentApprovalTools(ctx context.Context, agentID string) []string {
	if ps, ok := s.meta.(approvalPolicyStore); ok && agentID != "" {
		if tools, err := ps.GetAgentApprovalTools(ctx, agentID); err == nil {
			return tools
		}
	}
	return nil
}

func (s *HubService) saveAgentApprovalTools(ctx context.Context, agentID string, tools []string) {
	if ps, ok := s.meta.(approvalPolicyStore); ok && agentID != "" {
		s.warnErr("save agent approval policy failed", ps.UpsertAgentApprovalTools(ctx, agentID, dedupeTrimStrings(tools)), "agent_id", agentID)
	}
}

func (s *HubService) recordSmartAgentVersion(ctx context.Context, saved domain.SmartAgent, changeNote string) {
	vs, ok := s.meta.(smartAgentVersionStore)
	if !ok {
		return
	}
	_, actor := domain.OwnerFromContext(ctx)
	v := domain.SmartAgentVersion{
		AgentID:    saved.ID,
		Version:    saved.ConfigVersion,
		Snapshot:   saved,
		EditedBy:   defaultStr(actor, saved.OwnerUsername),
		ChangeNote: strings.TrimSpace(changeNote),
		CreatedAt:  time.Now().UTC(),
	}
	s.warnErr("persist smart agent version failed", vs.SaveSmartAgentVersion(ctx, v), "agent_id", saved.ID, "version", saved.ConfigVersion)
}

func (s *HubService) ListSmartAgentVersions(ctx context.Context, agentID string, limit int) ([]domain.SmartAgentVersion, error) {
	if _, err := s.GetSmartAgent(ctx, agentID); err != nil {
		return nil, err
	}
	vs, ok := s.meta.(smartAgentVersionStore)
	if !ok {
		return []domain.SmartAgentVersion{}, nil
	}
	items, err := wrapUp(vs.ListSmartAgentVersions(ctx, strings.TrimSpace(agentID), limit))
	return nonNil(items), err
}

func (s *HubService) RollbackSmartAgent(ctx context.Context, agentID string, version int64, note string) (domain.SmartAgent, error) {
	if err := firstErr(s.requireMeta(""), invalidIf(version <= 0, "version 必须为正整数")); err != nil {
		return domain.SmartAgent{}, err
	}
	vs, ok := s.meta.(smartAgentVersionStore)
	if !ok {
		return domain.SmartAgent{}, errUnavail("当前存储不支持智能体版本回滚")
	}
	existing, err := mustGet(ctx, agentID, s.meta.GetSmartAgent, "智能体不存在")
	if err != nil {
		return domain.SmartAgent{}, err
	}
	if !s.canEditSmartAgent(ctx, *existing) {
		return domain.SmartAgent{}, errForbid("无权回滚智能体 %q", agentID)
	}
	ver, err := vs.GetSmartAgentVersion(ctx, existing.ID, version)
	if err != nil {
		return domain.SmartAgent{}, errUp(err)
	}
	if ver == nil {
		return domain.SmartAgent{}, errNotFound("智能体 %q 不存在版本 v%d", existing.ID, version)
	}
	snap := ver.Snapshot
	snap.ID = existing.ID
	snap.Atespace = existing.Atespace
	snap.OwnerID = existing.OwnerID
	snap.OwnerUsername = existing.OwnerUsername

	saved, err := wrapUp(s.meta.UpsertSmartAgent(ctx, snap))
	if err != nil {
		return domain.SmartAgent{}, err
	}
	saved.ApprovalTools = dedupeTrimStrings(snap.ApprovalTools)
	s.saveAgentApprovalTools(ctx, saved.ID, saved.ApprovalTools)
	changeNote := defaultStr(note, fmt.Sprintf("rollback to v%d", version))
	s.recordSmartAgentVersion(ctx, saved, changeNote)
	s.RecordAudit(ctx, saved.Atespace, "agent.rollback", "smart_agent", saved.ID, "ok", map[string]any{"from_version": existing.ConfigVersion, "target_version": version, "new_version": saved.ConfigVersion})
	role, _ := s.ResolveTenantRole(ctx, saved.Atespace)
	s.enrichSmartAgent(ctx, &saved, s.singleModelMap(ctx, saved.ModelConfigID), nil, role)
	return saved, nil
}
