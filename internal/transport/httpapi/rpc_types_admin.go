package httpapi

import "github.com/NeverTeaser/apex/internal/domain"

type rpcNameRefReq struct {
	rpcScopeMeta
	Name string `json:"name" required:"true" doc:"资源名称"`
}

type rpcRunStreamReq struct {
	rpcScopeMeta
	ID       string `json:"id" required:"true" doc:"运行 ID"`
	AfterSeq int    `json:"after_seq,omitempty" doc:"断点续传事件序号"`
}

type rpcTeamCreateReq struct {
	Tenant    string `json:"tenant,omitempty" doc:"目标租户空间标识"`
	EndUserID string `json:"end_user_id,omitempty" doc:"终端用户标识"`
	domain.CreateTeamRequest
}

type rpcTeamUpdateReq struct {
	rpcScopeMeta
	TeamID string `json:"team_id" required:"true" doc:"协作团队 ID"`
	domain.UpdateTeamRequest
}

type rpcTeamRefReq struct {
	rpcScopeMeta
	TeamID string `json:"team_id" required:"true" doc:"协作团队 ID"`
}

type rpcAuthLoginReq struct {
	domain.LoginRequest
}

type rpcAuthChangePasswordReq struct {
	domain.ChangePasswordRequest
}

type rpcUserCreateReq struct {
	domain.CreateUserRequest
}

type rpcUserUpdateReq struct {
	ID string `json:"id" required:"true" doc:"用户 ID"`
	domain.UpdateUserRequest
}

type rpcTenantCreateReq struct {
	domain.CreateTenantRequest
}

type rpcTenantUpdateReq struct {
	ID string `json:"id" required:"true" doc:"租户 ID"`
	domain.UpdateTenantRequest
}

type rpcTenantMemberUpsertReq struct {
	TenantID string `json:"tenant_id" required:"true" doc:"租户 ID"`
	domain.UpsertTenantMemberRequest
}

type rpcTenantMemberDeleteReq struct {
	TenantID string `json:"tenant_id" required:"true" doc:"租户 ID"`
	UserID   string `json:"user_id" required:"true" doc:"用户 ID"`
}

type rpcTenantQuotaUpsertReq struct {
	TenantID          string  `json:"tenant_id" required:"true"`
	RPMLimit          int     `json:"rpm_limit,omitempty"`
	MaxConcurrentRuns int     `json:"max_concurrent_runs,omitempty"`
	MaxRunningTasks   int     `json:"max_running_tasks,omitempty"`
	DailyTokenLimit   int64   `json:"daily_token_limit,omitempty"`
	DailyCostLimit    float64 `json:"daily_cost_limit,omitempty"`
	MonthlyCostLimit  float64 `json:"monthly_cost_limit,omitempty"`
}

func (r rpcTenantQuotaUpsertReq) toTenantQuota() domain.TenantQuota {
	return domain.TenantQuota{
		TenantID:          r.TenantID,
		RPMLimit:          r.RPMLimit,
		MaxConcurrentRuns: r.MaxConcurrentRuns,
		MaxRunningTasks:   r.MaxRunningTasks,
		DailyTokenLimit:   r.DailyTokenLimit,
		DailyCostLimit:    r.DailyCostLimit,
		MonthlyCostLimit:  r.MonthlyCostLimit,
	}
}

type rpcAPIKeyListReq struct {
	rpcScopeMeta
	TenantID string `json:"tenant_id,omitempty" doc:"按租户 ID 筛选"`
	All      bool   `json:"all,omitempty" doc:"是否列出全部租户密钥"`
}

type rpcAPIKeyCreateReq struct {
	rpcScopeMeta
	domain.CreateAPIKeyRequest
}

type rpcSystemResourcesReq struct {
	Refresh bool `json:"refresh,omitempty" doc:"是否强制刷新集群资源状态"`
}

type rpcSuspendIdleReq struct {
	domain.SuspendIdleRequest
}

