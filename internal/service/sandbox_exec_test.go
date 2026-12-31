package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestStandaloneSandboxAndVersionedStorageEndToEnd(t *testing.T) {
	ctxAlice := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		User:     domain.User{ID: "u-alice", Username: "alice", Role: "admin"},
		AuthType: "api_key", KeyID: "k-alice", TenantID: "default", Scopes: []string{"*"},
	})
	ctxBob := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		User:     domain.User{ID: "u-bob", Username: "bob", Role: "admin"},
		AuthType: "api_key", KeyID: "k-bob", TenantID: "default", Scopes: []string{"*"},
	})

	hub := NewSessionHub()
	meta := testutil.NewMemMeta()
	store := testutil.NewMemObj()
	axFake := newLazyMockAX()

	var svc *HubService
	// Minimal internal bridge HTTP server for signed blob GET/PUT and sandbox input GET.
	bridgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/internal/bridge/storage-blob":
			ns, storageID, sha := q.Get("atespace"), q.Get("storage_id"), q.Get("sha")
			if r.Method == http.MethodGet {
				scope := q.Get("scope")
				ver, ok := svc.VerifyStorageBlobGetSignature(ns, storageID, q.Get("version"), scope, q.Get("exp"), q.Get("sig"))
				if !ok {
					http.Error(w, "bad sig", http.StatusForbidden)
					return
				}
				data, err := svc.GetAuthorizedStorageBlob(r.Context(), ns, storageID, ver, sha, scope)
				if err != nil {
					http.Error(w, err.Error(), http.StatusNotFound)
					return
				}
				_, _ = w.Write(data)
				return
			}
			if r.Method == http.MethodPut {
				owner := q.Get("owner")
				gen, ok := svc.VerifyStorageBlobPutSignature(ns, storageID, owner, q.Get("lease_gen"), q.Get("exp"), q.Get("sig"))
				if !ok {
					http.Error(w, "bad sig", http.StatusForbidden)
					return
				}
				data, _ := io.ReadAll(r.Body)
				if err := svc.PutAuthorizedStorageBlob(r.Context(), ns, storageID, owner, gen, sha, data); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
		case "/internal/bridge/sandbox-input":
			key := q.Get("key")
			if !svc.VerifySandboxInputSignature(key, q.Get("exp"), q.Get("sig")) {
				http.Error(w, "bad sig", http.StatusForbidden)
				return
			}
			data, err := svc.GetSandboxInputData(r.Context(), key)
			if err != nil {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer bridgeSrv.Close()

	u, _ := url.Parse(bridgeSrv.URL)
	host, portStr, _ := net.SplitHostPort(u.Host)
	port, _ := strconv.Atoi(portStr)
	svc = NewHubService(config.Config{
		DefaultAtespace:    "default",
		DefaultGatewayName: "platform-ai-gw",
		PlatformHost:       host,
		PlatformPort:       port,
	}, axFake, nil, store, hub, nil, "").WithMetadataStore(meta)

	stopBridges := make(chan struct{})
	defer close(stopBridges)
	var (
		mu       sync.Mutex
		wsByTask = map[string]string{}
		provs    atomic.Int32
	)
	axFake.onResume = func(ns, name string) {
		provs.Add(1)
		wsDir := t.TempDir()
		mu.Lock()
		wsByTask[name] = wsDir
		mu.Unlock()
		te := builtin.NewToolExecutor(bridgecfg.Config{
			WorkspaceDir: wsDir,
			PlatformURL:  bridgeSrv.URL,
			Atespace:     ns,
			TaskName:     name,
			Runner:       builtin.ToolExecRunnerName,
		}, nil)
		sb, _ := hub.RegisterBridge(ns, name, builtin.ToolExecRunnerName)
		go func() {
			defer te.Close()
			for {
				select {
				case <-stopBridges:
					return
				case <-sb.Done:
					return
				case dm := <-sb.Downlink:
					if dm.Type != protocol.DownlinkExecTool {
						continue
					}
					out, code, arts := te.ExecuteSingleToolStream(context.Background(), dm, func(ev protocol.BridgeEvent) {
						ev.Atespace, ev.Task = ns, name
						svc.RecordBridgeEvent(context.Background(), ev)
					})
					c := code
					svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
						Atespace: ns, Task: name, ReqID: dm.ReqID, ExecID: dm.ExecID,
						Type: protocol.EventToolExecDone, Tool: dm.ToolName, Content: out, ExitCode: &c, Artifacts: arts,
					})
				}
			}
		}()
	}

	// 1. Offline file write/list/read MUST NOT start any sandbox.
	w1, err := svc.WriteStorageFile(ctxAlice, "default", domain.StorageWriteRequest{
		StorageKey: "user_10086", Path: "script.sh", Content: "echo hello_v1\n",
	})
	if err != nil || w1.Version != 1 {
		t.Fatalf("WriteStorageFile failed: res=%+v err=%v", w1, err)
	}
	if provs.Load() != 0 {
		t.Fatalf("offline files.write unexpectedly booted %d sandboxes", provs.Load())
	}
	list1, err := svc.ListStorageFiles(ctxAlice, "default", domain.StorageListRequest{StorageKey: "user_10086"})
	if err != nil || list1.Version != 1 || len(list1.Entries) != 1 || list1.Entries[0].Path != "script.sh" {
		t.Fatalf("ListStorageFiles unexpected: %+v err=%v", list1, err)
	}
	read1, err := svc.ReadStorageFile(ctxAlice, "default", domain.StorageReadRequest{StorageKey: "user_10086", Path: "script.sh"})
	if err != nil || read1.Content != "echo hello_v1\n" {
		t.Fatalf("ReadStorageFile unexpected: %+v err=%v", read1, err)
	}
	if provs.Load() != 0 {
		t.Fatalf("offline files.list/read unexpectedly booted sandboxes")
	}

	// 2. Same storage_key under a different caller MUST be isolated.
	bobList, err := svc.ListStorageFiles(ctxBob, "default", domain.StorageListRequest{StorageKey: "user_10086"})
	if err != nil || bobList.Version != 0 || len(bobList.Entries) != 0 {
		t.Fatalf("expected isolated empty storage for bob, got %+v err=%v", bobList, err)
	}

	// 3. First read_write sandbox.exec syncs v1, runs command, commits incremental v2.
	exec1, err := svc.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command:        []string{"sh", "-c", "sh script.sh && printf 'generated_v2' > result.txt"},
		StorageKey:     "user_10086",
		StorageMode:    domain.StorageModeReadWrite,
		WaitSeconds:    15,
		IdempotencyKey: "idemp-1",
	})
	if err != nil {
		t.Fatalf("ExecSandbox #1 failed: %v", err)
	}
	if exec1.Status != domain.SandboxExecSucceeded || exec1.ExitCode == nil || *exec1.ExitCode != 0 {
		t.Fatalf("ExecSandbox #1 bad status: %+v", exec1)
	}
	if !strings.Contains(exec1.Output, "hello_v1") {
		t.Fatalf("ExecSandbox #1 output missing hello_v1: %q", exec1.Output)
	}
	if exec1.CommitStatus != domain.CommitStatusCommitted || exec1.BaseVersion != 1 || exec1.CommittedVersion != 2 {
		t.Fatalf("ExecSandbox #1 commit unexpected: %+v", exec1)
	}

	// 4. Idempotency key returns the exact same exec_id without re-executing.
	exec1Dup, err := svc.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command:        []string{"sh", "-c", "echo should_not_run"},
		StorageKey:     "user_10086",
		WaitSeconds:    5,
		IdempotencyKey: "idemp-1",
	})
	if err != nil || exec1Dup.ExecID != exec1.ExecID {
		t.Fatalf("idempotency failed: got %+v want exec_id=%s err=%v", exec1Dup, exec1.ExecID, err)
	}

	// 5. Destroy warm sandbox, verify offline read of v2 works and fresh cold read_only exec sees v2 without committing.
	storageID := DeriveStorageID("default", "u-alice", "", "user_10086")
	old := time.Now().UTC().Add(-10 * time.Minute)
	spBeforeReap, _ := meta.GetStorageSpace(ctxAlice, storageID)
	_ = meta.UpdateStorageWarmSandbox(ctxAlice, storageID, spBeforeReap.WarmSandboxTask, spBeforeReap.WarmTemplateHash, spBeforeReap.WarmVersion, &old)
	if reaped := svc.reapIdleWarmStorageSandboxes(ctxAlice); reaped != 1 {
		t.Fatalf("expected 1 warm storage sandbox reaped, got %d", reaped)
	}
	readV2, err := svc.ReadStorageFile(ctxAlice, "default", domain.StorageReadRequest{StorageKey: "user_10086", Path: "result.txt"})
	if err != nil || readV2.Version != 2 || readV2.Content != "generated_v2" {
		t.Fatalf("offline read after sandbox destruction failed: %+v err=%v", readV2, err)
	}

	execRO, err := svc.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command:     []string{"sh", "-c", "cat result.txt && echo scratch > scratch.txt"},
		StorageKey:  "user_10086",
		StorageMode: domain.StorageModeReadOnly,
		WaitSeconds: 15,
	})
	if err != nil || execRO.Status != domain.SandboxExecSucceeded || !strings.Contains(execRO.Output, "generated_v2") {
		t.Fatalf("read_only exec failed: %+v err=%v", execRO, err)
	}
	if execRO.CommitStatus != "" {
		t.Fatalf("read_only exec should not commit, got commit_status=%q", execRO.CommitStatus)
	}
	if _, err := svc.ReadStorageFile(ctxAlice, "default", domain.StorageReadRequest{StorageKey: "user_10086", Path: "scratch.txt"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("read_only scratch file leaked into storage: err=%v", err)
	}

	// 6. Unchanged read_write execution produces commit_status=unchanged without incrementing version.
	execNoop, err := svc.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command:     []string{"sh", "-c", "cat result.txt"},
		StorageKey:  "user_10086",
		StorageMode: domain.StorageModeReadWrite,
		WaitSeconds: 15,
	})
	if err != nil || execNoop.CommitStatus != domain.CommitStatusUnchanged || execNoop.CommittedVersion != 2 {
		t.Fatalf("expected unchanged commit at v2, got %+v err=%v", execNoop, err)
	}

	// 7. Non-zero exit obeys commit_policy: on_success skips commit, always commits.
	execFailSkip, err := svc.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command:      []string{"sh", "-c", "echo fail_skip > fail1.txt; exit 2"},
		StorageKey:   "user_10086",
		CommitPolicy: domain.CommitPolicyOnSuccess,
		WaitSeconds:  15,
	})
	if err != nil || execFailSkip.CommitStatus != domain.CommitStatusSkipped {
		t.Fatalf("expected on_success non-zero exit to skip commit, got %+v err=%v", execFailSkip, err)
	}
	execFailCommit, err := svc.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command:      []string{"sh", "-c", "echo fail_keep > fail2.txt; exit 3"},
		StorageKey:   "user_10086",
		CommitPolicy: domain.CommitPolicyAlways,
		WaitSeconds:  15,
	})
	if err != nil || execFailCommit.CommitStatus != domain.CommitStatusCommitted || execFailCommit.CommittedVersion != 3 {
		t.Fatalf("expected always policy non-zero exit to commit v3, got %+v err=%v", execFailCommit, err)
	}

	// 8. Active write lock rejects concurrent writer with ErrConflict while read_only still succeeds.
	lockedSp, ok, err := meta.AcquireStorageWriteLock(ctxAlice, storageID, "other-writer", time.Minute)
	if err != nil || !ok {
		t.Fatalf("setup write lock failed: ok=%v err=%v", ok, err)
	}
	if _, err := svc.WriteStorageFile(ctxAlice, "default", domain.StorageWriteRequest{
		StorageKey: "user_10086", Path: "conflict.txt", Content: "x",
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict on concurrent files.write, got %v", err)
	}
	if _, err := svc.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command: []string{"echo", "hi"}, StorageKey: "user_10086", StorageMode: domain.StorageModeReadWrite,
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict on concurrent read_write exec, got %v", err)
	}
	if r, err := svc.ReadStorageFile(ctxAlice, "default", domain.StorageReadRequest{StorageKey: "user_10086", Path: "fail2.txt"}); err != nil || strings.TrimSpace(r.Content) != "fail_keep" {
		t.Fatalf("expected concurrent offline read during write lock to succeed, got %+v err=%v", r, err)
	}
	_ = meta.ReleaseStorageWriteLock(ctxAlice, storageID, "other-writer", lockedSp.LeaseGen)

	// 9. Uploaded temporary input file + inline input file execute cleanly without storage_key.
	up, err := svc.UploadSandboxInputFile(ctxAlice, "default", "data.txt", "text/plain", []byte("42"))
	if err != nil || !strings.HasPrefix(up.FileRef, "inp-") {
		t.Fatalf("UploadSandboxInputFile failed: %+v err=%v", up, err)
	}
	execTemp, err := svc.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command: []string{"sh", "-c", "cat data.txt && cat inline.txt"},
		Inputs: []domain.SandboxExecInput{
			{Path: "data.txt", FileRef: up.FileRef},
			{Path: "inline.txt", Content: "_ok"},
		},
		WaitSeconds: 15,
	})
	if err != nil || execTemp.Status != domain.SandboxExecSucceeded || !strings.Contains(execTemp.Output, "42_ok") {
		t.Fatalf("temp input exec failed: %+v err=%v", execTemp, err)
	}

	// 10. Publish committed file as downloadable artifact.
	art, err := svc.PublishStorageFile(ctxAlice, "default", domain.StoragePublishRequest{
		StorageKey: "user_10086", Path: "result.txt",
	})
	if err != nil || art.Key == "" {
		t.Fatalf("PublishStorageFile failed: %+v err=%v", art, err)
	}
	dlBytes, _, err := svc.DownloadArtifact(ctxAlice, art.Key)
	if err != nil || string(dlBytes) != "generated_v2" {
		t.Fatalf("DownloadArtifact published file failed: data=%q err=%v", string(dlBytes), err)
	}

	// 11. Quota limit exceeded MUST fail commit explicitly (never silently drop files) and preserve sandbox.
	meta.Mu.Lock()
	spQuota := meta.StorageSpaces[storageID]
	spQuota.MaxFiles = 4
	meta.StorageSpaces[storageID] = spQuota
	meta.Mu.Unlock()
	execQuotaFail, err := svc.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command:     []string{"sh", "-c", "echo a > f1.txt; echo b > f2.txt; echo c > f3.txt; echo d > f4.txt"},
		StorageKey:  "user_10086",
		WaitSeconds: 15,
	})
	if err != nil {
		t.Fatalf("ExecSandbox quota test call err: %v", err)
	}
	if execQuotaFail.CommitStatus != domain.CommitStatusFailed || !strings.Contains(execQuotaFail.CommitError, "file count exceeds limit") {
		t.Fatalf("expected explicit quota commit failure, got %+v", execQuotaFail)
	}
	// Verify sandbox was preserved & space was quarantined on commit failure.
	axFake.mu.Lock()
	_, preserved := axFake.tasks["default/"+execQuotaFail.SandboxTask]
	axFake.mu.Unlock()
	if !preserved {
		t.Fatalf("expected sandbox %q preserved on commit failure", execQuotaFail.SandboxTask)
	}
	if spQ, _ := meta.GetStorageSpace(ctxAlice, storageID); spQ == nil || spQ.RecoveryState != "commit_failed" || spQ.RecoverySandboxTask != execQuotaFail.SandboxTask {
		t.Fatalf("expected space quarantined with commit_failed, got %+v", spQ)
	}
	// Clear quarantine and quota before continuing.
	_ = meta.SetStorageRecoveryState(ctxAlice, storageID, "", "", "")

	// 12. SandboxTemplate CRUD & resolution including env profiles.
	tpl, err := svc.UpsertSandboxTemplate(ctxAlice, "default", domain.UpsertSandboxTemplateRequest{
		Name: "py-analytics", Image: "python:3.12-slim", CPU: "1000m", Memory: "1Gi", DefaultTimeoutSec: 30, MaxTimeoutSec: 120,
	})
	if err != nil || tpl.Name != "py-analytics" {
		t.Fatalf("UpsertSandboxTemplate failed: %+v err=%v", tpl, err)
	}
	listTpls, err := svc.ListSandboxTemplates(ctxAlice, "default")
	if err != nil || len(listTpls) != 1 {
		t.Fatalf("ListSandboxTemplates unexpected: %+v err=%v", listTpls, err)
	}

	// Sanity check DeleteStorageFile removes file cleanly.
	meta.Mu.Lock()
	spQuota = meta.StorageSpaces[storageID]
	spQuota.MaxFiles = 0
	meta.StorageSpaces[storageID] = spQuota
	meta.Mu.Unlock()
	delRes, err := svc.DeleteStorageFile(ctxAlice, "default", domain.StorageDeleteRequest{StorageKey: "user_10086", Path: "fail2.txt"})
	if err != nil || !delRes.Deleted || delRes.Version != 4 {
		t.Fatalf("DeleteStorageFile failed: %+v err=%v", delRes, err)
	}
	// 13. Sync failure MUST fail closed before executing user command.
	entryV4, _ := meta.GetStorageEntry(ctxAlice, storageID, 4, "result.txt")
	if entryV4 == nil {
		t.Fatalf("expected result.txt entry at v4")
	}
	_ = store.DeleteObject(ctxAlice, entryV4.BlobKey)
	// Force fresh cold sandbox so sync must fetch missing blob.
	_ = meta.UpdateStorageWarmSandbox(ctxAlice, storageID, "", "", 0, nil)
	execSyncFail, err := svc.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command:     []string{"sh", "-c", "echo SHOULD_NEVER_RUN"},
		StorageKey:  "user_10086",
		StorageMode: domain.StorageModeReadOnly,
		WaitSeconds: 15,
	})
	if err != nil {
		t.Fatalf("ExecSandbox sync-fail call err: %v", err)
	}
	if execSyncFail.Status != domain.SandboxExecFailed || strings.Contains(execSyncFail.Output, "SHOULD_NEVER_RUN") || !strings.Contains(execSyncFail.Error, "同步失败") {
		t.Fatalf("expected fail-closed sync error before command execution, got %+v", execSyncFail)
	}

	// 14. Live streaming subscription receives streamed chunks and terminal done event.
	execAsync, err := svc.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command:     []string{"sh", "-c", "echo stream_line_1; sleep 0.1; echo stream_line_2"},
		WaitSeconds: 0,
	})
	if err != nil || execAsync.ExecID == "" {
		t.Fatalf("async ExecSandbox failed: %+v err=%v", execAsync, err)
	}
	hist, ch, done, _, unsub, err := svc.SubscribeSandboxExec(ctxAlice, "default", execAsync.ExecID)
	if err != nil {
		t.Fatalf("SubscribeSandboxExec failed: %v", err)
	}
	defer unsub()
	var sawDone bool
	var streamed strings.Builder
	for _, ev := range hist {
		if ev.Type == "output" {
			streamed.WriteString(ev.Content)
		}
		if ev.Type == "done" {
			sawDone = true
		}
	}
	if !sawDone && ch != nil {
		deadline := time.After(10 * time.Second)
		for !sawDone {
			select {
			case ev := <-ch:
				if ev.Type == "output" {
					streamed.WriteString(ev.Content)
				}
				if ev.Type == "done" {
					sawDone = true
				}
			case <-done:
				sawDone = true
			case <-deadline:
				t.Fatalf("timed out waiting for sandbox stream completion")
			}
		}
	}
	finalAsync, err := svc.GetSandboxExecution(ctxAlice, "default", execAsync.ExecID)
	if err != nil || finalAsync.Status != domain.SandboxExecSucceeded || !strings.Contains(finalAsync.Output, "stream_line_2") {
		t.Fatalf("final async execution unexpected: %+v err=%v (streamed=%q)", finalAsync, err, streamed.String())
	}

	// 15. Sandbox instances observability, detail, internal debug exec, and destroy.
	ctxAdmin := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		User:     domain.User{ID: "u-admin", Username: "admin", Role: "admin"},
		AuthType: "session",
		Scopes:   []string{"*"},
	})
	instances, err := svc.ListSandboxInstances(ctxAdmin, "default")
	if err != nil || len(instances) == 0 {
		t.Fatalf("ListSandboxInstances expected warm sandbox, got %+v err=%v", instances, err)
	}
	var warmInst *domain.SandboxInstance
	for i := range instances {
		if instances[i].StorageKey == "user_10086" && instances[i].Online {
			warmInst = &instances[i]
			break
		}
	}
	if warmInst == nil {
		t.Fatalf("expected online warm sandbox for user_10086, got %+v", instances)
	}
	detail, err := svc.GetSandboxInstance(ctxAdmin, "default", warmInst.TaskName)
	if err != nil || detail.Instance.TaskName != warmInst.TaskName || detail.StorageSpace == nil || len(detail.Executions) == 0 {
		t.Fatalf("GetSandboxInstance unexpected detail: %+v err=%v", detail, err)
	}
	ctxEndUser := domain.WithEndUserID(ctxAlice, "eu-99")
	if _, err := svc.DebugSandboxInstance(ctxEndUser, "default", domain.SandboxDebugExecRequest{
		TaskName: warmInst.TaskName, Command: []string{"echo", "nope"},
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected end-user DebugSandboxInstance to be forbidden, got %v", err)
	}
	dbg, err := svc.DebugSandboxInstance(ctxAdmin, "default", domain.SandboxDebugExecRequest{
		TaskName: warmInst.TaskName, Command: []string{"sh", "-c", "cat result.txt"},
	})
	if err != nil || dbg.ExitCode != 0 || !strings.Contains(dbg.Output, "generated_v2") {
		t.Fatalf("DebugSandboxInstance failed: %+v err=%v", dbg, err)
	}
	if err := svc.DestroySandboxInstance(ctxAdmin, "default", warmInst.TaskName); err != nil {
		t.Fatalf("DestroySandboxInstance failed: %v", err)
	}
	if _, err := svc.GetSandboxInstance(ctxAdmin, "default", warmInst.TaskName); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected destroyed instance to return ErrNotFound, got %v", err)
	}
	_ = json.Valid([]byte(`{}`))
}

