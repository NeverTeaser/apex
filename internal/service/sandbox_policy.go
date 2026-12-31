package service

import (
	"cmp"
	"context"

	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	minEphemeralIdleSeconds   = 30
	maxEphemeralIdleSeconds   = 86400
	minPersistentIdleSeconds  = 30
	maxPersistentIdleSeconds  = 604800
	minStorageWarmIdleSeconds = 15
	maxStorageWarmIdleSeconds = 86400
	maxDefaultWarmPoolSize    = 16
)

type sandboxPolicyStore interface {
	GetSandboxPolicy(ctx context.Context, atespace string) (*domain.SandboxPolicyRecord, error)
	ListSandboxPolicies(ctx context.Context) ([]domain.SandboxPolicyRecord, error)
	UpsertSandboxPolicy(ctx context.Context, p domain.SandboxPolicyRecord) (domain.SandboxPolicyRecord, error)
	DeleteSandboxPolicy(ctx context.Context, atespace string) error
}

func (s *HubService) sandboxPolicyStore() (sandboxPolicyStore, bool) {
	if s.meta == nil {
		return nil, false
	}
	st, ok := s.meta.(sandboxPolicyStore)
	return st, ok
}

func (s *HubService) defaultSandboxPolicyDefaultsForTenant(ns string) domain.SandboxPolicyDefaults {
	ephem := cmp.Or(s.cfg.LazySandboxIdleSeconds, 1800)
	persist := cmp.Or(s.cfg.LazySandboxPersistentIdleSeconds, ephem, 1800)
	warmPool := 0
	if s.normalizeAtespace(ns) == s.normalizeAtespace(s.cfg.DefaultAtespace) {
		warmPool = max(s.cfg.LazySandboxWarmPoolSize, 0)
	}
	return domain.SandboxPolicyDefaults{
		EphemeralIdleSeconds:   ephem,
		PersistentIdleSeconds:  persist,
		StorageWarmIdleSeconds: defaultStorageWarmIdleSeconds,
		DefaultWarmPoolSize:    warmPool,
	}
}

func (s *HubService) resolveSandboxPolicy(ns string, rec *domain.SandboxPolicyRecord) domain.SandboxPolicy {
	ns = s.normalizeAtespace(ns)
	defs := s.defaultSandboxPolicyDefaultsForTenant(ns)
	pol := domain.SandboxPolicy{
		Atespace:               ns,
		EphemeralIdleSeconds:   defs.EphemeralIdleSeconds,
		PersistentIdleSeconds:  defs.PersistentIdleSeconds,
		StorageWarmIdleSeconds: defs.StorageWarmIdleSeconds,
		DefaultWarmPoolSize:    defs.DefaultWarmPoolSize,
		Defaults:               defs,
	}
	if rec != nil {
		pol.CustomConfigured = true
		if rec.EphemeralIdleSeconds > 0 {
			pol.EphemeralIdleSeconds = rec.EphemeralIdleSeconds
		}
		if rec.PersistentIdleSeconds > 0 {
			pol.PersistentIdleSeconds = rec.PersistentIdleSeconds
		}
		if rec.StorageWarmIdleSeconds > 0 {
			pol.StorageWarmIdleSeconds = rec.StorageWarmIdleSeconds
		}
		if rec.DefaultWarmPoolSize != nil {
			pol.DefaultWarmPoolSize = max(*rec.DefaultWarmPoolSize, 0)
		}
		if !rec.UpdatedAt.IsZero() {
			ts := rec.UpdatedAt.UTC()
			pol.UpdatedAt = &ts
		}
	}
	return pol
}

func (s *HubService) loadAllSandboxPolicies(ctx context.Context) map[string]domain.SandboxPolicyRecord {
	out := map[string]domain.SandboxPolicyRecord{}
	st, ok := s.sandboxPolicyStore()
	if !ok {
		return out
	}
	list, err := st.ListSandboxPolicies(ctx)
	if err != nil {
		return out
	}
	for _, p := range list {
		out[s.normalizeAtespace(p.Atespace)] = p
	}
	return out
}

