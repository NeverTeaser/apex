package service

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/service/turn"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func copilotJSON(v any, maxLen int) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	if maxLen > 0 && len(raw) > maxLen {
		return string(raw[:maxLen]) + "...(truncated)"
	}
	return string(raw)
}

func truncCopilotStr(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes]) + "..."
}

func buildCopilotSystemPrompt(brandName, tenant string, canCreate bool, mode string, ctxRef *domain.CopilotContext) string {
	brand := cmp.Or(strings.TrimSpace(brandName), "Apex")
	var sb strings.Builder
	fmt.Fprintf(&sb, "你是 %s 助手，负责当前空间 %q 内的调用链路诊断与 Agent 配置协助。\n\n", brand, tenant)
	sb.WriteString("工作原则：\n")
	sb.WriteString("1. 必须先调用平台只读工具获取真实数据，严禁凭空猜测 run_id、模型、网关规则或耗时。\n")
	sb.WriteString("2. 回复直接简洁，使用用户的语言回答，不使用括号补充说明。\n")
	sb.WriteString("3. 诊断调用链路时，依次拆解沙箱启动耗时、模型推理步数与思考字数、工具调用耗时与错误原因、出口网关白名单或 DNS 拦截、以及提示词与技能体积，最后给出可落地的优化建议。\n")
	if canCreate {
		sb.WriteString("4. 当用户希望创建单个智能体时，先调用 platform_list_resources 查看可用资源，再调用 platform_propose_agent 生成结构化确认卡片；当用户希望创建多 Agent 协作团队时，先查看可用资源，再调用 platform_propose_team 生成带协调者与专家名册的团队确认卡片，不要要求用户手填工程 ID。\n")
	} else {
		sb.WriteString("4. 当前用户在租户内为只读调用角色，仅提供链路与配置诊断，不生成创建操作。\n")
	}
	if mode == "trace_analysis" {
		sb.WriteString("\n当前模式：调用链路深度诊断。优先调取目标 run_id 的完整链路、对应智能体配置与网关规则，给出清晰根因与优化清单。\n")
	} else if mode == "create_agent" {
		sb.WriteString("\n当前模式：对话式创建智能体。先探明可用资源，信息足够后立刻调用 platform_propose_agent 输出可一键确认的配置方案；信息不足时用 1-2 个简短问题确认核心目标。\n")
	} else if mode == "create_team" {
		sb.WriteString("\n当前模式：对话式创建 Agent 团队。先探明当前租户可用的模型、技能、MCP 与工作环境，再结合用户目标设计 2-5 个分工清晰的专家角色并调用 platform_propose_team 输出团队确认方案；信息不足时用 1-2 个简短问题确认核心分工。\n")
	}
	if ctxRef != nil {
		var parts []string
		if id := strings.TrimSpace(ctxRef.RunID); id != "" {
			parts = append(parts, "run_id="+id)
		}
		if tn := strings.TrimSpace(ctxRef.TaskName); tn != "" {
			parts = append(parts, "task_name="+tn)
		}
		if sid := strings.TrimSpace(ctxRef.SessionID); sid != "" {
			parts = append(parts, "session_id="+sid)
		}
		if len(parts) > 0 {
			sb.WriteString("\n当前页面上下文：" + strings.Join(parts, ", ") + "\n")
		}
	}
	return sb.String()
}

