package service

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func stripEndUserPrefix(eu, sid string) string {
	if eu != "" {
		if trimmed, ok := strings.CutPrefix(sid, EndUserSessionPrefix(eu)); ok && trimmed != "" {
			return trimmed
		}
	}
	return sid
}
func mapEUSession(ctx context.Context, eu, sid string) string {
	if eu != "" && sid != "" {
		if _, mapped, err := MapEndUserSessionID(ctx, sid); err == nil {
			return mapped
		}
	}
	return sid
}
func allowRunVisible(allowed map[string]bool, taskName string) bool {
	return allowed[strings.ToLower(taskName)]
}
func (s *HubService) allowedTaskSetForCaller(ctx context.Context, atespace string) (map[string]bool, bool) {
	if domain.IsAdmin(ctx) {
		return nil, true
	}
	if p, ok := domain.AuthPrincipalFrom(ctx); ok && p.AuthType == "api_key" && !domain.PrincipalAllowsAllAgents(p) {
		m := make(map[string]bool, len(p.AllowedAgents))
		for _, a := range p.AllowedAgents {
			if t := strings.TrimSpace(a); t != "" {
				m[strings.ToLower(t)] = true
			}
		}
		return m, false
	}
	ok := s.RequireTenantAccess(ctx, atespace, "caller") == nil
	return pick(ok, map[string]bool(nil), map[string]bool{}), ok
}
func (s *HubService) authorizeObsScope(ctx context.Context, atespace, taskName string) (string, error) {
	ns := s.activeTenantOf(ctx, atespace)
	if err := firstErr(s.requireMeta("PostgreSQL run store not enabled"), s.requireTaskAccess(ctx, ns, taskName)); err != nil {
		return "", err
	}
	return ns, nil
}
func (s *HubService) ListRuns(ctx context.Context, filter domain.RunFilter) (domain.RunListResult, error) {
	filter.TaskName = strings.TrimSpace(filter.TaskName)
	ns, err := s.authorizeObsScope(ctx, filter.Atespace, filter.TaskName)
	if err != nil {
		return domain.RunListResult{}, err
	}
	eu := domain.EndUserIDFrom(ctx)
	filter.Atespace, filter.EndUserID, filter.SessionID = ns, defaultStr(eu, filter.EndUserID), mapEUSession(ctx, eu, filter.SessionID)
	res, err := wrapUp(s.meta.ListRuns(ctx, filter))
	if err != nil {
		return domain.RunListResult{}, err
	}
	for i := range res.Runs {
		res.Runs[i].SessionID = stripEndUserPrefix(eu, res.Runs[i].SessionID)
		s.enrichRunStepSummary(ctx, &res.Runs[i])
	}
	if allowed, allowAll := s.allowedTaskSetForCaller(ctx, ns); !allowAll {
		res.Runs = slices.DeleteFunc(res.Runs, func(r domain.AgentRun) bool { return !allowRunVisible(allowed, r.TaskName) })
		res.Total = len(res.Runs)
	}
	return res, nil
}
func (s *HubService) GetRunStats(ctx context.Context, atespace, taskName, rangeStr string) (domain.RunStats, error) {
	taskName = strings.TrimSpace(taskName)
	ns, err := s.authorizeObsScope(ctx, atespace, taskName)
	if err != nil {
		return domain.RunStats{}, err
	}
	r, from := observationRange(rangeStr)
	stats, err := wrapUp(s.meta.GetRunStats(ctx, ns, taskName, r, from))
	if err != nil {
		return domain.RunStats{}, err
	}
	if allowed, allowAll := s.allowedTaskSetForCaller(ctx, ns); !allowAll && taskName == "" {
		var totRuns, okRuns, failRuns int
		var inTok, outTok int64
		var estCost float64
		stats.ByAgent = slices.DeleteFunc(stats.ByAgent, func(a domain.AgentStatsBreakdown) bool {
			if !allowed[strings.ToLower(a.TaskName)] {
				return true
			}
			totRuns, okRuns, failRuns, inTok, outTok, estCost = totRuns+a.TotalRuns, okRuns+a.CompletedRuns, failRuns+a.FailedRuns, inTok+a.InputTokens, outTok+a.OutputTokens, estCost+a.EstimatedCost
			return false
		})
		// INV-35: Reconcile top-level aggregates so restricted API keys never see unauthorized tenant spend/end-users/latencies.
		finished := okRuns + failRuns
		stats.TotalRuns, stats.CompletedRuns, stats.FailedRuns, stats.CanceledRuns, stats.RunningRuns = totRuns, okRuns, failRuns, 0, 0
		stats.SuccessRate = pick(finished > 0, float64(okRuns)/float64(finished), 0)
		stats.AvgDurationMs, stats.P50DurationMs, stats.P95DurationMs, stats.MaxDurationMs, stats.AvgFirstTokenMs = 0, 0, 0, 0, 0
		stats.InputTokens, stats.OutputTokens, stats.TotalTokens, stats.EstimatedCost = inTok, outTok, inTok+outTok, roundCost(estCost)
		stats.CostByCurrency, stats.ByEndUser, stats.BySource, stats.TimeSeries = nil, nil, nil, nil
	}
	return stats, nil
}
func (s *HubService) ListGlobalSessions(ctx context.Context, atespace, taskName, sessionID, query string, limit, offset int) ([]domain.GlobalSessionSummary, error) {
	items, _, err := s.ListGlobalSessionsPage(ctx, atespace, taskName, sessionID, query, limit, offset)
	return items, err
}

