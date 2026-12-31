package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type streamTestRedis struct {
	mu      sync.Mutex
	jsonKV  map[string][]byte
	streams map[string][]struct {
		seq     int
		payload []byte
	}
}

func newStreamTestRedis() *streamTestRedis {
	return &streamTestRedis{
		jsonKV: map[string][]byte{},
		streams: map[string][]struct {
			seq     int
			payload []byte
		}{},
	}
}
func (r *streamTestRedis) Ping(context.Context) error { return nil }
func (r *streamTestRedis) GetJSON(_ context.Context, key string, dst any) (bool, error) {
	r.mu.Lock()
	raw, ok := r.jsonKV[key]
	r.mu.Unlock()
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, dst)
}
func (r *streamTestRedis) SetJSON(_ context.Context, key string, v any, _ time.Duration) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.jsonKV[key] = b
	r.mu.Unlock()
	return nil
}
func (r *streamTestRedis) DeleteCache(_ context.Context, key string) error {
	r.mu.Lock()
	delete(r.jsonKV, key)
	r.mu.Unlock()
	return nil
}
func (r *streamTestRedis) PublishCancel(context.Context, string) error { return nil }
func (r *streamTestRedis) AppendRunStream(_ context.Context, runID string, seq int, payload []byte, _ time.Duration) error {
	r.mu.Lock()
	r.streams[runID] = append(r.streams[runID], struct {
		seq     int
		payload []byte
	}{seq: seq, payload: append([]byte(nil), payload...)})
	r.mu.Unlock()
	return nil
}
func (r *streamTestRedis) ReadRunStream(_ context.Context, runID string, afterSeq, limit int) ([][]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out [][]byte
	for _, it := range r.streams[runID] {
		if it.seq > afterSeq {
			out = append(out, it.payload)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
func (r *streamTestRedis) ListPush(context.Context, string, string) error { return nil }
func (r *streamTestRedis) ListPop(context.Context, string) (string, bool, error) {
	return "", false, nil
}
func (r *streamTestRedis) ListLen(context.Context, string) (int64, error) { return 0, nil }

func TestUnifiedSeqProgressMessagesAndSSEReconnect(t *testing.T) {
	adminCtx := testAdminCtx(context.Background())
	hub := NewSessionHub()
	meta := testutil.NewMemMeta()
	rdb := newStreamTestRedis()

	var step atomic.Int32
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := step.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			// Emit many tiny deltas before tool call so localSeq >> number of coarse PG rows.
			for _, ch := range []string{"我", "先", "查", "看", "两", "个", "技", "能", "文", "档", "。"} {
				fmt.Fprintf(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", ch)
			}
			fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_s1\",\"type\":\"function\",\"function\":{\"name\":\"read_skill\",\"arguments\":\"{\\\"name\\\":\\\"sk1\\\"}\"}},{\"index\":1,\"id\":\"call_s2\",\"type\":\"function\",\"function\":{\"name\":\"read_skill\",\"arguments\":\"{\\\"name\\\":\\\"sk2\\\"}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":\"已完成两个技能核对。\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer llm.Close()

	_ = meta.UpsertModelConfig(adminCtx, domain.ModelConfig{
		ID: "mc-p0", Name: "Mock", TenantID: "default", IsShared: true,
		APIProtocol: "openai-completions", BaseURL: llm.URL,
		ModelID: "mock-1", GatewayName: "platform-ai-gw", SecretName: "ai-sec", IsDefault: true,
	})
	_ = meta.UpsertSkill(adminCtx, domain.Skill{ID: "sk-1", TenantID: "default", IsShared: true, Slug: "sk1", Name: "sk1", Content: "body-1"})
	_ = meta.UpsertSkill(adminCtx, domain.Skill{ID: "sk-2", TenantID: "default", IsShared: true, Slug: "sk2", Name: "sk2", Content: "body-2"})
	secFake := &fakeSecretStore{saved: map[string]string{"default/ai-sec/api-key": "sk-test"}}
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "platform-ai-gw"}, nil, secFake, nil, hub, nil, "").
		WithMetadataStore(meta).WithHarnessEngine(harness.NewEngine(16, nil))
	svc.redis = rdb

	if _, err := svc.CreateTask(adminCtx, domain.CreateTaskRequest{
		Name: "prog-bot", Runner: "builtin-react", ModelConfigID: "mc-p0", SkillIDs: []string{"sk-1", "sk-2"},
	}); err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}

	res, err := svc.InvokeTask(adminCtx, "default", "prog-bot", domain.InvokeRequest{Message: "核对技能", SessionID: "s-p0"})
	if err != nil {
		t.Fatalf("InvokeTask failed: %v", err)
	}
	if res.Content != "已完成两个技能核对。" {
		t.Fatalf("unexpected final content: %q", res.Content)
	}
	if len(res.Messages) != 2 || res.Messages[0].Kind != "progress" || res.Messages[0].Content != "我先查看两个技能文档。" || res.Messages[1].Kind != "final" {
		t.Fatalf("expected progress + final messages in InvokeResult, got %+v", res.Messages)
	}
	// Verify every tool step carries exact ToolCallID and no pre-tool text was folded into thinking.
	seenIDs := map[string]int{}
	for _, st := range res.Steps {
		if st.Kind == "thinking" {
			t.Fatalf("pre-tool progress should not be folded into thinking step: %+v", st)
		}
		if st.ToolCallID != "" {
			seenIDs[st.ToolCallID]++
		}
	}
	if seenIDs["call_s1"] != 2 || seenIDs["call_s2"] != 2 {
		t.Fatalf("expected both parallel calls correlated on call+result, got %+v", seenIDs)
	}

	// Verify PG run_events seq matches unified monotonic seq space so reconnecting mid-turn misses ZERO events!
	allPersisted, err := svc.ListRunEvents(adminCtx, res.RunID, 0)
	if err != nil || len(allPersisted) < 5 {
		t.Fatalf("ListRunEvents(0) failed: len=%d err=%v", len(allPersisted), err)
	}
	var progressSeq int
	for _, rec := range allPersisted {
		if rec.EventType == protocol.EventMessageCommit && rec.Event.MessageKind == "progress" {
			progressSeq = rec.Seq
			break
		}
	}
	if progressSeq <= 1 {
		t.Fatalf("expected progress commit seq > 1 (accounting for preceding deltas), got %d", progressSeq)
	}
	afterProgress, err := svc.ListRunEvents(adminCtx, res.RunID, progressSeq)
	if err != nil {
		t.Fatalf("ListRunEvents(progressSeq) failed: %v", err)
	}
	sawToolResult, sawDone := false, false
	for _, rec := range afterProgress {
		if rec.Seq <= progressSeq {
			t.Fatalf("returned event seq %d <= afterSeq %d", rec.Seq, progressSeq)
		}
		if rec.EventType == protocol.EventToolResult {
			sawToolResult = true
		}
		if rec.EventType == protocol.EventDone {
			sawDone = true
		}
	}
	if !sawToolResult || !sawDone {
		t.Fatalf("SSE reconnect after progressSeq=%d missed events: sawToolResult=%v sawDone=%v got=%d", progressSeq, sawToolResult, sawDone, len(afterProgress))
	}

	// Verify persisted transcript retains Messages for UI while staying single-assistant-turn for next LLM call.
	msgs, _ := meta.ListTranscript(adminCtx, "default", "prog-bot", "s-p0", 10)
	if len(msgs) != 2 || len(msgs[1].Messages) != 2 || msgs[1].Content != "已完成两个技能核对。" {
		t.Fatalf("unexpected persisted transcript: %+v", msgs)
	}
}

func TestSnapshotFailureDirtyOfflineBackgroundJobsAndStartupSkip(t *testing.T) {
	adminCtx := testAdminCtx(context.Background())
	hub := NewSessionHub()
	meta := testutil.NewMemMeta()
	store := testutil.NewMemObj()
	axFake := newLazyMockAX()
	svc := NewHubService(config.Config{
		DefaultAtespace: "default", DefaultGatewayName: "platform-ai-gw",
		PlatformHost: "ax-platform.local", PlatformPort: 8080,
		LazySandboxIdleSeconds: 60,
	}, axFake, nil, store, hub, nil, "").WithMetadataStore(meta)

	// 1. Dirty offline sandbox MUST NOT be deleted by reaper; must mark recovery_required.
	old := time.Now().UTC().Add(-10 * time.Minute)
	_ = meta.UpsertSessionConfig(adminCtx, "default", "bot", "s-dirty", domain.SessionConfig{SandboxIsolation: "session"})
	_ = meta.UpdateSessionSandbox(adminCtx, "default", "bot", "s-dirty", "sbe-dirty1", &old)
	_ = meta.MarkSessionSnapshotDirty(adminCtx, "default", "bot", "s-dirty")
	axFake.tasks["default/sbe-dirty1"] = map[string]any{"metadata": map[string]any{"name": "sbe-dirty1"}}

	_, del := svc.ReapIdleLazySandboxesOnce(adminCtx)
	if del != 0 {
		t.Fatalf("reaper deleted dirty offline sandbox! del=%d", del)
	}
	if _, exists := axFake.tasks["default/sbe-dirty1"]; !exists {
		t.Fatalf("dirty offline AX sandbox was unexpectedly deleted")
	}
	if sc, _ := meta.GetSessionConfig(adminCtx, "default", "bot", "s-dirty"); sc == nil || sc.SandboxRecoveryState != "recovery_required" {
		t.Fatalf("expected sandbox_recovery_state=recovery_required, got %+v", sc)
	}

	// 2. Active background shell job reported via bridge_heartbeat pins lease against idle reaper.
	_ = meta.UpsertSessionConfig(adminCtx, "default", "bot", "s-job", domain.SessionConfig{SandboxIsolation: "session"})
	_ = meta.UpdateSessionSandbox(adminCtx, "default", "bot", "s-job", "sbe-job1", &old)
	axFake.tasks["default/sbe-job1"] = map[string]any{"metadata": map[string]any{"name": "sbe-job1"}}
	one := 1
	svc.RecordBridgeEvent(adminCtx, protocol.BridgeEvent{
		Atespace: "default", Task: "sbe-job1", Type: protocol.EventStatus, Phase: "bridge_heartbeat", ActiveJobs: &one,
	})
	// Even backdating last_used_at after heartbeat, active_jobs=1 must block reaping!
	_ = meta.UpdateSessionSandbox(adminCtx, "default", "bot", "s-job", "sbe-job1", &old)
	if _, delJob := svc.ReapIdleLazySandboxesOnce(adminCtx); delJob != 0 {
		t.Fatalf("reaper killed sandbox with active background shell_job!")
	}
	zero := 0
	svc.RecordBridgeEvent(adminCtx, protocol.BridgeEvent{
		Atespace: "default", Task: "sbe-job1", Type: protocol.EventStatus, Phase: "bridge_heartbeat", ActiveJobs: &zero,
	})
	_ = meta.UpdateSessionSandbox(adminCtx, "default", "bot", "s-job", "sbe-job1", &old)
	if _, delJob := svc.ReapIdleLazySandboxesOnce(adminCtx); delJob != 1 {
		t.Fatalf("expected sandbox reaped after background job finished, got del=%d", delJob)
	}

	// 3. Snapshot restore failure MUST fail acquire and mark restore_failed (never silently return Ready).
	stopBridges := make(chan struct{})
	defer close(stopBridges)
	var startupCalls atomic.Int32
	axFake.onResume = func(ns, name string) {
		sb, _ := hub.RegisterBridge(ns, name, builtin.ToolExecRunnerName)
		go func() {
			for {
				select {
				case <-stopBridges:
					return
				case dm := <-sb.Downlink:
					code := 0
					out := `{"ok":true}`
					if dm.ToolName == builtin.InternalToolSnapshotRestore {
						code = 1
						out = "corrupt gzip archive"
					} else if dm.ToolName == builtin.InternalToolRunStartup {
						startupCalls.Add(1)
						out = `{"ran":true}`
					}
					svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
						Atespace: ns, Task: name, ReqID: dm.ReqID, ExecID: dm.ExecID,
						Type: protocol.EventToolExecDone, Tool: dm.ToolName, Content: out, ExitCode: &code,
					})
				}
			}
		}()
	}
	ha := domain.HarnessAgent{ID: "ha-r", Atespace: "default", Name: "restore-bot", OwnerID: "u-alice"}
	_, _ = meta.UpsertHarnessAgent(adminCtx, ha)
	_ = meta.UpsertSessionConfig(adminCtx, "default", "restore-bot", "s-fail", domain.SessionConfig{SandboxIsolation: "session"})
	_ = meta.SaveSessionSnapshotMeta(adminCtx, "default", "restore-bot", "s-fail", "snap-key-1", 100, "sha", time.Now().UTC())
	if _, _, err := svc.acquireLazySandbox(adminCtx, ha, "s-fail", nil); err == nil {
		t.Fatalf("expected acquireLazySandbox to fail when snapshot restore fails")
	}
	if sc, _ := meta.GetSessionConfig(adminCtx, "default", "restore-bot", "s-fail"); sc == nil || sc.SandboxRecoveryState != "restore_failed" {
		t.Fatalf("expected restore_failed recovery state, got %+v", sc)
	}
	// Second acquire MUST NOT silently reuse an unrestored online sandbox!
	if sb2, _, err := svc.acquireLazySandbox(adminCtx, ha, "s-fail", nil); err == nil {
		t.Fatalf("expected second acquireLazySandbox to fail while restore still fails, got sb=%q", sb2)
	}
	if bound, _ := meta.GetSessionSandbox(adminCtx, "default", "restore-bot", "s-fail"); bound != "" {
		t.Fatalf("expected failed restore to unbind sandbox, still bound to %q", bound)
	}

	// 4. In-place Resume skips redundant startup_script once sandbox_startup_done=true.
	_ = meta.UpsertUserWorkspace(adminCtx, domain.UserWorkspaceRecord{
		Atespace: "default", Name: "ws-startup", GatewayName: "platform-ai-gw", StartupScript: "echo init",
	})
	haWS := domain.HarnessAgent{ID: "ha-ws", Atespace: "default", Name: "ws-bot", WorkspaceName: "ws-startup", OwnerID: "u-alice"}
	_, _ = meta.UpsertHarnessAgent(adminCtx, haWS)
	aliceCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u-alice", Username: "alice", Role: "developer"}})
	sb1, shared1, err := svc.acquireLazySandbox(aliceCtx, haWS, "s1", nil)
	if err != nil || !shared1 || startupCalls.Load() != 1 {
		t.Fatalf("expected cold acquire to run startup_script once, got sb=%q shared=%v calls=%d err=%v", sb1, shared1, startupCalls.Load(), err)
	}
	// Simulate suspend (disconnect bridge + mark suspended), then resume in-place.
	hub.DisconnectBridge("default", sb1)
	now := time.Now().UTC()
	_ = meta.UpdateHarnessSandboxState(aliceCtx, "default", "ws-bot", sb1, "suspended", &now)
	sb2, shared2, err := svc.acquireLazySandbox(aliceCtx, haWS, "s1", nil)
	if err != nil || !shared2 || sb2 != sb1 || startupCalls.Load() != 1 {
		t.Fatalf("expected in-place resume to skip redundant startup_script (calls=1), got sb=%q calls=%d err=%v", sb2, startupCalls.Load(), err)
	}

	// 5. Different platform user calling another user's shared Agent gets isolated per-session sandbox.
	bobCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u-bob", Username: "bob", Role: "developer"}})
	sbBob, sharedBob, err := svc.acquireLazySandbox(bobCtx, haWS, "s1", nil)
	if err != nil || sharedBob || sbBob == sb1 || !strings.HasPrefix(sbBob, "sbe-") {
		t.Fatalf("expected different platform user isolated to sbe-* sandbox, got sb=%q shared=%v err=%v", sbBob, sharedBob, err)
	}
}

