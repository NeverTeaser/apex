package runtime

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

type ActiveSkill struct{ Name, Description, Content string }

var (
	skillsMu     sync.Mutex
	skillsHashes = map[string]string{}
)

func SanitizeSkillName(s string) string {
	return strings.Map(func(r rune) rune {
		return If((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_', r, -1)
	}, strings.TrimSpace(strings.ToLower(s)))
}

func writeSkillFile(dir, rawName, rawContent, bundleURL, descPfx string) (bool, error) {
	name, content := SanitizeSkillName(rawName), strings.TrimSpace(rawContent)
	if name == "" || content == "" {
		return true, nil
	}
	skillDir := filepath.Join(dir, name)
	if err := os.MkdirAll(skillDir, 0o750); err != nil {
		return false, err
	}
	bundleOK := true
	if bURL := strings.TrimSpace(bundleURL); bURL != "" {
		if berr := downloadAndExtractSkillBundle(bURL, skillDir); berr != nil {
			bundleOK = false
			log.Printf("[agent-bridge] skill %q bundle download failed (%s): %v", name, bURL, berr)
		}
	}
	content = If(strings.HasPrefix(content, "---"), content, fmt.Sprintf("---\nname: %s\ndescription: %s %s\n---\n\n%s\n", name, descPfx, name, content))
	return bundleOK, os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o600)
}

func downloadAndExtractSkillBundle(bundleURL, destDir string) error {
	u, err := url.Parse(bundleURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid bundle url %q", bundleURL)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, bundleURL, nil)
	if err != nil {
		return err
	}
	cli := &http.Client{Timeout: 30 * time.Second, Transport: NewIPv4PreferredTransport()}
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	const maxBundleBytes = 50 << 20
	gz, err := gzip.NewReader(io.LimitReader(resp.Body, maxBundleBytes+1))
	if err != nil {
		return fmt.Errorf("gzip reader: %w", err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	cleanDest := filepath.Clean(destDir)
	sep := string(os.PathSeparator)
	var totalBytes int64
	fileCount := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("tar next: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeDir {
			continue // skip symlinks, hardlinks, devices
		}
		rel := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(hdr.Name), "\\", "/"), "/")
		cleanRel := filepath.Clean(rel)
		if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+sep) || filepath.IsAbs(cleanRel) {
			continue
		}
		target := filepath.Join(cleanDest, cleanRel)
		if target != cleanDest && !strings.HasPrefix(target, cleanDest+sep) {
			continue
		}
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
			continue
		}
		fileCount++
		if fileCount > 2000 {
			return fmt.Errorf("skill bundle exceeds max file count")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		data, rerr := io.ReadAll(io.LimitReader(tr, maxBundleBytes+1-totalBytes))
		if rerr != nil {
			return rerr
		}
		totalBytes += int64(len(data))
		if totalBytes > maxBundleBytes {
			return fmt.Errorf("skill bundle exceeds max extracted size")
		}
		perm := os.FileMode(0o644)
		if hdr.Mode&0o111 != 0 {
			perm = 0o755
		}
		if err := os.WriteFile(target, data, perm); err != nil {
			return err
		}
	}
	return nil
}

func CleanAndMaterializeSkills(dir string, skills []protocol.BridgeRuntimeSkill) error {
	h := sha256.New()
	for _, sk := range skills {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x1e", SanitizeSkillName(sk.Name), strings.TrimSpace(sk.Content), strings.TrimSpace(sk.BundleURL))
	}
	fp := fmt.Sprintf("%x", h.Sum(nil))
	fpFile := filepath.Join(dir, ".fingerprint")
	skillsMu.Lock()
	defer skillsMu.Unlock()
	if _, err := os.Stat(dir); skillsHashes[dir] == fp && ((len(skills) == 0 && os.IsNotExist(err)) || (len(skills) > 0 && err == nil)) {
		return nil
	}
	if len(skills) > 0 {
		if raw, rerr := os.ReadFile(fpFile); rerr == nil && strings.TrimSpace(string(raw)) == fp {
			skillsHashes[dir] = fp
			return nil
		}
	}
	_ = os.RemoveAll(dir)
	allBundlesOK := true
	for _, sk := range skills {
		ok, err := writeSkillFile(dir, sk.Name, sk.Content, sk.BundleURL, "Skill")
		if err != nil {
			return err
		}
		if !ok {
			allBundlesOK = false
		}
	}
	if allBundlesOK {
		if len(skills) > 0 {
			_ = os.WriteFile(fpFile, []byte(fp), 0o600)
		}
		skillsHashes[dir] = fp
	} else {
		delete(skillsHashes, dir)
	}
	return nil
}

func MaterializeSkills(dir, rawJSON string) error {
	if rawJSON = strings.TrimSpace(rawJSON); rawJSON == "" {
		return nil
	}
	var items []struct {
		Name      string `json:"name"`
		Content   string `json:"content"`
		BundleURL string `json:"bundle_url"`
	}
	var m map[string]string
	var err error
	if strings.HasPrefix(rawJSON, "[") {
		err = json.Unmarshal([]byte(rawJSON), &items)
	} else if err = json.Unmarshal([]byte(rawJSON), &m); err == nil {
		for k, v := range m {
			items = append(items, struct {
				Name      string `json:"name"`
				Content   string `json:"content"`
				BundleURL string `json:"bundle_url"`
			}{Name: k, Content: v})
		}
	}
	if err != nil {
		return fmt.Errorf("invalid AX_SKILLS_JSON: %w", err)
	}
	skillsMu.Lock()
	defer skillsMu.Unlock()
	delete(skillsHashes, dir)
	for _, sk := range items {
		if _, err := writeSkillFile(dir, sk.Name, sk.Content, sk.BundleURL, "Custom skill"); err != nil {
			return err
		}
	}
	return nil
}

