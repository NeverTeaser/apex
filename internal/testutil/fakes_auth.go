package testutil

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (m *MemMeta) AddKey(rawKey string, k domain.APIKey) {
	sum := sha256.Sum256([]byte(rawKey))
	k.KeyHash = hex.EncodeToString(sum[:])
	_ = gPut(&m.Mu, m.Keys, k.KeyHash, k)
}
func (m *MemMeta) TouchAPIKeyLastUsed(cx, string) error              { return nil }
func (m *MemMeta) ListUsers(cx) ([]domain.User, error)               { return gList(&m.Mu, m.Users, nil) }
func (m *MemMeta) GetUserByID(_ cx, id string) (*domain.User, error) { return gGet(&m.Mu, m.Users, id) }
func (m *MemMeta) CreateUser(_ cx, u domain.User) error              { return gPut(&m.Mu, m.Users, u.ID, u) }
func (m *MemMeta) CreateUserWithMembership(_ cx, u domain.User, tid, role string) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	m.Users[u.ID] = u
	m.Members[tid+":"+u.ID] = domain.TenantMember{TenantID: tid, UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName, UserRole: u.Role, Role: role, CreatedAt: u.CreatedAt}
	return nil
}
func (m *MemMeta) UpdateUser(_ cx, u domain.User) error     { return gPut(&m.Mu, m.Users, u.ID, u) }
func (m *MemMeta) DeleteUser(_ cx, id string) (bool, error) { return gDel(&m.Mu, m.Users, id) }
func (m *MemMeta) GetUserByUsername(_ cx, un string) (*domain.User, error) {
	return gFind(&m.Mu, m.Users, func(u domain.User) bool { return strings.EqualFold(u.Username, un) })
}
func (m *MemMeta) CreateSession(_ cx, s domain.UserSession) error {
	return gPut(&m.Mu, m.UserSess, s.TokenHash, s)
}
func (m *MemMeta) GetSession(_ cx, h string) (*domain.UserSession, error) {
	return gGet(&m.Mu, m.UserSess, h)
}
func (m *MemMeta) DeleteSession(_ cx, h string) error { return gDelV(&m.Mu, m.UserSess, h) }
func (m *MemMeta) DeleteUserSessions(_ cx, uid string) error {
	m.Mu.Lock()
	for k, s := range m.UserSess {
		if s.UserID == uid {
			delete(m.UserSess, k)
		}
	}
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) GetAPIKeyByHash(_ cx, h string) (*domain.APIKey, error) {
	return gGet(&m.Mu, m.Keys, h)
}
func (m *MemMeta) CreateAPIKey(_ cx, k domain.APIKey) error { return gPut(&m.Mu, m.Keys, k.KeyHash, k) }
func (m *MemMeta) ListAPIKeys(_ cx, uid string) ([]domain.APIKey, error) {
	return gList(&m.Mu, m.Keys, func(k domain.APIKey) bool { return uid == "" || k.UserID == uid })
}
func (m *MemMeta) ListTenantAPIKeys(_ cx, tid string) ([]domain.APIKey, error) {
	return gList(&m.Mu, m.Keys, func(k domain.APIKey) bool { return tid == "" || k.TenantID == tid })
}
func (m *MemMeta) GetAPIKeyByID(_ cx, id string) (*domain.APIKey, error) {
	return gFind(&m.Mu, m.Keys, func(k domain.APIKey) bool { return k.ID == id })
}
func (m *MemMeta) mutateKey(id string, del bool) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	for h, k := range m.Keys {
		if k.ID == id {
			if del {
				delete(m.Keys, h)
			} else {
				k.Revoked = true
				m.Keys[h] = k
			}
			return true, nil
		}
	}
	return false, nil
}
func (m *MemMeta) RevokeAPIKey(_ cx, id string) (bool, error) { return m.mutateKey(id, false) }
func (m *MemMeta) DeleteAPIKey(_ cx, id string) (bool, error) { return m.mutateKey(id, true) }
func (m *MemMeta) ListTenants(cx) ([]domain.Tenant, error)    { return gList(&m.Mu, m.Tenants, nil) }
func (m *MemMeta) CreateTenant(_ cx, t domain.Tenant) error   { return gPut(&m.Mu, m.Tenants, t.ID, t) }
func (m *MemMeta) UpdateTenant(_ cx, t domain.Tenant) error   { return gPut(&m.Mu, m.Tenants, t.ID, t) }
func (m *MemMeta) DeleteTenant(_ cx, id string) (bool, error) { return gDel(&m.Mu, m.Tenants, id) }
func (m *MemMeta) GetTenant(_ cx, id string) (*domain.Tenant, error) {
	if t, _ := gGet(&m.Mu, m.Tenants, id); t != nil {
		return t, nil
	}
	if m.AutoTenant && id != "" {
		return &domain.Tenant{ID: id, Slug: id, Name: id}, nil
	}
	return nil, nil
}
func (m *MemMeta) ListUserTenants(_ cx, uid string) ([]domain.Tenant, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	var out []domain.Tenant
	for _, mb := range m.Members {
		if t, ok := m.Tenants[mb.TenantID]; mb.UserID == uid && ok {
			t.MemberRole = mb.Role
			out = append(out, t)
		}
	}
	return out, nil
}
func (m *MemMeta) GetTenantMember(_ cx, tid, uid string) (*domain.TenantMember, error) {
	return gGet(&m.Mu, m.Members, tid+":"+uid)
}
func (m *MemMeta) DeleteTenantMember(_ cx, tid, uid string) (bool, error) {
	return gDel(&m.Mu, m.Members, tid+":"+uid)
}
func (m *MemMeta) UpsertTenantMember(_ cx, tid, uid, role string) error {
	m.Mu.Lock()
	mb := domain.TenantMember{TenantID: tid, UserID: uid, Role: role}
	if u, ok := m.Users[uid]; ok {
		mb.Username = u.Username
		mb.DisplayName = u.DisplayName
		mb.UserRole = u.Role
	}
	m.Members[tid+":"+uid] = mb
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) ListTenantMembers(_ cx, tid string) ([]domain.TenantMember, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	var out []domain.TenantMember
	for _, mb := range m.Members {
		if mb.TenantID != tid {
			continue
		}
		if u, ok := m.Users[mb.UserID]; ok {
			mb.Username = u.Username
			mb.DisplayName = u.DisplayName
			mb.UserRole = u.Role
		}
		out = append(out, mb)
	}
	return out, nil
}
func (m *MemMeta) CreateAuditLog(_ cx, entry domain.AuditLog) error {
	m.Mu.Lock()
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	m.AuditLogs = append(m.AuditLogs, entry)
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) ListAuditLogs(_ cx, f domain.AuditLogFilter) ([]domain.AuditLog, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	var out []domain.AuditLog
	for i := len(m.AuditLogs) - 1; i >= 0; i-- {
		a := m.AuditLogs[i]
		if f.TenantID != "" && a.TenantID != f.TenantID {
			continue
		}
		if f.Action != "" && a.Action != f.Action {
			continue
		}
		if f.ResourceType != "" && a.ResourceType != f.ResourceType {
			continue
		}
		if f.Actor != "" && a.ActorUsername != f.Actor && a.ActorUserID != f.Actor {
			continue
		}
		out = append(out, a)
	}
	if f.Offset > 0 {
		if f.Offset >= len(out) {
			return []domain.AuditLog{}, nil
		}
		out = out[f.Offset:]
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
