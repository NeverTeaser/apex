package service

import (
	"context"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

var (
	scopeRanks = map[string]int{
		"*":             3,
		"manage":        2,
		"sandbox:admin": 2,
		"invoke":        1,
		"sandbox:exec":  1,
		"files:write":   1,
		"files:read":    1,
	}
	rankRoles = [4]string{"", "caller", "developer", "admin"}
)

func capRoleByKeyScopes(baseRole string, scopes []string) string {
	maxRank := 0
	for _, sc := range scopes {
		maxRank = max(maxRank, scopeRanks[strings.ToLower(strings.TrimSpace(sc))])
	}
	return rankRoles[min(tenantRoleRank(baseRole), maxRank)]
}
func (s *HubService) ResolveTenantRole(ctx context.Context, atespace string) (string, error) {
	p, ok := domain.AuthPrincipalFrom(ctx)
	if s.meta == nil || !ok {
		return "admin", nil
	}
	ns, baseRole := s.normalizeAtespace(atespace), "admin"
	if p.AuthType == "api_key" && p.TenantID != "" && !strings.EqualFold(p.TenantID, ns) {
		return "", errForbid("当前 API Key 仅限租户空间 %q 使用，无权访问 %q", p.TenantID, ns)
	}
	if p.AuthType == "trigger" && (p.TenantID == "" || !strings.EqualFold(p.TenantID, ns)) {
		return "", errForbid("当前触发器仅限租户空间 %q 使用，无权访问 %q", p.TenantID, ns)
	}
	if p.User.Role != "admin" {
		if t, err := s.meta.GetTenant(ctx, ns); err != nil {
			return "", errUp(err)
		} else if t == nil {
			return "", errForbid("租户空间 %q 不存在或无权访问", ns)
		} else if mem, err := s.meta.GetTenantMember(ctx, t.ID, p.User.ID); err != nil {
			return "", errUp(err)
		} else if mem == nil || mem.Role == "" {
			return "", errForbid("您不是租户空间 %q 的成员，无权访问", ns)
		} else {
			baseRole = mem.Role
		}
	}
	if p.AuthType == "api_key" {
		eff := capRoleByKeyScopes(baseRole, p.Scopes)
		return eff, forbidIf(eff == "", "当前 API Key 缺少有效权限范围")
	}
	return baseRole, nil
}
func (s *HubService) RequireTenantAccess(ctx context.Context, atespace, minRole string) error {
	role, err := s.ResolveTenantRole(ctx, atespace)
	return firstErr(err, forbidIf(tenantRoleRank(role) < tenantRoleRank(minRole), "需要租户 %s 权限（当前角色：%s）", minRole, role))
}
func (s *HubService) requireTaskPerm(ctx context.Context, ns, task, role, verb string) error {
	p, ok := domain.AuthPrincipalFrom(ctx)
	return firstErr(s.RequireTenantAccess(ctx, ns, role), forbidIf(task != "" && ok && !domain.PrincipalAllowsAgent(p, task), "当前 API Key 未授权%s Agent %q", verb, task))
}
func (s *HubService) requireTaskAccess(ctx context.Context, ns, task string) error {
	return s.requireTaskPerm(ctx, ns, task, "caller", "访问")
}
func (s *HubService) requireTaskManage(ctx context.Context, ns, task string) error {
	return s.requireTaskPerm(ctx, ns, task, "developer", "操作")
}
func (s *HubService) CheckTaskAccess(ctx context.Context, ns, task string) error {
	return s.requireTaskAccess(ctx, ns, task)
}
func (s *HubService) CheckTeamAccess(ctx context.Context, teamID string) error {
	_, err := s.requireTeamAccess(ctx, teamID)
	return err
}
func (s *HubService) findUserWorkspaceRecord(ctx context.Context, atespace, name string) (*domain.UserWorkspaceRecord, error) {
	if s.meta == nil {
		return nil, nil
	}
	records, err := wrapUp(s.meta.ListUserWorkspaces(ctx, s.normalizeAtespace(atespace)))
	if i := slices.IndexFunc(records, func(r domain.UserWorkspaceRecord) bool { return r.Name == name }); err == nil && i >= 0 {
		return &records[i], nil
	}
	return nil, err
}
func (s *HubService) requireTeamAccess(ctx context.Context, teamID string) (*domain.AgentTeam, error) {
	team := s.findTeam(ctx, strings.TrimSpace(teamID))
	if team == nil {
		return nil, errNotFound("团队 %q 不存在", teamID)
	}
	if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(defaultStr(team.Atespace, s.cfg.DefaultAtespace), activeNS) {
		return nil, errForbid("团队 %q 不属于当前租户空间", teamID)
	}
	p, ok := domain.AuthPrincipalFrom(ctx)
	return team, firstErr(s.RequireTenantAccess(ctx, team.Atespace, "caller"), forbidIf(ok && !domain.PrincipalAllowsAllAgents(p) && !domain.PrincipalAllowsAgent(p, team.LeaderTask) && !domain.PrincipalAllowsAgent(p, team.ID), "当前 API Key 未授权访问协作团队 %q", teamID))
}