func (s *HubService) effectiveIdleThresholdsForTenant(policies map[string]domain.SandboxPolicyRecord, ns string) (ephemSec, persistSec, storageWarmSec int) {
	defs := s.defaultSandboxPolicyDefaultsForTenant(ns)
	ephemSec = defs.EphemeralIdleSeconds
	persistSec = defs.PersistentIdleSeconds
	storageWarmSec = defs.StorageWarmIdleSeconds
	if rec, ok := policies[s.normalizeAtespace(ns)]; ok {
		if rec.EphemeralIdleSeconds > 0 {
			ephemSec = rec.EphemeralIdleSeconds
		}
		if rec.PersistentIdleSeconds > 0 {
			persistSec = rec.PersistentIdleSeconds
		}
		if rec.StorageWarmIdleSeconds > 0 {
			storageWarmSec = rec.StorageWarmIdleSeconds
		}
	}
	return ephemSec, persistSec, storageWarmSec
}

func (s *HubService) effectiveDefaultWarmPoolSize(ctx context.Context, ns string) int {
	ns = s.normalizeAtespace(ns)
	size := 0
	if ns == s.normalizeAtespace(s.cfg.DefaultAtespace) {
		size = max(s.cfg.LazySandboxWarmPoolSize, 0)
	}
	st, ok := s.sandboxPolicyStore()
	if !ok {
		return size
	}
	rec, err := st.GetSandboxPolicy(ctx, ns)
	if err != nil || rec == nil || rec.DefaultWarmPoolSize == nil {
		return size
	}
	return min(max(*rec.DefaultWarmPoolSize, 0), maxDefaultWarmPoolSize)
}

func (s *HubService) reconcileDefaultWarmPool(ns string, target int) {
	if s.ax == nil {
		return
	}
	ns = s.normalizeAtespace(ns)
	if target <= 0 {
		s.drainWarmPoolAsync(ns, s.warmPoolKey(ns))
		return
	}
	s.replenishWarmPoolAsync(ns)
}

func (s *HubService) GetSandboxPolicy(ctx context.Context, atespace string) (domain.SandboxPolicy, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (domain.SandboxPolicy, error) {
		var rec *domain.SandboxPolicyRecord
		if st, ok := s.sandboxPolicyStore(); ok {
			got, err := st.GetSandboxPolicy(ctx, ns)
			if err != nil {
				return domain.SandboxPolicy{}, errUp(err)
			}
			rec = got
		}
		return s.resolveSandboxPolicy(ns, rec), nil
	})
}

