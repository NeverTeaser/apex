package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type pairClusterBus struct {
	id   string
	mu   sync.Mutex
	peer *pairClusterBus
	cb   func(ClusterEnvelope)
}

func newPairClusterBuses() (*pairClusterBus, *pairClusterBus) {
	a := &pairClusterBus{id: "node-a"}
	b := &pairClusterBus{id: "node-b"}
	a.peer, b.peer = b, a
	return a, b
}

func (b *pairClusterBus) InstanceID() string { return b.id }

func (b *pairClusterBus) Start(_ context.Context, onMessage func(ClusterEnvelope)) error {
	b.mu.Lock()
	b.cb = onMessage
	b.mu.Unlock()
	return nil
}

func (b *pairClusterBus) Publish(_ context.Context, env ClusterEnvelope) error {
	b.peer.mu.Lock()
	cb := b.peer.cb
	b.peer.mu.Unlock()
	if cb != nil {
		go cb(env)
	}
	return nil
}

func TestP1_1_EndUserIsolationAndUploadsAPIKeyScope(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	meta.Tenants["default"] = domain.Tenant{ID: "default", Slug: "default"}
	_ = meta.CreateUser(ctx, domain.User{ID: "u-alice", Username: "alice", Role: "user"})
	_ = meta.UpsertTenantMember(ctx, "default", "u-alice", "developer")
	_ = meta.CreateUser(ctx, domain.User{ID: "u-admin", Username: "admin", Role: "admin"})
	store := testutil.NewMemObj()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, store, NewSessionHub(), nil, "").WithMetadataStore(meta)

	// Seed spaces and executions for empty end-user and end-user "eu-1".
	_, _ = meta.EnsureStorageSpace(ctx, domain.StorageSpace{
		StorageID: DeriveStorageID("default", "u-alice", "", "proj"),
		Atespace:  "default", CallerID: "u-alice", EndUserID: "", StorageKey: "proj",
	})
	_, _ = meta.EnsureStorageSpace(ctx, domain.StorageSpace{
		StorageID: DeriveStorageID("default", "u-alice", "eu-1", "proj"),
		Atespace:  "default", CallerID: "u-alice", EndUserID: "eu-1", StorageKey: "proj",
	})
	_, _ = meta.CreateSandboxExecution(ctx, domain.SandboxExecution{
		ExecID: "exec-empty-eu", Atespace: "default", CallerID: "u-alice", EndUserID: "", Status: domain.SandboxExecSucceeded,
	})
	_, _ = meta.CreateSandboxExecution(ctx, domain.SandboxExecution{
		ExecID: "exec-eu-1", Atespace: "default", CallerID: "u-alice", EndUserID: "eu-1", Status: domain.SandboxExecSucceeded,
	})

	// Non-admin caller with empty end_user_id must NOT see eu-1 rows.
	aliceNoEU := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-alice", Username: "alice", Role: "user"}, AuthType: "api_key", KeyID: "k-1", Scopes: []string{"sandbox:exec"},
	})
	spaces, err := svc.ListStorageSpaces(aliceNoEU, "default", 50)
	if err != nil {
		t.Fatalf("ListStorageSpaces: %v", err)
	}
	if len(spaces) != 1 || spaces[0].EndUserID != "" {
		t.Fatalf("expected only empty end_user_id space, got %+v", spaces)
	}
	execs, err := svc.ListSandboxExecutions(aliceNoEU, "default", 50)
	if err != nil {
		t.Fatalf("ListSandboxExecutions: %v", err)
	}
	if len(execs) != 1 || execs[0].ExecID != "exec-empty-eu" {
		t.Fatalf("expected only empty end_user_id execution, got %+v", execs)
	}

	// Platform admin sees all end-user spaces and executions via wildcard.
	adminCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"},
	})
	allSpaces, err := svc.ListStorageSpaces(adminCtx, "default", 50)
	if err != nil || len(allSpaces) != 2 {
		t.Fatalf("admin ListStorageSpaces: len=%d err=%v", len(allSpaces), err)
	}
	allExecs, err := svc.ListSandboxExecutions(adminCtx, "default", 50)
	if err != nil || len(allExecs) != 2 {
		t.Fatalf("admin ListSandboxExecutions: len=%d err=%v", len(allExecs), err)
	}

	// Sandbox-only API key must be blocked from downloading _uploads artifacts.
	uploadKey := "default/_uploads/secret.png"
	_ = store.PutObject(ctx, uploadKey, "image/png", []byte("png"))
	sandboxKeyCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-alice", Username: "alice", Role: "user"}, AuthType: "api_key", KeyID: "k-sbx", Scopes: []string{"sandbox:exec"},
	})
	if _, _, err := svc.DownloadArtifact(sandboxKeyCtx, uploadKey); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected sandbox:exec API key to be forbidden from _uploads artifact, got %v", err)
	}
}

