package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	maxMemoryContentBytes   = 512 * 1024
	maxSessionMemoryCount   = 16
	maxSessionMemoryPayload = 256 * 1024
	dreamChunkBudgetChars   = 36000
	dreamMaxChunks          = 12
	dreamMaxConcurrent      = 3
	sessionSecretSentinel   = "********"
)

type (
	memoryStore interface {
		ListMemories(ctx context.Context, tenantID, endUserID string) ([]domain.Memory, error)
		GetMemory(ctx context.Context, id string) (*domain.Memory, error)
		ListMemorySlugs(ctx context.Context, tenantID, excludeID string) ([]string, error)
		GetMemoryMounts(ctx context.Context, ids []string) (map[string]domain.MemoryMount, error)
		ReadMemoryBodies(ctx context.Context, keys []string) (map[string]string, error)
		UpsertMemoryCAS(ctx context.Context, m domain.Memory, expectedVersion int64, changeNote, updatedBy string) (domain.Memory, error)
		DeleteMemory(ctx context.Context, id string) (bool, error)
		ListMemoryVersions(ctx context.Context, memoryID string, limit int) ([]domain.MemoryVersion, error)
		GetMemoryVersion(ctx context.Context, memoryID string, version int64) (*domain.MemoryVersion, error)
		CreateDreamJob(ctx context.Context, j domain.MemoryDreamJob) error
		GetDreamJob(ctx context.Context, id string) (*domain.MemoryDreamJob, error)
		ListDreamJobs(ctx context.Context, tenantID, endUserID string, limit int) ([]domain.MemoryDreamJob, error)
		ClaimDueDreamJobs(ctx context.Context, limit int) ([]domain.MemoryDreamJob, error)
		RecoverStaleDreamJobs(ctx context.Context, staleBefore time.Time) (int64, error)
		FinishDreamJob(ctx context.Context, j domain.MemoryDreamJob) error
	}
	sessionConfigStore interface {
		GetSessionConfig(ctx context.Context, atespace, taskName, sessionID string) (*domain.SessionConfig, error)
		UpsertSessionConfig(ctx context.Context, atespace, taskName, sessionID string, cfg domain.SessionConfig) error
	}
	sessionCompactionStore interface {
		SaveSessionCompaction(ctx context.Context, atespace, taskName, sessionID, summary string, compactedBefore time.Time) error
		ClearSessionCompaction(ctx context.Context, atespace, taskName, sessionID string) error
	}
	dreamLLMResult struct {
		Content      string
		InputTokens  int64
		OutputTokens int64
	}
	dreamLLMFunc func(ctx context.Context, mc domain.ModelConfig, systemPrompt, userPrompt string) (dreamLLMResult, error)
)

func (s *HubService) memoryStore() (memoryStore, error) {
	if s.meta == nil {
		return nil, errUnavail("记忆功能需要 PostgreSQL 存储支持")
	}
	ms, ok := s.meta.(memoryStore)
	if !ok {
		return nil, errUnavail("当前元数据存储不支持记忆功能")
	}
	return ms, nil
}

func (s *HubService) canViewMemory(ctx context.Context, m domain.Memory) bool {
	if m.EndUserID != "" && m.EndUserID != domain.EndUserIDFrom(ctx) {
		return false
	}
	if m.IsShared {
		return true
	}
	resTenant := defaultStr(m.TenantID, s.cfg.DefaultAtespace)
	if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(resTenant, activeNS) {
		return false
	}
	if domain.IsAdmin(ctx) && domain.EndUserIDFrom(ctx) == "" {
		return true
	}
	return strings.EqualFold(resTenant, s.activeTenantOf(ctx, "")) && s.RequireTenantAccess(ctx, resTenant, "caller") == nil
}

func (s *HubService) canEditMemory(ctx context.Context, m domain.Memory) bool {
	// A caller acting for an end user can consume team knowledge but cannot publish into it.
	if m.EndUserID != domain.EndUserIDFrom(ctx) {
		return false
	}
	resTenant := defaultStr(m.TenantID, s.cfg.DefaultAtespace)
	if !m.IsShared {
		if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(resTenant, activeNS) {
			return false
		}
	}
	if domain.IsAdmin(ctx) && m.EndUserID == "" {
		return true
	}
	if m.IsShared {
		return false
	}
	return m.TenantID != "" && strings.EqualFold(resTenant, s.activeTenantOf(ctx, "")) && s.RequireTenantAccess(ctx, resTenant, "developer") == nil
}

