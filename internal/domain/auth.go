package domain

import "time"

type User struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	DisplayName  string    `json:"display_name"`
	Role         string    `json:"role"`
	PasswordHash string    `json:"-"`
	Disabled     bool      `json:"disabled"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}
type UserSession struct {
	TokenHash string    `json:"-"`
	UserID    string    `json:"user_id"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}
type APIKey struct {
	ID            string     `json:"id"`
	UserID        string     `json:"user_id"`
	Username      string     `json:"username,omitempty"`
	TenantID      string     `json:"tenant_id,omitempty"`
	Name          string     `json:"name"`
	KeyPrefix     string     `json:"key_prefix"`
	KeyHash       string     `json:"-"`
	Scopes        []string   `json:"scopes"`
	AllowedAgents []string   `json:"allowed_agents"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	Revoked       bool       `json:"revoked"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}
type LoginRequest struct {
	Username string `json:"username" required:"true"`
	Password string `json:"password" required:"true"`
}
type CreateUserRequest struct {
	Username    string `json:"username" required:"true"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password" required:"true"`
	Role        string `json:"role" doc:"平台角色 member 或 admin" enum:"member,admin"`
	TenantID    string `json:"tenant_id,omitempty" doc:"普通用户首次加入的租户，省略时加入 default"`
	TenantRole  string `json:"tenant_role,omitempty" doc:"租户角色 caller、developer 或 admin，默认 developer" enum:"caller,developer,admin"`
}
type UpdateUserRequest struct {
	DisplayName *string `json:"display_name,omitempty"`
	Role        *string `json:"role,omitempty"`
	Disabled    *bool   `json:"disabled,omitempty"`
	Password    *string `json:"password,omitempty"`
}
type ChangePasswordRequest struct {
	OldPassword string `json:"old_password" required:"true"`
	NewPassword string `json:"new_password" required:"true"`
}
type CreateAPIKeyRequest struct {
	Name          string   `json:"name" required:"true"`
	TenantID      string   `json:"tenant_id,omitempty"`
	Scopes        []string `json:"scopes,omitempty"`
	AllowedAgents []string `json:"allowed_agents,omitempty"`
	ExpiresInDays int      `json:"expires_in_days,omitempty"`
}
type CreateAPIKeyResponse struct {
	Key       APIKey `json:"key"`
	Plaintext string `json:"plaintext"`
}
type Tenant struct {
	ID          string    `json:"id"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	IsDefault   bool      `json:"is_default"`
	CreatedBy   string    `json:"created_by,omitempty"`
	MemberRole  string    `json:"member_role,omitempty"`
	MemberCount int       `json:"member_count,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}
type TenantMember struct {
	TenantID    string    `json:"tenant_id"`
	UserID      string    `json:"user_id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	UserRole    string    `json:"user_role"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"created_at"`
}
type CreateTenantRequest struct {
	Slug        string `json:"slug" required:"true"`
	Name        string `json:"name" required:"true"`
	Description string `json:"description,omitempty"`
}
type UpdateTenantRequest struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
}
type UpsertTenantMemberRequest struct {
	UserID   string `json:"user_id,omitempty"`
	Username string `json:"username,omitempty"`
	Role     string `json:"role" required:"true" enum:"caller,developer,admin"`
}
type AuthPrincipal struct {
	User                                          User
	AuthType, KeyID, KeyName, KeyPrefix, TenantID string
	Scopes, AllowedAgents                         []string
}
type TenantQuota struct {
	TenantID          string    `json:"tenant_id"`
	RPMLimit          int       `json:"rpm_limit"`
	MaxConcurrentRuns int       `json:"max_concurrent_runs"`
	MaxRunningTasks   int       `json:"max_running_tasks"`
	DailyTokenLimit   int64     `json:"daily_token_limit"`
	DailyCostLimit    float64   `json:"daily_cost_limit"`
	MonthlyCostLimit  float64   `json:"monthly_cost_limit"`
	UpdatedAt         time.Time `json:"updated_at,omitempty"`
}
type TenantUsageSummary struct {
	TenantID      string  `json:"tenant_id"`
	ActiveRuns    int     `json:"active_runs"`
	RunningTasks  int     `json:"running_tasks"`
	DailyTokens   int64   `json:"daily_tokens"`
	DailyCost     float64 `json:"daily_cost"`
	MonthlyTokens int64   `json:"monthly_tokens"`
	MonthlyCost   float64 `json:"monthly_cost"`
}
type TenantQuotaStatus struct {
	Quota TenantQuota        `json:"quota"`
	Usage TenantUsageSummary `json:"usage"`
}
type RetentionPruneResult struct {
	RunEventsDeleted         int64 `json:"run_events_deleted"`
	RunsDeleted              int64 `json:"runs_deleted"`
	WebhookDeliveriesDeleted int64 `json:"webhook_deliveries_deleted"`
	LifecycleEventsDeleted   int64 `json:"lifecycle_events_deleted"`
	AuditLogsDeleted         int64 `json:"audit_logs_deleted,omitempty"`
	WebhookOutboxDeleted     int64 `json:"webhook_outbox_deleted,omitempty"`
}
type AuditLog struct {
	ID            string         `json:"id"`
	TenantID      string         `json:"tenant_id,omitempty"`
	ActorUserID   string         `json:"actor_user_id,omitempty"`
	ActorUsername string         `json:"actor_username,omitempty"`
	AuthType      string         `json:"auth_type,omitempty"`
	KeyID         string         `json:"key_id,omitempty"`
	Action        string         `json:"action"`
	ResourceType  string         `json:"resource_type"`
	ResourceID    string         `json:"resource_id,omitempty"`
	Status        string         `json:"status"`
	Detail        map[string]any `json:"detail,omitempty"`
	ClientIP      string         `json:"client_ip,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
}
type AuditLogFilter struct {
	TenantID     string
	Action       string
	ResourceType string
	Actor        string
	Limit        int
	Offset       int
}
