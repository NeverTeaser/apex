package service

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	wsBundlePrefix   = "_ws_bundles/"
	MaxWSBundleBytes = 100 << 20
	MaxWSBundleFiles = 4000
)

var (
	bundleIDRegexp      = regexp.MustCompile(`^wsb-[a-f0-9]{12,32}$`)
	safeTargetDirRegexp = regexp.MustCompile(`^[a-zA-Z0-9._/@+-]+$`)
	protectedTargetDirs = []string{"/bin", "/sbin", "/lib", "/lib64", "/usr", "/etc", "/proc", "/sys", "/dev", "/workspace/.ax"}
)

type BundleInputFile struct {
	RelPath string
	Content []byte
}

func sanitizeBundleRelPath(raw string) (string, error) {
	p := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/")
	c := path.Clean(p)
	return c, firstErr(
		invalidIf(p == "", "empty file path"),
		invalidIf(c == "." || c == ".." || strings.HasPrefix(c, "../") || strings.Contains("/"+c+"/", "/../"), "illegal relative path %q", raw),
		invalidIf(c == ".ax" || strings.HasPrefix(c, ".ax/"), "reserved path %q", raw),
	)
}
func ResolveBundleTargetDir(raw string) (string, string, error) {
	if s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"); s == "" || s == "." || s == "/workspace" || s == "/workspace/" {
		return "", "/workspace", nil
	} else if !safeTargetDirRegexp.MatchString(s) { // INV-25: Reject shell/Python metacharacters (quotes, $, backticks, semicolons, newlines).
		return "", "", fmt.Errorf("target path contains unsafe characters: %q", raw)
	} else if strings.HasPrefix(s, "/") {
		clean := path.Clean(s)
		if strings.Contains(s, "..") || clean == "/" {
			return "", "", fmt.Errorf("不允许释放到非法或根目录路径 %q", raw)
		} else if slices.ContainsFunc(protectedTargetDirs, func(b string) bool { return clean == b || strings.HasPrefix(clean, b+"/") }) {
			return "", "", fmt.Errorf("不允许释放到系统受保护路径 %q", clean)
		}
		return pick(clean == "/workspace", "", clean), clean, nil
	} else if rel, err := sanitizeBundleRelPath(s); err != nil {
		return "", "", err
	} else {
		return rel, "/workspace/" + rel, nil
	}
}
func (s *HubService) CreateWorkspaceBundle(ctx context.Context, inputs []BundleInputFile, extractZip bool) (domain.WorkspaceUploadBundle, error) {
	if err := firstErr(rejectf(s.store == nil, errUna, "MinIO 对象存储未启用，无法上传文件"), invalidIf(len(inputs) == 0, "请至少选择一个文件或目录")); err != nil {
		return domain.WorkspaceUploadBundle{}, err
	}
	var buf bytes.Buffer
	gw, now := gzip.NewWriter(&buf), time.Now().UTC()
	tw, seen, fileCount, totalBytes, sample := tar.NewWriter(gw), map[string]bool{}, 0, int64(0), make([]string, 0, 12)
	addEntry := func(rel string, data []byte) error {
		clean, err := sanitizeBundleRelPath(rel)
		if err != nil || seen[clean] {
			return err
		}
		totalBytes += int64(len(data))
		if err := firstErr(invalidIf(fileCount >= MaxWSBundleFiles, "上传文件数量超过上限 (%d)", MaxWSBundleFiles), invalidIf(totalBytes > MaxWSBundleBytes, "上传内容总大小超过上限 (100 MiB)")); err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: clean, Mode: 0o644, Size: int64(len(data)), ModTime: now}); err != nil {
			return err
		} else if _, err := tw.Write(data); err != nil {
			return err
		}
		seen[clean] = true
		fileCount++
		appendIf(&sample, len(sample) < 12, clean)
		return nil
	}
	for _, f := range inputs {
		if extractZip && strings.HasSuffix(strings.ToLower(strings.TrimSpace(f.RelPath)), ".zip") {
			zr, err := zip.NewReader(bytes.NewReader(f.Content), int64(len(f.Content)))
			if err != nil {
				return domain.WorkspaceUploadBundle{}, errInvalid("解压 zip %q 失败: %v", f.RelPath, err)
			}
			for _, zf := range zr.File {
				if zf.FileInfo().IsDir() || strings.HasPrefix(zf.Name, "__MACOSX/") {
					continue
				}
				rc, err := zf.Open()
				var data []byte
				if err == nil {
					data, err = io.ReadAll(io.LimitReader(rc, MaxWSBundleBytes+1))
					_ = rc.Close()
				}
				if err != nil {
					return domain.WorkspaceUploadBundle{}, errInvalid("读取 zip 条目 %q 失败: %v", zf.Name, err)
				} else if err := addEntry(zf.Name, data); err != nil {
					return domain.WorkspaceUploadBundle{}, err
				}
			}
		} else if err := addEntry(f.RelPath, f.Content); err != nil {
			return domain.WorkspaceUploadBundle{}, err
		}
	}
	if err := firstErr(invalidIf(fileCount == 0, "没有可打包的有效文件"), tw.Close(), gw.Close()); err != nil {
		return domain.WorkspaceUploadBundle{}, err
	}
	bundleID := "wsb-" + strings.TrimPrefix(NewReqID(), "req-")
	if err := s.store.EnsureBucket(ctx); err != nil {
		return domain.WorkspaceUploadBundle{}, errUp(err)
	} else if err := s.store.PutObject(ctx, wsBundlePrefix+bundleID+".tar.gz", "application/gzip", buf.Bytes()); err != nil {
		return domain.WorkspaceUploadBundle{}, errUp(err)
	}
	return domain.WorkspaceUploadBundle{BundleID: bundleID, FileCount: fileCount, TotalBytes: totalBytes, SampleFiles: sample}, nil
}
func (s *HubService) WorkspaceBundleSignature(bundleID string) string {
	return hmacHex32(s.controlPlaneSigningKey("ws-bundle"), strings.TrimSpace(bundleID))
}
func (s *HubService) VerifyWorkspaceBundleSignature(bundleID, sig string) bool {
	return bundleIDRegexp.MatchString(bundleID) && hmac.Equal([]byte(s.WorkspaceBundleSignature(bundleID)), []byte(sig))
}
func (s *HubService) GetWorkspaceBundle(ctx context.Context, bundleID string) ([]byte, error) {
	if err := firstErr(rejectf(s.store == nil, errUna, "MinIO unavailable"), invalidIf(!bundleIDRegexp.MatchString(bundleID), "invalid bundle id")); err != nil {
		return nil, err
	} else if data, _, err := s.store.GetObject(ctx, wsBundlePrefix+bundleID+".tar.gz"); err != nil {
		return nil, errNotFound("load bundle %s: %v", bundleID, err)
	} else {
		return data, nil
	}
}
