package domain

import "time"

// MemorySourceSession records provenance of a session consolidated into a Memory document via Dreaming.
type MemorySourceSession struct {
	Atespace         string `json:"atespace,omitempty"`
	TaskName         string `json:"task_name"`
	SessionID        string `json:"session_id"`
	StorageSessionID string `json:"storage_session_id,omitempty"`
	EndUserID        string `json:"end_user_id,omitempty"`
	SmartAgentID     string `json:"smart_agent_id,omitempty"`
	SmartAgentName   string `json:"smart_agent_name,omitempty"`
	Title            string `json:"title,omitempty"`
}

// Memory represents a versioned Markdown memory document that can be uploaded, edited, dreamed from sessions, and mounted onto sessions.
type Memory struct {
	EndUserID      string                `json:"end_user_id,omitempty"`
	ID             string                `json:"id"`
	TenantID       string                `json:"tenant_id,omitempty"`
	Slug           string                `json:"slug"`
	Name           string                `json:"name"`
	Description    string                `json:"description,omitempty"`
	Summary        string                `json:"summary,omitempty"`
	Content        string                `json:"content"`
	Category       string                `json:"category"`    // general | preferences | project | sop | uploaded
	InjectMode     string                `json:"inject_mode"` // auto | inline | on_demand
	SourceSessions []MemorySourceSession `json:"source_sessions,omitempty"`
	Version        int64                 `json:"version"`
	IsShared       bool                  `json:"is_shared"`
	OwnerID        string                `json:"owner_id,omitempty"`
	OwnerUsername  string                `json:"owner_username,omitempty"`
	CreatedAt      time.Time             `json:"created_at"`
	UpdatedAt      time.Time             `json:"updated_at"`
}

// MemoryMount contains only the columns needed by the bridge. ReadKey rotates with each version.
type MemoryMount struct {
	ID, TenantID, EndUserID, Slug, Name, Description, Summary, Content, InjectMode, ReadKey string
	IsShared                                                                                bool
}

// MemoryVersion stores a point-in-time snapshot of a Memory document for diffing and rollback.
type MemoryVersion struct {
	MemoryID    string    `json:"memory_id"`
	Version     int64     `json:"version"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Summary     string    `json:"summary,omitempty"`
	Content     string    `json:"content"`
	ChangeNote  string    `json:"change_note,omitempty"`
	UpdatedBy   string    `json:"updated_by,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// UpsertMemoryRequest creates or updates a Memory document (via editor, API, or .md upload).
type UpsertMemoryRequest struct {
	ID              string                `json:"id,omitempty"`
	Slug            string                `json:"slug,omitempty"`
	Name            string                `json:"name"`
	Description     string                `json:"description,omitempty"`
	Summary         string                `json:"summary,omitempty"`
	Content         string                `json:"content"`
	Category        string                `json:"category,omitempty"`
	InjectMode      string                `json:"inject_mode,omitempty"`
	SourceSessions  []MemorySourceSession `json:"source_sessions,omitempty"`
	ChangeNote      string                `json:"change_note,omitempty"`
	ExpectedVersion int64                 `json:"expected_version,omitempty"`
	IsShared        *bool                 `json:"is_shared,omitempty"`
}

// DreamMemoryRequest schedules an async PostgreSQL-backed Dreaming job over selected sessions.
type DreamMemoryRequest struct {
	Sessions       []MemorySourceSession `json:"sessions"`
	TargetMemoryID string                `json:"target_memory_id,omitempty"`
	ModelConfigID  string                `json:"model_config_id,omitempty"`
	Template       string                `json:"template,omitempty"` // general | preferences | project | sop
	Instruction    string                `json:"instruction,omitempty"`
	AutoSave       bool                  `json:"auto_save,omitempty"`
	MemoryName     string                `json:"memory_name,omitempty"`
}

// MemoryDreamJob tracks an asynchronous Dreaming consolidation job in PostgreSQL.
type MemoryDreamJob struct {
	ID                  string                `json:"id"`
	TenantID            string                `json:"tenant_id"`
	EndUserID           string                `json:"end_user_id,omitempty"`
	Status              string                `json:"status"` // pending | running | completed | failed
	Sessions            []MemorySourceSession `json:"sessions"`
	TargetMemoryID      string                `json:"target_memory_id,omitempty"`
	TargetMemoryVersion int64                 `json:"target_memory_version,omitempty"`
	ModelConfigID       string                `json:"model_config_id,omitempty"`
	Template            string                `json:"template,omitempty"`
	Instruction         string                `json:"instruction,omitempty"`
	AutoSave            bool                  `json:"auto_save"`
	MemoryName          string                `json:"memory_name,omitempty"`
	ResultName          string                `json:"result_name,omitempty"`
	ResultDescription   string                `json:"result_description,omitempty"`
	ResultSummary       string                `json:"result_summary,omitempty"`
	ResultContent       string                `json:"result_content,omitempty"`
	PreviousContent     string                `json:"previous_content,omitempty"`
	SavedMemoryID       string                `json:"saved_memory_id,omitempty"`
	ErrorMessage        string                `json:"error_message,omitempty"`
	InputTokens         int64                 `json:"input_tokens,omitempty"`
	OutputTokens        int64                 `json:"output_tokens,omitempty"`
	OwnerID             string                `json:"owner_id,omitempty"`
	OwnerUsername       string                `json:"owner_username,omitempty"`
	CreatedAt           time.Time             `json:"created_at"`
	UpdatedAt           time.Time             `json:"updated_at"`
	FinishedAt          *time.Time            `json:"finished_at,omitempty"`
}

// SessionConfig holds per-session configuration for reused-instance sessions (memories, env overrides, tools, step budget).
type SessionConfig struct {
	Title         string                 `json:"title,omitempty"`
	MemoryIDs     []string               `json:"memory_ids,omitempty"`
	EnvProfileIDs []string               `json:"env_profile_ids,omitempty"`
	ExtraEnv      map[string]string      `json:"extra_env,omitempty"`
	SkillIDs      []string               `json:"skill_ids,omitempty"`
	MCPBindings   []SmartAgentMCPBinding `json:"mcp_bindings,omitempty"`
	SystemPrompt  string                 `json:"system_prompt,omitempty"`
	ModelConfigID string                 `json:"model_config_id,omitempty"`
	MaxSteps      int                    `json:"max_steps,omitempty"`
}

// CreateSessionRequest creates a new session on an existing task instance with optional title, memories, tools, and env overrides.
type CreateSessionRequest struct {
	SessionID     string                 `json:"session_id,omitempty"`
	Title         string                 `json:"title,omitempty"`
	MemoryIDs     []string               `json:"memory_ids,omitempty"`
	EnvProfileIDs []string               `json:"env_profile_ids,omitempty"`
	ExtraEnv      map[string]string      `json:"extra_env,omitempty"`
	SkillIDs      []string               `json:"skill_ids,omitempty"`
	MCPBindings   []SmartAgentMCPBinding `json:"mcp_bindings,omitempty"`
	SystemPrompt  string                 `json:"system_prompt,omitempty"`
	ModelConfigID string                 `json:"model_config_id,omitempty"`
	MaxSteps      int                    `json:"max_steps,omitempty"`
}