func TestToolExecutorRejectsStaleLeaseGeneration(t *testing.T) {
	te := builtin.NewToolExecutor(bridgecfg.Config{WorkspaceDir: t.TempDir(), Runner: builtin.ToolExecRunnerName}, nil)
	defer te.Close()

	out1, code1, _ := te.ExecuteSingleTool(context.Background(), protocol.DownlinkMessage{
		ToolName: "run_shell", ToolArgs: `{"command":"echo gen2"}`, LeaseGen: 2,
	})
	if code1 != 0 || !strings.Contains(out1, "gen2") {
		t.Fatalf("expected gen=2 to succeed, got code=%d out=%q", code1, out1)
	}
	outOld, codeOld, _ := te.ExecuteSingleTool(context.Background(), protocol.DownlinkMessage{
		ToolName: "run_shell", ToolArgs: `{"command":"echo gen1"}`, LeaseGen: 1,
	})
	if codeOld == 0 || !strings.Contains(outOld, "stale sandbox lease generation") {
		t.Fatalf("expected stale gen=1 rejected, got code=%d out=%q", codeOld, outOld)
	}
}

func TestSharedAgentAutomaticSnapshotFallbackAndRecovery(t *testing.T) {
	adminCtx := testAdminCtx(context.Background())
	hub := NewSessionHub()
	meta := testutil.NewMemMeta()
	store := testutil.NewMemObj()
	axFake := newLazyMockAX()
	svc := NewHubService(config.Config{
		DefaultAtespace: "default", DefaultGatewayName: "platform-ai-gw",
		PlatformHost: "ax-platform.local", PlatformPort: 8080,
		LazySandboxIdleSeconds: 60,
	}, axFake, nil, store, hub, nil, "").WithMetadataStore(meta)

	old := time.Now().UTC().Add(-2 * time.Hour)
	ha, err := meta.UpsertHarnessAgent(adminCtx, domain.HarnessAgent{
		ID: "ha-shd", Atespace: "default", Name: "shared-bot",
		SandboxTaskName: "sb-shared-bot-1234", SandboxState: "running", SandboxLastUsedAt: &old,
	})
	if err != nil {
		t.Fatalf("upsert harness agent: %v", err)
	}
	axFake.tasks["default/"+ha.SandboxTaskName] = map[string]any{"metadata": map[string]any{"name": ha.SandboxTaskName}}

	svc.markHarnessSnapshotDirty(adminCtx, "default", ha.Name)
	fresh, _ := meta.GetHarnessAgent(adminCtx, "default", ha.Name)
	if fresh == nil || !fresh.SnapshotDirty {
		t.Fatalf("expected SnapshotDirty=true, got %+v", fresh)
	}

	sb, unreg := hub.RegisterBridge("default", ha.SandboxTaskName, builtin.ToolExecRunnerName)
	defer unreg()
	savedArgsCh := make(chan string, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case dl, ok := <-sb.Downlink:
				if !ok {
					return
				}
				if dl.ToolName == builtin.InternalToolSnapshotSave {
					savedArgsCh <- dl.ToolArgs
					_, _ = svc.PutSessionSnapshot(adminCtx, "default", ha.Name, sharedAgentSnapshotSessionID, []byte("fake-gzip-shared-v1"))
					code := 0
					svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
						Atespace: "default", Task: ha.SandboxTaskName, ReqID: dl.ReqID, ExecID: dl.ExecID,
						Type: protocol.EventToolExecDone, Tool: dl.ToolName, ExitCode: &code, Content: `{"saved":true,"size":19}`,
					})
				}
			}
		}
	}()

	susp, del := svc.ReapIdleLazySandboxesOnce(adminCtx)
	if susp != 1 || del != 0 {
		t.Fatalf("expected shared agent suspended=1 deleted=0, got susp=%d del=%d", susp, del)
	}
	select {
	case savedArgs := <-savedArgsCh:
		if !strings.Contains(savedArgs, sharedAgentSnapshotSessionID) {
			t.Fatalf("expected shared agent snapshot URL with %q, got %q", sharedAgentSnapshotSessionID, savedArgs)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for automatic shared agent snapshot save")
	}

	// Verify zero synthetic task_sessions row was created for shared agent snapshots.
	if sc, _ := meta.GetSessionConfig(adminCtx, "default", ha.Name, sharedAgentSnapshotSessionID); sc != nil {
		t.Fatalf("shared agent snapshot must not pollute task_sessions: %+v", sc)
	}
	after, _ := meta.GetHarnessAgent(adminCtx, "default", ha.Name)
	if after == nil || after.SnapshotKey == "" || after.SnapshotDirty {
		t.Fatalf("expected harness agent snapshot persisted and clean, got %+v", after)
	}
	raw, _, err := svc.GetSessionSnapshot(adminCtx, "default", ha.Name, sharedAgentSnapshotSessionID)
	if err != nil || string(raw) != "fake-gzip-shared-v1" {
		t.Fatalf("GetSessionSnapshot(shared) got %q err=%v", string(raw), err)
	}

	// Verify pickSharedRestoreSnapshot prefers the newer snapshot when both exist.
	t1 := time.Now().UTC().Add(-time.Minute)
	t2 := time.Now().UTC()
	if k, src := pickSharedRestoreSnapshot("s1", "sess-k", &t1, "agent-k", &t2); k != "agent-k" || src != sharedAgentSnapshotSessionID {
		t.Fatalf("expected newer agent snapshot, got key=%q src=%q", k, src)
	}
	if k, src := pickSharedRestoreSnapshot("s1", "sess-k", &t2, "agent-k", &t1); k != "sess-k" || src != "s1" {
		t.Fatalf("expected newer session snapshot, got key=%q src=%q", k, src)
	}
}

