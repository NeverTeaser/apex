package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestP0_2_DebugExecBlocksWarmPoolDeveloperAndActiveWriteLock(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	meta.Tenants["default"] = domain.Tenant{ID: "default", Slug: "default"}
	_ = meta.CreateUser(ctx, domain.User{ID: "u-admin", Username: "admin", Role: "admin"})
	_ = meta.CreateUser(ctx, domain.User{ID: "u-dev", Username: "dev", Role: "user"})
	_ = meta.UpsertTenantMember(ctx, "default", "u-dev", "developer")
	axFake := testutil.NewMemAX()
	hub := NewSessionHub()
	svc := NewHubService(config.Config{
		DefaultAtespace:    "default",
		DefaultGatewayName: "gw-1",
		DefaultImage:       "img:v1",
	}, axFake, nil, testutil.NewMemObj(), hub, nil, "").WithMetadataStore(meta)

	seedSandbox := func(name string) {
		_, _ = axFake.CreateTask(ctx, map[string]any{
			"metadata": map[string]any{
				"atespace": "default", "name": name,
				"labels": map[string]any{lazySandboxLabelKey: lazySandboxLabelVal},
			},
		})
		hub.RegisterBridge("default", name, builtin.ToolExecRunnerName)
	}

	// 1. Idle warm pool sbw-* cannot be debugged even by platform admin.
	seedSandbox("sbw-pool-1")
	svc.pushWarmSandbox(ctx, "default", "sbw-pool-1")
	adminCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"},
	})
	if _, err := svc.DebugSandboxInstance(adminCtx, "default", domain.SandboxDebugExecRequest{
		TaskName: "sbw-pool-1", Command: []string{"id"},
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected warm pool sandbox debugExec to be forbidden, got %v", err)
	}

	// 2. Unallocated sbw-* (not in pool, not bound) is also blocked.
	seedSandbox("sbw-unowned")
	if _, err := svc.DebugSandboxInstance(adminCtx, "default", domain.SandboxDebugExecRequest{
		TaskName: "sbw-unowned", Command: []string{"id"},
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected unowned sbw-* debugExec to be forbidden, got %v", err)
	}

	// 3. Non-admin developer cannot call debugExec on a bound sandbox.
	seedSandbox("sbx-bound-1")
	sp, _ := meta.EnsureStorageSpace(ctx, domain.StorageSpace{StorageID: "stg-1", Atespace: "default", CallerID: "u-alice", StorageKey: "k1"})
	now := time.Now().UTC()
	_ = meta.UpdateStorageWarmSandbox(ctx, sp.StorageID, "sbx-bound-1", "h1", 1, &now)
	devCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u-dev", Username: "dev", Role: "user"}, AuthType: "session",
	})
	if _, err := svc.DebugSandboxInstance(devCtx, "default", domain.SandboxDebugExecRequest{
		TaskName: "sbx-bound-1", Command: []string{"id"},
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected tenant developer debugExec to be forbidden, got %v", err)
	}

	// 4. Sandbox with active storage write lock returns ErrConflict.
	if _, ok, err := meta.AcquireStorageWriteLock(ctx, sp.StorageID, "exec-live", 5*time.Minute); err != nil || !ok {
		t.Fatalf("AcquireStorageWriteLock failed: ok=%v err=%v", ok, err)
	}
	if _, err := svc.DebugSandboxInstance(adminCtx, "default", domain.SandboxDebugExecRequest{
		TaskName: "sbx-bound-1", Command: []string{"id"},
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected active write-locked sandbox debugExec to return ErrConflict, got %v", err)
	}
}

func TestP0_3_WarmPoolHashIncludesTemplateEnvAndGateway(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	meta.EnvProfiles["ep-a"] = domain.EnvProfile{
		ID: "ep-a", TenantID: "default", Name: "Profile A", Enabled: true,
		Entries: []domain.EnvVarEntry{{Key: "API_MODE", Value: "alpha"}},
	}
	meta.EnvProfiles["ep-b"] = domain.EnvProfile{
		ID: "ep-b", TenantID: "default", Name: "Profile B", Enabled: true,
		Entries: []domain.EnvVarEntry{{Key: "API_MODE", Value: "beta"}},
	}
	svcA := NewHubService(config.Config{
		DefaultAtespace: "default", DefaultGatewayName: "gw-alpha", DefaultImage: "img:v1",
	}, testutil.NewMemAX(), nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	svcB := NewHubService(config.Config{
		DefaultAtespace: "default", DefaultGatewayName: "gw-beta", DefaultImage: "img:v1",
	}, testutil.NewMemAX(), nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)

	if svcA.warmPoolKey("default") == svcB.warmPoolKey("default") {
		t.Fatalf("warmPoolKey must differ when DefaultGatewayName changes: %q", svcA.warmPoolKey("default"))
	}

	tplA := &domain.SandboxTemplate{Name: "tpl-a", Image: "img:v1", GatewayName: "gw-alpha", EnvProfileIDs: []string{"ep-a"}}
	tplB := &domain.SandboxTemplate{Name: "tpl-b", Image: "img:v1", GatewayName: "gw-alpha", EnvProfileIDs: []string{"ep-b"}}
	specA, err := svcA.resolveSandboxSpecFromTemplate(ctx, "default", tplA, nil)
	if err != nil {
		t.Fatalf("resolve tplA: %v", err)
	}
	specB, err := svcA.resolveSandboxSpecFromTemplate(ctx, "default", tplB, nil)
	if err != nil {
		t.Fatalf("resolve tplB: %v", err)
	}
	if specA.Hash == specB.Hash {
		t.Fatalf("templates with different EnvProfileIDs must not share spec.Hash: %q", specA.Hash)
	}
	if specA.MatchesDefault {
		t.Fatalf("template with non-empty TemplateEnv must not match default warm pool")
	}
}

func TestP0_4_StorageLeaseRenewalAndFencedRelease(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	axFake := testutil.NewMemAX()
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, nil, testutil.NewMemObj(), hub, nil, "").WithMetadataStore(meta)

	sp, _ := meta.EnsureStorageSpace(ctx, domain.StorageSpace{StorageID: "stg-fenced", Atespace: "default", CallerID: "u1", StorageKey: "work"})
	lockedA, ok, _ := meta.AcquireStorageWriteLock(ctx, sp.StorageID, "exec-A", 1*time.Second)
	if !ok {
		t.Fatalf("failed to acquire initial lock")
	}
	origExp := *lockedA.WriterExpiresAt
	time.Sleep(15 * time.Millisecond)

	// Renewal extends expiration for active owner.
	if renewed, err := meta.RenewStorageWriteLock(ctx, sp.StorageID, "exec-A", lockedA.LeaseGen, 5*time.Minute); err != nil || !renewed {
		t.Fatalf("expected RenewStorageWriteLock true, got %v err=%v", renewed, err)
	}
	afterRenew, _ := meta.GetStorageSpace(ctx, sp.StorageID)
	if afterRenew.WriterExpiresAt == nil || !afterRenew.WriterExpiresAt.After(origExp.Add(time.Minute)) {
		t.Fatalf("expected WriterExpiresAt to be extended, got %v", afterRenew.WriterExpiresAt)
	}

	// Simulate lease expiry and Exec B acquiring lease_gen+1 and binding warm sandbox sbx-B.
	past := time.Now().UTC().Add(-time.Minute)
	meta.Mu.Lock()
	cur := meta.StorageSpaces[sp.StorageID]
	cur.WriterExpiresAt = &past
	meta.StorageSpaces[sp.StorageID] = cur
	meta.Mu.Unlock()

	lockedB, ok, _ := meta.AcquireStorageWriteLock(ctx, sp.StorageID, "exec-B", 10*time.Minute)
	if !ok || lockedB.LeaseGen <= lockedA.LeaseGen {
		t.Fatalf("expected Exec B to acquire higher lease gen: %+v", lockedB)
	}
	now := time.Now().UTC()
	_, _ = axFake.CreateTask(ctx, map[string]any{"metadata": map[string]any{"atespace": "default", "name": "sbx-B"}})
	appliedB, _ := meta.UpdateStorageWarmSandboxFenced(ctx, sp.StorageID, "exec-B", lockedB.LeaseGen, "sbx-B", "hB", 1, &now)
	if !appliedB {
		t.Fatalf("expected fenced warm update by Exec B to succeed")
	}

	// Stale Exec A renewal, fenced recovery, fenced warm update, CommitStorageVersion, and release must all fail/no-op without harming Exec B.
	if renewed, _ := meta.RenewStorageWriteLock(ctx, sp.StorageID, "exec-A", lockedA.LeaseGen, 5*time.Minute); renewed {
		t.Fatalf("stale Exec A renewal must return false")
	}
	if applied, _ := meta.SetStorageRecoveryStateFenced(ctx, sp.StorageID, "exec-A", lockedA.LeaseGen, "commit_failed", "sbx-B", "stale error"); applied {
		t.Fatalf("stale Exec A must not quarantine Exec B's space")
	}
	if _, err := meta.CommitStorageVersion(ctx, sp.StorageID, "exec-A", lockedA.LeaseGen, 0, "m1", "exec-A", nil, false); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale Exec A commit must fail with ErrConflict, got %v", err)
	}
	svc.releaseStandaloneSandbox(ctx, "default", "sbx-B", resolvedSandboxSpec{Hash: "hA"}, sp.StorageID, "exec-A", lockedA.LeaseGen, 0, true, false, true, true, "stale commit fail")

	got, _ := meta.GetStorageSpace(ctx, sp.StorageID)
	if got.RecoveryState != "" || got.WarmSandboxTask != "sbx-B" {
		t.Fatalf("stale Exec A corrupted Exec B space: %+v", got)
	}
	if _, err := axFake.GetTask(ctx, "default", "sbx-B"); err != nil {
		t.Fatalf("stale Exec A must not destroy reused warm sandbox sbx-B owned by Exec B: %v", err)
	}
}

