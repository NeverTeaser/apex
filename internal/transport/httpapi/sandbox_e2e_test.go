package httpapi

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/artifact"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
	"github.com/NeverTeaser/apex/pkg/sdk"
)

type e2eSandboxAX struct {
	*testutil.MemAX
	onResume func(ns, name string)
	onDelete func(ns, name string)
}

func (a *e2eSandboxAX) ResumeTask(ctx context.Context, ns, name string) (map[string]any, error) {
	res, err := a.MemAX.ResumeTask(ctx, ns, name)
	if err == nil && a.onResume != nil {
		a.onResume(ns, name)
	}
	return res, err
}

func (a *e2eSandboxAX) DeleteTask(ctx context.Context, ns, name string) error {
	err := a.MemAX.DeleteTask(ctx, ns, name)
	if a.onDelete != nil {
		a.onDelete(ns, name)
	}
	return err
}

func TestSandboxBaseTemplateFullE2EWithSDK(t *testing.T) {
	ctx := t.Context()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback: %v", err)
	}
	host, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	port, _ := strconv.Atoi(portStr)

	meta := testutil.NewMemMeta()
	meta.Tenants["default"] = domain.Tenant{ID: "default", Slug: "default"}
	obj := testutil.NewMemObj()
	hub := service.NewSessionHub()
	axFake := &e2eSandboxAX{MemAX: testutil.NewMemAX()}
	const bridgeToken = "e2e-sandbox-bridge-token"

	svc := service.NewHubService(config.Config{
		DefaultAtespace:    "default",
		DefaultGatewayName: "platform-ai-gw",
		PlatformHost:       host,
		PlatformPort:       port,
		BridgeToken:        bridgeToken,
	}, axFake, nil, obj, hub, nil, "").WithMetadataStore(meta)

	srv := httptest.NewUnstartedServer(NewServer(svc, nil, nil).Handler())
	srv.Listener = ln
	srv.Start()
	defer srv.Close()

	// Wire real builtin.ToolExecutor instances backed by real temp dirs and real HTTP callbacks.
	stopBridges := make(chan struct{})
	defer close(stopBridges)
	var bootCount atomic.Int32
	var cancelMu sync.Mutex
	activeCancels := map[string]context.CancelFunc{}

	axFake.onResume = func(ns, name string) {
		bootCount.Add(1)
		wsDir := t.TempDir()
		pub := artifact.NewPublisher(srv.URL, bridgeToken, ns, name, wsDir)
		te := builtin.NewToolExecutor(bridgecfg.Config{
			WorkspaceDir: wsDir,
			PlatformURL:  srv.URL,
			BridgeToken:  bridgeToken,
			Atespace:     ns,
			TaskName:     name,
			Runner:       builtin.ToolExecRunnerName,
		}, pub)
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
					switch dm.Type {
					case protocol.DownlinkCancel:
						cancelMu.Lock()
						if fn := activeCancels[dm.ReqID]; fn != nil {
							fn()
						}
						cancelMu.Unlock()
					case protocol.DownlinkExecTool:
						go func(msg protocol.DownlinkMessage) {
							execCtx, cancel := context.WithCancel(context.Background())
							cancelMu.Lock()
							activeCancels[msg.ReqID] = cancel
							cancelMu.Unlock()
							defer func() {
								cancel()
								cancelMu.Lock()
								delete(activeCancels, msg.ReqID)
								cancelMu.Unlock()
							}()
							out, code, arts := te.ExecuteSingleToolStream(execCtx, msg, func(ev protocol.BridgeEvent) {
								ev.Atespace, ev.Task = ns, name
								svc.RecordBridgeEvent(context.Background(), ev)
							})
							c := code
							svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
								Atespace: ns, Task: name, ReqID: msg.ReqID, ExecID: msg.ExecID,
								Type: protocol.EventToolExecDone, Tool: msg.ToolName, Content: out, ExitCode: &c, Artifacts: arts,
							})
						}(dm)
					}
				}
			}
		}()
	}

	adminUser := domain.User{ID: "u-admin", Username: "admin", Role: "admin"}
	_ = meta.CreateUser(ctx, adminUser)
	meta.Members["default:u-admin"] = domain.TenantMember{TenantID: "default", UserID: "u-admin", Role: "admin"}
	adminPrincipal := domain.AuthPrincipal{User: adminUser, AuthType: "session", Scopes: []string{"*"}}

	mustKey := func(name string, scopes []string) string {
		res, kerr := svc.CreateAPIKey(ctx, adminPrincipal, domain.CreateAPIKeyRequest{
			Name: name, TenantID: "default", Scopes: scopes,
		})
		if kerr != nil {
			t.Fatalf("CreateAPIKey %s: %v", name, kerr)
		}
		return res.Plaintext
	}

	roFilesClient := sdk.NewSandboxClient(srv.URL, sdk.WithAPIKey(mustKey("ro-files", []string{"files:read"})))
	execOnlyClient := sdk.NewSandboxClient(srv.URL, sdk.WithAPIKey(mustKey("exec-only", []string{"sandbox:exec"})))
	rwClient := sdk.NewSandboxClient(srv.URL, sdk.WithAPIKey(mustKey("exec-rw", []string{"sandbox:exec", "files:write"})))
	adminClient := sdk.NewSandboxClient(srv.URL, sdk.WithAPIKey(mustKey("sbx-admin", []string{"sandbox:admin", "sandbox:exec", "files:write"})))

	// 1. Scoped API key enforcement.
	if _, err := roFilesClient.WriteFile(ctx, sdk.StorageWriteRequest{StorageKey: "k1", Path: "a.txt", Content: "no"}); !isHTTPStatus(err, 403) {
		t.Fatalf("files:read key should get 403 on WriteFile, got %v", err)
	}
	if _, err := roFilesClient.Exec(ctx, sdk.SandboxExecRequest{Command: []string{"echo", "no"}}); !isHTTPStatus(err, 403) {
		t.Fatalf("files:read key should get 403 on Exec, got %v", err)
	}
	if _, err := execOnlyClient.UpsertTemplate(ctx, sdk.UpsertSandboxTemplateRequest{Name: "base", Image: "python:3.12"}); !isHTTPStatus(err, 403) {
		t.Fatalf("sandbox:exec key should get 403 on UpsertTemplate, got %v", err)
	}

	// 2. Upsert "base" template with background startup_script + warm_pool_size=2.
	baseImage := "registry.example.com/apex/code-interpreter@sha256:882a0b9b4eaf57e02e1599822ef764bfa254a99415727e5d57e15145610deebb"
	tpl, err := adminClient.UpsertTemplate(ctx, sdk.UpsertSandboxTemplateRequest{
		Name:          "base",
		Description:   "E2E base code-interpreter template",
		Image:         baseImage,
		CPU:           "1000m",
		Memory:        "2Gi",
		GatewayName:   "platform-ai-gw",
		StartupScript: "printf 'base-startup-ok' > .startup_marker && (sleep 30 </dev/null >/dev/null 2>&1 &)",
		WarmPoolSize:  2,
		IsShared:      true,
	})
	if err != nil {
		t.Fatalf("UpsertTemplate(base) failed: %v", err)
	}
	if tpl.Name != "base" || tpl.WarmPoolSize != 2 || tpl.ResolvedImage != baseImage {
		t.Fatalf("unexpected base template: %+v", tpl)
	}
	gotTpl, err := execOnlyClient.GetTemplate(ctx, "base")
	if err != nil || gotTpl.Name != "base" {
		t.Fatalf("GetTemplate(base) failed: tpl=%+v err=%v", gotTpl, err)
	}

	// Wait for template warm pool to pre-warm 2 sandboxes (including startup_script).
	svc.EnsureAllTemplateWarmPoolsOnce(ctx, "default")
	deadline := time.Now().Add(5 * time.Second)
	for {
		insts, lerr := adminClient.ListInstances(ctx)
		if lerr == nil {
			warmCnt := 0
			for _, inst := range insts {
				if inst.Kind == "warm_pool" && inst.Online && inst.Template == "base" {
					warmCnt++
				}
			}
			if warmCnt >= 2 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for 2 pre-warmed base sandboxes")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 3. Offline versioned file CRUD + X-End-User-Id isolation MUST boot 0 additional sandboxes.
	bootsBeforeOffline := bootCount.Load()
	w1, err := rwClient.WriteFile(ctx, sdk.StorageWriteRequest{
		StorageKey: "proj-base", Path: "input.txt", Content: "hello-base-v1",
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || w1.Version != 1 {
		t.Fatalf("WriteFile v1 failed: res=%+v err=%v", w1, err)
	}
	r1, err := rwClient.ReadFile(ctx, sdk.StorageReadRequest{
		StorageKey: "proj-base", Path: "input.txt",
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || r1.Content != "hello-base-v1" {
		t.Fatalf("ReadFile v1 failed: res=%+v err=%v", r1, err)
	}
	betaList, err := rwClient.ListFiles(ctx, sdk.StorageListRequest{
		StorageKey: "proj-base",
	}, sdk.ForEndUser("eu-beta"))
	if err != nil || betaList.Version != 0 || len(betaList.Entries) != 0 {
		t.Fatalf("end-user isolation broken for eu-beta: res=%+v err=%v", betaList, err)
	}
	if bootCount.Load() != bootsBeforeOffline {
		t.Fatalf("offline file operations booted sandboxes: before=%d after=%d", bootsBeforeOffline, bootCount.Load())
	}

	// 4. Stateless base exec pops pre-warmed sandbox (startup_marker already present).
	statelessExec, err := execOnlyClient.Exec(ctx, sdk.SandboxExecRequest{
		Template:    "base",
		Command:     []string{"sh", "-c", "cat .startup_marker && printf ':stateless'"},
		WaitSeconds: 15,
	})
	if err != nil {
		t.Fatalf("stateless base Exec failed: %v", err)
	}
	if statelessExec.Status != domain.SandboxExecSucceeded || statelessExec.ExitCode == nil || *statelessExec.ExitCode != 0 {
		t.Fatalf("stateless base Exec bad status: %+v", statelessExec)
	}
	if !strings.Contains(statelessExec.Output, "base-startup-ok:stateless") {
		t.Fatalf("stateless base Exec missing startup marker output: %q", statelessExec.Output)
	}

	// 5. Stateful base exec (read_write + idempotency + warm reuse + read_only + commit_policy).
	exec1, err := rwClient.Exec(ctx, sdk.SandboxExecRequest{
		Template:       "base",
		Command:        []string{"sh", "-c", "cat input.txt && mkdir -p output && printf 'computed-v2' > output/result.txt"},
		StorageKey:     "proj-base",
		StorageMode:    domain.StorageModeReadWrite,
		IdempotencyKey: "base-idemp-1",
		WaitSeconds:    15,
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil {
		t.Fatalf("stateful base Exec #1 failed: %v", err)
	}
	if exec1.Status != domain.SandboxExecSucceeded || exec1.CommittedVersion != 2 || exec1.CommitStatus != domain.CommitStatusCommitted {
		t.Fatalf("stateful base Exec #1 unexpected result: %+v", exec1)
	}
	if !strings.Contains(exec1.Output, "hello-base-v1") {
		t.Fatalf("stateful base Exec #1 missing input.txt content: %q", exec1.Output)
	}

	// Idempotent retry returns same exec_id without re-executing.
	exec1Dup, err := rwClient.Exec(ctx, sdk.SandboxExecRequest{
		Template:       "base",
		Command:        []string{"sh", "-c", "echo should-not-run"},
		StorageKey:     "proj-base",
		StorageMode:    domain.StorageModeReadWrite,
		IdempotencyKey: "base-idemp-1",
		WaitSeconds:    5,
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || exec1Dup.ExecID != exec1.ExecID {
		t.Fatalf("idempotency check failed: got=%+v want=%s err=%v", exec1Dup, exec1.ExecID, err)
	}

	// Second read_write run reuses the warm storage sandbox and reports unchanged when no files change.
	execNoop, err := rwClient.Exec(ctx, sdk.SandboxExecRequest{
		Template:    "base",
		Command:     []string{"sh", "-c", "cat output/result.txt"},
		StorageKey:  "proj-base",
		StorageMode: domain.StorageModeReadWrite,
		WaitSeconds: 15,
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || execNoop.CommitStatus != domain.CommitStatusUnchanged || execNoop.CommittedVersion != 2 {
		t.Fatalf("unchanged exec failed: %+v err=%v", execNoop, err)
	}

	// read_only mode must not commit scratch files.
	execRO, err := rwClient.Exec(ctx, sdk.SandboxExecRequest{
		Template:    "base",
		Command:     []string{"sh", "-c", "cat output/result.txt && echo temp > scratch.tmp"},
		StorageKey:  "proj-base",
		StorageMode: domain.StorageModeReadOnly,
		WaitSeconds: 15,
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || execRO.Status != domain.SandboxExecSucceeded || execRO.CommitStatus != "" {
		t.Fatalf("read_only exec failed: %+v err=%v", execRO, err)
	}
	if _, err := rwClient.ReadFile(ctx, sdk.StorageReadRequest{StorageKey: "proj-base", Path: "scratch.tmp"}, sdk.ForEndUser("eu-alpha")); !isHTTPStatus(err, 404) {
		t.Fatalf("scratch.tmp should not exist after read_only exec, got err=%v", err)
	}

	// Non-zero exit commit_policy: on_success skips commit, always commits v3.
	execFailSkip, err := rwClient.Exec(ctx, sdk.SandboxExecRequest{
		Template:     "base",
		Command:      []string{"sh", "-c", "echo skipped > skip.txt; exit 7"},
		StorageKey:   "proj-base",
		StorageMode:  domain.StorageModeReadWrite,
		CommitPolicy: domain.CommitPolicyOnSuccess,
		WaitSeconds:  15,
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || execFailSkip.CommitStatus != domain.CommitStatusSkipped {
		t.Fatalf("on_success policy should skip commit on exit 7: %+v err=%v", execFailSkip, err)
	}
	execFailAlways, err := rwClient.Exec(ctx, sdk.SandboxExecRequest{
		Template:     "base",
		Command:      []string{"sh", "-c", "printf 'partial-v3' > partial.txt; exit 3"},
		StorageKey:   "proj-base",
		StorageMode:  domain.StorageModeReadWrite,
		CommitPolicy: domain.CommitPolicyAlways,
		WaitSeconds:  15,
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || execFailAlways.CommitStatus != domain.CommitStatusCommitted || execFailAlways.CommittedVersion != 3 {
		t.Fatalf("always policy should commit v3 on exit 3: %+v err=%v", execFailAlways, err)
	}

	// Offline DeleteFile bumps storage to v4.
	delRes, err := rwClient.DeleteFile(ctx, sdk.StorageDeleteRequest{
		StorageKey: "proj-base", Path: "partial.txt",
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || !delRes.Deleted || delRes.Version != 4 {
		t.Fatalf("DeleteFile failed: %+v err=%v", delRes, err)
	}

	// 6. Multipart UploadInput + inputs + outputs artifact + PublishFile + DownloadArtifact.
	csvBytes := []byte("name,score\nalpha,99\n")
	uploaded, err := rwClient.UploadInput(ctx, "metrics.csv", csvBytes, sdk.ForEndUser("eu-alpha"))
	if err != nil || uploaded.FileRef == "" || uploaded.Size != int64(len(csvBytes)) {
		t.Fatalf("UploadInput failed: %+v err=%v", uploaded, err)
	}
	ioExec, err := rwClient.Exec(ctx, sdk.SandboxExecRequest{
		Template:    "base",
		Command:     []string{"sh", "-c", "mkdir -p out && tr 'a-z' 'A-Z' < in/metrics.csv > out/report.txt"},
		Inputs:      []sdk.SandboxExecInput{{Path: "in/metrics.csv", FileRef: uploaded.FileRef}},
		Outputs:     []string{"out/report.txt"},
		WaitSeconds: 15,
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || ioExec.Status != domain.SandboxExecSucceeded || len(ioExec.Artifacts) != 1 {
		t.Fatalf("inputs/outputs exec failed: %+v err=%v", ioExec, err)
	}
	rc, _, _, err := rwClient.DownloadArtifact(ctx, ioExec.Artifacts[0].Key, sdk.ForEndUser("eu-alpha"))
	if err != nil {
		t.Fatalf("DownloadArtifact output failed: %v", err)
	}
	gotReport, _ := io.ReadAll(rc)
	_ = rc.Close()
	if strings.TrimSpace(string(gotReport)) != "NAME,SCORE\nALPHA,99" {
		t.Fatalf("unexpected downloaded output artifact: %q", string(gotReport))
	}

	pubArt, err := rwClient.PublishFile(ctx, sdk.StoragePublishRequest{
		StorageKey: "proj-base", Path: "output/result.txt", Filename: "published-result.txt",
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || pubArt.Key == "" {
		t.Fatalf("PublishFile failed: %+v err=%v", pubArt, err)
	}
	rc2, _, _, err := rwClient.DownloadArtifact(ctx, pubArt.Key, sdk.ForEndUser("eu-alpha"))
	if err != nil {
		t.Fatalf("DownloadArtifact published failed: %v", err)
	}
	gotPub, _ := io.ReadAll(rc2)
	_ = rc2.Close()
	if string(gotPub) != "computed-v2" {
		t.Fatalf("unexpected published artifact body: %q", string(gotPub))
	}

	// 7. Async Exec (wait_seconds=0) + real SSE Stream + Cancel.
	asyncExec, err := rwClient.Exec(ctx, sdk.SandboxExecRequest{
		Template:    "base",
		Command:     []string{"sh", "-c", "echo chunk-one; sleep 0.1; echo chunk-two"},
		WaitSeconds: 0,
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || asyncExec.ExecID == "" {
		t.Fatalf("async Exec failed: %+v err=%v", asyncExec, err)
	}
	var streamed strings.Builder
	sawDone := false
	streamCtx, cancelStream := context.WithTimeout(ctx, 10*time.Second)
	defer cancelStream()
	if err := rwClient.Stream(streamCtx, asyncExec.ExecID, func(ev sdk.StreamEvent) error {
		if ev.Type == "output" {
			streamed.WriteString(ev.Content)
		}
		if ev.Type == "done" {
			sawDone = true
		}
		return nil
	}, sdk.ForEndUser("eu-alpha")); err != nil {
		t.Fatalf("Stream failed: %v", err)
	}
	if !sawDone {
		t.Fatalf("expected terminal done SSE event, streamed=%q", streamed.String())
	}
	finalAsync, err := rwClient.Status(ctx, asyncExec.ExecID, sdk.ForEndUser("eu-alpha"))
	if err != nil || finalAsync.Status != domain.SandboxExecSucceeded || !strings.Contains(finalAsync.Output, "chunk-one") || !strings.Contains(finalAsync.Output, "chunk-two") {
		t.Fatalf("async final Status unexpected: %+v err=%v", finalAsync, err)
	}

	// Cancel long-running async execution.
	cancelExec, err := rwClient.Exec(ctx, sdk.SandboxExecRequest{
		Template:    "base",
		Command:     []string{"sh", "-c", "echo starting; sleep 20"},
		WaitSeconds: 0,
	}, sdk.ForEndUser("eu-alpha"))
	if err != nil || cancelExec.ExecID == "" {
		t.Fatalf("cancel target Exec failed: %+v err=%v", cancelExec, err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := rwClient.Cancel(ctx, cancelExec.ExecID, sdk.ForEndUser("eu-alpha")); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	cancelDeadline := time.Now().Add(3 * time.Second)
	for {
		st, serr := rwClient.Status(ctx, cancelExec.ExecID, sdk.ForEndUser("eu-alpha"))
		if serr != nil {
			t.Fatalf("Status after Cancel failed: %v", serr)
		}
		if st.Status == domain.SandboxExecCanceled {
			break
		}
		if time.Now().After(cancelDeadline) {
			t.Fatalf("execution did not transition to canceled: %+v", st)
		}
		time.Sleep(30 * time.Millisecond)
	}

	// 8. Instance observability + DebugExec + DestroyInstance + authorization boundaries.
	insts, err := adminClient.ListInstances(ctx)
	if err != nil {
		t.Fatalf("ListInstances failed: %v", err)
	}
	warmTask := ""
	for _, inst := range insts {
		if inst.Kind == "standalone_warm" && inst.StorageKey == "proj-base" {
			warmTask = inst.TaskName
			break
		}
	}
	if warmTask == "" {
		t.Fatalf("expected standalone_warm instance for proj-base in %+v", insts)
	}
	detail, err := adminClient.GetInstance(ctx, warmTask)
	if err != nil || detail.StorageSpace == nil || detail.StorageSpace.HeadVersion != 4 || len(detail.Executions) == 0 {
		t.Fatalf("GetInstance unexpected: %+v err=%v", detail, err)
	}
	// Operator can list and read end-user storage space by explicit storage_id, while non-admin or end-user callers cannot.
	opFiles, err := adminClient.ListFiles(ctx, sdk.StorageListRequest{StorageID: detail.StorageSpace.StorageID})
	if err != nil || opFiles.Version != 4 || len(opFiles.Entries) == 0 {
		t.Fatalf("admin ListFiles by storage_id failed: %+v err=%v", opFiles, err)
	}
	opRead, err := adminClient.ReadFile(ctx, sdk.StorageReadRequest{StorageID: detail.StorageSpace.StorageID, Path: "output/result.txt"})
	if err != nil || opRead.Content != "computed-v2" {
		t.Fatalf("admin ReadFile by storage_id failed: %+v err=%v", opRead, err)
	}
	if _, err := rwClient.ListFiles(ctx, sdk.StorageListRequest{StorageID: detail.StorageSpace.StorageID}, sdk.ForEndUser("eu-beta")); !isHTTPStatus(err, 403) {
		t.Fatalf("end-user eu-beta should get 403 listing eu-alpha space by storage_id, got %v", err)
	}
	if _, err := roFilesClient.ListFiles(ctx, sdk.StorageListRequest{StorageID: detail.StorageSpace.StorageID}); !isHTTPStatus(err, 403) {
		t.Fatalf("non-admin files:read key should get 403 listing by storage_id, got %v", err)
	}
	dbg, err := adminClient.DebugExec(ctx, sdk.SandboxDebugExecRequest{
		TaskName: warmTask,
		Command:  []string{"sh", "-c", "printf 'dbg:' && cat output/result.txt"},
	})
	if err != nil || dbg.ExitCode != 0 || !strings.Contains(dbg.Output, "dbg:computed-v2") {
		t.Fatalf("DebugExec failed: %+v err=%v", dbg, err)
	}
	if _, err := execOnlyClient.DebugExec(ctx, sdk.SandboxDebugExecRequest{TaskName: warmTask, Command: []string{"id"}}); !isHTTPStatus(err, 403) {
		t.Fatalf("sandbox:exec key should get 403 on DebugExec, got %v", err)
	}
	if _, err := adminClient.DebugExec(ctx, sdk.SandboxDebugExecRequest{TaskName: warmTask, Command: []string{"id"}}, sdk.ForEndUser("eu-alpha")); !isHTTPStatus(err, 403) {
		t.Fatalf("end-user caller should get 403 on DebugExec, got %v", err)
	}
	if err := execOnlyClient.DestroyInstance(ctx, warmTask); !isHTTPStatus(err, 403) {
		t.Fatalf("sandbox:exec key should get 403 on DestroyInstance, got %v", err)
	}
	if err := adminClient.DestroyInstance(ctx, warmTask); err != nil {
		t.Fatalf("DestroyInstance failed: %v", err)
	}
	if _, err := adminClient.GetInstance(ctx, warmTask); !isHTTPStatus(err, 404) {
		t.Fatalf("expected 404 after DestroyInstance, got %v", err)
	}

	// 9. Tenant idle & warm pool policy API (get, RBAC, update, bounds, reset).
	defPol, err := adminClient.GetPolicy(ctx)
	if err != nil || defPol.CustomConfigured || defPol.EphemeralIdleSeconds != 1800 || defPol.StorageWarmIdleSeconds != 180 {
		t.Fatalf("unexpected default policy: %+v err=%v", defPol, err)
	}
	if _, err := execOnlyClient.UpdatePolicy(ctx, sdk.UpdateSandboxPolicyRequest{EphemeralIdleSeconds: 300}); !isHTTPStatus(err, 403) {
		t.Fatalf("sandbox:exec key should get 403 on UpdatePolicy, got %v", err)
	}
	if _, err := adminClient.UpdatePolicy(ctx, sdk.UpdateSandboxPolicyRequest{EphemeralIdleSeconds: 300}, sdk.ForEndUser("eu-alpha")); !isHTTPStatus(err, 403) {
		t.Fatalf("end-user caller should get 403 on UpdatePolicy, got %v", err)
	}
	if _, err := adminClient.UpdatePolicy(ctx, sdk.UpdateSandboxPolicyRequest{StorageWarmIdleSeconds: 5}); !isHTTPStatus(err, 400) {
		t.Fatalf("out-of-range storage_warm_idle_seconds should get 400, got %v", err)
	}
	poolZero := 0
	updPol, err := adminClient.UpdatePolicy(ctx, sdk.UpdateSandboxPolicyRequest{
		EphemeralIdleSeconds:   240,
		PersistentIdleSeconds:  600,
		StorageWarmIdleSeconds: 45,
		DefaultWarmPoolSize:    &poolZero,
	})
	if err != nil || !updPol.CustomConfigured || updPol.EphemeralIdleSeconds != 240 || updPol.PersistentIdleSeconds != 600 || updPol.StorageWarmIdleSeconds != 45 || updPol.DefaultWarmPoolSize != 0 {
		t.Fatalf("UpdatePolicy unexpected result: %+v err=%v", updPol, err)
	}
	resetPol, err := adminClient.UpdatePolicy(ctx, sdk.UpdateSandboxPolicyRequest{Reset: true})
	if err != nil || resetPol.CustomConfigured || resetPol.EphemeralIdleSeconds != 1800 || resetPol.StorageWarmIdleSeconds != 180 {
		t.Fatalf("UpdatePolicy(reset) unexpected result: %+v err=%v", resetPol, err)
	}
}

func isHTTPStatus(err error, code int) bool {
	var apiErr *sdk.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == code
}
