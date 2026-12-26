package service

import (
	"context"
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
	var run *domain.AgentRun
	if s.meta != nil && ev.ReqID != "" {
		if r, err := s.meta.GetRun(ctx, ev.ReqID); err == nil && r != nil {
			run = r
		}
	}
	now := nonZeroTime(ev.Timestamp, time.Now().UTC())
	ap := domain.ToolApproval{
		ID:        strings.TrimSpace(ev.ApprovalID),
		RunID:     ev.ReqID,
		Atespace:  s.normalizeAtespace(ev.Atespace),
		TaskName:  ev.Task,
		ToolName:  ev.Tool,
		ToolInput: ev.ToolInput,
		Status:    "pending",
		ExpiresAt: now.Add(10 * time.Minute),
		CreatedAt: now,
	}
	s.warnErr("persist tool approval request failed", as.CreateToolApproval(ctx, ap), "approval_id", ap.ID, "run_id", ap.RunID)
	s.DispatchApprovalCallback(ap, run)
	if ss, ok := s.swarmStore(); ok && ap.RunID != "" {
		if mem, err := ss.FindSwarmMemberByRun(ctx, ap.RunID); err == nil && mem != nil {
			s.notifySwarmWaiters(mem.SwarmID)
		}
	}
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
				return !domain.PrincipalAllowsAgent(p, a.TaskName)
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
	if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(ap.Atespace, activeNS) {
		return domain.ToolApproval{}, errForbid("无权在当前租户空间处理该审批请求")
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
		s.hub.PublishApprovalDecision(ap.ID, ap.RunID, approved, reason)
		if !s.isHarnessAgent(ctx, ap.Atespace, ap.TaskName) {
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
	}
	s.RecordAudit(ctx, ap.Atespace, "tool_approval."+nextStatus, "tool_approval", ap.ID, "ok", map[string]any{"run_id": ap.RunID, "tool": ap.ToolName, "reason": reason})
	if ss, ok := s.swarmStore(); ok && ap.RunID != "" {
		if mem, err := ss.FindSwarmMemberByRun(ctx, ap.RunID); err == nil && mem != nil {
			s.notifySwarmWaiters(mem.SwarmID)
		}
	}

	if fresh, gerr := as.GetToolApproval(ctx, ap.ID); gerr == nil && fresh != nil {
		return *fresh, nil
	}
	now := time.Now().UTC()
	ap.Status, ap.DecisionBy, ap.DecisionReason, ap.DecidedAt = nextStatus, actorName, reason, &now
	return *ap, nil
}
