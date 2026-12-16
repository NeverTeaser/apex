package sdk

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientHeadersInvokeStreamAndObservability(t *testing.T) {
	var lastAuth, lastTenant, lastEndUser, lastTrace string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth, lastTenant, lastEndUser, lastTrace = r.Header.Get("Authorization"), r.Header.Get("X-Tenant-Id"), r.Header.Get("X-End-User-Id"), r.Header.Get("X-Trace-Id")
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /healthz":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "GET /rpc/v1/openapi.json":
			_, _ = w.Write([]byte(`{"openapi":"3.1.0"}`))
		case "POST /rpc/v1/agent.invoke":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"task":"coder","run_id":"req-1","trace_id":"trc-9","status":"completed","session_id":"chat-1","end_user_id":"alice","content":"done"}}`))
		case "POST /rpc/v1/agent.invokeStream":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(": ping\n\nevent: run_started\ndata: {\"run_id\":\"req-2\",\"session_id\":\"chat-1\"}\n\nevent: delta\ndata: {\"type\":\"delta\",\"content\":\"hello \"}\n\nevent: delta\ndata: {\"type\":\"delta\",\"content\":\"world\"}\n\nevent: done\ndata: {\"type\":\"done\"}\n\n"))
		case "POST /rpc/v1/run.stats":
			raw, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(raw), `"end_user_id":"alice"`) || !strings.Contains(string(raw), `"range":"7d"`) {
				http.Error(w, `{"ok":false,"error":{"code":"invalid_argument","message":"bad stats query"}}`, 400)
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"data":{"range":"7d","end_user_id":"alice","total_runs":5,"total_tokens":1200,"estimated_cost":0.02}}`))
		case "POST /rpc/v1/run.lifecycle":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"starts":2,"ready":2,"sessions":4,"events":[]}}`))
		case "POST /rpc/v1/approval.list":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"approvals":[{"id":"apr-1","run_id":"req-1","atespace":"team-a","task_name":"coder","tool_name":"run_shell","status":"pending"}]}}`))
		case "POST /rpc/v1/approval.decide":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"apr-1","run_id":"req-1","atespace":"team-a","task_name":"coder","tool_name":"run_shell","status":"approved","decision_reason":"ok"}}`))
		case "GET /rpc/v1/files/artifacts/download":
			w.Header().Set("Content-Type", "text/markdown")
			w.Header().Set("Content-Disposition", `attachment; filename="report.md"`)
			_, _ = w.Write([]byte("# Report"))
		case "POST /rpc/v1/agent.get":
			w.Header().Set("X-Request-ID", "req-err-1")
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"not_found","message":"task not found"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, ctx := New(srv.URL, WithAPIKey("axk_secret"), WithTenant("team-a"), WithEndUser("default-user")), context.Background()
	if err := c.Health(ctx); err != nil {
		t.Fatalf("Health: %v", err)
	}
	if spec, err := c.OpenAPIYAML(ctx); err != nil || !strings.Contains(string(spec), "3.1.0") {
		t.Fatalf("OpenAPIYAML: %q %v", spec, err)
	}
	res, err := c.InvokeTask(ctx, "coder", InvokeRequest{Message: "hi", SessionID: "chat-1"}, ForEndUser("alice"), WithCallTraceID("trc-9"))
	if err != nil || lastAuth != "Bearer axk_secret" || lastTenant != "team-a" || lastEndUser != "alice" || lastTrace != "trc-9" || res.Content != "done" || res.EndUserID != "alice" {
		t.Fatalf("InvokeTask: res=%+v err=%v hdr=(%q,%q,%q,%q)", res, err, lastAuth, lastTenant, lastEndUser, lastTrace)
	}
	var streamed strings.Builder
	var runStartedID string
	err = c.ChatTaskStream(ctx, "coder", ChatRequest{Message: "hi"}, func(ev StreamEvent) error {
		if ev.Event == "run_started" {
			runStartedID = ev.RunID
		} else if ev.Event == "delta" {
			streamed.WriteString(ev.Content)
		}
		return nil
	}, ForEndUser("alice"))
	if err != nil || runStartedID != "req-2" || streamed.String() != "hello world" {
		t.Fatalf("SSE: err=%v run=%q text=%q", err, runStartedID, streamed.String())
	}
	if stats, err := c.GetRunStats(ctx, RunStatsQuery{EndUserID: "alice", Range: "7d"}); err != nil || stats.TotalRuns != 5 || stats.EndUserID != "alice" {
		t.Fatalf("GetRunStats: %+v %v", stats, err)
	}
	if lc, err := c.GetLifecycle(ctx, LifecycleQuery{Task: "coder", Range: "7d"}); err != nil || lc.Starts != 2 || lc.Sessions != 4 {
		t.Fatalf("GetLifecycle: %+v %v", lc, err)
	}
	if aps, err := c.ListApprovals(ctx, ListApprovalsQuery{Status: "pending"}); err != nil || len(aps) != 1 || aps[0].ID != "apr-1" {
		t.Fatalf("ListApprovals: %+v %v", aps, err)
	}
	if dec, err := c.DecideApproval(ctx, "apr-1", true, "ok"); err != nil || dec.Status != "approved" || dec.DecisionReason != "ok" {
		t.Fatalf("DecideApproval: %+v %v", dec, err)
	}
	rc, ct, fn, err := c.DownloadArtifact(ctx, "default/coder/report.md")
	if err != nil {
		t.Fatalf("DownloadArtifact: %v", err)
	}
	rawArt, _ := io.ReadAll(rc)
	_ = rc.Close()
	if ct != "text/markdown" || fn != "report.md" || string(rawArt) != "# Report" {
		t.Fatalf("artifact: %q %q %q", ct, fn, rawArt)
	}
	var apiErr *APIError
	if _, err := c.GetTask(ctx, "missing"); !errors.As(err, &apiErr) || apiErr.StatusCode != 404 || apiErr.RequestID != "req-err-1" {
		t.Fatalf("expected APIError 404, got %v", err)
	}
}

func TestVerifyWebhookSignature(t *testing.T) {
	secret, ts, body := "whsec_test123", "1734000000", []byte(`{"event":"run.completed","run_id":"req-1"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !VerifyWebhookSignature(secret, ts, body, sig) || VerifyWebhookSignature(secret, ts, body, "sha256=deadbeef") || VerifyWebhookSignature("", ts, body, sig) {
		t.Fatal("VerifyWebhookSignature checks failed")
	}
}
