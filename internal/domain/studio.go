package domain

import (
	"encoding/json"
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

type Webhook struct {
	ID            string            `json:"id"`
	TenantID      string            `json:"tenant_id"`
	Name          string            `json:"name"`
	TaskName      string            `json:"task_name"`
	URL           string            `json:"url"`
	Secret        string            `json:"-"`
	HasSecret     bool              `json:"has_secret"`
	Events        []string          `json:"events"`
	Headers       map[string]string `json:"headers,omitempty"`
	Enabled       bool              `json:"enabled"`
	OwnerID       string            `json:"owner_id,omitempty"`
	OwnerUsername string            `json:"owner_username,omitempty"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
}
type UpsertWebhookRequest struct {
	ID       string            `json:"id,omitempty"`
	TenantID string            `json:"tenant_id,omitempty"`
	Name     string            `json:"name"`
	TaskName string            `json:"task_name,omitempty"`
	URL      string            `json:"url"`
	Secret   *string           `json:"secret,omitempty"`
	Events   []string          `json:"events,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Enabled  *bool             `json:"enabled,omitempty"`
}
type WebhookDelivery struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	WebhookID    string          `json:"webhook_id,omitempty"`
	RunID        string          `json:"run_id,omitempty"`
	TaskName     string          `json:"task_name,omitempty"`
	Event        string          `json:"event"`
	URL          string          `json:"url"`
	Status       string          `json:"status"`
	HTTPStatus   int             `json:"http_status"`
	Attempts     int             `json:"attempts"`
	ResponseBody string          `json:"response_body,omitempty"`
	ErrorMessage string          `json:"error_message,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	DurationMs   int64           `json:"duration_ms"`
	CreatedAt    time.Time       `json:"created_at"`
}
type WebhookPayload struct {
	Event      string                  `json:"event"`
	DeliveryID string                  `json:"delivery_id"`
	Timestamp  string                  `json:"timestamp"`
	Tenant     string                  `json:"tenant"`
	Task       string                  `json:"task"`
	TeamID     string                  `json:"team_id,omitempty"`
	RunID      string                  `json:"run_id,omitempty"`
	SessionID  string                  `json:"session_id,omitempty"`
	Runner     string                  `json:"runner,omitempty"`
	Status     string                  `json:"status"`
	Prompt     string                  `json:"prompt,omitempty"`
	Content    string                  `json:"content,omitempty"`
	Artifacts  []protocol.ArtifactInfo `json:"artifacts,omitempty"`
	DurationMs int64                   `json:"duration_ms,omitempty"`
	Error      string                  `json:"error,omitempty"`
	ApprovalID string                  `json:"approval_id,omitempty"`
	ToolName   string                  `json:"tool_name,omitempty"`
	ToolInput  string                  `json:"tool_input,omitempty"`
	ExpiresAt  string                  `json:"expires_at,omitempty"`
}
type WebhookOutboxItem struct {
	ID            string            `json:"id"`
	TenantID      string            `json:"tenant_id"`
	WebhookID     string            `json:"webhook_id,omitempty"`
	RunID         string            `json:"run_id,omitempty"`
	TaskName      string            `json:"task_name,omitempty"`
	Event         string            `json:"event"`
	URL           string            `json:"url"`
	Secret        string            `json:"-"`
	Headers       map[string]string `json:"headers,omitempty"`
	Payload       json.RawMessage   `json:"payload"`
	Attempts      int               `json:"attempts"`
	MaxAttempts   int               `json:"max_attempts"`
	Status        string            `json:"status"`
	LastError     string            `json:"last_error,omitempty"`
	NextAttemptAt time.Time         `json:"next_attempt_at"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
}
type Skill struct {
	ID            string     `json:"id"`
	TenantID      string     `json:"tenant_id"`
	Slug          string     `json:"slug"`
	Name          string     `json:"name"`
	Description   string     `json:"description,omitempty"`
	Category      string     `json:"category,omitempty"`
	Content       string     `json:"content"`
	SourceType    string     `json:"source_type"`
	ExternalID    string     `json:"external_id,omitempty"`
	SourceURL     string     `json:"source_url,omitempty"`
	BundleURL     string     `json:"bundle_url,omitempty"`
	Version       string     `json:"version,omitempty"`
	SyncedAt      *time.Time `json:"synced_at,omitempty"`
	IsShared      bool       `json:"is_shared"`
	OwnerID       string     `json:"owner_id,omitempty"`
	OwnerUsername string     `json:"owner_username,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}
type UpsertSkillRequest struct {
	ID          string `json:"id,omitempty"`
	TenantID    string `json:"tenant_id,omitempty"`
	Slug        string `json:"slug,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category,omitempty"`
	Content     string `json:"content"`
	SourceType  string `json:"source_type,omitempty"`
	ExternalID  string `json:"external_id,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
	BundleURL   string `json:"bundle_url,omitempty"`
	Version     string `json:"version,omitempty"`
	IsShared    *bool  `json:"is_shared,omitempty"`
}
type MCPToolDescriptor struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema,omitempty"`
}
type MCPServer struct {
	ID                  string              `json:"id"`
	TenantID            string              `json:"tenant_id"`
	Slug                string              `json:"slug"`
	Name                string              `json:"name"`
	Description         string              `json:"description,omitempty"`
	Transport           string              `json:"transport"`
	Endpoint            string              `json:"endpoint,omitempty"`
	Command             string              `json:"command,omitempty"`
	Args                []string            `json:"args,omitempty"`
	Env                 map[string]string   `json:"env,omitempty"`
	Headers             map[string]string   `json:"headers,omitempty"`
	SecretName          string              `json:"secret_name,omitempty"`
	HasSecret           bool                `json:"has_secret"`
	AuthHeaderName      string              `json:"auth_header_name,omitempty"`
	AuthHeaderPrefix    string              `json:"auth_header_prefix,omitempty"`
	GatewayName         string              `json:"gateway_name,omitempty"`
	CachedTools         []MCPToolDescriptor `json:"cached_tools,omitempty"`
	DefaultAllowedTools []string            `json:"default_allowed_tools,omitempty"`
	SourceType          string              `json:"source_type"`
	ExternalID          string              `json:"external_id,omitempty"`
	SourceURL           string              `json:"source_url,omitempty"`
	Version             string              `json:"version,omitempty"`
	SyncedAt            *time.Time          `json:"synced_at,omitempty"`
	IsShared            bool                `json:"is_shared"`
	Enabled             bool                `json:"enabled"`
	OwnerID             string              `json:"owner_id,omitempty"`
	OwnerUsername       string              `json:"owner_username,omitempty"`
	CreatedAt           time.Time           `json:"created_at"`
	UpdatedAt           time.Time           `json:"updated_at"`
}
type UpsertMCPServerRequest struct {
	ID                  string            `json:"id,omitempty"`
	TenantID            string            `json:"tenant_id,omitempty"`
	Slug                string            `json:"slug,omitempty"`
	Name                string            `json:"name"`
	Description         string            `json:"description,omitempty"`
	Transport           string            `json:"transport"`
	Endpoint            string            `json:"endpoint,omitempty"`
	Command             string            `json:"command,omitempty"`
	Args                []string          `json:"args,omitempty"`
	Env                 map[string]string `json:"env,omitempty"`
	Headers             map[string]string `json:"headers,omitempty"`
	APIKey              string            `json:"api_key,omitempty"`
	AuthHeaderMode      string            `json:"auth_header_mode,omitempty"`
	AuthHeaderName      string            `json:"auth_header_name,omitempty"`
	AuthHeaderPrefix    string            `json:"auth_header_prefix,omitempty"`
	GatewayName         string            `json:"gateway_name,omitempty"`
	DefaultAllowedTools []string          `json:"default_allowed_tools,omitempty"`
	SourceType          string            `json:"source_type,omitempty"`
	ExternalID          string            `json:"external_id,omitempty"`
	SourceURL           string            `json:"source_url,omitempty"`
	Version             string            `json:"version,omitempty"`
	IsShared            *bool             `json:"is_shared,omitempty"`
	Enabled             *bool             `json:"enabled,omitempty"`
}
type SmartAgentMCPBinding struct {
	MCPID        string   `json:"mcp_id"`
	AllowedTools []string `json:"allowed_tools,omitempty"`
}
type SmartAgentCallableAgent struct {
	AgentID     string `json:"agent_id,omitempty"`
	AgentName   string `json:"agent_name,omitempty"`
	TaskName    string `json:"task_name,omitempty"`
	Description string `json:"description,omitempty"`
}
type SmartAgent struct {
	ID               string                    `json:"id"`
	Atespace         string                    `json:"atespace"`
	Name             string                    `json:"name"`
	Description      string                    `json:"description,omitempty"`
	Icon             string                    `json:"icon,omitempty"`
	Visibility       string                    `json:"visibility"`
	WelcomeMessage   string                    `json:"welcome_message,omitempty"`
	SuggestedPrompts []string                  `json:"suggested_prompts,omitempty"`
	TargetTask       string                    `json:"target_task,omitempty"`
	IsolationMode    string                    `json:"isolation_mode"`
	ModelConfigID    string                    `json:"model_config_id,omitempty"`
	WebSearch        *bool                     `json:"web_search,omitempty"`
	PromptMode       string                    `json:"prompt_mode"`
	SystemPrompt     string                    `json:"system_prompt,omitempty"`
	ToolPreset       string                    `json:"tool_preset"`
	EnabledTools     []string                  `json:"enabled_tools,omitempty"`
	ApprovalTools    []string                  `json:"approval_tools,omitempty"`
	SkillIDs         []string                  `json:"skill_ids,omitempty"`
	MCPBindings      []SmartAgentMCPBinding    `json:"mcp_bindings,omitempty"`
	CallableAgents   []SmartAgentCallableAgent `json:"callable_agents,omitempty"`
	ConfigVersion    int64                     `json:"config_version"`
	OwnerID          string                    `json:"owner_id,omitempty"`
	OwnerUsername    string                    `json:"owner_username,omitempty"`
	Online           bool                      `json:"online,omitempty"`
	CanEdit          bool                      `json:"can_edit,omitempty"`
	ModelName        string                    `json:"model_name,omitempty"`
	SkillCount       int                       `json:"skill_count,omitempty"`
	MCPCount         int                       `json:"mcp_count,omitempty"`
	CreatedAt        time.Time                 `json:"created_at"`
	UpdatedAt        time.Time                 `json:"updated_at"`
}
type UpsertSmartAgentRequest struct {
	ID               string                    `json:"id,omitempty"`
	Name             string                    `json:"name"`
	Description      string                    `json:"description,omitempty"`
	Icon             string                    `json:"icon,omitempty"`
	Visibility       string                    `json:"visibility,omitempty"`
	WelcomeMessage   string                    `json:"welcome_message,omitempty"`
	SuggestedPrompts []string                  `json:"suggested_prompts,omitempty"`
	TargetTask       string                    `json:"target_task,omitempty"`
	BaseRunner       string                    `json:"base_runner,omitempty"`
	IsolationMode    string                    `json:"isolation_mode,omitempty"`
	ModelConfigID    string                    `json:"model_config_id,omitempty"`
	WebSearch        *bool                     `json:"web_search,omitempty"`
	PromptMode       string                    `json:"prompt_mode,omitempty"`
	SystemPrompt     string                    `json:"system_prompt,omitempty"`
	ToolPreset       string                    `json:"tool_preset,omitempty"`
	EnabledTools     []string                  `json:"enabled_tools,omitempty"`
	ApprovalTools    []string                  `json:"approval_tools,omitempty"`
	ChangeNote       string                    `json:"change_note,omitempty"`
	SkillIDs         []string                  `json:"skill_ids,omitempty"`
	MCPBindings      []SmartAgentMCPBinding    `json:"mcp_bindings,omitempty"`
	CallableAgents   []SmartAgentCallableAgent `json:"callable_agents,omitempty"`
}
type SmartAgentPublicView struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description,omitempty"`
	Icon             string    `json:"icon,omitempty"`
	Visibility       string    `json:"visibility"`
	WelcomeMessage   string    `json:"welcome_message,omitempty"`
	SuggestedPrompts []string  `json:"suggested_prompts,omitempty"`
	ToolPreset       string    `json:"tool_preset"`
	Online           bool      `json:"online"`
	SkillCount       int       `json:"skill_count"`
	MCPCount         int       `json:"mcp_count"`
	ModelName        string    `json:"model_name,omitempty"`
	WebSearch        *bool     `json:"web_search,omitempty"`
	OwnerUsername    string    `json:"owner_username,omitempty"`
	CanEdit          bool      `json:"can_edit,omitempty"`
	UpdatedAt        time.Time `json:"updated_at"`
}
type SmartAgentInvokeResult struct {
	AgentID       string                  `json:"agent_id"`
	AgentName     string                  `json:"agent_name"`
	RunID         string                  `json:"run_id"`
	TraceID       string                  `json:"trace_id,omitempty"`
	SessionID     string                  `json:"session_id"`
	Status        string                  `json:"status"`
	Content       string                  `json:"content,omitempty"`
	Steps         []TranscriptStep        `json:"steps,omitempty"`
	Artifacts     []protocol.ArtifactInfo `json:"artifacts,omitempty"`
	DurationMs    int64                   `json:"duration_ms,omitempty"`
	FirstTokenMs  int64                   `json:"first_token_ms,omitempty"`
	InputTokens   int64                   `json:"input_tokens,omitempty"`
	OutputTokens  int64                   `json:"output_tokens,omitempty"`
	EstimatedCost float64                 `json:"estimated_cost,omitempty"`
	CostCurrency  string                  `json:"cost_currency,omitempty"`
	CallbackURL   string                  `json:"callback_url,omitempty"`
	Error         string                  `json:"error,omitempty"`
}
type ToolApproval struct {
	ID             string     `json:"id"`
	RunID          string     `json:"run_id"`
	Atespace       string     `json:"atespace"`
	TaskName       string     `json:"task_name"`
	SmartAgentID   string     `json:"smart_agent_id,omitempty"`
	ToolName       string     `json:"tool_name"`
	ToolInput      string     `json:"tool_input,omitempty"`
	Status         string     `json:"status"`
	DecisionBy     string     `json:"decision_by,omitempty"`
	DecisionReason string     `json:"decision_reason,omitempty"`
	ExpiresAt      time.Time  `json:"expires_at"`
	CreatedAt      time.Time  `json:"created_at"`
	DecidedAt      *time.Time `json:"decided_at,omitempty"`
}
type ApprovalDecisionRequest struct {
	Approved bool   `json:"approved"`
	Reason   string `json:"reason,omitempty"`
}
type SmartAgentVersion struct {
	AgentID    string     `json:"agent_id"`
	Version    int64      `json:"version"`
	Snapshot   SmartAgent `json:"snapshot"`
	EditedBy   string     `json:"edited_by,omitempty"`
	ChangeNote string     `json:"change_note,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}
type RollbackSmartAgentRequest struct {
	ChangeNote string `json:"change_note,omitempty"`
}
