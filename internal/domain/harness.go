package domain

import "time"

// HarnessAgent represents a built-in stateless-brain Agent persisted in PostgreSQL.
// It runs without allocating an AX sandbox container until a turn requires sandboxed execution.
type HarnessAgent struct {
	ID                   string            `json:"id"`
	Atespace             string            `json:"atespace"`
	Name                 string            `json:"name"`
	Description          string            `json:"description,omitempty"`
	ModelConfigID        string            `json:"model_config_id,omitempty"`
	Model                string            `json:"model,omitempty"`
	ReasoningEffort      string            `json:"reasoning_effort,omitempty"`
	SystemPrompt         string            `json:"system_prompt,omitempty"`
	GatewayName          string            `json:"gateway_name,omitempty"`
	WorkspaceName        string            `json:"workspace_name,omitempty"`
	CPU                  string            `json:"cpu,omitempty"`
	Memory               string            `json:"memory,omitempty"`
	Image                string            `json:"image,omitempty"`
	WebSearch            bool              `json:"web_search"`
	CollabEnabled        bool              `json:"collab_enabled"`
	CollabTargets        []string          `json:"collab_targets,omitempty"`
	ToolMode             string            `json:"tool_mode,omitempty"`
	EnabledTools         []string          `json:"enabled_tools,omitempty"`
	SkillIDs             []string          `json:"skill_ids,omitempty"`
	MemoryIDs            []string          `json:"memory_ids,omitempty"`
	MCPBindings          []MCPBinding      `json:"mcp_bindings,omitempty"`
	MCPJSON              string            `json:"mcp_json,omitempty"`
	ApprovalTools        []string          `json:"approval_tools,omitempty"`
	ToolPermissions      map[string]string `json:"tool_permissions,omitempty"`
	Env                  map[string]string `json:"env,omitempty"`
	SandboxTaskName      string            `json:"sandbox_task_name,omitempty"`
	SandboxState         string            `json:"sandbox_state,omitempty"`
	SandboxLastUsedAt    *time.Time        `json:"sandbox_last_used_at,omitempty"`
	SandboxLeaseGen      int64             `json:"sandbox_lease_gen,omitempty"`
	SandboxActiveRefs    int               `json:"sandbox_active_refs,omitempty"`
	SandboxRefUpdatedAt  *time.Time        `json:"-"`
	SandboxActiveJobs    int               `json:"sandbox_active_jobs,omitempty"`
	SandboxStartupDone   bool              `json:"sandbox_startup_done,omitempty"`
	SandboxRecoveryState string            `json:"sandbox_recovery_state,omitempty"`
	SandboxRecoveryError string            `json:"sandbox_recovery_error,omitempty"`
	SnapshotKey          string            `json:"snapshot_key,omitempty"`
	SnapshotDirty        bool              `json:"snapshot_dirty,omitempty"`
	SnapshotUpdatedAt    *time.Time        `json:"snapshot_updated_at,omitempty"`
	MaxSteps             int               `json:"max_steps,omitempty"`
	ContextMaxTurns      int               `json:"context_max_turns,omitempty"`
	ConfigVersion        int64             `json:"config_version"`
	OwnerID              string            `json:"owner_id,omitempty"`
	OwnerUsername        string            `json:"owner_username,omitempty"`
	CreatedAt            time.Time         `json:"created_at"`
	UpdatedAt            time.Time         `json:"updated_at"`
}

// SessionSandboxLease tracks a per-session lazy sandbox bound to a session.
type SessionSandboxLease struct {
	Atespace             string
	TaskName             string
	SessionID            string
	SandboxTaskName      string
	SandboxState         string
	WorkspaceName        string
	SandboxIsolation     string
	SnapshotKey          string
	SnapshotDirty        bool
	SandboxLastUsedAt    time.Time
	SandboxLeaseGen      int64
	SandboxActiveRefs    int
	SandboxRefUpdatedAt  *time.Time
	SandboxActiveJobs    int
	SandboxStartupDone   bool
	SandboxRecoveryState string
	SandboxRecoveryError string
	UpdatedAt            time.Time
}
