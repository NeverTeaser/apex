package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func isInternalObjectKey(k string) bool {
	return strings.HasPrefix(k, "_") || strings.HasPrefix(k, transcriptPrefix) || strings.HasPrefix(k, registryPrefix) || strings.HasPrefix(k, teamsPrefix) || strings.HasPrefix(k, wsBundlePrefix) || strings.HasPrefix(k, skillBundlePrefix) || strings.HasPrefix(k, sessionSnapshotPrefix)
}

func (s *HubService) StoreArtifact(ctx context.Context, atespace, task, reqID, filename, contentType string, data []byte) (protocol.ArtifactInfo, error) {
	ns, cleanFile := s.normalizeAtespace(atespace), strings.TrimLeft(path.Clean("/"+strings.TrimSpace(filename)), "/")
	if err := firstErr(rejectf(s.store == nil, errUna, "MinIO is not configured"), invalidIf(task == "" || cleanFile == "" || cleanFile == ".", "task and filename are required")); err != nil {
		return protocol.ArtifactInfo{}, err
	}
	contentType, sum, key := cmp.Or(contentType, http.DetectContentType(data)), sha256.Sum256(data), fmt.Sprintf("%s/%s/%s", ns, task, cleanFile)
	if err := s.store.EnsureBucket(ctx); err != nil {
		return protocol.ArtifactInfo{}, errUp(err)
	} else if err := s.store.PutObject(ctx, key, contentType, data); err != nil {
		return protocol.ArtifactInfo{}, errUp(err)
	}
	art := protocol.ArtifactInfo{Key: key, Task: task, Atespace: ns, Filename: cleanFile, Size: int64(len(data)), ContentType: contentType, SHA256: hex.EncodeToString(sum[:]), DownloadPath: "/rpc/v1/files/artifacts/download?key=" + url.QueryEscape(key), LastModified: time.Now().UTC()}
	if am, ok := s.meta.(artifactMetaStore); ok {
		s.warnErr("upsert artifact metadata failed", am.UpsertArtifactMeta(ctx, art), "key", key)
	}
	if reqID != "" {
		s.RecordBridgeEvent(ctx, protocol.BridgeEvent{Task: task, Atespace: ns, ReqID: reqID, Type: protocol.EventArtifact, Artifact: &art, Timestamp: time.Now()})
	}
	return art, nil
}

func (s *HubService) ListArtifacts(ctx context.Context, atespace, task string) (string, []protocol.ArtifactInfo, error) {
	if s.store == nil {
		return "", []protocol.ArtifactInfo{}, nil
	}
	ns := s.activeTenantOf(ctx, atespace)
	if err := s.requireTaskAccess(ctx, ns, task); err != nil {
		return "", nil, err
	} else if err := s.store.EnsureBucket(ctx); err != nil {
		return "", nil, errUp(err)
	} else if objs, err := wrapUp(s.store.ListObjects(ctx, ns+"/"+pick(task != "", task+"/", ""))); err != nil {
		return "", nil, err
	} else {
		p, hasP := domain.AuthPrincipalFrom(ctx)
		arts := make([]protocol.ArtifactInfo, 0, len(objs))
		for _, o := range objs {
			if isInternalObjectKey(o.Key) {
				continue
			}
			objNS, tname, fname := "", "", o.Key
			if parts := strings.SplitN(o.Key, "/", 3); len(parts) == 3 {
				objNS, tname, fname = parts[0], parts[1], parts[2]
			}
			if tname == sandboxArtifactTaskBucket {
				continue
			}
			appendIf(&arts, !hasP || domain.PrincipalAllowsAgent(p, tname), protocol.ArtifactInfo{Key: o.Key, Atespace: objNS, Task: tname, Filename: fname, Size: o.Size, DownloadPath: "/rpc/v1/files/artifacts/download?key=" + url.QueryEscape(o.Key), LastModified: o.LastModified})
		}
		return s.store.Bucket(), arts, nil
	}
}

func (s *HubService) validateArtifactKeyAccess(ctx context.Context, key string, manage bool) (string, error) {
	clean := strings.TrimLeft(strings.TrimSpace(key), "/")
	if err := firstErr(rejectf(s.store == nil, errUna, "MinIO is not configured"), invalidIf(clean == "" || strings.Contains(clean, "..") || isInternalObjectKey(clean), "invalid artifact key")); err != nil {
		return "", err
	}
	if parts := strings.SplitN(clean, "/", 3); len(parts) == 3 && parts[0] != "" && parts[1] != "" {
		if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(parts[0], activeNS) {
			return "", errForbid("无权在当前租户空间访问该产物")
		}
		if parts[1] == sandboxArtifactTaskBucket {
			if err := s.RequireTenantAccess(ctx, parts[0], "caller"); err != nil {
				return "", err
			}
			callerID, endUserID := callerScopeOf(ctx)
			if endUserID == "" && domain.IsAdmin(ctx) {
				return clean, nil
			}
			wantPrefix := sandboxArtifactScopeHash(callerID, endUserID) + "/"
			if !strings.HasPrefix(parts[2], wantPrefix) {
				return "", errForbid("无权访问其他调用主体或终端用户的沙箱产物")
			}
			return clean, nil
		}
		if p, ok := domain.AuthPrincipalFrom(ctx); ok && p.AuthType == "api_key" {
			if !domain.PrincipalHasScope(p, "*") && !domain.PrincipalHasScope(p, "manage") && !domain.PrincipalHasScope(p, "invoke") {
				return "", errForbid("当前 API Key 权限范围不允许下载 Agent 产物")
			}
		}
		if parts[1] == sharedUploadTaskBucket {
			return clean, s.RequireTenantAccess(ctx, parts[0], pick(manage, "developer", "caller"))
		}
		return clean, pick(manage, s.requireTaskManage, s.requireTaskAccess)(ctx, parts[0], parts[1])
	}
	return clean, forbidIf(!domain.IsAdmin(ctx), "无权访问该产物")
}

func (s *HubService) DownloadArtifact(ctx context.Context, key string) ([]byte, string, error) {
	if clean, err := s.validateArtifactKeyAccess(ctx, key, false); err != nil {
		return nil, "", err
	} else if data, ct, err := s.store.GetObject(ctx, clean); err != nil {
		return nil, "", errNotFound("%v", err)
	} else {
		return data, ct, nil
	}
}

func (s *HubService) DeleteArtifact(ctx context.Context, key string) error {
	clean, err := s.validateArtifactKeyAccess(ctx, key, true)
	if err != nil {
		return err
	}
	if err := s.store.DeleteObject(ctx, clean); err != nil {
		return err
	}
	if am, ok := s.meta.(artifactMetaStore); ok {
		s.warnErr("delete artifact metadata failed", am.DeleteArtifactMeta(ctx, clean), "key", clean)
	}
	return nil
}
