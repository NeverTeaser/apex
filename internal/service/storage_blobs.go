package service

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	storageBlobPrefix            = "_storage/blobs/"
	storageManifestPrefix        = "_storage/manifests/"
	sandboxInputPrefix           = "_sandbox_inputs/"
	sandboxArtifactTaskBucket    = "_sandbox"
	DefaultStorageMaxSingleBytes = 100 << 20
	DefaultStorageMaxTotalBytes  = 1 << 30
	DefaultStorageMaxFiles       = 10000
	MaxInlineReadBytes           = 8 << 20
	MaxStorageUploadInputBytes   = 50 << 20
	defaultStorageWriteLockTTL   = 15 * time.Minute
)

var (
	storageKeyRegexp = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,127}$`)
	sha256HexRegexp  = regexp.MustCompile(`^[a-f0-9]{64}$`)
	sandboxRefRegexp = regexp.MustCompile(`^inp-[a-f0-9]{16,32}$`)
)

func DeriveStorageID(atespace, callerID, endUserID, storageKey string) string {
	ns := defaultStr(strings.TrimSpace(atespace), "default")
	sum := sha256.Sum256([]byte(strings.Join([]string{ns, strings.TrimSpace(callerID), strings.TrimSpace(endUserID), strings.TrimSpace(storageKey)}, "\x00")))
	return "stg-" + hex.EncodeToString(sum[:12])
}

func sandboxArtifactScopeHash(callerID, endUserID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(callerID) + "\x00" + strings.TrimSpace(endUserID)))
	return hex.EncodeToString(sum[:8])
}

func sandboxTenantStorageSlug(atespace string) string {
	return sanitizeSlug(defaultStr(strings.TrimSpace(atespace), "default"), 64)
}

func storageBlobKey(atespace, sha string) string {
	return storageBlobPrefix + sandboxTenantStorageSlug(atespace) + "/" + sha[:2] + "/" + sha
}

func storageManifestKey(storageID string, version, leaseGen int64) string {
	return fmt.Sprintf("%s%s/v%d-g%d.json", storageManifestPrefix, storageID, version, leaseGen)
}

func normalizeStorageKey(raw string) (string, error) {
	k := strings.TrimSpace(raw)
	if k == "" || strings.ContainsRune(k, '\x00') || !storageKeyRegexp.MatchString(k) || strings.Contains(k, "..") {
		return "", errInvalid("storage_key 不合法，仅支持 1 到 128 位字母、数字及 ._:/-")
	}
	return k, nil
}

func normalizeStorageRelPath(raw string) (string, error) {
	if strings.ContainsRune(raw, '\x00') {
		return "", errInvalid("文件路径包含非法空字节")
	}
	p := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/")
	clean := path.Clean(p)
	if p == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains("/"+clean+"/", "/../") {
		return "", errInvalid("文件路径 %q 不合法", raw)
	}
	if clean == ".ax" || strings.HasPrefix(clean, ".ax/") {
		return "", errInvalid("禁止访问保留路径 %q", raw)
	}
	return clean, nil
}

func callerScopeOf(ctx context.Context) (callerID, endUserID string) {
	if p, ok := domain.AuthPrincipalFrom(ctx); ok && strings.TrimSpace(p.User.ID) != "" {
		return strings.TrimSpace(p.User.ID), strings.TrimSpace(domain.EndUserIDFrom(ctx))
	}
	_, cid, _ := domain.CallerIdentityFrom(ctx)
	return defaultStr(strings.TrimSpace(cid), "anonymous"), strings.TrimSpace(domain.EndUserIDFrom(ctx))
}

func (s *HubService) checkStandaloneAPIKeyAllowed(ctx context.Context) error {
	p, ok := domain.AuthPrincipalFrom(ctx)
	if !ok || p.AuthType != "api_key" {
		return nil
	}
	if domain.PrincipalHasScope(p, "*") || domain.PrincipalHasScope(p, "manage") || domain.PrincipalHasScope(p, "sandbox:admin") {
		return nil
	}
	if domain.PrincipalHasScope(p, "sandbox:exec") || domain.PrincipalHasScope(p, "files:write") || domain.PrincipalHasScope(p, "files:read") {
		return nil
	}
	if domain.PrincipalHasScope(p, "invoke") && !domain.PrincipalAllowsAllAgents(p) {
		return errForbid("受限于指定 Agent 的 API Key 无权直接访问独立沙箱与文件接口")
	}
	return nil
}

func (s *HubService) storageBlobGetSig(ns, storageID, ver, scope, exp string) string {
	return hmacHex32(s.controlPlaneSigningKey("storage-blob-get"), strings.Join([]string{"get", ns, storageID, ver, scope, exp}, "|"))
}

func (s *HubService) storageBlobPutSig(ns, storageID, owner, gen, exp string) string {
	return hmacHex32(s.controlPlaneSigningKey("storage-blob-put"), strings.Join([]string{"put", ns, storageID, owner, gen, exp}, "|"))
}

func (s *HubService) SignedStorageBlobGetURL(ns, storageID string, version int64, mountPaths []string, ttl time.Duration) string {
	ns = s.normalizeAtespace(ns)
	ver := strconv.FormatInt(version, 10)
	scope := strings.Join(mountPaths, ",")
	exp := strconv.FormatInt(time.Now().UTC().Add(cmp.Or(ttl, 10*time.Minute)).Unix(), 10)
	sig := s.storageBlobGetSig(ns, storageID, ver, scope, exp)
	q := url.Values{"atespace": {ns}, "storage_id": {storageID}, "version": {ver}, "exp": {exp}, "sig": {sig}}
	if scope != "" {
		q.Set("scope", scope)
	}
	return fmt.Sprintf("%s/internal/bridge/storage-blob?%s", s.cfg.BridgeBaseURL(), q.Encode())
}

func (s *HubService) VerifyStorageBlobGetSignature(ns, storageID, verRaw, scopeRaw, expRaw, sig string) (int64, bool) {
	expUnix, err := strconv.ParseInt(strings.TrimSpace(expRaw), 10, 64)
	ver, verr := strconv.ParseInt(strings.TrimSpace(verRaw), 10, 64)
	if err != nil || verr != nil || ver < 0 || time.Now().UTC().Unix() > expUnix || strings.TrimSpace(sig) == "" {
		return 0, false
	}
	ns = s.normalizeAtespace(ns)
	want := s.storageBlobGetSig(ns, strings.TrimSpace(storageID), strings.TrimSpace(verRaw), strings.TrimSpace(scopeRaw), strings.TrimSpace(expRaw))
	return ver, hmac.Equal([]byte(want), []byte(strings.TrimSpace(sig)))
}

func (s *HubService) SignedStorageBlobPutURL(ns, storageID, owner string, leaseGen int64, ttl time.Duration) string {
	ns = s.normalizeAtespace(ns)
	gen := strconv.FormatInt(leaseGen, 10)
	exp := strconv.FormatInt(time.Now().UTC().Add(cmp.Or(ttl, 10*time.Minute)).Unix(), 10)
	sig := s.storageBlobPutSig(ns, storageID, owner, gen, exp)
	q := url.Values{"atespace": {ns}, "storage_id": {storageID}, "owner": {owner}, "lease_gen": {gen}, "exp": {exp}, "sig": {sig}}
	return fmt.Sprintf("%s/internal/bridge/storage-blob?%s", s.cfg.BridgeBaseURL(), q.Encode())
}

func (s *HubService) VerifyStorageBlobPutSignature(ns, storageID, owner, genRaw, expRaw, sig string) (int64, bool) {
	expUnix, err := strconv.ParseInt(strings.TrimSpace(expRaw), 10, 64)
	gen, gerr := strconv.ParseInt(strings.TrimSpace(genRaw), 10, 64)
	if err != nil || gerr != nil || gen <= 0 || strings.TrimSpace(owner) == "" || time.Now().UTC().Unix() > expUnix || strings.TrimSpace(sig) == "" {
		return 0, false
	}
	ns = s.normalizeAtespace(ns)
	want := s.storageBlobPutSig(ns, strings.TrimSpace(storageID), strings.TrimSpace(owner), strings.TrimSpace(genRaw), strings.TrimSpace(expRaw))
	return gen, hmac.Equal([]byte(want), []byte(strings.TrimSpace(sig)))
}

func (s *HubService) sandboxInputSignature(key, exp string) string {
	return hmacHex32(s.controlPlaneSigningKey("sandbox-input"), key+"|"+exp)
}

func (s *HubService) SignedSandboxInputURL(objKey string, ttl time.Duration) string {
	exp := strconv.FormatInt(time.Now().UTC().Add(cmp.Or(ttl, 10*time.Minute)).Unix(), 10)
	sig := s.sandboxInputSignature(objKey, exp)
	q := url.Values{"key": {objKey}, "exp": {exp}, "sig": {sig}}
	return fmt.Sprintf("%s/internal/bridge/sandbox-input?%s", s.cfg.BridgeBaseURL(), q.Encode())
}

func (s *HubService) VerifySandboxInputSignature(objKey, expRaw, sig string) bool {
	expUnix, err := strconv.ParseInt(strings.TrimSpace(expRaw), 10, 64)
	if err != nil || time.Now().UTC().Unix() > expUnix || strings.TrimSpace(sig) == "" {
		return false
	}
	return hmac.Equal([]byte(s.sandboxInputSignature(strings.TrimSpace(objKey), strings.TrimSpace(expRaw))), []byte(strings.TrimSpace(sig)))
}

func (s *HubService) PutStorageBlobBySHA(ctx context.Context, ns, sha string, data []byte) error {
	if s.store == nil {
		return errUnavail("对象存储未启用")
	}
	cleanSHA := strings.ToLower(strings.TrimSpace(sha))
	if !sha256HexRegexp.MatchString(cleanSHA) {
		return errInvalid("无效的 blob sha256")
	}
	if int64(len(data)) > DefaultStorageMaxSingleBytes {
		return errInvalid("单个文件超过 100 MiB 上限")
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != cleanSHA {
		return errInvalid("文件内容校验与 sha256 不一致")
	}
	if err := s.store.EnsureBucket(ctx); err != nil {
		return errUp(err)
	}
	return wrapErrUp(s.store.PutObject(ctx, storageBlobKey(s.normalizeAtespace(ns), cleanSHA), "application/octet-stream", data))
}

func (s *HubService) GetStorageBlobBySHA(ctx context.Context, ns, sha string) ([]byte, error) {
	if s.store == nil {
		return nil, errUnavail("对象存储未启用")
	}
	cleanSHA := strings.ToLower(strings.TrimSpace(sha))
	if !sha256HexRegexp.MatchString(cleanSHA) {
		return nil, errInvalid("无效的 blob sha256")
	}
	data, _, err := s.store.GetObject(ctx, storageBlobKey(s.normalizeAtespace(ns), cleanSHA))
	if err != nil {
		return nil, errNotFound("文件对象不存在: %v", err)
	}
	return data, nil
}

func (s *HubService) GetAuthorizedStorageBlob(ctx context.Context, ns, storageID string, version int64, sha, scopeRaw string) ([]byte, error) {
	cleanSHA := strings.ToLower(strings.TrimSpace(sha))
	if !sha256HexRegexp.MatchString(cleanSHA) {
		return nil, errInvalid("无效的 blob sha256")
	}
	st, ok := s.storageSpaceStore()
	if !ok {
		return nil, errUnavail("元数据存储未启用")
	}
	scope := strings.TrimSpace(scopeRaw)
	if scope != "" {
		mountPaths := strings.Split(scope, ",")
		entries, err := st.ListAllStorageEntries(ctx, storageID, version)
		if err != nil {
			return nil, errUp(err)
		}
		allowed := false
		for _, e := range entries {
			if matchesMountPathList(e.Path, mountPaths) && strings.EqualFold(e.SHA256, cleanSHA) {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, errForbid("目标文件块不在本次挂载路径范围内")
		}
	} else {
		allowed, err := st.HasStorageBlobAtVersion(ctx, storageID, version, cleanSHA)
		if err != nil {
			return nil, errUp(err)
		}
		if !allowed {
			return nil, errForbid("目标文件块不属于当前存储空间版本")
		}
	}
	return s.GetStorageBlobBySHA(ctx, ns, cleanSHA)
}

type storageUploadReceiptStore interface {
	RecordStorageUploadedBlob(ctx context.Context, storageID, owner string, leaseGen int64, sha string, sizeBytes int64) error
	ListStorageUploadedBlobs(ctx context.Context, storageID, owner string, leaseGen int64) (map[string]int64, error)
	DeleteStorageUploadedBlobs(ctx context.Context, storageID, owner string, leaseGen int64) error
	CleanupExpiredStorageUploadReceipts(ctx context.Context, before time.Time) error
}

func (s *HubService) storageUploadReceiptStore() (storageUploadReceiptStore, bool) {
	if s.meta == nil {
		return nil, false
	}
	rs, ok := s.meta.(storageUploadReceiptStore)
	return rs, ok
}

func (s *HubService) PutAuthorizedStorageBlob(ctx context.Context, ns, storageID, owner string, leaseGen int64, sha string, data []byte) error {
	st, ok := s.storageSpaceStore()
	if !ok {
		return errUnavail("元数据存储未启用")
	}
	sp, err := st.GetStorageSpace(ctx, storageID)
	if err != nil {
		return errUp(err)
	}
	now := time.Now().UTC()
	if sp == nil || sp.RecoveryState != "" || !strings.EqualFold(sp.Atespace, s.normalizeAtespace(ns)) || sp.WriterOwner != owner || sp.LeaseGen != leaseGen || (sp.WriterExpiresAt != nil && sp.WriterExpiresAt.Before(now)) {
		return errForbid("存储写租约无效或已过期，拒绝上传对象")
	}
	cleanSHA := strings.ToLower(strings.TrimSpace(sha))
	rs, hasRS := s.storageUploadReceiptStore()
	live := s.getLiveSandboxExec(owner)
	maxTotal := cmp.Or(sp.MaxBytes, int64(DefaultStorageMaxTotalBytes))
	maxFiles := cmp.Or(sp.MaxFiles, DefaultStorageMaxFiles)
	var existing map[string]int64
	if hasRS {
		existing, err = rs.ListStorageUploadedBlobs(ctx, storageID, owner, leaseGen)
		if err != nil {
			return errUp(err)
		}
	} else if live != nil {
		existing = live.snapshotUploadedBlobs()
	}
	if _, already := existing[cleanSHA]; !already {
		var uploadedBytes int64
		for _, sz := range existing {
			uploadedBytes += sz
		}
		if len(existing)+1 > maxFiles {
			return rejectf(true, domain.ErrQuotaExceeded, "单次执行上传文件数超过存储空间上限 (%d)", maxFiles)
		}
		if uploadedBytes+int64(len(data)) > maxTotal {
			return rejectf(true, domain.ErrQuotaExceeded, "单次执行累计上传字节超过存储空间上限 (%d 字节)", maxTotal)
		}
	}
	if err := s.PutStorageBlobBySHA(ctx, ns, cleanSHA, data); err != nil {
		return err
	}
	blobSize := int64(len(data))
	if hasRS {
		if rerr := rs.RecordStorageUploadedBlob(ctx, storageID, owner, leaseGen, cleanSHA, blobSize); rerr != nil {
			return errUp(rerr)
		}
	}
	if live != nil {
		live.recordUploadedBlob(cleanSHA, blobSize)
	}
	return nil
}

func (s *HubService) GetSandboxInputData(ctx context.Context, objKey string) ([]byte, error) {
	if s.store == nil {
		return nil, errUnavail("对象存储未启用")
	}
	clean := strings.TrimLeft(strings.TrimSpace(objKey), "/")
	if !strings.HasPrefix(clean, sandboxInputPrefix) || strings.Contains(clean, "..") {
		return nil, errInvalid("无效的输入文件对象键")
	}
	data, _, err := s.store.GetObject(ctx, clean)
	if err != nil {
		return nil, errNotFound("临时输入文件不存在: %v", err)
	}
	return data, nil
}

func sandboxInputObjectKey(ns, callerID, endUserID, fileRef string) string {
	return path.Join(sandboxInputPrefix, sandboxTenantStorageSlug(ns), sandboxArtifactScopeHash(callerID, endUserID), fileRef)
}

func (s *HubService) UploadSandboxInputFile(ctx context.Context, atespace, filename, contentType string, data []byte) (domain.StorageUploadInputResult, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (domain.StorageUploadInputResult, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return domain.StorageUploadInputResult{}, err
		}
		if s.store == nil {
			return domain.StorageUploadInputResult{}, errUnavail("对象存储未启用")
		}
		if int64(len(data)) > MaxStorageUploadInputBytes {
			return domain.StorageUploadInputResult{}, errInvalid("临时输入文件超过 50 MiB 上限")
		}
		callerID, endUserID := callerScopeOf(ctx)
		idHex, rerr := randomHexBytes(10)
		if rerr != nil {
			return domain.StorageUploadInputResult{}, errUp(rerr)
		}
		fileRef := "inp-" + idHex
		ct := cmp.Or(strings.TrimSpace(contentType), http.DetectContentType(data))
		sum := sha256.Sum256(data)
		shaHex := hex.EncodeToString(sum[:])
		if err := s.store.EnsureBucket(ctx); err != nil {
			return domain.StorageUploadInputResult{}, errUp(err)
		}
		if err := s.store.PutObject(ctx, sandboxInputObjectKey(ns, callerID, endUserID, fileRef), ct, data); err != nil {
			return domain.StorageUploadInputResult{}, errUp(err)
		}
		cleanFn := path.Base(strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/"))
		if cleanFn == "" || cleanFn == "." || cleanFn == "/" || cleanFn == ".." {
			cleanFn = "input.bin"
		}
		return domain.StorageUploadInputResult{
			FileRef:     fileRef,
			Filename:    cleanFn,
			Size:        int64(len(data)),
			SHA256:      shaHex,
			ContentType: ct,
		}, nil
	})
}

func (s *HubService) writeStorageManifest(ctx context.Context, m domain.StorageManifest, leaseGen int64) (string, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	key := storageManifestKey(m.StorageID, m.Version, leaseGen)
	if err := s.store.EnsureBucket(ctx); err != nil {
		return "", errUp(err)
	}
	if err := s.store.PutObject(ctx, key, "application/json", raw); err != nil {
		return "", errUp(err)
	}
	return key, nil
}

func wrapErrUp(err error) error {
	if err == nil {
		return nil
	}
	return errUp(err)
}
