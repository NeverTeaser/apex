package runtime

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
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

type (
	profEntry struct {
		p *protocol.BridgeRuntimeProfile
		t time.Time
	}
	ProfileManager struct {
		mu                       sync.RWMutex
		cache                    map[string]profEntry
		platformURL, bridgeToken string
		httpClient               *http.Client
	}
)

func NewProfileManager(platformURL, bridgeToken string) *ProfileManager {
	return &ProfileManager{cache: map[string]profEntry{}, platformURL: strings.TrimRight(platformURL, "/"), bridgeToken: bridgeToken, httpClient: &http.Client{Timeout: 15 * time.Second}}
}

func (m *ProfileManager) Resolve(ctx context.Context, profileID, teamID string, wantVersion int64) (*protocol.BridgeRuntimeProfile, error) {
	if profileID, teamID = strings.TrimSpace(profileID), strings.TrimSpace(teamID); profileID == "" {
		return nil, nil
	}
	key := profileID + If(teamID != "", "@"+teamID, "")
	m.mu.RLock()
	e, ok := m.cache[key]
	m.mu.RUnlock()
	if ok && e.p != nil && (wantVersion <= 0 || e.p.ConfigVersion >= wantVersion) && (teamID == "" || time.Since(e.t) < 5*time.Second) {
		return e.p, nil
	}
	ep := m.platformURL + "/internal/bridge/profile?id=" + url.QueryEscape(profileID) + If(teamID != "", "&team_id="+url.QueryEscape(teamID), "")
	b, code, err := ReadHTTP(ctx, m.httpClient, http.MethodGet, ep, map[string]string{"X-Bridge-Token": m.bridgeToken}, nil, 4<<20)
	var prof protocol.BridgeRuntimeProfile
	if err != nil || code/100 != 2 || json.Unmarshal(b, &prof) != nil {
		return e.p, fmt.Errorf("fetch/decode bridge profile %s HTTP %d: %w %s", profileID, code, err, strings.TrimSpace(string(b)))
	}
	WithLock(&m.mu, func() { m.cache[key] = profEntry{&prof, time.Now()} })
	return &prof, nil
}

func ProfileIsolatedDirs(workspaceDir, profileID, runnerKind string) (string, string) {
	base := filepath.Join(workspaceDir, ".ax", "profiles", cmp.Or(SanitizeSkillName(profileID), "default"))
	return filepath.Join(base, runnerKind+"-home"), filepath.Join(base, runnerKind+"-sessions")
}

func BuildCallableAgentsHint(agents []protocol.BridgeRuntimeCallableAgent) string {
	if len(agents) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("You can delegate subtasks to authorized collaborator Agents via `hub_call_agent` (`async=true` + `hub_check_run` for parallel work):\n")
	for _, a := range agents {
		suf := If(a.Description != "", ": "+a.Description, "")
		if id := strings.TrimSpace(a.AgentID); id != "" {
			fmt.Fprintf(&b, "- [Smart Agent] %s (`target_agent_id=%q`)%s\n", cmp.Or(strings.TrimSpace(a.AgentName), id), id, suf)
		} else if tn := strings.TrimSpace(a.TaskName); tn != "" {
			fmt.Fprintf(&b, "- [Instance] %s (`task_name=%q`)%s\n", tn, tn, suf)
		}
	}
	return strings.TrimSpace(b.String())
}

func isBridgeReservedEnvKey(key string) bool {
	u := strings.ToUpper(strings.TrimSpace(key))
	return u == "" || strings.HasPrefix(u, "AX_") || strings.HasPrefix(u, "AI_") || strings.HasPrefix(u, "AGENT_") || strings.HasPrefix(u, "LD_") || u == "OPENAI_API_KEY" || u == "ANTHROPIC_API_KEY" || u == "PATH" || u == "HOME"
}