type globalSessionsWithTotalStore interface {
	ListGlobalSessionsWithTotal(ctx context.Context, atespace, taskName, sessionID, query string, limit, offset int) ([]domain.GlobalSessionSummary, int, error)
}

func (s *HubService) ListGlobalSessionsPage(ctx context.Context, atespace, taskName, sessionID, query string, limit, offset int) ([]domain.GlobalSessionSummary, int, error) {
	taskName = strings.TrimSpace(taskName)
	ns, err := s.authorizeObsScope(ctx, atespace, taskName)
	if err != nil {
		return nil, 0, err
	}
	eu := domain.EndUserIDFrom(ctx)
	mappedSID := mapEUSession(ctx, eu, sessionID)
	var (
		items []domain.GlobalSessionSummary
		total int
	)
	if paged, ok := s.meta.(globalSessionsWithTotalStore); ok {
		items, total, err = paged.ListGlobalSessionsWithTotal(ctx, ns, taskName, mappedSID, query, limit, offset)
		if err != nil {
			return nil, 0, errUp(err)
		}
	} else {
		items, err = wrapUp(s.meta.ListGlobalSessions(ctx, ns, taskName, mappedSID, query, limit, offset))
		if err != nil {
			return nil, 0, err
		}
		total = max(0, offset) + len(items)
	}
	for i := range items {
		items[i].ExtraEnv = maskSessionExtraEnv(items[i].ExtraEnv)
		items[i].SessionID = stripEndUserPrefix(eu, items[i].SessionID)
	}
	beforeFilter := len(items)
	if sessionID == "" {
		items = slices.DeleteFunc(items, func(it domain.GlobalSessionSummary) bool {
			if len(it.Sources) == 1 && it.Sources[0] == domain.RunSourceCollab {
				return true
			}
			return it.RunCount == 0 && (strings.HasPrefix(it.TaskName, "sub-") || strings.HasPrefix(it.SessionID, "sw-"))
		})
	}
	if allowed, allowAll := s.allowedTaskSetForCaller(ctx, ns); !allowAll {
		items = slices.DeleteFunc(items, func(it domain.GlobalSessionSummary) bool {
			return !allowRunVisible(allowed, it.TaskName)
		})
	}
	if removed := beforeFilter - len(items); removed > 0 {
		total = max(len(items), total-removed)
	}
	return items, total, nil
}
func (s *HubService) GetRunTrace(ctx context.Context, runID string) (domain.RunTraceDetail, error) {
	focus, err := s.GetRun(ctx, runID)
	if err != nil {
		return domain.RunTraceDetail{}, err
	}
	traceID := defaultStr(focus.TraceID, focus.ID)
	rawRuns, err := s.meta.ListRunsByTrace(ctx, traceID)
	if err != nil || len(rawRuns) == 0 {
		rawRuns = []domain.AgentRun{*focus}
	}
	// INV-06: Strictly scope trace runs to caller's authorized tenant, end-user, and allowed_agents.
	eu, allowed, allowAll := domain.EndUserIDFrom(ctx), map[string]bool(nil), false
	allowed, allowAll = s.allowedTaskSetForCaller(ctx, focus.Atespace)
	allRuns, hasFocus := make([]domain.AgentRun, 0, len(rawRuns)), false
	for _, r := range rawRuns {
		if strings.EqualFold(r.Atespace, focus.Atespace) && (eu == "" || r.EndUserID == eu) && (allowAll || allowRunVisible(allowed, r.TaskName)) {
			hasFocus, allRuns = hasFocus || r.ID == focus.ID, append(allRuns, r)
		}
	}
	if !hasFocus {
		allRuns = append([]domain.AgentRun{*focus}, allRuns...)
	}
	nodes, order := make(map[string]*domain.TraceRunNode, len(allRuns)), make([]string, 0, len(allRuns))
	var totalTokens int64
	var totalCost float64
	costCurrency, minStart, maxEnd := defaultStr(focus.CostCurrency, "CNY"), time.Time{}, time.Time{}
	for _, r := range allRuns {
		events, _ := s.meta.ListRunEvents(ctx, r.ID, 0)
		var extraSpans []domain.TraceSpan
		events, extraSpans = s.enrichLiveRunForTrace(ctx, &r, events)
		deliveries, _ := s.meta.ListWebhookDeliveries(ctx, r.Atespace, r.ID, 20)
		spans := append(buildTraceSpans(r, events, deliveries), extraSpans...)
		nodes[r.ID], order = &domain.TraceRunNode{Run: r, Spans: spans, Deliveries: deliveries}, append(order, r.ID)
		totalTokens, totalCost, costCurrency = totalTokens+r.InputTokens+r.OutputTokens, totalCost+r.EstimatedCost, pick(r.CostCurrency != "" && r.EstimatedCost > 0, r.CostCurrency, costCurrency)
		minStart = pick(minStart.IsZero() || r.CreatedAt.Before(minStart), r.CreatedAt, minStart)
		end := ptrOr(r.FinishedAt, time.Now().UTC())
		if r.FinishedAt == nil && len(events) > 0 {
			end = events[len(events)-1].CreatedAt
		}
		maxEnd = maxTime(maxEnd, end)
	}
	childIDs, rootID, visited := map[string][]string{}, "", map[string]bool{}
	for _, id := range order {
		if pid := strings.TrimSpace(nodes[id].Run.ParentRunID); pid != "" && pid != id && nodes[pid] != nil {
			childIDs[pid] = append(childIDs[pid], id)
		} else {
			rootID = defaultStr(rootID, id)
		}
	}
	var attach func(string) domain.TraceRunNode
	attach = func(id string) domain.TraceRunNode {
		visited[id] = true
		n := *nodes[id]
		for _, cid := range childIDs[id] {
			if !visited[cid] {
				n.Children = append(n.Children, attach(cid))
			}
		}
		return n
	}
	rootNode := attach(defaultStr(rootID, focus.ID))
	for _, id := range order {
		if !visited[id] {
			rootNode.Children = append(rootNode.Children, attach(id))
		}
	}
	totalDur := pick(!minStart.IsZero() && maxEnd.After(minStart), maxEnd.Sub(minStart).Milliseconds(), focus.DurationMs)
	return domain.RunTraceDetail{TraceID: traceID, FocusRunID: focus.ID, Root: rootNode, TotalRuns: len(allRuns), TotalTokens: totalTokens, EstimatedCost: roundCost(totalCost), CostCurrency: costCurrency, TotalDuration: max(int64(0), totalDur)}, nil
}
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
func roundCost(v float64) float64 {
	return pick(math.IsNaN(v) || math.IsInf(v, 0) || v < 0, 0, math.Round(v*1_000_000)/1_000_000)
}
func (s *HubService) computeRunMetrics(ctx context.Context, run *domain.AgentRun, events []domain.RunEventRecord) domain.RunFinishMetrics {
	m, firstTok := domain.RunFinishMetrics{Model: run.Model, ModelConfigID: run.ModelConfigID, CostCurrency: defaultStr(run.CostCurrency, "CNY")}, time.Time{}
	for _, rec := range events {
		ev, ts := rec.Event, nonZeroTime(rec.CreatedAt, rec.Event.Timestamp)
		if firstTok.IsZero() && (ev.Type == protocol.EventThinking || ev.Type == protocol.EventDelta || ev.Type == protocol.EventToolCall) {
			firstTok = ts
		}
		if ev.Type == protocol.EventToolCall {
			m.ToolCallCount++
		} else if ev.Type == protocol.EventDone && ev.Meta != nil {
			m.Model = defaultStr(strVal(ev.Meta["model"]), m.Model)
			m.InputTokens, m.OutputTokens, m.CacheReadTokens, m.CacheWriteTokens = m.InputTokens+anyInt64(ev.Meta["input_tokens"]), m.OutputTokens+anyInt64(ev.Meta["output_tokens"]), m.CacheReadTokens+anyInt64(ev.Meta["cache_read_tokens"]), m.CacheWriteTokens+anyInt64(ev.Meta["cache_write_tokens"])
		}
	}
	if !firstTok.IsZero() && !run.CreatedAt.IsZero() {
		m.FirstTokenMs = max(int64(0), firstTok.Sub(run.CreatedAt).Milliseconds())
	}
	if s.meta != nil && (m.ModelConfigID != "" || m.Model != "") {
		var mc *domain.ModelConfig
		if m.ModelConfigID != "" {
			mc, _ = s.meta.GetModelConfig(ctx, m.ModelConfigID)
		}
		if mc != nil && !s.canBindTenantResource(run.Atespace, mc.TenantID, mc.IsShared) {
			mc = nil
		}
		if mc == nil && m.Model != "" {
			if list, err := s.meta.ListModelConfigs(ctx); err == nil {
				if i := slices.IndexFunc(list, func(c domain.ModelConfig) bool {
					return s.canBindTenantResource(run.Atespace, c.TenantID, c.IsShared) && (strings.EqualFold(c.ModelID, m.Model) || strings.EqualFold(c.Name, m.Model))
				}); i >= 0 {
					mc = &list[i]
				}
			}
		}
		if mc != nil {
			m.ModelConfigID, m.Model, m.CostCurrency = defaultStr(m.ModelConfigID, mc.ID), defaultStr(m.Model, mc.ModelID), defaultStr(mc.PriceCurrency, m.CostCurrency)
			if (mc.InputPricePer1M > 0 || mc.OutputPricePer1M > 0) && (m.InputTokens > 0 || m.OutputTokens > 0) {
				m.EstimatedCost = roundCost((float64(m.InputTokens)/1e6)*mc.InputPricePer1M + (float64(m.OutputTokens)/1e6)*mc.OutputPricePer1M)
			}
		}
	}
	return m
}
func (s *HubService) enrichTranscriptWithRuns(ctx context.Context, ns, task, sid string, msgs []domain.TranscriptMessage) {
	if s.meta == nil || len(msgs) == 0 {
		return
	}
	res, err := s.meta.ListRuns(ctx, domain.RunFilter{Atespace: ns, TaskName: task, SessionID: sid, Limit: 100})
	if err != nil || len(res.Runs) == 0 {
		return
	}
	byPrompt, used := make(map[string][]int, len(res.Runs)), make([]bool, len(res.Runs))
	for j, r := range res.Runs {
		if r.Prompt != "" {
			byPrompt[r.Prompt] = append(byPrompt[r.Prompt], j)
		}
	}
	refDelta := func(ts time.Time, r domain.AgentRun) time.Duration {
		return ts.Sub(ptrOr(r.FinishedAt, r.CreatedAt)).Abs()
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != "assistant" || msgs[i].RunID != "" {
			continue
		}
		bestIdx := -1
		if i > 0 && msgs[i-1].Role == "user" && msgs[i-1].Content != "" {
			for _, j := range byPrompt[msgs[i-1].Content] {
				if !used[j] && refDelta(msgs[i].Timestamp, res.Runs[j]) < 2*time.Minute {
					bestIdx = j
					break
				}
			}
		}
		if bestIdx < 0 {
			bestDelta := 15 * time.Second
			for j, r := range res.Runs {
				if d := refDelta(msgs[i].Timestamp, r); !used[j] && d < bestDelta {
					bestDelta, bestIdx = d, j
				}
			}
		}
		if bestIdx >= 0 {
			used[bestIdx] = true
			r := res.Runs[bestIdx]
			msgs[i].RunID, msgs[i].TraceID, msgs[i].Source, msgs[i].Model, msgs[i].DurationMs, msgs[i].FirstTokenMs, msgs[i].InputTokens, msgs[i].OutputTokens, msgs[i].EstimatedCost, msgs[i].CostCurrency = r.ID, r.TraceID, r.Source, r.Model, r.DurationMs, r.FirstTokenMs, r.InputTokens, r.OutputTokens, r.EstimatedCost, r.CostCurrency
		}
	}
}
func observationRange(rangeStr string) (string, *time.Time) {
	if key := strings.ToLower(strings.TrimSpace(rangeStr)); key == "all" {
		return "all", nil
	} else {
		days := cmp.Or(map[string]int{"24h": 1, "1d": 1, "30d": 30}[key], 7)
		t := time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour)
		return pick(days == 1, "24h", fmt.Sprintf("%dd", days)), &t
	}
}
