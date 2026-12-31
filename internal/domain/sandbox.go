package domain

import (
	"time"

	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	StorageModeReadWrite = "read_write"
	StorageModeReadOnly  = "read_only"

	CommitPolicyOnSuccess = "on_success"
	CommitPolicyAlways    = "always"

	CommitStatusCommitted = "committed"
	CommitStatusUnchanged = "unchanged"
	CommitStatusSkipped   = "skipped"
	CommitStatusFailed    = "failed"

	SandboxExecQueued    = "queued"
	SandboxExecRunning   = "running"
	SandboxExecSucceeded = "succeeded"
	SandboxExecFailed    = "failed"
	SandboxExecCanceled  = "canceled"
	SandboxExecTimedOut  = "timed_out"
	SandboxExecUnknown   = "unknown"
)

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
	Name              string   `json:"name" required:"true" doc:"模板唯一标识，例如 python 或 analytics"`
	Description       string   `json:"description,omitempty"`
	Image             string   `json:"image,omitempty" doc:"容器镜像地址或固定摘要"`
	CPU               string   `json:"cpu,omitempty"`
	Memory            string   `json:"memory,omitempty"`
	GatewayName       string   `json:"gateway_name,omitempty" doc:"绑定的出网网关名称"`
	EnvProfileIDs     []string `json:"env_profile_ids,omitempty" doc:"绑定的环境变量配置 ID 列表"`
	StartupScript     string   `json:"startup_script,omitempty" doc:"新沙箱首次启动时执行的初始化脚本"`
	DefaultTimeoutSec int      `json:"default_timeout_sec,omitempty"`
	MaxTimeoutSec     int      `json:"max_timeout_sec,omitempty"`
	WarmPoolSize      int      `json:"warm_pool_size,omitempty"`
	IsShared          bool     `json:"is_shared,omitempty"`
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
	WarmTemplateHash    string     `json:"warm_template_hash,omitempty"`
	WarmVersion         int64      `json:"warm_version,omitempty"`
	WarmLastUsedAt      *time.Time `json:"warm_last_used_at,omitempty"`
	RecoveryState       string     `json:"recovery_state,omitempty"`
	RecoverySandboxTask string     `json:"recovery_sandbox_task,omitempty"`
	RecoveryError       string     `json:"recovery_error,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type StorageVersion struct {
	StorageID     string    `json:"storage_id"`
	Version       int64     `json:"version"`
	ParentVersion int64     `json:"parent_version"`
	ManifestKey   string    `json:"manifest_key"`
	SourceExecID  string    `json:"source_exec_id,omitempty"`
	TotalBytes    int64     `json:"total_bytes"`
	FileCount     int       `json:"file_count"`
	CreatedAt     time.Time `json:"created_at"`
}

type StorageEntry struct {
	StorageID   string    `json:"storage_id,omitempty"`
	Version     int64     `json:"version,omitempty"`
	Path        string    `json:"path"`
	Size        int64     `json:"size"`
	Mode        int       `json:"mode"`
	SHA256      string    `json:"sha256"`
	BlobKey     string    `json:"blob_key,omitempty"`
	ContentType string    `json:"content_type,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type StorageManifest struct {
	StorageID     string         `json:"storage_id"`
	Version       int64          `json:"version"`
	ParentVersion int64          `json:"parent_version"`
	TotalBytes    int64          `json:"total_bytes"`
	FileCount     int            `json:"file_count"`
	CreatedAt     time.Time      `json:"created_at"`
	Entries       []StorageEntry `json:"entries"`
}

type SandboxExecInput struct {
	Path       string `json:"path" doc:"同步到沙箱工作目录内的相对路径"`
	FileRef    string `json:"file_ref,omitempty" doc:"由 files.upload 返回的临时输入引用"`
	Content    string `json:"content,omitempty" doc:"小文件内联文本内容"`
	ContentB64 string `json:"content_base64,omitempty" doc:"小文件内联 Base64 内容"`
}

type SandboxExecRequest struct {
	Template       string             `json:"template,omitempty" doc:"管理员预登记的运行模板名，留空使用默认环境"`
	Command        []string           `json:"command" required:"true" doc:"要执行的命令参数数组"`
	Workdir        string             `json:"workdir,omitempty" doc:"工作目录内相对路径"`
	TimeoutSeconds int                `json:"timeout_seconds,omitempty" doc:"命令执行超时秒数"`
	WaitSeconds    int                `json:"wait_seconds,omitempty" doc:"同步等待秒数，为 0 时立即返回 exec_id"`
	IdempotencyKey string             `json:"idempotency_key,omitempty" doc:"幂等键，重复提交返回同一次执行结果"`
	Env            map[string]string  `json:"env,omitempty" doc:"追加到本次执行的非敏感环境变量"`
	Inputs         []SandboxExecInput `json:"inputs,omitempty" doc:"本次执行需要注入的临时输入文件"`
	Outputs        []string           `json:"outputs,omitempty" doc:"执行结束后需要发布为产物的相对路径列表"`
	StorageKey     string             `json:"storage_key,omitempty" doc:"持久化文件空间逻辑标识"`
	StorageMode    string             `json:"storage_mode,omitempty" doc:"read_write 或 read_only，默认 read_write" enum:"read_write,read_only"`
	MountPaths     []string           `json:"mount_paths,omitempty" doc:"限定本次同步进沙箱的子路径白名单"`
	CommitPolicy   string             `json:"commit_policy,omitempty" doc:"on_success 或 always，默认 on_success" enum:"on_success,always"`
}

