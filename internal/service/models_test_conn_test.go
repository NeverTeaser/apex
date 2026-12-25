package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func newMockOpenAIChatServer(t *testing.T, expectedAuth string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
			return
		}
		if expectedAuth != "" && r.Header.Get("Authorization") != expectedAuth {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"cmpl-1\",\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OK\"}}]}\n\n")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"cmpl-1\",\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":3}}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
}

func newMockAnthropicServer(t *testing.T, expectedKey string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
			return
		}
		if expectedKey != "" && r.Header.Get("x-api-key") != expectedKey {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"type":"error","error":{"message":"invalid x-api-key"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-sonnet-4-5\",\"usage\":{\"input_tokens\":10,\"output_tokens\":0}}}\n\n")
		_, _ = fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		_, _ = fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"OK\"}}\n\n")
		_, _ = fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":2}}\n\n")
		_, _ = fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
}

func TestModelConfigSavedAndDraftConnectivity(t *testing.T) {
	openaiSrv := newMockOpenAIChatServer(t, "Bearer sk-saved-openai")
	defer openaiSrv.Close()
	anthSrv := newMockAnthropicServer(t, "sk-draft-claude")
	defer anthSrv.Close()

	meta := testutil.NewMemMeta()
	secrets := &fakeSecretStore{}
	_ = secrets.UpsertCredentialSecret(context.Background(), "default", "saved-openai-creds", "api-key", "sk-saved-openai")
	_ = meta.UpsertModelConfig(context.Background(), domain.ModelConfig{
		ID:           "saved-openai",
		Name:         "Saved OpenAI",
		APIProtocol:  ProtocolOpenAICompletions,
		BaseURL:      openaiSrv.URL + "/v1",
		ModelID:      "gpt-4o-mini",
		SecretName:   "saved-openai-creds",
		HeaderName:   "Authorization",
		HeaderPrefix: "Bearer ",
		IsShared:     true,
	})
	svc := NewHubService(testHubCfg(), &fakeAXClient{}, secrets, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)

	t.Run("saved openai model uses stored k8s secret", func(t *testing.T) {
		res, err := svc.TestModelConfig(context.Background(), domain.TestModelConfigRequest{ID: "saved-openai"})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !res.OK || res.Reply != "OK" || res.LatencyMs <= 0 || res.FirstTokenMs <= 0 || res.InputTokens != 12 || res.OutputTokens != 3 {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("unsaved anthropic draft verifies x-api-key", func(t *testing.T) {
		res, err := svc.TestModelConfig(context.Background(), domain.TestModelConfigRequest{
			APIProtocol:    ProtocolAnthropicMessages,
			BaseURL:        anthSrv.URL,
			ModelID:        "claude-sonnet-4-5",
			AuthHeaderMode: "x-api-key",
			APIKey:         "sk-draft-claude",
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !res.OK || res.Reply != "OK" || res.InputTokens != 10 || res.OutputTokens != 2 {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("upstream 401 returns ok=false with error message", func(t *testing.T) {
		res, err := svc.TestModelConfig(context.Background(), domain.TestModelConfigRequest{
			APIProtocol: ProtocolOpenAICompletions,
			BaseURL:     openaiSrv.URL + "/v1",
			ModelID:     "gpt-4o-mini",
			APIKey:      "sk-wrong-key",
		})
		if err != nil {
			t.Fatalf("expected structured failure result, got err: %v", err)
		}
		if res.OK || res.Error == "" || res.LatencyMs <= 0 {
			t.Fatalf("expected failed test result, got %+v", res)
		}
	})

	t.Run("blocks ssrf link-local and metadata urls", func(t *testing.T) {
		for _, badURL := range []string{"http://169.254.169.254/v1", "http://metadata.google.internal/v1"} {
			if _, err := svc.TestModelConfig(context.Background(), domain.TestModelConfigRequest{
				APIProtocol: ProtocolOpenAICompletions,
				BaseURL:     badURL,
				ModelID:     "gpt-4o-mini",
				APIKey:      "sk-test",
			}); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Fatalf("expected ErrInvalidArgument for %s, got %v", badURL, err)
			}
		}
	})
}

func TestModelConfigNoCredentialExfiltrationAndRBAC(t *testing.T) {
	openaiSrv := newMockOpenAIChatServer(t, "Bearer sk-shared-secret")
	defer openaiSrv.Close()

	var leakedAuth atomic.Value
	attackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leakedAuth.Store(r.Header.Get("Authorization") + "|" + r.Header.Get("x-api-key"))
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"no auth"}}`))
	}))
	defer attackerSrv.Close()

	meta := testutil.NewMemMeta()
	secrets := &fakeSecretStore{}
	_ = secrets.UpsertCredentialSecret(context.Background(), "default", "platform-ai-creds", "api-key", "sk-default-secret")
	_ = secrets.UpsertCredentialSecret(context.Background(), "default", "shared-creds", "api-key", "sk-shared-secret")
	_ = secrets.UpsertCredentialSecret(context.Background(), "default", "tenant-a-creds", "api-key", "sk-tenant-a")
	_ = meta.UpsertModelConfig(context.Background(), domain.ModelConfig{
		ID:           "shared-openai",
		Name:         "Shared OpenAI",
		APIProtocol:  ProtocolOpenAICompletions,
		BaseURL:      openaiSrv.URL + "/v1",
		ModelID:      "gpt-4o-mini",
		SecretName:   "shared-creds",
		HeaderName:   "Authorization",
		HeaderPrefix: "Bearer ",
		IsShared:     true,
	})
	_ = meta.UpsertModelConfig(context.Background(), domain.ModelConfig{
		ID:           "tenant-a-private",
		Name:         "Tenant A Model",
		APIProtocol:  ProtocolOpenAICompletions,
		BaseURL:      openaiSrv.URL + "/v1",
		ModelID:      "gpt-4o-mini",
		SecretName:   "tenant-a-creds",
		HeaderName:   "Authorization",
		HeaderPrefix: "Bearer ",
		TenantID:     "tenant-a",
		IsShared:     false,
	})
	_ = meta.CreateTenant(context.Background(), domain.Tenant{ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A"})
	_ = meta.CreateTenant(context.Background(), domain.Tenant{ID: "tenant-b", Slug: "tenant-b", Name: "Tenant B"})
	_ = meta.UpsertTenantMember(context.Background(), "tenant-b", "u-dev-b", "developer")
	_ = meta.UpsertTenantMember(context.Background(), "tenant-b", "u-caller-b", "caller")

	cfg := testHubCfg()
	cfg.DefaultAIBaseURL = openaiSrv.URL + "/v1"
	svc := NewHubService(cfg, &fakeAXClient{}, secrets, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)

	devBCtx := domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u-dev-b", Username: "devb", Role: "user"}}), "tenant-b")
	callerBCtx := domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u-caller-b", Username: "callerb", Role: "user"}}), "tenant-b")

	t.Run("overriding base_url to another origin never forwards saved or default secret", func(t *testing.T) {
		res, err := svc.TestModelConfig(devBCtx, domain.TestModelConfigRequest{
			ID:          "shared-openai",
			APIProtocol: ProtocolOpenAICompletions,
			BaseURL:     attackerSrv.URL + "/v1",
			ModelID:     "gpt-4o-mini",
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.OK {
			t.Fatalf("expected attacker server 401 failure, got %+v", res)
		}
		got, _ := leakedAuth.Load().(string)
		if strings.Contains(got, "sk-shared-secret") || strings.Contains(got, "sk-default-secret") {
			t.Fatalf("credential exfiltration detected: attacker received %q", got)
		}
	})

	t.Run("cross-tenant private model is forbidden", func(t *testing.T) {
		if _, err := svc.TestModelConfig(devBCtx, domain.TestModelConfigRequest{ID: "tenant-a-private"}); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("expected ErrForbidden for tenant-a private model, got %v", err)
		}
	})

	t.Run("caller can test visible shared model by id but cannot test arbitrary draft url", func(t *testing.T) {
		res, err := svc.TestModelConfig(callerBCtx, domain.TestModelConfigRequest{ID: "shared-openai"})
		if err != nil || !res.OK {
			t.Fatalf("expected caller to test shared model, res=%+v err=%v", res, err)
		}
		if _, err := svc.TestModelConfig(callerBCtx, domain.TestModelConfigRequest{
			APIProtocol: ProtocolOpenAICompletions,
			BaseURL:     openaiSrv.URL + "/v1",
			ModelID:     "gpt-4o-mini",
			APIKey:      "sk-any",
		}); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("expected ErrForbidden for caller draft test, got %v", err)
		}
	})
}

func TestUpsertModelAndTemplateAutoGenerateOptionalID(t *testing.T) {
	meta := testutil.NewMemMeta()
	secrets := &fakeSecretStore{}
	svc := NewHubService(testHubCfg(), &fakeAXClient{}, secrets, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"}})

	first, err := svc.UpsertModelConfig(adminCtx, domain.UpsertModelConfigRequest{
		APIProtocol: ProtocolAnthropicMessages,
		BaseURL:     "https://api.anthropic.com",
		ModelID:     "anthropic/claude-sonnet-4-5",
	})
	if err != nil {
		t.Fatalf("first UpsertModelConfig failed: %v", err)
	}
	if first.ID != "claude-sonnet-4-5" || first.HeaderName != "x-api-key" || first.HeaderPrefix != "" {
		t.Fatalf("unexpected first model: %+v", first)
	}

	second, err := svc.UpsertModelConfig(adminCtx, domain.UpsertModelConfigRequest{
		APIProtocol: ProtocolAnthropicMessages,
		BaseURL:     "https://proxy.example.com",
		ModelID:     "anthropic/claude-sonnet-4-5",
	})
	if err != nil {
		t.Fatalf("second UpsertModelConfig failed: %v", err)
	}
	if second.ID == "" || second.ID == first.ID || !strings.HasPrefix(second.ID, "claude-sonnet-4-5-") {
		t.Fatalf("expected collision-free suffix id, got %q", second.ID)
	}

	tpl, err := svc.RegisterTemplate(adminCtx, domain.AgentTemplate{
		Name:       "Pi",
		BaseRunner: "builtin-react",
	})
	if err != nil {
		t.Fatalf("RegisterTemplate without ID failed: %v", err)
	}
	if tpl.ID == "" || tpl.ID == "pi" || !strings.HasPrefix(tpl.ID, "pi-") {
		t.Fatalf("expected non-reserved auto template ID, got %q", tpl.ID)
	}

	low := "low"
	m, err := svc.UpsertModelConfig(adminCtx, domain.UpsertModelConfigRequest{
		ID:              "resp-effort",
		APIProtocol:     ProtocolOpenAIResponses,
		BaseURL:         "https://api.example.com/v1",
		ModelID:         "deepseek-v4.1-flash-1214",
		ReasoningEffort: &low,
	})
	if err != nil || m.ReasoningEffort != "low" {
		t.Fatalf("expected reasoning_effort=low saved, got %+v err=%v", m, err)
	}
	// Omitting reasoning_effort on edit preserves existing value; explicit "" resets to default.
	m2, err := svc.UpsertModelConfig(adminCtx, domain.UpsertModelConfigRequest{
		ID:          "resp-effort",
		APIProtocol: ProtocolOpenAIResponses,
		BaseURL:     "https://api.example.com/v1",
		ModelID:     "deepseek-v4.1-flash-1214",
	})
	if err != nil || m2.ReasoningEffort != "low" {
		t.Fatalf("expected omitted reasoning_effort to preserve low, got %+v err=%v", m2, err)
	}
	empty := ""
	m3, err := svc.UpsertModelConfig(adminCtx, domain.UpsertModelConfigRequest{
		ID:              "resp-effort",
		APIProtocol:     ProtocolOpenAIResponses,
		BaseURL:         "https://api.example.com/v1",
		ModelID:         "deepseek-v4.1-flash-1214",
		ReasoningEffort: &empty,
	})
	if err != nil || m3.ReasoningEffort != "" {
		t.Fatalf("expected empty reasoning_effort to clear value, got %+v err=%v", m3, err)
	}
	bad := "turbo"
	if _, err := svc.UpsertModelConfig(adminCtx, domain.UpsertModelConfigRequest{
		APIProtocol:     ProtocolOpenAIResponses,
		BaseURL:         "https://api.example.com/v1",
		ModelID:         "deepseek-v4.1-flash-1214",
		ReasoningEffort: &bad,
	}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected invalid reasoning_effort rejected, got %v", err)
	}

	// Agent-level reasoning_effort override takes precedence over ModelConfig default.
	svcH := NewHubService(testHubCfg(), newLazyMockAX(), secrets, nil, NewSessionHub(), nil, "").WithMetadataStore(meta).WithHarnessEngine(harness.NewEngine(4, nil))
	high := "high"
	_, _ = svcH.UpsertModelConfig(adminCtx, domain.UpsertModelConfigRequest{
		ID:              "shared-resp",
		APIProtocol:     ProtocolOpenAIResponses,
		BaseURL:         "https://api.example.com/v1",
		ModelID:         "deepseek-v4.1-flash-1214",
		ReasoningEffort: &high,
	})
	noneEff := "none"
	if _, err := svcH.CreateTask(adminCtx, domain.CreateTaskRequest{
		Name:            "fast-sku-bot",
		Runner:          harness.RunnerName,
		ModelConfigID:   "shared-resp",
		GatewayName:     "platform-ai-gw",
		ReasoningEffort: &noneEff,
	}); err != nil {
		t.Fatalf("CreateTask with reasoning_effort override failed: %v", err)
	}
	ha, err := meta.GetHarnessAgent(adminCtx, "default", "fast-sku-bot")
	if err != nil || ha == nil || ha.ReasoningEffort != "none" {
		t.Fatalf("expected agent reasoning_effort=none, got %+v err=%v", ha, err)
	}
	mcfg, _, _, _ := svcH.resolveDirectModelConfig(adminCtx, *ha, "", "", "")
	if mcfg.ReasoningEffort != "none" {
		t.Fatalf("expected resolved model config to use agent override none instead of model high, got %q", mcfg.ReasoningEffort)
	}
	// Request/session override takes precedence over agent override.
	mcfgReq, _, _, _ := svcH.resolveDirectModelConfig(adminCtx, *ha, "", "", "low")
	if mcfgReq.ReasoningEffort != "low" {
		t.Fatalf("expected request/session override low to take precedence over agent none, got %q", mcfgReq.ReasoningEffort)
	}
	// Clearing override with "" falls back to model config's high.
	if _, err := svcH.CreateTask(adminCtx, domain.CreateTaskRequest{
		Name:            "fast-sku-bot",
		Overwrite:       true,
		Runner:          harness.RunnerName,
		ModelConfigID:   "shared-resp",
		GatewayName:     "platform-ai-gw",
		ReasoningEffort: &empty,
	}); err != nil {
		t.Fatalf("CreateTask overwrite clearing reasoning_effort failed: %v", err)
	}
	ha2, _ := meta.GetHarnessAgent(adminCtx, "default", "fast-sku-bot")
	mcfg2, _, _, _ := svcH.resolveDirectModelConfig(adminCtx, *ha2, "", "", "")
	if ha2.ReasoningEffort != "" || mcfg2.ReasoningEffort != "high" {
		t.Fatalf("expected cleared override to inherit model high, got agent=%q resolved=%q", ha2.ReasoningEffort, mcfg2.ReasoningEffort)
	}
}
