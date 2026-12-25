package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func makeTestTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), ModTime: time.Now().UTC()})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gw.Close()
	return buf.Bytes()
}

func TestSessionDynamicEnvBindingSnapshotAndZeroWakeProbes(t *testing.T) {
	ax, meta, store, hub := testutil.NewMemAX(), testutil.NewMemMeta(), testutil.NewMemObj(), NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, store, hub, nil, "").WithMetadataStore(meta)
	ctx := domain.WithAuthPrincipal(t.Context(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})

	// 1. Seed Workspace (Environment) with startup_script & mount.
	_ = meta.UpsertUserWorkspace(ctx, domain.UserWorkspaceRecord{
		Atespace: "default", Name: "repo-env", GatewayName: "platform-ai-gw",
		StartupScript: "echo ready",
		Mounts:        []domain.WorkspaceMount{{Name: "datasets", Provider: "minio", Prefix: "datasets/", MountPath: "mounts/datasets", Mode: "ro"}},
	})
	_, _ = ax.CreateTask(ctx, map[string]any{"metadata": map[string]any{"name": "dev-agent", "atespace": "default"}})

	// 2. Bind Environment dynamically to Session (4-entity model).
	sess, err := svc.CreateTaskSessionWithConfig(ctx, "default", "dev-agent", domain.CreateSessionRequest{
		SessionID:     "sess-repo-a",
		Title:         "PR Review",
		WorkspaceName: "repo-env",
	})
	if err != nil {
		t.Fatalf("CreateTaskSessionWithConfig failed: %v", err)
	}
	if sess.WorkspaceName != "repo-env" || sess.SandboxIsolation != "shared" {
		t.Fatalf("unexpected session env binding: %+v", sess)
	}

	// 3. Upload a persisted snapshot and verify zero-wake workspaceTree / workspaceFile / workspaceDiff!
	archive := makeTestTarGz(t, map[string]string{
		"README.md":   "# Hello Snapshot\n",
		"src/main.go": "package main\nfunc main() {}\n",
	})
	snapRes, err := svc.PutSessionSnapshot(ctx, "default", "dev-agent", "sess-repo-a", archive)
	if err != nil || !snapRes.Saved || snapRes.Size <= 0 {
		t.Fatalf("PutSessionSnapshot failed: %+v err=%v", snapRes, err)
	}

	tree, err := svc.GetSessionWorkspaceTree(ctx, "default", "dev-agent", "sess-repo-a", "", 100)
	if err != nil || tree.Source != "snapshot" || len(tree.Entries) < 3 {
		t.Fatalf("expected snapshot tree with synthesized src dir, got %+v err=%v", tree, err)
	}
	fileRes, err := svc.ReadSessionWorkspaceFile(ctx, "default", "dev-agent", "sess-repo-a", "src/main.go", 4096)
	if err != nil || fileRes.Source != "snapshot" || !strings.Contains(fileRes.Content, "func main()") {
		t.Fatalf("expected snapshot file read, got %+v err=%v", fileRes, err)
	}
	diffRes, err := svc.GetSessionWorkspaceDiff(ctx, "default", "dev-agent", "sess-repo-a", "")
	if err != nil || diffRes.Source != "snapshot" || len(diffRes.Files) != 2 {
		t.Fatalf("expected snapshot diff inventory, got %+v err=%v", diffRes, err)
	}

	// 4. Verify zero-privilege MinIO mount archive respects tenant prefix isolation.
	_ = store.PutObject(ctx, "default/datasets/sales.csv", "text/csv", []byte("a,b\n1,2\n"))
	_ = store.PutObject(ctx, "other-tenant/datasets/secret.csv", "text/csv", []byte("secret"))
	mntTar, err := svc.BuildWorkspaceMountArchive(ctx, "default", "repo-env", "datasets")
	if err != nil || len(mntTar) == 0 {
		t.Fatalf("BuildWorkspaceMountArchive failed: err=%v", err)
	}
	mntTree, err := readSnapshotTree(mntTar, "", 50)
	if err != nil || len(mntTree.Entries) != 1 || mntTree.Entries[0].Path != "sales.csv" {
		t.Fatalf("unexpected mount archive contents: %+v err=%v", mntTree, err)
	}

	// 5. Live tool_output streaming through OpenToolExec reaches OnToolOutput callback cleanly.
	sb, unreg := hub.RegisterBridge("default", "sbe-live1", "tool-exec")
	defer unreg()
	go func() {
		for dm := range sb.Downlink {
			svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
				Atespace: "default", Task: "sbe-live1", ReqID: dm.ReqID, ExecID: dm.ExecID,
				Type: protocol.EventToolOutput, Tool: "run_shell", Content: "building...\n",
				Meta: map[string]any{"stream": "stdout"},
			})
			zero := 0
			svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
				Atespace: "default", Task: "sbe-live1", ReqID: dm.ReqID, ExecID: dm.ExecID,
				Type: protocol.EventToolExecDone, Tool: "run_shell", Content: "building...\ndone", ExitCode: &zero,
			})
		}
	}()
	now := time.Now().UTC()
	_ = meta.UpsertSessionConfig(ctx, "default", "dev-agent", "sess-stream", domain.SessionConfig{SandboxIsolation: "session"})
	_ = meta.UpdateSessionSandbox(ctx, "default", "dev-agent", "sess-stream", "sbe-live1", &now)
	ha := domain.HarnessAgent{Atespace: "default", Name: "dev-agent"}
	var gotStream, gotChunk string
	out, code, _ := svc.newLazySandboxExecutor(ha).ExecuteTool(ctx, harness.SandboxToolCall{
		ReqID: "req-s1", Atespace: "default", TaskName: "dev-agent", SessionID: "sess-stream",
		ToolName: "run_shell", ToolArgs: `{"command":"echo hi"}`,
		OnToolOutput: func(stream, chunk string) {
			gotStream, gotChunk = stream, chunk
		},
	})
	if code != 0 || !strings.Contains(out, "done") || gotStream != "stdout" || gotChunk != "building...\n" {
		t.Fatalf("streaming tool_output failed: code=%d out=%q stream=%q chunk=%q", code, out, gotStream, gotChunk)
	}
	sc, _ := meta.GetSessionConfig(ctx, "default", "dev-agent", "sess-stream")
	if sc == nil || !sc.SnapshotDirty {
		t.Fatalf("expected run_shell to mark session snapshot dirty, got %+v", sc)
	}
}

