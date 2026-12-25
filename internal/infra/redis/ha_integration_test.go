package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type haMockAX struct {
	mu      sync.Mutex
	tasks   map[string]map[string]any
	created []string
	onStart func(ns, name string)
}

func (a *haMockAX) ListGateways(context.Context, string) (map[string]any, error) {
	return map[string]any{"gateways": []any{}}, nil
}
func (a *haMockAX) CreateGateway(_ context.Context, gw map[string]any) (map[string]any, error) {
	return gw, nil
}
func (a *haMockAX) UpdateGateway(_ context.Context, gw map[string]any) (map[string]any, error) {
	return gw, nil
}
func (a *haMockAX) DeleteGateway(context.Context, string, string) error { return nil }
func (a *haMockAX) ListWorkspaces(context.Context, string) (map[string]any, error) {
	return map[string]any{"workspaces": []any{}}, nil
}
func (a *haMockAX) GetWorkspace(context.Context, string, string) (map[string]any, error) {
	return nil, errors.New("not found")
}
func (a *haMockAX) CreateWorkspace(_ context.Context, ws map[string]any) (map[string]any, error) {
	return ws, nil
}
func (a *haMockAX) DeleteWorkspace(context.Context, string, string) error { return nil }
func (a *haMockAX) ListTasks(context.Context, string) (map[string]any, error) {
	return map[string]any{"tasks": []any{}}, nil
}
func (a *haMockAX) GetTask(_ context.Context, ns, name string) (map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if t, ok := a.tasks[ns+"/"+name]; ok {
		return t, nil
	}
	return nil, errors.New("not found")
}
func (a *haMockAX) CreateTask(_ context.Context, task map[string]any) (map[string]any, error) {
	meta, _ := task["metadata"].(map[string]any)
	ns, _ := meta["atespace"].(string)
	name, _ := meta["name"].(string)
	a.mu.Lock()
	a.tasks[ns+"/"+name] = task
	a.created = append(a.created, name)
	a.mu.Unlock()
	return task, nil
}
func (a *haMockAX) SuspendTask(_ context.Context, ns, name string) (map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tasks[ns+"/"+name], nil
}
func (a *haMockAX) ResumeTask(_ context.Context, ns, name string) (map[string]any, error) {
	a.mu.Lock()
	t := a.tasks[ns+"/"+name]
	cb := a.onStart
	a.mu.Unlock()
	if cb != nil {
		go cb(ns, name)
	}
	return t, nil
}
func (a *haMockAX) DeleteTask(_ context.Context, ns, name string) error {
	a.mu.Lock()
	delete(a.tasks, ns+"/"+name)
	a.mu.Unlock()
	return nil
}

type haMockSecrets struct{ m map[string]string }

func (s *haMockSecrets) UpsertCredentialSecret(_ context.Context, ns, name, key, val string) error {
	s.m[ns+"/"+name+"/"+key] = val
	return nil
}
func (s *haMockSecrets) GetCredentialSecret(_ context.Context, ns, name, key string) (string, error) {
	return s.m[ns+"/"+name+"/"+key], nil
}

