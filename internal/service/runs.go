package service

import (
	"context"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/turn"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	StartRunOptions struct {
		RunID, TraceID, ParentRunID, Atespace, TaskName                     string
		TeamID, SessionID, Prompt, Source, CallerType, CallerID, CallerName string
		EndUserID, Model, ModelConfigID, CallbackURL, CallbackSecret        string
		CallbackHeaders                                                     map[string]string
		UserAttachments                                                     []protocol.ArtifactInfo
	}
	batchRunEventStore interface {
		AppendRunEventsBatch(ctx context.Context, runID string, events []protocol.BridgeEvent) ([]int, error)
	}
	ActiveSessionRun struct {
		ID        string                   `json:"id"`
		SessionID string                   `json:"session_id"`
		Prompt    string                   `json:"prompt"`
		CreatedAt time.Time                `json:"created_at"`
		LastSeq   int                      `json:"last_seq"`
		Turn      domain.TranscriptMessage `json:"turn"`
	}
	finishRunSpec struct {
		status, errMsg, fallbackContent string
		syntheticEv                     *protocol.BridgeEvent
		withMetrics, appendTranscript   bool
		onFinished                      func()
	}
	cachedRunTurn struct {
		mu           sync.Mutex
		createdUnix  int64
		lastSeq      int
		lastActivity time.Time
		tb           *TurnBuilder
	}
)