func TestMountSecurityIsolationAndSignedURLs(t *testing.T) {
	ax, meta, store, hub := testutil.NewMemAX(), testutil.NewMemMeta(), testutil.NewMemObj(), NewSessionHub()
	meta.Tenants["default"] = domain.Tenant{ID: "default", Slug: "default", Name: "Default", IsDefault: true}
	meta.Tenants["tenant-b"] = domain.Tenant{ID: "tenant-b", Slug: "tenant-b", Name: "Tenant B"}
	_ = meta.UpsertTenantMember(t.Context(), "default", "u-a", "developer")

	svc := NewHubService(config.Config{
		DefaultAtespace: "default", BridgeToken: "shared-bridge-tok", MinIOSecretKey: "cp-only-minio-secret",
		PlatformHost: "ax-platform.local", PlatformPort: 8080,
	}, ax, nil, store, hub, nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(t.Context(), domain.AuthPrincipal{User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}})
	userACtx := domain.WithAuthPrincipal(t.Context(), domain.AuthPrincipal{User: domain.User{ID: "u-a", Username: "alice", Role: "member"}, AuthType: "session"})

	_ = meta.UpsertUserWorkspace(adminCtx, domain.UserWorkspaceRecord{
		Atespace: "tenant-b", Name: "ws-b", GatewayName: "gw",
		Mounts: []domain.WorkspaceMount{
			{Name: "data", Provider: "minio", Prefix: "data/", MountPath: "mounts/data", Mode: "ro"},
			{Name: "bad-s3", Provider: "s3", Prefix: "", MountPath: "mounts/s3", Mode: "ro"},
			{Name: "bad-internal", Provider: "minio", Prefix: "_session_snapshots/", MountPath: "mounts/snap", Mode: "ro"},
		},
	})
	_ = store.PutObject(adminCtx, "tenant-b/data/secret.txt", "text/plain", []byte("top-secret"))
	_ = store.PutObject(adminCtx, "_session_snapshots/default/bot/abc.tar.gz", "application/gzip", []byte("snap"))

	// Cross-tenant ListWorkspaceMountObjects must be rejected for user in tenant A.
	if _, err := svc.ListWorkspaceMountObjects(userACtx, "tenant-b", "ws-b", "data", "", 10); err == nil {
		t.Fatalf("expected cross-tenant ListWorkspaceMountObjects to be rejected")
	}
	// Non-minio provider must never fall through to unscoped internal MinIO bucket.
	if _, err := svc.BuildWorkspaceMountArchive(adminCtx, "tenant-b", "ws-b", "bad-s3"); err == nil {
		t.Fatalf("expected s3 provider on internal MinIO store to be rejected")
	}
	// Platform internal prefix _session_snapshots/ must be rejected.
	if _, err := svc.BuildWorkspaceMountArchive(adminCtx, "tenant-b", "ws-b", "bad-internal"); err == nil {
		t.Fatalf("expected internal _-prefixed mount to be rejected")
	}

	// Signed snapshot URL must reject tampered tenant/op and expired timestamps.
	snapURL := svc.SignedSessionSnapshotURL("put", "default", "bot-a", "s1", 5*time.Minute)
	u, err := url.Parse(snapURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if !svc.VerifySessionSnapshotSignature("put", "default", "bot-a", "s1", q.Get("exp"), q.Get("sig")) {
		t.Fatalf("valid snapshot signature rejected")
	}
	if svc.VerifySessionSnapshotSignature("get", "default", "bot-a", "s1", q.Get("exp"), q.Get("sig")) {
		t.Fatalf("signature for put should not verify for get")
	}
	if svc.VerifySessionSnapshotSignature("put", "tenant-b", "bot-a", "s1", q.Get("exp"), q.Get("sig")) {
		t.Fatalf("signature for default should not verify for tenant-b")
	}
	if svc.VerifySessionSnapshotSignature("put", "default", "bot-a", "s1", "1", q.Get("sig")) {
		t.Fatalf("expired signature should be rejected")
	}
	// Signed mount archive URL verification.
	mntURL := svc.SignedMountArchiveURL("tenant-b", "ws-b", "data", 5*time.Minute)
	mu, _ := url.Parse(mntURL)
	mq := mu.Query()
	if !svc.VerifyMountArchiveSignature("tenant-b", "ws-b", "data", mq.Get("exp"), mq.Get("sig")) {
		t.Fatalf("valid mount archive signature rejected")
	}
	if svc.VerifyMountArchiveSignature("default", "ws-b", "data", mq.Get("exp"), mq.Get("sig")) {
		t.Fatalf("cross-tenant mount signature must fail")
	}
}

func TestPersistentSessionSandboxSuspendsInsteadOfDeleting(t *testing.T) {
	axFake := newLazyMockAX()
	meta, hub := testutil.NewMemMeta(), NewSessionHub()
	svc := NewHubService(config.Config{
		DefaultAtespace: "default", DefaultGatewayName: "platform-ai-gw",
		PlatformHost: "ax-platform.local", PlatformPort: 8080,
		LazySandboxIdleSeconds: 60,
	}, axFake, nil, nil, hub, nil, "").WithMetadataStore(meta).WithHarnessEngine(harness.NewEngine(8, nil))
	adminCtx := domain.WithAuthPrincipal(t.Context(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})

	stopBridges := make(chan struct{})
	defer close(stopBridges)
	axFake.onResume = func(ns, name string) {
		attachFakeToolExecBridge(hub, svc, ns, name, stopBridges)
	}

	_, _ = meta.UpsertHarnessAgent(adminCtx, domain.HarnessAgent{ID: "ha-py", Atespace: "default", Name: "py-bot"})

	// 1. Default mode (shared): Agent without custom workspace reuses ONE persistent sandbox across sessions,
	// suspends on idle (preserving pip packages), and resumes via ResumeTask.
	ha, _ := meta.GetHarnessAgent(adminCtx, "default", "py-bot")
	sbShared1, shared1, err := svc.acquireLazySandbox(adminCtx, *ha, "sess-chat-1", nil)
	if err != nil || !shared1 || !strings.HasPrefix(sbShared1, "sb-") {
		t.Fatalf("expected default Agent shared persistent sandbox sb-*, got %q shared=%v err=%v", sbShared1, shared1, err)
	}
	sbShared2, shared2, err := svc.acquireLazySandbox(adminCtx, *ha, "sess-chat-2", nil)
	if err != nil || !shared2 || sbShared2 != sbShared1 {
		t.Fatalf("expected second session to reuse Agent persistent sandbox %q, got %q shared=%v err=%v", sbShared1, sbShared2, shared2, err)
	}
	// Multi-end-user proxy calls with X-End-User-Id must stay isolated and never share Agent sandbox.
	euCtx := domain.WithEndUserID(adminCtx, "end-user-99")
	sbEU, sharedEU, err := svc.acquireLazySandbox(euCtx, *ha, "sess-eu", nil)
	if err != nil || sharedEU || !strings.HasPrefix(sbEU, "sbe-") || sbEU == sbShared1 {
		t.Fatalf("expected end_user_id call to get isolated sbe-* sandbox, got %q shared=%v err=%v", sbEU, sharedEU, err)
	}

	// 2. Explicit persistent session isolation gets its own sbp-* sandbox that suspends instead of deleting.
	if _, err := svc.CreateTaskSessionWithConfig(adminCtx, "default", "py-bot", domain.CreateSessionRequest{
		SessionID: "sess-pip", Title: "Python Work", SandboxIsolation: "persistent",
	}); err != nil {
		t.Fatalf("CreateTaskSessionWithConfig persistent failed: %v", err)
	}

	sbTask, sharedPip, err := svc.acquireLazySandbox(adminCtx, *ha, "sess-pip", nil)
	if err != nil || sharedPip || !strings.HasPrefix(sbTask, "sbp-") {
		t.Fatalf("expected sbp-* persistent session sandbox, got %q shared=%v err=%v", sbTask, sharedPip, err)
	}

	// Backdate last_used and run reaper -> must SuspendTask (NOT DeleteTask) and preserve session binding.
	old := time.Now().UTC().Add(-10 * time.Minute)
	_ = meta.UpdateSessionSandbox(adminCtx, "default", "py-bot", "sess-pip", sbTask, &old)
	susp, del := svc.ReapIdleLazySandboxesOnce(adminCtx)
	if susp != 1 || del != 0 {
		t.Fatalf("expected persistent session sandbox suspended (1) not deleted (0), got susp=%d del=%d", susp, del)
	}
	if bound, _ := meta.GetSessionSandbox(adminCtx, "default", "py-bot", "sess-pip"); bound != sbTask {
		t.Fatalf("expected persistent sandbox binding %q preserved after idle suspend, got %q", sbTask, bound)
	}
	// Second immediate reaper tick on already-suspended sandbox must be a no-op.
	if susp2, del2 := svc.ReapIdleLazySandboxesOnce(adminCtx); susp2 != 0 || del2 != 0 {
		t.Fatalf("expected second reaper sweep to skip already-suspended sandbox, got susp=%d del=%d", susp2, del2)
	}
	// Re-acquiring must ResumeTask the exact same sandbox (preserving pip installs) without CreateTask.
	axFake.mu.Lock()
	createdBefore := len(axFake.createdNames)
	axFake.mu.Unlock()
	woken, sharedWoken, err := svc.acquireLazySandbox(adminCtx, *ha, "sess-pip", nil)
	if err != nil || sharedWoken || woken != sbTask {
		t.Fatalf("expected wake to reuse %q, got %q shared=%v err=%v", sbTask, woken, sharedWoken, err)
	}
	axFake.mu.Lock()
	createdAfter := len(axFake.createdNames)
	axFake.mu.Unlock()
	if createdAfter != createdBefore {
		t.Fatalf("expected wake to reuse suspended sandbox without CreateTask, created grew %d -> %d", createdBefore, createdAfter)
	}
}

type fakeRedisCache struct {
	data map[string][]byte
}

func (f *fakeRedisCache) Ping(context.Context) error { return nil }
func (f *fakeRedisCache) GetJSON(_ context.Context, key string, dst any) (bool, error) {
	raw, ok := f.data[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, dst)
}
func (f *fakeRedisCache) SetJSON(_ context.Context, key string, v any, _ time.Duration) error {
	if f.data == nil {
		f.data = map[string][]byte{}
	}
	raw, err := json.Marshal(v)
	if err == nil {
		f.data[key] = raw
	}
	return err
}
func (f *fakeRedisCache) DeleteCache(_ context.Context, key string) error {
	delete(f.data, key)
	return nil
}
func (f *fakeRedisCache) PublishCancel(context.Context, string) error { return nil }
func (f *fakeRedisCache) AppendRunStream(context.Context, string, int, []byte, time.Duration) error {
	return nil
}
func (f *fakeRedisCache) ListPush(context.Context, string, string) error { return nil }
func (f *fakeRedisCache) ListPop(context.Context, string) (string, bool, error) {
	return "", false, nil
}
func (f *fakeRedisCache) ListLen(context.Context, string) (int64, error) { return 0, nil }

func TestHarnessAgentRedisCacheDoesNotLoseAgentEnv(t *testing.T) {
	meta := testutil.NewMemMeta()
	rc := &fakeRedisCache{data: map[string][]byte{}}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").
		WithMetadataStore(meta).WithRedisStore(rc)
	ctx := t.Context()

	_, _ = meta.UpsertHarnessAgent(ctx, domain.HarnessAgent{
		ID: "ha-env", Atespace: "default", Name: "env-bot", Env: map[string]string{"CUSTOM_API_TOKEN": "tok-123"},
	})
	a1, err := svc.getHarnessAgent(ctx, "default", "env-bot")
	if err != nil || a1 == nil || a1.Env["CUSTOM_API_TOKEN"] != "tok-123" {
		t.Fatalf("first fetch lost Env: %+v err=%v", a1, err)
	}
	// INV-H4: raw env must NOT be written to Redis.
	if len(rc.data) != 0 {
		t.Fatalf("expected agent with Env not to be cached in Redis, got keys=%d", len(rc.data))
	}
	// Simulate local cache expiry -> subsequent fetch reloads full Env from PG without losing it.
	svc.harnessAgentCache.Delete(harnessCacheKey("default", "env-bot"))
	a2, err := svc.getHarnessAgent(ctx, "default", "env-bot")
	if err != nil || a2 == nil || a2.Env["CUSTOM_API_TOKEN"] != "tok-123" {
		t.Fatalf("second fetch after local TTL expiry lost Env: %+v err=%v", a2, err)
	}
}
