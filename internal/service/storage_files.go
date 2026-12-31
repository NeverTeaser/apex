package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func (s *HubService) ListStorageSpaces(ctx context.Context, atespace string, limit int) ([]domain.StorageSpace, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) ([]domain.StorageSpace, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return nil, err
		}
		st, ok := s.storageSpaceStore()
		if !ok {
			return []domain.StorageSpace{}, nil
		}
		callerID, endUserID := callerScopeOf(ctx)
		filterCaller, filterEU := callerID, endUserID
		if s.isSandboxOperator(ctx, ns) && endUserID == "" {
			filterCaller, filterEU = "", "*"
		}
		spaces, err := st.ListStorageSpaces(ctx, ns, filterCaller, filterEU, limit)
		if err != nil {
			return nil, errUp(err)
		}
		return nonNil(spaces), nil
	})
}

func (s *HubService) resolveStorageSpaceTarget(
	ctx context.Context, st storageSpaceStore, ns, reqStorageID, reqStorageKey string, ensureSpace bool,
) (string, string, *domain.StorageSpace, error) {
	if cleanID := strings.TrimSpace(reqStorageID); cleanID != "" {
		if domain.EndUserIDFrom(ctx) != "" || !s.isSandboxOperator(ctx, ns) {
			return "", "", nil, errForbid("无权按 storage_id 访问其他调用主体的存储空间")
		}
		if p, ok := domain.AuthPrincipalFrom(ctx); ok && p.AuthType == "api_key" {
			if !domain.PrincipalHasScope(p, "*") && !domain.PrincipalHasScope(p, "manage") && !domain.PrincipalHasScope(p, "sandbox:admin") {
				return "", "", nil, errForbid("按 storage_id 访问存储空间需要 sandbox:admin 权限")
			}
		}
		sp, err := st.GetStorageSpace(ctx, cleanID)
		if err != nil {
			return "", "", nil, errUp(err)
		}
		if sp == nil || !strings.EqualFold(sp.Atespace, ns) {
			return "", "", nil, errNotFound("存储空间不存在")
		}
		return sp.StorageID, sp.StorageKey, sp, nil
	}
	skey, err := normalizeStorageKey(reqStorageKey)
	if err != nil {
		return "", "", nil, err
	}
	callerID, endUserID := callerScopeOf(ctx)
	storageID := DeriveStorageID(ns, callerID, endUserID, skey)
	if ensureSpace {
		sp, err := st.EnsureStorageSpace(ctx, domain.StorageSpace{
			StorageID:  storageID,
			Atespace:   ns,
			CallerID:   callerID,
			EndUserID:  endUserID,
			StorageKey: skey,
		})
		if err != nil {
			return "", "", nil, errUp(err)
		}
		return storageID, skey, &sp, nil
	}
	sp, err := st.GetStorageSpace(ctx, storageID)
	if err != nil {
		return "", "", nil, errUp(err)
	}
	return storageID, skey, sp, nil
}

