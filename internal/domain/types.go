package domain

import (
	"errors"
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrUnauthorized    = errors.New("unauthorized")
	ErrForbidden       = errors.New("forbidden")
	ErrNotFound        = errors.New("not found")
	ErrConflict        = errors.New("conflict")
	ErrUnavailable     = errors.New("service unavailable")
	ErrTimeout         = errors.New("timeout")
	ErrUpstream        = errors.New("upstream error")
	ErrRateLimited     = errors.New("rate limit exceeded")
	ErrQuotaExceeded   = errors.New("quota exceeded")
)

const (
	RunSourceUIChat               = "ui_chat"
	RunSourceAPIInvoke            = "api_invoke"
	RunSourceA2A                  = "a2a"
	RunSourceOpenAI               = "openai"
	RunSourceTeam                 = "team"
	RunSourceCollab               = "collab"
	RunSourceTrigger              = "trigger"
	WebhookEventCompleted         = "run.completed"
	WebhookEventFailed            = "run.failed"
	WebhookEventCanceled          = "run.canceled"
	WebhookEventApprovalRequested = "approval.requested"
	WebhookEventPing              = "webhook.ping"
)

type TemplateFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}
type TemplateSkill struct {
	Name      string `json:"name"`
	Content   string `json:"content"`
	BundleURL string `json:"bundle_url,omitempty"`
}
type AgentTemplate struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Badge            string          `json:"badge,omitempty"`
	Description      string          `json:"description,omitempty"`
	Protocol         string          `json:"protocol,omitempty"`
	Session          string          `json:"session,omitempty"`
	BaseRunner       string          `json:"base_runner,omitempty"`
	Image            string          `json:"image,omitempty"`
	DefaultImage     string          `json:"default_image"`
	DefaultWorkspace string          `json:"default_workspace"`
	DefaultModel     string          `json:"default_model,omitempty"`
	Command          string          `json:"command,omitempty"`
	SystemPrompt     string          `json:"system_prompt,omitempty"`
	MCPJSON          string          `json:"mcp_json,omitempty"`
	MCPBindings      []MCPBinding    `json:"mcp_bindings,omitempty"`
	SkillIDs         []string        `json:"skill_ids,omitempty"`
	Skills           []TemplateSkill `json:"skills,omitempty"`
	Files            []TemplateFile  `json:"files,omitempty"`
	FilesCount       int             `json:"files_count,omitempty"`
	SkillsCount      int             `json:"skills_count,omitempty"`
	Builtin          bool            `json:"builtin"`
	DeveloperOnly    bool            `json:"developer_only,omitempty"`
	TenantID         string          `json:"tenant_id,omitempty"`
	IsShared         bool            `json:"is_shared,omitempty"`
	OwnerID          string          `json:"owner_id,omitempty"`
	OwnerUsername    string          `json:"owner_username,omitempty"`
	CreatedAt        *time.Time      `json:"created_at,omitempty"`
}
type CreateGatewayRequest struct {
	Name          string   `json:"name" required:"true"`
	Atespace      string   `json:"atespace"`
	AIHostname    string   `json:"ai_hostname"`
	APIKey        string   `json:"api_key"`
	SecretName    string   `json:"secret_name"`
	SecretKey     string   `json:"secret_key"`
	HeaderName    string   `json:"header_name"`
	HeaderPrefix  string   `json:"header_prefix"`
	GitHostname   string   `json:"git_hostname,omitempty"`
	GitUsername   string   `json:"git_username,omitempty"`
	GitToken      string   `json:"git_token,omitempty"`
	GitSecretName string   `json:"git_secret_name,omitempty"`
	GitHeaderMode string   `json:"git_header_mode,omitempty"`
	ExtraHTTPS    []string `json:"extra_https"`
	ExtraHTTP     []string `json:"extra_http"`
	AllowDevNet   *bool    `json:"allow_dev_net"`
	AllowPlatform *bool    `json:"allow_platform"`
}
type WorkspaceGitRepo struct {
	Name     string `json:"name,omitempty"`
	Repo     string `json:"repo"`
	Dir      string `json:"dir,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Depth    int    `json:"depth,omitempty"`
	Username string `json:"username,omitempty"`
	Token    string `json:"token,omitempty"`
}
type WorkspaceUploadBundle struct {
	BundleID    string   `json:"bundle_id"`
	TargetDir   string   `json:"target_dir,omitempty"`
	FileCount   int      `json:"file_count,omitempty"`
	TotalBytes  int64    `json:"total_bytes,omitempty"`
	SampleFiles []string `json:"sample_files,omitempty"`
}
type WorkspaceMount struct {
	Name         string `json:"name"`
	Provider     string `json:"provider,omitempty"`
	Bucket       string `json:"bucket"`
	Prefix       string `json:"prefix,omitempty"`
	MountPath    string `json:"mount_path,omitempty"`
	Mode         string `json:"mode,omitempty"`
	EnvProfileID string `json:"env_profile_id,omitempty"`
}
type CreateWorkspaceRequest struct {
	Name          string                  `json:"name" required:"true"`
	Atespace      string                  `json:"atespace"`
	Overwrite     bool                    `json:"overwrite,omitempty"`
	Description   string                  `json:"description,omitempty"`
	GatewayName   string                  `json:"gateway_name"`
	BaseRunner    string                  `json:"base_runner,omitempty"`
	Image         string                  `json:"image"`
	CPULimit      string                  `json:"cpu_limit,omitempty"`
	MemoryLimit   string                  `json:"memory_limit,omitempty"`
	AgentsMD      string                  `json:"agents_md"`
	GitRepos      []WorkspaceGitRepo      `json:"git_repos,omitempty"`
	UploadBundles []WorkspaceUploadBundle `json:"upload_bundles,omitempty"`
	SetupCommands []string                `json:"setup_commands,omitempty"`
	StartupScript string                  `json:"startup_script,omitempty"`
	EnvProfileIDs []string                `json:"env_profile_ids,omitempty"`
	Mounts        []WorkspaceMount        `json:"mounts,omitempty"`
	Files         []TemplateFile          `json:"files,omitempty"`
}
type UserWorkspaceRecord struct {
	Atespace      string                  `json:"atespace"`
	Name          string                  `json:"name"`
	Description   string                  `json:"description,omitempty"`
	GatewayName   string                  `json:"gateway_name"`
	BaseRunner    string                  `json:"base_runner,omitempty"`
	Image         string                  `json:"image"`
	CPULimit      string                  `json:"cpu_limit"`
	MemoryLimit   string                  `json:"memory_limit"`
	AgentsMD      string                  `json:"agents_md,omitempty"`
	GitRepos      []WorkspaceGitRepo      `json:"git_repos,omitempty"`
	UploadBundles []WorkspaceUploadBundle `json:"upload_bundles,omitempty"`
	SetupCommands []string                `json:"setup_commands,omitempty"`
	StartupScript string                  `json:"startup_script,omitempty"`
	EnvProfileIDs []string                `json:"env_profile_ids,omitempty"`
	Mounts        []WorkspaceMount        `json:"mounts,omitempty"`
	Files         []TemplateFile          `json:"files,omitempty"`
	OwnerID       string                  `json:"owner_id,omitempty"`
	OwnerUsername string                  `json:"owner_username,omitempty"`
	CreatedAt     time.Time               `json:"created_at"`
}
type TaskOwnerRecord struct {
	Atespace      string    `json:"atespace"`
	TaskName      string    `json:"task_name"`
	OwnerID       string    `json:"owner_id"`
	OwnerUsername string    `json:"owner_username"`
	CreatedAt     time.Time `json:"created_at"`
}
type ModelConfig struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	APIProtocol      string    `json:"api_protocol"`
	BaseURL          string    `json:"base_url"`
	ModelID          string    `json:"model_id"`
	GatewayName      string    `json:"gateway_name"`
	SecretName       string    `json:"secret_name,omitempty"`
	HeaderName       string    `json:"header_name"`
	HeaderPrefix     string    `json:"header_prefix"`
	ContextWindow    int       `json:"context_window"`
	MaxTokens        int       `json:"max_tokens"`
	Reasoning        bool      `json:"reasoning"`
	ReasoningEffort  string    `json:"reasoning_effort,omitempty"`
	WebSearch        bool      `json:"web_search"`
	InputPricePer1M  float64   `json:"input_price_per_1m"`
	OutputPricePer1M float64   `json:"output_price_per_1m"`
	PriceCurrency    string    `json:"price_currency"`
	IsDefault        bool      `json:"is_default"`
	OwnerID          string    `json:"owner_id,omitempty"`
	OwnerUsername    string    `json:"owner_username,omitempty"`
	TenantID         string    `json:"tenant_id,omitempty"`
	IsShared         bool      `json:"is_shared"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}
