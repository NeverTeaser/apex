package sdk

import "time"

type (
	MemorySourceSession struct {
		StorageSessionID string `json:"storage_session_id,omitempty"`
		EndUserID        string `json:"end_user_id,omitempty"`
		Atespace         string `json:"atespace,omitempty"`
		TaskName         string `json:"task_name"`
		SessionID        string `json:"session_id"`
		Title            string `json:"title,omitempty"`
	}
	Memory struct {
		EndUserID      string                `json:"end_user_id,omitempty"`
		ID             string                `json:"id"`
		TenantID       string                `json:"tenant_id,omitempty"`
		Slug           string                `json:"slug"`
		Name           string                `json:"name"`
		Description    string                `json:"description,omitempty"`
		Summary        string                `json:"summary,omitempty"`
		Content        string                `json:"content"`
		Category       string                `json:"category"`
		InjectMode     string                `json:"inject_mode"`
		SourceSessions []MemorySourceSession `json:"source_sessions,omitempty"`
		Version        int64                 `json:"version"`
		IsShared       bool                  `json:"is_shared"`
		CreatedAt      time.Time             `json:"created_at"`
		UpdatedAt      time.Time             `json:"updated_at"`
	}
	UpsertMemoryRequest struct {
		ExpectedVersion int64                 `json:"expected_version,omitempty"`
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
		IsShared        *bool                 `json:"is_shared,omitempty"`
	}
	DreamMemoryRequest struct {
		Sessions       []MemorySourceSession `json:"sessions"`
		TargetMemoryID string                `json:"target_memory_id,omitempty"`
		ModelConfigID  string                `json:"model_config_id,omitempty"`
		Template       string                `json:"template,omitempty"`
		Instruction    string                `json:"instruction,omitempty"`
		AutoSave       bool                  `json:"auto_save,omitempty"`
		MemoryName     string                `json:"memory_name,omitempty"`
	}
	MemoryDreamJob struct {
		TargetMemoryVersion int64                 `json:"target_memory_version,omitempty"`
		EndUserID           string                `json:"end_user_id,omitempty"`
		ID                  string                `json:"id"`
		TenantID            string                `json:"tenant_id"`
		Status              string                `json:"status"`
		Sessions            []MemorySourceSession `json:"sessions"`
		TargetMemoryID      string                `json:"target_memory_id,omitempty"`
		ResultName          string                `json:"result_name,omitempty"`
		ResultDescription   string                `json:"result_description,omitempty"`
		ResultSummary       string                `json:"result_summary,omitempty"`
		ResultContent       string                `json:"result_content,omitempty"`
		PreviousContent     string                `json:"previous_content,omitempty"`
		SavedMemoryID       string                `json:"saved_memory_id,omitempty"`
		ErrorMessage        string                `json:"error_message,omitempty"`
		CreatedAt           time.Time             `json:"created_at"`
		UpdatedAt           time.Time             `json:"updated_at"`
		FinishedAt          *time.Time            `json:"finished_at,omitempty"`
	}
	CreateSessionRequest struct {
		SessionID           string            `json:"session_id,omitempty"`
		Title               string            `json:"title,omitempty"`
		WorkspaceName       string            `json:"workspace_name,omitempty"`
		SandboxIsolation    string            `json:"sandbox_isolation,omitempty"`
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
	}
	SessionConfig struct {
		Title               string            `json:"title,omitempty"`
		WorkspaceName       string            `json:"workspace_name,omitempty"`
		SandboxIsolation    string            `json:"sandbox_isolation,omitempty"`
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
	}
	ToolApproval struct {
		ID             string     `json:"id"`
		RunID          string     `json:"run_id"`
		Atespace       string     `json:"atespace"`
		TaskName       string     `json:"task_name"`
		ToolName       string     `json:"tool_name"`
		ToolInput      string     `json:"tool_input,omitempty"`
		Status         string     `json:"status"`
		DecisionBy     string     `json:"decision_by,omitempty"`
		DecisionReason string     `json:"decision_reason,omitempty"`
		ExpiresAt      time.Time  `json:"expires_at"`
		DecidedAt      *time.Time `json:"decided_at,omitempty"`
		CreatedAt      time.Time  `json:"created_at"`
	}
	ListApprovalsQuery struct {
		Status string `json:"status,omitempty"`
		RunID  string `json:"run_id,omitempty"`
		Limit  int    `json:"limit,omitempty"`
	}
)
