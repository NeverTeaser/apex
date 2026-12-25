package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestCronExpressionParsingAndNextRun(t *testing.T) {
	base := time.Date(2026, 12, 20, 8, 30, 0, 0, time.UTC)
	next, err := NextCronTime("0 9 * * *", "UTC", base)
	if err != nil || next.Hour() != 9 || next.Minute() != 0 || next.Day() != 20 {
		t.Fatalf("expected 09:00 UTC same day, got %v err=%v", next, err)
	}
	every, err := NextCronTime("@every 15m", "UTC", base)
	if err != nil || every.Sub(base) != 15*time.Minute {
		t.Fatalf("expected +15m, got %v err=%v", every, err)
	}
	if _, err := NextCronTime("bad cron", "UTC", base); err == nil {
		t.Fatalf("expected invalid cron error")
	}
}

func TestTriggersCronGitHubAndIMInboundFlow(t *testing.T) {
	ax, meta, hub := testutil.NewMemAX(), testutil.NewMemMeta(), NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, hub, nil, "").WithMetadataStore(meta)
	ctx := domain.WithAuthPrincipal(t.Context(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})

	_, _ = ax.CreateTask(ctx, map[string]any{"metadata": map[string]any{"name": "ci-bot", "atespace": "default"}})
	sess, unreg := hub.RegisterBridge("default", "ci-bot", "tool-exec")
	defer unreg()
	go func() {
		for dm := range sess.Downlink {
			svc.RecordBridgeEvent(t.Context(), protocol.BridgeEvent{Atespace: "default", Task: "ci-bot", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventDelta, Content: "checked"})
			svc.RecordBridgeEvent(t.Context(), protocol.BridgeEvent{Atespace: "default", Task: "ci-bot", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventDone, Timestamp: time.Now().UTC()})
		}
	}()

	// 1. Cron trigger creation and HA due-claim firing.
	cronTrg, err := svc.UpsertTrigger(ctx, "default", domain.UpsertTriggerRequest{
		Name: "Daily Check", Kind: domain.TriggerKindCron, TaskName: "ci-bot",
		CronExpr: "@every 5m", PromptTemplate: "Check {{event}} on {{trigger}}",
	})
	if err != nil || cronTrg.ID == "" || cronTrg.NextRunAt == nil {
		t.Fatalf("UpsertTrigger cron failed: %+v err=%v", cronTrg, err)
	}
	past := time.Now().UTC().Add(-time.Minute)
	saved := meta.Triggers[cronTrg.ID]
	saved.NextRunAt = &past
	meta.Triggers[cronTrg.ID] = saved
	if fired := svc.RunDueCronTriggersOnce(t.Context()); fired != 1 {
		t.Fatalf("expected 1 due cron trigger fired, got %d", fired)
	}
	// Second immediate sweep must not double-fire.
	if firedAgain := svc.RunDueCronTriggersOnce(t.Context()); firedAgain != 0 {
		t.Fatalf("expected 0 double-fired cron triggers, got %d", firedAgain)
	}

	// 2. GitHub webhook signature verification + per_thread PR session mapping.
	ghTrg, err := svc.UpsertTrigger(ctx, "default", domain.UpsertTriggerRequest{
		Name: "PR Review", Kind: domain.TriggerKindGitHub, TaskName: "ci-bot",
		SessionPolicy: domain.TriggerSessionPerThread, Secret: "gh-secret-123",
		PromptTemplate: "Review {{repo}} {{branch}}: {{title}}",
	})
	if err != nil || !strings.HasPrefix(ghTrg.HookURL, "/hooks/v1/") {
		t.Fatalf("UpsertTrigger github failed: %+v err=%v", ghTrg, err)
	}
	ghBody := []byte(`{"action":"opened","repository":{"full_name":"acme/app"},"pull_request":{"number":42,"title":"Fix race","head":{"ref":"fix/race"}}}`)
	hdrBad := http.Header{"X-GitHub-Event": []string{"pull_request"}, "X-Hub-Signature-256": []string{"sha256=deadbeef"}}
	if _, err := svc.HandleInboundHook(t.Context(), ghTrg.ID, hdrBad, ghBody); err == nil {
		t.Fatalf("expected invalid GitHub HMAC to be rejected")
	}
	mac := hmac.New(sha256.New, []byte("gh-secret-123"))
	_, _ = mac.Write(ghBody)
	hdrGood := http.Header{
		"X-GitHub-Event":      []string{"pull_request"},
		"X-Hub-Signature-256": []string{"sha256=" + hex.EncodeToString(mac.Sum(nil))},
	}
	out, err := svc.HandleInboundHook(t.Context(), ghTrg.ID, hdrGood, ghBody)
	if err != nil || out.Result == nil || out.Result.SessionID != "trg-github-pr-42" || out.Result.RunID == "" {
		t.Fatalf("unexpected GitHub hook outcome: %+v err=%v", out, err)
	}

	// 3. Feishu URL verification challenge handshake.
	fsTrg, err := svc.UpsertTrigger(ctx, "default", domain.UpsertTriggerRequest{
		Name: "Feishu Bot", Kind: domain.TriggerKindFeishu, TaskName: "ci-bot",
		SessionPolicy: domain.TriggerSessionPerThread, Secret: "fs-tok-99",
		PromptTemplate: "{{text}}",
	})
	if err != nil {
		t.Fatalf("UpsertTrigger feishu failed: %v", err)
	}
	chOut, err := svc.HandleInboundHook(t.Context(), fsTrg.ID, http.Header{}, []byte(`{"type":"url_verification","token":"fs-tok-99","challenge":"abc123"}`))
	if err != nil || chOut.Challenge["challenge"] != "abc123" {
		t.Fatalf("expected Feishu challenge response, got %+v err=%v", chOut, err)
	}
	// Missing token in IM challenge must be rejected.
	if _, err := svc.HandleInboundHook(t.Context(), fsTrg.ID, http.Header{}, []byte(`{"type":"url_verification","challenge":"abc123"}`)); err == nil {
		t.Fatalf("expected Feishu challenge without token to be rejected")
	}

	// 4. Security hardening: Cron trigger rejects inbound webhook calls.
	if _, err := svc.HandleInboundHook(t.Context(), cronTrg.ID, http.Header{}, []byte(`{"event":"forged"}`)); err == nil {
		t.Fatalf("expected cron trigger to reject inbound webhook")
	}

	// 5. Auto-generated webhook secret returned once on creation and never on ListTriggers.
	autoTrg, err := svc.UpsertTrigger(ctx, "default", domain.UpsertTriggerRequest{
		Name: "Auto Secret Hook", Kind: domain.TriggerKindWebhook, TaskName: "ci-bot",
		PromptTemplate: "{{text}}",
	})
	if err != nil || !strings.HasPrefix(autoTrg.GeneratedSecret, "whsec_") || autoTrg.Secret != "" {
		t.Fatalf("expected one-time generated_secret, got %+v err=%v", autoTrg, err)
	}
	listed, err := svc.ListTriggers(ctx, "default")
	if err != nil {
		t.Fatalf("ListTriggers failed: %v", err)
	}
	for _, it := range listed {
		if it.Secret != "" || it.GeneratedSecret != "" {
			t.Fatalf("ListTriggers leaked secret on %+v", it)
		}
	}

	// 6. Slack stale timestamp must be rejected to prevent replay attacks.
	slTrg, err := svc.UpsertTrigger(ctx, "default", domain.UpsertTriggerRequest{
		Name: "Slack Bot", Kind: domain.TriggerKindSlack, TaskName: "ci-bot",
		Secret: "slack-sec-1", PromptTemplate: "{{text}}",
	})
	if err != nil {
		t.Fatalf("UpsertTrigger slack failed: %v", err)
	}
	staleTS := "1500000000"
	slBody := []byte(`{"event":{"text":"hi","user":"u1","channel":"C1"}}`)
	slMac := hmac.New(sha256.New, []byte("slack-sec-1"))
	_, _ = slMac.Write([]byte("v0:" + staleTS + ":" + string(slBody)))
	slHdr := http.Header{
		"X-Slack-Request-Timestamp": []string{staleTS},
		"X-Slack-Signature":         []string{"v0=" + hex.EncodeToString(slMac.Sum(nil))},
	}
	if _, err := svc.HandleInboundHook(t.Context(), slTrg.ID, slHdr, slBody); err == nil {
		t.Fatalf("expected stale Slack timestamp to be rejected")
	}

	// 7. IM approval callbacks are strictly scoped to same tenant & target task, and disallowed on non-IM webhooks.
	_ = meta.CreateToolApproval(ctx, domain.ToolApproval{
		ID: "apr-other-tenant", RunID: "run-ot", Atespace: "tenant-b", TaskName: "ci-bot", ToolName: "run_shell", Status: "pending",
	})
	_ = meta.CreateToolApproval(ctx, domain.ToolApproval{
		ID: "apr-other-task", RunID: "run-ok", Atespace: "default", TaskName: "other-bot", ToolName: "run_shell", Status: "pending",
	})
	_ = meta.CreateToolApproval(ctx, domain.ToolApproval{
		ID: "apr-own-task", RunID: "run-own", Atespace: "default", TaskName: "ci-bot", ToolName: "run_shell", Status: "pending",
	})
	// Cross-tenant approval via Feishu trigger must be forbidden.
	if _, err := svc.HandleInboundHook(t.Context(), fsTrg.ID, http.Header{}, []byte(`{"token":"fs-tok-99","approval_id":"apr-other-tenant","approved":true}`)); err == nil {
		t.Fatalf("expected cross-tenant approval via IM trigger to be forbidden")
	}
	// Cross-agent approval in same tenant must also be forbidden.
	if _, err := svc.HandleInboundHook(t.Context(), fsTrg.ID, http.Header{}, []byte(`{"token":"fs-tok-99","approval_id":"apr-other-task","approved":true}`)); err == nil {
		t.Fatalf("expected cross-task approval via IM trigger to be forbidden")
	}
	// Non-IM webhook (GitHub) must not decide approvals.
	ghAprBody := []byte(`{"approval_id":"apr-own-task","approved":true}`)
	ghAprMac := hmac.New(sha256.New, []byte("gh-secret-123"))
	_, _ = ghAprMac.Write(ghAprBody)
	_, _ = svc.HandleInboundHook(t.Context(), ghTrg.ID, http.Header{"X-Hub-Signature-256": []string{"sha256=" + hex.EncodeToString(ghAprMac.Sum(nil))}}, ghAprBody)
	if ap, _ := meta.GetToolApproval(ctx, "apr-own-task"); ap == nil || ap.Status != "pending" {
		t.Fatalf("non-IM GitHub webhook should not decide approval, got %+v", ap)
	}
	// Own tenant + own task approval via Feishu IM trigger must succeed.
	if _, err := svc.HandleInboundHook(t.Context(), fsTrg.ID, http.Header{}, []byte(`{"token":"fs-tok-99","approval_id":"apr-own-task","approved":true}`)); err != nil {
		t.Fatalf("expected same-tenant same-task IM approval to succeed, got %v", err)
	}
	if ap, _ := meta.GetToolApproval(ctx, "apr-own-task"); ap == nil || ap.Status != "approved" {
		t.Fatalf("expected apr-own-task approved, got %+v", ap)
	}
}