type UpsertModelConfigRequest struct {
	ID               string   `json:"id,omitempty"`
	Name             string   `json:"name,omitempty"`
	Atespace         string   `json:"atespace,omitempty"`
	APIProtocol      string   `json:"api_protocol,omitempty"`
	BaseURL          string   `json:"base_url" required:"true"`
	ModelID          string   `json:"model_id" required:"true"`
	GatewayName      string   `json:"gateway_name,omitempty"`
	APIKey           string   `json:"api_key,omitempty"`
	SecretName       string   `json:"secret_name,omitempty"`
	AuthHeaderMode   string   `json:"auth_header_mode,omitempty"`
	HeaderName       string   `json:"header_name,omitempty"`
	HeaderPrefix     string   `json:"header_prefix,omitempty"`
	ContextWindow    int      `json:"context_window,omitempty"`
	MaxTokens        int      `json:"max_tokens,omitempty"`
	Reasoning        *bool    `json:"reasoning,omitempty"`
	ReasoningEffort  *string  `json:"reasoning_effort,omitempty"`
	WebSearch        *bool    `json:"web_search,omitempty"`
	InputPricePer1M  *float64 `json:"input_price_per_1m,omitempty"`
	OutputPricePer1M *float64 `json:"output_price_per_1m,omitempty"`
	PriceCurrency    string   `json:"price_currency,omitempty"`
	IsDefault        bool     `json:"is_default,omitempty"`
	IsShared         *bool    `json:"is_shared,omitempty"`
}
type TestModelConfigRequest struct {
	ID              string `json:"id,omitempty"`
	Atespace        string `json:"atespace,omitempty"`
	APIProtocol     string `json:"api_protocol,omitempty"`
	BaseURL         string `json:"base_url,omitempty"`
	ModelID         string `json:"model_id,omitempty"`
	APIKey          string `json:"api_key,omitempty"`
	AuthHeaderMode  string `json:"auth_header_mode,omitempty"`
	HeaderName      string `json:"header_name,omitempty"`
	HeaderPrefix    string `json:"header_prefix,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	Prompt          string `json:"prompt,omitempty"`
}
type TestModelConfigResult struct {
	OK           bool   `json:"ok"`
	ModelID      string `json:"model_id"`
	APIProtocol  string `json:"api_protocol"`
	BaseURL      string `json:"base_url"`
	Reply        string `json:"reply,omitempty"`
	LatencyMs    int64  `json:"latency_ms"`
	FirstTokenMs int64  `json:"first_token_ms,omitempty"`
	InputTokens  int64  `json:"input_tokens,omitempty"`
	OutputTokens int64  `json:"output_tokens,omitempty"`
	Error        string `json:"error,omitempty"`
}
type CreateTaskRequest struct {
	Name                string            `json:"name" required:"true"`
	Atespace            string            `json:"atespace"`
	Overwrite           bool              `json:"overwrite,omitempty"`
	WorkspaceName       string            `json:"workspace_name"`
	WorkspacePath       string            `json:"workspace_path,omitempty"`
	CPULimit            string            `json:"cpu_limit,omitempty"`
	MemoryLimit         string            `json:"memory_limit,omitempty"`
	GatewayName         string            `json:"gateway_name"`
	Runner              string            `json:"runner"`
	CLICommand          string            `json:"cli_command"`
	ModelConfigID       string            `json:"model_config_id,omitempty"`
	Model               string            `json:"model"`
	ReasoningEffort     *string           `json:"reasoning_effort,omitempty"`
	SystemPrompt        string            `json:"system_prompt"`
	ToolPreset          string            `json:"tool_preset,omitempty"`
	EnabledTools        []string          `json:"enabled_tools,omitempty"`
	ApprovalTools       []string          `json:"approval_tools,omitempty"`
	ToolPermissions     map[string]string `json:"tool_permissions,omitempty"`
	SkillIDs            []string          `json:"skill_ids,omitempty"`
	MemoryIDs           []string          `json:"memory_ids,omitempty"`
	MCPBindings         []MCPBinding      `json:"mcp_bindings,omitempty"`
	MCPJSON             string            `json:"mcp_json,omitempty"`
	Skills              []TemplateSkill   `json:"skills,omitempty"`
	EnableCollab        bool              `json:"enable_collab,omitempty"`
	CollabAllowedAgents []string          `json:"collab_allowed_agents,omitempty"`
	Offline             *bool             `json:"offline,omitempty"`
	WebSearch           *bool             `json:"web_search,omitempty"`
	TeamID              string            `json:"team_id,omitempty"`
	Goal                string            `json:"goal"`
	AutoResume          *bool             `json:"auto_resume"`
	EnvProfileIDs       []string          `json:"env_profile_ids,omitempty"`
	ExtraEnv            map[string]string `json:"extra_env"`
}
type ChatRequest struct {
	Message         string                   `json:"message,omitempty"`
	SessionID       string                   `json:"session_id,omitempty"`
	Model           string                   `json:"model,omitempty"`
	ReasoningEffort string                   `json:"reasoning_effort,omitempty"`
	WorkspaceName   string                   `json:"workspace_name,omitempty"`
	EnvProfileIDs   []string                 `json:"env_profile_ids,omitempty"`
	AutoResume      *bool                    `json:"auto_resume,omitempty"`
	Attachments     []protocol.Attachment    `json:"attachments,omitempty"`
	ResponseFormat  *protocol.ResponseFormat `json:"response_format,omitempty"`
}
type InvokeRequest struct {
	Message         string                   `json:"message,omitempty"`
	SessionID       string                   `json:"session_id,omitempty"`
	Model           string                   `json:"model,omitempty"`
	ReasoningEffort string                   `json:"reasoning_effort,omitempty"`
	WorkspaceName   string                   `json:"workspace_name,omitempty"`
	EnvProfileIDs   []string                 `json:"env_profile_ids,omitempty"`
	AutoResume      *bool                    `json:"auto_resume,omitempty"`
	TimeoutSeconds  int                      `json:"timeout_seconds,omitempty"`
	InputArtifacts  []string                 `json:"input_artifacts,omitempty"`
	Attachments     []protocol.Attachment    `json:"attachments,omitempty"`
	ResponseFormat  *protocol.ResponseFormat `json:"response_format,omitempty"`
	Async           bool                     `json:"async,omitempty"`
	CallbackURL     string                   `json:"callback_url,omitempty"`
	CallbackSecret  string                   `json:"callback_secret,omitempty"`
	CallbackHeaders map[string]string        `json:"callback_headers,omitempty"`
}
type TaskSessionSummary struct {
	SessionID           string            `json:"session_id"`
	Title               string            `json:"title,omitempty"`
	EndUserID           string            `json:"end_user_id,omitempty"`
	WorkspaceName       string            `json:"workspace_name,omitempty"`
	SandboxIsolation    string            `json:"sandbox_isolation,omitempty"`
	SnapshotKey         string            `json:"snapshot_key,omitempty"`
	SnapshotSize        int64             `json:"snapshot_size,omitempty"`
	SnapshotUpdatedAt   *time.Time        `json:"snapshot_updated_at,omitempty"`
	MemoryIDs           []string          `json:"memory_ids,omitempty"`
	EnvProfileIDs       []string          `json:"env_profile_ids,omitempty"`
	ExtraEnv            map[string]string `json:"extra_env,omitempty"`
	SkillIDs            []string          `json:"skill_ids,omitempty"`
	MCPBindings         []MCPBinding      `json:"mcp_bindings,omitempty"`
	SystemPrompt        string            `json:"system_prompt,omitempty"`
	SystemPromptMode    string            `json:"system_prompt_mode,omitempty"`
	CollabEnabled       *bool             `json:"collab_enabled,omitempty"`
	CollabAllowedAgents []string          `json:"collab_allowed_agents,omitempty"`
	ModelConfigID       string            `json:"model_config_id,omitempty"`
	ReasoningEffort     string            `json:"reasoning_effort,omitempty"`
	MaxSteps            int               `json:"max_steps,omitempty"`
	MessageCount        int               `json:"message_count"`
	LastMessage         string            `json:"last_message,omitempty"`
	LastUpdatedAt       time.Time         `json:"last_updated_at"`
}
type TurnMessage struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // progress | final
	Content   string    `json:"content"`
	Step      int       `json:"step,omitempty"`
	Timestamp time.Time `json:"timestamp,omitempty"`
}
type TranscriptStep struct {
	Kind       string `json:"kind"`
	Step       int    `json:"step,omitempty"`
	Tool       string `json:"tool,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Input      string `json:"input,omitempty"`
	Content    string `json:"content,omitempty"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
}
type TranscriptMessage struct {
	Role          string                  `json:"role"`
	Runner        string                  `json:"runner,omitempty"`
	RunID         string                  `json:"run_id,omitempty"`
	TraceID       string                  `json:"trace_id,omitempty"`
	Source        string                  `json:"source,omitempty"`
	Model         string                  `json:"model,omitempty"`
	DurationMs    int64                   `json:"duration_ms,omitempty"`
	FirstTokenMs  int64                   `json:"first_token_ms,omitempty"`
	InputTokens   int64                   `json:"input_tokens,omitempty"`
	OutputTokens  int64                   `json:"output_tokens,omitempty"`
	EstimatedCost float64                 `json:"estimated_cost,omitempty"`
	CostCurrency  string                  `json:"cost_currency,omitempty"`
	Content       string                  `json:"content,omitempty"`
	Messages      []TurnMessage           `json:"messages,omitempty"`
	CurrentStep   string                  `json:"current_step,omitempty"`
	StepSummary   string                  `json:"step_summary,omitempty"`
	Steps         []TranscriptStep        `json:"steps,omitempty"`
	Artifacts     []protocol.ArtifactInfo `json:"artifacts,omitempty"`
	Timestamp     time.Time               `json:"timestamp"`
}
type InvokeResult struct {
	Task          string                  `json:"task"`
	Atespace      string                  `json:"atespace"`
	ReqID         string                  `json:"req_id"`
	RunID         string                  `json:"run_id,omitempty"`
	TraceID       string                  `json:"trace_id,omitempty"`
	Status        string                  `json:"status,omitempty"`
	Runner        string                  `json:"runner"`
	Model         string                  `json:"model,omitempty"`
	SessionID     string                  `json:"session_id"`
	EndUserID     string                  `json:"end_user_id,omitempty"`
	Content       string                  `json:"content"`
	Messages      []TurnMessage           `json:"messages,omitempty"`
	CurrentPhase  string                  `json:"current_phase,omitempty"`
	CurrentStep   string                  `json:"current_step,omitempty"`
	StepCount     int                     `json:"step_count,omitempty"`
	StepSummary   string                  `json:"step_summary,omitempty"`
	Steps         []TranscriptStep        `json:"steps"`
	Artifacts     []protocol.ArtifactInfo `json:"artifacts"`
	DurationMs    int64                   `json:"duration_ms"`
	FirstTokenMs  int64                   `json:"first_token_ms,omitempty"`
	InputTokens   int64                   `json:"input_tokens,omitempty"`
	OutputTokens  int64                   `json:"output_tokens,omitempty"`
	EstimatedCost float64                 `json:"estimated_cost,omitempty"`
	CostCurrency  string                  `json:"cost_currency,omitempty"`
	CallbackURL   string                  `json:"callback_url,omitempty"`
	Error         string                  `json:"error,omitempty"`
}
