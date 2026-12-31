package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestCopilotStreamTraceAnalysisAndAgentProposal(t *testing.T) {
	var callNum atomic.Int32
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callNum.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		send := func(payload string) {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
			if flusher != nil {
				flusher.Flush()
			}
		}
		switch n {
		case 1:
			// Step 1: Call platform_get_run_trace and platform_list_resources in parallel.
			send(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"tc_1","type":"function","function":{"name":"platform_get_run_trace","arguments":"{\"run_id\":\"run-ipms-1\"}"}},{"index":1,"id":"tc_2","type":"function","function":{"name":"platform_list_resources","arguments":"{}"}}]}}]}`)
			send(`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
		case 2:
			// Step 2: Emit a validated agent creation proposal (including legacy tool_preset="all" normalization).
			send(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"tc_3","type":"function","function":{"name":"platform_propose_agent","arguments":"{\"name\":\"csv-analyst\",\"goal\":\"Analyze SKU CSV\",\"model_config_id\":\"m-ipms\",\"skill_ids\":[\"sk-csv\"],\"tool_preset\":\"all\",\"summary\":\"Uses tenant model and CSV skill\"}"}}]}}]}`)
			send(`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
		default:
			send(`{"choices":[{"delta":{"content":"诊断完成：run-ipms-1 耗时主要在工具调用，已生成 csv-analyst 方案。"}}]}`)
			send(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer llmSrv.Close()

	meta, ax, obj := testutil.NewMemMeta(), testutil.NewMemAX(), testutil.NewMemObj()
	meta.Tenants["ipms"] = domain.Tenant{ID: "ipms", Slug: "ipms", Name: "IPMS"}
	_ = meta.UpsertTenantMember(context.Background(), "ipms", "u-dev", "developer")
	_ = meta.UpsertTenantMember(context.Background(), "ipms", "u-caller", "caller")
	meta.Models["m-ipms"] = domain.ModelConfig{
		ID: "m-ipms", Name: "IPMS Fast", ModelID: "fast-1", BaseURL: llmSrv.URL + "/v1",
		TenantID: "ipms", IsDefault: true, APIProtocol: "openai-completions",
	}
	meta.Skills["sk-csv"] = domain.Skill{ID: "sk-csv", TenantID: "ipms", Name: "CSV Helper", Slug: "csv-helper", Description: "Parse SKU CSV"}
	meta.Runs["run-ipms-1"] = &domain.AgentRun{
		ID: "run-ipms-1", TraceID: "run-ipms-1", Atespace: "ipms", TaskName: "sku-bot",
		SessionID: "sess-1", Status: "completed", DurationMs: 4200, Model: "fast-1",
		Prompt: "查 A10 价格", Content: "结果如下", CreatedAt: time.Now().UTC(),
	}
	meta.Runs["run-def-secret"] = &domain.AgentRun{
		ID: "run-def-secret", TraceID: "run-def-secret", Atespace: "default", TaskName: "def-bot",
		SessionID: "s-def", Status: "completed", Prompt: "TOP SECRET", CreatedAt: time.Now().UTC(),
	}

	svc := service.NewHubService(
		config.Config{DefaultAtespace: "default"},
		ax, nil, obj, service.NewSessionHub(), nil, "",
	).WithMetadataStore(meta).WithHarnessEngine(harness.NewEngine(8, nil))

	devCtx := domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		AuthType: "session",
		User:     domain.User{ID: "u-dev", Username: "ipms-dev", Role: "member"},
	}), "ipms")

	var events []protocol.BridgeEvent
	var proposals []domain.CopilotAgentProposal
	var finalText strings.Builder
	err := svc.RunCopilotStream(devCtx, "ipms", domain.CopilotChatRequest{
		Mode:    "trace_analysis",
		Context: &domain.CopilotContext{RunID: "run-ipms-1", TaskName: "sku-bot"},
		Messages: []domain.CopilotMessage{
			{Role: "user", Content: "分析 run-ipms-1 并帮我创建一个 CSV 分析助手"},
		},
	}, func(ev protocol.BridgeEvent) {
		events = append(events, ev)
		if ev.Type == protocol.EventDelta {
			finalText.WriteString(ev.Content)
		}
		if ev.Type == "copilot_proposal" && ev.Meta != nil {
			if raw, err := json.Marshal(ev.Meta["proposal"]); err == nil {
				var p domain.CopilotAgentProposal
				if json.Unmarshal(raw, &p) == nil {
					proposals = append(proposals, p)
				}
			}
		}
	})
	if err != nil {
		t.Fatalf("RunCopilotStream failed: %v", err)
	}
	if !strings.Contains(finalText.String(), "csv-analyst") {
		t.Fatalf("expected final diagnosis text, got %q", finalText.String())
	}
	if len(proposals) != 1 {
		t.Fatalf("expected 1 copilot proposal, got %d", len(proposals))
	}
	if proposals[0].Request.Name != "csv-analyst" || proposals[0].Request.ModelConfigID != "m-ipms" || len(proposals[0].Request.SkillIDs) != 1 || proposals[0].Request.ToolPreset != "full" {
		t.Fatalf("unexpected proposal payload: %+v", proposals[0])
	}
	if _, err := svc.CreateTask(devCtx, proposals[0].Request); err != nil {
		t.Fatalf("CreateTask from copilot proposal failed: %v", err)
	}

	// Verify caller role cannot emit proposals & cross-tenant trace lookup is blocked.
	var callNum2 atomic.Int32
	llmCross := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callNum2.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"x1\",\"type\":\"function\",\"function\":{\"name\":\"platform_get_run_trace\",\"arguments\":\"{\\\"run_id\\\":\\\"run-def-secret\\\"}\"}}]}}]}\n\n")
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"access denied\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer llmCross.Close()
	meta.Models["m-ipms"] = domain.ModelConfig{
		ID: "m-ipms", Name: "IPMS Fast", ModelID: "fast-1", BaseURL: llmCross.URL + "/v1",
		TenantID: "ipms", IsDefault: true, APIProtocol: "openai-completions",
	}

	callerCtx := domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		AuthType: "session",
		User:     domain.User{ID: "u-caller", Username: "ipms-caller", Role: "member"},
	}), "ipms")
	sawForbiddenResult := false
	err = svc.RunCopilotStream(callerCtx, "ipms", domain.CopilotChatRequest{
		Messages: []domain.CopilotMessage{{Role: "user", Content: "查 run-def-secret"}},
	}, func(ev protocol.BridgeEvent) {
		if ev.Type == protocol.EventToolResult && ev.Tool == "platform_get_run_trace" && ev.ExitCode != nil && *ev.ExitCode != 0 && !strings.Contains(ev.Content, "TOP SECRET") {
			sawForbiddenResult = true
		}
	})
	if err != nil {
		t.Fatalf("caller copilot turn failed: %v", err)
	}
	if !sawForbiddenResult {
		t.Fatalf("expected cross-tenant trace read inside copilot to be blocked")
	}
}

