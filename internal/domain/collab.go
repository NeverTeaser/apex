package domain

import (
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

type TeamExpert struct {
	Name          string       `json:"name" required:"true"`
	Title         string       `json:"title,omitempty"`
	Description   string       `json:"description,omitempty"`
	SystemPrompt  string       `json:"system_prompt,omitempty"`
	Runner        string       `json:"runner,omitempty"`
	ModelConfigID string       `json:"model_config_id,omitempty"`
	Model         string       `json:"model,omitempty"`
	SkillIDs      []string     `json:"skill_ids,omitempty"`
	MCPBindings   []MCPBinding `json:"mcp_bindings,omitempty"`
	AutoJoin      bool         `json:"auto_join,omitempty"`
}

type AgentTeam struct {
	ID               string       `json:"id"`
	Name             string       `json:"name"`
	Description      string       `json:"description,omitempty"`
	Atespace         string       `json:"atespace"`
	GatewayName      string       `json:"gateway_name"`
	WorkspaceName    string       `json:"workspace_name,omitempty"`
	WorkspacePath    string       `json:"workspace_path,omitempty"`
	LeaderRunner     string       `json:"leader_runner"`
	LeaderTask       string       `json:"leader_task"`
	LeaderModel      string       `json:"leader_model,omitempty"`
	ModelConfigID    string       `json:"model_config_id,omitempty"`
	LeaderOnline     bool         `json:"leader_online"`
	AllowedTemplates []string     `json:"allowed_templates,omitempty"`
	Roster           []TeamExpert `json:"roster,omitempty"`
	MaxSubagents     int          `json:"max_subagents"`
	MaxCalls         int          `json:"max_calls"`
	BoardCount       int          `json:"board_count,omitempty"`
	OwnerID          string       `json:"owner_id,omitempty"`
	OwnerUsername    string       `json:"owner_username,omitempty"`
	CreatedAt        time.Time    `json:"created_at"`
}
type CreateTeamRequest struct {
	ID               string       `json:"id"`
	Name             string       `json:"name" required:"true"`
	Description      string       `json:"description,omitempty"`
	Atespace         string       `json:"atespace,omitempty"`
	GatewayName      string       `json:"gateway_name,omitempty"`
	WorkspaceName    string       `json:"workspace_name,omitempty"`
	WorkspacePath    string       `json:"workspace_path,omitempty"`
	LeaderRunner     string       `json:"leader_runner,omitempty"`
	LeaderModel      string       `json:"leader_model,omitempty"`
	ModelConfigID    string       `json:"model_config_id,omitempty"`
	AllowedTemplates []string     `json:"allowed_templates,omitempty"`
	Roster           []TeamExpert `json:"roster,omitempty"`
	MaxSubagents     int          `json:"max_subagents,omitempty"`
	MaxCalls         int          `json:"max_calls,omitempty"`
}
type UpdateTeamRequest struct {
	Name             *string       `json:"name,omitempty"`
	Description      *string       `json:"description,omitempty"`
	GatewayName      *string       `json:"gateway_name,omitempty"`
	WorkspaceName    *string       `json:"workspace_name,omitempty"`
	WorkspacePath    *string       `json:"workspace_path,omitempty"`
	LeaderModel      *string       `json:"leader_model,omitempty"`
	ModelConfigID    *string       `json:"model_config_id,omitempty"`
	AllowedTemplates *[]string     `json:"allowed_templates,omitempty"`
	Roster           *[]TeamExpert `json:"roster,omitempty"`
	MaxSubagents     *int          `json:"max_subagents,omitempty"`
	MaxCalls         *int          `json:"max_calls,omitempty"`
}
type RunTeamRequest struct {
	Goal            string            `json:"goal" required:"true"`
	SessionID       string            `json:"session_id,omitempty"`
	TimeoutSeconds  int               `json:"timeout_seconds,omitempty"`
	Async           bool              `json:"async,omitempty"`
	CallbackURL     string            `json:"callback_url,omitempty"`
	CallbackSecret  string            `json:"callback_secret,omitempty"`
	CallbackHeaders map[string]string `json:"callback_headers,omitempty"`
}
type TeamBoardMessage struct {
	ID         string                  `json:"id"`
	TeamID     string                  `json:"team_id"`
	SessionID  string                  `json:"session_id,omitempty"`
	Kind       string                  `json:"kind"`
	From       string                  `json:"from"`
	To         string                  `json:"to,omitempty"`
	Template   string                  `json:"template,omitempty"`
	Content    string                  `json:"content"`
	Artifacts  []protocol.ArtifactInfo `json:"artifacts,omitempty"`
	DurationMs int64                   `json:"duration_ms,omitempty"`
	Timestamp  time.Time               `json:"timestamp"`
}
type TeamSessionSummary struct {
	SessionID      string    `json:"session_id"`
	Title          string    `json:"title,omitempty"`
	Status         string    `json:"status"`
	RoundCount     int       `json:"round_count"`
	MessageCount   int       `json:"message_count"`
	LastActivityAt time.Time `json:"last_activity_at"`
	CreatedAt      time.Time `json:"created_at"`
}
type CollabAgentCard struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	AgentID     string `json:"agent_id,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Runner      string `json:"runner,omitempty"`
	Model       string `json:"model,omitempty"`
}
type CollabCallRequest struct {
	CallerTask         string   `json:"caller_task"`
	CallerSessionID    string   `json:"caller_session_id,omitempty"`
	CallerAgentID      string   `json:"caller_agent_id,omitempty"`
	CallerAgentName    string   `json:"caller_agent_name,omitempty"`
	Atespace           string   `json:"atespace,omitempty"`
	TeamID             string   `json:"team_id,omitempty"`
	ParentRunID        string   `json:"parent_run_id,omitempty"`
	TraceID            string   `json:"trace_id,omitempty"`
	CallDepth          int      `json:"call_depth,omitempty"`
	TargetAgentID      string   `json:"target_agent_id,omitempty"`
	TargetTemplate     string   `json:"target_template,omitempty"`
	TaskName           string   `json:"task_name,omitempty"`
	WorkspaceName      string   `json:"workspace_name,omitempty"`
	WorkspacePath      string   `json:"workspace_path,omitempty"`
	Prompt             string   `json:"prompt"`
	InputArtifacts     []string `json:"input_artifacts,omitempty"`
	TimeoutSeconds     int      `json:"timeout_seconds,omitempty"`
	IdleTimeoutSeconds int      `json:"idle_timeout_seconds,omitempty"`
	Async              bool     `json:"async,omitempty"`
}
type CollabCallResult struct {
	RunID           string                  `json:"run_id,omitempty"`
	Status          string                  `json:"status,omitempty"`
	TargetAgentID   string                  `json:"target_agent_id,omitempty"`
	TargetAgentName string                  `json:"target_agent_name,omitempty"`
	WorkerTask      string                  `json:"worker_task"`
	Template        string                  `json:"template,omitempty"`
	Runner          string                  `json:"runner"`
	Content         string                  `json:"content"`
	Artifacts       []protocol.ArtifactInfo `json:"artifacts"`
	DurationMs      int64                   `json:"duration_ms"`
	IdleSeconds     int64                   `json:"idle_seconds,omitempty"`
	ElapsedSeconds  int64                   `json:"elapsed_seconds,omitempty"`
	EventCount      int                     `json:"event_count,omitempty"`
	LastStep        string                  `json:"last_step,omitempty"`
	Error           string                  `json:"error,omitempty"`
}
