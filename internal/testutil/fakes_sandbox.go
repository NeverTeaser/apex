package testutil

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (m *MemMeta) ListSandboxTemplates(_ cx, ns string) ([]domain.SandboxTemplate, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	byName := map[string]domain.SandboxTemplate{}
	for _, t := range m.SandboxTemplates {
		if t.Atespace == ns {
			byName[t.Name] = t
		} else if t.IsShared {
			if prev, exists := byName[t.Name]; !exists || (prev.Atespace != ns && t.CreatedAt.Before(prev.CreatedAt)) {
				byName[t.Name] = t
			}
		}
	}
	out := make([]domain.SandboxTemplate, 0, len(byName))
	for _, t := range byName {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *MemMeta) GetSandboxTemplate(_ cx, ns, name string) (*domain.SandboxTemplate, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if ns == "" {
		ns = "default"
	}
	if t, ok := m.SandboxTemplates[ns+"/"+name]; ok {
		return &t, nil
	}
	var best *domain.SandboxTemplate
	for _, t := range m.SandboxTemplates {
		if t.IsShared && t.Name == name {
			if best == nil || t.CreatedAt.Before(best.CreatedAt) {
				cp := t
				best = &cp
			}
		}
	}
	return best, nil
}

func (m *MemMeta) UpsertSandboxTemplate(_ cx, t domain.SandboxTemplate) (domain.SandboxTemplate, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.SandboxTemplates == nil {
		m.SandboxTemplates = map[string]domain.SandboxTemplate{}
	}
	if t.Atespace == "" {
		t.Atespace = "default"
	}
	now := time.Now().UTC()
	k := t.Atespace + "/" + t.Name
	if prev, ok := m.SandboxTemplates[k]; ok {
		t.ID = prev.ID
		t.CreatedAt = prev.CreatedAt
	} else {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	t.EnvProfileIDs = slices.Clone(t.EnvProfileIDs)
	m.SandboxTemplates[k] = t
	return t, nil
}

func (m *MemMeta) DeleteSandboxTemplate(_ cx, ns, name string) (bool, error) {
	if ns == "" {
		ns = "default"
	}
	return gDel(&m.Mu, m.SandboxTemplates, ns+"/"+name)
}

func (m *MemMeta) CreateSandboxExecution(_ cx, e domain.SandboxExecution) (domain.SandboxExecution, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.SandboxExecutions == nil {
		m.SandboxExecutions = map[string]domain.SandboxExecution{}
	}
	if e.Atespace == "" {
		e.Atespace = "default"
	}
	if e.IdempotencyKey != "" {
		for _, prev := range m.SandboxExecutions {
			if prev.Atespace == e.Atespace && prev.CallerID == e.CallerID && prev.EndUserID == e.EndUserID && prev.IdempotencyKey == e.IdempotencyKey {
				return domain.SandboxExecution{}, fmt.Errorf("%w: duplicate idempotency_key", domain.ErrConflict)
			}
		}
	}
	now := time.Now().UTC()
	e.CreatedAt, e.UpdatedAt = now, now
	e.Command = slices.Clone(e.Command)
	e.Artifacts = slices.Clone(e.Artifacts)
	m.SandboxExecutions[e.ExecID] = e
	return e, nil
}

func (m *MemMeta) GetSandboxExecution(_ cx, execID string) (*domain.SandboxExecution, error) {
	return gGet(&m.Mu, m.SandboxExecutions, execID)
}

func (m *MemMeta) GetSandboxExecutionByIdempotencyKey(_ cx, ns, callerID, endUserID, key string) (*domain.SandboxExecution, error) {
	if key == "" {
		return nil, nil
	}
	if ns == "" {
		ns = "default"
	}
	return gFind(&m.Mu, m.SandboxExecutions, func(e domain.SandboxExecution) bool {
		return e.Atespace == ns && e.CallerID == callerID && e.EndUserID == endUserID && e.IdempotencyKey == key
	})
}

func (m *MemMeta) ListSandboxExecutions(_ cx, ns, callerID, endUserID string, limit int) ([]domain.SandboxExecution, error) {
	if ns == "" {
		ns = "default"
	}
	list, _ := gList(&m.Mu, m.SandboxExecutions, func(e domain.SandboxExecution) bool {
		return e.Atespace == ns && (callerID == "" || e.CallerID == callerID) && (endUserID == "*" || e.EndUserID == endUserID)
	})
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	if limit <= 0 {
		limit = 30
	} else if limit > 200 {
		limit = 200
	}
	if len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

func (m *MemMeta) UpdateSandboxExecution(_ cx, e domain.SandboxExecution) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.SandboxExecutions == nil {
		m.SandboxExecutions = map[string]domain.SandboxExecution{}
	}
	if prev, ok := m.SandboxExecutions[e.ExecID]; ok {
		e.CreatedAt = prev.CreatedAt
		if len(e.Command) == 0 {
			e.Command = prev.Command
		}
	}
	e.UpdatedAt = time.Now().UTC()
	e.Artifacts = slices.Clone(e.Artifacts)
	m.SandboxExecutions[e.ExecID] = e
	return nil
}

func (m *MemMeta) EnsureStorageSpace(_ cx, sp domain.StorageSpace) (domain.StorageSpace, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.StorageSpaces == nil {
		m.StorageSpaces = map[string]domain.StorageSpace{}
	}
	if sp.Atespace == "" {
		sp.Atespace = "default"
	}
	if existing, ok := m.StorageSpaces[sp.StorageID]; ok {
		return existing, nil
	}
	now := time.Now().UTC()
	sp.CreatedAt, sp.UpdatedAt = now, now
	m.StorageSpaces[sp.StorageID] = sp
	return sp, nil
}

func (m *MemMeta) GetStorageSpace(_ cx, storageID string) (*domain.StorageSpace, error) {
	return gGet(&m.Mu, m.StorageSpaces, storageID)
}

func (m *MemMeta) ListStorageSpaces(_ cx, ns, callerID, endUserID string, limit int) ([]domain.StorageSpace, error) {
	if ns == "" {
		ns = "default"
	}
	list, _ := gList(&m.Mu, m.StorageSpaces, func(sp domain.StorageSpace) bool {
		return sp.Atespace == ns && (callerID == "" || sp.CallerID == callerID) && (endUserID == "*" || sp.EndUserID == endUserID)
	})
	sort.Slice(list, func(i, j int) bool { return list[i].UpdatedAt.After(list[j].UpdatedAt) })
	if limit <= 0 {
		limit = 50
	} else if limit > 200 {
		limit = 200
	}
	if len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

func (m *MemMeta) AcquireStorageWriteLock(_ cx, storageID, owner string, ttl time.Duration) (domain.StorageSpace, bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	sp, ok := m.StorageSpaces[storageID]
	if !ok || sp.RecoveryState != "" {
		return domain.StorageSpace{}, false, nil
	}
	now := time.Now().UTC()
	if sp.WriterOwner != "" && sp.WriterOwner != owner && sp.WriterExpiresAt != nil && sp.WriterExpiresAt.After(now) {
		return domain.StorageSpace{}, false, nil
	}
	exp := now.Add(ttl)
	sp.WriterOwner = owner
	sp.WriterExpiresAt = &exp
	sp.LeaseGen++
	sp.UpdatedAt = now
	m.StorageSpaces[storageID] = sp
	return sp, true, nil
}

func (m *MemMeta) ReleaseStorageWriteLock(_ cx, storageID, owner string, leaseGen int64) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if sp, ok := m.StorageSpaces[storageID]; ok && sp.WriterOwner == owner && sp.LeaseGen == leaseGen {
		sp.WriterOwner = ""
		sp.WriterExpiresAt = nil
		sp.UpdatedAt = time.Now().UTC()
		m.StorageSpaces[storageID] = sp
	}
	return nil
}

func (m *MemMeta) SetStorageRecoveryState(_ cx, storageID, state, sandboxTask, errMsg string) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if sp, ok := m.StorageSpaces[storageID]; ok {
		sp.RecoveryState = state
		sp.RecoverySandboxTask = sandboxTask
		sp.RecoveryError = errMsg
		if state != "" {
			sp.WarmSandboxTask = ""
			sp.WarmTemplateHash = ""
			sp.WarmVersion = 0
			sp.WarmLastUsedAt = nil
		}
		sp.UpdatedAt = time.Now().UTC()
		m.StorageSpaces[storageID] = sp
	}
	return nil
}

func (m *MemMeta) UpdateStorageWarmSandbox(_ cx, storageID, sandboxTask, templateHash string, version int64, lastUsed *time.Time) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if sp, ok := m.StorageSpaces[storageID]; ok {
		sp.WarmSandboxTask = sandboxTask
		sp.WarmTemplateHash = templateHash
		sp.WarmVersion = version
		sp.WarmLastUsedAt = lastUsed
		sp.UpdatedAt = time.Now().UTC()
		m.StorageSpaces[storageID] = sp
	}
	return nil
}

