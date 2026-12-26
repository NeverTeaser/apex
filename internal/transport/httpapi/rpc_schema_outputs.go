package httpapi

import (
	"reflect"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
)

type (
	rpcAXMetadataSchema struct {
		ID         string            `json:"id,omitempty"`
		Name       string            `json:"name"`
		Atespace   string            `json:"atespace,omitempty"`
		UID        string            `json:"uid,omitempty"`
		Labels     map[string]string `json:"labels,omitempty"`
		CreateTime string            `json:"createTime,omitempty"`
		UpdateTime string            `json:"updateTime,omitempty"`
	}
	rpcTaskBridgeSchema struct {
		Online     bool   `json:"online"`
		Runner     string `json:"runner,omitempty"`
		LastActive string `json:"last_active,omitempty"`
	}
	rpcTaskStatusSchema struct {
		State        string `json:"state,omitempty"`
		SandboxState string `json:"sandbox_state,omitempty"`
	}
	rpcTaskResourceSchema struct {
		APIVersion    string              `json:"apiVersion"`
		Kind          string              `json:"kind"`
		Metadata      rpcAXMetadataSchema `json:"metadata"`
		Spec          map[string]any      `json:"spec"`
		Status        rpcTaskStatusSchema `json:"status,omitempty"`
		Bridge        rpcTaskBridgeSchema `json:"bridge,omitempty"`
		ExecutionMode string              `json:"execution_mode,omitempty"`
		SandboxState  string              `json:"sandbox_state,omitempty"`
		ArtifactCount int                 `json:"artifact_count,omitempty"`
		OwnerID       string              `json:"owner_id,omitempty"`
		OwnerUsername string              `json:"owner_username,omitempty"`
	}
	rpcGatewayResourceSchema struct {
		APIVersion string              `json:"apiVersion"`
		Kind       string              `json:"kind"`
		Metadata   rpcAXMetadataSchema `json:"metadata"`
		Spec       map[string]any      `json:"spec"`
	}
	rpcWorkspaceResourceSchema struct {
		APIVersion    string                         `json:"apiVersion"`
		Kind          string                         `json:"kind"`
		Metadata      rpcAXMetadataSchema            `json:"metadata"`
		Spec          map[string]any                 `json:"spec"`
		Status        map[string]any                 `json:"status,omitempty"`
		Description   string                         `json:"description,omitempty"`
		BaseRunner    string                         `json:"base_runner,omitempty"`
		AgentsMD      string                         `json:"agents_md,omitempty"`
		UploadBundles []domain.WorkspaceUploadBundle `json:"upload_bundles,omitempty"`
		OwnerID       string                         `json:"owner_id,omitempty"`
		OwnerUsername string                         `json:"owner_username,omitempty"`
	}
	rpcSessionMessagesRespSchema struct {
		SessionID string                     `json:"session_id"`
		EndUserID string                     `json:"end_user_id,omitempty"`
		Messages  []domain.TranscriptMessage `json:"messages"`
		ActiveRun *service.ActiveSessionRun  `json:"active_run,omitempty"`
	}
	rpcSessionClearRespSchema struct {
		Cleared   bool   `json:"cleared"`
		Deleted   bool   `json:"deleted"`
		SessionID string `json:"session_id"`
	}
	rpcAuthMetaRespSchema struct {
		BrandName   string `json:"brand_name"`
		AuthEnabled bool   `json:"auth_enabled"`
	}
	rpcAuthLoginRespSchema struct {
		User      domain.User `json:"user"`
		ExpiresAt string      `json:"expires_at"`
	}
	rpcAuthMeRespSchema struct {
		AuthEnabled   bool            `json:"auth_enabled"`
		BrandName     string          `json:"brand_name"`
		AuthType      string          `json:"auth_type,omitempty"`
		TenantID      string          `json:"tenant_id,omitempty"`
		Role          string          `json:"role,omitempty"`
		Scopes        []string        `json:"scopes,omitempty"`
		AllowedAgents []string        `json:"allowed_agents,omitempty"`
		User          domain.User     `json:"user"`
		Tenants       []domain.Tenant `json:"tenants,omitempty"`
	}
	rpcSystemPostgresInfoSchema struct {
		Enabled          bool  `json:"enabled"`
		Ready            bool  `json:"ready"`
		MigrationVersion int64 `json:"migration_version"`
	}
	rpcSystemMinIOInfoSchema struct {
		Enabled  bool   `json:"enabled"`
		Ready    bool   `json:"ready"`
		Endpoint string `json:"endpoint"`
		Bucket   string `json:"bucket"`
	}
	rpcSystemInfoRespSchema struct {
		BrandName               string                      `json:"brand_name"`
		AXServer                string                      `json:"ax_server"`
		PlatformBridgeURL       string                      `json:"platform_bridge_url"`
		BridgeBinaryReady       bool                        `json:"bridge_binary_ready"`
		DefaultAtespace         string                      `json:"default_atespace"`
		DefaultGatewayName      string                      `json:"default_gateway_name"`
		EgressAliasDomain       string                      `json:"egress_alias_domain"`
		ExtraDefaultEgressHosts []string                    `json:"extra_default_egress_hosts,omitempty"`
		DefaultImage            string                      `json:"default_image"`
		DefaultTaskCPU          string                      `json:"default_task_cpu"`
		DefaultTaskMemory       string                      `json:"default_task_memory"`
		DefaultSecret           string                      `json:"default_secret"`
		DefaultAIBaseURL        string                      `json:"default_ai_base_url"`
		DefaultModel            string                      `json:"default_model"`
		AutoSuspendSeconds      int                         `json:"auto_suspend_seconds"`
		HAMode                  string                      `json:"ha_mode"`
		HABus                   service.ClusterBusStatus    `json:"ha_bus"`
		Postgres                rpcSystemPostgresInfoSchema `json:"postgres"`
		MinIO                   rpcSystemMinIOInfoSchema    `json:"minio"`
		Templates               []domain.AgentTemplate      `json:"templates"`
		Models                  []domain.ModelConfig        `json:"models"`
	}
	rpcTeamRunRespSchema struct {
		Status      string                    `json:"status,omitempty"`
		RunID       string                    `json:"run_id,omitempty"`
		SessionID   string                    `json:"session_id"`
		Team        domain.AgentTeam          `json:"team"`
		Result      domain.InvokeResult       `json:"result"`
		Board       []domain.TeamBoardMessage `json:"board,omitempty"`
		CallbackURL string                    `json:"callback_url,omitempty"`
	}
	rpcTeamBoardListRespSchema struct {
		TeamID    string                    `json:"team_id"`
		SessionID string                    `json:"session_id,omitempty"`
		Messages  []domain.TeamBoardMessage `json:"messages"`
	}
	rpcTeamSessionsRespSchema struct {
		TeamID   string                      `json:"team_id"`
		Sessions []domain.TeamSessionSummary `json:"sessions"`
	}
	rpcAuditLogListRespSchema struct {
		AuditLogs []domain.AuditLog `json:"audit_logs"`
	}
	rpcFlagUpdatedResp struct {
		Updated bool `json:"updated"`
	}
	rpcFlagLoggedOutResp struct {
		LoggedOut bool `json:"logged_out"`
	}
	rpcFlagRevokedResp struct {
		Revoked bool `json:"revoked"`
	}
	rpcMarkdownResp struct {
		Markdown string `json:"markdown"`
	}
)

