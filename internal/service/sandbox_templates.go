package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/workspace"
)

var sandboxTemplateNameRegexp = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,40}$`)

type sandboxTemplateStore interface {
	ListSandboxTemplates(ctx context.Context, atespace string) ([]domain.SandboxTemplate, error)
	GetSandboxTemplate(ctx context.Context, atespace, name string) (*domain.SandboxTemplate, error)
	UpsertSandboxTemplate(ctx context.Context, t domain.SandboxTemplate) (domain.SandboxTemplate, error)
	DeleteSandboxTemplate(ctx context.Context, atespace, name string) (bool, error)
}

type sandboxExecutionStore interface {
	CreateSandboxExecution(ctx context.Context, e domain.SandboxExecution) (domain.SandboxExecution, error)
	GetSandboxExecution(ctx context.Context, execID string) (*domain.SandboxExecution, error)
	GetSandboxExecutionByIdempotencyKey(ctx context.Context, atespace, callerID, endUserID, key string) (*domain.SandboxExecution, error)
	ListSandboxExecutions(ctx context.Context, atespace, callerID, endUserID string, limit int) ([]domain.SandboxExecution, error)
	UpdateSandboxExecution(ctx context.Context, e domain.SandboxExecution) error
}

type storageSpaceStore interface {
	EnsureStorageSpace(ctx context.Context, sp domain.StorageSpace) (domain.StorageSpace, error)
	GetStorageSpace(ctx context.Context, storageID string) (*domain.StorageSpace, error)
	ListStorageSpaces(ctx context.Context, atespace, callerID, endUserID string, limit int) ([]domain.StorageSpace, error)
	AcquireStorageWriteLock(ctx context.Context, storageID, owner string, ttl time.Duration) (domain.StorageSpace, bool, error)
	ReleaseStorageWriteLock(ctx context.Context, storageID, owner string, leaseGen int64) error
	SetStorageRecoveryState(ctx context.Context, storageID, state, sandboxTask, errMsg string) error
	UpdateStorageWarmSandbox(ctx context.Context, storageID, sandboxTask, templateHash string, version int64, lastUsed *time.Time) error
	ClaimIdleWarmStorageSandbox(ctx context.Context, storageID, expectedTask string, idleBefore time.Time) (bool, error)
	ListIdleWarmStorageSandboxes(ctx context.Context, idleBefore time.Time, limit int) ([]domain.StorageSpace, error)
	CommitStorageVersion(ctx context.Context, storageID, owner string, expectedLeaseGen, baseVersion int64, manifestKey, sourceExecID string, entries []domain.StorageEntry, releaseLock bool) (domain.StorageVersion, error)
	ListStorageEntries(ctx context.Context, storageID string, version int64, prefix string, limit int) ([]domain.StorageEntry, error)
	ListAllStorageEntries(ctx context.Context, storageID string, version int64) ([]domain.StorageEntry, error)
	GetStorageEntry(ctx context.Context, storageID string, version int64, relPath string) (*domain.StorageEntry, error)
	HasStorageBlobAtVersion(ctx context.Context, storageID string, version int64, sha string) (bool, error)
	GetStorageVersion(ctx context.Context, storageID string, version int64) (*domain.StorageVersion, error)
	ListStorageVersions(ctx context.Context, storageID string, limit int) ([]domain.StorageVersion, error)
}

type boundStorageSandboxStore interface {
	ListBoundStorageSandboxes(ctx context.Context, atespace string) ([]domain.StorageSpace, error)
	ClearStorageSandboxBindingByTask(ctx context.Context, atespace, sandboxTask string) error
}

type activeSandboxExecTaskStore interface {
	ListActiveSandboxExecutionTasks(ctx context.Context, atespace string) ([]string, error)
}

type fencedStorageLeaseStore interface {
	RenewStorageWriteLock(ctx context.Context, storageID, owner string, leaseGen int64, ttl time.Duration) (bool, error)
	SetStorageRecoveryStateFenced(ctx context.Context, storageID, owner string, expectedLeaseGen int64, state, sandboxTask, errMsg string) (bool, error)
	UpdateStorageWarmSandboxFenced(ctx context.Context, storageID, owner string, expectedLeaseGen int64, sandboxTask, templateHash string, version int64, lastUsed *time.Time) (bool, error)
}

func (s *HubService) sandboxTemplateStore() (sandboxTemplateStore, bool) {
	if s.meta == nil {
		return nil, false
	}
	st, ok := s.meta.(sandboxTemplateStore)
	return st, ok
}

func (s *HubService) sandboxExecutionStore() (sandboxExecutionStore, bool) {
	if s.meta == nil {
		return nil, false
	}
	st, ok := s.meta.(sandboxExecutionStore)
	return st, ok
}

func (s *HubService) storageSpaceStore() (storageSpaceStore, bool) {
	if s.meta == nil {
		return nil, false
	}
	st, ok := s.meta.(storageSpaceStore)
	return st, ok
}

type resolvedSandboxSpec struct {
	Name              string
	Image             string
	CPU               string
	Memory            string
	Gateway           string
	StartupScript     string
	TemplateEnv       map[string]string
	ExecEnv           map[string]string
	DefaultTimeoutSec int
	MaxTimeoutSec     int
	WarmPoolSize      int
	Hash              string
	MatchesDefault    bool
}

func maskTemplateForCaller(ctx context.Context, s *HubService, ns string, t domain.SandboxTemplate) domain.SandboxTemplate {
	if !s.AuthEnabled() || domain.IsAdmin(ctx) || s.RequireTenantAccess(ctx, ns, "developer") == nil {
		return t
	}
	t.StartupScript = ""
	t.EnvProfileIDs = nil
	t.OwnerID = ""
	return t
}

func (s *HubService) canMutateSandboxTemplate(ctx context.Context, ns string, existing *domain.SandboxTemplate) error {
	if existing == nil || !s.AuthEnabled() {
		return nil
	}
	if domain.IsAdmin(ctx) {
		return nil
	}
	if existing.IsShared || !strings.EqualFold(existing.Atespace, ns) {
		return errForbid("仅平台管理员可修改或删除共享运行模板")
	}
	callerID, _ := callerScopeOf(ctx)
	if existing.OwnerID != "" && existing.OwnerID != callerID && s.RequireTenantAccess(ctx, ns, "admin") != nil {
		return errForbid("无权修改或删除其他成员创建的运行模板")
	}
	return nil
}

func (s *HubService) ListSandboxTemplates(ctx context.Context, atespace string) ([]domain.SandboxTemplate, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) ([]domain.SandboxTemplate, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return nil, err
		}
		st, ok := s.sandboxTemplateStore()
		if !ok {
			return []domain.SandboxTemplate{}, nil
		}
		items, err := st.ListSandboxTemplates(ctx, ns)
		if err != nil {
			return nil, errUp(err)
		}
		for i := range items {
			items[i] = maskTemplateForCaller(ctx, s, ns, items[i])
		}
		return nonNil(items), nil
	})
}

func (s *HubService) GetSandboxTemplate(ctx context.Context, atespace, name string) (domain.SandboxTemplate, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (domain.SandboxTemplate, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return domain.SandboxTemplate{}, err
		}
		clean := strings.TrimSpace(name)
		if clean == "" {
			return domain.SandboxTemplate{}, errInvalid("模板名称不能为空")
		}
		st, ok := s.sandboxTemplateStore()
		if !ok {
			return domain.SandboxTemplate{}, errNotFound("模板 %q 不存在", clean)
		}
		tpl, err := st.GetSandboxTemplate(ctx, ns, clean)
		if err != nil {
			return domain.SandboxTemplate{}, errUp(err)
		}
		if tpl == nil {
			return domain.SandboxTemplate{}, errNotFound("模板 %q 不存在", clean)
		}
		return maskTemplateForCaller(ctx, s, ns, *tpl), nil
	})
}

func (s *HubService) UpsertSandboxTemplate(ctx context.Context, atespace string, req domain.UpsertSandboxTemplateRequest) (domain.SandboxTemplate, error) {
	if domain.EndUserIDFrom(ctx) != "" {
		return domain.SandboxTemplate{}, errForbid("终端用户上下文无权修改运行模板")
	}
	return withTenant(ctx, s, atespace, "developer", true, func(ns string) (domain.SandboxTemplate, error) {
		name := strings.ToLower(strings.TrimSpace(req.Name))
		if name == "default" {
			return domain.SandboxTemplate{}, errInvalid("模板名称 default 为系统保留名称")
		}
		if !sandboxTemplateNameRegexp.MatchString(name) {
			return domain.SandboxTemplate{}, errInvalid("模板名称仅支持小写字母、数字、下划线和连字符，长度 2 到 41 位")
		}
		st, ok := s.sandboxTemplateStore()
		if !ok {
			return domain.SandboxTemplate{}, errUnavail("元数据存储未启用")
		}
		var existing *domain.SandboxTemplate
		if prev, err := st.GetSandboxTemplate(ctx, ns, name); err != nil {
			return domain.SandboxTemplate{}, errUp(err)
		} else if prev != nil && strings.EqualFold(prev.Atespace, ns) {
			if err := s.canMutateSandboxTemplate(ctx, ns, prev); err != nil {
				return domain.SandboxTemplate{}, err
			}
			existing = prev
		}
		reqCPU, reqMem := strings.TrimSpace(req.CPU), strings.TrimSpace(req.Memory)
		if err := workspace.ValidateResourceLimits(reqCPU, reqMem); err != nil {
			return domain.SandboxTemplate{}, err
		}
		img := strings.TrimSpace(req.Image)
		resolvedImg := img
		if img != "" {
			if _, perr := parseImageRef(img); perr != nil {
				return domain.SandboxTemplate{}, errInvalid("镜像地址格式不合法: %v", perr)
			}
			if r, err := s.resolveImageRef(ctx, img); err == nil && r != "" {
				resolvedImg = r
			}
		}
		defTimeout := min(cmp.Or(max(req.DefaultTimeoutSec, 0), defaultShellToolTimeoutSec), maxShellToolTimeoutSec)
		maxTimeout := min(cmp.Or(max(req.MaxTimeoutSec, 0), maxShellToolTimeoutSec), maxShellToolTimeoutSec)
		if defTimeout > maxTimeout {
			defTimeout = maxTimeout
		}
		isShared := req.IsShared && (!s.AuthEnabled() || domain.IsAdmin(ctx))
		ownerID, _ := callerScopeOf(ctx)
		idHex, rerr := randomHexBytes(6)
		if rerr != nil {
			return domain.SandboxTemplate{}, errUp(rerr)
		}
		saved, err := st.UpsertSandboxTemplate(ctx, domain.SandboxTemplate{
			ID:                "sbt-" + idHex,
			Atespace:          ns,
			Name:              name,
			Description:       strings.TrimSpace(req.Description),
			Image:             img,
			ResolvedImage:     resolvedImg,
			CPU:               reqCPU,
			Memory:            reqMem,
			GatewayName:       strings.TrimSpace(req.GatewayName),
			EnvProfileIDs:     dedupeTrimStrings(req.EnvProfileIDs),
			StartupScript:     strings.TrimSpace(req.StartupScript),
			DefaultTimeoutSec: defTimeout,
			MaxTimeoutSec:     maxTimeout,
			WarmPoolSize:      min(max(req.WarmPoolSize, 0), 16),
			IsShared:          isShared,
			OwnerID:           ownerID,
		})
		if err != nil {
			return domain.SandboxTemplate{}, errUp(err)
		}
		s.RecordAudit(ctx, ns, "sandbox_template.upsert", "sandbox_template", saved.Name, "ok", map[string]any{"image": saved.ResolvedImage})
		if nextSpec, serr := s.resolveSandboxSpecFromTemplate(ctx, ns, &saved, nil); serr == nil {
			if existing != nil && existing.WarmPoolSize > 0 {
				if prevSpec, perr := s.resolveSandboxSpecFromTemplate(ctx, ns, existing, nil); perr == nil && !prevSpec.MatchesDefault {
					if prevSpec.Hash != nextSpec.Hash || saved.WarmPoolSize <= 0 {
						s.drainWarmPoolAsync(ns, s.warmPoolKeyForSpec(ns, prevSpec))
					}
				}
			}
			if saved.WarmPoolSize > 0 && !nextSpec.MatchesDefault {
				s.replenishTemplateWarmPoolAsync(ns, nextSpec)
			}
		}
		return saved, nil
	})
}

func (s *HubService) DeleteSandboxTemplate(ctx context.Context, atespace, name string) error {
	if domain.EndUserIDFrom(ctx) != "" {
		return errForbid("终端用户上下文无权删除运行模板")
	}
	_, err := withTenant(ctx, s, atespace, "developer", true, func(ns string) (struct{}, error) {
		clean := strings.ToLower(strings.TrimSpace(name))
		if clean == "" {
			return struct{}{}, errInvalid("模板名称不能为空")
		}
		st, ok := s.sandboxTemplateStore()
		if !ok {
			return struct{}{}, errUnavail("元数据存储未启用")
		}
		existing, gerr := st.GetSandboxTemplate(ctx, ns, clean)
		if gerr != nil {
			return struct{}{}, errUp(gerr)
		}
		if existing == nil || !strings.EqualFold(existing.Atespace, ns) {
			return struct{}{}, errNotFound("模板不存在")
		}
		if err := s.canMutateSandboxTemplate(ctx, ns, existing); err != nil {
			return struct{}{}, err
		}
		deleted, derr := st.DeleteSandboxTemplate(ctx, ns, clean)
		return struct{}{}, deleteChecked(deleted, derr, "模板不存在", func() {
			s.RecordAudit(ctx, ns, "sandbox_template.delete", "sandbox_template", clean, "ok", nil)
			if existing.WarmPoolSize > 0 {
				if oldSpec, oerr := s.resolveSandboxSpecFromTemplate(ctx, ns, existing, nil); oerr == nil && !oldSpec.MatchesDefault {
					s.drainWarmPoolAsync(ns, s.warmPoolKeyForSpec(ns, oldSpec))
				}
			}
		})
	})
	return err
}

func (s *HubService) resolveSandboxSpec(ctx context.Context, ns, templateName string, extraEnv map[string]string) (resolvedSandboxSpec, error) {
	tplName := strings.ToLower(strings.TrimSpace(templateName))
	var tpl *domain.SandboxTemplate
	if tplName != "" && tplName != "default" {
		st, ok := s.sandboxTemplateStore()
		if !ok {
			return resolvedSandboxSpec{}, errNotFound("运行模板 %q 不存在", tplName)
		}
		found, err := st.GetSandboxTemplate(ctx, ns, tplName)
		if err != nil {
			return resolvedSandboxSpec{}, errUp(err)
		}
		if found == nil {
			return resolvedSandboxSpec{}, errNotFound("运行模板 %q 不存在", tplName)
		}
		tpl = found
	}
	return s.resolveSandboxSpecFromTemplate(ctx, ns, tpl, extraEnv)
}

func (s *HubService) resolveSandboxSpecFromTemplate(ctx context.Context, ns string, tpl *domain.SandboxTemplate, extraEnv map[string]string) (resolvedSandboxSpec, error) {
	tplName := "default"
	if tpl != nil && strings.TrimSpace(tpl.Name) != "" {
		tplName = strings.ToLower(strings.TrimSpace(tpl.Name))
	}
	spec := resolvedSandboxSpec{
		Name:              tplName,
		Image:             s.cfg.DefaultImage,
		CPU:               s.defaultTaskCPU(),
		Memory:            s.defaultTaskMemory(),
		Gateway:           s.DefaultGatewayName(),
		DefaultTimeoutSec: defaultShellToolTimeoutSec,
		MaxTimeoutSec:     maxShellToolTimeoutSec,
		TemplateEnv:       map[string]string{},
		ExecEnv:           map[string]string{},
	}
	var envProfileIDs []string
	if tpl != nil {
		spec.Image = cmp.Or(strings.TrimSpace(tpl.ResolvedImage), strings.TrimSpace(tpl.Image), spec.Image)
		spec.CPU = cmp.Or(strings.TrimSpace(tpl.CPU), spec.CPU)
		spec.Memory = cmp.Or(strings.TrimSpace(tpl.Memory), spec.Memory)
		spec.Gateway = cmp.Or(strings.TrimSpace(tpl.GatewayName), spec.Gateway)
		spec.StartupScript = strings.TrimSpace(tpl.StartupScript)
		spec.DefaultTimeoutSec = cmp.Or(tpl.DefaultTimeoutSec, spec.DefaultTimeoutSec)
		spec.MaxTimeoutSec = cmp.Or(tpl.MaxTimeoutSec, spec.MaxTimeoutSec)
		spec.WarmPoolSize = tpl.WarmPoolSize
		envProfileIDs = tpl.EnvProfileIDs
	}
	rawImage := spec.Image
	if len(envProfileIDs) > 0 && s.meta != nil {
		visible, verr := s.meta.ListEnvProfiles(ctx, ns)
		if verr != nil {
			return resolvedSandboxSpec{}, errUp(verr)
		}
		byID := make(map[string]domain.EnvProfile, len(visible))
		for _, p := range visible {
			byID[p.ID] = p
		}
		for _, pid := range envProfileIDs {
			if p, exists := byID[pid]; exists && p.Enabled {
				for _, e := range p.Entries {
					if !isReservedSystemEnvKey(e.Key) {
						spec.TemplateEnv[e.Key] = e.Value
						spec.ExecEnv[e.Key] = e.Value
					}
				}
			}
		}
	}
	for k, v := range extraEnv {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		if !envVarKeyRegexp.MatchString(key) || isReservedSystemEnvKey(key) {
			return resolvedSandboxSpec{}, errInvalid("环境变量 %q 不合法或为系统保留键", key)
		}
		spec.ExecEnv[key] = v
	}
	spec.Hash = computeSandboxSpecHash(spec.Image, spec.Gateway, spec.CPU, spec.Memory, spec.StartupScript, spec.TemplateEnv)
	spec.MatchesDefault = (rawImage == s.cfg.DefaultImage || spec.Image == s.cfg.DefaultImage) &&
		spec.Gateway == s.DefaultGatewayName() &&
		spec.CPU == s.defaultTaskCPU() &&
		spec.Memory == s.defaultTaskMemory() &&
		spec.StartupScript == "" &&
		len(spec.TemplateEnv) == 0
	return spec, nil
}

func computeSandboxSpecHash(image, gateway, cpu, memory, startupScript string, templateEnv map[string]string) string {
	h := sha256.New()
	writePart := func(s string) {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	writePart(image)
	writePart(gateway)
	writePart(cpu)
	writePart(memory)
	writePart(startupScript)
	for _, k := range slices.Sorted(maps.Keys(templateEnv)) {
		writePart(k + "=" + templateEnv[k])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
