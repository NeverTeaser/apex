package domain

import "time"

type LifecycleFilter struct {
	Atespace, TaskName, EndUserID string
	From                          *time.Time
	AllowedTasks                  []string // nil means unrestricted, empty means none
	Kind                          string
	Limit, Offset                 int
}
type LifecycleEvent struct {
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
type LifecycleReport struct {
	Starts     int              `json:"starts"`
	Ready      int              `json:"ready"`
	Failed     int              `json:"failed"`
	AvgReadyMs int64            `json:"avg_ready_ms"`
	Sessions   int              `json:"sessions"`
	Historical int              `json:"historical"`
	Total      int              `json:"total"`
	Events     []LifecycleEvent `json:"events"`
}
