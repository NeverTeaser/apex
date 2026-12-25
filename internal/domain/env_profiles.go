package domain

import "time"

type EnvVarEntry struct {
	Key      string `json:"key"`
	Value    string `json:"value,omitempty"`
	Secret   bool   `json:"secret,omitempty"`
	HasValue bool   `json:"has_value,omitempty"`
}
type EnvProfile struct {
	ID            string        `json:"id"`
	TenantID      string        `json:"tenant_id,omitempty"`
	Name          string        `json:"name"`
	Description   string        `json:"description,omitempty"`
	Entries       []EnvVarEntry `json:"entries"`
	AutoInject    bool          `json:"auto_inject"`
	TargetRunners []string      `json:"target_runners,omitempty"`
	Enabled       bool          `json:"enabled"`
	IsShared      bool          `json:"is_shared,omitempty"`
	OwnerID       string        `json:"owner_id,omitempty"`
	OwnerUsername string        `json:"owner_username,omitempty"`
	CreatedAt     time.Time     `json:"created_at"`
	UpdatedAt     time.Time     `json:"updated_at"`
}
type UpsertEnvProfileRequest struct {
	ID            string        `json:"id,omitempty"`
	Name          string        `json:"name" required:"true"`
	Description   string        `json:"description,omitempty"`
	Entries       []EnvVarEntry `json:"entries"`
	AutoInject    bool          `json:"auto_inject"`
	TargetRunners []string      `json:"target_runners,omitempty"`
	Enabled       *bool         `json:"enabled,omitempty"`
	IsShared      bool          `json:"is_shared,omitempty"`
}