func TestPhase0PersistentSaveFailureBlocksSuspendAndLeaseRefRejectsZeroGen(t *testing.T) {
	adminCtx := testAdminCtx(context.Background())
	hub := NewSessionHub()
	meta := testutil.NewMemMeta()
	store := testutil.NewMemObj()
	axFake := newLazyMockAX()
	svc := NewHubService(config.Config{
		DefaultAtespace: "default", DefaultGatewayName: "platform-ai-gw",
		PlatformHost: "ax-platform.local", PlatformPort: 8080,
		LazySandboxIdleSeconds: 60, LazySandboxPersistentIdleSeconds: 60,
	}, axFake, nil, store, hub, nil, "").WithMetadataStore(meta)

	stopCh := make(chan struct{})
	defer close(stopCh)

	// 1. Persistent session sandbox whose snapshot save fails MUST NOT be suspended.
	old := time.Now().UTC().Add(-10 * time.Minute)
	_ = meta.UpsertSessionConfig(adminCtx, "default", "pbot", "s-persist", domain.SessionConfig{SandboxIsolation: "persistent"})
	_ = meta.UpdateSessionSandbox(adminCtx, "default", "pbot", "s-persist", "sbp-fail1", &old)
	_ = meta.MarkSessionSnapshotDirty(adminCtx, "default", "pbot", "s-persist")
	axFake.tasks["default/sbp-fail1"] = map[string]any{"metadata": map[string]any{"name": "sbp-fail1"}}
	sb, _ := hub.RegisterBridge("default", "sbp-fail1", builtin.ToolExecRunnerName)
	go func() {
		for {
			select {
			case <-stopCh:
				return
			case dm := <-sb.Downlink:
				code := 1
				svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
					Atespace: "default", Task: "sbp-fail1", ReqID: dm.ReqID, ExecID: dm.ExecID,
					Type: protocol.EventToolExecDone, Tool: dm.ToolName, Content: "disk full", ExitCode: &code,
				})
			}
		}
	}()

	susp, del := svc.ReapIdleLazySandboxesOnce(adminCtx)
	if susp != 0 || del != 0 {
		t.Fatalf("expected persistent save failure to block suspend/delete, got susp=%d del=%d", susp, del)
	}
	if sc, _ := meta.GetSessionConfig(adminCtx, "default", "pbot", "s-persist"); sc == nil || sc.SandboxRecoveryState != "save_failed" {
		t.Fatalf("expected save_failed recovery state, got %+v", sc)
	}

	// 2. Stale/missing lease binding MUST fail acquireLeaseRef instead of dispatching LeaseGen=0.
	if gen, err := svc.acquireLeaseRef(adminCtx, "default", "pbot", "s-missing", "sbe-unbound", false); err == nil || gen != 0 {
		t.Fatalf("expected missing lease ref to fail, got gen=%d err=%v", gen, err)
	}
}
