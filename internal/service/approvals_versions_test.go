package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/a2a"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestToolApprovalLifecycleAndA2AMapping(t *testing.T) {
	meta, hub := testutil.NewMemMeta(), NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, nil, hub, nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})

	sess, unreg := hub.RegisterBridge("default", "coder", "builtin-react")
	defer unreg()

	ev := protocol.BridgeEvent{
		Atespace: "default", Task: "coder", ReqID: "run-apr-1",
		Type: protocol.EventApprovalRequest, ApprovalID: "apr-1234",
		Tool: "run_shell", ToolInput: `{"command":"rm -rf /tmp/x"}`, Timestamp: time.Now().UTC(),
	}
	// A2A mapping produces TASK_STATE_INPUT_REQUIRED.
	frame, term := A2AEventToStreamResponse("https://apex.local", "run-apr-1", "ctx-1", ev)
	if term || frame == nil || frame.StatusUpdate == nil || frame.StatusUpdate.Status.State != a2a.TaskStateInputRequired {
		t.Fatalf("expected A2A INPUT_REQUIRED frame, got frame=%+v term=%v", frame, term)
	}

	// Recording bridge event persists pending approval.
	svc.RecordBridgeEvent(adminCtx, ev)
	list, err := svc.ListToolApprovals(adminCtx, "default", "pending", "run-apr-1", 10)
	if err != nil || len(list) != 1 || list[0].ID != "apr-1234" || list[0].ToolName != "run_shell" {
		t.Fatalf("ListToolApprovals: %+v err=%v", list, err)
	}

	// Approving dispatches DownlinkApprovalResp to bridge and prevents duplicate decision.
	decided, err := svc.DecideToolApproval(adminCtx, "apr-1234", domain.ApprovalDecisionRequest{Approved: true, Reason: "looks safe"})
	if err != nil || decided.Status != "approved" || decided.DecisionBy != "admin" {
		t.Fatalf("DecideToolApproval: %+v err=%v", decided, err)
	}
	select {
	case dm := <-sess.Downlink:
		if dm.Type != protocol.DownlinkApprovalResp || dm.ApprovalID != "apr-1234" || dm.Approved == nil || !*dm.Approved {
			t.Fatalf("unexpected downlink approval_resp: %+v", dm)
		}
	case <-time.After(time.Second):
		t.Fatal("expected DownlinkApprovalResp on bridge")
	}

	// Second decision conflicts.
	if _, err := svc.DecideToolApproval(adminCtx, "apr-1234", domain.ApprovalDecisionRequest{Approved: false}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict on duplicate decision, got %v", err)
	}

	// Canceling a running run automatically closes any pending approval for that run.
	runID := "run-apr-cancel"
	_ = svc.StartRunWithOptions(adminCtx, StartRunOptions{RunID: runID, Atespace: "default", TaskName: "coder", SessionID: "s1", Prompt: "run shell"})
	svc.RecordBridgeEvent(adminCtx, protocol.BridgeEvent{
		Atespace: "default", Task: "coder", ReqID: runID,
		Type: protocol.EventApprovalRequest, ApprovalID: "apr-cancel-1",
		Tool: "run_shell", ToolInput: `{"command":"sleep 5"}`, Timestamp: time.Now().UTC(),
	})
	if _, err := svc.CancelRun(adminCtx, "default", "coder", runID); err != nil {
		t.Fatalf("CancelRun: %v", err)
	}
	pending, err := svc.ListToolApprovals(adminCtx, "default", "pending", runID, 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("expected 0 pending approvals after CancelRun, got %+v err=%v", pending, err)
	}
	canceled, err := svc.ListToolApprovals(adminCtx, "default", "canceled", runID, 10)
	if err != nil || len(canceled) != 1 || canceled[0].ID != "apr-cancel-1" {
		t.Fatalf("expected canceled approval record after CancelRun, got %+v err=%v", canceled, err)
	}
}

