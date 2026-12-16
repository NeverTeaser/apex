package service

import (
	"context"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type MetadataStore interface {
	Ping(ctx context.Context) error
	CurrentMigrationVersion(ctx context.Context) (int64, error)
	ListTemplates(ctx context.Context) ([]domain.AgentTemplate, error)
	UpsertTemplate(ctx context.Context, t domain.AgentTemplate) error
	DeleteTemplate(ctx context.Context, id string) (bool, error)
	ListUserWorkspaces(ctx context.Context, atespace string) ([]domain.UserWorkspaceRecord, error)
	UpsertUserWorkspace(ctx context.Context, w domain.UserWorkspaceRecord) error
	DeleteUserWorkspace(ctx context.Context, atespace, name string) error
	ListTaskOwners(ctx context.Context, atespace string) (map[string]domain.TaskOwnerRecord, error)
	GetTaskOwner(ctx context.Context, atespace, taskName string) (*domain.TaskOwnerRecord, error)
	UpsertTaskOwner(ctx context.Context, rec domain.TaskOwnerRecord) error
	DeleteTaskOwner(ctx context.Context, atespace, taskName string) error
	ListTeams(ctx context.Context) ([]domain.AgentTeam, error)
	UpsertTeam(ctx context.Context, t domain.AgentTeam) error
	DeleteTeam(ctx context.Context, id string) (bool, error)
	ListBoardMessages(ctx context.Context, teamID string, limit int) ([]domain.TeamBoardMessage, error)
	ListBoardMessagesBySession(ctx context.Context, teamID, sessionID string, limit int) ([]domain.TeamBoardMessage, error)
	ListTeamSessions(ctx context.Context, teamID string) ([]domain.TeamSessionSummary, error)
	AppendBoardMessage(ctx context.Context, msg domain.TeamBoardMessage) error
	ListTaskSessions(ctx context.Context, atespace, taskName string) ([]domain.TaskSessionSummary, error)
	UpsertTaskSession(ctx context.Context, atespace, taskName, sessionID, title string) error
	DeleteTaskSession(ctx context.Context, atespace, taskName, sessionID string) error
	ListTranscript(ctx context.Context, atespace, taskName, sessionID string, limit int) ([]domain.TranscriptMessage, error)
	AppendTranscriptTurn(ctx context.Context, atespace, taskName, sessionID string, userMsg, assistantMsg domain.TranscriptMessage) error
	ClearTranscript(ctx context.Context, atespace, taskName, sessionID string) error
	CreateRun(ctx context.Context, run domain.AgentRun) error
	GetRun(ctx context.Context, runID string) (*domain.AgentRun, error)
	GetLatestRunningRun(ctx context.Context, atespace, taskName, sessionID string) (*domain.AgentRun, error)
	AppendRunEvent(ctx context.Context, runID string, ev protocol.BridgeEvent) (int, error)
	ListRunEvents(ctx context.Context, runID string, afterSeq int) ([]domain.RunEventRecord, error)
	FinishRun(ctx context.Context, runID, status, runner, sessionID, content string, steps []domain.TranscriptStep, artifacts []protocol.ArtifactInfo, errMsg string) (bool, error)
	UpdateRunMetrics(ctx context.Context, runID string, metrics domain.RunFinishMetrics) error
	ListRuns(ctx context.Context, filter domain.RunFilter) (domain.RunListResult, error)
	ListRunsByTrace(ctx context.Context, traceID string) ([]domain.AgentRun, error)
	GetRunStats(ctx context.Context, atespace, taskName, smartAgentID, rangeStr string, from *time.Time) (domain.RunStats, error)
	ListGlobalSessions(ctx context.Context, atespace, taskName, smartAgentID, sessionID, query string, limit, offset int) ([]domain.GlobalSessionSummary, error)
	ListModelConfigs(ctx context.Context) ([]domain.ModelConfig, error)
	GetModelConfig(ctx context.Context, id string) (*domain.ModelConfig, error)
	UpsertModelConfig(ctx context.Context, m domain.ModelConfig) error
	DeleteModelConfig(ctx context.Context, id string) (bool, error)
	ListUsers(ctx context.Context) ([]domain.User, error)
	GetUserByID(ctx context.Context, id string) (*domain.User, error)
	GetUserByUsername(ctx context.Context, username string) (*domain.User, error)
	CreateUser(ctx context.Context, u domain.User) error
	CreateUserWithMembership(ctx context.Context, u domain.User, tenantID, role string) error
	UpdateUser(ctx context.Context, u domain.User) error
	DeleteUser(ctx context.Context, id string) (bool, error)
	CreateSession(ctx context.Context, s domain.UserSession) error
	GetSession(ctx context.Context, tokenHash string) (*domain.UserSession, error)
	DeleteSession(ctx context.Context, tokenHash string) error
	DeleteUserSessions(ctx context.Context, userID string) error
	ListAPIKeys(ctx context.Context, userID string) ([]domain.APIKey, error)
	ListTenantAPIKeys(ctx context.Context, tenantID string) ([]domain.APIKey, error)
	GetAPIKeyByHash(ctx context.Context, keyHash string) (*domain.APIKey, error)
	GetAPIKeyByID(ctx context.Context, id string) (*domain.APIKey, error)
	CreateAPIKey(ctx context.Context, k domain.APIKey) error
	RevokeAPIKey(ctx context.Context, id string) (bool, error)
	DeleteAPIKey(ctx context.Context, id string) (bool, error)
	TouchAPIKeyLastUsed(ctx context.Context, id string) error
	ListTenants(ctx context.Context) ([]domain.Tenant, error)
	ListUserTenants(ctx context.Context, userID string) ([]domain.Tenant, error)
	GetTenant(ctx context.Context, idOrSlug string) (*domain.Tenant, error)
	CreateTenant(ctx context.Context, t domain.Tenant) error
	UpdateTenant(ctx context.Context, t domain.Tenant) error
	DeleteTenant(ctx context.Context, id string) (bool, error)
	ListTenantMembers(ctx context.Context, tenantID string) ([]domain.TenantMember, error)
	GetTenantMember(ctx context.Context, tenantID, userID string) (*domain.TenantMember, error)
	UpsertTenantMember(ctx context.Context, tenantID, userID, role string) error
	DeleteTenantMember(ctx context.Context, tenantID, userID string) (bool, error)
	ListWebhooks(ctx context.Context, tenantID string) ([]domain.Webhook, error)
	GetWebhook(ctx context.Context, id string) (*domain.Webhook, error)
	UpsertWebhook(ctx context.Context, w domain.Webhook) error
	DeleteWebhook(ctx context.Context, id string) (bool, error)
	CreateWebhookDelivery(ctx context.Context, d domain.WebhookDelivery) error
	ListWebhookDeliveries(ctx context.Context, tenantID, runID string, limit int) ([]domain.WebhookDelivery, error)
	ListSkills(ctx context.Context, tenantID string) ([]domain.Skill, error)
	GetSkill(ctx context.Context, id string) (*domain.Skill, error)
	UpsertSkill(ctx context.Context, s domain.Skill) error
	DeleteSkill(ctx context.Context, id string) (bool, error)
	ListMCPServers(ctx context.Context, tenantID string) ([]domain.MCPServer, error)
	GetMCPServer(ctx context.Context, id string) (*domain.MCPServer, error)
	UpsertMCPServer(ctx context.Context, m domain.MCPServer) error
	UpdateMCPServerTools(ctx context.Context, id string, tools []domain.MCPToolDescriptor) error
	DeleteMCPServer(ctx context.Context, id string) (bool, error)
	ListEnvProfiles(ctx context.Context, tenantID string) ([]domain.EnvProfile, error)
	GetEnvProfile(ctx context.Context, id string) (*domain.EnvProfile, error)
	UpsertEnvProfile(ctx context.Context, p domain.EnvProfile) error
	DeleteEnvProfile(ctx context.Context, id string) (bool, error)
	ListSmartAgents(ctx context.Context, atespace string) ([]domain.SmartAgent, error)
	GetSmartAgent(ctx context.Context, id string) (*domain.SmartAgent, error)
	UpsertSmartAgent(ctx context.Context, a domain.SmartAgent) (domain.SmartAgent, error)
	DeleteSmartAgent(ctx context.Context, id string) (bool, error)
}