func canMountMemory(ctx context.Context, ns string, m domain.MemoryMount) bool {
	return (m.EndUserID == "" || m.EndUserID == domain.EndUserIDFrom(ctx)) &&
		(m.IsShared || m.TenantID == ns)
}

func normalizeMemoryCategory(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "preferences", "project", "sop", "uploaded":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "general"
	}
}

func normalizeMemoryInjectMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "inline", "on_demand":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "auto"
	}
}

func extractMarkdownMeta(filename, content string) (title, summary string) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "```") {
			continue
		}
		if title == "" && strings.HasPrefix(line, "#") {
			title = strings.TrimSpace(strings.TrimLeft(line, "#"))
			continue
		}
		if summary == "" && !strings.HasPrefix(line, "#") {
			cleaned := strings.TrimSpace(strings.TrimLeft(line, "-*> "))
			if cleaned != "" {
				summary = clipHeadTail(cleaned, 180)
			}
		}
		if title != "" && summary != "" {
			break
		}
	}
	if title == "" && filename != "" {
		base := filepath.Base(filename)
		title = strings.TrimSuffix(base, filepath.Ext(base))
	}
	return title, summary
}

func (s *HubService) ListMemories(ctx context.Context, atespace string) ([]domain.Memory, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) ([]domain.Memory, error) {
		ms, ok := s.meta.(memoryStore)
		if !ok {
			return []domain.Memory{}, nil
		}
		items, err := wrapUp(ms.ListMemories(ctx, ns, domain.EndUserIDFrom(ctx)))
		if err != nil {
			return nil, err
		}
		return nonNil(items), nil
	})
}

func (s *HubService) GetMemory(ctx context.Context, id string) (*domain.Memory, error) {
	ms, err := s.memoryStore()
	if err != nil {
		return nil, err
	}
	m, err := mustGet(ctx, id, ms.GetMemory, "记忆不存在")
	if err != nil {
		return nil, err
	}
	if !s.canViewMemory(ctx, *m) {
		return nil, errForbid("无权访问该记忆")
	}
	return m, nil
}