func TestP1_2_MountPathsScopeQuotaAndPathConflicts(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	meta.Tenants["default"] = domain.Tenant{ID: "default", Slug: "default"}
	store := testutil.NewMemObj()
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, store, hub, nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"},
	})

	// 1. Write two files: src/a.txt and secret/b.txt
	w1, err := svc.WriteStorageFile(adminCtx, "default", domain.StorageWriteRequest{StorageKey: "ws", Path: "src/a.txt", Content: "alpha"})
	if err != nil {
		t.Fatalf("write src/a.txt: %v", err)
	}
	w2, err := svc.WriteStorageFile(adminCtx, "default", domain.StorageWriteRequest{StorageKey: "ws", Path: "secret/b.txt", Content: "beta-secret"})
	if err != nil {
		t.Fatalf("write secret/b.txt: %v", err)
	}
	storageID := DeriveStorageID("default", "u-admin", "", "ws")

	// 2. Signed blob GET scoped to "src" allows src/a.txt blob, rejects secret/b.txt blob.
	if _, err := svc.GetAuthorizedStorageBlob(ctx, "default", storageID, w2.Version, w1.SHA256, "src"); err != nil {
		t.Fatalf("expected in-scope blob GET to succeed, got %v", err)
	}
	if _, err := svc.GetAuthorizedStorageBlob(ctx, "default", storageID, w2.Version, w2.SHA256, "src"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected out-of-scope blob GET to fail with ErrForbidden, got %v", err)
	}

	// 3. Ancestor file/directory conflicts rejected in WriteStorageFile (both directions).
	if _, err := svc.WriteStorageFile(adminCtx, "default", domain.StorageWriteRequest{StorageKey: "ws", Path: "src", Content: "file-vs-dir"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected file colliding with dir prefix to return ErrInvalidArgument, got %v", err)
	}
	if _, err := svc.WriteStorageFile(adminCtx, "default", domain.StorageWriteRequest{StorageKey: "ws", Path: "src/a.txt/nested.txt", Content: "dir-vs-file"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected nested path under existing file to return ErrInvalidArgument, got %v", err)
	}

	// 4. Quota check runs BEFORE MinIO blob upload in WriteStorageFile.
	_, _ = meta.EnsureStorageSpace(ctx, domain.StorageSpace{
		StorageID: DeriveStorageID("default", "u-admin", "", "tight"),
		Atespace:  "default", CallerID: "u-admin", StorageKey: "tight", MaxBytes: 8, MaxFiles: 5,
	})
	oversized := "0123456789abcdef"
	sum := sha256.Sum256([]byte(oversized))
	overSHA := hex.EncodeToString(sum[:])
	if _, err := svc.WriteStorageFile(adminCtx, "default", domain.StorageWriteRequest{StorageKey: "tight", Path: "big.txt", Content: oversized}); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("expected over-quota write to fail with ErrQuotaExceeded, got %v", err)
	}
	if _, _, err := store.GetObject(ctx, storageBlobKey("default", overSHA)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected blob NOT to be uploaded to MinIO when over quota, got err=%v", err)
	}

	// 5. DeleteStorageFile on empty/non-existent space still validates expected_version and recovery_state.
	badVer := int64(3)
	if _, err := svc.DeleteStorageFile(adminCtx, "default", domain.StorageDeleteRequest{StorageKey: "brand-new", Path: "x.txt", ExpectedVersion: &badVer}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected expected_version mismatch on empty space delete to return ErrConflict, got %v", err)
	}
	quarantineID := DeriveStorageID("default", "u-admin", "", "quarantined")
	_, _ = meta.EnsureStorageSpace(ctx, domain.StorageSpace{StorageID: quarantineID, Atespace: "default", CallerID: "u-admin", StorageKey: "quarantined"})
	_ = meta.SetStorageRecoveryState(ctx, quarantineID, "commit_failed", "sbx-1", "disk full")
	if _, err := svc.DeleteStorageFile(adminCtx, "default", domain.StorageDeleteRequest{StorageKey: "quarantined", Path: "missing.txt"}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("expected delete on quarantined space to return ErrUnavailable, got %v", err)
	}

	// 6. Commit outside mount_paths is rejected by commitSandboxExecStorage.
	locked, ok, err := meta.AcquireStorageWriteLock(ctx, storageID, "exec-m", 5*time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireStorageWriteLock: ok=%v err=%v", ok, err)
	}
	sb, _ := hub.RegisterBridge("default", "sbx-commit", builtin.ToolExecRunnerName)
	go func() {
		dm := <-sb.Downlink
		fakeOut, _ := json.Marshal(builtin.StorageCommitResult{
			Changed: true, TotalBytes: 5, FileCount: 1,
			Entries: []builtin.StorageSyncEntry{{Path: "secret/escape.txt", Size: 5, Mode: 0o644, SHA256: w1.SHA256}},
		})
		zero := 0
		svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{
			Atespace: "default", Task: "sbx-commit", ReqID: dm.ReqID, ExecID: dm.ExecID,
			Type: protocol.EventToolExecDone, Content: string(fakeOut), ExitCode: &zero,
		})
	}()
	rec := domain.SandboxExecution{ExecID: "exec-m", Atespace: "default", StorageID: storageID, BaseVersion: w2.Version}
	var lost atomic.Bool
	_, _, _ = svc.commitSandboxExecStorage(ctx, nil, meta, &rec, &locked, "sbx-commit", "exec-m", locked.LeaseGen, nil, map[string]string{}, []string{"src"}, &lost)
	if rec.CommitStatus != domain.CommitStatusFailed || !strings.Contains(rec.CommitError, "挂载范围") {
		t.Fatalf("expected out-of-scope commit rejection, got status=%q err=%q", rec.CommitStatus, rec.CommitError)
	}
}

