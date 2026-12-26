package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestSwarmRPCAndInternalBridgeEndpoints(t *testing.T) {
	env := newStudioTestEnv(t)

	if r := env.doJSON(http.MethodPost, "/rpc/v1/team.create", env.adminKey, "", map[string]any{
		"id": "sw-team", "name": "蜂群测试队", "leader_runner": "omp", "allowed_templates": []string{"omp"}, "max_subagents": 4,
	}); r.Code != http.StatusOK {
		t.Fatalf("create team: %d %s", r.Code, r.Body.String())
	}

	// Internal swarm endpoints must require valid bridge token.
	for _, tc := range [][2]string{
		{http.MethodPost, "/internal/swarm/add"},
		{http.MethodPost, "/internal/swarm/post"},
		{http.MethodGet, "/internal/swarm/read"},
		{http.MethodGet, "/internal/swarm/wait"},
		{http.MethodGet, "/internal/swarm/status"},
		{http.MethodPost, "/internal/swarm/title"},
		{http.MethodPost, "/internal/swarm/plan"},
		{http.MethodPost, "/internal/swarm/model"},
		{http.MethodPost, "/internal/swarm/kill"},
		{http.MethodPost, "/internal/swarm/channel"},
	} {
		if r := env.doJSON(tc[0], tc[1], "", "wrong-tok", nil); r.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s want 401 got %d", tc[0], tc[1], r.Code)
		}
	}

	// Start Swarm via RPC.
	startRec := env.doJSON(http.MethodPost, "/rpc/v1/swarm.start", env.adminKey, "", map[string]any{
		"team_id": "sw-team", "session_id": "sess-1", "goal": "并行构建前后端模块",
	})
	var startEnv struct {
		OK   bool `json:"ok"`
		Data struct {
			SwarmID string `json:"swarm_id"`
		} `json:"data"`
	}
	if startRec.Code != http.StatusOK || json.Unmarshal(startRec.Body.Bytes(), &startEnv) != nil || !startEnv.OK || startEnv.Data.SwarmID == "" {
		t.Fatalf("swarm.start: %d %s", startRec.Code, startRec.Body.String())
	}
	swID := startEnv.Data.SwarmID

	// Internal bridge calls: title, channel, plan, add, post, read, status.
	if r := env.doJSON(http.MethodPost, "/internal/swarm/title", "", env.bridgeTok, map[string]any{
		"swarm_id": swID, "atespace": "default", "caller_member": "coordinator", "title": "Fullstack Build",
	}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "Fullstack Build") {
		t.Fatalf("internal swarm title: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodPost, "/internal/swarm/channel", "", env.bridgeTok, map[string]any{
		"swarm_id": swID, "caller_member": "coordinator", "action": "create", "name": "api",
	}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"api"`) {
		t.Fatalf("internal swarm channel: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodPost, "/internal/swarm/plan", "", env.bridgeTok, map[string]any{
		"swarm_id": swID, "atespace": "default", "caller_member": "coordinator",
		"goal": map[string]any{"title": "Fullstack Build", "line": "API + Web"},
	}); r.Code != http.StatusOK {
		t.Fatalf("internal swarm plan: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodPost, "/internal/swarm/add", "", env.bridgeTok, map[string]any{
		"swarm_id": swID, "atespace": "default", "caller_member": "coordinator",
		"name": "backend", "template": "omp", "brief": "Build API", "channels": []string{"api"},
	}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"backend"`) {
		t.Fatalf("internal swarm add: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodPost, "/internal/swarm/post", "", env.bridgeTok, map[string]any{
		"swarm_id": swID, "atespace": "default", "caller_member": "backend",
		"text": "@coordinator [done] API ready", "artifacts": []string{"default/backend/out.json"},
	}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "out.json") {
		t.Fatalf("internal swarm post: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodGet, "/internal/swarm/read?swarm_id="+swID+"&atespace=default&member=coordinator&since=0", "", env.bridgeTok, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "API ready") {
		t.Fatalf("internal swarm read: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodGet, "/internal/swarm/status?swarm_id="+swID+"&atespace=default&member=coordinator", "", env.bridgeTok, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "@backend") {
		t.Fatalf("internal swarm status: %d %s", r.Code, r.Body.String())
	}

	// RPC swarm.get + ETag unchanged check + swarm.post + swarm.list + swarm.kill + swarm.end.
	getRec := env.doJSON(http.MethodPost, "/rpc/v1/swarm.get", env.adminKey, "", map[string]any{"swarm_id": swID})
	var getEnv struct {
		OK   bool                 `json:"ok"`
		Data domain.SwarmSnapshot `json:"data"`
	}
	if getRec.Code != http.StatusOK || json.Unmarshal(getRec.Body.Bytes(), &getEnv) != nil || !getEnv.OK || getEnv.Data.Swarm == nil || len(getEnv.Data.Members) < 2 {
		t.Fatalf("swarm.get: %d %s", getRec.Code, getRec.Body.String())
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/swarm.get", env.adminKey, "", map[string]any{"swarm_id": swID, "etag": getEnv.Data.ETag}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"unchanged":true`) {
		t.Fatalf("swarm.get etag: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/swarm.post", env.adminKey, "", map[string]any{"swarm_id": swID, "text": "@coordinator 很好，继续收尾"}); r.Code != http.StatusOK {
		t.Fatalf("swarm.post: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/swarm.list", env.adminKey, "", map[string]any{"team_id": "sw-team"}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), swID) {
		t.Fatalf("swarm.list: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/swarm.kill", env.adminKey, "", map[string]any{"swarm_id": swID, "name": "backend"}); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"backend"`) {
		t.Fatalf("swarm.kill: %d %s", r.Code, r.Body.String())
	}
	if r := env.doJSON(http.MethodPost, "/rpc/v1/swarm.end", env.adminKey, "", map[string]any{"swarm_id": swID, "summary": "done"}); r.Code != http.StatusOK {
		t.Fatalf("swarm.end: %d %s", r.Code, r.Body.String())
	}
}