func LoadSkillsFromDir(dir string) (out []ActiveSkill) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		skillDir := filepath.Join(dir, e.Name())
		if raw, err := os.ReadFile(filepath.Join(skillDir, "SKILL.md")); e.IsDir() && err == nil {
			if content, name := strings.TrimSpace(string(raw)), SanitizeSkillName(e.Name()); content != "" && name != "" {
				var extras []string
				_ = filepath.WalkDir(skillDir, func(p string, d os.DirEntry, werr error) error {
					if werr != nil {
						return werr
					}
					if d.IsDir() {
						return nil
					}
					rel, rerr := filepath.Rel(skillDir, p)
					if rerr == nil && !strings.EqualFold(rel, "SKILL.md") && len(extras) < 30 {
						extras = append(extras, filepath.ToSlash(rel))
					}
					return nil
				})
				fullContent := content
				if len(extras) > 0 {
					slices.Sort(extras)
					fullContent += fmt.Sprintf("\n\n[Bundled skill directory: %s]\nBundled files: %s", skillDir, strings.Join(extras, ", "))
				}
				out = append(out, ActiveSkill{Name: name, Description: ExtractSkillDescription(content, name), Content: fullContent})
			}
		}
	}
	slices.SortFunc(out, func(a, b ActiveSkill) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// SyncAgentsSkillsSymlinks mirrors managed skill directories from skillsDir into
// <targetRoot>/.agents/skills/<slug> via symlinks so standard "~/.agents/skills/<slug>/..."
// script references work out of the box without overwriting user-authored directories.
func SyncAgentsSkillsSymlinks(skillsDir, targetRoot string) {
	if strings.TrimSpace(skillsDir) == "" || strings.TrimSpace(targetRoot) == "" {
		return
	}
	agentsSkillsDir := filepath.Join(targetRoot, ".agents", "skills")
	entries, err := os.ReadDir(skillsDir)
	managed := make(map[string]bool, len(entries))
	if err == nil {
		for _, e := range entries {
			if e.IsDir() {
				managed[e.Name()] = true
			}
		}
	}
	if existing, rerr := os.ReadDir(agentsSkillsDir); rerr == nil {
		for _, e := range existing {
			if e.Type()&os.ModeSymlink == 0 || managed[e.Name()] {
				continue
			}
			linkPath := filepath.Join(agentsSkillsDir, e.Name())
			if dst, lerr := os.Readlink(linkPath); lerr == nil && strings.HasPrefix(dst, skillsDir+string(filepath.Separator)) {
				_ = os.Remove(linkPath)
			}
		}
	}
	if len(managed) == 0 {
		return
	}
	if os.MkdirAll(agentsSkillsDir, 0o750) != nil {
		return
	}
	for slug := range managed {
		src := filepath.Join(skillsDir, slug)
		dst := filepath.Join(agentsSkillsDir, slug)
		if info, serr := os.Lstat(dst); serr == nil {
			if info.Mode()&os.ModeSymlink == 0 {
				continue // preserve user-authored skill directory
			}
			if cur, lerr := os.Readlink(dst); lerr == nil && cur == src {
				continue
			}
			_ = os.Remove(dst)
		}
		_ = os.Symlink(src, dst)
	}
}

func ExtractSkillDescription(content, fallbackName string) string {
	if rest, ok := strings.CutPrefix(content, "---"); ok {
		if fm, _, ok := strings.Cut(rest, "\n---"); ok {
			for _, line := range strings.Split(fm, "\n") {
				if t := strings.TrimSpace(line); strings.HasPrefix(strings.ToLower(t), "description:") {
					if desc := strings.Trim(strings.TrimSpace(t[12:]), `"'`); desc != "" {
						return desc
					}
				}
			}
		}
	}
	return "Skill " + fallbackName
}

func WriteCollabSkill(skillsDir string) {
	exe, dir := ResolveSelfExecutable(), filepath.Join(skillsDir, "ax-hub-collab")
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(fmt.Sprintf("---\nname: ax-hub-collab\ndescription: Delegate to Agents and Team Board.\n---\n1. %s collab list\n2. %s collab call '<json>'\n3. %s collab board-post '<json>'\n4. %s collab board-read\n", exe, exe, exe, exe)), 0o600)
}

func WriteSwarmSkill(skillsDir string) {
	exe, dir := ResolveSelfExecutable(), filepath.Join(skillsDir, "ax-hub-swarm")
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(fmt.Sprintf("---\nname: ax-hub-swarm\ndescription: Collaborate on Apex Agent Swarm board.\n---\n1. %s swarm add '{\"name\":\"worker\",\"brief\":\"...\"}'\n2. %s swarm post '{\"text\":\"@coordinator [done] ...\"}'\n3. %s swarm read '{\"since\":0}'\n4. %s swarm status\n5. %s swarm plan '{...}'\n6. %s swarm kill '{\"name\":\"worker\"}'\n", exe, exe, exe, exe, exe, exe)), 0o600)
}
