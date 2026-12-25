package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type pgLimitedMemoryBus struct {
	mu      sync.Mutex
	subs    map[string]func(ClusterEnvelope)
	maxSize int
}

type pgLimitedBusNode struct {
	parent *pgLimitedMemoryBus
	id     string
}

func (n *pgLimitedBusNode) InstanceID() string { return n.id }
func (n *pgLimitedBusNode) Publish(_ context.Context, env ClusterEnvelope) error {
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	if n.parent.maxSize > 0 && len(raw) > n.parent.maxSize {
		return fmt.Errorf("payload %d exceeds PG NOTIFY limit %d", len(raw), n.parent.maxSize)
	}
	n.parent.mu.Lock()
	handlers := make([]func(ClusterEnvelope), 0, len(n.parent.subs))
	for id, fn := range n.parent.subs {
		if id != n.id {
			handlers = append(handlers, fn)
		}
	}
	n.parent.mu.Unlock()
	for _, fn := range handlers {
		go fn(env)
	}
	return nil
}
func (n *pgLimitedBusNode) Start(ctx context.Context, onMessage func(ClusterEnvelope)) error {
	n.parent.mu.Lock()
	n.parent.subs[n.id] = onMessage
	n.parent.mu.Unlock()
	<-ctx.Done()
	return nil
}

// renewInterceptMeta wraps MemMeta to simulate a concurrent user request renewing a lease
// right between ListIdleSessionSandboxes and ClaimIdleSessionSandbox.
type renewInterceptMeta struct {
	*testutil.MemMeta
	onListIdle func()
}

func (r *renewInterceptMeta) ListIdleSessionSandboxes(ctx context.Context, idleBefore time.Time, limit int) ([]domain.SessionSandboxLease, error) {
	leases, err := r.MemMeta.ListIdleSessionSandboxes(ctx, idleBefore, limit)
	if r.onListIdle != nil {
		r.onListIdle()
	}
	return leases, err
}

func testAdminCtx(parent context.Context) context.Context {
	return domain.WithAuthPrincipal(parent, domain.AuthPrincipal{
		AuthType: "user",
		TenantID: "default",
		User:     domain.User{ID: "u-admin", Username: "admin", Role: "admin"},
	})
}

