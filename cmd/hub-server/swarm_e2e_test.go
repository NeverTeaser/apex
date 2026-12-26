//go:build e2e

package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

type rpcE2EClient struct {
	t       *testing.T
	baseURL string
	http    *http.Client
	defMod  string
}

func newRPCE2EClient(t *testing.T) *rpcE2EClient {
	t.Helper()
	pass := os.Getenv("APEX_E2E_PASSWORD")
	if pass == "" {
		t.Skip("APEX_E2E_PASSWORD is required to run live E2E tests")
	}
	jar, _ := cookiejar.New(nil)
	c := &rpcE2EClient{
		t:       t,
		baseURL: cmp.Or(strings.TrimRight(strings.TrimSpace(os.Getenv("APEX_E2E_URL")), "/"), "http://127.0.0.1:30080"),
		http:    &http.Client{Jar: jar, Timeout: 120 * time.Second},
	}
	c.mustRPC("auth.login", M{
		"username": cmp.Or(strings.TrimSpace(os.Getenv("APEX_E2E_USER")), "admin"),
		"password": pass,
	}, nil)

	var modResp struct {
		Models []struct {
			ID        string `json:"id"`
			IsDefault bool   `json:"is_default"`
		} `json:"models"`
	}
	c.mustRPC("model.list", M{}, &modResp)
	if len(modResp.Models) > 0 {
		c.defMod = modResp.Models[0].ID
		for _, m := range modResp.Models {
			if m.IsDefault {
				c.defMod = m.ID
				break
			}
		}
	}
	return c
}