// MergeSessionEnv merges per-session environment overrides onto base env while blocking reserved system keys.
func MergeSessionEnv(base []string, overrides map[string]string) []string {
	if len(overrides) == 0 {
		return base
	}
	clean := make(map[string]string, len(overrides))
	for k, v := range overrides {
		key := strings.TrimSpace(k)
		if key != "" && !isBridgeReservedEnvKey(key) {
			clean[key] = v
		}
	}
	if len(clean) == 0 {
		return base
	}
	out := make([]string, 0, len(base)+len(clean))
	seen := make(map[string]bool, len(clean))
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok {
			if nv, has := clean[k]; has {
				if !seen[k] {
					out = append(out, k+"="+nv)
					seen[k] = true
				}
				continue
			}
		}
		out = append(out, kv)
	}
	for k, v := range clean {
		if !seen[k] {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// SessionMemoryDirName produces a collision-free, filesystem-safe directory name for a session ID
// (e.g. "a.b" and "ab" always map to distinct directories).
func SessionMemoryDirName(sid string) string {
	raw := NormalizeSessionKey(sid)
	sum := sha256.Sum256([]byte(raw))
	prefix := SanitizeSkillName(raw)
	if len(prefix) > 32 {
		prefix = prefix[:32]
	}
	return fmt.Sprintf("%s-%x", cmp.Or(prefix, "sess"), sum[:8])
}

func memoryFileSlug(m protocol.BridgeRuntimeMemory, idx int, used map[string]bool) string {
	base := SanitizeSkillName(m.Slug)
	if base == "" {
		base = SanitizeSkillName(m.Name)
	}
	if base == "" {
		seed := cmp.Or(strings.TrimSpace(m.ID), strings.TrimSpace(m.Name), fmt.Sprintf("memory-%d", idx+1))
		sum := sha256.Sum256([]byte(seed))
		base = fmt.Sprintf("mem-%x", sum[:6])
	}
	cand := base
	if used[cand] {
		seed := cmp.Or(strings.TrimSpace(m.ID), strings.TrimSpace(m.Name), fmt.Sprintf("%s-%d", base, idx+1))
		sum := sha256.Sum256([]byte(seed))
		cand = fmt.Sprintf("%s-%x", base, sum[:4])
		for used[cand] {
			cand += "x"
		}
	}
	used[cand] = true
	return cand
}

// ResolveMemorySlugs gives the index, files and read_memory a single namespace.
func ResolveMemorySlugs(memories []protocol.BridgeRuntimeMemory) []protocol.BridgeRuntimeMemory {
	out := slices.Clone(memories)
	used := make(map[string]bool, len(out))
	for i, m := range out {
		out[i].Slug = memoryFileSlug(m, i, used)
	}
	return out
}

// FetchMemoryBodies resolves a bounded batch of version-specific read keys.
// Do not include credentials or server response bodies in errors returned to a model.
func FetchMemoryBodies(ctx context.Context, platformURL, token string, keys []string) ([][]byte, error) {
	if len(keys) == 0 || len(keys) > 16 {
		return nil, fmt.Errorf("invalid memory batch size")
	}
	payload, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	cli := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	raw, status, err := ReadHTTP(ctx, cli, http.MethodPost, strings.TrimRight(platformURL, "/")+"/internal/bridge/memory-bodies", map[string]string{"Content-Type": "application/json", "X-Bridge-Token": token}, payload, int64(len(keys))*(700<<10))
	var bodies [][]byte
	if err != nil || status != http.StatusOK || json.Unmarshal(raw, &bodies) != nil || len(bodies) != len(keys) {
		return nil, fmt.Errorf("mounted memory unavailable or changed (HTTP %d), retry the turn", status)
	}
	for _, body := range bodies {
		if len(body) == 0 || len(body) > 512<<10 {
			return nil, fmt.Errorf("invalid mounted memory size")
		}
	}
	return bodies, nil
}

// LoadMemoryFiles resolves files before launching a runner without read_memory.
func (m *ProfileManager) LoadMemoryFiles(ctx context.Context, memories []protocol.BridgeRuntimeMemory) error {
	var keys []string
	for _, mem := range memories {
		if mem.ReadKey != "" {
			keys = append(keys, mem.ReadKey)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	if m == nil {
		return fmt.Errorf("memory service unavailable")
	}
	bodies, err := FetchMemoryBodies(ctx, m.platformURL, m.bridgeToken, keys)
	if err != nil {
		return err
	}
	for i := range memories {
		if memories[i].ReadKey != "" {
			memories[i].Content = string(bodies[0])
			memories[i].ReadKey = ""
			bodies = bodies[1:]
		}
	}
	return nil
}

// SyncSessionMemories materializes mounted session memories into a collision-free per-session directory under .ax/memories/<dir>.
func SyncSessionMemories(workspaceDir, sid string, memories []protocol.BridgeRuntimeMemory) (string, error) {
	ws := filepath.Clean(cmp.Or(strings.TrimSpace(workspaceDir), "/workspace"))
	if len(memories) == 0 {
		return "", RemoveSessionMemories(ws, sid)
	}
	root, err := os.OpenRoot(ws)
	if err != nil {
		return "", err
	}
	defer root.Close()
	rel := filepath.Join(".ax", "memories", SessionMemoryDirName(sid))
	// Use a fresh directory and exclusive files so an earlier turn cannot
	// redirect writes through a workspace link or leave an obsolete document.
	if err := root.RemoveAll(rel); err != nil {
		return "", err
	}
	if err := root.MkdirAll(rel, 0o700); err != nil {
		return "", err
	}
	dir, err := root.OpenRoot(rel)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	for _, m := range ResolveMemorySlugs(memories) {
		if err := writeMemoryFile(dir, m); err != nil {
			_ = root.RemoveAll(rel)
			return "", err
		}
	}
	return filepath.Join(ws, rel), nil
}

func writeMemoryFile(dir *os.Root, m protocol.BridgeRuntimeMemory) error {
	if m.ReadKey != "" {
		return fmt.Errorf("memory body has not been loaded")
	}
	f, err := dir.OpenFile(m.Slug+".md", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString(m.Content)
	return cmp.Or(writeErr, f.Close())
}

// RemoveSessionMemories removes the temporary files when the runner finishes.
func RemoveSessionMemories(ws, sid string) error {
	root, err := os.OpenRoot(ws)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(filepath.Join(".ax", "memories", SessionMemoryDirName(sid)))
}

// BuildSessionMemoriesHint renders mounted session memories into system prompt instructions using progressive disclosure.
func BuildSessionMemoriesHint(memories []protocol.BridgeRuntimeMemory, memDir string, hasReadMemoryTool bool) string {
	if len(memories) == 0 {
		return ""
	}
	const autoInlineBudget = 6144
	var inlineParts, indexLines []string
	inlineUsed := 0
	for _, m := range ResolveMemorySlugs(memories) {
		slug := m.Slug
		mode := strings.ToLower(strings.TrimSpace(m.InjectMode))
		shouldInline := mode == "inline" || (mode != "on_demand" && inlineUsed+len(m.Content) <= autoInlineBudget)
		if shouldInline {
			inlineUsed += len(m.Content)
			inlineParts = append(inlineParts, fmt.Sprintf("### Memory: %s (`%s.md`)\n%s", cmp.Or(strings.TrimSpace(m.Name), slug), slug, strings.TrimSpace(m.Content)))
		} else {
			desc := cmp.Or(strings.TrimSpace(m.Summary), strings.TrimSpace(m.Description))
			loc := ""
			if memDir != "" && m.ReadKey == "" {
				loc = fmt.Sprintf(" (file: `%s`)", filepath.Join(memDir, slug+".md"))
			}
			indexLines = append(indexLines, fmt.Sprintf("- **%s** (`%s`)%s%s", cmp.Or(strings.TrimSpace(m.Name), slug), slug, loc, If(desc != "", ": "+desc, "")))
		}
	}
	var sections []string
	if len(inlineParts) > 0 {
		sections = append(sections, "## Mounted Session Memories\nThe following curated memories are mounted for this session:\n\n"+strings.Join(inlineParts, "\n\n"))
	}
	if len(indexLines) > 0 {
		hint := If(hasReadMemoryTool, "Call `read_memory(name)` with the exact identifier in backticks to load details:", "Use `read_file` on the listed `.md` path to load full details when relevant:")
		sections = append(sections, "## Additional Mounted Memory Files\n"+hint+"\n"+strings.Join(indexLines, "\n"))
	}
	return strings.Join(sections, "\n\n")
}
