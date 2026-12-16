package apexclient

import (
	"cmp"
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var saSessionRe = regexp.MustCompile(`^sa_[a-zA-Z0-9_-]+_[0-9a-fA-F]{8}_(.+)$`)

func CleanSessionID(raw string) string {
	if m := saSessionRe.FindStringSubmatch(strings.TrimSpace(raw)); len(m) == 2 && m[1] != "" {
		return m[1]
	}
	return cmp.Or(strings.TrimSpace(raw), "default")
}

type (
	agentRef struct {
		AssistantID    string `json:"assistant_id,omitempty"`
		AssistantName  string `json:"assistant_name,omitempty"`
		SessionID      string `json:"session_id,omitempty"`
		TaskName       string `json:"task_name,omitempty"`
		SmartAgentID   string `json:"smart_agent_id,omitempty"`
		SmartAgentName string `json:"smart_agent_name,omitempty"`
	}
	PortalArtifact struct {
		Key          string `json:"key"`
		Filename     string `json:"filename"`
		Size         int64  `json:"size,omitempty"`
		ContentType  string `json:"content_type,omitempty"`
		DownloadPath string `json:"download_path"`
	}
	PortalRunFilter struct {
		AssistantID, SessionID, Source, Status, TraceID, Query string
		Limit, Offset                                          int
	}
	PortalRunListResult struct {
		Runs   []PortalRunRecord `json:"runs"`
		Total  int               `json:"total"`
		Limit  int               `json:"limit"`
		Offset int               `json:"offset"`
	}
	PortalRunTimeBucket struct {
		Bucket        string  `json:"bucket"`
		TotalRuns     int     `json:"total_runs"`
		CompletedRuns int     `json:"completed_runs"`
		FailedRuns    int     `json:"failed_runs"`
		AvgDurationMs int64   `json:"avg_duration_ms"`
		TotalTokens   int64   `json:"total_tokens"`
		EstimatedCost float64 `json:"estimated_cost"`
	}
	PortalSourceStats struct {
		Source        string  `json:"source"`
		TotalRuns     int     `json:"total_runs"`
		CompletedRuns int     `json:"completed_runs"`
		FailedRuns    int     `json:"failed_runs"`
		AvgDurationMs int64   `json:"avg_duration_ms"`
		EstimatedCost float64 `json:"estimated_cost"`
	}
	PortalAssistantStats struct {
		TotalRuns     int     `json:"total_runs"`
		CompletedRuns int     `json:"completed_runs"`
		FailedRuns    int     `json:"failed_runs"`
		AvgDurationMs int64   `json:"avg_duration_ms"`
		InputTokens   int64   `json:"input_tokens"`
		OutputTokens  int64   `json:"output_tokens"`
		EstimatedCost float64 `json:"estimated_cost"`
		CostCurrency  string  `json:"cost_currency"`
		agentRef
	}
	PortalTraceRunNode struct {
		Run      PortalRunRecord      `json:"run"`
		Spans    []PortalTraceSpan    `json:"spans"`
		Children []PortalTraceRunNode `json:"children,omitempty"`
	}
	PortalRunRecord struct {
		ID            string           `json:"id"`
		TraceID       string           `json:"trace_id,omitempty"`
		ParentRunID   string           `json:"parent_run_id,omitempty"`
		Source        string           `json:"source,omitempty"`
		CallerName    string           `json:"caller_name,omitempty"`
		Model         string           `json:"model,omitempty"`
		Prompt        string           `json:"prompt,omitempty"`
		Content       string           `json:"content,omitempty"`
		Status        string           `json:"status"`
		ErrorMessage  string           `json:"error_message,omitempty"`
		CreatedAt     string           `json:"created_at"`
		FinishedAt    string           `json:"finished_at,omitempty"`
		DurationMs    int64            `json:"duration_ms,omitempty"`
		FirstTokenMs  int64            `json:"first_token_ms,omitempty"`
		InputTokens   int64            `json:"input_tokens,omitempty"`
		OutputTokens  int64            `json:"output_tokens,omitempty"`
		EstimatedCost float64          `json:"estimated_cost,omitempty"`
		CostCurrency  string           `json:"cost_currency,omitempty"`
		ToolCallCount int              `json:"tool_call_count,omitempty"`
		Artifacts     []PortalArtifact `json:"artifacts,omitempty"`
		agentRef
	}
	PortalRunStats struct {
		Range string `json:"range"`
		PortalAssistantStats
		CanceledRuns    int                    `json:"canceled_runs"`
		RunningRuns     int                    `json:"running_runs"`
		SuccessRate     float64                `json:"success_rate"`
		P50DurationMs   int64                  `json:"p50_duration_ms"`
		P95DurationMs   int64                  `json:"p95_duration_ms"`
		MaxDurationMs   int64                  `json:"max_duration_ms"`
		AvgFirstTokenMs int64                  `json:"avg_first_token_ms"`
		TotalTokens     int64                  `json:"total_tokens"`
		CostByCurrency  map[string]float64     `json:"cost_by_currency,omitempty"`
		TimeSeries      []PortalRunTimeBucket  `json:"time_series"`
		BySource        []PortalSourceStats    `json:"by_source"`
		ByAssistant     []PortalAssistantStats `json:"by_assistant"`
		ByAgent         []PortalAssistantStats `json:"by_agent,omitempty"`
		BySmartAgent    []PortalAssistantStats `json:"by_smart_agent,omitempty"`
	}
	PortalTraceSpan struct {
		ID         string `json:"id"`
		Kind       string `json:"kind"`
		Name       string `json:"name"`
		Status     string `json:"status,omitempty"`
		OffsetMs   int64  `json:"offset_ms"`
		DurationMs int64  `json:"duration_ms"`
		Input      string `json:"input,omitempty"`
		Output     string `json:"output,omitempty"`
		ExitCode   *int   `json:"exit_code,omitempty"`
	}
	PortalRunTraceDetail struct {
		TraceID       string             `json:"trace_id"`
		FocusRunID    string             `json:"focus_run_id"`
		Root          PortalTraceRunNode `json:"root"`
		TotalRuns     int                `json:"total_runs"`
		TotalDuration int64              `json:"total_duration_ms"`
		TotalTokens   int64              `json:"total_tokens"`
		EstimatedCost float64            `json:"estimated_cost"`
		CostCurrency  string             `json:"cost_currency"`
	}
	PortalSessionSummary struct {
		MessageCount  int      `json:"message_count"`
		RunCount      int      `json:"run_count"`
		Sources       []string `json:"sources,omitempty"`
		LastPrompt    string   `json:"last_prompt,omitempty"`
		LastMessage   string   `json:"last_message,omitempty"`
		TotalTokens   int64    `json:"total_tokens"`
		EstimatedCost float64  `json:"estimated_cost"`
		CostCurrency  string   `json:"cost_currency,omitempty"`
		LastUpdatedAt string   `json:"last_updated_at"`
		agentRef
	}
)

func each[T any](s []T, fn func(*T)) []T {
	for i := range s {
		fn(&s[i])
	}
	return append([]T{}, s...)
}
func (a *agentRef) clean(fb string) {
	a.AssistantID = cmp.Or(strings.TrimSpace(a.AssistantID), strings.TrimSpace(a.TaskName), strings.TrimSpace(a.SmartAgentID))
	a.AssistantName = cmp.Or(strings.TrimSpace(a.AssistantName), strings.TrimSpace(a.SmartAgentName), strings.TrimSpace(a.TaskName), a.AssistantID, fb)
	a.TaskName, a.SmartAgentID, a.SmartAgentName = "", "", ""
	if fb != "" || a.SessionID != "" {
		a.SessionID = CleanSessionID(a.SessionID)
	}
}
func cleanRun(r *PortalRunRecord) {
	r.clean("智能体助手")
	dl := "api/portal/artifacts/download?key="
	r.Artifacts = each(slices.DeleteFunc(r.Artifacts, func(a PortalArtifact) bool { return strings.TrimSpace(a.Key) == "" }), func(a *PortalArtifact) { a.DownloadPath = dl + url.QueryEscape(a.Key) })
}
func cleanNode(n *PortalTraceRunNode) {
	cleanRun(&n.Run)
	n.Spans = slices.DeleteFunc(append([]PortalTraceSpan{}, n.Spans...), func(s PortalTraceSpan) bool { return s.Kind == "webhook" })
	n.Children = each(n.Children, cleanNode)
}
func (c *Client) GetRunStats(ctx context.Context, auth ForwardAuth, assistantID, rangeStr string) (PortalRunStats, int, error) {
	s, st, err := doRPC[PortalRunStats](ctx, c, auth, "run.stats", map[string]any{"task": strings.TrimSpace(assistantID), "range": strings.TrimSpace(rangeStr)})
	s.clean("")
	src := s.ByAgent
	if len(src) == 0 {
		src = s.BySmartAgent
	}
	s.TimeSeries = append([]PortalRunTimeBucket{}, s.TimeSeries...)
	s.BySource = append([]PortalSourceStats{}, s.BySource...)
	s.ByAssistant = each(src, func(a *PortalAssistantStats) { a.clean("") })
	s.ByAgent, s.BySmartAgent = nil, nil
	return s, st, err
}
func (c *Client) ListRuns(ctx context.Context, auth ForwardAuth, f PortalRunFilter) (PortalRunListResult, int, error) {
	payload := map[string]any{
		"task":       strings.TrimSpace(f.AssistantID),
		"session_id": strings.TrimSpace(f.SessionID),
		"source":     strings.TrimSpace(f.Source),
		"status":     strings.TrimSpace(f.Status),
		"trace_id":   strings.TrimSpace(f.TraceID),
		"q":          strings.TrimSpace(f.Query),
		"limit":      f.Limit,
		"offset":     f.Offset,
	}
	r, st, err := doRPC[PortalRunListResult](ctx, c, auth, "run.list", payload)
	r.Runs = each(r.Runs, cleanRun)
	return r, st, err
}
func (c *Client) GetRunTrace(ctx context.Context, auth ForwardAuth, runID string) (PortalRunTraceDetail, int, error) {
	d, st, err := doRPC[PortalRunTraceDetail](ctx, c, auth, "run.trace", map[string]any{"id": runID})
	cleanNode(&d.Root)
	return d, st, err
}
func (c *Client) ListGlobalSessions(ctx context.Context, auth ForwardAuth, assistantID, query string, limit int) ([]PortalSessionSummary, int, error) {
	r, st, err := doRPC[struct{ Sessions []PortalSessionSummary }](ctx, c, auth, "session.list", map[string]any{"task": strings.TrimSpace(assistantID), "q": strings.TrimSpace(query), "limit": limit})
	return slices.DeleteFunc(each(r.Sessions, func(s *PortalSessionSummary) { s.clean("") }), func(s PortalSessionSummary) bool { return s.AssistantID == "" }), st, err
}
