package workspace

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

var (
	CPUQuantityRegexp       = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?m?$`)
	MemQuantityRegexp       = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?(Ki|Mi|Gi|Ti|K|M|G|T)?$`)
	ResourceSuffixRegexp    = regexp.MustCompile(`^[0-9]+(p[0-9]+)?m?-[0-9]+(p[0-9]+)?(ki|mi|gi|ti|k|m|g|t)?$`)
	TemplateRevSuffixRegexp = regexp.MustCompile(`^r[0-9a-f]{6}$`)
)

func ValidateResourceLimits(cpu, mem string) error {
	if cpu != "" && !CPUQuantityRegexp.MatchString(cpu) {
		return fmt.Errorf("%w: cpu_limit 格式不合法（示例：500m、1、2、4）", domain.ErrInvalidArgument)
	}
	if mem != "" && !MemQuantityRegexp.MatchString(mem) {
		return fmt.Errorf("%w: memory_limit 格式不合法（示例：512Mi、1Gi、2Gi、4Gi）", domain.ErrInvalidArgument)
	}
	return nil
}

func SystemNameForResources(baseWS, cpu, mem string) string {
	if (cpu == "" || cpu == "2") && (mem == "" || mem == "2Gi") {
		return baseWS
	}
	tok := func(v, def string) string {
		return strings.ReplaceAll(strings.ToLower(cmp.Or(strings.TrimSpace(v), def)), ".", "p")
	}
	return fmt.Sprintf("%s-%s-%s", baseWS, tok(cpu, "2"), tok(mem, "2Gi"))
}

// ImageHash6 returns a stable 6-hex-character fingerprint for an image reference.
func ImageHash6(image string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(image)))
	return hex.EncodeToString(sum[:])[:6]
}

// VersionedSystemName appends a deterministic image hash suffix when an existing
// system workspace is bound to a different base image.
func VersionedSystemName(baseWS, image string) string {
	return fmt.Sprintf("%s-i%s", baseWS, ImageHash6(image))
}

func IsSystemName(n string) bool {
	return n == "platform-go-ws" || n == "platform-omp-ws" || n == "platform-pi-ws" || n == "platform-ai-client" ||
		strings.HasPrefix(n, "platform-go-ws-") || strings.HasPrefix(n, "platform-omp-ws-") ||
		strings.HasPrefix(n, "platform-pi-ws-") || strings.HasPrefix(n, "ws-tpl-")
}

func TemplateSlug(id string) string {
	s := strings.TrimSpace(id)
	if len(s) > 35 {
		s = s[:35]
	}
	return strings.TrimRight(s, "-")
}

func TemplateDefaultName(tpl domain.AgentTemplate) string {
	h, files := sha256.New(), slices.Clone(tpl.Files)
	_, _ = io.WriteString(h, "base="+tpl.BaseRunner+"\nimage="+tpl.DefaultImage+"\n")
	slices.SortFunc(files, func(a, b domain.TemplateFile) int { return cmp.Compare(a.Path, b.Path) })
	for _, f := range files {
		_, _ = io.WriteString(h, "file="+f.Path+"\x00"+f.Content+"\x00")
	}
	return fmt.Sprintf("ws-tpl-%s-r%s", TemplateSlug(tpl.ID), hex.EncodeToString(h.Sum(nil))[:6])
}

func IsForTemplate(wsName, templateID string) bool {
	bases := []string{"ws-tpl-" + templateID}
	if slug := "ws-tpl-" + TemplateSlug(templateID); slug != bases[0] {
		bases = append(bases, slug)
	}
	for _, base := range bases {
		if wsName == base {
			return true
		}
		if rest, ok := strings.CutPrefix(wsName, base+"-"); ok {
			pre, suf, cut := strings.Cut(rest, "-")
			if ResourceSuffixRegexp.MatchString(rest) || TemplateRevSuffixRegexp.MatchString(rest) ||
				(cut && TemplateRevSuffixRegexp.MatchString(pre) && ResourceSuffixRegexp.MatchString(suf)) {
				return true
			}
		}
	}
	return false
}