func TestP1_7_TemplateValidationAndOperatorRBAC(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	meta.Tenants["default"] = domain.Tenant{ID: "default", Slug: "default"}
	_ = meta.CreateUser(ctx, domain.User{ID: "u-dev", Username: "dev", Role: "user"})
	_ = meta.UpsertTenantMember(ctx, "default", "u-dev", "developer")
	_ = meta.CreateUser(ctx, domain.User{ID: "u-admin", Username: "admin", Role: "admin"})
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "gw-1"}, testutil.NewMemAX(), nil, testutil.NewMemObj(), NewSessionHub(), nil, "").WithMetadataStore(meta)

	adminCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"},
	})
	euAdminCtx := domain.WithEndUserID(domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthType: "api_key", KeyID: "k-1", Scopes: []string{"*"},
	}), "eu-1")
	if _, err := svc.UpsertSandboxTemplate(euAdminCtx, "default", domain.UpsertSandboxTemplateRequest{Name: "py", Image: "python:3.12"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected end-user scoped template upsert to be forbidden, got %v", err)
	}
	if err := svc.DeleteSandboxTemplate(euAdminCtx, "default", "py"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected end-user scoped template delete to be forbidden, got %v", err)
	}
	if _, err := svc.UpsertSandboxTemplate(adminCtx, "default", domain.UpsertSandboxTemplateRequest{Name: "default", Image: "python:3.12"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected reserved template name 'default' to fail with ErrInvalidArgument, got %v", err)
	}
	if _, err := svc.UpsertSandboxTemplate(adminCtx, "default", domain.UpsertSandboxTemplateRequest{Name: "bad-img", Image: "not a valid image!!!"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected invalid image ref to fail with ErrInvalidArgument, got %v", err)
	}

	// Tenant developer cannot see other users' sandboxes in ListSandboxInstances and cannot call DestroySandboxInstance.
	axFake := testutil.NewMemAX()
	svc.ax = axFake
	_, _ = axFake.CreateTask(ctx, map[string]any{
		"metadata": map[string]any{
			"atespace": "default", "name": "sbx-other-1",
			"labels": map[string]any{lazySandboxLabelKey: lazySandboxLabelVal},
		},
	})
	spOther, _ := meta.EnsureStorageSpace(ctx, domain.StorageSpace{
		StorageID: DeriveStorageID("default", "u-admin", "", "admin-only"),
		Atespace:  "default", CallerID: "u-admin", StorageKey: "admin-only",
	})
	now := time.Now().UTC()
	_ = meta.UpdateStorageWarmSandbox(ctx, spOther.StorageID, "sbx-other-1", "h1", 1, &now)

	devCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-dev", Username: "dev", Role: "user"}, AuthType: "session",
	})
	devInsts, err := svc.ListSandboxInstances(devCtx, "default")
	if err != nil {
		t.Fatalf("developer ListSandboxInstances: %v", err)
	}
	if len(devInsts) != 0 {
		t.Fatalf("expected tenant developer not to see admin's sandbox instance, got %+v", devInsts)
	}
	if err := svc.DestroySandboxInstance(devCtx, "default", "sbx-other-1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected tenant developer DestroySandboxInstance to be forbidden, got %v", err)
	}

	// Agent-restricted invoke API key is blocked from standalone endpoints.
	restrictedKeyCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthType: "api_key", KeyID: "k-narrow",
		Scopes: []string{"invoke"}, AllowedAgents: []string{"only-agent-a"},
	})
	if _, err := svc.ListStorageSpaces(restrictedKeyCtx, "default", 10); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected agent-restricted invoke API key to be forbidden from ListStorageSpaces, got %v", err)
	}
	if _, err := svc.ListSandboxExecutions(restrictedKeyCtx, "default", 10); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected agent-restricted invoke API key to be forbidden from ListSandboxExecutions, got %v", err)
	}
}

