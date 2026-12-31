package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	runDurMsExpr        = `GREATEST(0.0, EXTRACT(EPOCH FROM (finished_at - created_at)) * 1000.0)`
	basicMetricsSQL     = `COUNT(*), COUNT(*) FILTER (WHERE status='completed'), COUNT(*) FILTER (WHERE status='failed'), COALESCE(AVG(` + runDurMsExpr + `) FILTER (WHERE finished_at IS NOT NULL), 0)`
	breakdownMetricsSQL = basicMetricsSQL + `, COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), COALESCE(SUM(estimated_cost),0), COALESCE(MAX(NULLIF(cost_currency,'')),'CNY')`
)

type whereBuilder struct {
	conds []string
	args  []any
}

func (w *whereBuilder) add(tmpl string, val any) int {
	w.args = append(w.args, val)
	w.conds = append(w.conds, strings.ReplaceAll(tmpl, "$?", fmt.Sprintf("$%d", len(w.args))))
	return len(w.args)
}
func (w *whereBuilder) addRaw(cond string) {
	w.conds = append(w.conds, cond)
}
func (w *whereBuilder) addTrim(tmpl, val string) {
	if s := strings.TrimSpace(val); s != "" {
		w.add(tmpl, s)
	}
}
func (w *whereBuilder) sql() string {
	if len(w.conds) == 0 {
		return ""
	}
	return "WHERE " + strings.Join(w.conds, " AND ")
}
func (w *whereBuilder) and(extra string) string {
	if len(w.conds) == 0 {
		return "WHERE " + extra
	}
	return "WHERE " + strings.Join(w.conds, " AND ") + " AND " + extra
}

func (s *Store) ListRuns(ctx context.Context, filter domain.RunFilter) (domain.RunListResult, error) {
	limit, offset := clampLimit(filter.Limit, 30, 200), max(filter.Offset, 0)
	var w whereBuilder
	for _, p := range [][2]string{
		{"atespace = $?", filter.Atespace}, {"task_name = $?", filter.TaskName},
		{"session_id = $?", filter.SessionID}, {"source = $?", filter.Source}, {"status = $?", filter.Status},
		{"end_user_id = $?", filter.EndUserID}, {"(trace_id = $? OR id = $?)", filter.TraceID},
	} {
		w.addTrim(p[0], p[1])
	}
	if filter.RootOnly && filter.Source != domain.RunSourceCollab {
		w.addRaw("parent_run_id = '' AND source <> 'collab'")
	}
	if c := strings.TrimSpace(filter.CallerName); c != "" {
		w.add("caller_name ILIKE $?", "%"+c+"%")
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		w.add("(prompt ILIKE $? OR content ILIKE $? OR task_name ILIKE $? OR caller_name ILIKE $? OR end_user_id ILIKE $? OR id ILIKE $?)", "%"+q+"%")
	}
	if filter.From != nil {
		w.add("created_at >= $?", *filter.From)
	}
	if filter.To != nil {
		w.add("created_at <= $?", *filter.To)
	}
	whereSQL := w.sql()
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_runs "+whereSQL, w.args...).Scan(&total); err != nil {
		return domain.RunListResult{}, err
	}
	runs, err := queryAll(ctx, s.db, fmt.Sprintf("SELECT %s FROM agent_runs %s ORDER BY created_at DESC LIMIT $%d OFFSET $%d", agentRunSelectCols, whereSQL, len(w.args)+1, len(w.args)+2),
		scanAgentRun, append(append([]any{}, w.args...), limit, offset)...)
	if err != nil {
		return domain.RunListResult{}, err
	}
	return domain.RunListResult{Runs: runs, Total: total, Limit: limit, Offset: offset}, nil
}

func (s *Store) ListRunsByTrace(ctx context.Context, traceID string) ([]domain.AgentRun, error) {
	if traceID = strings.TrimSpace(traceID); traceID == "" {
		return nil, nil
	}
	return queryAll(ctx, s.db, `SELECT `+agentRunSelectCols+` FROM agent_runs WHERE trace_id=$1 OR id=$1 ORDER BY created_at ASC`, scanAgentRun, traceID)
}