func CleanPresetFiles(files []domain.TemplateFile, skipEmpty bool) ([]domain.TemplateFile, error) {
	out := make([]domain.TemplateFile, 0, len(files))
	for _, f := range files {
		p := strings.TrimLeft(strings.TrimSpace(f.Path), "/")
		if skipEmpty && p == "" && strings.TrimSpace(f.Content) == "" {
			continue
		}
		if p == "" || strings.Contains(p, "..") || strings.HasPrefix(p, ".ax/") {
			return nil, fmt.Errorf("%w: 非法文件路径 %q", domain.ErrInvalidArgument, f.Path)
		}
		out = append(out, domain.TemplateFile{Path: p, Content: f.Content})
	}
	return out, nil
}

func ShellDownloadCmd(u, dst string) string {
	return fmt.Sprintf(`(if command -v curl >/dev/null 2>&1; then curl -fsSL '%s' -o '%s'; elif command -v wget >/dev/null 2>&1; then wget -qO '%s' '%s'; elif command -v python3 >/dev/null 2>&1; then python3 -c "import urllib.request; urllib.request.urlretrieve('%s', '%s')"; else exit 1; fi) && chmod 0755 '%s'`, u, dst, dst, u, u, dst, dst)
}

// BridgeBootCmd builds the sandbox entrypoint command that skips re-downloading agent-bridge
// whenever the baked image binary or cached runtime binary already matches wantSHA256.
func BridgeBootCmd(wsPath, downloadURL, wantSHA256 string) string {
	ws := strings.TrimRight(cmp.Or(strings.TrimSpace(wsPath), "/workspace"), "/")
	const bridgeDir = "/tmp/.ax-bridge"
	tmpBridge, finalBridge := bridgeDir+"/agent-bridge.new", bridgeDir+"/agent-bridge"
	shaCheck := ""
	if sha := strings.TrimSpace(wantSHA256); sha != "" {
		shaCheck = fmt.Sprintf(
			"if command -v sha256sum >/dev/null 2>&1; then "+
				"if [ -x /usr/local/bin/agent-bridge ] && [ \"$(sha256sum /usr/local/bin/agent-bridge 2>/dev/null | cut -d' ' -f1)\" = '%s' ]; then exec /usr/local/bin/agent-bridge; fi; "+
				"if [ -x '%s' ] && [ \"$(sha256sum '%s' 2>/dev/null | cut -d' ' -f1)\" = '%s' ]; then exec '%s'; fi; "+
				"fi; ",
			sha, finalBridge, finalBridge, sha, finalBridge,
		)
	}
	return fmt.Sprintf(
		"mkdir -p '%s' '%s/outputs'; %s(%s && mv -f '%s' '%s') 2>/dev/null || true; if [ -x '%s' ]; then exec '%s'; else exec /usr/local/bin/agent-bridge; fi",
		bridgeDir, ws, shaCheck, ShellDownloadCmd(downloadURL, tmpBridge), tmpBridge, finalBridge, finalBridge, finalBridge,
	)
}

func FileMaps(files []domain.TemplateFile, head ...any) []any {
	out := append(make([]any, 0, len(head)+len(files)), head...)
	for _, f := range files {
		out = append(out, map[string]any{"path": f.Path, "content": f.Content})
	}
	return out
}

func GitMaps(repos []domain.WorkspaceGitRepo) []any {
	out := make([]any, 0, len(repos))
	for _, g := range repos {
		e := map[string]any{"name": g.Name, "repo": g.Repo, "depth": g.Depth}
		if g.Dir != "" {
			e["dir"] = g.Dir
		}
		if g.Ref != "" {
			e["ref"] = g.Ref
		}
		out = append(out, e)
	}
	return out
}

func AXResource(kind, ns, name string, spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": "ax.io/v1alpha1", "kind": kind, "metadata": map[string]any{"name": name, "atespace": ns}, "spec": spec}
}

func AXProfile(img, cpu, mem string) map[string]any {
	return map[string]any{"image": img, "resources": map[string]any{"limits": map[string]any{"cpu": cpu, "memory": mem}}}
}