type rpcTemplateRegisterReq struct {
	ID           string                 `json:"id,omitempty"`
	Name         string                 `json:"name" required:"true"`
	Badge        string                 `json:"badge,omitempty"`
	Description  string                 `json:"description,omitempty"`
	Protocol     string                 `json:"protocol,omitempty"`
	Session      string                 `json:"session,omitempty"`
	BaseRunner   string                 `json:"base_runner,omitempty" enum:"builtin-react,omp,pi,acp,cli-json"`
	Image        string                 `json:"image,omitempty"`
	DefaultModel string                 `json:"default_model,omitempty"`
	Command      string                 `json:"command,omitempty"`
	SystemPrompt string                 `json:"system_prompt,omitempty"`
	MCPJSON      string                 `json:"mcp_json,omitempty"`
	MCPBindings  []domain.MCPBinding    `json:"mcp_bindings,omitempty"`
	SkillIDs     []string               `json:"skill_ids,omitempty"`
	Skills       []domain.TemplateSkill `json:"skills,omitempty"`
	Files        []domain.TemplateFile  `json:"files,omitempty"`
	TenantID     string                 `json:"tenant_id,omitempty"`
	IsShared     bool                   `json:"is_shared,omitempty"`
}

func (r rpcTemplateRegisterReq) toAgentTemplate() domain.AgentTemplate {
	return domain.AgentTemplate{
		ID:           r.ID,
		Name:         r.Name,
		Badge:        r.Badge,
		Description:  r.Description,
		Protocol:     r.Protocol,
		Session:      r.Session,
		BaseRunner:   r.BaseRunner,
		Image:        r.Image,
		DefaultModel: r.DefaultModel,
		Command:      r.Command,
		SystemPrompt: r.SystemPrompt,
		MCPJSON:      r.MCPJSON,
		MCPBindings:  r.MCPBindings,
		SkillIDs:     r.SkillIDs,
		Skills:       r.Skills,
		Files:        r.Files,
		TenantID:     r.TenantID,
		IsShared:     r.IsShared,
	}
}

type rpcModelUpsertReq struct {
	Tenant string `json:"tenant,omitempty" doc:"目标租户空间标识"`
	domain.UpsertModelConfigRequest
}

type rpcModelTestReq struct {
	Tenant string `json:"tenant,omitempty" doc:"目标租户空间标识"`
	domain.TestModelConfigRequest
}

type rpcGatewayUpsertReq struct {
	Tenant string `json:"tenant,omitempty" doc:"目标租户空间标识"`
	domain.CreateGatewayRequest
}

type rpcWorkspaceCreateReq struct {
	Tenant string `json:"tenant,omitempty" doc:"目标租户空间标识"`
	domain.CreateWorkspaceRequest
}

type rpcSkillUpsertReq struct {
	Tenant string `json:"tenant,omitempty" doc:"目标租户空间标识"`
	domain.UpsertSkillRequest
}

type rpcMCPUpsertReq struct {
	Tenant string `json:"tenant,omitempty" doc:"目标租户空间标识"`
	domain.UpsertMCPServerRequest
}

type rpcEnvProfileUpsertReq struct {
	Tenant string `json:"tenant,omitempty" doc:"目标租户空间标识"`
	domain.UpsertEnvProfileRequest
}

type rpcWebhookUpsertReq struct {
	rpcScopeMeta
	domain.UpsertWebhookRequest
}

type rpcWebhookDeliveriesReq struct {
	rpcScopeMeta
	RunID string `json:"run_id,omitempty" doc:"按运行 ID 筛选"`
	Limit int    `json:"limit,omitempty" doc:"返回条数，默认 50"`
}

type rpcAuditListReq struct {
	rpcScopeMeta
	Action       string `json:"action,omitempty" doc:"按操作类型筛选"`
	ResourceType string `json:"resource_type,omitempty" doc:"按资源类型筛选"`
	Actor        string `json:"actor,omitempty" doc:"按操作者筛选"`
	Limit        int    `json:"limit,omitempty" doc:"返回条数，默认 50"`
	Offset       int    `json:"offset,omitempty" doc:"分页偏移"`
}