func TestWarmPoolSpecMismatchQuotaAndOrphanCleanup(t *testing.T) {
	adminCtx := testAdminCtx(context.Background())
	hub := NewSessionHub()
	meta := testutil.NewMemMeta()
	axFake := newLazyMockAX()
	secFake := &fakeSecretStore{saved: map[string]string{"default/ai-sec/api-key": "sk-test"}}

	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		last := body.Messages[len(body.Messages)-1]
		if last.Role == "user" {
			fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc_1\",\"type\":\"function\",\"function\":{\"name\":\"run_shell\",\"arguments\":\"{\\\"command\\\":\\\"echo ok\\\"}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":\"done\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer llm.Close()

	_ = meta.UpsertModelConfig(adminCtx, domain.ModelConfig{
		ID: "mc-1", Name: "Mock", TenantID: "default", IsShared: true,
		APIProtocol: "openai-completions", BaseURL: llm.URL,
		ModelID: "mock-1", GatewayName: "platform-ai-gw", SecretName: "ai-sec", IsDefault: true,
	})
	svc := NewHubService(config.Config{
		DefaultAtespace: "default", DefaultGatewayName: "platform-ai-gw",
		DefaultImage: "img-default", DefaultTaskCPU: "500m", DefaultTaskMemory: "1Gi",
		PlatformHost: "ax-platform.ax-system.svc.cluster.local", PlatformPort: 8080,
		LazySandboxIdleSeconds: 300, LazySandboxWarmPoolSize: 2,
	}, axFake, secFake, nil, hub, nil, "").WithMetadataStore(meta).WithHarnessEngine(harness.NewEngine(32, nil))

	stopBridges := make(chan struct{})
	defer close(stopBridges)
	axFake.onResume = func(ns, name string) {
		attachFakeToolExecBridge(hub, svc, ns, name, stopBridges)
	}

	// 1. Quota max_running_tasks=1: warm pool must stop at 1, creating logical harness agent must still succeed,
	// and lazily allocating a 2nd sandbox while at 1/1 must be rejected by tenant quota!
	if _, err := svc.UpsertTenantQuota(adminCtx, "default", domain.TenantQuota{MaxRunningTasks: 1}); err != nil {
		t.Fatalf("UpsertTenantQuota(1) failed: %v", err)
	}
	if warmed := svc.EnsureWarmPoolOnce(adminCtx, "default"); warmed != 1 {
		t.Fatalf("expected warm pool to stop at tenant quota 1, got warmed=%d", warmed)
	}
	if _, err := svc.CreateTask(adminCtx, domain.CreateTaskRequest{
		Name: "custom-gw-bot", Runner: "builtin-react", ModelConfigID: "mc-1", GatewayName: "custom-gw",
	}); err != nil {
		t.Fatalf("creating logical harness agent should not be blocked by online sandbox quota: %v", err)
	}
	_, _ = svc.CreateTaskSessionWithConfig(adminCtx, "default", "custom-gw-bot", domain.CreateSessionRequest{
		SessionID: "s-blocked", SandboxIsolation: "session",
	})
	if _, err := svc.InvokeTask(adminCtx, "default", "custom-gw-bot", domain.InvokeRequest{Message: "blocked", SessionID: "s-blocked"}); err != nil {
		t.Fatalf("invoke while sandbox quota full failed unexpectedly: %v", err)
	}
	if sbBlocked, _ := meta.GetSessionSandbox(adminCtx, "default", "custom-gw-bot", "s-blocked"); sbBlocked != "" {
		t.Fatalf("expected lazy sandbox allocation blocked at quota 1/1, got %q", sbBlocked)
	}

	// Raise quota to 3 via service (invalidates quota cache) and verify custom-gw agent NEVER steals a default-gateway warm sandbox!
	if _, err := svc.UpsertTenantQuota(adminCtx, "default", domain.TenantQuota{MaxRunningTasks: 3}); err != nil {
		t.Fatalf("UpsertTenantQuota(3) failed: %v", err)
	}
	_, _ = svc.CreateTaskSessionWithConfig(adminCtx, "default", "custom-gw-bot", domain.CreateSessionRequest{
		SessionID: "s-custom", SandboxIsolation: "session",
	})
	if _, err := svc.InvokeTask(adminCtx, "default", "custom-gw-bot", domain.InvokeRequest{Message: "run", SessionID: "s-custom"}); err != nil {
		t.Fatalf("custom-gw-bot invoke failed: %v", err)
	}
	sbCustom, _ := meta.GetSessionSandbox(adminCtx, "default", "custom-gw-bot", "s-custom")
	if !strings.HasPrefix(sbCustom, "sbe-") {
		t.Fatalf("custom-gw agent must not lease default warm pool sandbox, got %q", sbCustom)
	}
	axFake.mu.Lock()
	gotGW := mapStr(axFake.tasks["default/"+sbCustom], "spec", "gateway", "name")
	axFake.mu.Unlock()
	if gotGW != "custom-gw" {
		t.Fatalf("expected custom-gw sandbox gateway, got %q", gotGW)
	}

	// 2. DeleteTaskSession must delete the session's ephemeral AX sandbox (no orphan).
	if err := svc.DeleteTaskSession(adminCtx, "default", "custom-gw-bot", "s-custom"); err != nil {
		t.Fatalf("DeleteTaskSession failed: %v", err)
	}
	axFake.mu.Lock()
	_, stillExists := axFake.tasks["default/"+sbCustom]
	axFake.mu.Unlock()
	if stillExists {
		t.Fatalf("DeleteTaskSession leaked ephemeral AX sandbox %q", sbCustom)
	}

	// 3. DeleteTask on harness agent must delete remaining ephemeral session sandboxes.
	_, _ = svc.CreateTaskSessionWithConfig(adminCtx, "default", "custom-gw-bot", domain.CreateSessionRequest{
		SessionID: "s-del-agent", SandboxIsolation: "session",
	})
	if _, err := svc.InvokeTask(adminCtx, "default", "custom-gw-bot", domain.InvokeRequest{Message: "run", SessionID: "s-del-agent"}); err != nil {
		t.Fatalf("second invoke failed: %v", err)
	}
	sb2, _ := meta.GetSessionSandbox(adminCtx, "default", "custom-gw-bot", "s-del-agent")
	if sb2 == "" {
		t.Fatalf("expected s-del-agent sandbox lease")
	}
	if err := svc.DeleteTask(adminCtx, "default", "custom-gw-bot"); err != nil {
		t.Fatalf("DeleteTask failed: %v", err)
	}
	axFake.mu.Lock()
	_, sb2Exists := axFake.tasks["default/"+sb2]
	axFake.mu.Unlock()
	if sb2Exists {
		t.Fatalf("DeleteTask leaked ephemeral AX sandbox %q", sb2)
	}
}

func TestAtomicIdleReaperSkipsConcurrentlyRenewedSandbox(t *testing.T) {
	ctx := context.Background()
	hub := NewSessionHub()
	baseMeta := testutil.NewMemMeta()
	axFake := newLazyMockAX()
	now := time.Now().UTC()
	old := now.Add(-15 * time.Minute)
	_ = baseMeta.UpdateSessionSandbox(ctx, "default", "bot", "s1", "sbe-renewed", &old)
	axFake.tasks["default/sbe-renewed"] = map[string]any{"metadata": map[string]any{"name": "sbe-renewed"}}

	intercept := &renewInterceptMeta{
		MemMeta: baseMeta,
		onListIdle: func() {
			// Simulate user request renewing the lease after reaper's SELECT and before atomic claim!
			_, _ = baseMeta.RenewSessionSandbox(ctx, "default", "bot", "s1", "sbe-renewed", time.Now().UTC())
		},
	}
	svc := NewHubService(config.Config{
		DefaultAtespace: "default", LazySandboxIdleSeconds: 300,
	}, axFake, nil, nil, hub, nil, "").WithMetadataStore(intercept)

	_, deleted := svc.ReapIdleLazySandboxesOnce(ctx)
	if deleted != 0 {
		t.Fatalf("reaper deleted a concurrently renewed sandbox: deleted=%d", deleted)
	}
	if got, _ := baseMeta.GetSessionSandbox(ctx, "default", "bot", "s1"); got != "sbe-renewed" {
		t.Fatalf("expected renewed lease preserved, got %q", got)
	}
	axFake.mu.Lock()
	_, exists := axFake.tasks["default/sbe-renewed"]
	axFake.mu.Unlock()
	if !exists {
		t.Fatalf("expected renewed AX sandbox to remain intact")
	}
}

func TestCrossReplicaHAApprovalAndLargeToolExecPGFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	adminCtx := testAdminCtx(ctx)

	busParent := &pgLimitedMemoryBus{subs: map[string]func(ClusterEnvelope){}, maxSize: 7500}
	meta := testutil.NewMemMeta()
	hubA, hubB := NewSessionHub(), NewSessionHub()
	svcA := NewHubService(config.Config{DefaultAtespace: "default", HAMode: "postgres"}, nil, nil, nil, hubA, nil, "").
		WithMetadataStore(meta).WithHarnessEngine(harness.NewEngine(16, nil))
	svcB := NewHubService(config.Config{DefaultAtespace: "default", HAMode: "postgres"}, nil, nil, nil, hubB, nil, "").
		WithMetadataStore(meta).WithHarnessEngine(harness.NewEngine(16, nil))

	if err := svcA.EnableClusterBus(ctx, ctx, &pgLimitedBusNode{parent: busParent, id: "rep-a"}); err != nil {
		t.Fatal(err)
	}
	if err := svcB.EnableClusterBus(ctx, ctx, &pgLimitedBusNode{parent: busParent, id: "rep-b"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)

	// 1. Cross-replica HITL approval: Harness run waits on Replica A, admin approves on Replica B.
	_, _ = meta.UpsertHarnessAgent(adminCtx, domain.HarnessAgent{ID: "ha-1", Atespace: "default", Name: "apr-bot"})
	_ = meta.CreateToolApproval(adminCtx, domain.ToolApproval{
		ID: "apr-ha-1", RunID: "req-ha-1", Atespace: "default", TaskName: "apr-bot", ToolName: "run_shell", Status: "pending",
	})
	decCh := make(chan bool, 1)
	go func() {
		dec, err := svcA.harnessApprovals.Request(ctx, "apr-ha-1", 5*time.Second, nil)
		decCh <- (err == nil && dec.Approved)
	}()
	time.Sleep(30 * time.Millisecond)
	if _, err := svcB.DecideToolApproval(adminCtx, "apr-ha-1", domain.ApprovalDecisionRequest{Approved: true, Reason: "ok from rep-b"}); err != nil {
		t.Fatalf("DecideToolApproval on rep-b failed: %v", err)
	}
	select {
	case approved := <-decCh:
		if !approved {
			t.Fatalf("expected approval to resolve true on rep-a")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for cross-replica approval decision on rep-a")
	}

	// 2. PG HA >8KB EventToolExecDone fallback: Replica B opens tool-exec to sandbox on Replica A;
	// Replica A emits a 14KB EventToolExecDone -> persisted via eventSaver & reloaded on Replica B!
	sessA, unreg := hubA.RegisterBridge("default", "sbe-big", "tool-exec")
	defer unreg()
	time.Sleep(40 * time.Millisecond)

	bigOut := strings.Repeat("Z", 14*1024)
	go func() {
		dl := <-sessA.Downlink
		code := 0
		hubA.EmitRunEvent(protocol.BridgeEvent{
			Task: "sbe-big", Atespace: "default", ReqID: dl.ReqID, ExecID: dl.ExecID,
			Type: protocol.EventToolExecDone, Tool: dl.ToolName, Content: bigOut, ExitCode: &code,
		}, 0, time.Now().UTC())
	}()

	evCh, cleanup, err := hubB.OpenToolExec("default", "sbe-big", protocol.DownlinkMessage{
		Type: protocol.DownlinkExecTool, ReqID: "req-big-1", ExecID: "exec-big-1", ToolName: "run_shell", ToolArgs: `{"command":"big"}`,
	})
	if err != nil {
		t.Fatalf("OpenToolExec cross-replica failed: %v", err)
	}
	defer cleanup()
	select {
	case ev := <-evCh:
		if len(ev.Content) != len(bigOut) {
			t.Fatalf("expected 14KB EventToolExecDone via PG ref fallback, got %d bytes", len(ev.Content))
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for 14KB EventToolExecDone across PG HA bus")
	}

	// 3. Stale remoteBridge on Replica B fails fast without hanging 190s and evicts stale presence.
	prevTimeout := haToolExecAckTimeout
	haToolExecAckTimeout = 120 * time.Millisecond
	t.Cleanup(func() { haToolExecAckTimeout = prevTimeout })
	hubB.mu.Lock()
	if hubB.remoteBridges == nil {
		hubB.remoteBridges = map[string]remoteBridgeState{}
	}
	hubB.remoteBridges[sessionKey("default", "sbw-stale")] = remoteBridgeState{Runner: "tool-exec", InstanceID: "dead-replica", LastSeen: time.Now()}
	hubB.mu.Unlock()
	if _, _, err := hubB.OpenToolExec("default", "sbw-stale", protocol.DownlinkMessage{
		Type: protocol.DownlinkExecTool, ReqID: "req-stale", ExecID: "exec-stale", ToolName: "run_shell", ToolArgs: `{"command":"echo hi"}`,
	}); err == nil {
		t.Fatal("expected OpenToolExec on dead remote bridge to fail fast after ACK timeout")
	}
	if online, _, _ := hubB.IsOnline("default", "sbw-stale"); online {
		t.Fatal("expected stale remote bridge presence to be evicted after ACK timeout")
	}
}

func TestHarnessCollabPermissionsAndCustomMCPJSON(t *testing.T) {
	mcps := parseHarnessMCPJSON(`{"mcpServers":{"docs":{"url":"https://mcp.example.com/sse","transport":"sse","headers":{"X-Key":"v"}},"local":{"command":"npx","args":["bad"]}}}`)
	if len(mcps) != 1 || mcps[0].Slug != "docs" || mcps[0].Transport != "sse" {
		t.Fatalf("expected only HTTP/SSE MCP server parsed (INV-H6), got %+v", mcps)
	}
	ask, deny := mergeHarnessPermissions(domain.HarnessAgent{
		ApprovalTools:   []string{"edit_file"},
		ToolPermissions: map[string]string{"run_shell": "deny", "write_file": "ask", "read_file": "allow"},
	})
	if len(deny) != 1 || deny[0] != "run_shell" {
		t.Fatalf("expected run_shell denied, got %v", deny)
	}
	if len(ask) != 2 {
		t.Fatalf("expected edit_file and write_file in ask list, got %v", ask)
	}

	adminCtx := testAdminCtx(context.Background())
	meta := testutil.NewMemMeta()
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, nil, hub, nil, "").
		WithMetadataStore(meta).WithHarnessEngine(harness.NewEngine(16, nil))
	_, _ = meta.UpsertHarnessAgent(adminCtx, domain.HarnessAgent{ID: "ha-leader", Atespace: "default", Name: "leader", CollabEnabled: true})
	_, _ = meta.UpsertHarnessAgent(adminCtx, domain.HarnessAgent{ID: "ha-worker", Atespace: "default", Name: "worker-1", Description: "Specialist"})

	haLeader, _ := meta.GetHarnessAgent(adminCtx, "default", "leader")
	tools, hint, execFn := svc.buildHarnessCollab(*haLeader, protocol.DownlinkMessage{ReqID: "req-c1"})
	if len(tools) != 6 || hint == "" || execFn == nil {
		t.Fatalf("expected 6 collab tools wired for harness agent, got %d", len(tools))
	}
	out, code := execFn(adminCtx, "hub_list_agents", `{}`)
	if code != 0 || !strings.Contains(out, "worker-1") {
		t.Fatalf("expected harness hub_list_agents to discover worker-1, code=%d out=%s", code, out)
	}
	if err := svc.CheckTaskQuota(adminCtx, "default"); errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("unexpected quota failure")
	}
}