func (s *HubService) UpsertMemory(ctx context.Context, req domain.UpsertMemoryRequest) (domain.Memory, error) {
	ms, err := s.memoryStore()
	if err != nil {
		return domain.Memory{}, err
	}
	return withTenant(ctx, s, "", "developer", true, func(ns string) (domain.Memory, error) {
		name := strings.TrimSpace(req.Name)
		content := strings.TrimSpace(req.Content)
		if err := firstErr(
			invalidIf(name == "", "记忆名称不能为空"),
			invalidIf(content == "", "记忆内容不能为空"),
			invalidIf(len(content) > maxMemoryContentBytes, "记忆内容超过大小限制 (最大 512KB)"),
		); err != nil {
			return domain.Memory{}, err
		}
		eu := domain.EndUserIDFrom(ctx)
		if eu != "" && req.IsShared != nil && *req.IsShared {
			return domain.Memory{}, errForbid("个人记忆不能全局共享")
		}
		id := strings.TrimSpace(req.ID)
		var prev domain.Memory
		if id != "" {
			existing, getErr := ms.GetMemory(ctx, id)
			if getErr != nil {
				return domain.Memory{}, errUp(getErr)
			}
			if existing != nil {
				if !s.canEditMemory(ctx, *existing) {
					return domain.Memory{}, errForbid("无权修改该记忆")
				}
				prev = *existing
			}
		} else {
			id = "mem-" + strings.TrimPrefix(NewReqID(), "req-")
		}
		if req.ExpectedVersion < 0 || req.ExpectedVersion > 0 && req.ExpectedVersion != prev.Version {
			return domain.Memory{}, errWrap(domain.ErrConflict, "记忆已修改或删除，请刷新后重试")
		}
		isShared := prev.IsShared
		if req.IsShared != nil {
			isShared = *req.IsShared && domain.IsAdmin(ctx)
		}
		tenantID := preserveResourceTenant(prev.Version == 0, prev.TenantID, ns, s.cfg.DefaultAtespace)
		slug := resolveUniqueMemorySlug(ctx, ms, tenantID, id, defaultStr(req.Slug, prev.Slug), name, id)
		_, autoSummary := extractMarkdownMeta(name, content)
		summary := defaultStr(strings.TrimSpace(req.Summary), defaultStr(strings.TrimSpace(req.Description), autoSummary))
		description := defaultStr(strings.TrimSpace(req.Description), defaultStr(prev.Description, summary))
		category := normalizeMemoryCategory(defaultStr(req.Category, prev.Category))
		injectMode := normalizeMemoryInjectMode(defaultStr(req.InjectMode, prev.InjectMode))
		sources := req.SourceSessions
		if len(prev.SourceSessions) > 0 {
			sources = mergeSourceSessions(prev.SourceSessions, sources)
		}
		ownerID, ownerUsername := domain.OwnerFromContext(ctx)
		if prev.OwnerID != "" {
			ownerID, ownerUsername = prev.OwnerID, prev.OwnerUsername
		}
		_, _, actor := domain.CallerIdentityFrom(ctx)
		changeNote := defaultStr(strings.TrimSpace(req.ChangeNote), pick(prev.Version == 0, "initial", "manual edit"))
		mem := domain.Memory{
			ID: id, TenantID: tenantID, EndUserID: eu, Slug: slug, Name: name, Description: description,
			Summary: summary, Content: content, Category: category, InjectMode: injectMode,
			SourceSessions: sources, IsShared: isShared, OwnerID: ownerID, OwnerUsername: ownerUsername,
			CreatedAt: prev.CreatedAt,
		}
		saved, err := ms.UpsertMemoryCAS(ctx, mem, prev.Version, changeNote, defaultStr(actor, ownerUsername))
		if errors.Is(err, domain.ErrConflict) {
			return domain.Memory{}, errWrap(domain.ErrConflict, "记忆已修改或删除，请刷新后重试")
		}
		if err != nil {
			return domain.Memory{}, errUp(err)
		}
		s.RecordAudit(ctx, ns, "memory.upsert", "memory", saved.ID, "ok", map[string]any{"name": saved.Name, "version": saved.Version, "category": saved.Category})
		return saved, nil
	})
}

func resolveUniqueMemorySlug(ctx context.Context, ms memoryStore, tenantID, excludeID, requestedSlug, name, memID string) string {
	base := sanitizeSlugOptional(requestedSlug, 40)
	if base == "" {
		base = sanitizeSlugOptional(name, 40)
	}
	if base == "" {
		// Non-ASCII names (e.g. pure Chinese) must never collapse onto a shared fallback like "agent".
		sum := sha256.Sum256([]byte(strings.TrimSpace(name) + "|" + memID))
		base = "mem-" + hex.EncodeToString(sum[:4])
	}
	existing, err := ms.ListMemorySlugs(ctx, tenantID, excludeID)
	if err != nil {
		return base
	}
	taken := map[string]bool{}
	for _, slug := range existing {
		taken[strings.ToLower(slug)] = true
	}
	if !taken[strings.ToLower(base)] {
		return base
	}
	suffix := sanitizeSlugOptional(strings.TrimPrefix(memID, "mem-"), 8)
	if suffix == "" {
		sum := sha256.Sum256([]byte(memID + "|" + name))
		suffix = hex.EncodeToString(sum[:3])
	}
	cand := clipStr(base, 39) + "-" + suffix
	for n := 2; taken[strings.ToLower(cand)]; n++ {
		cand = fmt.Sprintf("%s-%s-%d", clipStr(base, 34), suffix, n)
	}
	return cand
}

func (s *HubService) UploadMemoryMarkdown(ctx context.Context, filename, content, category, injectMode string, isShared *bool) (domain.Memory, error) {
	raw := strings.TrimSpace(content)
	if raw == "" {
		return domain.Memory{}, errInvalid("上传的 Markdown 文件内容不能为空")
	}
	if len(raw) > maxMemoryContentBytes {
		return domain.Memory{}, errInvalid("Markdown 文件超过大小限制 (最大 512KB)")
	}
	title, summary := extractMarkdownMeta(filename, raw)
	if title == "" {
		title = "Uploaded Memory"
	}
	slugBase := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	return s.UpsertMemory(ctx, domain.UpsertMemoryRequest{
		Slug:        sanitizeSlugOptional(slugBase, 48),
		Name:        title,
		Description: summary,
		Summary:     summary,
		Content:     raw,
		Category:    defaultStr(category, "uploaded"),
		InjectMode:  defaultStr(injectMode, "auto"),
		ChangeNote:  "uploaded: " + filepath.Base(defaultStr(filename, "memory.md")),
		IsShared:    isShared,
	})
}