type breakdownRow struct {
	k1, cur                  string
	total, completed, failed int
	avgMs, inTok, outTok     int64
	cost                     float64
}

func (s *Store) queryBreakdown(ctx context.Context, q string, args ...any) []breakdownRow {
	rows, err := queryAll(ctx, s.db, q, func(sc rowScanner) (breakdownRow, error) {
		var r breakdownRow
		var avg float64
		err := sc.Scan(&r.k1, &r.total, &r.completed, &r.failed, &avg, &r.inTok, &r.outTok, &r.cost, &r.cur)
		r.avgMs = int64(avg)
		return r, err
	}, args...)
	if err != nil {
		return nil
	}
	return rows
}

func (s *Store) GetRunStats(ctx context.Context, atespace, taskName, rangeStr string, from *time.Time) (domain.RunStats, error) {
	endUserID := domain.EndUserIDFrom(ctx)
	out := domain.RunStats{
		Atespace: atespace, TaskName: taskName, EndUserID: endUserID,
		Range: rangeStr, CostCurrency: "CNY", CostByCurrency: map[string]float64{},
		TimeSeries: []domain.RunTimeBucket{}, BySource: []domain.SourceStatsBreakdown{},
		ByAgent: []domain.AgentStatsBreakdown{}, ByEndUser: []domain.EndUserStatsBreakdown{},
	}
	var w whereBuilder
	w.addTrim("atespace = $?", atespace)
	w.addTrim("task_name = $?", taskName)
	w.addTrim("end_user_id = $?", endUserID)
	if from != nil {
		w.add("created_at >= $?", *from)
	}
	whereSQL := w.sql()
	var avgDur, p50Dur, p95Dur, maxDur, avgTTFT sql.NullFloat64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE status='completed'), COUNT(*) FILTER (WHERE status='failed'), COUNT(*) FILTER (WHERE status='canceled'), COUNT(*) FILTER (WHERE status='running'), AVG(`+runDurMsExpr+`) FILTER (WHERE finished_at IS NOT NULL), PERCENTILE_CONT(0.50) WITHIN GROUP (ORDER BY `+runDurMsExpr+`) FILTER (WHERE finished_at IS NOT NULL), PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY `+runDurMsExpr+`) FILTER (WHERE finished_at IS NOT NULL), MAX(`+runDurMsExpr+`) FILTER (WHERE finished_at IS NOT NULL), AVG(first_token_ms) FILTER (WHERE first_token_ms > 0), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), COALESCE(SUM(estimated_cost),0) FROM agent_runs `+whereSQL, w.args...).Scan(
		&out.TotalRuns, &out.CompletedRuns, &out.FailedRuns, &out.CanceledRuns, &out.RunningRuns,
		&avgDur, &p50Dur, &p95Dur, &maxDur, &avgTTFT, &out.InputTokens, &out.OutputTokens, &out.EstimatedCost); err != nil {
		return out, err
	}
	out.TotalTokens = out.InputTokens + out.OutputTokens
	if finished := out.CompletedRuns + out.FailedRuns + out.CanceledRuns; finished > 0 {
		out.SuccessRate = float64(out.CompletedRuns) / float64(finished)
	}
	out.AvgDurationMs, out.P50DurationMs, out.P95DurationMs, out.MaxDurationMs, out.AvgFirstTokenMs = int64(avgDur.Float64), int64(p50Dur.Float64), int64(p95Dur.Float64), int64(maxDur.Float64), int64(avgTTFT.Float64)

	type curCost struct {
		cur  string
		cost float64
	}
	if curs, err := queryAll(ctx, s.db, `SELECT COALESCE(NULLIF(cost_currency,''),'CNY') AS cur, COALESCE(SUM(estimated_cost),0) FROM agent_runs `+whereSQL+` GROUP BY cur`,
		func(sc rowScanner) (curCost, error) { var c curCost; return c, sc.Scan(&c.cur, &c.cost) }, w.args...); err == nil {
		maxCost := -1.0
		for _, c := range curs {
			out.CostByCurrency[c.cur] = c.cost
			if c.cost > maxCost {
				maxCost, out.CostCurrency = c.cost, c.cur
			}
		}
	}
	truncUnit, timeFmt := "day", "YYYY-MM-DD"
	if rangeStr == "24h" {
		truncUnit, timeFmt = "hour", "MM-DD HH24:00"
	}
	if rows, err := queryAll(ctx, s.db, fmt.Sprintf(`SELECT TO_CHAR(DATE_TRUNC('%s', created_at AT TIME ZONE 'UTC'), '%s') AS b, %s, COALESCE(SUM(input_tokens + output_tokens),0), COALESCE(SUM(estimated_cost),0) FROM agent_runs %s GROUP BY DATE_TRUNC('%s', created_at AT TIME ZONE 'UTC'), b ORDER BY DATE_TRUNC('%s', created_at AT TIME ZONE 'UTC') ASC`, truncUnit, timeFmt, basicMetricsSQL, whereSQL, truncUnit, truncUnit),
		func(sc rowScanner) (domain.RunTimeBucket, error) {
			var b domain.RunTimeBucket
			var avg float64
			err := sc.Scan(&b.Bucket, &b.TotalRuns, &b.CompletedRuns, &b.FailedRuns, &avg, &b.TotalTokens, &b.EstimatedCost)
			b.AvgDurationMs = int64(avg)
			return b, err
		}, w.args...); err == nil {
		out.TimeSeries = rows
	}
	if rows, err := queryAll(ctx, s.db, `SELECT COALESCE(NULLIF(source,''),'ui_chat') AS src, `+basicMetricsSQL+`, COALESCE(SUM(estimated_cost),0) FROM agent_runs `+whereSQL+` GROUP BY src ORDER BY COUNT(*) DESC`,
		func(sc rowScanner) (domain.SourceStatsBreakdown, error) {
			var r domain.SourceStatsBreakdown
			var avg float64
			err := sc.Scan(&r.Source, &r.TotalRuns, &r.CompletedRuns, &r.FailedRuns, &avg, &r.EstimatedCost)
			r.AvgDurationMs = int64(avg)
			return r, err
		}, w.args...); err == nil {
		out.BySource = rows
	}
	for _, r := range s.queryBreakdown(ctx, `SELECT task_name, `+breakdownMetricsSQL+` FROM agent_runs `+whereSQL+` GROUP BY task_name ORDER BY COUNT(*) DESC LIMIT 50`, w.args...) {
		out.ByAgent = append(out.ByAgent, domain.AgentStatsBreakdown{TaskName: r.k1, TotalRuns: r.total, CompletedRuns: r.completed, FailedRuns: r.failed, AvgDurationMs: r.avgMs, InputTokens: r.inTok, OutputTokens: r.outTok, EstimatedCost: r.cost, CostCurrency: r.cur})
	}
	for _, r := range s.queryBreakdown(ctx, `SELECT end_user_id, `+breakdownMetricsSQL+` FROM agent_runs `+w.and("end_user_id<>''")+` GROUP BY end_user_id ORDER BY COUNT(*) DESC LIMIT 50`, w.args...) {
		out.ByEndUser = append(out.ByEndUser, domain.EndUserStatsBreakdown{EndUserID: r.k1, TotalRuns: r.total, CompletedRuns: r.completed, FailedRuns: r.failed, AvgDurationMs: r.avgMs, InputTokens: r.inTok, OutputTokens: r.outTok, EstimatedCost: r.cost, CostCurrency: r.cur})
	}
	return out, nil
}

func (s *Store) ListGlobalSessions(ctx context.Context, atespace, taskName, sessionID, query string, limit, offset int) ([]domain.GlobalSessionSummary, error) {
	items, _, err := s.ListGlobalSessionsWithTotal(ctx, atespace, taskName, sessionID, query, limit, offset)
	return items, err
}

func (s *Store) ListGlobalSessionsWithTotal(ctx context.Context, atespace, taskName, sessionID, query string, limit, offset int) ([]domain.GlobalSessionSummary, int, error) {
	limit, offset, atespace = clampLimit(limit, 50, 200), max(offset, 0), defaultStr(atespace, "default")
	var w whereBuilder
	w.add("base.atespace = $?", atespace)
	var taskClause, sessClause, runSessClause, baseSQL, trSemi, runSemi string
	if t := strings.TrimSpace(taskName); t != "" {
		taskClause = fmt.Sprintf(" AND task_name = $%d", w.add("base.task_name = $?", t))
	}
	if sessionID != "" {
		sessClause = fmt.Sprintf(" AND session_id = $%d", w.add("base.session_id = $?", sessionID))
		runSessClause = sessClause
		if sessionID == "default" {
			runSessClause = " AND session_id IN ('', 'default')"
		}
	}
	rootRunCond := ""
	if sessionID == "" {
		rootRunCond = " AND parent_run_id = '' AND source <> 'collab'"
	}
	if eu := domain.EndUserIDFrom(ctx); eu != "" {
		idx := w.add("COALESCE(NULLIF(r.end_user_id,''), COALESCE(ts.end_user_id,'')) = $?", eu)
		baseSQL = fmt.Sprintf(`SELECT atespace, task_name, COALESCE(NULLIF(session_id,''),'default') AS session_id FROM agent_runs WHERE atespace=$1%s%s%s AND end_user_id=$%d UNION SELECT atespace, task_name, session_id FROM task_sessions WHERE atespace=$1%s%s AND end_user_id=$%d`, taskClause, runSessClause, rootRunCond, idx, taskClause, sessClause, idx)
		trSemi = " AND (task_name, session_id) IN (SELECT task_name, session_id FROM base)"
		runSemi = " AND (task_name, COALESCE(NULLIF(session_id,''),'default')) IN (SELECT task_name, session_id FROM base)"
	} else {
		baseSQL = fmt.Sprintf(`SELECT atespace, task_name, session_id FROM task_transcripts WHERE atespace=$1%s%s UNION SELECT atespace, task_name, COALESCE(NULLIF(session_id,''),'default') FROM agent_runs WHERE atespace=$1%s%s%s UNION SELECT atespace, task_name, session_id FROM task_sessions WHERE atespace=$1%s%s`, taskClause, sessClause, taskClause, runSessClause, rootRunCond, taskClause, sessClause)
	}
	if sessionID == "" {
		w.addRaw("(COALESCE(r.run_count,0) > 0 OR (NOT EXISTS (SELECT 1 FROM agent_runs cr WHERE cr.atespace=base.atespace AND cr.task_name=base.task_name AND COALESCE(NULLIF(cr.session_id,''),'default')=base.session_id AND (cr.parent_run_id<>'' OR cr.source='collab')) AND NOT EXISTS (SELECT 1 FROM agent_swarm_members sm WHERE sm.task_name=base.task_name AND sm.session_id=base.session_id)))")
	}
	if q := strings.TrimSpace(query); q != "" {
		w.add("(base.task_name ILIKE $? OR base.session_id ILIKE $? OR COALESCE(ts.title,'') ILIKE $? OR COALESCE(r.end_user_id,'') ILIKE $? OR COALESCE(ts.end_user_id,'') ILIKE $? OR COALESCE(rl.last_prompt,'') ILIKE $? OR COALESCE(tl.last_msg,'') ILIKE $? OR COALESCE(rmod.last_model,'') ILIKE $?)", "%"+q+"%")
	}
	args := append(w.args, limit, offset)
	q := fmt.Sprintf(`WITH base AS (%s),
		t AS (SELECT task_name, session_id, COUNT(*) AS msg_count, MAX(created_at) AS last_ts FROM task_transcripts WHERE atespace=$1%s%s%s GROUP BY task_name, session_id),
		t_last AS (SELECT DISTINCT ON (task_name, session_id) task_name, session_id, content AS last_msg FROM task_transcripts WHERE atespace=$1%s%s%s ORDER BY task_name, session_id, id DESC),
		starts AS (SELECT id, atespace, task_name, session_id, source, started_at, %s FROM lifecycle_events WHERE atespace=$1 AND kind='agent_start'%s),
		latest_start AS (SELECT DISTINCT ON (task_name) * FROM starts ORDER BY task_name, started_at DESC, id DESC),
		latest_wake AS (SELECT DISTINCT ON (task_name, session_id) * FROM starts WHERE source='wake' AND session_id<>''%s ORDER BY task_name, session_id, started_at DESC, id DESC),
		timed_runs AS (SELECT id, task_name, COALESCE(NULLIF(session_id,''),'default') AS session_id, end_user_id, status, model, prompt, source, first_token_ms, input_tokens, output_tokens, estimated_cost, cost_currency, created_at, CASE WHEN finished_at IS NOT NULL THEN FLOOR(%s)::bigint END AS elapsed_ms FROM agent_runs WHERE atespace=$1%s%s%s%s),
		r_last AS (SELECT DISTINCT ON (task_name, session_id) task_name, session_id, prompt AS last_prompt FROM timed_runs ORDER BY task_name, session_id, created_at DESC, id DESC),
		r_last_model AS (SELECT DISTINCT ON (task_name, session_id) task_name, session_id, model AS last_model FROM timed_runs WHERE model<>'' ORDER BY task_name, session_id, created_at DESC, id DESC),
		r_last_ms AS (SELECT DISTINCT ON (task_name, session_id) task_name, session_id, elapsed_ms AS last_ms FROM timed_runs WHERE elapsed_ms IS NOT NULL ORDER BY task_name, session_id, created_at DESC, id DESC),
		r AS (SELECT task_name, session_id, COALESCE(MAX(NULLIF(end_user_id,'')),'') AS end_user_id, SUM(elapsed_ms)::bigint AS total_ms, AVG(elapsed_ms)::bigint AS avg_ms, (AVG(first_token_ms) FILTER (WHERE elapsed_ms IS NOT NULL AND first_token_ms > 0))::bigint AS avg_ttft, BOOL_OR(status='running') AS running, COUNT(*) AS run_count, MAX(created_at) AS last_run_ts, STRING_AGG(DISTINCT COALESCE(NULLIF(source,''),'ui_chat'), ',') AS sources_csv, COALESCE(SUM(input_tokens + output_tokens),0) AS total_tokens, COALESCE(SUM(estimated_cost),0) AS estimated_cost, COALESCE(MAX(NULLIF(cost_currency,'')),'CNY') AS cost_currency FROM timed_runs GROUP BY task_name, session_id)
		SELECT base.atespace, base.task_name, base.session_id, COALESCE(ts.title,''), COALESCE(NULLIF(r.end_user_id,''), COALESCE(ts.end_user_id,'')), COALESCE(ts.workspace_name,''), COALESCE(ts.sandbox_isolation,'shared'), COALESCE(ts.memory_ids_json,'[]'::jsonb), COALESCE(ts.env_profile_ids_json,'[]'::jsonb), COALESCE(ts.extra_env_json,'{}'::jsonb), COALESCE(ts.skill_ids_json,'[]'::jsonb), COALESCE(ts.mcp_bindings_json,'[]'::jsonb), COALESCE(ts.system_prompt,''), COALESCE(ts.system_prompt_mode,''), ts.collab_enabled, COALESCE(ts.collab_allowed_agents_json,'[]'::jsonb), COALESCE(ts.model_config_id,''), COALESCE(rmod.last_model,''), COALESCE(ts.reasoning_effort,''), COALESCE(ts.max_steps,0), COALESCE(t.msg_count,0), COALESCE(r.run_count,0), COALESCE(rm.last_ms,0), COALESCE(r.total_ms,0), COALESCE(r.avg_ms,0), COALESCE(r.avg_ttft,0), COALESCE(r.running,false), row_to_json(ls), row_to_json(lw), COALESCE(r.sources_csv,''), COALESCE(rl.last_prompt,''), COALESCE(tl.last_msg,''), COALESCE(r.total_tokens,0), COALESCE(r.estimated_cost,0), COALESCE(r.cost_currency,'CNY'), GREATEST(t.last_ts, r.last_run_ts, ts.updated_at) AS last_updated, COUNT(*) OVER() AS total_count
		FROM base LEFT JOIN task_sessions ts USING (atespace, task_name, session_id) LEFT JOIN latest_start ls ON ls.task_name=base.task_name LEFT JOIN latest_wake lw ON lw.task_name=base.task_name AND lw.session_id=base.session_id LEFT JOIN t ON t.task_name=base.task_name AND t.session_id=base.session_id LEFT JOIN t_last tl ON tl.task_name=base.task_name AND tl.session_id=base.session_id LEFT JOIN r ON r.task_name=base.task_name AND r.session_id=base.session_id LEFT JOIN r_last rl ON rl.task_name=base.task_name AND rl.session_id=base.session_id LEFT JOIN r_last_model rmod ON rmod.task_name=base.task_name AND rmod.session_id=base.session_id LEFT JOIN r_last_ms rm ON rm.task_name=base.task_name AND rm.session_id=base.session_id
		%s ORDER BY last_updated DESC, base.task_name, base.session_id LIMIT $%d OFFSET $%d`,
		baseSQL, taskClause, sessClause, trSemi, taskClause, sessClause, trSemi, lifecycleTiming, taskClause, sessClause,
		runDurMsExpr, taskClause, runSessClause, rootRunCond, runSemi, w.sql(), len(args)-1, len(args))
	var total int
	items, err := queryAll(ctx, s.db, q, func(sc rowScanner) (domain.GlobalSessionSummary, error) {
		var sRow domain.GlobalSessionSummary
		var start, wake, memRaw, envProfRaw, extraEnvRaw, skillsRaw, mcpsRaw, collabAllowedRaw []byte
		var collabEnabled sql.NullBool
		var sourcesCSV string
		var rowTotal int
		err := sc.Scan(&sRow.Atespace, &sRow.TaskName, &sRow.SessionID, &sRow.Title, &sRow.EndUserID, &sRow.WorkspaceName, &sRow.SandboxIsolation, &memRaw, &envProfRaw, &extraEnvRaw, &skillsRaw, &mcpsRaw, &sRow.SystemPrompt, &sRow.SystemPromptMode, &collabEnabled, &collabAllowedRaw, &sRow.ModelConfigID, &sRow.LastModel, &sRow.ReasoningEffort, &sRow.MaxSteps, &sRow.MessageCount, &sRow.RunCount, &sRow.LastDurationMs, &sRow.TotalDurationMs, &sRow.AvgDurationMs, &sRow.AvgFirstTokenMs, &sRow.Running, &start, &wake, &sourcesCSV, &sRow.LastPrompt, &sRow.LastMessage, &sRow.TotalTokens, &sRow.EstimatedCost, &sRow.CostCurrency, &sRow.LastUpdatedAt, &rowTotal)
		if err != nil {
			return sRow, err
		}
		total = rowTotal
		if collabEnabled.Valid {
			b := collabEnabled.Bool
			sRow.CollabEnabled = &b
		}
		unmarshalSlice(memRaw, &sRow.MemoryIDs)
		unmarshalSlice(envProfRaw, &sRow.EnvProfileIDs)
		unmarshalJSON(extraEnvRaw, &sRow.ExtraEnv)
		unmarshalSlice(skillsRaw, &sRow.SkillIDs)
		unmarshalSlice(mcpsRaw, &sRow.MCPBindings)
		unmarshalSlice(collabAllowedRaw, &sRow.CollabAllowedAgents)
		for _, pair := range []struct {
			raw []byte
			dst **domain.StartTiming
		}{{start, &sRow.LatestStart}, {wake, &sRow.LatestWake}} {
			if len(pair.raw) > 0 {
				if err := json.Unmarshal(pair.raw, pair.dst); err != nil {
					return sRow, err
				}
			}
		}
		for _, part := range strings.Split(sourcesCSV, ",") {
			if p := strings.TrimSpace(part); p != "" {
				sRow.Sources = append(sRow.Sources, p)
			}
		}
		sRow.LastPrompt, sRow.LastMessage = truncRunes(sRow.LastPrompt, 160), truncRunes(sRow.LastMessage, 160)
		return sRow, nil
	}, args...)
	if err != nil {
		return nil, 0, err
	}
	if len(items) == 0 && offset > 0 {
		if _, firstTotal, countErr := s.ListGlobalSessionsWithTotal(ctx, atespace, taskName, sessionID, query, 1, 0); countErr == nil {
			total = firstTotal
		}
	}
	return items, total, nil
}