type SandboxExecution struct {
	ExecID           string                  `json:"exec_id"`
	Atespace         string                  `json:"atespace"`
	CallerID         string                  `json:"caller_id,omitempty"`
	EndUserID        string                  `json:"end_user_id,omitempty"`
	IdempotencyKey   string                  `json:"idempotency_key,omitempty"`
	Template         string                  `json:"template,omitempty"`
	Command          []string                `json:"command"`
	Workdir          string                  `json:"workdir,omitempty"`
	Status           string                  `json:"status"`
	ExitCode         *int                    `json:"exit_code,omitempty"`
	Output           string                  `json:"output,omitempty"`
	Error            string                  `json:"error,omitempty"`
	StorageKey       string                  `json:"storage_key,omitempty"`
	StorageMode      string                  `json:"storage_mode,omitempty"`
	CommitPolicy     string                  `json:"commit_policy,omitempty"`
	CommitStatus     string                  `json:"commit_status,omitempty"`
	CommitError      string                  `json:"commit_error,omitempty"`
	BaseVersion      int64                   `json:"base_version,omitempty"`
	CommittedVersion int64                   `json:"committed_version,omitempty"`
	Artifacts        []protocol.ArtifactInfo `json:"artifacts,omitempty"`
	DurationMs       int64                   `json:"duration_ms,omitempty"`
	StartedAt        *time.Time              `json:"started_at,omitempty"`
	FinishedAt       *time.Time              `json:"finished_at,omitempty"`
	CreatedAt        time.Time               `json:"created_at"`
	UpdatedAt        time.Time               `json:"updated_at"`
	StorageID        string                  `json:"-"`
	SandboxTask      string                  `json:"-"`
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
	Path       string `json:"path" required:"true"`
	Version    int64  `json:"version,omitempty"`
	Encoding   string `json:"encoding,omitempty" doc:"utf8 或 base64，默认 utf8" enum:"utf8,base64"`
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
	Path            string `json:"path" required:"true"`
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
	Path            string `json:"path" required:"true"`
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
	Path       string `json:"path" required:"true"`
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

type SandboxInstanceDetail struct {
	Instance     SandboxInstance    `json:"instance"`
	StorageSpace *StorageSpace      `json:"storage_space,omitempty"`
	Executions   []SandboxExecution `json:"executions"`
}

type SandboxDebugExecRequest struct {
	TaskName       string   `json:"task_name" required:"true" doc:"在线沙箱实例名称"`
	Command        []string `json:"command" required:"true" doc:"要在实例内执行的命令参数数组"`
	Workdir        string   `json:"workdir,omitempty" doc:"工作目录内相对路径"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty" doc:"命令超时秒数，默认 30，最大 120"`
}

type SandboxDebugExecResult struct {
	TaskName   string `json:"task_name"`
	ExitCode   int    `json:"exit_code"`
	Output     string `json:"output"`
	DurationMs int64  `json:"duration_ms"`
}

type SandboxPolicyRecord struct {
	Atespace               string    `json:"atespace"`
	EphemeralIdleSeconds   int       `json:"ephemeral_idle_seconds"`
	PersistentIdleSeconds  int       `json:"persistent_idle_seconds"`
	StorageWarmIdleSeconds int       `json:"storage_warm_idle_seconds"`
	DefaultWarmPoolSize    *int      `json:"default_warm_pool_size,omitempty"`
	UpdatedAt              time.Time `json:"updated_at,omitempty"`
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
	EphemeralIdleSeconds   int  `json:"ephemeral_idle_seconds,omitempty" doc:"临时会话沙箱空闲销毁秒数，30 到 86400"`
	PersistentIdleSeconds  int  `json:"persistent_idle_seconds,omitempty" doc:"共享与持久沙箱空闲休眠秒数，30 到 604800"`
	StorageWarmIdleSeconds int  `json:"storage_warm_idle_seconds,omitempty" doc:"独立沙箱热缓存空闲销毁秒数，15 到 86400"`
	DefaultWarmPoolSize    *int `json:"default_warm_pool_size,omitempty" doc:"默认模板预热池实例数，0 到 16"`
	Reset                  bool `json:"reset,omitempty" doc:"设为 true 清除自定义策略并恢复默认配置"`
}