func TestP0_5_OrphanReaperAndDestroyWorkBeyond200StorageSpaces(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	axFake := testutil.NewMemAX()
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, nil, testutil.NewMemObj(), hub, nil, "").WithMetadataStore(meta)

	oldTime := time.Now().UTC().Add(-20 * time.Minute)
	addAX := func(name string) {
		_, _ = axFake.CreateTask(ctx, map[string]any{
			"metadata": map[string]any{
				"atespace":  "default",
				"name":      name,
				"createdAt": oldTime.Format(time.RFC3339),
				"labels":    map[string]any{lazySandboxLabelKey: lazySandboxLabelVal},
			},
		})
	}
	addAX("sbw-recovery-250")
	addAX("sbw-warm-249")
	addAX("sbw-exec-250")
	addAX("sbw-orphan-dead")

	// Seed oldest protected spaces first, then 220 newer spaces so protected ones fall past the 200-row ListStorageSpaces clamp.
	meta.StorageSpaces = map[string]domain.StorageSpace{}
	meta.StorageSpaces["stg-rec-old"] = domain.StorageSpace{
		StorageID: "stg-rec-old", Atespace: "default", StorageKey: "rec-old",
		RecoveryState: "commit_failed", RecoverySandboxTask: "sbw-recovery-250",
		UpdatedAt: oldTime,
	}
	meta.StorageSpaces["stg-warm-old"] = domain.StorageSpace{
		StorageID: "stg-warm-old", Atespace: "default", StorageKey: "warm-old",
		WarmSandboxTask: "sbw-warm-249", WarmLastUsedAt: &oldTime,
		UpdatedAt: oldTime.Add(time.Second),
	}
	for i := range 220 {
		id := fmt.Sprintf("stg-new-%03d", i)
		meta.StorageSpaces[id] = domain.StorageSpace{
			StorageID: id, Atespace: "default", StorageKey: id,
			UpdatedAt: time.Now().UTC().Add(time.Duration(i) * time.Millisecond),
		}
	}

	// Seed an older running execution past 220 newer completed executions.
	meta.SandboxExecutions = map[string]domain.SandboxExecution{
		"exec-old-running": {
			ExecID: "exec-old-running", Atespace: "default", Status: domain.SandboxExecRunning,
			SandboxTask: "sbw-exec-250", CreatedAt: oldTime,
		},
	}
	for i := range 220 {
		id := fmt.Sprintf("exec-new-%03d", i)
		meta.SandboxExecutions[id] = domain.SandboxExecution{
			ExecID: id, Atespace: "default", Status: domain.SandboxExecSucceeded,
			CreatedAt: time.Now().UTC().Add(time.Duration(i) * time.Millisecond),
		}
	}

	reaped := svc.reapOrphanWarmPoolSandboxes(ctx)
	if reaped != 1 {
		t.Fatalf("expected exactly 1 orphan reaped, got %d", reaped)
	}
	for _, protected := range []string{"sbw-recovery-250", "sbw-warm-249", "sbw-exec-250"} {
		if _, err := axFake.GetTask(ctx, "default", protected); err != nil {
			t.Fatalf("protected sandbox %s beyond 200 rows was falsely destroyed: %v", protected, err)
		}
	}
	if _, err := axFake.GetTask(ctx, "default", "sbw-orphan-dead"); err == nil {
		t.Fatalf("expected true orphan sbw-orphan-dead to be deleted")
	}

	// DestroySandboxInstance must also clear recovery state on space #250 beyond top 200.
	if err := svc.DestroySandboxInstance(ctx, "default", "sbw-recovery-250"); err != nil {
		t.Fatalf("DestroySandboxInstance failed: %v", err)
	}
	recSpace, _ := meta.GetStorageSpace(ctx, "stg-rec-old")
	if recSpace.RecoveryState != "" || recSpace.RecoverySandboxTask != "" {
		t.Fatalf("DestroySandboxInstance failed to clear recovery state beyond 200 rows: %+v", recSpace)
	}
}

