package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
)

func (s *HubService) commitSandboxExecStorage(
	ctx context.Context, live *liveSandboxExec, storageStore storageSpaceStore,
	rec *domain.SandboxExecution, sp *domain.StorageSpace, sbTask, lockOwn string, leaseGen int64,
	baseEntries []domain.StorageEntry, baseline map[string]string, mountPaths []string, leaseLost *atomic.Bool,
) (finalVer int64, keepWarm, preserveOnErr bool) {
	finalVer = rec.BaseVersion
	maxTotal := int64(DefaultStorageMaxTotalBytes)
	maxFiles := DefaultStorageMaxFiles
	if sp != nil {
		maxTotal = cmp.Or(sp.MaxBytes, maxTotal)
		maxFiles = cmp.Or(sp.MaxFiles, maxFiles)
	}
	rs, hasRS := s.storageUploadReceiptStore()
	if hasRS {
		defer func() {
			_ = rs.DeleteStorageUploadedBlobs(context.WithoutCancel(ctx), rec.StorageID, lockOwn, leaseGen)
		}()
	}
	commitPayload, _ := json.Marshal(builtin.StorageCommitArgs{
		StorageID:      rec.StorageID,
		BlobUploadURL:  s.SignedStorageBlobPutURL(rec.Atespace, rec.StorageID, lockOwn, leaseGen, 15*time.Minute),
		Baseline:       baseline,
		MountPaths:     mountPaths,
		MaxSingleBytes: DefaultStorageMaxSingleBytes,
		MaxTotalBytes:  maxTotal,
		MaxFiles:       maxFiles,
	})
	cctx, ccancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	cOut, cCode, cErr := s.dispatchInternalToolExecWithLease(cctx, rec.Atespace, sbTask, sandboxArtifactTaskBucket, rec.ExecID, builtin.InternalToolStorageCommit, string(commitPayload), nil, 85, max(leaseGen, int64(1)))
	ccancel()
	if leaseLost != nil && leaseLost.Load() {
		rec.CommitStatus = domain.CommitStatusFailed
		rec.CommitError = "存储写租约已失效，已中止提交"
		return finalVer, false, false
	}
	if cErr != nil || cCode != 0 {
		rec.CommitStatus = domain.CommitStatusFailed
		rec.CommitError = fmt.Sprintf("工作区提交失败: %v %s", cErr, strings.TrimSpace(cOut))
		return finalVer, false, true
	}
	var parsed builtin.StorageCommitResult
	if uerr := json.Unmarshal([]byte(cOut), &parsed); uerr != nil {
		rec.CommitStatus = domain.CommitStatusFailed
		rec.CommitError = "解析提交结果失败: " + uerr.Error()
		return finalVer, false, true
	}
	if !parsed.Changed {
		rec.CommitStatus = domain.CommitStatusUnchanged
		rec.CommittedVersion = rec.BaseVersion
		return rec.BaseVersion, true, false
	}

	// Server-side validation of every committed entry: path, SHA ownership, server-verified size, and merged quotas.
	var uploadedSizes map[string]int64
	if hasRS {
		list, lerr := rs.ListStorageUploadedBlobs(context.WithoutCancel(ctx), rec.StorageID, lockOwn, leaseGen)
		if lerr != nil {
			rec.CommitStatus = domain.CommitStatusFailed
			rec.CommitError = "读取本次上传校验凭证失败: " + lerr.Error()
			return finalVer, false, true
		}
		uploadedSizes = list
	}
	seenPath := map[string]bool{}
	baseSizes := make(map[string]int64, len(baseEntries))
	for _, be := range baseEntries {
		if len(mountPaths) > 0 && !matchesMountPathList(be.Path, mountPaths) {
			continue
		}
		baseSizes[strings.ToLower(strings.TrimSpace(be.SHA256))] = be.Size
	}
	validated := make([]builtin.StorageSyncEntry, 0, len(parsed.Entries))
	for _, e := range parsed.Entries {
		cleanPath, perr := normalizeStorageRelPath(e.Path)
		cleanSHA := strings.ToLower(strings.TrimSpace(e.SHA256))
		if perr != nil || !sha256HexRegexp.MatchString(cleanSHA) || seenPath[cleanPath] {
			rec.CommitStatus = domain.CommitStatusFailed
			rec.CommitError = fmt.Sprintf("提交清单包含非法条目: %q", e.Path)
			return finalVer, false, true
		}
		if len(mountPaths) > 0 && !matchesMountPathList(cleanPath, mountPaths) {
			rec.CommitStatus = domain.CommitStatusFailed
			rec.CommitError = fmt.Sprintf("提交清单包含超出挂载范围的路径: %q", cleanPath)
			return finalVer, false, true
		}
		verifiedSize, ok := uploadedSizes[cleanSHA]
		if !ok && live != nil {
			verifiedSize, ok = live.uploadedBlobSize(cleanSHA)
		}
		if !ok {
			verifiedSize, ok = baseSizes[cleanSHA]
		}
		if !ok {
			rec.CommitStatus = domain.CommitStatusFailed
			rec.CommitError = fmt.Sprintf("提交校验失败：文件 %q 指向未由本次执行上传的对象", cleanPath)
			return finalVer, false, true
		}
		if verifiedSize < 0 || verifiedSize > DefaultStorageMaxSingleBytes {
			rec.CommitStatus = domain.CommitStatusFailed
			rec.CommitError = fmt.Sprintf("提交清单包含超限条目: %q", cleanPath)
			return finalVer, false, true
		}
		seenPath[cleanPath] = true
		e.Path, e.SHA256, e.Size = cleanPath, cleanSHA, verifiedSize
		validated = append(validated, e)
	}

	merged := mergeCommittedStorageEntries(rec.Atespace, baseEntries, validated, mountPaths)
	if conflict, ok := findStoragePathConflict(merged); ok {
		rec.CommitStatus = domain.CommitStatusFailed
		rec.CommitError = fmt.Sprintf("文件路径与目录冲突: %q", conflict)
		return finalVer, false, true
	}
	var totalBytes int64
	for _, e := range merged {
		totalBytes += e.Size
	}
	if len(merged) > maxFiles {
		rec.CommitStatus = domain.CommitStatusFailed
		rec.CommitError = fmt.Sprintf("存储空间文件数超过上限 (%d > %d)", len(merged), maxFiles)
		return finalVer, false, true
	}
	if totalBytes > maxTotal {
		rec.CommitStatus = domain.CommitStatusFailed
		rec.CommitError = fmt.Sprintf("存储空间总容量超过上限 (%d > %d 字节)", totalBytes, maxTotal)
		return finalVer, false, true
	}
	manifestKey, merr := s.writeStorageManifest(context.WithoutCancel(ctx), domain.StorageManifest{
		StorageID:     rec.StorageID,
		Version:       rec.BaseVersion + 1,
		ParentVersion: rec.BaseVersion,
		TotalBytes:    totalBytes,
		FileCount:     len(merged),
		CreatedAt:     time.Now().UTC(),
		Entries:       merged,
	}, leaseGen)
	if merr != nil {
		rec.CommitStatus = domain.CommitStatusFailed
		rec.CommitError = "保存版本清单失败: " + merr.Error()
		return finalVer, false, true
	}
	// Keep write lock held until outer defer updates warm_sandbox_task and releases the lock.
	newVer, verr := storageStore.CommitStorageVersion(context.WithoutCancel(ctx), rec.StorageID, lockOwn, leaseGen, rec.BaseVersion, manifestKey, rec.ExecID, merged, false)
	if verr != nil {
		rec.CommitStatus = domain.CommitStatusFailed
		rec.CommitError = "提交存储版本失败: " + verr.Error()
		if errors.Is(verr, domain.ErrConflict) {
			if leaseLost != nil {
				leaseLost.Store(true)
			}
			return finalVer, false, false
		}
		return finalVer, false, true
	}
	rec.CommitStatus = domain.CommitStatusCommitted
	rec.CommittedVersion = newVer.Version
	return newVer.Version, true, false
}

