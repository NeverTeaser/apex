package service

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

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
func allowRunVisible(allowed map[string]bool, taskName, smartAgentID string) bool {
	return allowed[strings.ToLower(taskName)] || (smartAgentID != "" && allowed[strings.ToLower(smartAgentID)])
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
func (s *HubService) authorizeObsScope(ctx context.Context, atespace, taskName, smartAgentID string) (string, bool, error) {
	ns := s.normalizeAtespace(atespace)
	if err := firstErr(s.requireMeta("PostgreSQL run store not enabled"), s.requireTaskAccess(ctx, ns, taskName)); err != nil {
		return "", false, err
	}
	if smartAgentID != "" {
		_, err := s.GetSmartAgent(ctx, smartAgentID)
		return ns, err == nil, err
	}
	return ns, false, nil
}
func (s *HubService) ListRuns(ctx context.Context, filter domain.RunFilter) (domain.RunListResult, error) {
	filter.TaskName, filter.SmartAgentID = strings.TrimSpace(filter.TaskName), strings.TrimSpace(filter.SmartAgentID)
	ns, saAuth, err := s.authorizeObsScope(ctx, filter.Atespace, filter.TaskName, filter.SmartAgentID)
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
	}
	if allowed, allowAll := s.allowedTaskSetForCaller(ctx, ns); !allowAll && !saAuth {
		res.Runs = slices.DeleteFunc(res.Runs, func(r domain.AgentRun) bool { return !allowRunVisible(allowed, r.TaskName, r.SmartAgentID) })
		res.Total = len(res.Runs)
	}
	return res, nil
}
func (s *HubService) GetRunStats(ctx context.Context, atespace, taskName, smartAgentID, rangeStr string) (domain.RunStats, error) {
	taskName, smartAgentID = strings.TrimSpace(taskName), strings.TrimSpace(smartAgentID)
	ns, saAuth, err := s.authorizeObsScope(ctx, atespace, taskName, smartAgentID)
	if err != nil {
		return domain.RunStats{}, err
	}
	r, from := observationRange(rangeStr)
	stats, err := wrapUp(s.meta.GetRunStats(ctx, ns, taskName, smartAgentID, r, from))
	if err != nil {
		return domain.RunStats{}, err
	}
	if allowed, allowAll := s.allowedTaskSetForCaller(ctx, ns); !allowAll && !saAuth && taskName == "" {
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
		var saTot, saOk, saFail int
		var saIn, saOut int64
		var saCost float64
		stats.BySmartAgent = slices.DeleteFunc(stats.BySmartAgent, func(a domain.SmartAgentStatsBreakdown) bool {
			if !allowed[strings.ToLower(a.SmartAgentID)] {
				return true
			}
			saTot, saOk, saFail, saIn, saOut, saCost = saTot+a.TotalRuns, saOk+a.CompletedRuns, saFail+a.FailedRuns, saIn+a.InputTokens, saOut+a.OutputTokens, saCost+a.EstimatedCost
			return false
		})
		if len(stats.ByAgent) == 0 && len(stats.BySmartAgent) > 0 {
			totRuns, okRuns, failRuns, inTok, outTok, estCost = saTot, saOk, saFail, saIn, saOut, saCost
		}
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
func (s *HubService) ListGlobalSessions(ctx context.Context, atespace, taskName, smartAgentID, sessionID, query string, limit, offset int) ([]domain.GlobalSessionSummary, error) {
	taskName, smartAgentID = strings.TrimSpace(taskName), strings.TrimSpace(smartAgentID)
	ns, saAuth, err := s.authorizeObsScope(ctx, atespace, taskName, smartAgentID)
	if err != nil {
		return nil, err
	}
	eu := domain.EndUserIDFrom(ctx)
	items, err := wrapUp(s.meta.ListGlobalSessions(ctx, ns, taskName, smartAgentID, mapEUSession(ctx, eu, sessionID), query, limit, offset))
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].ExtraEnv = maskSessionExtraEnv(items[i].ExtraEnv)
		items[i].SessionID = stripEndUserPrefix(eu, items[i].SessionID)
		if items[i].SmartAgentID != "" {
			if sid, ok := strings.CutPrefix(items[i].SessionID, callerSessionPrefix(ctx, items[i].SmartAgentID)); ok {
				items[i].AgentSessionID = sid
			}
		}
	}
	if allowed, allowAll := s.allowedTaskSetForCaller(ctx, ns); !allowAll && !saAuth {
		items = slices.DeleteFunc(items, func(it domain.GlobalSessionSummary) bool {
			return !allowRunVisible(allowed, it.TaskName, it.SmartAgentID)
		})
	}
	return items, nil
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
		if strings.EqualFold(r.Atespace, focus.Atespace) && (eu == "" || r.EndUserID == eu) && (allowAll || allowRunVisible(allowed, r.TaskName, r.SmartAgentID)) {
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
		deliveries, _ := s.meta.ListWebhookDeliveries(ctx, r.Atespace, r.ID, 20)
		nodes[r.ID], order = &domain.TraceRunNode{Run: r, Spans: buildTraceSpans(r, events, deliveries), Deliveries: deliveries}, append(order, r.ID)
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
func truncateRunes(s string, maxRunes int) (string, int) {
	count := utf8.RuneCountInString(s)
	if count > maxRunes {
		for i, n := 0, 0; i < len(s); n++ {
			if n == maxRunes {
				return s[:i] + "…", count
			}
			_, w := utf8.DecodeRuneInString(s[i:])
			i += w
		}
	}
	return s, count
}
func buildTraceSpans(run domain.AgentRun, events []domain.RunEventRecord, deliveries []domain.WebhookDelivery) []domain.TraceSpan {
	type burst struct {
		buf        strings.Builder
		start, end time.Time
	}
	type openTool struct {
		idx     int
		name    string
		startAt time.Time
	}
	spans, base, spanIdx := make([]domain.TraceSpan, 0, 8), run.CreatedAt, 0
	addSpan := func(id, kind, name, status string, start, end time.Time, dur int64, in, out string, meta map[string]any) {
		if !strings.HasPrefix(id, "wh-") {
			spanIdx++
			id = fmt.Sprintf("%s-%s-%d", run.ID, id, spanIdx)
		}
		spans = append(spans, domain.TraceSpan{ID: id, Kind: kind, Name: name, Status: status, StartAt: start, EndAt: end, OffsetMs: max(int64(0), start.Sub(base).Milliseconds()), DurationMs: dur, Input: in, Output: out, Meta: meta})
	}
	if len(events) > 0 {
		if waitMs := events[0].CreatedAt.Sub(base).Milliseconds(); waitMs >= 50 {
			addSpan("queue", "queue", "调度与首响等待", "ok", base, events[0].CreatedAt, waitMs, "", "", nil)
		}
	}
	var think, delta burst
	addBurst := func(b *burst, ts time.Time, text string) {
		b.start, b.end = nonZeroTime(b.start, ts), ts
		b.buf.WriteString(text)
	}
	flushBurst := func(b *burst, prefix, kind string, isResp bool) {
		if b.start.IsZero() {
			return
		}
		raw := b.buf.String()
		if !isResp {
			raw = strings.TrimSpace(raw)
		}
		preview, charLen := truncateRunes(raw, 2000)
		addSpan(prefix, kind, pick(isResp, fmt.Sprintf("生成回复（%d 字）", charLen), "模型思考"), "ok", b.start, b.end, max(int64(1), b.end.Sub(b.start).Milliseconds()), "", preview, nil)
		b.buf.Reset()
		b.start, b.end = time.Time{}, time.Time{}
	}
	flushAll := func() { flushBurst(&think, "think", "thinking", false); flushBurst(&delta, "resp", "response", true) }
	var openTools []openTool
	for _, rec := range events {
		ev, ts := rec.Event, nonZeroTime(rec.CreatedAt, nonZeroTime(rec.Event.Timestamp, base))
		switch ev.Type {
		case protocol.EventThinking:
			flushBurst(&delta, "resp", "response", true)
			addBurst(&think, ts, ev.Content)
		case protocol.EventDelta:
			flushBurst(&think, "think", "thinking", false)
			addBurst(&delta, ts, ev.Content)
		case protocol.EventToolCall:
			flushAll()
			tName := defaultStr(ev.Tool, "tool")
			openTools = append(openTools, openTool{len(spans), tName, ts})
			addSpan("tool", "tool_call", tName, "running", ts, ts, 0, ev.ToolInput, "", nil)
		case protocol.EventToolResult:
			flushAll()
			// INV-34b: Match FIFO so parallel same-name tool calls pair with their true outputs.
			if m := slices.IndexFunc(openTools, func(ot openTool) bool { return ot.name == ev.Tool || ev.Tool == "" }); m >= 0 || len(openTools) > 0 {
				m = max(0, m)
				ot := openTools[m]
				openTools = slices.Delete(openTools, m, m+1)
				sp := &spans[ot.idx]
				sp.EndAt, sp.DurationMs, sp.ExitCode, sp.Status = ts, max(int64(1), ts.Sub(ot.startAt).Milliseconds()), ev.ExitCode, pick(ev.ExitCode != nil && *ev.ExitCode != 0, "error", "ok")
				sp.Output, _ = truncateRunes(ev.Content, 4000)
			}
		case protocol.EventArtifact:
			flushAll()
			if ev.Artifact != nil {
				addSpan("art", "artifact", "产出文件: "+ev.Artifact.Filename, "ok", ts, ts, 1, "", ev.Artifact.Key, map[string]any{"size": ev.Artifact.Size, "download_path": ev.Artifact.DownloadPath})
			}
		case protocol.EventError:
			flushAll()
			addSpan("err", "error", "执行异常", "error", ts, ts, 1, "", ev.Error, nil)
		case protocol.EventDone:
			flushAll()
		}
	}
	flushAll()
	endTs := ptrOr(run.FinishedAt, time.Now().UTC())
	for _, ot := range openTools {
		sp := &spans[ot.idx]
		sp.EndAt, sp.DurationMs = endTs, max(sp.DurationMs, endTs.Sub(ot.startAt).Milliseconds())
		sp.Status = pick(run.Status == "failed" || run.Status == "canceled", "error", pick(run.Status == "completed", "ok", sp.Status))
	}
	for _, d := range deliveries {
		start := pick(d.DurationMs > 0, d.CreatedAt.Add(-time.Duration(d.DurationMs)*time.Millisecond), d.CreatedAt)
		addSpan("wh-"+d.ID, "webhook", fmt.Sprintf("回调通知 (%s)", d.Event), pick(d.Status == "succeeded", "ok", "error"), start, d.CreatedAt, d.DurationMs, d.URL, firstNonEmpty(d.ErrorMessage, d.ResponseBody, fmt.Sprintf("HTTP %d", d.HTTPStatus)), map[string]any{"http_status": d.HTTPStatus, "attempts": d.Attempts, "webhook_id": d.WebhookID})
	}
	return spans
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
		if mc == nil && m.Model != "" {
			if list, err := s.meta.ListModelConfigs(ctx); err == nil {
				if i := slices.IndexFunc(list, func(c domain.ModelConfig) bool {
					return strings.EqualFold(c.ModelID, m.Model) || strings.EqualFold(c.Name, m.Model)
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
