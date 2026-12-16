package apexclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRPCClientForwardsAPIKeyAndEndUserID(t *testing.T) {
	var gotAuth, gotTenant, gotEU, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotTenant = r.Header.Get("X-Tenant-Id")
		gotEU = r.Header.Get("X-End-User-Id")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/rpc/v1/agent.list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"tasks": []map[string]any{{
						"metadata": map[string]any{"name": "demo-bot"},
						"bridge":   map[string]any{"online": true, "runner": "builtin-react"},
					}},
				},
			})
		case "/rpc/v1/run.list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"runs":  []map[string]any{{"id": "run-1", "task_name": "demo-bot", "session_id": "s1", "status": "completed", "created_at": "2026-01-01T00:00:00Z"}},
					"total": 1,
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(srv.URL, "kak_test_key", "default")
	auth := ForwardAuth{EndUserID: "zhangsan", TenantID: "default"}
	list, st, err := cli.ListAssistants(context.Background(), auth, false)
	if err != nil || st != 200 || len(list) != 1 || list[0].ID != "demo-bot" || !list[0].Online {
		t.Fatalf("ListAssistants failed: st=%d err=%v list=%+v", st, err, list)
	}
	if gotAuth != "Bearer kak_test_key" || gotTenant != "default" || gotEU != "zhangsan" || gotPath != "/rpc/v1/agent.list" {
		t.Fatalf("unexpected forwarded headers: auth=%q tenant=%q eu=%q path=%q", gotAuth, gotTenant, gotEU, gotPath)
	}

	runs, st, err := cli.ListRuns(context.Background(), auth, PortalRunFilter{AssistantID: "demo-bot", Limit: 10})
	if err != nil || st != 200 || len(runs.Runs) != 1 || runs.Runs[0].AssistantID != "demo-bot" {
		t.Fatalf("ListRuns failed: st=%d err=%v runs=%+v", st, err, runs)
	}
}
