package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/a2a"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func setupA2ATestServer(t *testing.T) (http.Handler, *service.HubService, *service.SessionHub) {
	t.Helper()
	ax, meta, hub := testutil.NewMemAX(), testutil.NewMemMeta(), service.NewSessionHub()
	ax.Tasks["team-a/code-reviewer"] = map[string]any{"metadata": map[string]any{"name": "code-reviewer", "atespace": "team-a", "labels": map[string]any{"runner": "omp"}}, "spec": map[string]any{"goal": map[string]any{"text": "Automated code review specialist"}, "workspace": map[string]any{"name": "ws-review"}}}
	ax.Tasks["team-a/other-agent"] = map[string]any{"metadata": map[string]any{"name": "other-agent", "atespace": "team-a", "labels": map[string]any{"runner": "pi"}}}
	meta.Tenants["team-a"], meta.Tenants["team-b"] = domain.Tenant{ID: "team-a", Slug: "team-a"}, domain.Tenant{ID: "team-b", Slug: "team-b"}
	meta.Users["u-caller"] = domain.User{ID: "u-caller", Username: "caller", Role: "member"}
	meta.Members["team-a:u-caller"] = domain.TenantMember{TenantID: "team-a", UserID: "u-caller", Role: "caller"}
	meta.AddKey("kak_team_a_reviewer_001", domain.APIKey{ID: "key-1", UserID: "u-caller", TenantID: "team-a", Scopes: []string{"invoke"}, AllowedAgents: []string{"code-reviewer"}})
	svc := service.NewHubService(config.Config{DefaultAtespace: "default", BrandName: "Apex"}, ax, nil, nil, hub, nil, "# Spec").WithMetadataStore(meta)
	return NewServer(svc, nil, nil).Handler(), svc, hub
}

func TestA2AAgentCardAndAuthIsolation(t *testing.T) {
	h, _, _ := setupA2ATestServer(t)
	for _, tc := range []struct {
		url, auth string
		want      int
	}{
		{"/platform/a2a/team-a/code-reviewer/.well-known/agent-card.json", "", 401},
		{"/platform/a2a/team-b/code-reviewer/.well-known/agent-card.json", "Bearer kak_team_a_reviewer_001", 403},
		{"/platform/a2a/team-a/other-agent/.well-known/agent-card.json", "Bearer kak_team_a_reviewer_001", 403},
	} {
		req, rec := httptest.NewRequest("GET", tc.url, nil), httptest.NewRecorder()
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s want %d got %d", tc.url, tc.want, rec.Code)
		}
	}
	req, rec := httptest.NewRequest("GET", "http://apex.example.test/platform/a2a/team-a/code-reviewer/.well-known/agent-card.json", nil), httptest.NewRecorder()
	req.Header.Set("Authorization", "Bearer kak_team_a_reviewer_001")
	h.ServeHTTP(rec, req)
	var card a2a.AgentCard
	if rec.Code != 200 || rec.Header().Get(a2a.HeaderVersion) != a2a.ProtocolVersion || json.Unmarshal(rec.Body.Bytes(), &card) != nil || card.Name != "code-reviewer" || !card.Capabilities.Streaming || len(card.SupportedInterfaces) != 1 || card.SupportedInterfaces[0].URL != "http://apex.example.test/platform/a2a/team-a/code-reviewer" || card.SupportedInterfaces[0].ProtocolBinding != "JSONRPC" || card.SupportedInterfaces[0].ProtocolVersion != "1.0" {
		t.Fatalf("card=%+v code=%d", card, rec.Code)
	}
}