func TestP0_6_ServerVerifiedUploadSizesAndInlineReadDefense(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	obj := testutil.NewMemObj()
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, obj, hub, nil, "").WithMetadataStore(meta)

	// Space quota is 100 bytes.
	sp, _ := meta.EnsureStorageSpace(ctx, domain.StorageSpace{
		StorageID: DeriveStorageID("default", "u1", "", "quota-test"), Atespace: "default", CallerID: "u1", StorageKey: "quota-test", MaxBytes: 100, MaxFiles: 10,
	})
	locked, ok, _ := meta.AcquireStorageWriteLock(ctx, sp.StorageID, "exec-q1", 5*time.Minute)
	if !ok {
		t.Fatalf("failed to lock storage space")
	}

	blobA := make([]byte, 60)
	for i := range blobA {
		blobA[i] = 'a'
	}
	sumA := sha256.Sum256(blobA)
	shaA := hex.EncodeToString(sumA[:])
	if err := svc.PutAuthorizedStorageBlob(ctx, "default", sp.StorageID, "exec-q1", locked.LeaseGen, shaA, blobA); err != nil {
		t.Fatalf("first 60B upload should succeed: %v", err)
	}

	// Second 60B upload in the same write lease exceeds 100B cumulative quota immediately.
	blobB := make([]byte, 60)
	for i := range blobB {
		blobB[i] = 'b'
	}
	sumB := sha256.Sum256(blobB)
	shaB := hex.EncodeToString(sumB[:])
	if err := svc.PutAuthorizedStorageBlob(ctx, "default", sp.StorageID, "exec-q1", locked.LeaseGen, shaB, blobB); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("expected cumulative per-lease upload quota error, got %v", err)
	}

	// Even if a malicious sandbox reports forged Size=1 in StorageCommitResult, server overwrites with verified 60B.
	sb, _ := hub.RegisterBridge("default", "sbx-q1", builtin.ToolExecRunnerName)
	go func() {
		dm := <-sb.Downlink
		fakeCommitOut, _ := json.Marshal(builtin.StorageCommitResult{
			Changed: true, TotalBytes: 1, FileCount: 1,
			Entries: []builtin.StorageSyncEntry{{Path: "a.bin", Size: 1, Mode: 0o644, SHA256: shaA}},
		})
		zero := 0
		svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{
			Atespace: "default", Task: "sbx-q1", ReqID: dm.ReqID, ExecID: dm.ExecID,
			Type: protocol.EventToolExecDone, Content: string(fakeCommitOut), ExitCode: &zero,
		})
	}()
	rec := domain.SandboxExecution{ExecID: "exec-q1", Atespace: "default", StorageID: sp.StorageID, BaseVersion: 0}
	var lost atomic.Bool
	ver, keepWarm, _ := svc.commitSandboxExecStorage(ctx, nil, meta, &rec, &locked, "sbx-q1", "exec-q1", locked.LeaseGen, nil, map[string]string{}, nil, &lost)
	if ver != 1 || !keepWarm || rec.CommitStatus != domain.CommitStatusCommitted {
		t.Fatalf("commit failed unexpectedly: ver=%d keepWarm=%v rec=%+v", ver, keepWarm, rec)
	}
	entry, _ := meta.GetStorageEntry(ctx, sp.StorageID, 1, "a.bin")
	if entry == nil || entry.Size != 60 {
		t.Fatalf("expected server-verified entry.Size=60 instead of forged 1, got %+v", entry)
	}

	// Defense-in-depth: ReadStorageFile must reject >MaxInlineReadBytes even if entry.Size metadata is forged small.
	oversized := make([]byte, MaxInlineReadBytes+16)
	sumOver := sha256.Sum256(oversized)
	shaOver := hex.EncodeToString(sumOver[:])
	_ = obj.PutObject(ctx, storageBlobKey("default", shaOver), "application/octet-stream", oversized)
	meta.Mu.Lock()
	meta.StorageEntries[sp.StorageID+":1"] = []domain.StorageEntry{{Path: "huge.bin", Size: 10, SHA256: shaOver}}
	meta.Mu.Unlock()
	callerCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u1", Username: "u1", Role: "admin"}, AuthType: "session", Scopes: []string{"*"},
	})
	if _, err := svc.ReadStorageFile(callerCtx, "default", domain.StorageReadRequest{StorageKey: "quota-test", Path: "huge.bin"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected ReadStorageFile to reject oversized raw blob, got %v", err)
	}
}