func mergeCommittedStorageEntries(ns string, base []domain.StorageEntry, synced []builtin.StorageSyncEntry, mountPaths []string) []domain.StorageEntry {
	out := make([]domain.StorageEntry, 0, len(base)+len(synced))
	if len(mountPaths) > 0 {
		for _, e := range base {
			if !matchesMountPathList(e.Path, mountPaths) {
				out = append(out, e)
			}
		}
	}
	for _, s := range synced {
		ct := mime.TypeByExtension(path.Ext(s.Path))
		out = append(out, domain.StorageEntry{
			Path:        s.Path,
			Size:        s.Size,
			Mode:        s.Mode,
			SHA256:      s.SHA256,
			BlobKey:     storageBlobKey(ns, s.SHA256),
			ContentType: ct,
		})
	}
	slices.SortFunc(out, func(a, b domain.StorageEntry) int { return strings.Compare(a.Path, b.Path) })
	return out
}

func findStoragePathConflict(entries []domain.StorageEntry) (string, bool) {
	dirs := make(map[string]bool, len(entries))
	for _, e := range entries {
		p := e.Path
		for {
			idx := strings.LastIndexByte(p, '/')
			if idx <= 0 {
				break
			}
			p = p[:idx]
			dirs[p] = true
		}
	}
	for _, e := range entries {
		if dirs[e.Path] {
			return e.Path, true
		}
	}
	return "", false
}

func matchesMountPathList(rel string, mountPaths []string) bool {
	for _, raw := range mountPaths {
		p := strings.TrimSuffix(strings.TrimLeft(strings.TrimSpace(raw), "/"), "/")
		if p == "" || p == "." || rel == p || strings.HasPrefix(rel, p+"/") {
			return true
		}
	}
	return false
}
