package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (s *Server) registerAuthAndAdminRPCs(reg *rpcRegistry) {
	svc := s.svc
	uid := func(ctx context.Context) string { p, _ := principalFrom(ctx); return p.User.ID }

	rpcRegister(reg, s, rpcMetaInput{
		Method: "auth.meta", Group: "auth", Scope: "public",
		SummaryZH: "获取平台基础元信息", SummaryEN: "Get platform public metadata",
		Example: map[string]any{},
	}, func(_ context.Context, _ string, _ struct{}) (map[string]any, error) {
		return map[string]any{"brand_name": svc.BrandName(), "auth_enabled": svc.AuthEnabled()}, nil
	})

	rpcRegisterHTTP(reg, s, rpcMetaInput{
		Method: "auth.login", Group: "auth", Scope: "public",
		SummaryZH: "账号密码登录", SummaryEN: "Sign in with username and password",
		Example: map[string]any{"username": "admin", "password": "your-password"},
	}, func(w http.ResponseWriter, r *http.Request, _ string, req rpcAuthLoginReq) (map[string]any, error) {
		user, token, exp, err := svc.Login(r.Context(), req.LoginRequest)
		if err != nil {
			return nil, err
		}
		//nolint:gosec // Secure enabled on HTTPS/X-Forwarded-Proto; optional for local HTTP dev
		http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: token, Path: "/", Expires: exp, MaxAge: int(time.Until(exp).Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: isHTTPSRequest(r)})
		return map[string]any{"user": user, "expires_at": exp.Format(time.RFC3339)}, nil
	})

	rpcRegisterHTTP(reg, s, rpcMetaInput{
		Method: "auth.logout", Group: "auth", Scope: "public",
		SummaryZH: "退出登录", SummaryEN: "Sign out current session",
		Example: map[string]any{},
	}, func(w http.ResponseWriter, r *http.Request, _ string, _ struct{}) (map[string]any, error) {
		if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
			svc.Logout(r.Context(), c.Value)
		}
		//nolint:gosec // Secure mirrors auth.login for HTTPS/local HTTP parity
		http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: isHTTPSRequest(r)})
		return map[string]any{"logged_out": true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "auth.me", Group: "auth", Scope: "invoke",
		SummaryZH: "获取当前登录身份与租户列表", SummaryEN: "Get current authenticated principal and tenants",
		Example: map[string]any{},
	}, func(ctx context.Context, _ string, _ struct{}) (map[string]any, error) {
		if !svc.AuthEnabled() {
			return map[string]any{"auth_enabled": false, "brand_name": svc.BrandName(), "user": domain.User{ID: "local-admin", Username: "admin", DisplayName: "本地管理员", Role: "admin"}}, nil
		}
		p, ok := principalFrom(ctx)
		if !ok {
			return nil, domain.ErrUnauthorized
		}
		tenants, _ := svc.ListTenants(ctx)
		return map[string]any{"auth_enabled": true, "brand_name": svc.BrandName(), "auth_type": p.AuthType, "tenant_id": p.TenantID, "scopes": p.Scopes, "allowed_agents": p.AllowedAgents, "tenants": tenants, "user": p.User}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "auth.changePassword", Group: "auth", Scope: "manage",
		SummaryZH: "修改当前用户密码", SummaryEN: "Change current user password",
		Example: map[string]any{"old_password": "old", "new_password": "new-strong-password"},
	}, func(ctx context.Context, _ string, req rpcAuthChangePasswordReq) (map[string]any, error) {
		p, ok := principalFrom(ctx)
		if !ok {
			return nil, domain.ErrUnauthorized
		}
		if err := svc.ChangePassword(ctx, p.User.ID, req.ChangePasswordRequest); err != nil {
			return nil, err
		}
		return map[string]any{"updated": true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "user.list", Group: "user", Scope: "manage",
		SummaryZH: "列出平台用户", SummaryEN: "List users",
		Example: map[string]any{},
	}, func(ctx context.Context, _ string, _ struct{}) (map[string]any, error) {
		items, err := svc.ListUsers(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"users": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "user.create", Group: "user", Scope: "manage",
		SummaryZH: "创建用户并为普通用户绑定租户", SummaryEN: "Create a user and assign an initial tenant to members",
		Example: map[string]any{"username": "alice", "display_name": "Alice", "role": "member", "password": "strong-password", "tenant_id": "default", "tenant_role": "developer"},
	}, func(ctx context.Context, _ string, req rpcUserCreateReq) (domain.User, error) {
		return svc.CreateUser(ctx, req.CreateUserRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "user.update", Group: "user", Scope: "manage",
		SummaryZH: "更新用户信息", SummaryEN: "Update a user",
		Example: map[string]any{"id": "usr-...", "display_name": "Alice Wang", "role": "member"},
	}, func(ctx context.Context, _ string, req rpcUserUpdateReq) (domain.User, error) {
		if strings.TrimSpace(req.ID) == "" {
			return domain.User{}, domain.ErrInvalidArgument
		}
		return svc.UpdateUser(ctx, uid(ctx), req.ID, req.UpdateUserRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "user.delete", Group: "user", Scope: "manage",
		SummaryZH: "删除用户", SummaryEN: "Delete a user",
		Example: map[string]any{"id": "usr-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.ID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteUser(ctx, uid(ctx), req.ID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "tenant.list", Group: "tenant", Scope: "invoke",
		SummaryZH: "列出可访问的租户空间", SummaryEN: "List accessible tenants",
		Example: map[string]any{},
	}, func(ctx context.Context, _ string, _ struct{}) (map[string]any, error) {
		items, err := svc.ListTenants(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"tenants": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "tenant.create", Group: "tenant", Scope: "manage",
		SummaryZH: "创建租户空间", SummaryEN: "Create a tenant",
		Example: map[string]any{"slug": "team-a", "name": "研发团队 A"},
	}, func(ctx context.Context, _ string, req rpcTenantCreateReq) (domain.Tenant, error) {
		return svc.CreateTenant(ctx, req.CreateTenantRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "tenant.update", Group: "tenant", Scope: "manage",
		SummaryZH: "更新租户空间", SummaryEN: "Update a tenant",
		Example: map[string]any{"id": "team-a", "name": "研发团队 A"},
	}, func(ctx context.Context, _ string, req rpcTenantUpdateReq) (domain.Tenant, error) {
		if strings.TrimSpace(req.ID) == "" {
			return domain.Tenant{}, domain.ErrInvalidArgument
		}
		return svc.UpdateTenant(ctx, req.ID, req.UpdateTenantRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "tenant.delete", Group: "tenant", Scope: "manage",
		SummaryZH: "删除租户空间", SummaryEN: "Delete a tenant",
		Example: map[string]any{"id": "team-a"},
	}, func(ctx context.Context, _ string, req rpcIDReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.ID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteTenant(ctx, req.ID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "tenant.listMembers", Group: "tenant", Scope: "manage",
		SummaryZH: "列出租户空间成员", SummaryEN: "List tenant members",
		Example: map[string]any{"id": "default"},
	}, func(ctx context.Context, _ string, req rpcIDReq) (map[string]any, error) {
		if strings.TrimSpace(req.ID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		items, err := svc.ListTenantMembers(ctx, req.ID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"members": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "tenant.upsertMember", Group: "tenant", Scope: "manage",
		SummaryZH: "添加或更新租户成员角色", SummaryEN: "Add or update a tenant member",
		Example: map[string]any{"tenant_id": "default", "user_id": "usr-...", "role": "developer"},
	}, func(ctx context.Context, _ string, req rpcTenantMemberUpsertReq) (domain.TenantMember, error) {
		if strings.TrimSpace(req.TenantID) == "" {
			return domain.TenantMember{}, domain.ErrInvalidArgument
		}
		return svc.UpsertTenantMember(ctx, req.TenantID, req.UpsertTenantMemberRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "tenant.deleteMember", Group: "tenant", Scope: "manage",
		SummaryZH: "移除租户成员", SummaryEN: "Remove a tenant member",
		Example: map[string]any{"tenant_id": "default", "user_id": "usr-..."},
	}, func(ctx context.Context, _ string, req rpcTenantMemberDeleteReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.TenantID) == "" || strings.TrimSpace(req.UserID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteTenantMember(ctx, req.TenantID, req.UserID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "tenant.getQuota", Group: "tenant", Scope: "manage",
		SummaryZH: "查询租户配额与用量", SummaryEN: "Get tenant quota and usage",
		Example: map[string]any{"id": "default"},
	}, func(ctx context.Context, _ string, req rpcIDReq) (domain.TenantQuotaStatus, error) {
		if strings.TrimSpace(req.ID) == "" {
			return domain.TenantQuotaStatus{}, domain.ErrInvalidArgument
		}
		return svc.GetTenantQuota(ctx, req.ID)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "tenant.upsertQuota", Group: "tenant", Scope: "manage",
		SummaryZH: "更新租户配额", SummaryEN: "Update tenant quota",
		Example: map[string]any{"tenant_id": "default", "max_running_tasks": 10},
	}, func(ctx context.Context, _ string, req rpcTenantQuotaUpsertReq) (domain.TenantQuota, error) {
		if strings.TrimSpace(req.TenantID) == "" {
			return domain.TenantQuota{}, domain.ErrInvalidArgument
		}
		return svc.UpsertTenantQuota(ctx, req.TenantID, req.toTenantQuota())
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "apiKey.list", Group: "apiKey", Scope: "manage",
		SummaryZH: "列出 API 密钥", SummaryEN: "List API keys",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, req rpcAPIKeyListReq) (map[string]any, error) {
		p, ok := principalFrom(ctx)
		if !ok {
			return nil, domain.ErrUnauthorized
		}
		tf := strings.TrimSpace(req.TenantID)
		if tf == "" && !req.All {
			tf = ns
		}
		keys, err := svc.ListAPIKeys(ctx, p, tf, req.All)
		if err != nil {
			return nil, err
		}
		return map[string]any{"api_keys": keys}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "apiKey.create", Group: "apiKey", Scope: "manage",
		SummaryZH: "创建 API 密钥", SummaryEN: "Create an API key",
		Example: map[string]any{"name": "ci-key", "scopes": []string{"invoke"}},
	}, func(ctx context.Context, _ string, req rpcAPIKeyCreateReq) (domain.CreateAPIKeyResponse, error) {
		p, ok := principalFrom(ctx)
		if !ok {
			return domain.CreateAPIKeyResponse{}, domain.ErrUnauthorized
		}
		return svc.CreateAPIKey(ctx, p, req.CreateAPIKeyRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "apiKey.revoke", Group: "apiKey", Scope: "manage",
		SummaryZH: "吊销 API 密钥", SummaryEN: "Revoke an API key",
		Example: map[string]any{"id": "key-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (map[string]any, error) {
		p, ok := principalFrom(ctx)
		if !ok {
			return nil, domain.ErrUnauthorized
		}
		if strings.TrimSpace(req.ID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		if err := svc.RevokeAPIKey(ctx, p, req.ID); err != nil {
			return nil, err
		}
		return map[string]any{"revoked": true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "apiKey.delete", Group: "apiKey", Scope: "manage",
		SummaryZH: "删除 API 密钥", SummaryEN: "Delete an API key",
		Example: map[string]any{"id": "key-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (rpcDeletedResp, error) {
		p, ok := principalFrom(ctx)
		if !ok {
			return rpcDeletedResp{}, domain.ErrUnauthorized
		}
		if strings.TrimSpace(req.ID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteAPIKey(ctx, p, req.ID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "audit.list", Group: "audit", Scope: "manage",
		SummaryZH: "查询审计日志", SummaryEN: "List audit logs",
		Example: map[string]any{"limit": 50},
	}, func(ctx context.Context, ns string, req rpcAuditListReq) (map[string]any, error) {
		limit := req.Limit
		if limit <= 0 {
			limit = 50
		}
		tenantID := strings.TrimSpace(req.Tenant)
		if tenantID == "" {
			tenantID = strings.TrimSpace(req.Atespace)
		}
		if tenantID == "" && domain.ActiveTenantFrom(ctx) != "" {
			tenantID = ns
		}
		items, err := svc.ListAuditLogs(ctx, domain.AuditLogFilter{
			TenantID:     tenantID,
			Action:       strings.TrimSpace(req.Action),
			ResourceType: strings.TrimSpace(req.ResourceType),
			Actor:        strings.TrimSpace(req.Actor),
			Limit:        limit,
			Offset:       max(0, req.Offset),
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"audit_logs": items}, nil
	})
}