func (m *MemMeta) ClaimIdleWarmStorageSandbox(_ cx, storageID, expectedTask string, idleBefore time.Time) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	sp, ok := m.StorageSpaces[storageID]
	now := time.Now().UTC()
	if !ok || sp.WarmSandboxTask != expectedTask || sp.RecoveryState != "" || sp.WarmLastUsedAt == nil || !sp.WarmLastUsedAt.Before(idleBefore) {
		return false, nil
	}
	if sp.WriterOwner != "" && sp.WriterExpiresAt != nil && sp.WriterExpiresAt.After(now) {
		return false, nil
	}
	sp.WarmSandboxTask, sp.WarmTemplateHash, sp.WarmVersion, sp.WarmLastUsedAt = "", "", 0, nil
	sp.UpdatedAt = now
	m.StorageSpaces[storageID] = sp
	return true, nil
}

func (m *MemMeta) ListIdleWarmStorageSandboxes(_ cx, idleBefore time.Time, limit int) ([]domain.StorageSpace, error) {
	now := time.Now().UTC()
	list, _ := gList(&m.Mu, m.StorageSpaces, func(sp domain.StorageSpace) bool {
		if sp.WarmSandboxTask == "" || sp.RecoveryState != "" || sp.WarmLastUsedAt == nil || !sp.WarmLastUsedAt.Before(idleBefore) {
			return false
		}
		if sp.WriterOwner != "" && sp.WriterExpiresAt != nil && sp.WriterExpiresAt.After(now) {
			return false
		}
		return true
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

func (m *MemMeta) CommitStorageVersion(_ cx, storageID, owner string, expectedLeaseGen, baseVersion int64, manifestKey, sourceExecID string, entries []domain.StorageEntry, releaseLock bool) (domain.StorageVersion, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	sp, ok := m.StorageSpaces[storageID]
	if !ok {
		return domain.StorageVersion{}, fmt.Errorf("%w: storage space not found", domain.ErrNotFound)
	}
	if sp.RecoveryState != "" {
		return domain.StorageVersion{}, fmt.Errorf("%w: storage space in recovery state %s", domain.ErrConflict, sp.RecoveryState)
	}
	now := time.Now().UTC()
	if sp.WriterOwner != owner || sp.LeaseGen != expectedLeaseGen || (sp.WriterExpiresAt != nil && sp.WriterExpiresAt.Before(now)) {
		return domain.StorageVersion{}, fmt.Errorf("%w: storage write lease mismatch or expired", domain.ErrConflict)
	}
	if sp.HeadVersion != baseVersion {
		return domain.StorageVersion{}, fmt.Errorf("%w: storage base version %d != head %d", domain.ErrConflict, baseVersion, sp.HeadVersion)
	}
	nextVer := baseVersion + 1
	var totalBytes int64
	cpEntries := make([]domain.StorageEntry, 0, len(entries))
	for _, e := range entries {
		totalBytes += e.Size
		e.StorageID = storageID
		e.Version = nextVer
		if e.Mode <= 0 {
			e.Mode = 0o644
		}
		e.UpdatedAt = now
		cpEntries = append(cpEntries, e)
	}
	ver := domain.StorageVersion{
		StorageID:     storageID,
		Version:       nextVer,
		ParentVersion: baseVersion,
		ManifestKey:   manifestKey,
		SourceExecID:  sourceExecID,
		TotalBytes:    totalBytes,
		FileCount:     len(cpEntries),
		CreatedAt:     now,
	}
	if m.StorageVersions == nil {
		m.StorageVersions = map[string][]domain.StorageVersion{}
	}
	if m.StorageEntries == nil {
		m.StorageEntries = map[string][]domain.StorageEntry{}
	}
	m.StorageVersions[storageID] = append(m.StorageVersions[storageID], ver)
	m.StorageEntries[fmt.Sprintf("%s:%d", storageID, nextVer)] = cpEntries
	sp.HeadVersion = nextVer
	sp.TotalBytes = totalBytes
	sp.FileCount = len(cpEntries)
	sp.UpdatedAt = now
	if releaseLock {
		sp.WriterOwner = ""
		sp.WriterExpiresAt = nil
	}
	m.StorageSpaces[storageID] = sp
	return ver, nil
}

func (m *MemMeta) ListStorageEntries(_ cx, storageID string, version int64, prefix string, limit int) ([]domain.StorageEntry, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	raw := m.StorageEntries[fmt.Sprintf("%s:%d", storageID, version)]
	pfx := strings.TrimSuffix(strings.TrimLeft(strings.TrimSpace(prefix), "/"), "/")
	out := make([]domain.StorageEntry, 0, len(raw))
	for _, e := range raw {
		if pfx == "" || e.Path == pfx || strings.HasPrefix(e.Path, pfx+"/") {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemMeta) ListAllStorageEntries(ctx cx, storageID string, version int64) ([]domain.StorageEntry, error) {
	return m.ListStorageEntries(ctx, storageID, version, "", 0)
}

func (m *MemMeta) GetStorageEntry(_ cx, storageID string, version int64, relPath string) (*domain.StorageEntry, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	for _, e := range m.StorageEntries[fmt.Sprintf("%s:%d", storageID, version)] {
		if e.Path == relPath {
			cp := e
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *MemMeta) HasStorageBlobAtVersion(_ cx, storageID string, version int64, sha string) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	for _, e := range m.StorageEntries[fmt.Sprintf("%s:%d", storageID, version)] {
		if strings.EqualFold(e.SHA256, sha) {
			return true, nil
		}
	}
	return false, nil
}

func (m *MemMeta) GetStorageVersion(_ cx, storageID string, version int64) (*domain.StorageVersion, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	for _, v := range m.StorageVersions[storageID] {
		if v.Version == version {
			cp := v
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *MemMeta) ListStorageVersions(_ cx, storageID string, limit int) ([]domain.StorageVersion, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	raw := slices.Clone(m.StorageVersions[storageID])
	sort.Slice(raw, func(i, j int) bool { return raw[i].Version > raw[j].Version })
	if limit > 0 && len(raw) > limit {
		raw = raw[:limit]
	}
	return raw, nil
}

func (m *MemMeta) GetSandboxPolicy(_ cx, ns string) (*domain.SandboxPolicyRecord, error) {
	if ns == "" {
		ns = "default"
	}
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if p, ok := m.SandboxPolicies[ns]; ok {
		cp := p
		if p.DefaultWarmPoolSize != nil {
			v := *p.DefaultWarmPoolSize
			cp.DefaultWarmPoolSize = &v
		}
		return &cp, nil
	}
	return nil, nil
}

func (m *MemMeta) ListSandboxPolicies(_ cx) ([]domain.SandboxPolicyRecord, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	out := make([]domain.SandboxPolicyRecord, 0, len(m.SandboxPolicies))
	for _, p := range m.SandboxPolicies {
		cp := p
		if p.DefaultWarmPoolSize != nil {
			v := *p.DefaultWarmPoolSize
			cp.DefaultWarmPoolSize = &v
		}
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Atespace < out[j].Atespace })
	return out, nil
}

func (m *MemMeta) UpsertSandboxPolicy(_ cx, p domain.SandboxPolicyRecord) (domain.SandboxPolicyRecord, error) {
	if p.Atespace == "" {
		p.Atespace = "default"
	}
	p.UpdatedAt = time.Now().UTC()
	cp := p
	if p.DefaultWarmPoolSize != nil {
		v := *p.DefaultWarmPoolSize
		cp.DefaultWarmPoolSize = &v
	}
	m.Mu.Lock()
	if m.SandboxPolicies == nil {
		m.SandboxPolicies = map[string]domain.SandboxPolicyRecord{}
	}
	m.SandboxPolicies[p.Atespace] = cp
	m.Mu.Unlock()
	return cp, nil
}

func (m *MemMeta) DeleteSandboxPolicy(_ cx, ns string) error {
	if ns == "" {
		ns = "default"
	}
	return gDelV(&m.Mu, m.SandboxPolicies, ns)
}
