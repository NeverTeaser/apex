package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func boolPtr(v bool) *bool { return &v }

func TestSessionPromptAppendAndOverrideEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sys := ""
		if len(body.Messages) > 0 && body.Messages[0].Role == "system" {
			sys = body.Messages[0].Content
		}
		reply, _ := json.Marshal(sys)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"model\":\"m\",\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", reply)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	meta := testutil.NewMemMeta()
	hub := NewSessionHub()
	eng := harness.NewEngine(16, nil).WithHTTPClient(srv.Client())
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "gw"}, &fakeCollabAXClient{}, nil, nil, hub, nil, "").
		WithMetadataStore(meta).
		WithHarnessEngine(eng)

	adminCtx := domain.WithAuthPrincipal(domain.WithActiveTenant(context.Background(), "default"), domain.AuthPrincipal{
		User: domain.User{ID: "u1", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"},
	})
	_ = meta.UpsertModelConfig(adminCtx, domain.ModelConfig{
		ID: "mc-1", Name: "Mock", APIProtocol: "openai-completions", BaseURL: srv.URL, ModelID: "mock-1", GatewayName: "gw", IsShared: true,
	})
	if _, err := svc.CreateTask(adminCtx, domain.CreateTaskRequest{
		Name: "prompt-bot", Runner: "builtin-react", ModelConfigID: "mc-1", SystemPrompt: "BASE_AGENT_PROMPT",
	}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	if _, err := svc.CreateTaskSessionWithConfig(adminCtx, "default", "prompt-bot", domain.CreateSessionRequest{
		SessionID: "sess-invalid", SystemPrompt: "x", SystemPromptMode: "merge",
	}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected invalid system_prompt_mode rejected, got %v", err)
	}

	if _, err := svc.CreateTaskSessionWithConfig(adminCtx, "default", "prompt-bot", domain.CreateSessionRequest{
		SessionID: "sess-append", SystemPrompt: "SESSION_APPEND_RULE", SystemPromptMode: "append",
	}); err != nil {
		t.Fatalf("create sess-append: %v", err)
	}
	if _, err := svc.CreateTaskSessionWithConfig(adminCtx, "default", "prompt-bot", domain.CreateSessionRequest{
		SessionID: "sess-override", SystemPrompt: "SESSION_OVERRIDE_RULE", SystemPromptMode: "override",
	}); err != nil {
		t.Fatalf("create sess-override: %v", err)
	}

	resAppend, err := svc.InvokeTask(adminCtx, "default", "prompt-bot", domain.InvokeRequest{SessionID: "sess-append", Message: "hi"})
	if err != nil {
		t.Fatalf("invoke sess-append: %v", err)
	}
	if !strings.Contains(resAppend.Content, "BASE_AGENT_PROMPT") || !strings.Contains(resAppend.Content, "SESSION_APPEND_RULE") {
		t.Fatalf("append mode must retain base prompt and append session rule, got: %s", resAppend.Content)
	}

	resOverride, err := svc.InvokeTask(adminCtx, "default", "prompt-bot", domain.InvokeRequest{SessionID: "sess-override", Message: "hi"})
	if err != nil {
		t.Fatalf("invoke sess-override: %v", err)
	}
	if !strings.Contains(resOverride.Content, "SESSION_OVERRIDE_RULE") || strings.Contains(resOverride.Content, "BASE_AGENT_PROMPT") {
		t.Fatalf("override mode must replace base prompt, got: %s", resOverride.Content)
	}
}

func TestSessionCollabHardEnforcementAndRBAC(t *testing.T) {
	meta := testutil.NewMemMeta()
	hub := NewSessionHub()
	eng := harness.NewEngine(16, nil)
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "gw"}, &fakeCollabAXClient{}, nil, nil, hub, nil, "").
		WithMetadataStore(meta).
		WithHarnessEngine(eng)

	adminCtx := domain.WithAuthPrincipal(domain.WithActiveTenant(context.Background(), "default"), domain.AuthPrincipal{
		User: domain.User{ID: "u1", Username: "admin", Role: "admin"}, AuthType: "session", Scopes: []string{"*"},
	})
	for _, a := range []domain.HarnessAgent{
		{ID: "ha-leader", Atespace: "default", Name: "leader", CollabEnabled: true, CollabTargets: []string{"worker-a", "worker-b"}},
		{ID: "ha-plain", Atespace: "default", Name: "plain", CollabEnabled: false},
		{ID: "ha-wa", Atespace: "default", Name: "worker-a"},
		{ID: "ha-wb", Atespace: "default", Name: "worker-b"},
		{ID: "ha-wc", Atespace: "default", Name: "worker-c"},
	} {
		if _, err := meta.UpsertHarnessAgent(adminCtx, a); err != nil {
			t.Fatalf("UpsertHarnessAgent %s: %v", a.Name, err)
		}
	}

	// 1. Session hard-disables collaboration on a collab-enabled agent.
	if _, err := svc.CreateTaskSessionWithConfig(adminCtx, "default", "leader", domain.CreateSessionRequest{
		SessionID: "sess-off", CollabEnabled: boolPtr(false),
	}); err != nil {
		t.Fatalf("create sess-off: %v", err)
	}
	haLeader, _ := meta.GetHarnessAgent(adminCtx, "default", "leader")
	dlOff := protocol.DownlinkMessage{ReqID: "run-off", SessionID: "sess-off"}
	svc.EnrichDownlinkForSession(adminCtx, "default", "leader", "sess-off", &dlOff)
	if tools, _, _ := svc.buildHarnessCollabWithSession(*haLeader, dlOff, dlOff.SessionCollabEnabled, dlOff.SessionCollabAllowedAgents); len(tools) != 0 {
		t.Fatalf("expected zero collab tools when session disables collab, got %d", len(tools))
	}
	if cards := svc.ListCollabAgentsForSession(adminCtx, "default", "", "leader", "", "sess-off", ""); len(cards) != 0 {
		t.Fatalf("expected zero discovered agents when session disables collab, got %+v", cards)
	}
	if _, err := svc.CallSubAgent(adminCtx, domain.CollabCallRequest{
		Atespace: "default", CallerTask: "leader", CallerSessionID: "sess-off", TaskName: "worker-a", Prompt: "x",
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden when session disables collab, got %v", err)
	}

	// 2. Authoritative parent_run_id prevents forging caller_session_id to bypass sess-off.
	_ = meta.CreateRun(adminCtx, domain.AgentRun{
		ID: "run-auth-off", Atespace: "default", TaskName: "leader", SessionID: "sess-off", Status: "running",
	})
	if cards := svc.ListCollabAgentsForSession(adminCtx, "default", "", "leader", "", "default", "run-auth-off"); len(cards) != 0 {
		t.Fatalf("forged session_id must not bypass authoritative parent_run_id restriction, got %+v", cards)
	}
	if _, err := svc.CallSubAgent(adminCtx, domain.CollabCallRequest{
		Atespace: "default", CallerTask: "leader", CallerSessionID: "default", ParentRunID: "run-auth-off", TaskName: "worker-a", Prompt: "x",
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("forged session_id must not bypass CallSubAgent restriction, got %v", err)
	}

	// 3. Session narrows Agent's allowlist from [worker-a, worker-b] to [worker-a].
	if _, err := svc.CreateTaskSessionWithConfig(adminCtx, "default", "leader", domain.CreateSessionRequest{
		SessionID: "sess-narrow", CollabAllowedAgents: []string{"worker-a"},
	}); err != nil {
		t.Fatalf("create sess-narrow: %v", err)
	}
	cardsNarrow := svc.ListCollabAgentsForSession(adminCtx, "default", "", "leader", "", "sess-narrow", "")
	if len(cardsNarrow) != 1 || cardsNarrow[0].ID != "worker-a" {
		t.Fatalf("expected only worker-a in narrowed session, got %+v", cardsNarrow)
	}
	if _, err := svc.CallSubAgent(adminCtx, domain.CollabCallRequest{
		Atespace: "default", CallerTask: "leader", CallerSessionID: "sess-narrow", TaskName: "worker-b", Prompt: "x",
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden calling worker-b in narrowed session, got %v", err)
	}

	// 4. Session cannot widen past Agent allowlist at validation time.
	if _, err := svc.CreateTaskSessionWithConfig(adminCtx, "default", "leader", domain.CreateSessionRequest{
		SessionID: "sess-widen", CollabAllowedAgents: []string{"worker-c"},
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden trying to widen beyond agent allowlist, got %v", err)
	}

	// 5. Even if Agent allowlist later becomes disjoint from saved session targets, runtime fails closed (deny-all).
	_ = meta.UpsertSessionConfig(adminCtx, "default", "leader", "sess-disjoint", domain.SessionConfig{
		CollabAllowedAgents: []string{"worker-c"},
	})
	dlDisjoint := protocol.DownlinkMessage{ReqID: "run-disj", SessionID: "sess-disjoint"}
	svc.EnrichDownlinkForSession(adminCtx, "default", "leader", "sess-disjoint", &dlDisjoint)
	if tools, _, _ := svc.buildHarnessCollabWithSession(*haLeader, dlDisjoint, dlDisjoint.SessionCollabEnabled, dlDisjoint.SessionCollabAllowedAgents); len(tools) != 0 {
		t.Fatalf("expected disjoint allowlist intersection to fail closed with zero tools, got %d", len(tools))
	}
	if cards := svc.ListCollabAgentsForSession(adminCtx, "default", "", "leader", "", "sess-disjoint", ""); len(cards) != 0 {
		t.Fatalf("expected disjoint allowlist intersection to yield empty discovery, got %+v", cards)
	}
	if _, err := svc.CallSubAgent(adminCtx, domain.CollabCallRequest{
		Atespace: "default", CallerTask: "leader", CallerSessionID: "sess-disjoint", TaskName: "worker-a", Prompt: "x",
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected disjoint allowlist intersection to reject calls, got %v", err)
	}

	// 6. Session cannot escalate collaboration on a non-collab agent (narrow-only invariant).
	if cards := svc.ListCollabAgentsForSession(adminCtx, "default", "", "plain", "", "default", ""); len(cards) != 0 {
		t.Fatalf("expected non-collab agent default session to have zero collab cards, got %+v", cards)
	}
	if _, err := svc.CallSubAgent(adminCtx, domain.CollabCallRequest{
		Atespace: "default", CallerTask: "plain", CallerSessionID: "default", TaskName: "worker-a", Prompt: "x",
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected non-collab agent default session to reject calls, got %v", err)
	}
	if _, err := svc.CreateTaskSessionWithConfig(adminCtx, "default", "plain", domain.CreateSessionRequest{
		SessionID: "sess-escalate", CollabEnabled: boolPtr(true), CollabAllowedAgents: []string{"worker-a"},
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden trying to enable collab on non-collab agent, got %v", err)
	}
	// Even if a persisted session row had CollabEnabled=true before Agent turned collab off, runtime still blocks it.
	_ = meta.UpsertSessionConfig(adminCtx, "default", "plain", "sess-stale-on", domain.SessionConfig{
		CollabEnabled: boolPtr(true), CollabAllowedAgents: []string{"worker-a"},
	})
	haPlain, _ := meta.GetHarnessAgent(adminCtx, "default", "plain")
	dlStale := protocol.DownlinkMessage{ReqID: "run-stale", SessionID: "sess-stale-on"}
	svc.EnrichDownlinkForSession(adminCtx, "default", "plain", "sess-stale-on", &dlStale)
	if tools, _, _ := svc.buildHarnessCollabWithSession(*haPlain, dlStale, dlStale.SessionCollabEnabled, dlStale.SessionCollabAllowedAgents); len(tools) != 0 {
		t.Fatalf("expected zero collab tools on non-collab agent even with stale session flag, got %d", len(tools))
	}
	if cards := svc.ListCollabAgentsForSession(adminCtx, "default", "", "plain", "", "sess-stale-on", ""); len(cards) != 0 {
		t.Fatalf("expected empty discovery on non-collab agent, got %+v", cards)
	}
	if _, err := svc.CallSubAgent(adminCtx, domain.CollabCallRequest{
		Atespace: "default", CallerTask: "plain", CallerSessionID: "sess-stale-on", TaskName: "worker-a", Prompt: "x",
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected CallSubAgent blocked on non-collab agent, got %v", err)
	}

	// 7. Scoped API key RBAC prevents authorizing unpermitted sub-agents or wildcard collab.
	meta.Members = map[string]domain.TenantMember{"default:u2": {TenantID: "default", UserID: "u2", Role: "caller"}}
	scopedCtx := domain.WithAuthPrincipal(domain.WithActiveTenant(context.Background(), "default"), domain.AuthPrincipal{
		User:          domain.User{ID: "u2", Username: "caller", Role: "member"},
		AuthType:      "api_key",
		TenantID:      "default",
		Scopes:        []string{"invoke"},
		AllowedAgents: []string{"leader", "worker-a"},
	})
	if _, err := svc.CreateTaskSessionWithConfig(scopedCtx, "default", "leader", domain.CreateSessionRequest{
		SessionID: "sess-key-wild", CollabEnabled: boolPtr(true),
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected scoped API key rejected when enabling unrestricted collab, got %v", err)
	}
	if _, err := svc.CreateTaskSessionWithConfig(scopedCtx, "default", "leader", domain.CreateSessionRequest{
		SessionID: "sess-key-bad", CollabAllowedAgents: []string{"worker-b"},
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected scoped API key rejected for unauthorized target worker-b, got %v", err)
	}
	if _, err := svc.CreateTaskSessionWithConfig(scopedCtx, "default", "leader", domain.CreateSessionRequest{
		SessionID: "sess-key-ok", CollabAllowedAgents: []string{"worker-a"},
	}); err != nil {
		t.Fatalf("expected scoped API key allowed for authorized target worker-a, got %v", err)
	}
}
