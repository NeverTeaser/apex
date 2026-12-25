package service

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	maxMountSyncBytes = 100 << 20
	maxMountSyncFiles = 2000
)

var mountNameRegexp = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$`)

func normalizeWorkspaceMounts(raw []domain.WorkspaceMount) ([]domain.WorkspaceMount, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > 10 {
		return nil, errInvalid("单个工作区最多配置 10 个数据卷挂载")
	}
	seen := map[string]bool{}
	out := make([]domain.WorkspaceMount, 0, len(raw))
	for _, m := range raw {
		name := strings.TrimSpace(m.Name)
		if !mountNameRegexp.MatchString(name) {
			return nil, errInvalid("挂载名称 %q 仅允许字母、数字、连字符和下划线", m.Name)
		}
		if seen[name] {
			return nil, errInvalid("重复的挂载名称 %q", name)
		}
		seen[name] = true
		prov := strings.ToLower(cmp.Or(strings.TrimSpace(m.Provider), "minio"))
		if prov != "minio" && prov != "s3" && prov != "oss" {
			return nil, errInvalid("挂载 provider 仅支持 minio / s3 / oss")
		}
		mode := strings.ToLower(cmp.Or(strings.TrimSpace(m.Mode), "ro"))
		if mode != "ro" && mode != "rw" {
			return nil, errInvalid("挂载 mode 仅支持 ro 或 rw")
		}
		prefix := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(m.Prefix), "\\", "/"), "/")
		if strings.Contains(prefix, "..") || strings.HasPrefix(prefix, "_") {
			return nil, errInvalid("挂载前缀 %q 非法", m.Prefix)
		}
		mountPath := strings.TrimSpace(m.MountPath)
		if mountPath == "" {
			mountPath = "mounts/" + name
		}
		if _, ok := cleanProbeRelPath(mountPath); !ok {
			return nil, errInvalid("挂载路径 %q 必须位于工作区内部相对路径", mountPath)
		}
		out = append(out, domain.WorkspaceMount{
			Name:         name,
			Provider:     prov,
			Bucket:       strings.TrimSpace(m.Bucket),
			Prefix:       prefix,
			MountPath:    mountPath,
			Mode:         mode,
			EnvProfileID: strings.TrimSpace(m.EnvProfileID),
		})
	}
	return out, nil
}

func resolveSafeMinIOMountPrefix(ns string, target domain.WorkspaceMount) (string, error) {
	prov := strings.ToLower(strings.TrimSpace(target.Provider))
	if prov != "" && prov != "minio" {
		return "", errUnavail("当前版本仅支持内置 MinIO 数据卷挂载，暂不支持外部 %q 存储", prov)
	}
	raw := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(target.Prefix), "\\", "/"), "/")
	if strings.Contains(raw, "..") {
		return "", errInvalid("挂载前缀 %q 非法", target.Prefix)
	}
	if strings.HasPrefix(raw, "_") {
		return "", errForbid("禁止挂载平台内部存储前缀 %q", raw)
	}
	tenantPrefix := ns + "/"
	var prefix string
	switch {
	case raw == "":
		prefix = tenantPrefix
	case strings.HasPrefix(raw, tenantPrefix), strings.HasPrefix(raw, "shared/"):
		prefix = raw
	default:
		prefix = tenantPrefix + raw
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return prefix, nil
}

func (s *HubService) mountArchiveSignature(ns, wsName, mountName, exp string) string {
	payload := strings.Join([]string{ns, wsName, mountName, exp}, "|")
	return hmacHex32(s.controlPlaneSigningKey("mount-archive"), payload)
}

func (s *HubService) SignedMountArchiveURL(atespace, wsName, mountName string, ttl time.Duration) string {
	ns := s.normalizeAtespace(atespace)
	exp := strconv.FormatInt(time.Now().UTC().Add(cmp.Or(ttl, 5*time.Minute)).Unix(), 10)
	sig := s.mountArchiveSignature(ns, wsName, mountName, exp)
	q := url.Values{}
	q.Set("atespace", ns)
	q.Set("workspace", wsName)
	q.Set("mount", mountName)
	q.Set("exp", exp)
	q.Set("sig", sig)
	return fmt.Sprintf("%s/internal/bridge/mount-archive?%s", s.cfg.BridgeBaseURL(), q.Encode())
}

func (s *HubService) VerifyMountArchiveSignature(atespace, wsName, mountName, expRaw, sig string) bool {
	ns := s.normalizeAtespace(atespace)
	expUnix, err := strconv.ParseInt(strings.TrimSpace(expRaw), 10, 64)
	if err != nil || time.Now().UTC().Unix() > expUnix || strings.TrimSpace(sig) == "" {
		return false
	}
	expected := s.mountArchiveSignature(ns, strings.TrimSpace(wsName), strings.TrimSpace(mountName), strings.TrimSpace(expRaw))
	return hmac.Equal([]byte(expected), []byte(strings.TrimSpace(sig)))
}

// BuildWorkspaceMountArchive packs a tenant-scoped object-store prefix into a tar.gz archive for zero-privilege sandbox sync.
// Credentials never leave the control plane.
func (s *HubService) BuildWorkspaceMountArchive(ctx context.Context, atespace, wsName, mountName string) ([]byte, error) {
	if s.store == nil {
		return nil, errUnavail("对象存储未启用")
	}
	ns := s.normalizeAtespace(atespace)
	rec, err := s.findUserWorkspaceRecord(ctx, ns, wsName)
	if err != nil || rec == nil {
		return nil, errNotFound("workspace %q not found", wsName)
	}
	var target *domain.WorkspaceMount
	for i := range rec.Mounts {
		if rec.Mounts[i].Name == mountName {
			target = &rec.Mounts[i]
			break
		}
	}
	if target == nil {
		return nil, errNotFound("mount %q not found on workspace %q", mountName, wsName)
	}
	prefix, perr := resolveSafeMinIOMountPrefix(ns, *target)
	if perr != nil {
		return nil, perr
	}
	objs, err := s.store.ListObjects(ctx, prefix)
	if err != nil {
		return nil, errUp(err)
	}
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	var total int64
	count := 0
	for _, obj := range objs {
		if count >= maxMountSyncFiles || total+obj.Size > maxMountSyncBytes {
			break
		}
		rel := strings.TrimPrefix(obj.Key, prefix)
		rel = strings.TrimLeft(rel, "/")
		cleanRel, ok := cleanProbeRelPath(rel)
		if !ok {
			continue
		}
		data, _, gerr := s.store.GetObject(ctx, obj.Key)
		if gerr != nil {
			continue
		}
		if err := tw.WriteHeader(&tar.Header{
			Name:    cleanRel,
			Mode:    0o644,
			Size:    int64(len(data)),
			ModTime: obj.LastModified,
		}); err != nil {
			_ = tw.Close()
			_ = gw.Close()
			return nil, errUp(err)
		}
		if _, err := tw.Write(data); err != nil {
			_ = tw.Close()
			_ = gw.Close()
			return nil, errUp(err)
		}
		total += int64(len(data))
		count++
	}
	if err := firstErr(tw.Close(), gw.Close()); err != nil {
		return nil, errUp(err)
	}
	return buf.Bytes(), nil
}

func (s *HubService) syncWorkspaceMountsToSandbox(ctx context.Context, ns, taskName, sid, sbTask string, mounts []domain.WorkspaceMount) {
	if s.store == nil || len(mounts) == 0 {
		return
	}
	wsName := ""
	if scStore, ok := s.meta.(sessionConfigStore); ok {
		if sc, err := scStore.GetSessionConfig(ctx, ns, taskName, sid); err == nil && sc != nil {
			wsName = sc.WorkspaceName
		}
	}
	if wsName == "" {
		if ha, err := s.getHarnessAgent(ctx, ns, taskName); err == nil && ha != nil {
			wsName = ha.WorkspaceName
		}
	}
	if wsName == "" {
		return
	}
	for _, m := range mounts {
		if m.Provider != "" && m.Provider != "minio" {
			continue
		}
		syncURL := s.SignedMountArchiveURL(ns, wsName, m.Name, 5*time.Minute)
		args, _ := json.Marshal(map[string]any{"url": syncURL, "mount_path": m.MountPath})
		mctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		out, code, err := s.dispatchInternalToolExec(mctx, ns, sbTask, taskName, sid, builtin.InternalToolMountSync, string(args), nil, 25)
		cancel()
		if err != nil || code != 0 {
			s.log.Warn("workspace mount sync failed", "atespace", ns, "workspace", wsName, "mount", m.Name, "code", code, "err", err, "out", out)
		}
	}
}

type WorkspaceMountObject struct {
	Key          string    `json:"key"`
	Size         int64     `json:"size"`
	LastModified time.Time `json:"last_modified"`
}

// ListWorkspaceMountObjects allows callers or Harness tools to inspect mounted object-store data on demand without syncing gigabytes.
func (s *HubService) ListWorkspaceMountObjects(ctx context.Context, atespace, wsName, mountName, subPrefix string, limit int) ([]WorkspaceMountObject, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) ([]WorkspaceMountObject, error) {
		if s.store == nil {
			return nil, errUnavail("对象存储未启用")
		}
		rec, err := s.findUserWorkspaceRecord(ctx, ns, wsName)
		if err != nil || rec == nil {
			return nil, errNotFound("workspace %q not found", wsName)
		}
		var target *domain.WorkspaceMount
		for i := range rec.Mounts {
			if rec.Mounts[i].Name == mountName {
				target = &rec.Mounts[i]
				break
			}
		}
		if target == nil {
			return nil, errNotFound("mount %q not found", mountName)
		}
		basePrefix, perr := resolveSafeMinIOMountPrefix(ns, *target)
		if perr != nil {
			return nil, perr
		}
		cleanSub := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(subPrefix), "\\", "/"), "/")
		if strings.Contains(cleanSub, "..") {
			return nil, errInvalid("非法的子目录前缀 %q", subPrefix)
		}
		fullPrefix := basePrefix + cleanSub
		objs, err := s.store.ListObjects(ctx, fullPrefix)
		if err != nil {
			return nil, errUp(err)
		}
		capN := min(cmp.Or(max(limit, 0), 100), 500)
		out := make([]WorkspaceMountObject, 0, min(len(objs), capN))
		for _, o := range objs {
			if len(out) >= capN {
				break
			}
			out = append(out, WorkspaceMountObject{
				Key:          strings.TrimPrefix(o.Key, basePrefix),
				Size:         o.Size,
				LastModified: o.LastModified,
			})
		}
		return out, nil
	})
}
