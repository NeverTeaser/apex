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
	skillBundlePrefix = "_skill_bundles/"
	skillBundleScheme = "skill-bundle://"
	MaxSkillZipBytes  = 50 << 20
	MaxSkillZipFiles  = 2000
)

var skillBundleIDRegexp = regexp.MustCompile(`^skb-[a-f0-9]{12,32}$`)

type SkillZipUploadOptions struct {
	ID          string
	TenantID    string
	Name        string
	Slug        string
	Description string
	Category    string
	Version     string
	IsShared    *bool
	Filename    string
	ZipData     []byte
}

type SkillZipUploadResult struct {
	Skills     []domain.Skill `json:"skills"`
	FileCounts map[string]int `json:"file_counts"`
}

type parsedZipEntry struct {
	relPath string
	data    []byte
	exec    bool
}

type extractedSkillPackage struct {
	defaultSlug string
	skillMD     string
	files       []parsedZipEntry
}

func (s *HubService) SkillBundleSignature(bundleID string) string {
	return hmacHex32(s.controlPlaneSigningKey("skill-bundle"), strings.TrimSpace(bundleID))
}

func (s *HubService) VerifySkillBundleSignature(bundleID, sig string) bool {
	return skillBundleIDRegexp.MatchString(bundleID) && hmac.Equal([]byte(s.SkillBundleSignature(bundleID)), []byte(sig))
}

// SkillBundleDownloadURL expands internal "skill-bundle://<id>" references to signed internal HTTP URLs
// reachable by agent-bridge inside sandboxes; external http(s):// URLs pass through unchanged.
func (s *HubService) SkillBundleDownloadURL(bundleRef string) string {
	ref := strings.TrimSpace(bundleRef)
	if ref == "" {
		return ""
	}
	if id, ok := strings.CutPrefix(ref, skillBundleScheme); ok {
		id = strings.TrimSpace(id)
		if !skillBundleIDRegexp.MatchString(id) {
			return ""
		}
		return fmt.Sprintf("%s/internal/skill-bundles/%s/%s", s.cfg.BridgeBaseURL(), s.SkillBundleSignature(id), id)
	}
	return ref
}

func (s *HubService) GetSkillBundle(ctx context.Context, bundleID string) ([]byte, error) {
	if err := firstErr(rejectf(s.store == nil, errUna, "MinIO unavailable"), invalidIf(!skillBundleIDRegexp.MatchString(bundleID), "invalid skill bundle id")); err != nil {
		return nil, err
	}
	data, _, err := s.store.GetObject(ctx, skillBundlePrefix+bundleID+".tar.gz")
	if err != nil {
		return nil, errNotFound("load skill bundle %s: %v", bundleID, err)
	}
	return data, nil
}

func (s *HubService) UploadSkillZip(ctx context.Context, opts SkillZipUploadOptions) (SkillZipUploadResult, error) {
	return withTenant(ctx, s, opts.TenantID, "developer", true, func(ns string) (SkillZipUploadResult, error) {
		if err := firstErr(
			rejectf(s.store == nil, errUna, "MinIO 对象存储未启用，无法上传 Skill 压缩包"),
			invalidIf(len(opts.ZipData) == 0, "请上传非空的 .zip 压缩包"),
			invalidIf(int64(len(opts.ZipData)) > MaxSkillZipBytes, "Skill 压缩包超过大小上限 (50 MiB)"),
		); err != nil {
			return SkillZipUploadResult{}, err
		}
		pkgs, err := parseSkillZipPackages(opts.Filename, opts.ZipData)
		if err != nil {
			return SkillZipUploadResult{}, err
		}
		if opts.ID != "" && len(pkgs) > 1 {
			return SkillZipUploadResult{}, errInvalid("更新已有 Skill 时，ZIP 中仅允许包含 1 个 Skill（检测到 %d 个）", len(pkgs))
		}
		if err := s.store.EnsureBucket(ctx); err != nil {
			return SkillZipUploadResult{}, errUp(err)
		}
		out := SkillZipUploadResult{Skills: make([]domain.Skill, 0, len(pkgs)), FileCounts: make(map[string]int, len(pkgs))}
		for _, pkg := range pkgs {
			bundleID, err := s.storeSkillBundleTarGz(ctx, pkg.files)
			if err != nil {
				return SkillZipUploadResult{}, err
			}
			fm := parseSkillFrontmatter(pkg.skillMD)
			single := len(pkgs) == 1
			name := defaultStr(pick(single, strings.TrimSpace(opts.Name), ""), defaultStr(fm["name"], defaultStr(pkg.defaultSlug, strings.TrimSuffix(path.Base(opts.Filename), path.Ext(opts.Filename)))))
			slug := defaultStr(pick(single, strings.TrimSpace(opts.Slug), ""), defaultStr(pkg.defaultSlug, fm["name"]))
			desc := defaultStr(pick(single, strings.TrimSpace(opts.Description), ""), fm["description"])
			cat := defaultStr(strings.TrimSpace(opts.Category), defaultStr(fm["category"], "general"))
			ver := defaultStr(strings.TrimSpace(opts.Version), defaultStr(fm["version"], "1.0.0"))
			saved, err := s.UpsertSkill(ctx, domain.UpsertSkillRequest{
				ID:          pick(single, strings.TrimSpace(opts.ID), ""),
				TenantID:    pick(strings.TrimSpace(opts.TenantID) != "", opts.TenantID, ns),
				Slug:        slug,
				Name:        name,
				Description: desc,
				Category:    cat,
				Content:     pkg.skillMD,
				SourceType:  "local",
				BundleURL:   skillBundleScheme + bundleID,
				Version:     ver,
				IsShared:    opts.IsShared,
			})
			if err != nil {
				return SkillZipUploadResult{}, err
			}
			out.Skills = append(out.Skills, saved)
			out.FileCounts[saved.ID] = len(pkg.files)
		}
		return out, nil
	})
}