var rpcOutputSchemaTypes = map[string]reflect.Type{
	"agent.list": reflect.TypeOf(struct {
		Tasks []rpcTaskResourceSchema `json:"tasks"`
	}{}),
	"agent.get":     reflect.TypeOf(rpcTaskResourceSchema{}),
	"agent.create":  reflect.TypeOf(rpcTaskResourceSchema{}),
	"agent.suspend": reflect.TypeOf(rpcTaskResourceSchema{}),
	"agent.resume":  reflect.TypeOf(rpcTaskResourceSchema{}),
	"session.list": reflect.TypeOf(struct {
		Sessions []domain.GlobalSessionSummary `json:"sessions"`
		Total    int                           `json:"total"`
	}{}),
	"session.listByAgent": reflect.TypeOf(struct {
		Sessions []domain.TaskSessionSummary `json:"sessions"`
	}{}),
	"session.messages":      reflect.TypeOf(rpcSessionMessagesRespSchema{}),
	"session.clearMessages": reflect.TypeOf(rpcSessionClearRespSchema{}),
	"auth.meta":             reflect.TypeOf(rpcAuthMetaRespSchema{}),
	"auth.login":            reflect.TypeOf(rpcAuthLoginRespSchema{}),
	"auth.logout":           reflect.TypeOf(rpcFlagLoggedOutResp{}),
	"auth.me":               reflect.TypeOf(rpcAuthMeRespSchema{}),
	"auth.changePassword":   reflect.TypeOf(rpcFlagUpdatedResp{}),
	"user.list": reflect.TypeOf(struct {
		Users []domain.User `json:"users"`
	}{}),
	"tenant.list": reflect.TypeOf(struct {
		Tenants []domain.Tenant `json:"tenants"`
	}{}),
	"tenant.listMembers": reflect.TypeOf(struct {
		Members []domain.TenantMember `json:"members"`
	}{}),
	"apiKey.list": reflect.TypeOf(struct {
		APIKeys []domain.APIKey `json:"api_keys"`
	}{}),
	"apiKey.revoke": reflect.TypeOf(rpcFlagRevokedResp{}),
	"audit.list":    reflect.TypeOf(rpcAuditLogListRespSchema{}),
	"memory.list": reflect.TypeOf(struct {
		Memories []domain.Memory `json:"memories"`
	}{}),
	"memory.versions": reflect.TypeOf(struct {
		Versions []domain.MemoryVersion `json:"versions"`
	}{}),
	"memory.listDreamJobs": reflect.TypeOf(struct {
		Jobs []domain.MemoryDreamJob `json:"jobs"`
	}{}),
	"team.list": reflect.TypeOf(struct {
		Teams []domain.AgentTeam `json:"teams"`
	}{}),
	"team.sessions":  reflect.TypeOf(rpcTeamSessionsRespSchema{}),
	"team.run":       reflect.TypeOf(rpcTeamRunRespSchema{}),
	"team.listBoard": reflect.TypeOf(rpcTeamBoardListRespSchema{}),
	"swarm.list": reflect.TypeOf(struct {
		Swarms []domain.SwarmInfo `json:"swarms"`
	}{}),
	"swarm.start": reflect.TypeOf(struct {
		SwarmID   string               `json:"swarm_id"`
		TeamID    string               `json:"team_id"`
		SessionID string               `json:"session_id"`
		Post      domain.SwarmPost     `json:"post"`
		Snapshot  domain.SwarmSnapshot `json:"snapshot"`
	}{}),
	"swarm.kill": reflect.TypeOf(struct {
		SwarmID string   `json:"swarm_id"`
		Killed  []string `json:"killed"`
	}{}),
	"swarm.model": reflect.TypeOf(struct {
		SwarmID       string   `json:"swarm_id"`
		Switched      []string `json:"switched"`
		Model         string   `json:"model"`
		ModelConfigID string   `json:"model_config_id"`
	}{}),
	"swarm.channel": reflect.TypeOf(struct {
		SwarmID  string                `json:"swarm_id"`
		Channels []domain.SwarmChannel `json:"channels"`
	}{}),
	"approval.list": reflect.TypeOf(struct {
		Approvals []domain.ToolApproval `json:"approvals"`
	}{}),
	"system.info": reflect.TypeOf(rpcSystemInfoRespSchema{}),
	"system.spec": reflect.TypeOf(rpcMarkdownResp{}),
	"template.list": reflect.TypeOf(struct {
		Templates []domain.AgentTemplate `json:"templates"`
	}{}),
	"model.list": reflect.TypeOf(struct {
		Models []domain.ModelConfig `json:"models"`
	}{}),
	"gateway.list": reflect.TypeOf(struct {
		Gateways []rpcGatewayResourceSchema `json:"gateways"`
	}{}),
	"gateway.upsert": reflect.TypeOf(rpcGatewayResourceSchema{}),
	"workspace.list": reflect.TypeOf(struct {
		Workspaces []rpcWorkspaceResourceSchema `json:"workspaces"`
	}{}),
	"workspace.create": reflect.TypeOf(rpcWorkspaceResourceSchema{}),
	"skill.list": reflect.TypeOf(struct {
		Skills []domain.Skill `json:"skills"`
	}{}),
	"mcp.list": reflect.TypeOf(struct {
		MCPServers []domain.MCPServer `json:"mcp_servers"`
	}{}),
	"mcp.discover": reflect.TypeOf(struct {
		Tools []domain.MCPToolDescriptor `json:"tools"`
	}{}),
	"envProfile.list": reflect.TypeOf(struct {
		EnvProfiles []domain.EnvProfile `json:"env_profiles"`
	}{}),
	"webhook.list": reflect.TypeOf(struct {
		Webhooks []domain.Webhook `json:"webhooks"`
	}{}),
	"webhook.deliveries": reflect.TypeOf(struct {
		Deliveries []domain.WebhookDelivery `json:"deliveries"`
	}{}),
}

// Unused import guard for time in case schema types evolve.
var _ = time.Time{}

func rpcOutputSchemaOverride(method string) map[string]any {
	if t, ok := rpcOutputSchemaTypes[method]; ok {
		return buildJSONSchema(t)
	}
	return nil
}