// TestStandaloneSandboxCrossReplicaBlobUploadCommit verifies that when PUT /internal/bridge/storage-blob
// lands on a different control-plane replica (svcB) than the one running sandbox.exec (svcA),
// commit validation still succeeds via persisted upload receipts and cleans them up afterward.
func TestStandaloneSandboxCrossReplicaBlobUploadCommit(t *testing.T) {
	ctxAlice := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		User:     domain.User{ID: "u-alice", Username: "alice", Role: "admin"},
		AuthType: "api_key", KeyID: "k-alice", TenantID: "default", Scopes: []string{"*"},
	})
	meta := testutil.NewMemMeta()
	store := testutil.NewMemObj()
	hubA := NewSessionHub()
	hubB := NewSessionHub()
	axFake := newLazyMockAX()
	const sharedBridgeToken = "ha-shared-bridge-token"

	var svcA, svcB *HubService
	var putHitsOnB atomic.Int32
	bridgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/internal/bridge/storage-blob" {
			http.NotFound(w, r)
			return
		}
		ns, storageID, sha := q.Get("atespace"), q.Get("storage_id"), q.Get("sha")
		if r.Method == http.MethodGet {
			scope := q.Get("scope")
			ver, ok := svcB.VerifyStorageBlobGetSignature(ns, storageID, q.Get("version"), scope, q.Get("exp"), q.Get("sig"))
			if !ok {
				http.Error(w, "bad sig", http.StatusForbidden)
				return
			}
			data, err := svcB.GetAuthorizedStorageBlob(r.Context(), ns, storageID, ver, sha, scope)
			if err != nil {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
			_, _ = w.Write(data)
			return
		}
		if r.Method == http.MethodPut {
			putHitsOnB.Add(1)
			owner := q.Get("owner")
			gen, ok := svcB.VerifyStorageBlobPutSignature(ns, storageID, owner, q.Get("lease_gen"), q.Get("exp"), q.Get("sig"))
			if !ok {
				http.Error(w, "bad sig", http.StatusForbidden)
				return
			}
			data, _ := io.ReadAll(r.Body)
			// Explicitly route PUT to replica B while sandbox.exec runs on replica A.
			if err := svcB.PutAuthorizedStorageBlob(r.Context(), ns, storageID, owner, gen, sha, data); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer bridgeSrv.Close()

	u, _ := url.Parse(bridgeSrv.URL)
	host, portStr, _ := net.SplitHostPort(u.Host)
	port, _ := strconv.Atoi(portStr)
	cfg := config.Config{
		DefaultAtespace:    "default",
		DefaultGatewayName: "platform-ai-gw",
		PlatformHost:       host,
		PlatformPort:       port,
		BridgeToken:        sharedBridgeToken,
		PostgresDSN:        "postgres://shared-ha-test",
	}
	svcA = NewHubService(cfg, axFake, nil, store, hubA, nil, "").WithMetadataStore(meta)
	svcB = NewHubService(cfg, axFake, nil, store, hubB, nil, "").WithMetadataStore(meta)

	stopBridges := make(chan struct{})
	defer close(stopBridges)
	axFake.onResume = func(ns, name string) {
		wsDir := t.TempDir()
		te := builtin.NewToolExecutor(bridgecfg.Config{
			WorkspaceDir: wsDir,
			PlatformURL:  bridgeSrv.URL,
			BridgeToken:  sharedBridgeToken,
			Atespace:     ns,
			TaskName:     name,
			Runner:       builtin.ToolExecRunnerName,
		}, nil)
		sb, _ := hubA.RegisterBridge(ns, name, builtin.ToolExecRunnerName)
		go func() {
			defer te.Close()
			for {
				select {
				case <-stopBridges:
					return
				case <-sb.Done:
					return
				case dm := <-sb.Downlink:
					if dm.Type != protocol.DownlinkExecTool {
						continue
					}
					out, code, arts := te.ExecuteSingleToolStream(context.Background(), dm, func(ev protocol.BridgeEvent) {
						ev.Atespace, ev.Task = ns, name
						svcA.RecordBridgeEvent(context.Background(), ev)
					})
					c := code
					svcA.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
						Atespace: ns, Task: name, ReqID: dm.ReqID, ExecID: dm.ExecID,
						Type: protocol.EventToolExecDone, Tool: dm.ToolName, Content: out, ExitCode: &c, Artifacts: arts,
					})
				}
			}
		}()
	}

	if _, err := svcA.WriteStorageFile(ctxAlice, "default", domain.StorageWriteRequest{
		StorageKey: "ha-export-space", Path: "seed.txt", Content: "seed-v1",
	}); err != nil {
		t.Fatalf("seed write failed: %v", err)
	}

	res, err := svcA.ExecSandbox(ctxAlice, "default", domain.SandboxExecRequest{
		Command:     []string{"sh", "-c", "mkdir -p out && printf '{\"ok\":true}' > out/report.json && printf 'hello' > out/extra.txt"},
		StorageKey:  "ha-export-space",
		StorageMode: domain.StorageModeReadWrite,
		WaitSeconds: 15,
	})
	if err != nil {
		t.Fatalf("cross-replica ExecSandbox failed: %v", err)
	}
	if res.Status != domain.SandboxExecSucceeded || res.CommitStatus != domain.CommitStatusCommitted || res.CommittedVersion != 2 {
		t.Fatalf("expected committed v2 across replicas, got %+v", res)
	}
	if putHitsOnB.Load() < 2 {
		t.Fatalf("expected >=2 blob PUTs on replica B, got %d", putHitsOnB.Load())
	}

	// Verify upload receipts were cleaned up after commit.
	meta.Mu.Lock()
	remainingReceipts := len(meta.StorageUploadReceipts)
	meta.Mu.Unlock()
	if remainingReceipts != 0 {
		t.Fatalf("expected upload receipts to be cleaned after commit, got %d keys", remainingReceipts)
	}

	// Verify replica B can immediately read the newly committed file offline.
	readBack, err := svcB.ReadStorageFile(ctxAlice, "default", domain.StorageReadRequest{
		StorageKey: "ha-export-space", Path: "out/report.json",
	})
	if err != nil || readBack.Version != 2 || readBack.Content != `{"ok":true}` {
		t.Fatalf("offline read on replica B failed: %+v err=%v", readBack, err)
	}
}

