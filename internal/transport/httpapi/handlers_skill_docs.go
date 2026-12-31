package httpapi

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/docs"
)

const (
	skillTemplateBrand   = "Apex Cloud"
	skillTemplateSlug    = "apex-cloud-agent"
	skillTemplateBaseURL = "https://apex.example.com/platform"
)

var skillZipModTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func skillSlugForBrand(brand string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(brand)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if b.Len() > 0 && !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "apex"
	}
	if !strings.HasSuffix(slug, "-agent") {
		slug += "-agent"
	}
	return slug
}

func sanitizeSkillBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\t \"'\\<>`") {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	cleanPath := strings.TrimRight(u.EscapedPath(), "/")
	return u.Scheme + "://" + u.Host + cleanPath
}

func renderSkillContent(raw []byte, brand, slug, baseURL string) []byte {
	out := string(raw)
	if baseURL != "" && baseURL != skillTemplateBaseURL {
		out = strings.ReplaceAll(out, skillTemplateBaseURL, baseURL)
	}
	if brand != "" && brand != skillTemplateBrand {
		out = strings.ReplaceAll(out, skillTemplateBrand, brand)
	}
	if slug != "" && slug != skillTemplateSlug {
		out = strings.ReplaceAll(out, skillTemplateSlug, slug)
	}
	return []byte(out)
}

func (s *Server) resolveSkillRenderParams(r *http.Request) (brand, slug, baseURL string) {
	brand = "Apex"
	if s != nil && s.svc != nil {
		if b := strings.TrimSpace(s.svc.BrandName()); b != "" {
			brand = b
		}
	}
	slug = skillSlugForBrand(brand)
	if r != nil && strings.TrimSpace(r.Host) != "" {
		baseURL = sanitizeSkillBaseURL(s.externalBaseURL(r))
	}
	if baseURL == "" {
		baseURL = skillTemplateBaseURL
	}
	return brand, slug, baseURL
}

func (s *Server) handleGetAgentSkillMarkdown(w http.ResponseWriter, r *http.Request) {
	raw, err := fs.ReadFile(docs.AgentSkillFS, "skill/SKILL.md")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "embedded agent skill not found")
		return
	}
	brand, slug, baseURL := s.resolveSkillRenderParams(r)
	rendered := renderSkillContent(raw, brand, slug, baseURL)
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=300")
	http.ServeContent(w, r, "SKILL.md", time.Time{}, bytes.NewReader(rendered))
}

func (s *Server) handleGetAgentSkillZip(w http.ResponseWriter, r *http.Request) {
	brand, slug, baseURL := s.resolveSkillRenderParams(r)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	walkErr := fs.WalkDir(docs.AgentSkillFS, "skill", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(p, "skill/")
		if rel == "" || strings.Contains(rel, "__pycache__") || strings.HasSuffix(rel, ".pyc") {
			return nil
		}
		raw, rerr := fs.ReadFile(docs.AgentSkillFS, p)
		if rerr != nil {
			return rerr
		}
		rendered := renderSkillContent(raw, brand, slug, baseURL)
		fh := &zip.FileHeader{
			Name:     path.Join(slug, rel),
			Method:   zip.Deflate,
			Modified: skillZipModTime,
		}
		if strings.HasSuffix(rel, ".py") || strings.HasSuffix(rel, ".sh") {
			fh.SetMode(0o755)
		} else {
			fh.SetMode(0o644)
		}
		fw, cerr := zw.CreateHeader(fh)
		if cerr != nil {
			return cerr
		}
		_, werr := fw.Write(rendered)
		return werr
	})
	closeErr := zw.Close()
	if walkErr != nil || closeErr != nil {
		writeError(w, http.StatusInternalServerError, "failed to package agent skill bundle")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", slug+".zip"))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}