func (s *HubService) ListStorageFiles(ctx context.Context, atespace string, req domain.StorageListRequest) (domain.StorageListResult, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (domain.StorageListResult, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return domain.StorageListResult{}, err
		}
		st, ok := s.storageSpaceStore()
		if !ok {
			return domain.StorageListResult{}, errUnavail("元数据存储未启用")
		}
		storageID, skey, sp, err := s.resolveStorageSpaceTarget(ctx, st, ns, req.StorageID, req.StorageKey, false)
		if err != nil {
			return domain.StorageListResult{}, err
		}
		if sp == nil || sp.HeadVersion == 0 {
			if req.Version > 0 {
				return domain.StorageListResult{}, errNotFound("版本 %d 不存在", req.Version)
			}
			return domain.StorageListResult{StorageKey: skey, Version: 0, Entries: []domain.StorageEntry{}}, nil
		}
		ver := sp.HeadVersion
		totalBytes, fileCount := sp.TotalBytes, sp.FileCount
		if req.Version > 0 && req.Version != sp.HeadVersion {
			vRec, verr := st.GetStorageVersion(ctx, storageID, req.Version)
			if verr != nil {
				return domain.StorageListResult{}, errUp(verr)
			}
			if vRec == nil {
				return domain.StorageListResult{}, errNotFound("版本 %d 不存在", req.Version)
			}
			ver, totalBytes, fileCount = vRec.Version, vRec.TotalBytes, vRec.FileCount
		}
		entries, err := st.ListStorageEntries(ctx, storageID, ver, req.Prefix, req.Limit)
		if err != nil {
			return domain.StorageListResult{}, errUp(err)
		}
		for i := range entries {
			entries[i].StorageID = ""
			entries[i].BlobKey = ""
		}
		return domain.StorageListResult{
			StorageKey: skey,
			Version:    ver,
			TotalBytes: totalBytes,
			FileCount:  fileCount,
			Entries:    nonNil(entries),
		}, nil
	})
}

func (s *HubService) ReadStorageFile(ctx context.Context, atespace string, req domain.StorageReadRequest) (domain.StorageReadResult, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (domain.StorageReadResult, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return domain.StorageReadResult{}, err
		}
		rel, err := normalizeStorageRelPath(req.Path)
		if err != nil {
			return domain.StorageReadResult{}, err
		}
		st, ok := s.storageSpaceStore()
		if !ok || s.store == nil {
			return domain.StorageReadResult{}, errUnavail("文件存储服务未启用")
		}
		storageID, skey, sp, err := s.resolveStorageSpaceTarget(ctx, st, ns, req.StorageID, req.StorageKey, false)
		if err != nil {
			return domain.StorageReadResult{}, err
		}
		if sp == nil || sp.HeadVersion == 0 {
			return domain.StorageReadResult{}, errNotFound("文件 %q 不存在", rel)
		}
		ver := req.Version
		if ver <= 0 {
			ver = sp.HeadVersion
		}
		entry, err := st.GetStorageEntry(ctx, storageID, ver, rel)
		if err != nil {
			return domain.StorageReadResult{}, errUp(err)
		}
		if entry == nil {
			return domain.StorageReadResult{}, errNotFound("文件 %q 在版本 %d 中不存在", rel, ver)
		}
		if entry.Size > MaxInlineReadBytes {
			return domain.StorageReadResult{}, errInvalid("文件大小超过 8 MiB 内联读取上限，请改用 files.publish 发布后下载")
		}
		raw, err := s.GetStorageBlobBySHA(ctx, ns, entry.SHA256)
		if err != nil {
			return domain.StorageReadResult{}, err
		}
		if int64(len(raw)) > MaxInlineReadBytes {
			return domain.StorageReadResult{}, errInvalid("文件大小超过 8 MiB 内联读取上限，请改用 files.publish 发布后下载")
		}
		enc := strings.ToLower(defaultStr(req.Encoding, "utf8"))
		if enc != "utf8" && enc != "base64" {
			return domain.StorageReadResult{}, errInvalid("encoding 仅支持 utf8 或 base64")
		}
		content := ""
		if enc == "base64" || !utf8.Valid(raw) {
			enc = "base64"
			content = base64.StdEncoding.EncodeToString(raw)
		} else {
			content = string(raw)
		}
		return domain.StorageReadResult{
			StorageKey:  skey,
			Version:     ver,
			Path:        entry.Path,
			Size:        entry.Size,
			SHA256:      entry.SHA256,
			ContentType: entry.ContentType,
			Encoding:    enc,
			Content:     content,
		}, nil
	})
}