func (s *HubService) StartRunWithOptions(ctx context.Context, opts StartRunOptions) string {
	traceID := defaultStr(opts.TraceID, defaultStr(domain.TraceIDFrom(ctx), opts.RunID))
	if opts.RunID != "" && len(opts.UserAttachments) > 0 && s.runUserArtifacts != nil {
		s.runUserArtifacts.Set(opts.RunID, opts.UserAttachments, 30*time.Minute)
	}
	if s.meta == nil || opts.RunID == "" {
		return traceID
	}
	ns, sid, err := s.normalizeAtespace(opts.Atespace), "", error(nil)
	sid, err = NormalizeSessionID(opts.SessionID)
	sid = pick(err != nil, "default", sid)
	callerType, callerID, callerName := strings.TrimSpace(opts.CallerType), strings.TrimSpace(opts.CallerID), strings.TrimSpace(opts.CallerName)
	if callerType == "" && callerName == "" {
		callerType, callerID, callerName = domain.CallerIdentityFrom(ctx)
	}
	model, modelConfigID := strings.TrimSpace(opts.Model), strings.TrimSpace(opts.ModelConfigID)
	_, runner, _ := s.hub.IsOnline(ns, opts.TaskName)
	if s.harness != nil {
		if ha, err := s.getHarnessAgent(ctx, ns, opts.TaskName); err == nil && ha != nil {
			runner = defaultStr(runner, "builtin-react")
			model, modelConfigID = defaultStr(model, ha.Model), defaultStr(modelConfigID, ha.ModelConfigID)
		}
	}
	if (model == "" || modelConfigID == "") && s.ax != nil {
		m, mcid := s.resolveTaskModelInfo(ctx, ns, opts.TaskName)
		model, modelConfigID = defaultStr(model, m), defaultStr(modelConfigID, mcid)
	}
	s.warnErr("create agent_run record failed", s.meta.CreateRun(ctx, domain.AgentRun{
		ID: opts.RunID, TraceID: traceID, ParentRunID: strings.TrimSpace(opts.ParentRunID), Atespace: ns, TaskName: opts.TaskName,
		TeamID:    strings.TrimSpace(opts.TeamID),
		SessionID: sid, Source: defaultStr(opts.Source, pick(strings.TrimSpace(opts.TeamID) != "", domain.RunSourceTeam, domain.RunSourceUIChat)),
		CallerType: callerType, CallerID: callerID, CallerName: callerName, EndUserID: defaultStr(opts.EndUserID, domain.EndUserIDFrom(ctx)),
		Runner: runner, Model: model, ModelConfigID: modelConfigID, Prompt: opts.Prompt, Status: "running",
		CallbackURL: strings.TrimSpace(opts.CallbackURL), CallbackSecret: strings.TrimSpace(opts.CallbackSecret), CallbackHeaders: opts.CallbackHeaders, CreatedAt: time.Now().UTC(),
	}), "run_id", opts.RunID)
	return traceID
}
func (s *HubService) FailOrphanedRun(ctx context.Context, runID, errMsg string) {
	s.failOrphanedRun(ctx, runID, errMsg)
}
func (s *HubService) failOrphanedRun(ctx context.Context, runID, errMsg string) {
	if s.meta == nil || runID == "" {
		return
	}
	withTimeout(context.WithoutCancel(ctx), 3*time.Second, func(wctx context.Context) {
		_, _ = s.meta.FinishRun(wctx, runID, "failed", "", "", "", []domain.TranscriptStep{}, []protocol.ArtifactInfo{}, errMsg)
	})
	s.hub.MarkRunTerminal(runID, "failed")
}
func taskEnvValue(task map[string]any, key string) string {
	env, _ := mapObj(task, "spec")["env"].([]any)
	for _, item := range env {
		if m := asMap(item); strVal(m["name"]) == key {
			return strings.TrimSpace(strVal(m["value"]))
		}
	}
	return ""
}
func (s *HubService) resolveTaskModelInfo(ctx context.Context, ns, taskName string) (m, mcid string) {
	if s.ax == nil || strings.TrimSpace(taskName) == "" {
		return "", ""
	}
	withTimeout(ctx, 2*time.Second, func(tctx context.Context) {
		if task, err := s.ax.GetTask(tctx, ns, taskName); err == nil {
			m, mcid = taskEnvValue(task, "AI_MODEL"), taskEnvValue(task, "AI_MODEL_CONFIG_ID")
		}
	})
	return m, mcid
}
func isInternalToolExecEvent(ev protocol.BridgeEvent) bool {
	return ev.Type == protocol.EventToolExecDone || (ev.Type == protocol.EventToolOutput && ev.ExecID != "")
}
func (s *HubService) emitRunEvent(ev protocol.BridgeEvent, seq int, ts time.Time) {
	isInternal := isInternalToolExecEvent(ev)
	if !isInternal {
		phase, sum := turn.SummarizeEvent(ev)
		if ev.Phase == "" {
			ev.Phase = phase
		}
		if ev.Summary == "" && ev.Type != protocol.EventDelta && ev.Type != protocol.EventThinking && ev.Type != protocol.EventToolOutput {
			ev.Summary = sum
		}
	}
	s.hub.EmitRunEvent(ev, seq, ts)
	if !isInternal {
		s.syncRunProgress(ev)
	}
}
func attachEventSeq(ev *protocol.BridgeEvent, seq int) {
	meta := maps.Clone(ev.Meta)
	if meta == nil {
		meta = map[string]any{}
	}
	meta["seq"] = seq
	ev.Meta = meta
}
func (s *HubService) RecordBridgeEvent(ctx context.Context, ev protocol.BridgeEvent) {
	now, seq := time.Now().UTC(), 0
	if isInternalToolExecEvent(ev) {
		s.emitRunEvent(ev, 0, now)
		return
	}
	if s.meta != nil && ev.ReqID != "" {
		if gotSeq, err := s.meta.AppendRunEvent(ctx, ev.ReqID, ev); err == nil {
			seq = gotSeq
			attachEventSeq(&ev, seq)
		} else {
			s.log.Warn("append run_event failed", "run_id", ev.ReqID, "type", ev.Type, "error", err)
		}
		if ev.Type == protocol.EventApprovalRequest {
			s.recordApprovalRequest(ctx, ev)
		}
		if ev.Type == protocol.EventDone || ev.Type == protocol.EventError {
			s.finalizePersistedRun(ctx, ev)
		}
	}
	s.emitRunEvent(ev, seq, now)
}
func (s *HubService) RecordBridgeEventsBatch(ctx context.Context, events []protocol.BridgeEvent) {
	bs, hasBatch := s.meta.(batchRunEventStore)
	if len(events) <= 1 || s.meta == nil || !hasBatch {
		for _, ev := range events {
			s.RecordBridgeEvent(ctx, ev)
		}
		return
	}
	now := time.Now().UTC()
	for i := 0; i < len(events); {
		reqID := events[i].ReqID
		if reqID == "" || isInternalToolExecEvent(events[i]) {
			s.RecordBridgeEvent(ctx, events[i])
			i++
			continue
		}
		j := i + 1
		for j < len(events) && events[j].ReqID == reqID && !isInternalToolExecEvent(events[j]) {
			j++
		}
		group := events[i:j]
		if seqs, err := bs.AppendRunEventsBatch(ctx, reqID, group); err != nil {
			for _, ev := range group {
				s.RecordBridgeEvent(ctx, ev)
			}
		} else {
			for k, ev := range group {
				seq := 0
				if k < len(seqs) {
					seq = seqs[k]
				}
				attachEventSeq(&ev, seq)
				if ev.Type == protocol.EventApprovalRequest {
					s.recordApprovalRequest(ctx, ev)
				}
				if ev.Type == protocol.EventDone || ev.Type == protocol.EventError {
					s.finalizePersistedRun(ctx, ev)
				}
				s.emitRunEvent(ev, seq, now)
			}
		}
		i = j
	}
}
func (s *HubService) completeRun(ctx context.Context, run *domain.AgentRun, events []domain.RunEventRecord, sp finishRunSpec) (bool, *domain.AgentRun, error) {
	turn, sid, _ := FoldEventsToTurn(events, defaultStr(run.Runner, "Agent"), run.SessionID)
	now, synthSeq := time.Now().UTC(), 0
	turn.Timestamp = now
	if sp.syntheticEv != nil {
		sp.syntheticEv.SessionID, sp.syntheticEv.Runner, sp.syntheticEv.Timestamp = sid, turn.Runner, now
		synthSeq, _ = s.meta.AppendRunEvent(ctx, run.ID, *sp.syntheticEv)
		if synthSeq > 0 {
			attachEventSeq(sp.syntheticEv, synthSeq)
		}
	}
	steps, arts := nonNil(turn.Steps), nonNil(turn.Artifacts)
	updated, err := wrapUp(s.meta.FinishRun(ctx, run.ID, sp.status, turn.Runner, sid, turn.Content, steps, arts, sp.errMsg))
	if err != nil {
		s.warnErr("finish run failed, retrying degraded finish", err, "run_id", run.ID, "status", sp.status)
		cleanContent := strings.ToValidUTF8(strings.ReplaceAll(turn.Content, "\x00", ""), "\uFFFD")
		cleanErr := strings.ToValidUTF8(strings.ReplaceAll(sp.errMsg, "\x00", ""), "\uFFFD")
		updated, err = wrapUp(s.meta.FinishRun(ctx, run.ID, sp.status, turn.Runner, sid, cleanContent, []domain.TranscriptStep{}, []protocol.ArtifactInfo{}, cleanErr))
		if err == nil && updated {
			turn.Content, steps, arts = cleanContent, []domain.TranscriptStep{}, []protocol.ArtifactInfo{}
		}
	}
	if err != nil || !updated {
		return updated, nil, err
	}
	if sp.onFinished != nil {
		sp.onFinished()
	}
	s.hub.MarkRunTerminal(run.ID, sp.status)
	s.cancelPendingApprovalsForRun(ctx, run.ID, defaultStr(sp.errMsg, "run "+sp.status))
	s.activeTurnCache.Delete(run.ID)
	durationMs, metrics := max(int64(0), now.Sub(run.CreatedAt).Milliseconds()), domain.RunFinishMetrics{}
	if sp.withMetrics {
		metrics = s.computeRunMetrics(ctx, run, events)
		s.warnErr("update run metrics failed", s.meta.UpdateRunMetrics(ctx, run.ID, metrics), "run_id", run.ID)
	}
	if sp.appendTranscript && ((run.Source != domain.RunSourceCollab && run.ParentRunID == "") || run.CallerType == "swarm") {
		traceID := defaultStr(run.TraceID, run.ID)
		if strings.TrimSpace(turn.Content) == "" {
			turn.Content = sp.fallbackContent
		}
		var userArts []protocol.ArtifactInfo
		if s.runUserArtifacts != nil {
			userArts, _ = s.runUserArtifacts.Get(run.ID)
			s.runUserArtifacts.Delete(run.ID)
		}
		uMsg := domain.TranscriptMessage{Role: "user", Content: run.Prompt, Artifacts: userArts, Timestamp: run.CreatedAt}
		if sp.withMetrics {
			uMsg.RunID, uMsg.TraceID, uMsg.Source = run.ID, traceID, run.Source
			turn.RunID, turn.TraceID, turn.Source, turn.Model, turn.DurationMs, turn.FirstTokenMs, turn.InputTokens, turn.OutputTokens, turn.EstimatedCost, turn.CostCurrency = run.ID, traceID, run.Source, metrics.Model, durationMs, metrics.FirstTokenMs, metrics.InputTokens, metrics.OutputTokens, metrics.EstimatedCost, metrics.CostCurrency
		}
		s.warnErr("append transcript on run finish failed", s.meta.AppendTranscriptTurn(ctx, run.Atespace, run.TaskName, sid, uMsg, turn), "run_id", run.ID)
	}
	if sp.syntheticEv != nil {
		s.emitRunEvent(*sp.syntheticEv, synthSeq, now)
	}
	finalRun := *run
	finalRun.Status, finalRun.Runner, finalRun.SessionID, finalRun.Content, finalRun.ErrorMessage, finalRun.Steps, finalRun.Artifacts, finalRun.FinishedAt, finalRun.DurationMs = sp.status, turn.Runner, sid, turn.Content, sp.errMsg, steps, arts, &now, durationMs
	if sp.withMetrics {
		finalRun.Model, finalRun.ModelConfigID, finalRun.FirstTokenMs, finalRun.InputTokens, finalRun.OutputTokens, finalRun.CacheReadTokens, finalRun.CacheWriteTokens, finalRun.EstimatedCost, finalRun.CostCurrency, finalRun.ToolCallCount = metrics.Model, metrics.ModelConfigID, metrics.FirstTokenMs, metrics.InputTokens, metrics.OutputTokens, metrics.CacheReadTokens, metrics.CacheWriteTokens, metrics.EstimatedCost, metrics.CostCurrency, metrics.ToolCallCount
	}
	s.metrics.ObserveRun(&finalRun)
	s.ExportRunOTLPAsync(&finalRun, events)
	s.DispatchRunCallbacks(&finalRun)
	if !s.onSwarmRunCompleted(ctx, &finalRun, sp.status, turn.Content, arts, sp.errMsg) {
		s.postTeamBoardForTerminalRun(ctx, &finalRun, sp.status, turn.Content, arts, sp.errMsg)
	}
	return true, &finalRun, nil
}
func (s *HubService) finalizePersistedRun(ctx context.Context, terminal protocol.BridgeEvent) {
	if run, err := s.meta.GetRun(ctx, terminal.ReqID); err == nil && run != nil {
		if events, err := s.meta.ListRunEvents(ctx, terminal.ReqID, 0); err == nil {
			status, errMsg := "completed", ""
			if terminal.Type == protocol.EventError {
				canceled, _ := terminal.Meta["canceled"].(bool)
				status, errMsg = pick(canceled, "canceled", "failed"), pick(canceled, defaultStr(terminal.Error, "canceled"), terminal.Error)
			}
			_, _, _ = s.completeRun(ctx, run, events, finishRunSpec{status: status, errMsg: errMsg, withMetrics: true, appendTranscript: true})
		}
	}
}
func (s *HubService) postTeamBoardForTerminalRun(ctx context.Context, run *domain.AgentRun, status, content string, arts []protocol.ArtifactInfo, errMsg string) {
	if run == nil || run.TeamID == "" {
		return
	}
	team := s.findTeam(ctx, run.TeamID)
	if team == nil {
		return
	}
	isLeader := run.Source != domain.RunSourceCollab && team.LeaderTask == run.TaskName
	to := "user"
	if !isLeader {
		to = defaultStr(run.CallerName, team.LeaderTask)
	}
	boardSID := strings.TrimSpace(run.SessionID)
	if !isLeader {
		boardSID = s.resolveBoardSessionID(ctx, run.ParentRunID, boardSID)
	}
	msg := domain.TeamBoardMessage{SessionID: boardSID, Kind: pick(isLeader, "summary", "result"), From: run.TaskName, To: to, Template: pick(isLeader, "", run.Runner), Content: defaultStr(content, "(无文本输出)"), Artifacts: arts, DurationMs: pick(run.DurationMs > 0, run.DurationMs, max(int64(0), time.Since(run.CreatedAt).Milliseconds()))}
	if status != "completed" {
		msg.Kind, msg.Content, msg.Artifacts = "error", pick(isLeader, "协作执行失败: ", "子 Agent 执行失败: ")+errMsg, nil
	}
	_, _ = s.PostTeamBoard(ctx, run.TeamID, msg)
}
func (s *HubService) GetRun(ctx context.Context, runID string) (*domain.AgentRun, error) {
	if err := s.requireMeta("PostgreSQL run store not enabled"); err != nil {
		return nil, err
	}
	run, err := mustGet(ctx, runID, s.meta.GetRun, "run not found")
	if err != nil {
		return nil, err
	}
	eu := domain.EndUserIDFrom(ctx)
	activeNS := domain.ActiveTenantFrom(ctx)
	if err := firstErr(forbidIf(activeNS != "" && !strings.EqualFold(run.Atespace, activeNS), "无权在当前租户空间访问执行记录 %q", runID), s.requireTaskAccess(ctx, run.Atespace, run.TaskName), forbidIf(eu != "" && run.EndUserID != eu, "run %q does not belong to end user %q", runID, eu)); err != nil {
		return nil, err
	}
	run.SessionID = stripEndUserPrefix(eu, run.SessionID)
	s.enrichRunStepSummary(ctx, run)
	return run, nil
}
func (s *HubService) staleRunReason(run *domain.AgentRun, lastActivity time.Time) string {
	if run == nil || run.Status != "running" {
		return ""
	} else if time.Since(run.CreatedAt) > 20*time.Minute {
		return "任务执行超过 20 分钟上限，已自动中止"
	} else if time.Since(lastActivity) > 5*time.Minute {
		return "超过 5 分钟无输出响应，已自动结束同步"
	} else if !s.isHarnessRunActive(run.ID) && !s.isHarnessAgent(context.Background(), run.Atespace, run.TaskName) {
		if online, _, _ := s.hub.IsOnline(run.Atespace, run.TaskName); !online && time.Since(lastActivity) > 45*time.Second {
			return "沙箱连接已离线，执行流中断"
		}
	}
	return ""
}
func (s *HubService) isRunStale(run *domain.AgentRun, lastActivity time.Time) bool {
	return s.staleRunReason(run, lastActivity) != ""
}
func (s *HubService) finalizeIfStaleRun(ctx context.Context, run *domain.AgentRun, events []domain.RunEventRecord) bool {
	if s.meta == nil || run == nil || run.Status != "running" {
		return false
	}
	lastAct := run.CreatedAt
	if len(events) > 0 {
		lastAct = nonZeroTime(events[len(events)-1].CreatedAt, lastAct)
	}
	reason := s.staleRunReason(run, lastAct)
	if reason == "" {
		return false
	}
	// Best-effort cancel into the sandbox so hung ACP/OMP turns release their session lock.
	if s.hub != nil {
		_ = s.hub.DispatchAsync(run.Atespace, run.TaskName, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: run.ID})
	}
	ev := protocol.BridgeEvent{Task: run.TaskName, Atespace: run.Atespace, ReqID: run.ID, Type: protocol.EventError, Error: reason}
	_, _, _ = s.completeRun(ctx, run, events, finishRunSpec{status: "failed", errMsg: reason, fallbackContent: "**执行中断**：" + reason, syntheticEv: &ev, appendTranscript: true})
	return true
}
func (s *HubService) CheckStaleRun(ctx context.Context, runID string) bool {
	id := strings.TrimSpace(runID)
	if s.meta == nil {
		return false
	}
	if prog, ok := s.hub.GetRunProgress(id); ok && prog.Status == "running" && !prog.FirstActivity.IsZero() && time.Since(prog.FirstActivity) < 19*time.Minute && time.Since(prog.LastActivity) < 40*time.Second {
		return false
	}
	if run, err := s.meta.GetRun(ctx, id); err == nil && run != nil && run.Status == "running" {
		events, err := s.meta.ListRunEvents(ctx, run.ID, 0)
		return err == nil && s.finalizeIfStaleRun(ctx, run, events)
	}
	return false
}
func (s *HubService) AbortRunningRunsForTask(ctx context.Context, atespace, taskName, _ string) {
	if s.meta == nil {
		return
	}
	ns, canceled := s.normalizeAtespace(atespace), map[string]bool{}
	cancelOne := func(r *domain.AgentRun) {
		if r != nil && r.Status == "running" && !canceled[r.ID] {
			canceled[r.ID] = true
			_, _ = s.CancelRun(ctx, ns, taskName, r.ID)
		}
	}
	// INV-14: Query active runs directly so brand-new A2A/EndUser/Collab sessions are never missed.
	if res, err := s.meta.ListRuns(ctx, domain.RunFilter{Atespace: ns, TaskName: taskName, Status: "running", Limit: 100}); err == nil {
		for i := range res.Runs {
			cancelOne(&res.Runs[i])
		}
	}
	sids := []string{"default"}
	if sessions, err := s.meta.ListTaskSessions(ctx, ns, taskName); err == nil {
		for _, item := range sessions {
			appendIf(&sids, item.SessionID != "" && item.SessionID != "default", item.SessionID)
		}
	}
	for _, sid := range sids {
		if run, err := s.meta.GetLatestRunningRun(ctx, ns, taskName, sid); err == nil {
			cancelOne(run)
		}
	}
}
func (s *HubService) GetActiveSessionRun(ctx context.Context, atespace, taskName, sessionID string) *ActiveSessionRun {
	if s.meta == nil {
		return nil
	}
	ns := s.normalizeAtespace(atespace)
	_, sid, err := MapEndUserSessionID(ctx, sessionID)
	sid = pick(err != nil, "default", sid)
	run, err := s.meta.GetLatestRunningRun(ctx, ns, taskName, sid)
	if err != nil || run == nil {
		return nil
	}
	entry, ok := s.activeTurnCache.Get(run.ID)
	if !ok || entry.createdUnix != run.CreatedAt.UnixNano() {
		entry = &cachedRunTurn{createdUnix: run.CreatedAt.UnixNano(), lastActivity: run.CreatedAt, tb: NewTurnBuilder(defaultStr(run.Runner, "Agent"))}
		s.activeTurnCache.Set(run.ID, entry, 20*time.Minute)
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	delta, err := s.meta.ListRunEvents(ctx, run.ID, entry.lastSeq)
	if err != nil {
		return nil
	}
	for i := range delta {
		rec := &delta[i]
		entry.tb.Apply(rec.Event)
		entry.lastSeq, entry.lastActivity = max(entry.lastSeq, rec.Seq), nonZeroTime(rec.CreatedAt, entry.lastActivity)
	}
	if s.isRunStale(run, entry.lastActivity) {
		allEvents, canFinalize := delta, true
		if entry.lastSeq > len(delta) {
			if full, ferr := s.meta.ListRunEvents(ctx, run.ID, 0); ferr == nil {
				allEvents = full
			} else {
				canFinalize = false
			}
		}
		if canFinalize && s.finalizeIfStaleRun(ctx, run, allEvents) {
			return nil
		}
	}
	return &ActiveSessionRun{ID: run.ID, SessionID: sid, Prompt: run.Prompt, CreatedAt: run.CreatedAt, LastSeq: entry.lastSeq, Turn: entry.tb.Snapshot(run.CreatedAt)}
}
func (s *HubService) ListRunEvents(ctx context.Context, runID string, afterSeq int) ([]domain.RunEventRecord, error) {
	run, err := s.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(runID)
	events, err := wrapUp(s.meta.ListRunEvents(ctx, id, afterSeq))
	if err != nil {
		return nil, err
	}
	if run.Status == "running" && afterSeq == 0 {
		if extra := s.liveCatchupEvents(ctx, id); len(extra) > 0 {
			events = append(events, extra...)
		}
	}
	return events, nil
}
func (s *HubService) CancelRun(ctx context.Context, atespace, taskName, runID string) (*domain.AgentRun, error) {
	id := strings.TrimSpace(runID)
	if err := firstErr(s.requireMeta("PostgreSQL run store not enabled"), invalidIf(id == "", "run id is required")); err != nil {
		return nil, err
	}
	run, err := s.GetRun(ctx, id)
	if err != nil {
		return nil, err
	} else if err := firstErr(rejectf((atespace != "" && !strings.EqualFold(run.Atespace, s.normalizeAtespace(atespace))) || (taskName != "" && run.TaskName != taskName), errNF, "run %q not found", id), rejectf(run.Status != "running", domain.ErrConflict, "run %q is already in terminal state %q", id, run.Status)); err != nil {
		return nil, err
	}
	s.cancelHarnessRun(ctx, run.ID)
	_ = s.hub.DispatchAsync(run.Atespace, run.TaskName, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: run.ID, SessionID: run.SessionID})
	events, _ := s.meta.ListRunEvents(ctx, run.ID, 0)
	cancelEv := protocol.BridgeEvent{Task: run.TaskName, Atespace: run.Atespace, ReqID: run.ID, Type: protocol.EventError, Error: "canceled by client", Meta: map[string]any{"canceled": true}}
	updated, finalRun, err := s.completeRun(ctx, run, events, finishRunSpec{status: "canceled", errMsg: "canceled by client", syntheticEv: &cancelEv, withMetrics: true})
	if err != nil {
		return nil, err
	}
	cur, gerr := s.meta.GetRun(ctx, run.ID)
	if !updated {
		if gerr != nil || cur == nil {
			return nil, errNotFound("run %q not found", id)
		} else if cur.Status != "canceled" {
			return nil, errWrap(domain.ErrConflict, "run %q already finished with state %q", id, cur.Status)
		}
		return cur, nil
	}
	return pick(gerr == nil && cur != nil, cur, finalRun), nil
}
