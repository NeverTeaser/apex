package sdk

import "time"

type SandboxTemplate struct {
	ID                string    `json:"id"`
	Atespace          string    `json:"atespace"`
	Name              string    `json:"name"`
	Description       string    `json:"description,omitempty"`
	Image             string    `json:"image,omitempty"`
	ResolvedImage     string    `json:"resolved_image,omitempty"`
	CPU               string    `json:"cpu,omitempty"`
	Memory            string    `json:"memory,omitempty"`
	GatewayName       string    `json:"gateway_name,omitempty"`
	EnvProfileIDs     []string  `json:"env_profile_ids,omitempty"`
	StartupScript     string    `json:"startup_script,omitempty"`
	DefaultTimeoutSec int       `json:"default_timeout_sec"`
	MaxTimeoutSec     int       `json:"max_timeout_sec"`
	WarmPoolSize      int       `json:"warm_pool_size,omitempty"`
	IsShared          bool      `json:"is_shared,omitempty"`
	OwnerID           string    `json:"owner_id,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type UpsertSandboxTemplateRequest struct {
	Name              string   `json:"name"`
	Description       string   `json:"description,omitempty"`
	Image             string   `json:"image,omitempty"`
	CPU               string   `json:"cpu,omitempty"`
	Memory            string   `json:"memory,omitempty"`
	GatewayName       string   `json:"gateway_name,omitempty"`
	EnvProfileIDs     []string `json:"env_profile_ids,omitempty"`
	StartupScript     string   `json:"startup_script,omitempty"`
	DefaultTimeoutSec int      `json:"default_timeout_sec,omitempty"`
	MaxTimeoutSec     int      `json:"max_timeout_sec,omitempty"`
	WarmPoolSize      int      `json:"warm_pool_size,omitempty"`
	IsShared          bool     `json:"is_shared,omitempty"`
}

type SandboxExecInput struct {
	Path       string `json:"path"`
	FileRef    string `json:"file_ref,omitempty"`
	Content    string `json:"content,omitempty"`
	ContentB64 string `json:"content_base64,omitempty"`
}

type SandboxExecRequest struct {
	Template       string             `json:"template,omitempty"`
	Command        []string           `json:"command"`
	Workdir        string             `json:"workdir,omitempty"`
	TimeoutSeconds int                `json:"timeout_seconds,omitempty"`
	WaitSeconds    int                `json:"wait_seconds,omitempty"`
	IdempotencyKey string             `json:"idempotency_key,omitempty"`
	Env            map[string]string  `json:"env,omitempty"`
	Inputs         []SandboxExecInput `json:"inputs,omitempty"`
	Outputs        []string           `json:"outputs,omitempty"`
	StorageKey     string             `json:"storage_key,omitempty"`
	StorageMode    string             `json:"storage_mode,omitempty"`
	MountPaths     []string           `json:"mount_paths,omitempty"`
	CommitPolicy   string             `json:"commit_policy,omitempty"`
}

type SandboxExecution struct {
	ExecID           string         `json:"exec_id"`
	Atespace         string         `json:"atespace"`
	CallerID         string         `json:"caller_id,omitempty"`
	EndUserID        string         `json:"end_user_id,omitempty"`
	IdempotencyKey   string         `json:"idempotency_key,omitempty"`
	Template         string         `json:"template,omitempty"`
	Command          []string       `json:"command"`
	Workdir          string         `json:"workdir,omitempty"`
	Status           string         `json:"status"`
	ExitCode         *int           `json:"exit_code,omitempty"`
	Output           string         `json:"output,omitempty"`
	Error            string         `json:"error,omitempty"`
	StorageKey       string         `json:"storage_key,omitempty"`
	StorageMode      string         `json:"storage_mode,omitempty"`
	CommitPolicy     string         `json:"commit_policy,omitempty"`
	CommitStatus     string         `json:"commit_status,omitempty"`
	CommitError      string         `json:"commit_error,omitempty"`
	BaseVersion      int64          `json:"base_version,omitempty"`
	CommittedVersion int64          `json:"committed_version,omitempty"`
	Artifacts        []ArtifactInfo `json:"artifacts,omitempty"`
	DurationMs       int64          `json:"duration_ms,omitempty"`
	StartedAt        *time.Time     `json:"started_at,omitempty"`
	FinishedAt       *time.Time     `json:"finished_at,omitempty"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

type SandboxInstance struct {
	TaskName      string     `json:"task_name"`
	Atespace      string     `json:"atespace"`
	Kind          string     `json:"kind"`
	State         string     `json:"state"`
	Online        bool       `json:"online"`
	ActiveRun     bool       `json:"active_run"`
	Template      string     `json:"template,omitempty"`
	Image         string     `json:"image,omitempty"`
	CPU           string     `json:"cpu,omitempty"`
	Memory        string     `json:"memory,omitempty"`
	GatewayName   string     `json:"gateway_name,omitempty"`
	StorageKey    string     `json:"storage_key,omitempty"`
	StorageID     string     `json:"storage_id,omitempty"`
	HeadVersion   int64      `json:"head_version,omitempty"`
	WarmVersion   int64      `json:"warm_version,omitempty"`
	AgentName     string     `json:"agent_name,omitempty"`
	SessionID     string     `json:"session_id,omitempty"`
	ExecID        string     `json:"exec_id,omitempty"`
	ExecStatus    string     `json:"exec_status,omitempty"`
	RecoveryState string     `json:"recovery_state,omitempty"`
	RecoveryError string     `json:"recovery_error,omitempty"`
	IdleSeconds   int64      `json:"idle_seconds,omitempty"`
	CreatedAt     *time.Time `json:"created_at,omitempty"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
}

type StorageSpace struct {
	StorageID           string     `json:"storage_id"`
	Atespace            string     `json:"atespace"`
	CallerID            string     `json:"caller_id"`
	EndUserID           string     `json:"end_user_id,omitempty"`
	StorageKey          string     `json:"storage_key"`
	HeadVersion         int64      `json:"head_version"`
	LeaseGen            int64      `json:"lease_gen"`
	WriterOwner         string     `json:"writer_owner,omitempty"`
	WriterExpiresAt     *time.Time `json:"writer_expires_at,omitempty"`
	TotalBytes          int64      `json:"total_bytes"`
	FileCount           int        `json:"file_count"`
	MaxBytes            int64      `json:"max_bytes,omitempty"`
	MaxFiles            int        `json:"max_files,omitempty"`
	WarmSandboxTask     string     `json:"warm_sandbox_task,omitempty"`
	WarmVersion         int64      `json:"warm_version,omitempty"`
	WarmTemplateHash    string     `json:"warm_template_hash,omitempty"`
	WarmLastUsedAt      *time.Time `json:"warm_last_used_at,omitempty"`
	RecoveryState       string     `json:"recovery_state,omitempty"`
	RecoverySandboxTask string     `json:"recovery_sandbox_task,omitempty"`
	RecoveryError       string     `json:"recovery_error,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type SandboxInstanceDetail struct {
	Instance     SandboxInstance    `json:"instance"`
	StorageSpace *StorageSpace      `json:"storage_space,omitempty"`
	Executions   []SandboxExecution `json:"executions"`
}

type SandboxDebugExecRequest struct {
	TaskName       string   `json:"task_name"`
	Command        []string `json:"command"`
	Workdir        string   `json:"workdir,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
}

type SandboxDebugExecResult struct {
	TaskName   string `json:"task_name"`
	ExitCode   int    `json:"exit_code"`
	Output     string `json:"output"`
	DurationMs int64  `json:"duration_ms"`
}

type SandboxPolicyDefaults struct {
	EphemeralIdleSeconds   int `json:"ephemeral_idle_seconds"`
	PersistentIdleSeconds  int `json:"persistent_idle_seconds"`
	StorageWarmIdleSeconds int `json:"storage_warm_idle_seconds"`
	DefaultWarmPoolSize    int `json:"default_warm_pool_size"`
}

type SandboxPolicy struct {
	Atespace               string                `json:"atespace"`
	EphemeralIdleSeconds   int                   `json:"ephemeral_idle_seconds"`
	PersistentIdleSeconds  int                   `json:"persistent_idle_seconds"`
	StorageWarmIdleSeconds int                   `json:"storage_warm_idle_seconds"`
	DefaultWarmPoolSize    int                   `json:"default_warm_pool_size"`
	CustomConfigured       bool                  `json:"custom_configured"`
	Defaults               SandboxPolicyDefaults `json:"defaults"`
	UpdatedAt              *time.Time            `json:"updated_at,omitempty"`
}

type UpdateSandboxPolicyRequest struct {
	EphemeralIdleSeconds   int  `json:"ephemeral_idle_seconds,omitempty"`
	PersistentIdleSeconds  int  `json:"persistent_idle_seconds,omitempty"`
	StorageWarmIdleSeconds int  `json:"storage_warm_idle_seconds,omitempty"`
	DefaultWarmPoolSize    *int `json:"default_warm_pool_size,omitempty"`
	Reset                  bool `json:"reset,omitempty"`
}

type StorageEntry struct {
	Path        string    `json:"path"`
	Size        int64     `json:"size"`
	Mode        int       `json:"mode"`
	SHA256      string    `json:"sha256"`
	ContentType string    `json:"content_type,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type StorageListRequest struct {
	StorageID  string `json:"storage_id,omitempty"`
	StorageKey string `json:"storage_key,omitempty"`
	Prefix     string `json:"prefix,omitempty"`
	Version    int64  `json:"version,omitempty"`
	Limit      int    `json:"limit,omitempty"`
}

type StorageListResult struct {
	StorageKey string         `json:"storage_key"`
	Version    int64          `json:"version"`
	TotalBytes int64          `json:"total_bytes"`
	FileCount  int            `json:"file_count"`
	Entries    []StorageEntry `json:"entries"`
}

type StorageReadRequest struct {
	StorageID  string `json:"storage_id,omitempty"`
	StorageKey string `json:"storage_key,omitempty"`
	Path       string `json:"path"`
	Version    int64  `json:"version,omitempty"`
	Encoding   string `json:"encoding,omitempty"`
}

type StorageReadResult struct {
	StorageKey  string `json:"storage_key"`
	Version     int64  `json:"version"`
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"content_type,omitempty"`
	Encoding    string `json:"encoding"`
	Content     string `json:"content"`
}

type StorageWriteRequest struct {
	StorageID       string `json:"storage_id,omitempty"`
	StorageKey      string `json:"storage_key,omitempty"`
	Path            string `json:"path"`
	Content         string `json:"content,omitempty"`
	ContentB64      string `json:"content_base64,omitempty"`
	ContentType     string `json:"content_type,omitempty"`
	Mode            int    `json:"mode,omitempty"`
	ExpectedVersion *int64 `json:"expected_version,omitempty"`
}

type StorageWriteResult struct {
	StorageKey string `json:"storage_key"`
	Version    int64  `json:"version"`
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
}

type StorageDeleteRequest struct {
	StorageID       string `json:"storage_id,omitempty"`
	StorageKey      string `json:"storage_key,omitempty"`
	Path            string `json:"path"`
	ExpectedVersion *int64 `json:"expected_version,omitempty"`
}

type StorageDeleteResult struct {
	StorageKey string `json:"storage_key"`
	Version    int64  `json:"version"`
	Deleted    bool   `json:"deleted"`
}

type StoragePublishRequest struct {
	StorageID  string `json:"storage_id,omitempty"`
	StorageKey string `json:"storage_key,omitempty"`
	Path       string `json:"path"`
	Version    int64  `json:"version,omitempty"`
	Filename   string `json:"filename,omitempty"`
}

type StorageUploadInputResult struct {
	FileRef     string `json:"file_ref"`
	Filename    string `json:"filename"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"content_type"`
}
