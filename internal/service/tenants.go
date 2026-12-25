package service

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

var (
	tenantSlugRegexp    = regexp.MustCompile(`^[a-z][a-z0-9-]{1,40}$`)
	reservedTenantSlugs = map[string]bool{"kube-system": true, "kube-public": true, "kube-node-lease": true, "ax-system": true, "ate-system": true, "ate-workers": true, "system": true, "global": true, "admin": true}
	tenantRoleAliases   = map[string]string{"admin": "admin", "owner": "admin", "developer": "developer", "member": "developer", "editor": "developer", "caller": "caller"}
	tenantRoleRanks     = map[string]int{"admin": 3, "developer": 2, "caller": 1}
)

func normalizeTenantRole(role string) (string, error) {
	if r, ok := tenantRoleAliases[strings.ToLower(strings.TrimSpace(role))]; ok {
		return r, nil
	}
	return "", errInvalid("租户角色仅支持 admin（管理员）、developer（开发者）或 caller（调用者）")
}
func tenantRoleRank(role string) int {
	return tenantRoleRanks[strings.ToLower(strings.TrimSpace(role))]
}
func (s *HubService) EnsureDefaultTenant(ctx context.Context) {
	if s.meta == nil {
		return
	} else if t, err := s.meta.GetTenant(ctx, "default"); err != nil || t != nil {
		s.warnErr("check default tenant failed", err)
		return
	}
	now := time.Now().UTC()
	s.warnErr("seed default tenant failed", s.meta.CreateTenant(ctx, domain.Tenant{ID: "default", Slug: "default", Name: "默认空间", Description: "平台默认租户空间（绑定 AX default Atespace）", IsDefault: true, CreatedBy: "system", CreatedAt: now, UpdatedAt: now}))
}
func (s *HubService) ListTenants(ctx context.Context) ([]domain.Tenant, error) {
	if s.meta == nil {
		return []domain.Tenant{{ID: "default", Slug: s.cfg.DefaultAtespace, Name: "默认空间", IsDefault: true, MemberRole: "admin"}}, nil
	}
	p, hasP := domain.AuthPrincipalFrom(ctx)
	if !hasP || (p.User.Role == "admin" && (p.AuthType != "api_key" || p.TenantID == "")) {
		list, err := wrapUp(s.meta.ListTenants(ctx))
		for i := range list {
			list[i].MemberRole = pick(hasP && p.AuthType == "api_key", capRoleByKeyScopes("admin", p.Scopes), "admin")
		}
		return list, err
	} else if p.AuthType == "api_key" && p.TenantID != "" {
		if role, err := s.ResolveTenantRole(ctx, p.TenantID); err == nil {
			if t, err := s.meta.GetTenant(ctx, p.TenantID); err == nil && t != nil {
				t.MemberRole = role
				return []domain.Tenant{*t}, nil
			}
		}
		return []domain.Tenant{}, nil
	}
	list, err := wrapUp(s.meta.ListUserTenants(ctx, p.User.ID))
	if err == nil && p.AuthType == "api_key" {
		for i := range list {
			list[i].MemberRole = capRoleByKeyScopes(list[i].MemberRole, p.Scopes)
		}
	}
	return list, err
}
func (s *HubService) CreateTenant(ctx context.Context, req domain.CreateTenantRequest) (domain.Tenant, error) {
	slug := strings.ToLower(strings.TrimSpace(req.Slug))
	if err := firstErr(s.requireAdminMeta(ctx, "仅平台管理员可创建租户空间"), invalidIf(!tenantSlugRegexp.MatchString(slug) || strings.HasSuffix(slug, "-"), "租户标识仅允许小写字母、数字和连字符（字母开头，2-41位）"), invalidIf(reservedTenantSlugs[slug], "租户标识 %q 为系统保留名称", slug)); err != nil {
		return domain.Tenant{}, err
	} else if existing, _ := s.meta.GetTenant(ctx, slug); existing != nil {
		return domain.Tenant{}, errInvalid("租户空间 %q 已存在", slug)
	}
	actorID, actorName := domain.OwnerFromContext(ctx)
	now := time.Now().UTC()
	t := domain.Tenant{ID: slug, Slug: slug, Name: defaultStr(req.Name, slug), Description: strings.TrimSpace(req.Description), CreatedBy: actorName, MemberRole: "admin", MemberCount: 0, CreatedAt: now, UpdatedAt: now}
	if err := s.meta.CreateTenant(ctx, t); err != nil {
		return domain.Tenant{}, errUp(err)
	}
	_ = actorID
	s.ensureTenantCredentialPolicy(ctx, t.Slug)
	s.ensureTenantDefaultGateway(ctx, t.Slug)
	s.RecordAudit(ctx, t.Slug, "tenant.create", "tenant", t.ID, "ok", map[string]any{"name": t.Name})
	return t, nil
}
func (s *HubService) ensureTenantDefaultGateway(ctx context.Context, atespace string) {
	s.ensureTenantCredentialPolicy(ctx, atespace)
	gwName := defaultStr(s.DefaultGatewayName(), "platform-ai-gw")
	if s.ax == nil || strings.TrimSpace(atespace) == "" {
		return
	} else if gw, _ := s.findGateway(ctx, atespace, gwName); gw != nil {
		s.ensureGatewayDefaultMirrorRules(ctx, atespace, gwName, gw)
		return
	}
	aiHost, secretName, headerName, headerPrefix := normalizeHostname(s.cfg.DefaultAIBaseURL), s.cfg.DefaultSecret, "Authorization", "Bearer "
	if s.meta != nil {
		if models, err := s.meta.ListModelConfigs(ctx); err == nil {
			for _, m := range models {
				if m.IsShared && m.IsDefault && m.BaseURL != "" {
					aiHost, secretName = defaultStr(normalizeHostname(m.BaseURL), aiHost), defaultStr(m.SecretName, secretName)
					headerName, headerPrefix = pick(m.HeaderName != "", m.HeaderName, headerName), pick(m.HeaderName != "", m.HeaderPrefix, headerPrefix)
					break
				}
			}
		}
	}
	allow := true
	_, err := s.UpsertGateway(context.Background(), domain.CreateGatewayRequest{Name: gwName, Atespace: atespace, AIHostname: defaultStr(aiHost, "api.openai.com"), SecretName: defaultStr(secretName, "ax-ai-gateway-key"), HeaderName: headerName, HeaderPrefix: headerPrefix, AllowDevNet: &allow, AllowPlatform: &allow})
	s.warnErr("bootstrap default gateway for new tenant failed", err, "atespace", atespace, "gateway", gwName)
}
func (s *HubService) lookupTenantWithAccess(ctx context.Context, idOrSlug, minRole string) (*domain.Tenant, error) {
	if err := s.requireMeta(""); err != nil {
		return nil, err
	} else if t, err := mustGet(ctx, idOrSlug, s.meta.GetTenant, "租户空间不存在"); err != nil {
		return nil, err
	} else if minRole != "" {
		return t, s.RequireTenantAccess(ctx, t.Slug, minRole)
	} else {
		return t, nil
	}
}
func (s *HubService) UpdateTenant(ctx context.Context, idOrSlug string, req domain.UpdateTenantRequest) (domain.Tenant, error) {
	t, err := s.lookupTenantWithAccess(ctx, idOrSlug, "admin")
	if err != nil {
		return domain.Tenant{}, err
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		t.Name = strings.TrimSpace(*req.Name)
	}
	if req.Description != nil {
		t.Description = strings.TrimSpace(*req.Description)
	}
	t.MemberRole = "admin"
	if err := s.meta.UpdateTenant(ctx, *t); err != nil {
		return domain.Tenant{}, errUp(err)
	}
	s.RecordAudit(ctx, t.Slug, "tenant.update", "tenant", t.ID, "ok", map[string]any{"name": t.Name})
	return *t, nil
}
func (s *HubService) DeleteTenant(ctx context.Context, idOrSlug string) error {
	if err := s.requireAdminMeta(ctx, "仅平台管理员可删除租户空间"); err != nil {
		return err
	} else if t, err := s.lookupTenantWithAccess(ctx, idOrSlug, ""); err != nil {
		return err
	} else if t.IsDefault || t.Slug == "default" {
		return errInvalid("默认租户空间不可删除")
	} else {
		deleted, err := s.meta.DeleteTenant(ctx, t.ID)
		return deleteChecked(deleted, err, "租户空间不存在或不可删除", func() {
			s.RecordAudit(ctx, t.Slug, "tenant.delete", "tenant", t.ID, "ok", nil)
		})
	}
}
func (s *HubService) ListTenantMembers(ctx context.Context, idOrSlug string) ([]domain.TenantMember, error) {
	t, err := s.lookupTenantWithAccess(ctx, idOrSlug, "caller")
	if err != nil {
		return nil, err
	}
	members, err := s.meta.ListTenantMembers(ctx, t.ID)
	if err != nil {
		return nil, errUp(err)
	}
	filtered := make([]domain.TenantMember, 0, len(members))
	for _, m := range members {
		if strings.EqualFold(m.UserRole, "admin") {
			continue
		}
		if m.UserRole == "" {
			if u, uerr := s.meta.GetUserByID(ctx, m.UserID); uerr == nil && u != nil && strings.EqualFold(u.Role, "admin") {
				continue
			}
		}
		filtered = append(filtered, m)
	}
	return filtered, nil
}
func (s *HubService) UpsertTenantMember(ctx context.Context, idOrSlug string, req domain.UpsertTenantMemberRequest) (domain.TenantMember, error) {
	t, err := s.lookupTenantWithAccess(ctx, idOrSlug, "admin")
	if err != nil {
		return domain.TenantMember{}, err
	}
	role, err := normalizeTenantRole(req.Role)
	if err != nil {
		return domain.TenantMember{}, err
	}
	var u *domain.User
	if strings.TrimSpace(req.UserID) != "" {
		u, err = mustGet(ctx, req.UserID, s.meta.GetUserByID, "目标用户不存在")
	} else if strings.TrimSpace(req.Username) != "" {
		u, err = mustGet(ctx, req.Username, s.meta.GetUserByUsername, "目标用户不存在")
	} else {
		return domain.TenantMember{}, errInvalid("请指定用户 ID 或用户名")
	}
	if err != nil {
		return domain.TenantMember{}, err
	} else if strings.EqualFold(u.Role, "admin") {
		return domain.TenantMember{}, errForbid("平台管理员默认拥有所有租户空间的管理权限，不可在空间成员中修改")
	} else if err := s.meta.UpsertTenantMember(ctx, t.ID, u.ID, role); err != nil {
		return domain.TenantMember{}, errUp(err)
	}
	s.RecordAudit(ctx, t.Slug, "tenant.member.upsert", "tenant_member", u.ID, "ok", map[string]any{"username": u.Username, "role": role})
	return domain.TenantMember{TenantID: t.ID, UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName, UserRole: u.Role, Role: role, CreatedAt: time.Now().UTC()}, nil
}
func (s *HubService) DeleteTenantMember(ctx context.Context, idOrSlug, userID string) error {
	t, err := s.lookupTenantWithAccess(ctx, idOrSlug, "admin")
	if err != nil {
		return err
	}
	uid := strings.TrimSpace(userID)
	if u, uerr := s.meta.GetUserByID(ctx, uid); uerr == nil && u != nil && strings.EqualFold(u.Role, "admin") {
		return errForbid("平台管理员默认拥有所有租户空间的管理权限，不可移除")
	}
	deleted, err := s.meta.DeleteTenantMember(ctx, t.ID, uid)
	return deleteChecked(deleted, err, "该成员不在当前租户空间中", func() {
		s.RecordAudit(ctx, t.Slug, "tenant.member.delete", "tenant_member", uid, "ok", nil)
	})
}