func (s *HubService) DeleteMemory(ctx context.Context, id string) error {
	ms, err := s.memoryStore()
	if err != nil {
		return err
	}
	return deleteOwned(ctx, s, id, "记忆不存在", "无权删除该记忆", ms.GetMemory, s.canEditMemory, ms.DeleteMemory, true, func() {
		s.RecordAudit(ctx, s.activeTenantOf(ctx, ""), "memory.delete", "memory", strings.TrimSpace(id), "ok", nil)
	})
}

func (s *HubService) ListMemoryVersions(ctx context.Context, id string, limit int) ([]domain.MemoryVersion, error) {
	ms, err := s.memoryStore()
	if err != nil {
		return nil, err
	}
	if _, err := s.GetMemory(ctx, id); err != nil {
		return nil, err
	}
	items, err := wrapUp(ms.ListMemoryVersions(ctx, strings.TrimSpace(id), limit))
	return nonNil(items), err
}

func (s *HubService) RollbackMemory(ctx context.Context, id string, version int64) (domain.Memory, error) {
	return s.RollbackMemoryAtVersion(ctx, id, version, 0)
}

func (s *HubService) RollbackMemoryAtVersion(ctx context.Context, id string, version, expected int64) (domain.Memory, error) {
	ms, err := s.memoryStore()
	if err != nil {
		return domain.Memory{}, err
	}
	cur, err := mustGet(ctx, id, ms.GetMemory, "记忆不存在")
	if err != nil {
		return domain.Memory{}, err
	}
	if !s.canEditMemory(ctx, *cur) {
		return domain.Memory{}, errForbid("无权回滚该记忆")
	}
	if expected != 0 && cur.Version != expected {
		return domain.Memory{}, domain.ErrConflict
	}
	snap, err := wrapUp(ms.GetMemoryVersion(ctx, cur.ID, version))
	if err != nil {
		return domain.Memory{}, err
	}
	if snap == nil {
		return domain.Memory{}, errNotFound("记忆版本 v%d 不存在", version)
	}
	_, _, actor := domain.CallerIdentityFrom(ctx)
	cur.Name, cur.Description, cur.Summary, cur.Content = snap.Name, snap.Description, snap.Summary, snap.Content
	saved, err := ms.UpsertMemoryCAS(ctx, *cur, cur.Version, fmt.Sprintf("rollback to v%d", version), actor)
	if errors.Is(err, domain.ErrConflict) {
		return domain.Memory{}, err
	}
	err = errUp(err)
	if err == nil {
		s.RecordAudit(ctx, defaultStr(cur.TenantID, s.activeTenantOf(ctx, "")), "memory.rollback", "memory", saved.ID, "ok", map[string]any{"from_version": version, "new_version": saved.Version})
	}
	return saved, err
}

// ReadMountedMemories only accepts opaque, version-specific keys issued on a
// session downlink. A bridge token alone must not grant access by document ID.
func (s *HubService) ReadMountedMemories(ctx context.Context, keys []string) (map[string]string, error) {
	if len(keys) == 0 || len(keys) > maxSessionMemoryCount {
		return nil, errInvalid("无效的记忆读取请求")
	}
	for _, key := range keys {
		if len(key) < 32 || len(key) > 64 {
			return nil, errInvalid("无效的记忆读取凭据")
		}
	}
	ms, err := s.memoryStore()
	if err != nil {
		return nil, err
	}
	bodies, err := ms.ReadMemoryBodies(ctx, keys)
	if err != nil {
		return nil, errUnavail("读取记忆失败")
	}
	for _, key := range keys {
		if bodies[key] == "" || len(bodies[key]) > maxMemoryContentBytes {
			return nil, errNotFound("记忆已更改或失效，请重试")
		}
	}
	return bodies, nil
}