// TestMultiReplicaHARedisCrossReplicaToolExecCancelCacheAndWarmPool validates two HubService replicas
// sharing a real RESP2 Redis server:
// 1. Cross-replica >16KB DownlinkExecTool + EventToolExecDone via Redis ClusterBus (bypasses PG 8KB limit).
// 2. Cross-replica CancelRun on Replica A cancelling an active harness turn on Replica B.
// 3. Cross-replica cache invalidation on harness agent update.
// 4. Cross-replica atomic warm sandbox pool pops without double assignment.
func TestMultiReplicaHARedisCrossReplicaToolExecCancelCacheAndWarmPool(t *testing.T) {
	redisURL := testRedisURL(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var slowMode atomic.Bool
	llmStarted := make(chan struct{}, 4)
	sseGate := make(chan struct{})
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		last := body.Messages[len(body.Messages)-1]
		w.Header().Set("Content-Type", "text/event-stream")
		if last.Role == "user" && strings.Contains(last.Content, "sse-cross-replica") {
			<-sseGate
			fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":\"chunk-1-\"}}]}\n\n")
			fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":\"chunk-2\"}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		if slowMode.Load() && last.Role == "user" {
			select {
			case llmStarted <- struct{}{}:
			default:
			}
			// Hold open until client cancels context.
			<-r.Context().Done()
			return
		}
		if last.Role == "user" && strings.Contains(last.Content, "run-shell") {
			fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc_1\",\"type\":\"function\",\"function\":{\"name\":\"run_shell\",\"arguments\":\"{\\\"command\\\":\\\"echo hi\\\"}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		if last.Role == "tool" {
			fmt.Fprintf(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", "ha-tool-ok:"+last.Content)
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		sysContent := ""
		if len(body.Messages) > 0 && body.Messages[0].Role == "system" {
			sysContent = body.Messages[0].Content
		}
		fmt.Fprintf(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", "sys="+sysContent)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer llmSrv.Close()

	// Shared metadata store + AX + secrets between Replica A and Replica B.
	meta := testutil.NewMemMeta()
	axFake := &haMockAX{tasks: map[string]map[string]any{}}
	secFake := &haMockSecrets{m: map[string]string{"default/llm-creds/api-key": "sk-test"}}

	makeReplica := func() (*service.HubService, *service.SessionHub, *Client, *ClusterBus) {
		rc, err := Open(ctx, redisURL)
		if err != nil {
			t.Fatalf("redis Open: %v", err)
		}
		t.Cleanup(func() { _ = rc.Close() })
		bus, err := NewClusterBus(rc, "apex:ha:bus:test", nil)
		if err != nil {
			t.Fatalf("NewClusterBus: %v", err)
		}
		hub := service.NewSessionHub()
		hub.WithClusterBus(bus, nil)
		go hub.StartClusterSync(ctx)

		cfg := config.Config{
			DefaultAtespace:         "default",
			DefaultGatewayName:      "platform-ai-gw",
			DefaultSecret:           "llm-creds",
			DefaultAIBaseURL:        llmSrv.URL,
			DefaultModel:            "mock-1",
			HAMode:                  "redis",
			LazySandboxIdleSeconds:  60,
			LazySandboxWarmPoolSize: 4,
		}
		svc := service.NewHubService(cfg, axFake, secFake, nil, hub, nil, "").
			WithMetadataStore(meta).
			WithRedisStore(rc).
			WithHarnessEngine(harness.NewEngine(64, rc))
		go rc.SubscribeInvalidations(ctx, svc.HandleCacheInvalidation)
		go rc.SubscribeCancels(ctx, svc.HandleRemoteCancel)
		return svc, hub, rc, bus
	}

	svcA, hubA, _, busA := makeReplica()
	svcB, _, _, busB := makeReplica()

	deadline := time.Now().Add(3 * time.Second)
	for (!busA.Status().Ready || !busB.Status().Ready) && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if !busA.Status().Ready || !busB.Status().Ready {
		t.Fatal("replicas did not reach ready HA bus state")
	}
	time.Sleep(80 * time.Millisecond) // allow invalidation/cancel subscriptions to settle

	// All sandbox bridges ALWAYS connect to Replica A so Replica B MUST dispatch cross-replica over Redis ClusterBus!
	axFake.onStart = func(ns, sbTask string) {
		sess, cleanup := hubA.RegisterBridge(ns, sbTask, builtin.ToolExecRunnerName)
		go func() {
			defer cleanup()
			for {
				select {
				case <-ctx.Done():
					return
				case <-sess.Done:
					return
				case dl := <-sess.Downlink:
					if dl.Type != protocol.DownlinkExecTool {
						continue
					}
					code := 0
					skillBytes := 0
					for _, sk := range dl.SessionSkills {
						skillBytes += len(sk.Content)
					}
					ev := protocol.BridgeEvent{
						Task:      sbTask,
						Atespace:  ns,
						ReqID:     dl.ReqID,
						ExecID:    dl.ExecID,
						SessionID: dl.SessionID,
						Type:      protocol.EventToolExecDone,
						Tool:      dl.ToolName,
						Runner:    builtin.ToolExecRunnerName,
						Content:   fmt.Sprintf("remote-sb=%s|skillBytes=%d", sbTask, skillBytes),
						ExitCode:  &code,
						Artifacts: []protocol.ArtifactInfo{{Key: ns + "/" + dl.LogicalTask + "/r.txt", Task: dl.LogicalTask, Atespace: ns, Filename: "r.txt", Size: 9}},
					}
					svcA.RecordBridgeEvent(context.Background(), ev)
				}
			}
		}()
	}

	adminCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		AuthType: "user", TenantID: "default", User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"},
	})
	_ = meta.UpsertModelConfig(adminCtx, domain.ModelConfig{
		ID: "mc-1", Name: "Mock", TenantID: "default", IsShared: true,
		BaseURL: llmSrv.URL, ModelID: "mock-1", SecretName: "llm-creds",
		GatewayName: "platform-ai-gw", APIProtocol: "openai-completions",
	})
	// 16KB skill content proves cross-replica DownlinkExecTool exceeds PG NOTIFY's 8KB cap cleanly on Redis!
	bigSkill := strings.Repeat("S", 16*1024)
	_ = meta.UpsertSkill(adminCtx, domain.Skill{ID: "sk-big", TenantID: "default", Slug: "big-skill", Name: "Big", Content: bigSkill})

	if _, err := svcA.CreateTask(adminCtx, domain.CreateTaskRequest{
		Name: "ha-bot", Runner: "builtin-react", ModelConfigID: "mc-1",
		SystemPrompt: "PROMPT_V1", SkillIDs: []string{"sk-big"},
	}); err != nil {
		t.Fatalf("CreateTask ha-bot: %v", err)
	}

	// --- Scenario 1: Cross-replica >16KB DownlinkExecTool + EventToolExecDone ---
	// Pre-warm 4 sandboxes via Replica A (all bridges land on hubA, names pushed into Redis list).
	if warmed := svcA.EnsureWarmPoolOnce(adminCtx, "default"); warmed != 4 {
		t.Fatalf("expected 4 warm sandboxes, got %d", warmed)
	}
	time.Sleep(100 * time.Millisecond) // allow bridge_online to propagate to hubB

	// Invoke on Replica B; Replica B pops a warm sandbox from Redis, sees bridge on hubA via remoteBridges,
	// Configure per-session isolated mode for the warm pool cross-replica pop scenarios.
	for _, sid := range []string{"s-ha-1", "s-pool-0", "s-pool-1", "s-pool-2"} {
		_ = meta.UpsertSessionConfig(adminCtx, "default", "ha-bot", sid, domain.SessionConfig{SandboxIsolation: "session"})
	}
	// dispatches 16KB DownlinkExecTool via Redis ClusterBus -> hubA -> tool-exec -> EventToolExecDone -> hubB!
	res, err := svcB.InvokeTask(adminCtx, "default", "ha-bot", domain.InvokeRequest{Message: "please run-shell", SessionID: "s-ha-1"})
	if err != nil {
		t.Fatalf("cross-replica InvokeTask on Replica B failed: %v", err)
	}
	if !strings.Contains(res.Content, "skillBytes=16384") || len(res.Artifacts) != 1 {
		t.Fatalf("unexpected cross-replica tool-exec result: content=%q artifacts=%+v", res.Content, res.Artifacts)
	}

	// --- Scenario 2: Cross-replica atomic warm pool pop (no double assignment across replicas) ---
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for i := range 3 {
		sid := fmt.Sprintf("s-pool-%d", i)
		target := svcA
		if i%2 == 1 {
			target = svcB
		}
		wg.Go(func() {
			_, ierr := target.InvokeTask(adminCtx, "default", "ha-bot", domain.InvokeRequest{Message: "run-shell now", SessionID: sid})
			errs <- ierr
		})
	}
	wg.Wait()
	close(errs)
	for ierr := range errs {
		if ierr != nil {
			t.Fatalf("concurrent cross-replica warm pool turn failed: %v", ierr)
		}
	}
	leased := map[string]string{}
	for _, sid := range []string{"s-ha-1", "s-pool-0", "s-pool-1", "s-pool-2"} {
		sb, _ := meta.GetSessionSandbox(adminCtx, "default", "ha-bot", sid)
		if sb == "" {
			t.Fatalf("expected sandbox lease for %s", sid)
		}
		if prev, dup := leased[sb]; dup {
			t.Fatalf("warm sandbox %q double-assigned to %s and %s", sb, prev, sid)
		}
		leased[sb] = sid
	}

	// --- Scenario 3: Cross-replica cache invalidation ---
	r1, err := svcB.InvokeTask(adminCtx, "default", "ha-bot", domain.InvokeRequest{Message: "hello", SessionID: "s-cache"})
	if err != nil || !strings.Contains(r1.Content, "PROMPT_V1") {
		t.Fatalf("expected PROMPT_V1 on Replica B, got err=%v content=%q", err, r1.Content)
	}
	if _, err := svcA.CreateTask(adminCtx, domain.CreateTaskRequest{
		Name: "ha-bot", Runner: "builtin-react", ModelConfigID: "mc-1",
		SystemPrompt: "PROMPT_V2_UPDATED", Overwrite: true,
	}); err != nil {
		t.Fatalf("overwrite ha-bot on Replica A: %v", err)
	}
	time.Sleep(100 * time.Millisecond) // allow invalidation pubsub to evict Replica B cache
	r2, err := svcB.InvokeTask(adminCtx, "default", "ha-bot", domain.InvokeRequest{Message: "hello again", SessionID: "s-cache"})
	if err != nil || !strings.Contains(r2.Content, "PROMPT_V2_UPDATED") {
		t.Fatalf("expected PROMPT_V2_UPDATED on Replica B after cross-replica invalidation, got err=%v content=%q", err, r2.Content)
	}

	// --- Scenario 4: Cross-replica CancelRun (Replica A cancels active harness run on Replica B) ---
	slowMode.Store(true)
	runDone := make(chan error, 1)
	go func() {
		_, ierr := svcB.InvokeTask(adminCtx, "default", "ha-bot", domain.InvokeRequest{Message: "slow turn", SessionID: "s-cancel"})
		runDone <- ierr
	}()
	select {
	case <-llmStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for slow LLM request on Replica B")
	}
	activeRun, err := meta.GetLatestRunningRun(adminCtx, "default", "ha-bot", "s-cancel")
	if err != nil || activeRun == nil {
		t.Fatalf("expected active running run in PG store, got run=%v err=%v", activeRun, err)
	}
	if _, err := svcA.CancelRun(adminCtx, "default", "ha-bot", activeRun.ID); err != nil {
		t.Fatalf("Replica A CancelRun failed: %v", err)
	}
	select {
	case <-runDone:
		// Replica B's blocked turn terminated promptly via Redis cancel broadcast!
	case <-time.After(3 * time.Second):
		t.Fatal("Replica B harness turn was NOT canceled promptly by Replica A CancelRun")
	}

	// --- Scenario 5: Cross-replica SSE SubscribeRun (Replica A streams delta + done emitted by Replica B) ---
	slowMode.Store(false)
	asyncRes, err := svcB.InvokeTask(adminCtx, "default", "ha-bot", domain.InvokeRequest{
		Message: "sse-cross-replica", SessionID: "s-sse", Async: true,
	})
	if err != nil || asyncRes.RunID == "" {
		t.Fatalf("async InvokeTask on Replica B failed: err=%v res=%+v", err, asyncRes)
	}
	subCh, unsub := hubA.SubscribeRun(asyncRes.RunID)
	defer unsub()
	close(sseGate)

	var gotText strings.Builder
	var gotDone bool
	sseDeadline := time.After(3 * time.Second)
	for !gotDone {
		select {
		case rec := <-subCh:
			if rec.EventType == protocol.EventDelta {
				gotText.WriteString(rec.Event.Content)
			}
			if rec.EventType == protocol.EventDone {
				gotDone = true
			}
		case <-sseDeadline:
			t.Fatalf("timed out waiting for cross-replica SSE events on Replica A (got=%q)", gotText.String())
		}
	}
	if gotText.String() != "chunk-1-chunk-2" {
		t.Fatalf("expected cross-replica streamed content chunk-1-chunk-2, got %q", gotText.String())
	}
}