func (s *HubService) WriteStorageFile(ctx context.Context, atespace string, req domain.StorageWriteRequest) (domain.StorageWriteResult, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (domain.StorageWriteResult, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return domain.StorageWriteResult{}, err
		}
		rel, err := normalizeStorageRelPath(req.Path)
		if err != nil {
			return domain.StorageWriteResult{}, err
		}
		st, ok := s.storageSpaceStore()
		if !ok || s.store == nil {
			return domain.StorageWriteResult{}, errUnavail("文件存储服务未启用")
		}
		var data []byte
		if req.ContentB64 != "" {
			data, err = base64.StdEncoding.DecodeString(req.ContentB64)
			if err != nil {
				return domain.StorageWriteResult{}, errInvalid("content_base64 解码失败: %v", err)
			}
		} else {
			data = []byte(req.Content)
		}
		if int64(len(data)) > DefaultStorageMaxSingleBytes {
			return domain.StorageWriteResult{}, errInvalid("单个文件超过 100 MiB 上限")
		}

		storageID, skey, sp, err := s.resolveStorageSpaceTarget(ctx, st, ns, req.StorageID, req.StorageKey, true)
		if err != nil {
			return domain.StorageWriteResult{}, err
		}
		if sp.RecoveryState != "" {
			return domain.StorageWriteResult{}, errUnavail("存储空间 %q 处于恢复隔离状态 %s，请先处理未提交异常", skey, sp.RecoveryState)
		}
		owner := "write-" + NewReqID()
		locked, acquired, err := st.AcquireStorageWriteLock(ctx, storageID, owner, 2*time.Minute)
		if err != nil {
			return domain.StorageWriteResult{}, errUp(err)
		}
		if !acquired {
			return domain.StorageWriteResult{}, rejectf(true, domain.ErrConflict, "存储空间 %q 当前已有活跃写入任务，请稍后重试", skey)
		}
		committed := false
		defer func() {
			if !committed {
				_ = st.ReleaseStorageWriteLock(context.WithoutCancel(ctx), storageID, owner, locked.LeaseGen)
			}
		}()
		if req.ExpectedVersion != nil && *req.ExpectedVersion != locked.HeadVersion {
			return domain.StorageWriteResult{}, rejectf(true, domain.ErrConflict, "版本冲突：期望版本 %d，当前版本 %d", *req.ExpectedVersion, locked.HeadVersion)
		}
		var prevEntries []domain.StorageEntry
		if locked.HeadVersion > 0 {
			prevEntries, err = st.ListAllStorageEntries(ctx, storageID, locked.HeadVersion)
			if err != nil {
				return domain.StorageWriteResult{}, errUp(err)
			}
		}

		sum := sha256.Sum256(data)
		shaHex := hex.EncodeToString(sum[:])
		ct := cmp.Or(strings.TrimSpace(req.ContentType), http.DetectContentType(data))
		mode := req.Mode & 0o777
		if mode == 0 {
			mode = 0o644
		}
		nextEntries := make([]domain.StorageEntry, 0, len(prevEntries)+1)
		replaced := false
		newEntry := domain.StorageEntry{
			Path:        rel,
			Size:        int64(len(data)),
			Mode:        mode,
			SHA256:      shaHex,
			BlobKey:     storageBlobKey(ns, shaHex),
			ContentType: ct,
		}
		var totalBytes int64
		for _, e := range prevEntries {
			if e.Path == rel {
				nextEntries = append(nextEntries, newEntry)
				totalBytes += newEntry.Size
				replaced = true
			} else {
				nextEntries = append(nextEntries, e)
				totalBytes += e.Size
			}
		}
		if !replaced {
			nextEntries = append(nextEntries, newEntry)
			totalBytes += newEntry.Size
		}
		if conflict, ok := findStoragePathConflict(nextEntries); ok {
			return domain.StorageWriteResult{}, errInvalid("文件路径 %q 与已有目录或文件冲突", conflict)
		}
		maxBytes := cmp.Or(sp.MaxBytes, int64(DefaultStorageMaxTotalBytes))
		maxFiles := cmp.Or(sp.MaxFiles, DefaultStorageMaxFiles)
		if len(nextEntries) > maxFiles {
			return domain.StorageWriteResult{}, rejectf(true, domain.ErrQuotaExceeded, "存储空间文件数超过上限 %d", maxFiles)
		}
		if totalBytes > maxBytes {
			return domain.StorageWriteResult{}, rejectf(true, domain.ErrQuotaExceeded, "存储空间总容量超过上限 %d 字节", maxBytes)
		}
		if err := s.PutStorageBlobBySHA(ctx, ns, shaHex, data); err != nil {
			return domain.StorageWriteResult{}, err
		}
		slices.SortFunc(nextEntries, func(a, b domain.StorageEntry) int { return strings.Compare(a.Path, b.Path) })
		manifestKey, err := s.writeStorageManifest(ctx, domain.StorageManifest{
			StorageID:     storageID,
			Version:       locked.HeadVersion + 1,
			ParentVersion: locked.HeadVersion,
			TotalBytes:    totalBytes,
			FileCount:     len(nextEntries),
			CreatedAt:     time.Now().UTC(),
			Entries:       nextEntries,
		}, locked.LeaseGen)
		if err != nil {
			return domain.StorageWriteResult{}, err
		}
		ver, err := st.CommitStorageVersion(ctx, storageID, owner, locked.LeaseGen, locked.HeadVersion, manifestKey, "", nextEntries, true)
		if err != nil {
			return domain.StorageWriteResult{}, err
		}
		committed = true
		return domain.StorageWriteResult{
			StorageKey: skey,
			Version:    ver.Version,
			Path:       rel,
			Size:       newEntry.Size,
			SHA256:     shaHex,
		}, nil
	})
}