func TestP0_7_SessionSuspendingFenceAndStaleRefRecovery(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	axFake := testutil.NewMemAX()
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, nil, testutil.NewMemObj(), hub, nil, "").WithMetadataStore(meta)

	// 1. ClaimIdleSessionSandbox moves lease to 'suspending' while keeping sandbox_task_name bound.
	old := time.Now().UTC().Add(-20 * time.Minute)
	_ = meta.UpdateSessionSandbox(ctx, "default", "agent-1", "s1", "sbe-old", &old)
	claimed, err := meta.ClaimIdleSessionSandbox(ctx, "default", "agent-1", "s1", "sbe-old", time.Now().UTC().Add(-5*time.Minute))
	if err != nil || !claimed {
		t.Fatalf("expected ClaimIdleSessionSandbox to succeed: claimed=%v err=%v", claimed, err)
	}
	if cur, _ := meta.GetSessionSandbox(ctx, "default", "agent-1", "s1"); cur != "sbe-old" {
		t.Fatalf("expected sandbox_task_name to stay bound during suspending, got %q", cur)
	}
	if renewed, _ := meta.RenewSessionSandbox(ctx, "default", "agent-1", "s1", "sbe-old", time.Now().UTC()); renewed {
		t.Fatalf("RenewSessionSandbox must reject session in suspending state")
	}
	if gen, _ := meta.AcquireSandboxLeaseRef(ctx, "default", "agent-1", "s1", "sbe-old", false); gen != 0 {
		t.Fatalf("AcquireSandboxLeaseRef must reject session in suspending state, got gen=%d", gen)
	}
	hub.RegisterBridge("default", "sbe-old", builtin.ToolExecRunnerName)
	if _, err := svc.acquireEphemeralSessionSandbox(ctx, "default", domain.HarnessAgent{Atespace: "default", Name: "agent-1"}, "s1", "", "", false, false, time.Now().UTC(), nil); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("expected acquireEphemeralSessionSandbox to block during suspending, got %v", err)
	}

	// Restore on failure re-enables renewals; finalize clears binding cleanly.
	_ = meta.RestoreSuspendingSessionSandbox(ctx, "default", "agent-1", "s1", "sbe-old")
	if renewed, _ := meta.RenewSessionSandbox(ctx, "default", "agent-1", "s1", "sbe-old", time.Now().UTC()); !renewed {
		t.Fatalf("expected RenewSessionSandbox to succeed after RestoreSuspendingSessionSandbox")
	}
	meta.Mu.Lock()
	l := meta.SessionSandboxes["default/agent-1/s1"]
	l.SandboxLastUsedAt = old
	meta.SessionSandboxes["default/agent-1/s1"] = l
	meta.Mu.Unlock()
	_, _ = meta.ClaimIdleSessionSandbox(ctx, "default", "agent-1", "s1", "sbe-old", time.Now().UTC().Add(-5*time.Minute))
	_ = meta.FinalizeIdleSessionSandbox(ctx, "default", "agent-1", "s1", "sbe-old", true)
	if cur, _ := meta.GetSessionSandbox(ctx, "default", "agent-1", "s1"); cur != "" {
		t.Fatalf("expected binding cleared after FinalizeIdleSessionSandbox, got %q", cur)
	}

	// 2. Shared agent AcquireSandboxLeaseRef rejects suspending state, and stale >30m refs recover automatically.
	staleTime := time.Now().UTC().Add(-40 * time.Minute)
	meta.HarnessAgents["default/agent-shared"] = domain.HarnessAgent{
		Atespace: "default", Name: "agent-shared", SandboxTaskName: "sb-shared", SandboxState: "suspending",
		SandboxLastUsedAt: &staleTime, UpdatedAt: time.Now().UTC(),
	}
	if gen, _ := meta.AcquireSandboxLeaseRef(ctx, "default", "agent-shared", "default", "sb-shared", true); gen != 0 {
		t.Fatalf("AcquireSandboxLeaseRef must reject shared agent in suspending state, got gen=%d", gen)
	}
	meta.HarnessAgents["default/agent-shared"] = domain.HarnessAgent{
		Atespace: "default", Name: "agent-shared", SandboxTaskName: "sb-shared", SandboxState: "running",
		SandboxActiveRefs: 2, SandboxRefUpdatedAt: &staleTime, SandboxLastUsedAt: &staleTime, UpdatedAt: staleTime,
	}
	idleAgents, _ := meta.ListIdleHarnessSandboxes(ctx, time.Now().UTC().Add(-5*time.Minute), 10)
	if len(idleAgents) != 1 || idleAgents[0].Name != "agent-shared" {
		t.Fatalf("expected stale >30m sandbox_active_refs to be listed as idle, got %+v", idleAgents)
	}
	if ok, _ := meta.ClaimIdleHarnessSandbox(ctx, "default", "agent-shared", "sb-shared", time.Now().UTC().Add(-5*time.Minute)); !ok {
		t.Fatalf("expected ClaimIdleHarnessSandbox to reclaim stale leaked refs")
	}
}