func TestReapOrphanWarmPoolSandboxes(t *testing.T) {
	ctx := context.Background()
	meta := testutil.NewMemMeta()
	axFake := newLazyMockAX()
	hub := NewSessionHub()
	svc := NewHubService(config.Config{
		DefaultAtespace:         "default",
		LazySandboxWarmPoolSize: 1,
	}, axFake, nil, testutil.NewMemObj(), hub, nil, "").WithMetadataStore(meta)

	addTask := func(name string, created time.Time) {
		_, _ = axFake.CreateTask(ctx, map[string]any{
			"metadata": map[string]any{
				"atespace":          "default",
				"name":              name,
				"creationTimestamp": created.UTC().Format(time.RFC3339),
				"labels": map[string]any{
					lazySandboxLabelKey: lazySandboxLabelVal,
					"runner":            builtin.ToolExecRunnerName,
				},
			},
		})
	}
	oldTime := time.Now().UTC().Add(-10 * time.Minute)
	addTask("sbw-active-pooled", oldTime)
	addTask("sbw-orphan-old", oldTime)
	addTask("sbw-fresh-booting", time.Now().UTC())
	svc.pushWarmSandbox(ctx, "default", "sbw-active-pooled")

	if got := svc.reapOrphanWarmPoolSandboxes(ctx); got != 1 {
		t.Fatalf("expected 1 orphan warm sandbox reaped, got %d", got)
	}
	if _, err := axFake.GetTask(ctx, "default", "sbw-orphan-old"); err == nil {
		t.Fatalf("expected sbw-orphan-old to be deleted")
	}
	if _, err := axFake.GetTask(ctx, "default", "sbw-active-pooled"); err != nil {
		t.Fatalf("active pooled sandbox should remain, got err=%v", err)
	}
	if _, err := axFake.GetTask(ctx, "default", "sbw-fresh-booting"); err != nil {
		t.Fatalf("fresh booting sandbox should remain, got err=%v", err)
	}
}
