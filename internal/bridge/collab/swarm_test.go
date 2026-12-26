package collab

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
)

func TestSwarmMCPToolsListAndDispatch(t *testing.T) {
	var mu sync.Mutex
	var seenPaths []string
	var badTok bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.URL.RawQuery != "" {
			p += "?" + r.URL.RawQuery
		}
		tok := r.Header.Get("X-Bridge-Token")
		if r.Method == http.MethodPost {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		mu.Lock()
		seenPaths = append(seenPaths, p)
		if tok != "tok-sw" {
			badTok = true
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"seq":2}`))
	}))
	defer srv.Close()

	cli := NewClient(bridgecfg.Config{
		PlatformURL: srv.URL,
		BridgeToken: "tok-sw",
		Atespace:    "default",
		TaskName:    "team-a-leader",
		Collab: bridgecfg.CollabConfig{
			Enabled:     true,
			TeamID:      "team-a",
			SwarmID:     "sw_1234567890",
			SwarmMember: "coordinator",
			SessionID:   "sess-1",
		},
	})

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"swarm_add","arguments":{"name":"parser","brief":"fix lexer"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"swarm_post","arguments":{"text":"@parser go"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"swarm_read","arguments":{"since":0,"mentions":true}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := RunMCPServer(strings.NewReader(input), &out, cli); err != nil {
		t.Fatalf("RunMCPServer failed: %v", err)
	}
	res := out.String()
	if !strings.Contains(res, `"swarm_add"`) || !strings.Contains(res, `"swarm_post"`) || !strings.Contains(res, `"swarm_plan"`) {
		t.Fatalf("expected Swarm tools in tools/list response, got: %s", res)
	}
	mu.Lock()
	defer mu.Unlock()
	if badTok {
		t.Fatal("missing or mismatched X-Bridge-Token")
	}
	for _, want := range []string{"/internal/swarm/add", "/internal/swarm/post", "/internal/swarm/read?"} {
		if !slices.ContainsFunc(seenPaths, func(s string) bool { return strings.Contains(s, want) }) {
			t.Fatalf("expected %q in seenPaths=%v", want, seenPaths)
		}
	}
	if len(SwarmOpenAIToolsSchema()) != len(SwarmToolDefs()) || len(SwarmToolDefs()) != 12 {
		t.Fatalf("unexpected swarm tool counts: %d", len(SwarmToolDefs()))
	}
}
