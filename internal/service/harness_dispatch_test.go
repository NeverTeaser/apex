package service

import (
	"context"
	"encoding/json"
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

func TestHarnessAgentZeroSandboxPerSessionSkillIsolationAndDeltaThrottling(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sysPrompt := ""
		if len(body.Messages) > 0 && body.Messages[0].Role == "system" {
			sysPrompt = body.Messages[0].Content
		}
		lastUser := body.Messages[len(body.Messages)-1].Content
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"model\":\"mock-fast\",\"choices\":[{\"delta\":{\"content\":\"chunk1:\"}}]}\n\n")
		fmt.Fprintf(w, "data: {\"model\":\"mock-fast\",\"choices\":[{\"delta\":{\"content\":%q}}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5}}\n\n",
			fmt.Sprintf("sys=%s|hist=%d|u=%s", sysPrompt, len(body.Messages), lastUser))
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer llmSrv.Close()

	meta := testutil.NewMemMeta()
	axFake := &fakeAXClient{deletedTasks: []string{"kb-bot"}}
	secFake := &fakeSecretStore{saved: map[string]string{"default/mock-creds/api-key": "sk-real-secret"}}
	cfg := config.Config{
		DefaultAtespace:    "default",
		DefaultGatewayName: "platform-ai-gw",
		DefaultSecret:      "mock-creds",
		DefaultAIBaseURL:   llmSrv.URL,
		DefaultModel:       "mock-fast",
	}
	svc := NewHubService(cfg, axFake, secFake, nil, NewSessionHub(), nil, "").
		WithMetadataStore(meta).
		WithHarnessEngine(harness.NewEngine(64, nil))

	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		AuthType: "user", TenantID: "default", User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"},
	})

	// Seed two skills and a model config.
	_ = meta.UpsertModelConfig(adminCtx, domain.ModelConfig{
		ID: "mc-1", Name: "Mock", TenantID: "default", IsShared: true,
		BaseURL: llmSrv.URL, ModelID: "mock-fast", SecretName: "mock-creds",
		GatewayName: "platform-ai-gw", APIProtocol: "openai-completions",
	})
	_ = meta.UpsertSkill(adminCtx, domain.Skill{ID: "sk-alpha", TenantID: "default", Slug: "alpha-skill", Name: "Alpha", Content: "Alpha instructions"})
	_ = meta.UpsertSkill(adminCtx, domain.Skill{ID: "sk-beta", TenantID: "default", Slug: "beta-skill", Name: "Beta", Content: "Beta instructions"})
	_ = meta.UpsertSkill(adminCtx, domain.Skill{ID: "sk-other-tenant", TenantID: "other-ns", Slug: "secret-skill", Name: "Other", Content: "Secret"})

	// Creating builtin-react with HarnessEngine MUST NOT call ax.CreateTask.
	created, err := svc.CreateTask(adminCtx, domain.CreateTaskRequest{
		Name: "kb-bot", Runner: "builtin-react", ModelConfigID: "mc-1", SystemPrompt: "Base prompt",
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	if axFake.lastTask != nil {
		t.Fatalf("expected ZERO AX sandbox task created for builtin-react, got %v", axFake.lastTask)
	}
	if created["execution_mode"] != "harness" {
		t.Fatalf("expected execution_mode=harness, got %v", created["execution_mode"])
	}

	// ListTasks merges harness agent cleanly.
	listResp, err := svc.ListTasks(adminCtx, "default")
	if err != nil {
		t.Fatalf("ListTasks failed: %v", err)
	}
	tasks, _ := listResp["tasks"].([]any)
	if len(tasks) != 1 || mapStr(asMap(tasks[0]), "metadata", "name") != "kb-bot" {
		t.Fatalf("expected kb-bot in ListTasks, got %+v", tasks)
	}

	// INV-H5: Cross-tenant skill mount on session must be rejected.
	if _, err := svc.CreateTaskSessionWithConfig(adminCtx, "default", "kb-bot", domain.CreateSessionRequest{
		SessionID: "sess-bad", SkillIDs: []string{"sk-other-tenant"},
	}); err == nil {
		t.Fatal("expected cross-tenant skill mount to be rejected")
	}

	// Two sessions on the same agent mount different skills & system prompts.
	if _, err := svc.CreateTaskSessionWithConfig(adminCtx, "default", "kb-bot", domain.CreateSessionRequest{
		SessionID: "sess-a", SkillIDs: []string{"sk-alpha"}, SystemPrompt: "Prompt-A",
	}); err != nil {
		t.Fatalf("create sess-a failed: %v", err)
	}
	if _, err := svc.CreateTaskSessionWithConfig(adminCtx, "default", "kb-bot", domain.CreateSessionRequest{
		SessionID: "sess-b", SkillIDs: []string{"sk-beta"}, SystemPrompt: "Prompt-B",
	}); err != nil {
		t.Fatalf("create sess-b failed: %v", err)
	}

	resA, err := svc.InvokeTask(adminCtx, "default", "kb-bot", domain.InvokeRequest{Message: "hello A", SessionID: "sess-a"})
	if err != nil {
		t.Fatalf("invoke sess-a failed: %v", err)
	}
	resB, err := svc.InvokeTask(adminCtx, "default", "kb-bot", domain.InvokeRequest{Message: "hello B", SessionID: "sess-b"})
	if err != nil {
		t.Fatalf("invoke sess-b failed: %v", err)
	}
	if !strings.Contains(resA.Content, "Prompt-A") || !strings.Contains(resA.Content, "alpha-skill") || strings.Contains(resA.Content, "beta-skill") {
		t.Fatalf("sess-a leaked or missed session skill/prompt: %s", resA.Content)
	}
	if !strings.Contains(resB.Content, "Prompt-B") || !strings.Contains(resB.Content, "beta-skill") || strings.Contains(resB.Content, "alpha-skill") {
		t.Fatalf("sess-b leaked or missed session skill/prompt: %s", resB.Content)
	}

	// Delta write throttling: PostgreSQL run_events must NOT contain per-token EventDelta rows.
	evs, _ := meta.ListRunEvents(adminCtx, resA.RunID, 0)
	for _, ev := range evs {
		if ev.EventType == protocol.EventDelta {
			t.Fatalf("expected delta events throttled from PG run_events, found delta seq=%d", ev.Seq)
		}
	}

	// Second turn on sess-a loads persisted PG transcript history without touching local disk.
	resA2, err := svc.InvokeTask(adminCtx, "default", "kb-bot", domain.InvokeRequest{Message: "turn 2", SessionID: "sess-a"})
	if err != nil {
		t.Fatalf("invoke sess-a turn 2 failed: %v", err)
	}
	if !strings.Contains(resA2.Content, "hist=4") {
		t.Fatalf("expected turn 2 history (system + user1 + assistant1 + user2 = 4), got %s", resA2.Content)
	}

	// BuildA2AAgentCard must resolve stateless harness agents without requiring an AX Task.
	card, err := svc.BuildA2AAgentCard(adminCtx, "https://apex.example/platform", "default", "kb-bot")
	if err != nil {
		t.Fatalf("BuildA2AAgentCard failed for harness agent: %v", err)
	}
	if card.Name != "kb-bot" || len(card.SupportedInterfaces) == 0 || !strings.HasSuffix(card.SupportedInterfaces[0].URL, "/a2a/default/kb-bot") {
		t.Fatalf("unexpected A2A agent card: %+v", card)
	}

	// DeleteTask removes harness agent cleanly.
	if err := svc.DeleteTask(adminCtx, "default", "kb-bot"); err != nil {
		t.Fatalf("DeleteTask failed: %v", err)
	}
	if _, err := svc.GetTask(adminCtx, "default", "kb-bot"); err == nil {
		t.Fatal("expected GetTask to fail after deletion")
	}
}
