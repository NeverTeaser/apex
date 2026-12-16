package httpapi

import (
	"context"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (s *Server) registerPlatformRPCs(reg *rpcRegistry) {
	svc := s.svc

	rpcRegister(reg, s, rpcMetaInput{
		Method: "system.info", Group: "system", Scope: "invoke",
		SummaryZH: "获取平台运行状态与默认配置", SummaryEN: "Get platform runtime info and defaults",
		Example: map[string]any{},
	}, func(ctx context.Context, _ string, _ rpcScopeMeta) (map[string]any, error) {
		return svc.SystemInfo(ctx), nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "system.spec", Group: "system", Scope: "invoke",
		SummaryZH: "获取 Agent 接入规范文档", SummaryEN: "Get Agent integration spec markdown",
		Example: map[string]any{},
	}, func(_ context.Context, _ string, _ struct{}) (map[string]any, error) {
		return map[string]any{"markdown": svc.SpecMarkdown()}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "system.resources", Group: "system", Scope: "manage",
		SummaryZH: "查询集群节点与沙箱资源状态", SummaryEN: "Get cluster node and sandbox resource status",
		Example: map[string]any{"refresh": false},
	}, func(ctx context.Context, _ string, req rpcSystemResourcesReq) (domain.SystemResourceStatus, error) {
		return svc.GetSystemResourceStatus(ctx, req.Refresh)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "system.suspendIdle", Group: "system", Scope: "manage",
		SummaryZH: "批量挂起闲置沙箱", SummaryEN: "Suspend idle sandboxes",
		Example: map[string]any{"idle_minutes": 30},
	}, func(ctx context.Context, _ string, req rpcSuspendIdleReq) (domain.SuspendIdleResult, error) {
		return svc.SuspendIdleSandboxes(ctx, req.SuspendIdleRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "system.newApiStatus", Group: "system", Scope: "manage",
		SummaryZH: "获取 new-api 集成状态", SummaryEN: "Get new-api integration status",
		Example: map[string]any{},
	}, func(_ context.Context, _ string, _ struct{}) (map[string]any, error) {
		cfg := svc.Config()
		return map[string]any{
			"status": "reserved", "base_url": cfg.NewAPIBaseURL, "default_secret": cfg.DefaultSecret,
			"planned_hooks": []string{"按业务部门/用户自动从 new-api 签发专属 Token 并写入 K8s Secret", "自动拉取 new-api 可用模型列表与配额状态", "按实例维度关联 Token 消耗统计与成本看板"},
		}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "template.list", Group: "template", Scope: "manage",
		SummaryZH: "列出运行时模板", SummaryEN: "List agent runtime templates",
		Example: map[string]any{},
	}, func(ctx context.Context, _ string, _ rpcScopeMeta) (map[string]any, error) {
		return map[string]any{"templates": svc.ListTemplates(ctx)}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "template.register", Group: "template", Scope: "manage",
		SummaryZH: "注册或更新自定义模板", SummaryEN: "Register or update a custom template",
		Example: map[string]any{"id": "my-tpl", "name": "My Template", "base_runner": "builtin"},
	}, func(ctx context.Context, _ string, req rpcTemplateRegisterReq) (domain.AgentTemplate, error) {
		return svc.RegisterTemplate(ctx, req.AgentTemplate)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "template.delete", Group: "template", Scope: "manage",
		SummaryZH: "删除自定义模板", SummaryEN: "Delete a custom template",
		Example: map[string]any{"id": "my-tpl"},
	}, func(ctx context.Context, _ string, req rpcIDReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.ID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteTemplate(ctx, req.ID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "model.list", Group: "model", Scope: "manage",
		SummaryZH: "列出模型配置", SummaryEN: "List model configurations",
		Example: map[string]any{},
	}, func(ctx context.Context, _ string, _ rpcScopeMeta) (map[string]any, error) {
		return map[string]any{"models": svc.ListModelConfigs(ctx)}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "model.upsert", Group: "model", Scope: "manage",
		SummaryZH: "创建或更新模型配置", SummaryEN: "Create or update a model configuration",
		Example: map[string]any{"id": "gpt-4o", "name": "GPT-4o", "base_url": "https://api.openai.com/v1", "model_id": "gpt-4o"},
	}, func(ctx context.Context, ns string, req rpcModelUpsertReq) (domain.ModelConfig, error) {
		in := req.UpsertModelConfigRequest
		if strings.TrimSpace(in.Atespace) == "" {
			in.Atespace = ns
		}
		return svc.UpsertModelConfig(ctx, in)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "model.delete", Group: "model", Scope: "manage",
		SummaryZH: "删除模型配置", SummaryEN: "Delete a model configuration",
		Example: map[string]any{"id": "gpt-4o"},
	}, func(ctx context.Context, _ string, req rpcIDReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.ID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteModelConfig(ctx, req.ID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "gateway.list", Group: "gateway", Scope: "manage",
		SummaryZH: "列出出口网关", SummaryEN: "List egress gateways",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (map[string]any, error) {
		return svc.ListGateways(ctx, ns)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "gateway.upsert", Group: "gateway", Scope: "manage",
		SummaryZH: "创建或更新出口网关", SummaryEN: "Create or update an egress gateway",
		Example: map[string]any{"name": "ai-gateway", "ai_hostname": "api.openai.com"},
	}, func(ctx context.Context, ns string, req rpcGatewayUpsertReq) (map[string]any, error) {
		in := req.CreateGatewayRequest
		if strings.TrimSpace(in.Atespace) == "" {
			in.Atespace = ns
		}
		return svc.UpsertGateway(ctx, in)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "gateway.delete", Group: "gateway", Scope: "manage",
		SummaryZH: "删除出口网关", SummaryEN: "Delete an egress gateway",
		Example: map[string]any{"name": "ai-gateway"},
	}, func(ctx context.Context, ns string, req rpcNameRefReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.Name) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteGateway(ctx, ns, req.Name); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "workspace.list", Group: "workspace", Scope: "manage",
		SummaryZH: "列出工作区", SummaryEN: "List workspaces",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (map[string]any, error) {
		return svc.ListWorkspaces(ctx, ns)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "workspace.create", Group: "workspace", Scope: "manage",
		SummaryZH: "创建工作区", SummaryEN: "Create a workspace",
		Example: map[string]any{"name": "my-ws", "image": "ax-allinone-runner:latest"},
	}, func(ctx context.Context, ns string, req rpcWorkspaceCreateReq) (map[string]any, error) {
		in := req.CreateWorkspaceRequest
		if strings.TrimSpace(in.Atespace) == "" {
			in.Atespace = ns
		}
		return svc.CreateWorkspace(ctx, in)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "workspace.delete", Group: "workspace", Scope: "manage",
		SummaryZH: "删除工作区", SummaryEN: "Delete a workspace",
		Example: map[string]any{"name": "my-ws"},
	}, func(ctx context.Context, ns string, req rpcNameRefReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.Name) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteWorkspace(ctx, ns, req.Name); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "skill.list", Group: "skill", Scope: "manage",
		SummaryZH: "列出技能库", SummaryEN: "List skills",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (map[string]any, error) {
		items, err := svc.ListSkills(ctx, ns)
		if err != nil {
			return nil, err
		}
		return map[string]any{"skills": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "skill.upsert", Group: "skill", Scope: "manage",
		SummaryZH: "创建或更新技能", SummaryEN: "Create or update a skill",
		Example: map[string]any{"name": "Code Review", "slug": "code-review", "content": "# Checklist"},
	}, func(ctx context.Context, ns string, req rpcSkillUpsertReq) (domain.Skill, error) {
		return svc.UpsertSkill(domain.WithActiveTenant(ctx, ns), req.UpsertSkillRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "skill.delete", Group: "skill", Scope: "manage",
		SummaryZH: "删除技能", SummaryEN: "Delete a skill",
		Example: map[string]any{"id": "skl-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.ID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteSkill(ctx, req.ID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "mcp.list", Group: "mcp", Scope: "manage",
		SummaryZH: "列出 MCP 服务", SummaryEN: "List MCP servers",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (map[string]any, error) {
		items, err := svc.ListMCPServers(ctx, ns)
		if err != nil {
			return nil, err
		}
		return map[string]any{"mcp_servers": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "mcp.upsert", Group: "mcp", Scope: "manage",
		SummaryZH: "创建或更新 MCP 服务", SummaryEN: "Create or update an MCP server",
		Example: map[string]any{"name": "docs-mcp", "url": "https://mcp.example.com/sse"},
	}, func(ctx context.Context, ns string, req rpcMCPUpsertReq) (domain.MCPServer, error) {
		return svc.UpsertMCPServer(domain.WithActiveTenant(ctx, ns), req.UpsertMCPServerRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "mcp.delete", Group: "mcp", Scope: "manage",
		SummaryZH: "删除 MCP 服务", SummaryEN: "Delete an MCP server",
		Example: map[string]any{"id": "mcp-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.ID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteMCPServer(ctx, req.ID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "mcp.discover", Group: "mcp", Scope: "manage",
		SummaryZH: "探测 MCP 工具列表", SummaryEN: "Discover tools on an MCP server",
		Example: map[string]any{"id": "mcp-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (map[string]any, error) {
		if strings.TrimSpace(req.ID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		tools, err := svc.DiscoverMCPServerTools(ctx, req.ID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"tools": tools}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "envProfile.list", Group: "envProfile", Scope: "manage",
		SummaryZH: "列出环境变量配置组", SummaryEN: "List environment profiles",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (map[string]any, error) {
		items, err := svc.ListEnvProfiles(ctx, ns)
		if err != nil {
			return nil, err
		}
		return map[string]any{"env_profiles": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "envProfile.upsert", Group: "envProfile", Scope: "manage",
		SummaryZH: "创建或更新环境变量配置组", SummaryEN: "Create or update an environment profile",
		Example: map[string]any{"name": "prod-vars", "vars": []map[string]any{{"key": "LOG_LEVEL", "value": "info"}}},
	}, func(ctx context.Context, ns string, req rpcEnvProfileUpsertReq) (domain.EnvProfile, error) {
		return svc.UpsertEnvProfile(domain.WithActiveTenant(ctx, ns), req.UpsertEnvProfileRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "envProfile.delete", Group: "envProfile", Scope: "manage",
		SummaryZH: "删除环境变量配置组", SummaryEN: "Delete an environment profile",
		Example: map[string]any{"id": "env-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.ID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteEnvProfile(ctx, req.ID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "webhook.list", Group: "webhook", Scope: "manage",
		SummaryZH: "列出 Webhook 订阅", SummaryEN: "List webhooks",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (map[string]any, error) {
		items, err := svc.ListWebhooks(ctx, ns)
		if err != nil {
			return nil, err
		}
		return map[string]any{"webhooks": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "webhook.upsert", Group: "webhook", Scope: "manage",
		SummaryZH: "创建或更新 Webhook", SummaryEN: "Create or update a webhook",
		Example: map[string]any{"name": "alert-hook", "url": "https://hooks.example.com/apex", "events": []string{"run.completed"}},
	}, func(ctx context.Context, ns string, req rpcWebhookUpsertReq) (domain.Webhook, error) {
		return svc.UpsertWebhook(ctx, ns, req.UpsertWebhookRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "webhook.delete", Group: "webhook", Scope: "manage",
		SummaryZH: "删除 Webhook", SummaryEN: "Delete a webhook",
		Example: map[string]any{"id": "whk-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.ID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteWebhook(ctx, req.ID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "webhook.test", Group: "webhook", Scope: "manage",
		SummaryZH: "发送 Webhook 测试事件", SummaryEN: "Send a test event to webhook",
		Example: map[string]any{"id": "whk-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (domain.WebhookDelivery, error) {
		if strings.TrimSpace(req.ID) == "" {
			return domain.WebhookDelivery{}, domain.ErrInvalidArgument
		}
		return svc.TestWebhook(ctx, req.ID)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "webhook.deliveries", Group: "webhook", Scope: "manage",
		SummaryZH: "查询 Webhook 投递记录", SummaryEN: "List webhook deliveries",
		Example: map[string]any{"limit": 50},
	}, func(ctx context.Context, ns string, req rpcWebhookDeliveriesReq) (map[string]any, error) {
		limit := req.Limit
		if limit <= 0 {
			limit = 50
		}
		items, err := svc.ListWebhookDeliveries(ctx, ns, strings.TrimSpace(req.RunID), limit)
		if err != nil {
			return nil, err
		}
		return map[string]any{"deliveries": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "webhook.replay", Group: "webhook", Scope: "manage",
		SummaryZH: "重放 Webhook 投递记录", SummaryEN: "Replay a webhook delivery",
		Example: map[string]any{"id": "dlv-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (domain.WebhookDelivery, error) {
		if strings.TrimSpace(req.ID) == "" {
			return domain.WebhookDelivery{}, domain.ErrInvalidArgument
		}
		return svc.ReplayWebhookDelivery(ctx, req.ID)
	})
}