func (s *HubService) DeleteStorageFile(ctx context.Context, atespace string, req domain.StorageDeleteRequest) (domain.StorageDeleteResult, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (domain.StorageDeleteResult, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return domain.StorageDeleteResult{}, err
		}
		rel, err := normalizeStorageRelPath(req.Path)
		if err != nil {
			return domain.StorageDeleteResult{}, err
		}
		st, ok := s.storageSpaceStore()
		if !ok || s.store == nil {
			return domain.StorageDeleteResult{}, errUnavail("文件存储服务未启用")
		}
		storageID, skey, sp, err := s.resolveStorageSpaceTarget(ctx, st, ns, req.StorageID, req.StorageKey, false)
		if err != nil {
			return domain.StorageDeleteResult{}, err
		}
		if sp != nil && sp.RecoveryState != "" {
			return domain.StorageDeleteResult{}, errUnavail("存储空间 %q 处于恢复隔离状态 %s，请先处理未提交异常", skey, sp.RecoveryState)
		}
		if sp == nil || sp.HeadVersion == 0 {
			if req.ExpectedVersion != nil && *req.ExpectedVersion != 0 {
				return domain.StorageDeleteResult{}, rejectf(true, domain.ErrConflict, "版本冲突：期望版本 %d，当前版本 0", *req.ExpectedVersion)
			}
			return domain.StorageDeleteResult{StorageKey: skey, Version: 0, Deleted: false}, nil
		}
		owner := "del-" + NewReqID()
		locked, acquired, err := st.AcquireStorageWriteLock(ctx, storageID, owner, 2*time.Minute)
		if err != nil {
			return domain.StorageDeleteResult{}, errUp(err)
		}
		if !acquired {
			return domain.StorageDeleteResult{}, rejectf(true, domain.ErrConflict, "存储空间 %q 当前已有活跃写入任务，请稍后重试", skey)
		}
		committed := false
		defer func() {
			if !committed {
				_ = st.ReleaseStorageWriteLock(context.WithoutCancel(ctx), storageID, owner, locked.LeaseGen)
			}
		}()
		if req.ExpectedVersion != nil && *req.ExpectedVersion != locked.HeadVersion {
			return domain.StorageDeleteResult{}, rejectf(true, domain.ErrConflict, "版本冲突：期望版本 %d，当前版本 %d", *req.ExpectedVersion, locked.HeadVersion)
		}
		prevEntries, err := st.ListAllStorageEntries(ctx, storageID, locked.HeadVersion)
		if err != nil {
			return domain.StorageDeleteResult{}, errUp(err)
		}
		nextEntries := make([]domain.StorageEntry, 0, len(prevEntries))
		removed := false
		var totalBytes int64
		for _, e := range prevEntries {
			if e.Path == rel {
				removed = true
				continue
			}
			nextEntries = append(nextEntries, e)
			totalBytes += e.Size
		}
		if !removed {
			return domain.StorageDeleteResult{StorageKey: skey, Version: locked.HeadVersion, Deleted: false}, nil
		}
		manifestKey, err := s.writeStorageManifest(ctx, domain.StorageManifest{
			StorageID:     storageID,
			Version:       locked.HeadVersion + 1,
			ParentVersion: locked.HeadVersion,
			TotalBytes:    totalBytes,
			FileCount:     len(nextEntries),
			CreatedAt:     time.Now().UTC(),
			Entries:       nextEntries,
		}, locked.LeaseGen)
		if err != nil {
			return domain.StorageDeleteResult{}, err
		}
		ver, err := st.CommitStorageVersion(ctx, storageID, owner, locked.LeaseGen, locked.HeadVersion, manifestKey, "", nextEntries, true)
		if err != nil {
			return domain.StorageDeleteResult{}, err
		}
		committed = true
		return domain.StorageDeleteResult{StorageKey: skey, Version: ver.Version, Deleted: true}, nil
	})
}

