package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestValidateCallbackURLAndSign(t *testing.T) {
	if u, err := ValidateCallbackURL(""); err != nil || u != "" {
		t.Fatalf("empty callback: %q %v", u, err)
	}
	if _, err := ValidateCallbackURL("ftp://example.com/hook"); err == nil {
		t.Fatal("expected ftp rejected")
	}
	if u, err := ValidateCallbackURL("https://example.com/hook"); err != nil || u != "https://example.com/hook" {
		t.Fatalf("https callback: %q %v", u, err)
	}
	sig := SignWebhookPayload("top-secret", "1700000000", []byte(`{"ok":true}`))
	if sig != SignWebhookPayload("top-secret", "1700000000", []byte(`{"ok":true}`)) || len(sig) != 7+64 {
		t.Fatalf("sig=%q", sig)
	}
}

func TestAsyncInvokePerCallCallbackAndTenantWebhookRetry(t *testing.T) {
	meta, hub := testutil.NewMemMeta(), NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, hub, nil, "# Spec").WithMetadataStore(meta)
	svc.webhookBackoffs = []time.Duration{0, time.Millisecond, 2 * time.Millisecond}
	sess, cleanup := hub.RegisterBridge("default", "agent-cb", "omp")
	defer cleanup()

	var (
		perCallMu      sync.Mutex
		perCallPayload domain.WebhookPayload
		perCallSigOK   bool
		subHits        atomic.Int32
		subDone        = make(chan struct{}, 1)
		perCallDone    = make(chan struct{}, 1)
	)
	perCallSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var p domain.WebhookPayload
		_ = json.Unmarshal(body, &p)
		perCallMu.Lock()
		perCallPayload = p
		perCallSigOK = r.Header.Get("X-Apex-Signature-256") == SignWebhookPayload("per-call-sec", r.Header.Get("X-Apex-Timestamp"), body) && r.Header.Get("X-Custom-Header") == "val-1"
		perCallMu.Unlock()
		_, _ = w.Write([]byte("received"))
		select {
		case perCallDone <- struct{}{}:
		default:
		}
	}))
	defer perCallSrv.Close()

	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if subHits.Add(1) == 1 {
			http.Error(w, "temporary unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		select {
		case subDone <- struct{}{}:
		default:
		}
	}))
	defer subSrv.Close()

	subSecret := "sub-sec"
	if _, err := svc.UpsertWebhook(context.Background(), "default", domain.UpsertWebhookRequest{Name: "Tenant Audit Hook", TaskName: "*", URL: subSrv.URL, Secret: &subSecret, Events: []string{domain.WebhookEventCompleted}}); err != nil {
		t.Fatalf("UpsertWebhook: %v", err)
	}
	res, err := svc.InvokeTask(context.Background(), "default", "agent-cb", domain.InvokeRequest{Message: "generate summary", Async: true, CallbackURL: perCallSrv.URL, CallbackSecret: "per-call-sec", CallbackHeaders: map[string]string{"X-Custom-Header": "val-1"}})
	if err != nil || res.Status != "running" || res.RunID == "" || res.CallbackURL != perCallSrv.URL {
		t.Fatalf("InvokeTask async: %+v err=%v", res, err)
	}
	dm := <-sess.Downlink
	svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{Atespace: "default", Task: "agent-cb", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventDelta, Content: "ALL_DONE_CB"})
	svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{Atespace: "default", Task: "agent-cb", ReqID: dm.ReqID, SessionID: dm.SessionID, Type: protocol.EventDone})

	for _, ch := range []chan struct{}{perCallDone, subDone} {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("webhook timeout")
		}
	}
	perCallMu.Lock()
	ok := perCallSigOK && perCallPayload.Event == domain.WebhookEventCompleted && perCallPayload.Content == "ALL_DONE_CB" && perCallPayload.RunID == res.RunID
	perCallMu.Unlock()
	if !ok || subHits.Load() != 2 {
		t.Fatalf("callback/retry check failed: ok=%v hits=%d", ok, subHits.Load())
	}
	for dl := time.Now().Add(2 * time.Second); time.Now().Before(dl); time.Sleep(2 * time.Millisecond) {
		if dlvs, _ := meta.ListWebhookDeliveries(context.Background(), "default", res.RunID, 10); len(dlvs) >= 2 {
			return
		}
	}
	t.Fatalf("expected 2 persisted webhook deliveries for run %s", res.RunID)
}