func (s *HubService) UpdateSandboxPolicy(ctx context.Context, atespace string, req domain.UpdateSandboxPolicyRequest) (domain.SandboxPolicy, error) {
	return withTenant(ctx, s, atespace, "developer", true, func(ns string) (domain.SandboxPolicy, error) {
		if domain.EndUserIDFrom(ctx) != "" {
			return domain.SandboxPolicy{}, errForbid("终端用户上下文无权修改沙箱回收策略")
		}
		if p, ok := domain.AuthPrincipalFrom(ctx); ok {
			if p.AuthType == "api_key" {
				if !domain.PrincipalHasScope(p, "*") && !domain.PrincipalHasScope(p, "sandbox:admin") {
					return domain.SandboxPolicy{}, errForbid("当前 API Key 缺少 sandbox:admin 权限")
				}
				if p.User.Role != "admin" && s.meta != nil {
					t, terr := s.meta.GetTenant(ctx, ns)
					if terr != nil || t == nil {
						return domain.SandboxPolicy{}, errForbid("无权修改租户 %q 的沙箱回收策略", ns)
					}
					mem, merr := s.meta.GetTenantMember(ctx, t.ID, p.User.ID)
					if merr != nil || mem == nil || mem.Role != "admin" {
						return domain.SandboxPolicy{}, errForbid("需要租户管理员权限修改沙箱回收策略")
					}
				}
			} else if err := s.RequireTenantAccess(ctx, ns, "admin"); err != nil {
				return domain.SandboxPolicy{}, err
			}
		}
		st, ok := s.sandboxPolicyStore()
		if !ok {
			return domain.SandboxPolicy{}, errUnavail("元数据存储未启用")
		}
		if req.Reset {
			if err := st.DeleteSandboxPolicy(ctx, ns); err != nil {
				return domain.SandboxPolicy{}, errUp(err)
			}
			pol := s.resolveSandboxPolicy(ns, nil)
			s.RecordAudit(ctx, ns, "sandbox_policy.reset", "sandbox_policy", ns, "ok", nil)
			s.reconcileDefaultWarmPool(ns, pol.DefaultWarmPoolSize)
			return pol, nil
		}
		if req.EphemeralIdleSeconds != 0 && (req.EphemeralIdleSeconds < minEphemeralIdleSeconds || req.EphemeralIdleSeconds > maxEphemeralIdleSeconds) {
			return domain.SandboxPolicy{}, errInvalid("临时会话沙箱空闲时间须在 %d 到 %d 秒之间", minEphemeralIdleSeconds, maxEphemeralIdleSeconds)
		}
		if req.PersistentIdleSeconds != 0 && (req.PersistentIdleSeconds < minPersistentIdleSeconds || req.PersistentIdleSeconds > maxPersistentIdleSeconds) {
			return domain.SandboxPolicy{}, errInvalid("持久与共享沙箱空闲时间须在 %d 到 %d 秒之间", minPersistentIdleSeconds, maxPersistentIdleSeconds)
		}
		if req.StorageWarmIdleSeconds != 0 && (req.StorageWarmIdleSeconds < minStorageWarmIdleSeconds || req.StorageWarmIdleSeconds > maxStorageWarmIdleSeconds) {
			return domain.SandboxPolicy{}, errInvalid("独立沙箱热缓存空闲时间须在 %d 到 %d 秒之间", minStorageWarmIdleSeconds, maxStorageWarmIdleSeconds)
		}
		if req.DefaultWarmPoolSize != nil && (*req.DefaultWarmPoolSize < 0 || *req.DefaultWarmPoolSize > maxDefaultWarmPoolSize) {
			return domain.SandboxPolicy{}, errInvalid("默认预热池数量须在 0 到 %d 之间", maxDefaultWarmPoolSize)
		}
		existing, err := st.GetSandboxPolicy(ctx, ns)
		if err != nil {
			return domain.SandboxPolicy{}, errUp(err)
		}
		next := domain.SandboxPolicyRecord{Atespace: ns}
		if existing != nil {
			next = *existing
		}
		if req.EphemeralIdleSeconds > 0 {
			next.EphemeralIdleSeconds = req.EphemeralIdleSeconds
		}
		if req.PersistentIdleSeconds > 0 {
			next.PersistentIdleSeconds = req.PersistentIdleSeconds
		}
		if req.StorageWarmIdleSeconds > 0 {
			next.StorageWarmIdleSeconds = req.StorageWarmIdleSeconds
		}
		if req.DefaultWarmPoolSize != nil {
			v := *req.DefaultWarmPoolSize
			next.DefaultWarmPoolSize = &v
		}
		saved, err := st.UpsertSandboxPolicy(ctx, next)
		if err != nil {
			return domain.SandboxPolicy{}, errUp(err)
		}
		pol := s.resolveSandboxPolicy(ns, &saved)
		s.RecordAudit(ctx, ns, "sandbox_policy.update", "sandbox_policy", ns, "ok", map[string]any{
			"ephemeral_idle_seconds":    pol.EphemeralIdleSeconds,
			"persistent_idle_seconds":   pol.PersistentIdleSeconds,
			"storage_warm_idle_seconds": pol.StorageWarmIdleSeconds,
			"default_warm_pool_size":    pol.DefaultWarmPoolSize,
		})
		s.reconcileDefaultWarmPool(ns, pol.DefaultWarmPoolSize)
		return pol, nil
	})
}