func TestP1_5_HAExecStreamPollingAndCrossReplicaCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	meta := testutil.NewMemMeta()
	meta.Tenants["default"] = domain.Tenant{ID: "default", Slug: "default"}
	busA, busB := newPairClusterBuses()
	hubA := NewSessionHub()
	hubB := NewSessionHub()
	hubA.WithClusterBus(busA, nil)
	hubB.WithClusterBus(busB, nil)
	hubA.StartClusterSync(ctx)
	hubB.StartClusterSync(ctx)
	svcA := NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, testutil.NewMemObj(), hubA, nil, "").WithMetadataStore(meta)
	svcB := NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, testutil.NewMemObj(), hubB, nil, "").WithMetadataStore(meta)

	adminCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"},
	})

	// 1. Seed a running execution in shared DB; replica A holds the live execution, replica B cancels it via HA bus.
	rec1 := domain.SandboxExecution{
		ExecID: "exec-ha-1", Atespace: "default", CallerID: "u-admin", Status: domain.SandboxExecRunning,
	}
	_, _ = meta.CreateSandboxExecution(ctx, rec1)
	var canceled atomic.Bool
	svcA.registerLiveSandboxExec("exec-ha-1", newLiveSandboxExec(rec1, func() { canceled.Store(true) }))

	if _, err := svcB.CancelSandboxExec(adminCtx, "default", "exec-ha-1"); err != nil {
		t.Fatalf("replica B CancelSandboxExec: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !canceled.Load() && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if !canceled.Load() {
		t.Fatalf("expected replica A live execution cancel func to fire via HA bus")
	}

	// 2. Replica B SubscribeSandboxExec on a non-local running execution polls DB until terminal and emits done.
	_, _ = meta.CreateSandboxExecution(ctx, domain.SandboxExecution{
		ExecID: "exec-ha-poll", Atespace: "default", CallerID: "u-admin", Status: domain.SandboxExecRunning,
	})
	go func() {
		time.Sleep(120 * time.Millisecond)
		ec := 0
		rec, _ := meta.GetSandboxExecution(ctx, "exec-ha-poll")
		rec.Status = domain.SandboxExecSucceeded
		rec.ExitCode = &ec
		rec.Output = "remote-ok"
		_ = meta.UpdateSandboxExecution(ctx, *rec)
	}()
	hist, ch, done, _, unsub, err := svcB.SubscribeSandboxExec(adminCtx, "default", "exec-ha-poll")
	if err != nil {
		t.Fatalf("SubscribeSandboxExec: %v", err)
	}
	defer unsub()
	var sawOutput, sawDone bool
	for _, ev := range hist {
		if ev.Type == "output" && ev.Content == "remote-ok" {
			sawOutput = true
		}
		if ev.Type == "done" && ev.Status == domain.SandboxExecSucceeded {
			sawDone = true
		}
	}
	for !sawDone {
		select {
		case ev := <-ch:
			if ev.Type == "output" && ev.Content == "remote-ok" {
				sawOutput = true
			}
			if ev.Type == "done" && ev.Status == domain.SandboxExecSucceeded {
				sawDone = true
			}
		case <-done:
			// Drain any buffered events left in ch after done closes.
			for len(ch) > 0 {
				ev := <-ch
				if ev.Type == "output" && ev.Content == "remote-ok" {
					sawOutput = true
				}
				if ev.Type == "done" && ev.Status == domain.SandboxExecSucceeded {
					sawDone = true
				}
			}
			goto doneLoop
		case <-ctx.Done():
			t.Fatalf("timed out waiting for polled sandbox execution stream")
		}
	}
doneLoop:
	if !sawOutput || !sawDone {
		t.Fatalf("expected polled remote output and done events, got output=%v done=%v", sawOutput, sawDone)
	}
}