func (s *HubService) storeSkillBundleTarGz(ctx context.Context, files []parsedZipEntry) (string, error) {
	var buf bytes.Buffer
	gw, now := gzip.NewWriter(&buf), time.Now().UTC()
	tw := tar.NewWriter(gw)
	for _, f := range files {
		mode := int64(0o644)
		if f.exec {
			mode = 0o755
		}
		if err := tw.WriteHeader(&tar.Header{Name: f.relPath, Mode: mode, Size: int64(len(f.data)), ModTime: now}); err != nil {
			return "", errUp(err)
		}
		if _, err := tw.Write(f.data); err != nil {
			return "", errUp(err)
		}
	}
	if err := firstErr(tw.Close(), gw.Close()); err != nil {
		return "", errUp(err)
	}
	bundleID := "skb-" + strings.TrimPrefix(NewReqID(), "req-")
	if err := s.store.PutObject(ctx, skillBundlePrefix+bundleID+".tar.gz", "application/gzip", buf.Bytes()); err != nil {
		return "", errUp(err)
	}
	return bundleID, nil
}

func parseSkillZipPackages(filename string, raw []byte) ([]extractedSkillPackage, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, errInvalid("无法解析 ZIP 文件: %v", err)
	}
	entries := make([]parsedZipEntry, 0, len(zr.File))
	seen := map[string]bool{}
	var totalBytes int64
	for _, zf := range zr.File {
		fi := zf.FileInfo()
		if fi.IsDir() || fi.Mode()&0o170000 == 0o120000 { // skip directories and symlinks
			continue
		}
		rawName := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(zf.Name), "\\", "/"), "/")
		if rawName == "" || strings.HasPrefix(rawName, "__MACOSX/") || path.Base(rawName) == ".DS_Store" {
			continue
		}
		clean, serr := sanitizeBundleRelPath(rawName)
		if serr != nil {
			return nil, serr
		}
		if seen[clean] {
			continue
		}
		rc, oerr := zf.Open()
		if oerr != nil {
			return nil, errInvalid("读取 ZIP 条目 %q 失败: %v", zf.Name, oerr)
		}
		data, rerr := io.ReadAll(io.LimitReader(rc, MaxSkillZipBytes+1))
		_ = rc.Close()
		if rerr != nil {
			return nil, errInvalid("读取 ZIP 条目 %q 失败: %v", zf.Name, rerr)
		}
		totalBytes += int64(len(data))
		if len(entries) >= MaxSkillZipFiles {
			return nil, errInvalid("Skill ZIP 文件数量超过上限 (%d)", MaxSkillZipFiles)
		}
		if totalBytes > MaxSkillZipBytes {
			return nil, errInvalid("Skill ZIP 解压后总大小超过上限 (50 MiB)")
		}
		isExec := (fi.Mode()&0o111 != 0) || strings.HasSuffix(strings.ToLower(clean), ".sh") || strings.HasSuffix(strings.ToLower(clean), ".py")
		seen[clean] = true
		entries = append(entries, parsedZipEntry{relPath: clean, data: data, exec: isExec})
	}
	if len(entries) == 0 {
		return nil, errInvalid("ZIP 压缩包中没有有效文件")
	}

	// If all entries share a single top-level directory, strip it unless that directory contains multiple nested skills.
	wrapperName := ""
	for {
		top, allUnderSame := singleTopDir(entries)
		if !allUnderSame {
			break
		}
		// Keep stripping one wrapper layer if either root of that dir has SKILL.md OR it wraps multiple skill subdirs.
		stripped := stripPrefixEntries(entries, top+"/")
		if hasSkillMDAtOrBelow(stripped) {
			wrapperName = top
			entries = stripped
			if hasRootSkillMD(entries) {
				break
			}
			continue
		}
		break
	}

	// Case 1: Root has SKILL.md -> single skill package.
	if idx := findRootSkillMD(entries); idx >= 0 {
		return []extractedSkillPackage{{
			defaultSlug: defaultStr(wrapperName, strings.TrimSuffix(path.Base(filename), path.Ext(filename))),
			skillMD:     string(entries[idx].data),
			files:       entries,
		}}, nil
	}

	// Case 2: Multiple top-level directories, each with its own SKILL.md -> batch import.
	byTop := map[string][]parsedZipEntry{}
	var order []string
	for _, e := range entries {
		dir, rest, ok := strings.Cut(e.relPath, "/")
		if !ok || dir == "" || rest == "" {
			continue
		}
		if _, exists := byTop[dir]; !exists {
			order = append(order, dir)
		}
		byTop[dir] = append(byTop[dir], parsedZipEntry{relPath: rest, data: e.data, exec: e.exec})
	}
	slices.Sort(order)
	var pkgs []extractedSkillPackage
	for _, dir := range order {
		sub := byTop[dir]
		if idx := findRootSkillMD(sub); idx >= 0 {
			pkgs = append(pkgs, extractedSkillPackage{
				defaultSlug: dir,
				skillMD:     string(sub[idx].data),
				files:       sub,
			})
		}
	}
	if len(pkgs) == 0 {
		return nil, errInvalid("ZIP 压缩包中未找到 SKILL.md（请确保根目录或子目录包含 SKILL.md）")
	}
	return pkgs, nil
}