func (c *rpcE2EClient) callRPC(method string, payload any) (int, []byte) {
	c.t.Helper()
	raw, _ := json.Marshal(cmp.Or(payload, any(M{})))
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/rpc/v1/"+method, bytes.NewReader(raw))
	if err != nil {
		c.t.Fatalf("new rpc req %s: %v", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("rpc %s: %v", method, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

func (c *rpcE2EClient) mustRPC(method string, payload any, dst any) []byte {
	c.t.Helper()
	code, body := c.callRPC(method, payload)
	var env struct {
		OK    bool            `json:"ok"`
		Data  json.RawMessage `json:"data"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &env) != nil || !env.OK {
		c.t.Fatalf("rpc %s failed: HTTP %d body=%s", method, code, string(body))
	}
	if dst != nil && len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, dst); err != nil {
			c.t.Fatalf("rpc %s decode data: %v raw=%s", method, err, string(env.Data))
		}
	}
	return env.Data
}

func TestE2E_SwarmMultiAgentLiveCollaboration(t *testing.T) {
	c := newRPCE2EClient(t)
	suf := uniqueSuffix()
	teamID := "e2e-swarm-" + suf
	sessionID := "sess-sw-" + suf

	// 1. Create a builtin-react Agent Team with a Preset Expert Roster (zero cold-start Harness coordinator + workers).
	var team domain.AgentTeam
	c.mustRPC("team.create", M{
		"id":                teamID,
		"name":              "E2E Swarm Team " + suf,
		"leader_runner":     "builtin-react",
		"model_config_id":   c.defMod,
		"allowed_templates": []string{"builtin-react"},
		"roster": []M{
			{
				"name":          "alpha",
				"title":         "计算专家 A",
				"description":   "负责精确乘法计算并向协调者汇报",
				"system_prompt": "你是精确计算专家 alpha，算完立即用 swarm_post 向 @coordinator 汇报 [done]。",
				"runner":        "builtin-react",
				"auto_join":     true,
			},
			{
				"name":          "beta",
				"title":         "计算专家 B",
				"description":   "负责精确乘法计算并向协调者汇报",
				"system_prompt": "你是精确计算专家 beta，算完立即用 swarm_post 向 @coordinator 汇报 [done]。",
				"runner":        "builtin-react",
				"auto_join":     true,
			},
		},
		"max_subagents": 4,
		"max_calls":     12,
	}, &team)
	t.Cleanup(func() {
		_, _ = c.callRPC("team.delete", M{"team_id": teamID})
	})
	if len(team.Roster) != 2 {
		t.Fatalf("expected 2 preset roster experts persisted on team.create, got %+v", team.Roster)
	}
	var updatedTeam domain.AgentTeam
	c.mustRPC("team.update", M{
		"team_id": teamID,
		"roster":  team.Roster,
	}, &updatedTeam)
	if len(updatedTeam.Roster) != 2 || !updatedTeam.Roster[0].AutoJoin {
		t.Fatalf("expected team.update roster round-trip, got %+v", updatedTeam.Roster)
	}

	// 2. Start a Swarm session with a multi-byte UTF-8 goal crossing byte 80 (regression check for clipStr).
	var startRes struct {
		SwarmID   string               `json:"swarm_id"`
		SessionID string               `json:"session_id"`
		Post      domain.SwarmPost     `json:"post"`
		Snapshot  domain.SwarmSnapshot `json:"snapshot"`
	}
	goal := strings.Join([]string{
		"我们要发布「Apex Agent Hub · Swarm 多智能体蜂群」版本并验证预置专家名册并行协作与中文标题安全截断：",
		"1. 先调用 swarm_title 将标题设为 \"E2E Swarm Demo\"；",
		"2. 调用 swarm_plan 设定目标与 2 个子任务（alpha 和 beta）；",
		"3. 并行调用 swarm_add 召唤预置专家名册中的两个 Worker：",
		"   - alpha：计算 17 * 23 的精确值，并用 swarm_post 向 @coordinator 汇报 \"@coordinator [done] alpha=391\"；",
		"   - beta：计算 19 * 29 的精确值，并用 swarm_post 向 @coordinator 汇报 \"@coordinator [done] beta=551\"；",
		"4. 添加完 Worker 后立即结束本轮回合等待它们回报；",
		"5. 收到 alpha 和 beta 两个 [done] 后，将两者相加（391+551=942），并调用 swarm_post 发布无前置 @ 的 \"[done] 汇总结果：alpha=391, beta=551, total=942\"。",
	}, "\n")
	c.mustRPC("swarm.start", M{
		"team_id":    teamID,
		"session_id": sessionID,
		"goal":       goal,
	}, &startRes)
	if startRes.SwarmID == "" {
		t.Fatalf("expected non-empty swarm_id, got %+v", startRes)
	}
	swID := startRes.SwarmID
	t.Logf("started live swarm id=%s team=%s session=%s", swID, teamID, sessionID)

	// 3. Poll swarm.get with ETag until Swarm finishes (all workers report & coordinator posts [done]).
	var lastSnap domain.SwarmSnapshot
	etag := ""
	sawUnchanged := false
	deadline := time.Now().Add(180 * time.Second)
	for time.Now().Before(deadline) {
		var snap domain.SwarmSnapshot
		c.mustRPC("swarm.get", M{"swarm_id": swID, "etag": etag}, &snap)
		if snap.Unchanged {
			sawUnchanged = true
			time.Sleep(1500 * time.Millisecond)
			continue
		}
		etag = snap.ETag
		lastSnap = snap
		if snap.Swarm != nil {
			t.Logf("swarm %s: title=%q members=%d posts=%d counts=%v done=%v",
				swID, snap.Swarm.Title, len(snap.Members), len(snap.Posts), snap.Swarm.Counts, snap.Swarm.Done != nil)
			if snap.Swarm.Done != nil && snap.Swarm.Counts["working"] == 0 && snap.Swarm.Counts["starting"] == 0 {
				break
			}
		}
		time.Sleep(1500 * time.Millisecond)
	}
	if lastSnap.Swarm == nil || lastSnap.Swarm.Done == nil {
		b, _ := json.MarshalIndent(lastSnap, "", "  ")
		t.Fatalf("swarm %s did not finish in time; last snapshot:\n%s", swID, string(b))
	}

	// Verify ETag conditional polling returns unchanged=true once settled.
	if !sawUnchanged {
		var probe domain.SwarmSnapshot
		c.mustRPC("swarm.get", M{"swarm_id": swID, "etag": lastSnap.ETag}, &probe)
		if !probe.Unchanged {
			t.Fatalf("expected ETag probe unchanged=true, got %+v", probe)
		}
	}

	// Verify workers were spawned, edges recorded, and final summary contains 942.
	workerCount := 0
	for _, m := range lastSnap.Members {
		if m.Role == "worker" {
			workerCount++
		}
	}
	if workerCount < 2 {
		t.Fatalf("expected >= 2 workers spawned by coordinator, got %d (%+v)", workerCount, lastSnap.Members)
	}
	if len(lastSnap.Edges) == 0 {
		t.Fatalf("expected non-empty mention graph edges")
	}
	if !strings.Contains(lastSnap.Swarm.Done.Summary, "942") {
		t.Fatalf("expected final summary to contain 942, got: %q", lastSnap.Swarm.Done.Summary)
	}
	t.Logf("swarm %s completed! workers=%d posts=%d edges=%d summary=%q",
		swID, workerCount, len(lastSnap.Posts), len(lastSnap.Edges), lastSnap.Swarm.Done.Summary)

	// 4. Verify swarm.list, team.sessions, team.listBoard, swarm.channel, swarm.post, swarm.end work live.
	var listRes struct {
		Swarms []domain.SwarmInfo `json:"swarms"`
	}
	c.mustRPC("swarm.list", M{"team_id": teamID}, &listRes)
	found := false
	for _, item := range listRes.Swarms {
		if item.ID == swID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("swarm %s not found in swarm.list: %+v", swID, listRes.Swarms)
	}

	var chRes struct {
		Channels []domain.SwarmChannel `json:"channels"`
	}
	c.mustRPC("swarm.channel", M{"swarm_id": swID, "action": "create", "name": "qa"}, &chRes)
	hasQA := false
	for _, ch := range chRes.Channels {
		if ch.Name == "qa" {
			hasQA = true
		}
	}
	if !hasQA {
		t.Fatalf("expected channel #qa created, got %+v", chRes.Channels)
	}

	var sessRes struct {
		Sessions []domain.TeamSessionSummary `json:"sessions"`
	}
	c.mustRPC("team.sessions", M{"team_id": teamID}, &sessRes)
	if len(sessRes.Sessions) == 0 {
		t.Fatalf("expected team.sessions to include swarm session %s", sessionID)
	}

	var boardRes struct {
		Messages []domain.TeamBoardMessage `json:"messages"`
	}
	c.mustRPC("team.listBoard", M{"team_id": teamID, "session_id": sessionID, "limit": 50}, &boardRes)
	if len(boardRes.Messages) == 0 {
		t.Fatalf("expected team.listBoard to return projected swarm posts")
	}

	// 5. Verify chat-first member transcripts & full call trajectories for coordinator & workers,
	// and verify global session.list does NOT leak internal sub-agent worker sessions.
	var globalSessions struct {
		Sessions []domain.GlobalSessionSummary `json:"sessions"`
	}
	c.mustRPC("session.list", M{"limit": 100}, &globalSessions)
	for _, s := range globalSessions.Sessions {
		if strings.HasPrefix(s.TaskName, "sub-") || strings.HasPrefix(s.SessionID, "sw-") {
			t.Fatalf("sub-agent internal session leaked into global session.list: %s/%s", s.TaskName, s.SessionID)
		}
	}

	for _, m := range lastSnap.Members {
		var msgRes struct {
			Messages []domain.TranscriptMessage `json:"messages"`
		}
		c.mustRPC("session.messages", M{"task": m.TaskName, "session_id": m.SessionID}, &msgRes)
		if len(msgRes.Messages) < 2 {
			t.Fatalf("expected persisted transcript (>=2 messages) for member @%s (%s/%s), got %d",
				m.Name, m.TaskName, m.SessionID, len(msgRes.Messages))
		}
		var traj domain.SessionTrajectory
		c.mustRPC("session.trajectory", M{"task": m.TaskName, "session_id": m.SessionID, "limit": 50}, &traj)
		if traj.TotalRuns < 1 || len(traj.Runs) < 1 {
			t.Fatalf("expected non-empty trajectory for member @%s (%s/%s), got %+v",
				m.Name, m.TaskName, m.SessionID, traj)
		}
		t.Logf("member @%s OK: transcript=%d msgs, trajectory=%d runs / %d tools (%s/%s)",
			m.Name, len(msgRes.Messages), traj.TotalRuns, traj.ToolCallCount, m.TaskName, m.SessionID)
	}
}