func TestSmartAgentVersionHistoryAndRollback(t *testing.T) {
	ax, meta := testutil.NewMemAX(), testutil.NewMemMeta()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})
	_, _ = ax.CreateTask(adminCtx, axResource("Task", "default", "shared-host", map[string]any{}))

	v1, err := svc.UpsertSmartAgent(adminCtx, "default", domain.UpsertSmartAgentRequest{
		ID: "agt-ver", Name: "Analyst v1", TargetTask: "shared-host",
		SystemPrompt: "Prompt V1", ApprovalTools: []string{"run_shell"}, ChangeNote: "initial release",
	})
	if err != nil || v1.ConfigVersion != 1 {
		t.Fatalf("Upsert v1: %+v err=%v", v1, err)
	}

	v2, err := svc.UpsertSmartAgent(adminCtx, "default", domain.UpsertSmartAgentRequest{
		ID: "agt-ver", Name: "Analyst v2", TargetTask: "shared-host",
		SystemPrompt: "Prompt V2", ApprovalTools: []string{"run_shell", "write_file"}, ChangeNote: "tighten tools",
	})
	if err != nil || v2.ConfigVersion != 2 {
		t.Fatalf("Upsert v2: %+v err=%v", v2, err)
	}

	versions, err := svc.ListSmartAgentVersions(adminCtx, "agt-ver", 10)
	if err != nil || len(versions) != 2 || versions[0].Version != 2 || versions[1].Version != 1 || versions[1].ChangeNote != "initial release" {
		t.Fatalf("ListSmartAgentVersions: %+v err=%v", versions, err)
	}

	rolled, err := svc.RollbackSmartAgent(adminCtx, "agt-ver", 1, "revert regression")
	if err != nil || rolled.ConfigVersion != 3 || rolled.Name != "Analyst v1" || rolled.SystemPrompt != "Prompt V1" || len(rolled.ApprovalTools) != 1 || rolled.ApprovalTools[0] != "run_shell" {
		t.Fatalf("RollbackSmartAgent: %+v err=%v", rolled, err)
	}

	prof, err := svc.CompileBridgeProfile(adminCtx, "agt-ver", "")
	if err != nil || len(prof.ApprovalTools) != 1 || prof.ApprovalTools[0] != "run_shell" {
		t.Fatalf("CompileBridgeProfile approval tools mismatch: %+v err=%v", prof, err)
	}

	versions, _ = svc.ListSmartAgentVersions(adminCtx, "agt-ver", 10)
	if len(versions) != 3 || versions[0].Version != 3 || versions[0].ChangeNote != "revert regression" {
		t.Fatalf("expected 3 immutable versions after rollback, got %+v", versions)
	}
}

func TestToolApprovalWebhookNotification(t *testing.T) {
	meta, hub := testutil.NewMemMeta(), NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, nil, hub, nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})

	type gotHook struct {
		payload domain.WebhookPayload
		sig     string
		ts      string
		raw     []byte
	}
	subCh := make(chan gotHook, 2)
	cbCh := make(chan gotHook, 2)
	makeSrv := func(ch chan gotHook) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var p domain.WebhookPayload
			_ = json.Unmarshal(raw, &p)
			ch <- gotHook{payload: p, sig: r.Header.Get("X-Apex-Signature-256"), ts: r.Header.Get("X-Apex-Timestamp"), raw: raw}
			w.WriteHeader(http.StatusOK)
		}))
	}
	subSrv := makeSrv(subCh)
	defer subSrv.Close()
	cbSrv := makeSrv(cbCh)
	defer cbSrv.Close()

	secret := "whsec_approval_test"
	if _, err := svc.UpsertWebhook(adminCtx, "default", domain.UpsertWebhookRequest{
		Name: "HITL Notifier", TaskName: "*", URL: subSrv.URL, Secret: &secret,
		Events: []string{domain.WebhookEventApprovalRequested},
	}); err != nil {
		t.Fatalf("UpsertWebhook: %v", err)
	}

	runID := "run-apr-wh-1"
	_ = svc.StartRunWithOptions(adminCtx, StartRunOptions{
		RunID: runID, Atespace: "default", TaskName: "coder", SessionID: "s-wh",
		Prompt: "deploy", CallbackURL: cbSrv.URL, CallbackSecret: "cb_secret_1",
	})
	svc.RecordBridgeEvent(adminCtx, protocol.BridgeEvent{
		Atespace: "default", Task: "coder", ReqID: runID,
		Type: protocol.EventApprovalRequest, ApprovalID: "apr-wh-99",
		Tool: "run_shell", ToolInput: `{"command":"echo hi"}`, Timestamp: time.Now().UTC(),
	})

	for label, item := range map[string]struct {
		ch     chan gotHook
		secret string
	}{
		"tenant webhook": {subCh, secret},
		"run callback":   {cbCh, "cb_secret_1"},
	} {
		select {
		case got := <-item.ch:
			if got.payload.Event != domain.WebhookEventApprovalRequested || got.payload.ApprovalID != "apr-wh-99" || got.payload.ToolName != "run_shell" || got.payload.RunID != runID || got.payload.SessionID != "s-wh" {
				t.Fatalf("%s unexpected payload: %+v", label, got.payload)
			}
			wantSig := SignWebhookPayload(item.secret, got.ts, got.raw)
			if got.sig != wantSig {
				t.Fatalf("%s signature mismatch: got=%q want=%q", label, got.sig, wantSig)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s did not receive approval.requested webhook", label)
		}
	}
}