func singleTopDir(entries []parsedZipEntry) (string, bool) {
	top := ""
	for _, e := range entries {
		dir, _, ok := strings.Cut(e.relPath, "/")
		if !ok || dir == "" {
			return "", false
		}
		if top == "" {
			top = dir
		} else if dir != top {
			return "", false
		}
	}
	return top, top != ""
}

func stripPrefixEntries(entries []parsedZipEntry, prefix string) []parsedZipEntry {
	out := make([]parsedZipEntry, 0, len(entries))
	for _, e := range entries {
		if rest, ok := strings.CutPrefix(e.relPath, prefix); ok && rest != "" {
			out = append(out, parsedZipEntry{relPath: rest, data: e.data, exec: e.exec})
		}
	}
	return out
}

func findRootSkillMD(entries []parsedZipEntry) int {
	for i, e := range entries {
		if !strings.Contains(e.relPath, "/") && strings.EqualFold(e.relPath, "SKILL.md") {
			return i
		}
	}
	return -1
}

func hasRootSkillMD(entries []parsedZipEntry) bool { return findRootSkillMD(entries) >= 0 }

func hasSkillMDAtOrBelow(entries []parsedZipEntry) bool {
	for _, e := range entries {
		if strings.EqualFold(path.Base(e.relPath), "SKILL.md") {
			return true
		}
	}
	return false
}

func parseSkillFrontmatter(content string) map[string]string {
	out := map[string]string{}
	trimmed := strings.TrimSpace(content)
	rest, ok := strings.CutPrefix(trimmed, "---")
	if !ok {
		return out
	}
	fm, _, ok := strings.Cut(rest, "\n---")
	if !ok {
		return out
	}
	for _, line := range strings.Split(fm, "\n") {
		k, v, found := strings.Cut(strings.TrimSpace(line), ":")
		if !found {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.Trim(strings.TrimSpace(v), `"'`)
		if key != "" && val != "" {
			out[key] = val
		}
	}
	return out
}
