package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestSyncSessionMemoriesAndHintAndMergeEnv(t *testing.T) {
	ws := t.TempDir()
	mems := []protocol.BridgeRuntimeMemory{
		{ID: "mem-1", Slug: "go-rules", Name: "Go Rules", Summary: "Error handling", Content: "# Go Rules\nAlways wrap errors.", InjectMode: "auto"},
		{ID: "mem-2", Slug: "big-sop", Name: "Big SOP", Summary: "Deploy checklist", Content: "# SOP\n" + strings.Repeat("step\n", 100), InjectMode: "on_demand"},
	}
	dir, err := SyncSessionMemories(ws, "sess-alpha", mems)
	if err != nil {
		t.Fatalf("SyncSessionMemories failed: %v", err)
	}
	if !strings.Contains(dir, filepath.Join(".ax", "memories", "sess-alpha")) {
		t.Fatalf("unexpected memory dir: %s", dir)
	}
	b, err := os.ReadFile(filepath.Join(dir, "go-rules.md"))
	if err != nil || !strings.Contains(string(b), "Always wrap errors.") {
		t.Fatalf("expected materialized go-rules.md, got %q err=%v", string(b), err)
	}

	hint := BuildSessionMemoriesHint(mems, dir, true)
	if !strings.Contains(hint, "Always wrap errors.") || !strings.Contains(hint, "read_memory(name)") || !strings.Contains(hint, "big-sop.md") {
		t.Fatalf("unexpected memory hint:\n%s", hint)
	}

	// Unmounting big-sop removes stale file.
	if _, err := SyncSessionMemories(ws, "sess-alpha", mems[:1]); err != nil {
		t.Fatalf("SyncSessionMemories update failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "big-sop.md")); !os.IsNotExist(err) {
		t.Fatalf("expected stale big-sop.md to be removed")
	}

	// MergeSessionEnv overrides user vars and blocks reserved keys.
	merged := MergeSessionEnv([]string{"PATH=/usr/bin", "APP_ENV=dev", "AX_BRIDGE_TOKEN=real"}, map[string]string{
		"APP_ENV":         "prod",
		"CUSTOM_FLAG":     "1",
		"AX_BRIDGE_TOKEN": "evil",
		"OPENAI_API_KEY":  "evil",
		"LD_PRELOAD":      "/tmp/x.so",
		"PATH":            "/tmp",
	})
	envMap := map[string]string{}
	for _, kv := range merged {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	if envMap["APP_ENV"] != "prod" || envMap["CUSTOM_FLAG"] != "1" || envMap["AX_BRIDGE_TOKEN"] != "real" || envMap["PATH"] != "/usr/bin" || envMap["OPENAI_API_KEY"] != "" || envMap["LD_PRELOAD"] != "" {
		t.Fatalf("unexpected merged env: %+v", envMap)
	}
}

func TestSessionMemoryDirAndFilenameCollisionSafety(t *testing.T) {
	ws := t.TempDir()
	// P0: "a.b" and "ab" must NEVER map to the same directory.
	dirDot, err := SyncSessionMemories(ws, "a.b", []protocol.BridgeRuntimeMemory{
		{ID: "mem-a", Slug: "only-dot", Name: "Dot Memory", Content: "from session a.b"},
	})
	if err != nil {
		t.Fatalf("SyncSessionMemories(a.b) failed: %v", err)
	}
	dirFlat, err := SyncSessionMemories(ws, "ab", []protocol.BridgeRuntimeMemory{
		{ID: "mem-b", Slug: "only-flat", Name: "Flat Memory", Content: "from session ab"},
	})
	if err != nil {
		t.Fatalf("SyncSessionMemories(ab) failed: %v", err)
	}
	if dirDot == dirFlat {
		t.Fatalf("collision detected: sessions a.b and ab shared dir %q", dirDot)
	}
	b1, err := os.ReadFile(filepath.Join(dirDot, "only-dot.md"))
	if err != nil || string(b1) != "from session a.b" {
		t.Fatalf("expected a.b memory intact, got %q err=%v", string(b1), err)
	}
	b2, err := os.ReadFile(filepath.Join(dirFlat, "only-flat.md"))
	if err != nil || string(b2) != "from session ab" {
		t.Fatalf("expected ab memory intact, got %q err=%v", string(b2), err)
	}

	// Two pure-Chinese memories with empty/colliding slugs in the same session must get distinct .md files.
	dirCN, err := SyncSessionMemories(ws, "cn-sess", []protocol.BridgeRuntimeMemory{
		{ID: "mem-cn1", Slug: "", Name: "研发规范", Content: "规范一", InjectMode: "on_demand"},
		{ID: "mem-cn2", Slug: "", Name: "接口约定", Content: "约定二", InjectMode: "on_demand"},
	})
	if err != nil {
		t.Fatalf("SyncSessionMemories(cn) failed: %v", err)
	}
	entries, err := os.ReadDir(dirCN)
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected 2 distinct .md files for Chinese memories, got %d err=%v", len(entries), err)
	}
}