func TestP1_6_WorkspacePreparingAndDestroyClearsRecoveryState(t *testing.T) {
	// 1. isWorkspacePreparing distinguishes real AX empty status.phase from MemAX missing status.
	if !isWorkspacePreparing(map[string]any{"status": map[string]any{}}, "") {
		t.Fatalf("expected empty phase with status object to be treated as preparing")
	}
	if isWorkspacePreparing(map[string]any{}, "") {
		t.Fatalf("expected missing status map (MemAX) not to be treated as preparing")
	}
	if isWorkspacePreparing(map[string]any{"status": map[string]any{"phase": "Ready"}}, "Ready") {
		t.Fatalf("expected Ready phase not to be treated as preparing")
	}

	// 2. DestroySandboxInstance clears sandbox_recovery_state on agent/session sandboxes.
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	meta.Tenants["default"] = domain.Tenant{ID: "default", Slug: "default"}
	axFake := testutil.NewMemAX()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, nil, testutil.NewMemObj(), NewSessionHub(), nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"},
	})
	_, _ = axFake.CreateTask(ctx, map[string]any{
		"metadata": map[string]any{
			"atespace": "default", "name": "sbp-agent-1",
			"labels": map[string]any{lazySandboxLabelKey: lazySandboxLabelVal},
		},
	})
	_, _ = meta.UpsertHarnessAgent(ctx, domain.HarnessAgent{Atespace: "default", Name: "agent-1"})
	now := time.Now().UTC()
	_ = meta.UpdateSessionSandbox(ctx, "default", "agent-1", "sess-1", "sbp-agent-1", &now)
	svc.setSandboxRecoveryState(ctx, "default", "agent-1", "sess-1", "save_failed", "minio down", false)
	if err := svc.DestroySandboxInstance(adminCtx, "default", "sbp-agent-1"); err != nil {
		t.Fatalf("DestroySandboxInstance: %v", err)
	}
	meta.Mu.Lock()
	sess := meta.SessionSandboxes["default/agent-1/sess-1"]
	meta.Mu.Unlock()
	if sess.SandboxTaskName != "" || sess.SandboxRecoveryState != "" {
		t.Fatalf("expected session binding and recovery state cleared on destroy, got %+v", sess)
	}
}
