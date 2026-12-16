package sdk

import (
	"encoding/json"
	"time"
)

type (
	MCPBinding struct {
		MCPID        string   `json:"mcp_id"`
		AllowedTools []string `json:"allowed_tools,omitempty"`
	}
	CreateTaskRequest struct {
		Name                string            `json:"name"`
		Atespace            string            `json:"atespace,omitempty"`
		Runner              string            `json:"runner,omitempty"`
		Workspace           string            `json:"workspace,omitempty"`
		Gateway             string            `json:"gateway,omitempty"`
		ModelConfigID       string            `json:"model_config_id,omitempty"`
		Model               string            `json:"model,omitempty"`
		SystemPrompt        string            `json:"system_prompt,omitempty"`
		CPULimit            string            `json:"cpu_limit,omitempty"`
		MemoryLimit         string            `json:"memory_limit,omitempty"`
		ToolPreset          string            `json:"tool_preset,omitempty"`
		EnabledTools        []string          `json:"enabled_tools,omitempty"`
		ApprovalTools       []string          `json:"approval_tools,omitempty"`
		ToolPermissions     map[string]string `json:"tool_permissions,omitempty"`
		SkillIDs            []string          `json:"skill_ids,omitempty"`
		MCPBindings         []MCPBinding      `json:"mcp_bindings,omitempty"`
		EnableCollab        bool              `json:"enable_collab,omitempty"`
		CollabAllowedAgents []string          `json:"collab_allowed_agents,omitempty"`
		EnvProfileIDs       []string          `json:"env_profile_ids,omitempty"`
		Env                 map[string]string `json:"env,omitempty"`
	}
	InvokeRequest struct {
		Message         string            `json:"message"`
		SessionID       string            `json:"session_id,omitempty"`
		Model           string            `json:"model,omitempty"`
		AutoResume      *bool             `json:"auto_resume,omitempty"`
		TimeoutSeconds  int               `json:"timeout_seconds,omitempty"`
		InputArtifacts  []string          `json:"input_artifacts,omitempty"`
		Async           bool              `json:"async,omitempty"`
		CallbackURL     string            `json:"callback_url,omitempty"`
		CallbackSecret  string            `json:"callback_secret,omitempty"`
		CallbackHeaders map[string]string `json:"callback_headers,omitempty"`
	}
	ChatRequest struct {
		Message    string `json:"message"`
		SessionID  string `json:"session_id,omitempty"`
		Model      string `json:"model,omitempty"`
		AutoResume *bool  `json:"auto_resume,omitempty"`
	}
	ArtifactInfo struct {
		Key          string    `json:"key"`
		Task         string    `json:"task,omitempty"`
		Atespace     string    `json:"atespace,omitempty"`
		Filename     string    `json:"filename"`
		Size         int64     `json:"size,omitempty"`
		ContentType  string    `json:"content_type,omitempty"`
		DownloadPath string    `json:"download_path,omitempty"`
		LastModified time.Time `json:"last_modified,omitempty"`
	}
	TranscriptStep struct {
		Kind     string `json:"kind"`
		Tool     string `json:"tool,omitempty"`
		Input    string `json:"input,omitempty"`
		Content  string `json:"content,omitempty"`
		ExitCode *int   `json:"exit_code,omitempty"`
	}
	TranscriptMessage struct {
		Role          string           `json:"role"`
		Runner        string           `json:"runner,omitempty"`
		RunID         string           `json:"run_id,omitempty"`
		TraceID       string           `json:"trace_id,omitempty"`
		Source        string           `json:"source,omitempty"`
		Model         string           `json:"model,omitempty"`
		DurationMs    int64            `json:"duration_ms,omitempty"`
		FirstTokenMs  int64            `json:"first_token_ms,omitempty"`
		InputTokens   int64            `json:"input_tokens,omitempty"`
		OutputTokens  int64            `json:"output_tokens,omitempty"`
		EstimatedCost float64          `json:"estimated_cost,omitempty"`
		CostCurrency  string           `json:"cost_currency,omitempty"`
		Content       string           `json:"content,omitempty"`
		Steps         []TranscriptStep `json:"steps,omitempty"`
		Artifacts     []ArtifactInfo   `json:"artifacts,omitempty"`
		Timestamp     time.Time        `json:"timestamp,omitempty"`
	}
	InvokeResult struct {
		Task          string           `json:"task"`
		Atespace      string           `json:"atespace"`
		ReqID         string           `json:"req_id"`
		RunID         string           `json:"run_id,omitempty"`
		TraceID       string           `json:"trace_id,omitempty"`
		Status        string           `json:"status,omitempty"`
		Runner        string           `json:"runner"`
		Model         string           `json:"model,omitempty"`
		SessionID     string           `json:"session_id"`
		EndUserID     string           `json:"end_user_id,omitempty"`
		Content       string           `json:"content"`
		Steps         []TranscriptStep `json:"steps"`
		Artifacts     []ArtifactInfo   `json:"artifacts"`
		DurationMs    int64            `json:"duration_ms"`
		FirstTokenMs  int64            `json:"first_token_ms,omitempty"`
		InputTokens   int64            `json:"input_tokens,omitempty"`
		OutputTokens  int64            `json:"output_tokens,omitempty"`
		EstimatedCost float64          `json:"estimated_cost,omitempty"`
		CostCurrency  string           `json:"cost_currency,omitempty"`
		CallbackURL   string           `json:"callback_url,omitempty"`
		Error         string           `json:"error,omitempty"`
	}
	StreamEvent struct {
		ID         string          `json:"id,omitempty"`
		Event      string          `json:"event"`
		Type       string          `json:"type,omitempty"`
		RunID      string          `json:"run_id,omitempty"`
		ReqID      string          `json:"req_id,omitempty"`
		TraceID    string          `json:"trace_id,omitempty"`
		Task       string          `json:"task,omitempty"`
		SessionID  string          `json:"session_id,omitempty"`
		EndUserID  string          `json:"end_user_id,omitempty"`
		Content    string          `json:"content,omitempty"`
		Message    string          `json:"message,omitempty"`
		ApprovalID string          `json:"approval_id,omitempty"`
		Tool       string          `json:"tool,omitempty"`
		ToolInput  string          `json:"tool_input,omitempty"`
		ExitCode   *int            `json:"exit_code,omitempty"`
		Artifact   *ArtifactInfo   `json:"artifact,omitempty"`
		Error      string          `json:"error,omitempty"`
		Meta       map[string]any  `json:"meta,omitempty"`
		RawData    json.RawMessage `json:"-"`
	}
	TaskSessionSummary struct {
		SessionID     string    `json:"session_id"`
		EndUserID     string    `json:"end_user_id,omitempty"`
		MessageCount  int       `json:"message_count"`
		LastMessage   string    `json:"last_message,omitempty"`
		LastUpdatedAt time.Time `json:"last_updated_at"`
	}
	MessagesResponse struct {
		SessionID string              `json:"session_id"`
		EndUserID string              `json:"end_user_id,omitempty"`
		Messages  []TranscriptMessage `json:"messages"`
		ActiveRun map[string]any      `json:"active_run,omitempty"`
	}
	AgentRun struct {
		ID            string           `json:"id"`
		TraceID       string           `json:"trace_id,omitempty"`
		ParentRunID   string           `json:"parent_run_id,omitempty"`
		Atespace      string           `json:"atespace"`
		TaskName      string           `json:"task_name"`
		TeamID        string           `json:"team_id,omitempty"`
		Source        string           `json:"source,omitempty"`
		CallerType    string           `json:"caller_type,omitempty"`
		CallerID      string           `json:"caller_id,omitempty"`
		CallerName    string           `json:"caller_name,omitempty"`
		EndUserID     string           `json:"end_user_id,omitempty"`
		Runner        string           `json:"runner,omitempty"`
		Model         string           `json:"model,omitempty"`
		Prompt        string           `json:"prompt"`
		Status        string           `json:"status"`
		Content       string           `json:"content,omitempty"`
		Steps         []TranscriptStep `json:"steps,omitempty"`
		Artifacts     []ArtifactInfo   `json:"artifacts,omitempty"`
		SessionID     string           `json:"session_id,omitempty"`
		ErrorMessage  string           `json:"error_message,omitempty"`
		CreatedAt     time.Time        `json:"created_at"`
		FinishedAt    *time.Time       `json:"finished_at,omitempty"`
		DurationMs    int64            `json:"duration_ms,omitempty"`
		FirstTokenMs  int64            `json:"first_token_ms,omitempty"`
		InputTokens   int64            `json:"input_tokens,omitempty"`
		OutputTokens  int64            `json:"output_tokens,omitempty"`
		EstimatedCost float64          `json:"estimated_cost,omitempty"`
		CostCurrency  string           `json:"cost_currency,omitempty"`
		ToolCallCount int              `json:"tool_call_count,omitempty"`
	}
	ListRunsQuery struct {
		Task      string `json:"task,omitempty"`
		SessionID string `json:"session_id,omitempty"`
		EndUserID string `json:"end_user_id,omitempty"`
		Source    string `json:"source,omitempty"`
		Status    string `json:"status,omitempty"`
		TraceID   string `json:"trace_id,omitempty"`
		Query     string `json:"q,omitempty"`
		Limit     int    `json:"limit,omitempty"`
		Offset    int    `json:"offset,omitempty"`
	}
	RunListResult struct {
		Runs   []AgentRun `json:"runs"`
		Total  int        `json:"total"`
		Limit  int        `json:"limit"`
		Offset int        `json:"offset"`
	}
	EndUserStatsBreakdown struct {
		EndUserID     string  `json:"end_user_id"`
		TotalRuns     int     `json:"total_runs"`
		CompletedRuns int     `json:"completed_runs"`
		FailedRuns    int     `json:"failed_runs"`
		AvgDurationMs int64   `json:"avg_duration_ms"`
		InputTokens   int64   `json:"input_tokens"`
		OutputTokens  int64   `json:"output_tokens"`
		EstimatedCost float64 `json:"estimated_cost"`
		CostCurrency  string  `json:"cost_currency"`
	}
	RunStats struct {
		Atespace        string                  `json:"atespace"`
		TaskName        string                  `json:"task_name,omitempty"`
		EndUserID       string                  `json:"end_user_id,omitempty"`
		Range           string                  `json:"range"`
		TotalRuns       int                     `json:"total_runs"`
		CompletedRuns   int                     `json:"completed_runs"`
		FailedRuns      int                     `json:"failed_runs"`
		CanceledRuns    int                     `json:"canceled_runs"`
		RunningRuns     int                     `json:"running_runs"`
		SuccessRate     float64                 `json:"success_rate"`
		AvgDurationMs   int64                   `json:"avg_duration_ms"`
		P50DurationMs   int64                   `json:"p50_duration_ms"`
		P95DurationMs   int64                   `json:"p95_duration_ms"`
		AvgFirstTokenMs int64                   `json:"avg_first_token_ms"`
		InputTokens     int64                   `json:"input_tokens"`
		OutputTokens    int64                   `json:"output_tokens"`
		TotalTokens     int64                   `json:"total_tokens"`
		EstimatedCost   float64                 `json:"estimated_cost"`
		CostCurrency    string                  `json:"cost_currency"`
		ByEndUser       []EndUserStatsBreakdown `json:"by_end_user,omitempty"`
	}
	RunStatsQuery struct {
		Task      string `json:"task,omitempty"`
		EndUserID string `json:"end_user_id,omitempty"`
		Range     string `json:"range,omitempty"`
	}
	LifecycleQuery struct {
		Task      string `json:"task,omitempty"`
		EndUserID string `json:"end_user_id,omitempty"`
		Range     string `json:"range,omitempty"`
		Kind      string `json:"kind,omitempty"`
		Limit     int    `json:"limit,omitempty"`
		Offset    int    `json:"offset,omitempty"`
	}
	LifecycleEvent struct {
		ID         int64     `json:"id"`
		TaskName   string    `json:"task_name"`
		Kind       string    `json:"kind"`
		Source     string    `json:"source"`
		SessionID  string    `json:"session_id,omitempty"`
		CallerName string    `json:"caller_name,omitempty"`
		EndUserID  string    `json:"end_user_id,omitempty"`
		Runner     string    `json:"runner,omitempty"`
		StartedAt  time.Time `json:"started_at"`
		Status     string    `json:"status"`
		Failure    string    `json:"failure,omitempty"`
		DurationMs int64     `json:"duration_ms"`
		Retired    bool      `json:"retired,omitempty"`
	}
	LifecycleReport struct {
		Starts     int              `json:"starts"`
		Ready      int              `json:"ready"`
		Failed     int              `json:"failed"`
		AvgReadyMs int64            `json:"avg_ready_ms"`
		Sessions   int              `json:"sessions"`
		Historical int              `json:"historical"`
		Total      int              `json:"total"`
		Events     []LifecycleEvent `json:"events"`
	}
	GlobalSessionsQuery struct {
		Task      string `json:"task,omitempty"`
		SessionID string `json:"session_id,omitempty"`
		EndUserID string `json:"end_user_id,omitempty"`
		Query     string `json:"q,omitempty"`
		Limit     int    `json:"limit,omitempty"`
		Offset    int    `json:"offset,omitempty"`
	}
	GlobalSessionSummary struct {
		Atespace        string    `json:"atespace"`
		TaskName        string    `json:"task_name"`
		SessionID       string    `json:"session_id"`
		EndUserID       string    `json:"end_user_id,omitempty"`
		MessageCount    int       `json:"message_count"`
		RunCount        int       `json:"run_count"`
		LastDurationMs  int64     `json:"last_duration_ms"`
		TotalDurationMs int64     `json:"total_duration_ms"`
		AvgDurationMs   int64     `json:"avg_duration_ms"`
		AvgFirstTokenMs int64     `json:"avg_first_token_ms"`
		Running         bool      `json:"running"`
		LastPrompt      string    `json:"last_prompt,omitempty"`
		LastMessage     string    `json:"last_message,omitempty"`
		TotalTokens     int64     `json:"total_tokens"`
		EstimatedCost   float64   `json:"estimated_cost"`
		CostCurrency    string    `json:"cost_currency,omitempty"`
		LastUpdatedAt   time.Time `json:"last_updated_at"`
	}
	UpsertWebhookRequest struct {
		ID       string   `json:"id,omitempty"`
		Name     string   `json:"name"`
		TaskName string   `json:"task_name,omitempty"`
		URL      string   `json:"url"`
		Secret   string   `json:"secret,omitempty"`
		Events   []string `json:"events,omitempty"`
		Enabled  bool     `json:"enabled"`
	}
	Webhook struct {
		ID        string   `json:"id"`
		TenantID  string   `json:"tenant_id,omitempty"`
		Name      string   `json:"name"`
		TaskName  string   `json:"task_name"`
		URL       string   `json:"url"`
		Events    []string `json:"events"`
		Enabled   bool     `json:"enabled"`
		HasSecret bool     `json:"has_secret"`
	}
	RunTeamRequest struct {
		Goal           string `json:"goal"`
		TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
	}
	RunTeamResult struct {
		Result InvokeResult     `json:"result"`
		Board  []map[string]any `json:"board,omitempty"`
	}
	MemorySourceSession struct {
		StorageSessionID string `json:"storage_session_id,omitempty"`
		EndUserID        string `json:"end_user_id,omitempty"`
		Atespace         string `json:"atespace,omitempty"`
		TaskName         string `json:"task_name"`
		SessionID        string `json:"session_id"`
		SmartAgentID     string `json:"smart_agent_id,omitempty"`
		SmartAgentName   string `json:"smart_agent_name,omitempty"`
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
		SessionID     string            `json:"session_id,omitempty"`
		Title         string            `json:"title,omitempty"`
		MemoryIDs     []string          `json:"memory_ids,omitempty"`
		EnvProfileIDs []string          `json:"env_profile_ids,omitempty"`
		ExtraEnv      map[string]string `json:"extra_env,omitempty"`
		MaxSteps      int               `json:"max_steps,omitempty"`
	}
	SessionConfig struct {
		Title         string            `json:"title,omitempty"`
		MemoryIDs     []string          `json:"memory_ids,omitempty"`
		EnvProfileIDs []string          `json:"env_profile_ids,omitempty"`
		ExtraEnv      map[string]string `json:"extra_env,omitempty"`
		MaxSteps      int               `json:"max_steps,omitempty"`
	}
	ToolApproval struct {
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
		DecidedAt      *time.Time `json:"decided_at,omitempty"`
		CreatedAt      time.Time  `json:"created_at"`
	}
	ListApprovalsQuery struct {
		Status string `json:"status,omitempty"`
		RunID  string `json:"run_id,omitempty"`
		Limit  int    `json:"limit,omitempty"`
	}
)