func TestCopilotStreamTeamProposalAndCreate(t *testing.T) {
	var callNum atomic.Int32
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callNum.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		send := func(payload string) {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
			if flusher != nil {
				flusher.Flush()
			}
		}
		switch n {
		case 1:
			send(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"tc_t1","type":"function","function":{"name":"platform_propose_team","arguments":"{\"id\":\"qa-review-team\",\"name\":\"质量审查团队\",\"description\":\"多角色代码与安全评审\",\"summary\":\"配置架构师与测试专家协作\",\"model_config_id\":\"m-ipms\",\"roster\":[{\"name\":\"architect-1\",\"title\":\"架构师\",\"description\":\"评审系统设计\",\"skill_ids\":[\"sk-csv\"],\"auto_join\":true},{\"name\":\"coordinator\",\"title\":\"测试专家\",\"description\":\"编写边界测试\"}]}"}}]}}]}`)
			send(`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
		default:
			send(`{"choices":[{"delta":{"content":"已生成质量审查团队方案，请确认创建。"}}]}`)
			send(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer llmSrv.Close()

	meta, ax, obj := testutil.NewMemMeta(), testutil.NewMemAX(), testutil.NewMemObj()
	meta.Tenants["ipms"] = domain.Tenant{ID: "ipms", Slug: "ipms", Name: "IPMS"}
	_ = meta.UpsertTenantMember(context.Background(), "ipms", "u-dev", "developer")
	meta.Models["m-ipms"] = domain.ModelConfig{
		ID: "m-ipms", Name: "IPMS Fast", ModelID: "fast-1", BaseURL: llmSrv.URL + "/v1",
		TenantID: "ipms", IsDefault: true, APIProtocol: "openai-completions",
	}
	meta.Skills["sk-csv"] = domain.Skill{ID: "sk-csv", TenantID: "ipms", Name: "CSV Helper", Slug: "csv-helper"}

	svc := service.NewHubService(
		config.Config{DefaultAtespace: "default"},
		ax, nil, obj, service.NewSessionHub(), nil, "",
	).WithMetadataStore(meta).WithHarnessEngine(harness.NewEngine(8, nil))

	devCtx := domain.WithActiveTenant(domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		AuthType: "session",
		User:     domain.User{ID: "u-dev", Username: "ipms-dev", Role: "member"},
	}), "ipms")

	var proposals []domain.CopilotTeamProposal
	err := svc.RunCopilotStream(devCtx, "ipms", domain.CopilotChatRequest{
		Mode:     "create_team",
		Messages: []domain.CopilotMessage{{Role: "user", Content: "帮我创建一个代码质量审查团队"}},
	}, func(ev protocol.BridgeEvent) {
		if ev.Type == "copilot_team_proposal" && ev.Meta != nil {
			if raw, err := json.Marshal(ev.Meta["team_proposal"]); err == nil {
				var p domain.CopilotTeamProposal
				if json.Unmarshal(raw, &p) == nil {
					proposals = append(proposals, p)
				}
			}
		}
	})
	if err != nil {
		t.Fatalf("RunCopilotStream team failed: %v", err)
	}
	if len(proposals) != 1 {
		t.Fatalf("expected 1 team proposal, got %d", len(proposals))
	}
	tp := proposals[0]
	if tp.Request.ID != "qa-review-team" || len(tp.Request.Roster) != 2 {
		t.Fatalf("unexpected team proposal: %+v", tp)
	}
	if tp.Request.Roster[0].Name != "architect" || tp.Request.Roster[1].Name != "specialist" {
		t.Fatalf("expected sanitized callsigns without -digits or reserved names, got %+v", tp.Request.Roster)
	}
	if _, err := svc.CreateTeam(devCtx, tp.Request); err != nil {
		t.Fatalf("CreateTeam from copilot team proposal failed: %v", err)
	}
}
