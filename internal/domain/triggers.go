package domain

import "time"

const (
	TriggerKindCron     = "cron"
	TriggerKindWebhook  = "webhook"
	TriggerKindGitHub   = "github"
	TriggerKindGitLab   = "gitlab"
	TriggerKindFeishu   = "feishu"
	TriggerKindDingTalk = "dingtalk"
	TriggerKindSlack    = "slack"

	TriggerSessionPerRun    = "per_run"
	TriggerSessionFixed     = "fixed"
	TriggerSessionPerThread = "per_thread"
)

// AgentTrigger configures an inbound automation rule (Cron schedule, Webhook, Git event, or IM channel)
// that launches Agent runs with optional dynamic Environment bindings.
type AgentTrigger struct {
	ID                  string         `json:"id"`
	Atespace            string         `json:"atespace"`
	Name                string         `json:"name"`
	Kind                string         `json:"kind"`
	TaskName            string         `json:"task_name"`
	WorkspaceName       string         `json:"workspace_name,omitempty"`
	EnvProfileIDs       []string       `json:"env_profile_ids,omitempty"`
	SessionPolicy       string         `json:"session_policy"`
	FixedSessionID      string         `json:"fixed_session_id,omitempty"`
	CronExpr            string         `json:"cron_expr,omitempty"`
	Timezone            string         `json:"timezone,omitempty"`
	PromptTemplate      string         `json:"prompt_template"`
	Secret              string         `json:"-"`
	GeneratedSecret     string         `json:"generated_secret,omitempty"`
	HasSecret           bool           `json:"has_secret"`
	HookURL             string         `json:"hook_url,omitempty"`
	Config              map[string]any `json:"config,omitempty"`
	Enabled             bool           `json:"enabled"`
	NextRunAt           *time.Time     `json:"next_run_at,omitempty"`
	LastRunAt           *time.Time     `json:"last_run_at,omitempty"`
	LastRunID           string         `json:"last_run_id,omitempty"`
	LastStatus          string         `json:"last_status,omitempty"`
	LastError           string         `json:"last_error,omitempty"`
	ConsecutiveFailures int            `json:"consecutive_failures,omitempty"`
	OwnerID             string         `json:"owner_id,omitempty"`
	OwnerUsername       string         `json:"owner_username,omitempty"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at"`
}

type UpsertTriggerRequest struct {
	ID             string         `json:"id,omitempty"`
	Name           string         `json:"name" required:"true"`
	Kind           string         `json:"kind" required:"true" enum:"cron,webhook,github,gitlab,feishu,dingtalk,slack"`
	TaskName       string         `json:"task_name" required:"true"`
	WorkspaceName  string         `json:"workspace_name,omitempty"`
	EnvProfileIDs  []string       `json:"env_profile_ids,omitempty"`
	SessionPolicy  string         `json:"session_policy,omitempty" enum:"per_run,fixed,per_thread"`
	FixedSessionID string         `json:"fixed_session_id,omitempty"`
	CronExpr       string         `json:"cron_expr,omitempty"`
	Timezone       string         `json:"timezone,omitempty"`
	PromptTemplate string         `json:"prompt_template" required:"true"`
	Secret         string         `json:"secret,omitempty"`
	Config         map[string]any `json:"config,omitempty"`
	Enabled        *bool          `json:"enabled,omitempty"`
}

type TriggerDelivery struct {
	ID           string    `json:"id"`
	TriggerID    string    `json:"trigger_id"`
	Atespace     string    `json:"atespace"`
	Kind         string    `json:"kind"`
	EventSummary string    `json:"event_summary,omitempty"`
	SessionID    string    `json:"session_id,omitempty"`
	RunID        string    `json:"run_id,omitempty"`
	Status       string    `json:"status"`
	ErrorMessage string    `json:"error_message,omitempty"`
	DurationMs   int64     `json:"duration_ms,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

type TriggerFireResult struct {
	DeliveryID string `json:"delivery_id"`
	TriggerID  string `json:"trigger_id"`
	RunID      string `json:"run_id,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	Status     string `json:"status"`
	Message    string `json:"message,omitempty"`
}