func TestP0_1_ProvisionInjectsScopedSandboxBridgeToken(t *testing.T) {
	ctx := context.Background()
	axFake := testutil.NewMemAX()
	hub := NewSessionHub()
	const globalTok = "global-master-bridge-secret"
	svc := NewHubService(config.Config{
		DefaultAtespace:    "tenant-a",
		DefaultGatewayName: "gw-a",
		DefaultImage:       "img:v1",
		BridgeToken:        globalTok,
	}, axFake, nil, nil, hub, nil, "")

	hub.RegisterBridge("tenant-a", "sbx-scoped-1", builtin.ToolExecRunnerName)
	if err := svc.provisionToolExecTaskWithTemplate(ctx, "tenant-a", "sbx-scoped-1", "gw-a", "ws-a", "1000m", "1Gi", "img:v1", "base"); err != nil {
		t.Fatalf("provision failed: %v", err)
	}
	raw, err := axFake.GetTask(ctx, "tenant-a", "sbx-scoped-1")
	if err != nil {
		t.Fatalf("GetTask failed: %v", err)
	}
	b, _ := json.Marshal(raw)
	if string(b) == "" || len(b) == 0 {
		t.Fatalf("empty task spec")
	}
	if jsonContains(b, globalTok) {
		t.Fatalf("provisioned sandbox task must never receive raw global BridgeToken")
	}
	wantTok := svc.ScopedSandboxBridgeToken("tenant-a", "sbx-scoped-1")
	if !jsonContains(b, wantTok) {
		t.Fatalf("expected scoped bridge token %q in task env", wantTok)
	}
}

func jsonContains(raw []byte, needle string) bool {
	return len(needle) > 0 && len(raw) > 0 && func() bool {
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		env, _ := mapObj(m, "spec")["env"].([]any)
		for _, item := range env {
			if e, ok := item.(map[string]any); ok && e["name"] == "AX_BRIDGE_TOKEN" && e["value"] == needle {
				return true
			}
		}
		return false
	}()
}
