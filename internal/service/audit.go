package service

import (
	"context"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

type auditStore interface {
	CreateAuditLog(ctx context.Context, entry domain.AuditLog) error
	ListAuditLogs(ctx context.Context, f domain.AuditLogFilter) ([]domain.AuditLog, error)
}

func (s *HubService) RecordAudit(ctx context.Context, tenantID, action, resourceType, resourceID, status string, detail map[string]any) {
	as, ok := s.meta.(auditStore)
	if !ok {
		return
	}
	var actorUserID, actorUsername, authType, keyID string
	if p, hasP := domain.AuthPrincipalFrom(ctx); hasP {
		actorUserID = p.User.ID
		actorUsername = p.User.Username
		authType = defaultStr(p.AuthType, "session")
		keyID = p.KeyID
	} else {
		authType = "system"
		actorUsername = "system"
	}
	entry := domain.AuditLog{
		ID:            "aud-" + strings.TrimPrefix(NewReqID(), "req-"),
		TenantID:      strings.TrimSpace(tenantID),
		ActorUserID:   actorUserID,
		ActorUsername: actorUsername,
		AuthType:      authType,
		KeyID:         keyID,
		Action:        strings.TrimSpace(action),
		ResourceType:  strings.TrimSpace(resourceType),
		ResourceID:    strings.TrimSpace(resourceID),
		Status:        defaultStr(status, "ok"),
		Detail:        detail,
		ClientIP:      domain.ClientIPFrom(ctx),
		CreatedAt:     time.Now().UTC(),
	}
	withTimeout(context.WithoutCancel(ctx), 2*time.Second, func(actx context.Context) {
		s.warnErr("persist audit log failed", as.CreateAuditLog(actx, entry), "action", entry.Action, "resource_id", entry.ResourceID)
	})
}

func (s *HubService) ListAuditLogs(ctx context.Context, filter domain.AuditLogFilter) ([]domain.AuditLog, error) {
	if err := s.requireMeta("PostgreSQL 未启用，无法查询审计日志"); err != nil {
		return nil, err
	}
	as, ok := s.meta.(auditStore)
	if !ok {
		return nil, errUnavail("当前存储不支持审计日志")
	}
	tenant := strings.TrimSpace(filter.TenantID)
	if tenant == "" {
		tenant = domain.ActiveTenantFrom(ctx)
	}
	if tenant != "" {
		if err := s.RequireTenantAccess(ctx, tenant, "admin"); err != nil {
			return nil, err
		}
		filter.TenantID = tenant
	} else if !domain.IsAdmin(ctx) {
		active := s.activeTenantOf(ctx, "")
		if err := s.RequireTenantAccess(ctx, active, "admin"); err != nil {
			return nil, err
		}
		filter.TenantID = active
	}
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	items, err := wrapUp(as.ListAuditLogs(ctx, filter))
	return nonNil(items), err
}
