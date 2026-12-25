package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestCollabTeamCRUDAndInternalEndpoints(t *testing.T) {
	env := newStudioTestEnv(t)

	rec := env.doJSON(http.MethodPost, "/rpc/v1/team.create", env.adminKey, "", map[string]any{"id": "eng-squad", "name": "研发协同组", "leader_runner": "builtin-react", "allowed_templates": []string{"omp"}})
	var teamEnv struct {
		OK   bool             `json:"ok"`
		Data domain.AgentTeam `json:"data"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &teamEnv) != nil || !teamEnv.OK || teamEnv.Data.ID != "eng-squad" || teamEnv.Data.LeaderTask == "" || len(teamEnv.Data.AllowedTemplates) != 1 || teamEnv.Data.AllowedTemplates[0] != "omp" {
		t.Fatalf("create team: %d %s", rec.Code, rec.Body.String())
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/team.list", env.adminKey, "", map[string]any{}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "eng-squad") {
		t.Fatalf("list teams: %d", r.Code)
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/team.postBoard", env.adminKey, "", map[string]any{"team_id": "eng-squad", "from": "总控统筹", "to": "后端专家", "kind": "note", "content": "请先补充单测"}); r.Code != http.StatusOK {
		t.Fatalf("post board: %d", r.Code)
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/team.listBoard", env.adminKey, "", map[string]any{"team_id": "eng-squad", "limit": 10}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "请先补充单测") {
		t.Fatalf("get board: %d", r.Code)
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
	if r := env.doJSON(http.MethodGet, "/internal/collab/agents?atespace=default&team=eng-squad", "", env.bridgeTok, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"template"`) || !strings.Contains(r.Body.String(), `"omp"`) {
		t.Fatalf("collab agents: %d %s", r.Code, r.Body.String())
	}
	for _, bad := range []map[string]any{
		{"caller_task": teamEnv.Data.LeaderTask, "target_template": "pi", "team_id": "eng-squad", "prompt": "disallowed"},
		{"caller_task": teamEnv.Data.LeaderTask, "target_template": "omp", "team_id": "eng-squad", "call_depth": 3, "prompt": "deep"},
	} {
		if r := env.doJSON(http.MethodPost, "/internal/collab/call", "", env.bridgeTok, bad); r.Code != http.StatusBadRequest {
			t.Fatalf("want 400 got %d body=%s", r.Code, r.Body.String())
		}
	}
	if r := env.doJSON(http.MethodPost, "/internal/collab/board", "", env.bridgeTok, map[string]any{"team_id": "eng-squad", "from": "后端专家", "to": "all", "kind": "note", "content": "单测已完成", "artifacts": []string{"tasks/default/sub/outputs/report.md"}}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"filename":"report.md"`) {
		t.Fatalf("internal post board with string artifacts: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodGet, "/internal/collab/board?team=eng-squad&limit=5", "", env.bridgeTok, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "单测已完成") {
		t.Fatalf("internal get board: %d", r.Code)
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/team.delete", env.adminKey, "", map[string]any{"team_id": "eng-squad"}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"deleted":true`) {
		t.Fatalf("delete team: %d", r.Code)
	}
}