func TestA2ARPCGetTaskNotFoundAndSendMessageAndCancel(t *testing.T) {
	h, svc, hub := setupA2ATestServer(t)
	sess, cleanup := hub.RegisterBridge("team-a", "code-reviewer", "omp")
	defer cleanup()
	postRPC := func(body string, hdrs map[string]string) *httptest.ResponseRecorder {
		req, rec := httptest.NewRequest("POST", "http://apex.example.test/platform/a2a/team-a/code-reviewer", strings.NewReader(body)), httptest.NewRecorder()
		req.Header.Set("Authorization", "Bearer kak_team_a_reviewer_001")
		req.Header.Set("Content-Type", "application/json")
		for k, v := range hdrs {
			req.Header.Set(k, v)
		}
		h.ServeHTTP(rec, req)
		return rec
	}
	var rpcErr, hopResp, cancelAgain a2a.JSONRPCResponse
	if rec := postRPC(`{"jsonrpc":"2.0","id":1,"method":"GetTask","params":{"id":"nonexistent-health-probe"}}`, nil); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &rpcErr) != nil || rpcErr.Error == nil || rpcErr.Error.Code != a2a.CodeTaskNotFound {
		t.Fatalf("want -32001, got %+v", rpcErr)
	}
	_ = json.Unmarshal(postRPC(`{"jsonrpc":"2.0","id":9,"method":"GetTask","params":{"id":"x"}}`, map[string]string{a2a.HeaderHop: "3"}).Body.Bytes(), &hopResp)
	if hopResp.Error == nil || !strings.Contains(hopResp.Error.Message, "hop limit") {
		t.Fatalf("want hop limit, got %+v", hopResp)
	}
	go func() {
		msg := <-sess.Downlink
		svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{Atespace: "team-a", Task: "code-reviewer", ReqID: msg.ReqID, SessionID: msg.SessionID, Type: protocol.EventDelta, Content: "LGTM: no issues found."})
		svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{Atespace: "team-a", Task: "code-reviewer", ReqID: msg.ReqID, SessionID: msg.SessionID, Type: protocol.EventArtifact, Artifact: &protocol.ArtifactInfo{Key: "team-a/code-reviewer/report.md", Filename: "report.md", ContentType: "text/markdown", Size: 128, DownloadPath: "rpc/v1/files/artifacts/download?key=team-a/code-reviewer/report.md"}})
		svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{Atespace: "team-a", Task: "code-reviewer", ReqID: msg.ReqID, SessionID: msg.SessionID, Type: protocol.EventDone})
	}()
	var sendResp, asyncResp struct {
		Result a2a.SendMessageResponse `json:"result"`
		Error  *a2a.JSONRPCError       `json:"error"`
	}
	rec := postRPC(`{"jsonrpc":"2.0","id":2,"method":"SendMessage","params":{"message":{"messageId":"m-1","contextId":"conv-42","role":"ROLE_USER","parts":[{"text":"review PR #12"}]}}}`, nil)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &sendResp) != nil || sendResp.Error != nil || sendResp.Result.Task == nil || sendResp.Result.Task.Status.State != a2a.TaskStateCompleted || sendResp.Result.Task.ContextID != "conv-42" || len(sendResp.Result.Task.Artifacts) != 2 || sendResp.Result.Task.Artifacts[1].Parts[0].URL != "http://apex.example.test/platform/rpc/v1/files/artifacts/download?key=team-a/code-reviewer/report.md" {
		t.Fatalf("SendMessage=%+v", sendResp)
	}
	rec = postRPC(`{"jsonrpc":"2.0","id":3,"method":"SendMessage","params":{"message":{"messageId":"m-2","contextId":"conv-99","role":"ROLE_USER","parts":[{"text":"long running task"}]},"configuration":{"returnImmediately":true}}}`, nil)
	if json.Unmarshal(rec.Body.Bytes(), &asyncResp) != nil || asyncResp.Error != nil || asyncResp.Result.Task == nil || asyncResp.Result.Task.Status.State != a2a.TaskStateWorking {
		t.Fatalf("async SendMessage: %s", rec.Body.String())
	}
	asyncID := asyncResp.Result.Task.ID
	if dm := <-sess.Downlink; dm.Type != protocol.DownlinkUserMsg || dm.ReqID != asyncID {
		t.Fatalf("downlink=%+v", dm)
	}
	var cancelResp struct {
		Result a2a.Task          `json:"result"`
		Error  *a2a.JSONRPCError `json:"error"`
	}
	if rec := postRPC(fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"CancelTask","params":{"id":%q}}`, asyncID), nil); json.Unmarshal(rec.Body.Bytes(), &cancelResp) != nil || cancelResp.Error != nil || cancelResp.Result.Status.State != a2a.TaskStateCanceled {
		t.Fatalf("CancelTask: %s", rec.Body.String())
	}
	select {
	case cm := <-sess.Downlink:
		if cm.Type != protocol.DownlinkCancel || cm.ReqID != asyncID {
			t.Fatalf("cancel msg=%+v", cm)
		}
	case <-time.After(time.Second):
		t.Fatal("missing DownlinkCancel")
	}
	_ = json.Unmarshal(postRPC(fmt.Sprintf(`{"jsonrpc":"2.0","id":5,"method":"CancelTask","params":{"id":%q}}`, asyncID), nil).Body.Bytes(), &cancelAgain)
	if cancelAgain.Error == nil || cancelAgain.Error.Code != a2a.CodeTaskNotCancelable {
		t.Fatalf("want -32002, got %+v", cancelAgain)
	}
}

func TestA2AStreamingAndSubscribe(t *testing.T) {
	h, svc, hub := setupA2ATestServer(t)
	sess, cleanup := hub.RegisterBridge("team-a", "code-reviewer", "omp")
	defer cleanup()
	ts := httptest.NewServer(h)
	defer ts.Close()
	go func() {
		msg := <-sess.Downlink
		time.Sleep(10 * time.Millisecond)
		for _, ev := range []protocol.BridgeEvent{
			{Atespace: "team-a", Task: "code-reviewer", ReqID: msg.ReqID, SessionID: msg.SessionID, Type: protocol.EventDelta, Content: "chunk-1 "},
			{Atespace: "team-a", Task: "code-reviewer", ReqID: msg.ReqID, SessionID: msg.SessionID, Type: protocol.EventDelta, Content: "chunk-2"},
			{Atespace: "team-a", Task: "code-reviewer", ReqID: msg.ReqID, SessionID: msg.SessionID, Type: protocol.EventDone},
		} {
			svc.RecordBridgeEvent(context.Background(), ev)
		}
	}()
	doPost := func(body string) *http.Response {
		req, _ := http.NewRequest("POST", ts.URL+"/a2a/team-a/code-reviewer", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer kak_team_a_reviewer_001")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := doPost(`{"jsonrpc":"2.0","id":"stream-1","method":"SendStreamingMessage","params":{"message":{"messageId":"m-s1","contextId":"conv-stream","role":"ROLE_USER","parts":[{"text":"stream please"}]}}}`)
	defer resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("ct=%s", resp.Header.Get("Content-Type"))
	}
	var frames []a2a.StreamResponse
	var taskID string
	for sc := bufio.NewScanner(resp.Body); sc.Scan(); {
		if data, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "data:"); ok {
			var env struct{ Result a2a.StreamResponse }
			if err := json.Unmarshal([]byte(strings.TrimSpace(data)), &env); err != nil {
				t.Fatal(err)
			}
			if env.Result.Task != nil {
				taskID = env.Result.Task.ID
			}
			frames = append(frames, env.Result)
		}
	}
	if len(frames) < 4 || taskID == "" || frames[len(frames)-1].StatusUpdate == nil || frames[len(frames)-1].StatusUpdate.Status.State != a2a.TaskStateCompleted {
		t.Fatalf("frames=%d taskID=%q", len(frames), taskID)
	}
	subResp := doPost(fmt.Sprintf(`{"jsonrpc":"2.0","id":"sub-1","method":"SubscribeToTask","params":{"id":%q}}`, taskID))
	defer subResp.Body.Close()
	gotCompleted := false
	for sc := bufio.NewScanner(subResp.Body); sc.Scan(); {
		l := sc.Text()
		gotCompleted = gotCompleted || (strings.Contains(l, a2a.TaskStateCompleted) && strings.Contains(l, taskID))
	}
	if !gotCompleted {
		t.Fatalf("expected completed snapshot for %s", taskID)
	}
}
