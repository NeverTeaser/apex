package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestReadMemoryUsesMountedSlugs(t *testing.T) {
	r := New(testCfg(t.TempDir(), "https://example.invalid"), nil)
	items := []protocol.BridgeRuntimeMemory{{ID: "shared", Name: "shared rules", Slug: "guide", Content: "one", InjectMode: "on_demand"}, {ID: "local", Name: "local rules", Slug: "guide", Content: "two", InjectMode: "on_demand"}}
	ctx := runtime.WithSessionTurnConfig(context.Background(), runtime.SessionTurnConfig{Memories: items})
	rt := r.prepareTurnRuntime(ctx, "a", "")
	hint := runtime.BuildSessionMemoriesHint(items, "", true)
	matches := regexp.MustCompile("\\(`([^`]+)`\\)").FindAllStringSubmatch(hint, -1)
	if len(matches) != 2 {
		t.Fatal(hint)
	}
	for i, match := range matches {
		out, c := r.executeTool(ctx, rt, "req", "read_memory", fmt.Sprintf("{\"name\":%q}", match[1]))
		if c != 0 || out != items[i].Content {
			t.Errorf("name %s expected %q, got %q", match[1], items[i].Content, out)
		}
	}
}

func TestReadMemoryFetchesBodyOnlyWhenUsed(t *testing.T) {
	var calls atomic.Int32
	key := strings.Repeat("k", 36)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var keys []string
		if r.URL.Path != "/internal/bridge/memory-bodies" || r.Header.Get("X-Bridge-Token") != "test" || json.NewDecoder(r.Body).Decode(&keys) != nil || len(keys) != 1 || keys[0] != key {
			t.Error("unexpected memory request")
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode([][]byte{[]byte("complete body")})
	}))
	defer srv.Close()
	cfg := testCfg(t.TempDir(), "https://example.invalid")
	cfg.PlatformURL, cfg.BridgeToken = srv.URL, "test"
	r := New(cfg, nil)
	ctx := runtime.WithSessionTurnConfig(t.Context(), runtime.SessionTurnConfig{Memories: []protocol.BridgeRuntimeMemory{{Name: "Guide", Slug: "guide", ReadKey: key, InjectMode: "on_demand"}}})
	rt := r.prepareTurnRuntime(ctx, "example", "")
	if calls.Load() != 0 || strings.Contains(rt.systemPrompt, key) || !strings.Contains(rt.systemPrompt, "guide") {
		t.Fatal("unexpected prefetch or prompt")
	}
	got, code := r.executeTool(ctx, rt, "test", "read_memory", `{"name":"guide"}`)
	if code != 0 || got != "complete body" || calls.Load() != 1 {
		t.Fatalf("read_memory: %d %s", code, got)
	}
}
