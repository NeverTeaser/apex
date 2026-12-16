package collab

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func wJSON(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
func probeClient(t *testing.T, tok string, poll time.Duration, runID string, onProbe http.HandlerFunc) (*Client, *atomic.Int32) {
	var dispatches atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tok != "" && r.Header.Get("X-Bridge-Token") != tok {
			http.Error(w, "unauth", http.StatusUnauthorized)
		} else if r.URL.Path == "/internal/collab/call" {
			dispatches.Add(1)
			wJSON(w, map[string]any{"run_id": runID, "status": "running", "worker_task": "sub"})
		} else {
			onProbe(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return &Client{platformURL: s.URL, bridgeToken: tok, atespace: "default", callerTask: "leader-1", teamID: "team-1", httpClient: s.Client(), probeClient: s.Client(), pollInterval: poll}, &dispatches
}
func TestCollabClientProbeAsyncIdleFailedAndCanceled(t *testing.T) {
	var probes atomic.Int32
	cli, dispatches := probeClient(t, "tok-1", 5*time.Millisecond, "req-sub-1", func(w http.ResponseWriter, _ *http.Request) {
		if n := probes.Add(1); n == 2 {
			http.Error(w, "502", http.StatusBadGateway)
		} else if n == 1 {
			wJSON(w, map[string]any{"run_id": "req-sub-1", "status": "running", "worker_task": "sub-team-pi", "idle_seconds": 2, "elapsed_seconds": 10, "last_step": "executing bash"})
		} else {
			wJSON(w, map[string]any{"run_id": "req-sub-1", "status": "completed", "worker_task": "sub-team-pi", "content": "done with artifacts", "artifacts": []string{"tasks/default/sub-team-pi/outputs/report.md"}, "duration_ms": 215000, "elapsed_seconds": 215, "last_step": "completed"})
		}
	})
	out, e1 := cli.CallAgent(context.Background(), CallArgs{TargetTemplate: "pi", Prompt: "generate report"})
	var asyncP atomic.Int32
	cAsync, _ := probeClient(t, "", 5*time.Millisecond, "req-async-1", func(w http.ResponseWriter, r *http.Request) { asyncP.Add(1); http.NotFound(w, r) })
	outA, e2 := cAsync.CallAgent(context.Background(), CallArgs{TargetTemplate: "omp", Prompt: "parallel", Async: true})
	cIdle, _ := probeClient(t, "", 5*time.Millisecond, "r1", func(w http.ResponseWriter, _ *http.Request) {
		wJSON(w, map[string]any{"run_id": "r1", "status": "running", "worker_task": "sub-idle", "idle_seconds": 25, "elapsed_seconds": 30, "last_step": "executing bash"})
	})
	_, eIdle := cIdle.CallAgent(context.Background(), CallArgs{TargetTemplate: "pi", Prompt: "stuck", IdleTimeoutSeconds: 20})
	cFail, _ := probeClient(t, "", 5*time.Millisecond, "r1", func(w http.ResponseWriter, _ *http.Request) {
		wJSON(w, map[string]any{"run_id": "r1", "status": "failed", "worker_task": "sub-fail", "error": "upstream 500"})
	})
	_, eFail := cFail.CallAgent(context.Background(), CallArgs{TargetTemplate: "pi", Prompt: "boom"})
	cCan, _ := probeClient(t, "", 0, "req-cancel-1", func(w http.ResponseWriter, _ *http.Request) {
		wJSON(w, map[string]any{"run_id": "req-cancel-1", "status": "canceled", "worker_task": "sub-c"})
	})
	t0 := time.Now()
	_, eCan := cCan.CallAgent(context.Background(), CallArgs{TargetTemplate: "pi", Prompt: "work"})
	if e1 != nil || dispatches.Load() != 1 || probes.Load() < 3 || !strings.Contains(out, "done with artifacts") || !strings.Contains(out, "report.md") || e2 != nil || !strings.Contains(outA, "req-async-1") || asyncP.Load() != 0 || eIdle == nil || !strings.Contains(eIdle.Error(), "idle for 25s") || !strings.Contains(eIdle.Error(), "Team Board") || eFail == nil || !strings.Contains(eFail.Error(), "upstream 500") || eCan == nil || !strings.Contains(eCan.Error(), "canceled") || time.Since(t0) > time.Second {
		t.Fatalf("collab client checks failed: %v %v %v %v %v", e1, e2, eIdle, eFail, eCan)
	}
}
func TestCollabSmartAgentContextAllowlistBoardAndMCPServer(t *testing.T) {
	var httpCalls atomic.Int32
	var listQ, boardReadQ string
	var callBody, boardPost map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpCalls.Add(1)
		switch r.Method + " " + r.URL.Path {
		case "GET /internal/collab/agents":
			listQ = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"agents":[{"kind":"smart_agent","agent_id":"agt-2","name":"工程师"}]}`))
		case "POST /internal/collab/call":
			_ = json.NewDecoder(r.Body).Decode(&callBody)
			wJSON(w, map[string]any{"run_id": "req-smart-1", "status": "completed", "content": "delegated result"})
		case "POST /internal/collab/board":
			_ = json.NewDecoder(r.Body).Decode(&boardPost)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "GET /internal/collab/board":
			boardReadQ = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"entries":[{"content":"hi"}]}`))
		case "GET /internal/bridge/artifact":
			if r.URL.Query().Get("key") == "default/sub-worker/report.md" {
				_, _ = w.Write([]byte("# Sub Report\nall good\n"))
			} else {
				http.NotFound(w, r)
			}
		}
	}))
	defer srv.Close()
	wsDir := t.TempDir()
	cli := NewClient(bridgecfg.Config{PlatformURL: srv.URL, BridgeToken: "tok-s1", Atespace: "default", TaskName: "shared-runtime", WorkspaceDir: wsDir, Collab: bridgecfg.CollabConfig{Enabled: true, AllowedSet: map[string]bool{"agt-static": true}}})
	ctx := runtime.WithCollabContext(runtime.WithTraceContext(runtime.WithRuntimeProfile(context.Background(), &protocol.BridgeRuntimeProfile{ProfileID: "agt-leader", AgentName: "总控智能体", TeamID: "team-smart", CallableAgents: []protocol.BridgeRuntimeCallableAgent{{AgentID: "agt-2", AgentName: "工程师", TaskName: "eng-task"}}}), "trace-77", "parent-run-9"), "agt-leader", "总控智能体", "team-smart", 2)
	_, eBlk := cli.CallAgent(ctx, CallArgs{TargetAgentID: "agt-forbidden", Prompt: "sneak"})
	c0 := httpCalls.Load()
	out, eOK := cli.CallAgent(ctx, CallArgs{TargetAgentID: "agt-2", Prompt: "build feature"})
	_, eSt := cli.CallAgent(context.Background(), CallArgs{TargetAgentID: "agt-other", Prompt: "hi"})
	_, eL := cli.ListAgents(ctx)
	_, eP := cli.BoardPost(ctx, BoardPostArgs{To: "all", Content: "handoff ready"})
	_, eR := cli.BoardRead(ctx, 15)
	bRQ := boardReadQ
	for _, bad := range [][2]string{{"hub_call_agent", `{"prompt":""}`}, {"hub_call_agent", `{"prompt":"hi"}`}, {"hub_fetch_artifact", `{}`}, {"hub_fetch_artifact", `{"artifact_key":"other-tenant/sub/secret.md"}`}, {"hub_fetch_artifact", `{"artifact_key":"default/sub-worker/report.md","save_to":"../escape.md"}`}, {"hub_board_post", `{"content":""}`}, {"hub_check_run", `{"run_id":""}`}, {"unknown_tool", `{}`}} {
		if _, err := cli.ExecuteTool(ctx, bad[0], []byte(bad[1])); err == nil {
			t.Fatalf("want error for %v", bad)
		}
	}
	fetchOut, eFetch := cli.ExecuteTool(ctx, "hub_fetch_artifact", []byte(`{"artifact_key":"default/sub-worker/report.md"}`))
	savedBytes, eRead := os.ReadFile(filepath.Join(wsDir, "inputs", "report.md"))
	if eFetch != nil || !strings.Contains(fetchOut, "# Sub Report") || eRead != nil || string(savedBytes) != "# Sub Report\nall good\n" {
		t.Fatalf("hub_fetch_artifact failed: err=%v out=%q readErr=%v body=%q", eFetch, fetchOut, eRead, savedBytes)
	}
	var mcpOut strings.Builder
	eMCP := RunMCPServer(strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-03-26\"}}\n{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}\n{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"ping\"}\n{\"jsonrpc\":\"2.0\",\"id\":4,\"method\":\"tools/call\",\"params\":{\"name\":\"hub_board_read\",\"arguments\":{\"limit\":5}}}\n{\"jsonrpc\":\"2.0\",\"id\":5,\"method\":\"tools/call\",\"params\":{\"name\":\"hub_board_post\",\"arguments\":{\"content\":\"\"}}}\n{\"jsonrpc\":\"2.0\",\"id\":6,\"method\":\"tools/call\",\"params\":\"not-an-object\"}\n{\"jsonrpc\":\"2.0\",\"id\":7,\"method\":\"unknown/method\"}\n"), &mcpOut, cli)
	byID, lines := map[string]string{}, strings.Split(strings.TrimSpace(mcpOut.String()), "\n")
	for _, l := range lines {
		var p struct{ ID json.RawMessage }
		_ = json.Unmarshal([]byte(l), &p)
		byID[string(p.ID)] = l
	}
	if eBlk == nil || !strings.Contains(eBlk.Error(), "authorized callable_agents") || c0 != 0 || eOK != nil || !strings.Contains(out, "delegated result") || eSt == nil || eL != nil || eP != nil || eR != nil || callBody["caller_agent_id"] != "agt-leader" || callBody["caller_agent_name"] != "总控智能体" || callBody["target_agent_id"] != "agt-2" || callBody["team_id"] != "team-smart" || callBody["trace_id"] != "trace-77" || callBody["parent_run_id"] != "parent-run-9" || callBody["call_depth"] != float64(2) || !strings.Contains(listQ, "team=team-smart") || !strings.Contains(listQ, "caller_agent=agt-leader") || boardPost["from"] != "总控智能体" || boardPost["team_id"] != "team-smart" || !strings.Contains(bRQ, "team=team-smart") || !strings.Contains(bRQ, "limit=15") || len(OpenAIToolsSchema()) != 6 || eMCP != nil || len(lines) != 7 || !strings.Contains(byID["1"], `"ax-hub"`) || !strings.Contains(byID["1"], `"2025-03-26"`) || !strings.Contains(byID["2"], `"hub_call_agent"`) || !strings.Contains(byID["2"], `"target_agent_id"`) || !strings.Contains(byID["3"], `"result":{}`) || !strings.Contains(byID["4"], `"isError":false`) || !strings.Contains(byID["4"], `entries`) || !strings.Contains(byID["5"], `"isError":true`) || !strings.Contains(byID["5"], `content is required`) || !strings.Contains(byID["6"], `-32602`) || !strings.Contains(byID["7"], `-32601`) {
		t.Fatalf("smart collab / mcp server failed: blk=%v ok=%v mcp=%v lines=%d", eBlk, eOK, eMCP, len(lines))
	}
}
func TestProp_BUG05_CallAgentProbeTransientToleranceAndAsync(t *testing.T) {
	var mu sync.Mutex
	var seq []string
	var probes int
	cli, _ := probeClient(t, "", time.Microsecond, "r-prop", func(w http.ResponseWriter, _ *http.Request) {
		var act string
		runtime.WithLock(&mu, func() { act, probes = runtime.If(probes < len(seq), seq[probes], "completed"), probes+1 })
		if act == "err" {
			http.Error(w, "502", http.StatusBadGateway)
		} else {
			wJSON(w, map[string]any{"run_id": "r-prop", "status": act, "worker_task": "w", "content": "ok"})
		}
	})
	testutil.Check(t, "BUG-05 CallAgent probe error tolerance/reset/async", 305, 60, func(rng *rand.Rand) [4]int {
		return [4]int{rng.Intn(3), rng.Intn(15), rng.Intn(15), rng.Intn(2)}
	}, nil, func(in [4]int) error {
		mode, k1, k2, pre, s := in[0], in[1], in[2], in[3] == 1, []string(nil)
		if mode == 1 {
			s = append(append(append(slices.Repeat([]string{"err"}, k1), "running"), slices.Repeat([]string{"err"}, k2)...), "completed")
		} else if mode == 2 {
			s = append(append(runtime.If(pre, append(slices.Repeat([]string{"err"}, k1%5), "running"), nil), slices.Repeat([]string{"err"}, 15)...), "completed")
		}
		runtime.WithLock(&mu, func() { seq, probes = s, 0 })
		out, err := cli.CallAgent(context.Background(), CallArgs{TargetTemplate: "pi", Prompt: "go", Async: mode == 0})
		var gotP int
		runtime.WithLock(&mu, func() { gotP = probes })
		wantP := []int{0, len(s), 15 + runtime.If(pre, (k1%5)+1, 0)}[mode]
		if gotP != wantP || (mode < 2 && (err != nil || !strings.Contains(out, runtime.If(mode == 0, "r-prop", "completed")))) || (mode == 2 && (err == nil || !strings.Contains(err.Error(), "probe sub-agent run"))) {
			return fmt.Errorf("mode=%d err=%w p=%d/%d out=%q", mode, err, gotP, wantP, out)
		}
		return nil
	})
}