// RunCopilotStream executes one stateless turn of the built-in control-plane assistant.
// All platform tools execute strictly under the caller's AuthPrincipal and active tenant.
func (s *HubService) RunCopilotStream(
	ctx context.Context,
	atespace string,
	req domain.CopilotChatRequest,
	emit func(ev protocol.BridgeEvent),
) error {
	ns := s.activeTenantOf(ctx, atespace)
	ctx = domain.WithActiveTenant(ctx, ns)
	if err := s.RequireTenantAccess(ctx, ns, "caller"); err != nil {
		return err
	}
	if len(req.Messages) == 0 {
		return errInvalid("messages is required")
	}

	var history []domain.TranscriptMessage
	var lastUser string
	for i, m := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		content := strings.TrimSpace(m.Content)
		if content == "" || (role != "user" && role != "assistant") {
			continue
		}
		if i == len(req.Messages)-1 && role == "user" {
			lastUser = content
			continue
		}
		history = append(history, domain.TranscriptMessage{Role: role, Content: content})
	}
	if lastUser == "" {
		return errInvalid("last message must be a non-empty user message")
	}
	if len(history) > 20 {
		history = history[len(history)-20:]
	}

	role, _ := s.ResolveTenantRole(ctx, ns)
	canCreate := tenantRoleRank(role) >= tenantRoleRank("developer")

	modelCfg, modelName, hdrName, hdrPrefix := s.resolveDirectModelConfig(ctx, domain.HarnessAgent{
		Atespace:      ns,
		ModelConfigID: strings.TrimSpace(req.ModelConfigID),
	}, "", "", "")
	if strings.TrimSpace(modelCfg.BaseURL) == "" || strings.TrimSpace(modelName) == "" {
		return errUnavail("当前租户尚未配置可用模型，请先在「模型与网关」中添加模型")
	}

	eng := s.harness
	if eng == nil {
		eng = harness.NewEngine(16, nil)
	}

	reqID := NewReqID()
	sid := "copilot-" + strings.TrimPrefix(reqID, "req-")[:8]
	sysPrompt := buildCopilotSystemPrompt(s.BrandName(), ns, canCreate, strings.TrimSpace(req.Mode), req.Context)

	onProposal := func(prop domain.CopilotAgentProposal) {
		if emit == nil {
			return
		}
		emit(protocol.BridgeEvent{
			ReqID:     reqID,
			Atespace:  ns,
			Task:      "_copilot",
			SessionID: sid,
			Type:      "copilot_proposal",
			Runner:    harness.RunnerName,
			Meta:      map[string]any{"proposal": prop},
			Timestamp: time.Now().UTC(),
		})
	}
	onTeamProposal := func(prop domain.CopilotTeamProposal) {
		if emit == nil {
			return
		}
		emit(protocol.BridgeEvent{
			ReqID:     reqID,
			Atespace:  ns,
			Task:      "_copilot",
			SessionID: sid,
			Type:      "copilot_team_proposal",
			Runner:    harness.RunnerName,
			Meta:      map[string]any{"team_proposal": prop},
			Timestamp: time.Now().UTC(),
		})
	}

	wrappedEmit := func(ev protocol.BridgeEvent) {
		if emit == nil {
			return
		}
		if ev.Summary == "" {
			phase, summary := turn.SummarizeEvent(ev)
			if ev.Phase == "" {
				ev.Phase = phase
			}
			ev.Summary = summary
		}
		if ev.Timestamp.IsZero() {
			ev.Timestamp = time.Now().UTC()
		}
		emit(ev)
	}

	return eng.RunTurn(ctx, harness.TurnRequest{
		ReqID:            reqID,
		Atespace:         ns,
		TaskName:         "_copilot",
		SessionID:        sid,
		BrandName:        s.BrandName(),
		DisplayName:      s.BrandName() + " Assistant",
		UserMessage:      lastUser,
		ModelCfg:         modelCfg,
		Model:            modelName,
		AuthHeaderName:   hdrName,
		AuthHeaderPrefix: hdrPrefix,
		SystemPrompt:     sysPrompt,
		ToolMode:         "none",
		MaxSteps:         12,
		History:          history,
		CustomTools:      copilotToolSchemas(canCreate),
		CustomExec: func(tctx context.Context, name, rawArgs string) (string, int) {
			return s.executeCopilotTool(tctx, ns, canCreate, onProposal, onTeamProposal, name, rawArgs)
		},
	}, wrappedEmit)
}