func (s *HubService) PublishStorageFile(ctx context.Context, atespace string, req domain.StoragePublishRequest) (protocol.ArtifactInfo, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (protocol.ArtifactInfo, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return protocol.ArtifactInfo{}, err
		}
		rel, err := normalizeStorageRelPath(req.Path)
		if err != nil {
			return protocol.ArtifactInfo{}, err
		}
		st, ok := s.storageSpaceStore()
		if !ok || s.store == nil {
			return protocol.ArtifactInfo{}, errUnavail("文件存储服务未启用")
		}
		callerID, endUserID := callerScopeOf(ctx)
		storageID, _, sp, err := s.resolveStorageSpaceTarget(ctx, st, ns, req.StorageID, req.StorageKey, false)
		if err != nil {
			return protocol.ArtifactInfo{}, err
		}
		if sp == nil || sp.HeadVersion == 0 {
			return protocol.ArtifactInfo{}, errNotFound("文件 %q 不存在", rel)
		}
		ver := req.Version
		if ver <= 0 {
			ver = sp.HeadVersion
		}
		entry, err := st.GetStorageEntry(ctx, storageID, ver, rel)
		if err != nil {
			return protocol.ArtifactInfo{}, errUp(err)
		}
		if entry == nil {
			return protocol.ArtifactInfo{}, errNotFound("文件 %q 在版本 %d 中不存在", rel, ver)
		}
		raw, err := s.GetStorageBlobBySHA(ctx, ns, entry.SHA256)
		if err != nil {
			return protocol.ArtifactInfo{}, err
		}
		cleanName := path.Base(strings.ReplaceAll(cmp.Or(strings.TrimSpace(req.Filename), path.Base(entry.Path)), "\\", "/"))
		if cleanName == "" || cleanName == "." || cleanName == ".." {
			cleanName = "artifact.bin"
		}
		idHex, rerr := randomHexBytes(8)
		if rerr != nil {
			return protocol.ArtifactInfo{}, errUp(rerr)
		}
		scopeHash := sandboxArtifactScopeHash(callerID, endUserID)
		scopedFile := fmt.Sprintf("%s/%s_%s", scopeHash, idHex, cleanName)
		return s.StoreArtifact(ctx, ns, sandboxArtifactTaskBucket, "", scopedFile, entry.ContentType, raw)
	})
}
