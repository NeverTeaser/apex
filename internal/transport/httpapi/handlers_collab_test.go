package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestCollabSmartAgentTeamCRUDAndInternalEndpoints(t *testing.T) {
	env := newStudioTestEnv(t)
	env.store.Agents["agt-lead"] = domain.SmartAgent{ID: "agt-lead", Atespace: "default", Name: "总控统筹", Description: "拆分并验收任务", Visibility: "tenant", TargetTask: "shared-runtime"}
	env.store.Agents["agt-spec"] = domain.SmartAgent{ID: "agt-spec", Atespace: "default", Name: "后端专家", Description: "负责 Go 开发与测试", Visibility: "tenant", TargetTask: "shared-runtime"}

	rec := env.doJSON(http.MethodPost, "/rpc/v1/team.create", env.adminKey, "", map[string]any{"id": "smart-squad", "name": "研发协同组", "mode": "smart_agent", "leader_agent_id": "agt-lead", "member_agent_ids": []string{"agt-spec"}})
	var teamEnv struct {
		OK   bool             `json:"ok"`
		Data domain.AgentTeam `json:"data"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &teamEnv) != nil || !teamEnv.OK || teamEnv.Data.Mode != "smart_agent" || teamEnv.Data.LeaderAgentID != "agt-lead" || len(teamEnv.Data.MemberAgentIDs) != 1 || teamEnv.Data.MemberAgentIDs[0] != "agt-spec" {
		t.Fatalf("create team: %d %s", rec.Code, rec.Body.String())
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/team.list", env.adminKey, "", map[string]any{}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "smart-squad") {
		t.Fatalf("list teams: %d", r.Code)
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/team.postBoard", env.adminKey, "", map[string]any{"team_id": "smart-squad", "from": "总控统筹", "to": "后端专家", "kind": "note", "content": "请先补充单测"}); r.Code != http.StatusOK {
		t.Fatalf("post board: %d", r.Code)
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/team.listBoard", env.adminKey, "", map[string]any{"team_id": "smart-squad", "limit": 10}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "请先补充单测") {
		t.Fatalf("get board: %d", r.Code)
	}
	rec = env.doJSON(http.MethodGet, "/internal/bridge/profile?id=agt-lead&team_id=smart-squad", "", env.bridgeTok, nil)
	var prof protocol.BridgeRuntimeProfile
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &prof) != nil || prof.TeamID != "smart-squad" || len(prof.CallableAgents) != 1 || prof.CallableAgents[0].AgentID != "agt-spec" {
		t.Fatalf("team profile: %d %+v", rec.Code, prof)
	}
	for _, tc := range [][2]string{
		{http.MethodGet, "/internal/collab/agents"}, {http.MethodPost, "/internal/collab/call"},
		{http.MethodGet, "/internal/collab/board"}, {http.MethodPost, "/internal/collab/board"},
		{http.MethodGet, "/internal/collab/runs/run-1"}, {http.MethodGet, "/internal/bridge/artifact?key=a"},
	} {
		if r := env.doJSON(tc[0], tc[1], "", "invalid-tok", nil); r.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s want 401 got %d", tc[0], tc[1], r.Code)
		}
	}
	if r := env.doJSON(http.MethodGet, "/internal/collab/agents?atespace=default&team=smart-squad&caller_agent=agt-lead", "", env.bridgeTok, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"kind":"smart_agent"`) || !strings.Contains(r.Body.String(), `"agt-spec"`) || strings.Contains(r.Body.String(), `"agt-lead"`) {
		t.Fatalf("collab agents: %d %s", r.Code, r.Body.String())
	}
	for _, bad := range []map[string]any{
		{"caller_agent_id": "agt-lead", "target_agent_id": "agt-lead", "team_id": "smart-squad", "prompt": "self"},
		{"caller_agent_id": "agt-lead", "target_agent_id": "agt-spec", "team_id": "smart-squad", "call_depth": 3, "prompt": "deep"},
	} {
		if r := env.doJSON(http.MethodPost, "/internal/collab/call", "", env.bridgeTok, bad); r.Code != http.StatusBadRequest {
			t.Fatalf("want 400 got %d", r.Code)
		}
	}
	if r := env.doJSON(http.MethodPost, "/internal/collab/board", "", env.bridgeTok, map[string]any{"team_id": "smart-squad", "from": "后端专家", "to": "all", "kind": "note", "content": "单测已完成", "artifacts": []string{"tasks/default/sub/outputs/report.md"}}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"filename":"report.md"`) {
		t.Fatalf("internal post board with string artifacts: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodGet, "/internal/collab/board?team=smart-squad&limit=5", "", env.bridgeTok, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "单测已完成") {
		t.Fatalf("internal get board: %d", r.Code)
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/team.delete", env.adminKey, "", map[string]any{"team_id": "smart-squad"}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"deleted":true`) {
		t.Fatalf("delete team: %d", r.Code)
	}
}
