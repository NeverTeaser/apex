package domain

import (
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

type AgentRun struct {
	ID               string                  `json:"id"`
	TraceID          string                  `json:"trace_id,omitempty"`
	ParentRunID      string                  `json:"parent_run_id,omitempty"`
	Atespace         string                  `json:"atespace"`
	TaskName         string                  `json:"task_name"`
	TeamID           string                  `json:"team_id,omitempty"`
	Source           string                  `json:"source,omitempty"`
	CallerType       string                  `json:"caller_type,omitempty"`
	CallerID         string                  `json:"caller_id,omitempty"`
	CallerName       string                  `json:"caller_name,omitempty"`
	EndUserID        string                  `json:"end_user_id,omitempty"`
	Runner           string                  `json:"runner,omitempty"`
	Model            string                  `json:"model,omitempty"`
	ModelConfigID    string                  `json:"model_config_id,omitempty"`
	Prompt           string                  `json:"prompt"`
	Status           string                  `json:"status"`
	CurrentPhase     string                  `json:"current_phase,omitempty"`
	CurrentStep      string                  `json:"current_step,omitempty"`
	StepCount        int                     `json:"step_count,omitempty"`
	StepSummary      string                  `json:"step_summary,omitempty"`
	Content          string                  `json:"content,omitempty"`
	Messages         []TurnMessage           `json:"messages,omitempty"`
	Steps            []TranscriptStep        `json:"steps,omitempty"`
	Artifacts        []protocol.ArtifactInfo `json:"artifacts,omitempty"`
	SessionID        string                  `json:"session_id,omitempty"`
	ErrorMessage     string                  `json:"error_message,omitempty"`
	CallbackURL      string                  `json:"callback_url,omitempty"`
	CallbackSecret   string                  `json:"-"`
	CallbackHeaders  map[string]string       `json:"callback_headers,omitempty"`
	CreatedAt        time.Time               `json:"created_at"`
	FinishedAt       *time.Time              `json:"finished_at,omitempty"`
	DurationMs       int64                   `json:"duration_ms,omitempty"`
	FirstTokenMs     int64                   `json:"first_token_ms,omitempty"`
	InputTokens      int64                   `json:"input_tokens,omitempty"`
	OutputTokens     int64                   `json:"output_tokens,omitempty"`
	CacheReadTokens  int64                   `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64                   `json:"cache_write_tokens,omitempty"`
	EstimatedCost    float64                 `json:"estimated_cost,omitempty"`
	CostCurrency     string                  `json:"cost_currency,omitempty"`
	ToolCallCount    int                     `json:"tool_call_count,omitempty"`
}
type RunFinishMetrics struct {
	Model, ModelConfigID                                                       string
	FirstTokenMs, InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens int64
	EstimatedCost                                                              float64
	CostCurrency                                                               string
	ToolCallCount                                                              int
}
type RunFilter struct {
	Atespace, TaskName, SessionID, Source, Status, CallerName, EndUserID, TraceID, Query string
	RootOnly                                                                             bool
	From, To                                                                             *time.Time
	Limit, Offset                                                                        int
}
type RunListResult struct {
	Runs   []AgentRun `json:"runs"`
	Total  int        `json:"total"`
	Limit  int        `json:"limit"`
	Offset int        `json:"offset"`
}
type RunTimeBucket struct {
	Bucket        string  `json:"bucket"`
	TotalRuns     int     `json:"total_runs"`
	CompletedRuns int     `json:"completed_runs"`
	FailedRuns    int     `json:"failed_runs"`
	AvgDurationMs int64   `json:"avg_duration_ms"`
	TotalTokens   int64   `json:"total_tokens"`
	EstimatedCost float64 `json:"estimated_cost"`
}
type AgentStatsBreakdown struct {
	TaskName      string  `json:"task_name"`
	TotalRuns     int     `json:"total_runs"`
	CompletedRuns int     `json:"completed_runs"`
	FailedRuns    int     `json:"failed_runs"`
	AvgDurationMs int64   `json:"avg_duration_ms"`
	InputTokens   int64   `json:"input_tokens"`
	OutputTokens  int64   `json:"output_tokens"`
	EstimatedCost float64 `json:"estimated_cost"`
	CostCurrency  string  `json:"cost_currency"`
}
type SourceStatsBreakdown struct {
	Source        string  `json:"source"`
	TotalRuns     int     `json:"total_runs"`
	CompletedRuns int     `json:"completed_runs"`
	FailedRuns    int     `json:"failed_runs"`
	AvgDurationMs int64   `json:"avg_duration_ms"`
	EstimatedCost float64 `json:"estimated_cost"`
}
type EndUserStatsBreakdown struct {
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
type RunStats struct {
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
	MaxDurationMs   int64                   `json:"max_duration_ms"`
	AvgFirstTokenMs int64                   `json:"avg_first_token_ms"`
	InputTokens     int64                   `json:"input_tokens"`
	OutputTokens    int64                   `json:"output_tokens"`
	TotalTokens     int64                   `json:"total_tokens"`
	EstimatedCost   float64                 `json:"estimated_cost"`
	CostCurrency    string                  `json:"cost_currency"`
	CostByCurrency  map[string]float64      `json:"cost_by_currency,omitempty"`
	TimeSeries      []RunTimeBucket         `json:"time_series"`
	BySource        []SourceStatsBreakdown  `json:"by_source"`
	ByAgent         []AgentStatsBreakdown   `json:"by_agent"`
	ByEndUser       []EndUserStatsBreakdown `json:"by_end_user,omitempty"`
}
type TraceSpan struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	Step       int            `json:"step,omitempty"`
	Name       string         `json:"name"`
	Status     string         `json:"status"`
	StartAt    time.Time      `json:"start_at"`
	EndAt      time.Time      `json:"end_at"`
	OffsetMs   int64          `json:"offset_ms"`
	DurationMs int64          `json:"duration_ms"`
	Input      string         `json:"input,omitempty"`
	Output     string         `json:"output,omitempty"`
	ExitCode   *int           `json:"exit_code,omitempty"`
	Meta       map[string]any `json:"meta,omitempty"`
}
type TraceRunNode struct {
	Run        AgentRun          `json:"run"`
	Spans      []TraceSpan       `json:"spans"`
	Deliveries []WebhookDelivery `json:"deliveries,omitempty"`
	Children   []TraceRunNode    `json:"children,omitempty"`
}
type RunTraceDetail struct {
	TraceID       string       `json:"trace_id"`
	FocusRunID    string       `json:"focus_run_id"`
	Root          TraceRunNode `json:"root"`
	TotalRuns     int          `json:"total_runs"`
	TotalTokens   int64        `json:"total_tokens"`
	EstimatedCost float64      `json:"estimated_cost"`
	CostCurrency  string       `json:"cost_currency"`
	TotalDuration int64        `json:"total_duration_ms"`
}
type SessionTrajectory struct {
	Atespace          string         `json:"atespace"`
	TaskName          string         `json:"task_name"`
	SessionID         string         `json:"session_id"`
	Runs              []TraceRunNode `json:"runs"`
	TotalRuns         int            `json:"total_runs"`
	SubCallCount      int            `json:"sub_call_count"`
	ToolCallCount     int            `json:"tool_call_count"`
	TotalDurationMs   int64          `json:"total_duration_ms"`
	TotalTokens       int64          `json:"total_tokens"`
	EstimatedCost     float64        `json:"estimated_cost"`
	CostCurrency      string         `json:"cost_currency"`
	CompactionSummary string         `json:"compaction_summary,omitempty"`
	CompactedBefore   *time.Time     `json:"compacted_before,omitempty"`
	CompactionCount   int            `json:"compaction_count,omitempty"`
}
type StartTiming struct {
	Source     string    `json:"source"`
	StartedAt  time.Time `json:"started_at"`
	DurationMs int64     `json:"duration_ms"`
	Pending    bool      `json:"pending"`
	Failure    string    `json:"failure,omitempty"`
}
type GlobalSessionSummary struct {
	Atespace            string            `json:"atespace"`
	TaskName            string            `json:"task_name"`
	SessionID           string            `json:"session_id"`
	Title               string            `json:"title,omitempty"`
	EndUserID           string            `json:"end_user_id,omitempty"`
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
	LastModel           string            `json:"last_model,omitempty"`
	ReasoningEffort     string            `json:"reasoning_effort,omitempty"`
	MaxSteps            int               `json:"max_steps,omitempty"`
	MessageCount        int               `json:"message_count"`
	RunCount            int               `json:"run_count"`
	LastDurationMs      int64             `json:"last_duration_ms"`
	TotalDurationMs     int64             `json:"total_duration_ms"`
	AvgDurationMs       int64             `json:"avg_duration_ms"`
	AvgFirstTokenMs     int64             `json:"avg_first_token_ms"`
	Running             bool              `json:"running"`
	LatestStart         *StartTiming      `json:"latest_start,omitempty"`
	LatestWake          *StartTiming      `json:"latest_wake,omitempty"`
	Sources             []string          `json:"sources,omitempty"`
	LastPrompt          string            `json:"last_prompt,omitempty"`
	LastMessage         string            `json:"last_message,omitempty"`
	TotalTokens         int64             `json:"total_tokens"`
	EstimatedCost       float64           `json:"estimated_cost"`
	CostCurrency        string            `json:"cost_currency,omitempty"`
	LastUpdatedAt       time.Time         `json:"last_updated_at"`
}
type RunEventRecord struct {
	RunID     string               `json:"run_id"`
	Seq       int                  `json:"seq"`
	EventType string               `json:"event_type"`
	Event     protocol.BridgeEvent `json:"event"`
	CreatedAt time.Time            `json:"created_at"`
}
