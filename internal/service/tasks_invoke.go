package service

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/turn"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type invokeOpts struct {
	atespace, taskName, teamID, source, parentRunID, traceID, callerType, callerName string
	callDepth                                                                        int
	req                                                                              domain.InvokeRequest
}

func isResourceExhaustedError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "resourceexhausted") || strings.Contains(msg, "no worker has room")
}

func (s *HubService) EnsureBridgeOnline(ctx context.Context, atespace, taskName, sessionID string, autoResume bool, onWaking func()) error {
	ns, err := s.taskScope(ctx, atespace, taskName, false)
	if err != nil {
		return err
	}
	if s.isHarnessAgent(ctx, ns, taskName) {
		return nil
	}
	if err := s.EnsureTaskExists(ctx, ns, taskName); err != nil {
		return err
	}
	if online, _, _ := s.hub.IsOnline(ns, taskName); online {
		return nil
	}
	if autoResume {
		_, hasLifecycle := s.meta.(lifecycleStore)
		id := s.beginStart(ctx, ns, taskName, "wake", sessionID)
		if onWaking != nil {
			onWaking()
		}
		// INV-13b: Coalesce concurrent ax.ResumeTask calls when lifecycleStore deduplicated the wake.
		if !hasLifecycle || id != 0 {
			if _, err := s.ax.ResumeTask(ctx, ns, taskName); err != nil {
				if isNotFoundError(err) {
					s.finishStart(ctx, ns, taskName, id, "", "not_found")
					s.hub.DisconnectBridge(ns, taskName)
					return errNotFound("Agent %s/%s 不存在或已删除", ns, taskName)
				}
				if isResourceExhaustedError(err) {
					s.finishStart(ctx, ns, taskName, id, "", "resource_exhausted")
					s.log.Warn("resume task rejected: worker pool capacity exhausted", "atespace", ns, "task", taskName, "error", err)
					return errUnavail("云端沙箱算力池已满（%s），请休眠或清理部分闲置 Agent 实例后重试", err.Error())
				}
				s.log.Debug("resume task note during wake", "atespace", ns, "task", taskName, "error", err)
			}
		}
	}
	waitCtx, cancel := ctx, func() {}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		waitCtx, cancel = context.WithTimeout(ctx, 90*time.Second)
	}
	defer cancel()
	err = s.hub.WaitForBridge(waitCtx, ns, taskName)
	return rejectf(err != nil, domain.ErrTimeout, "云端沙箱启动超时: %v", err)
}

func (s *HubService) InvokeTask(ctx context.Context, atespace, taskName string, req domain.InvokeRequest) (domain.InvokeResult, error) {
	return s.InvokeTaskWithSource(ctx, atespace, taskName, domain.RunSourceAPIInvoke, req)
}

func (s *HubService) InvokeTaskWithSource(ctx context.Context, atespace, taskName, source string, req domain.InvokeRequest) (domain.InvokeResult, error) {
	return s.invokeTask(ctx, invokeOpts{atespace: atespace, taskName: taskName, source: defaultStr(strings.TrimSpace(source), domain.RunSourceAPIInvoke), req: req})
}

func (s *HubService) invokeTaskWithTeam(ctx context.Context, atespace, taskName, teamID string, req domain.InvokeRequest) (domain.InvokeResult, error) {
	return s.invokeTask(ctx, invokeOpts{atespace: atespace, taskName: taskName, teamID: teamID, source: pick(strings.TrimSpace(teamID) != "", domain.RunSourceTeam, domain.RunSourceAPIInvoke), req: req})
}

func (s *HubService) invokeTask(ctx context.Context, o invokeOpts) (domain.InvokeResult, error) {
	cbURL, cbErr := ValidateCallbackURL(o.req.CallbackURL)
	effort, effErr := normalizeReasoningEffort(o.req.ReasoningEffort)
	rfErr := ValidateResponseFormat(o.req.ResponseFormat)
	cleanSID, sid, sidErr := MapEndUserSessionID(ctx, o.req.SessionID)
	if err := firstErr(invalidIf(strings.TrimSpace(o.req.Message) == "" && len(o.req.Attachments) == 0, "message or attachments is required"), cbErr, effErr, rfErr, sidErr); err != nil {
		return domain.InvokeResult{}, err
	}
	endUserID, ns := domain.EndUserIDFrom(ctx), s.activeTenantOf(ctx, o.atespace)
	if err := s.requireTaskAccess(ctx, ns, o.taskName); err != nil {
		return domain.InvokeResult{}, err
	}
	if err := s.CheckRunQuota(ctx, ns); err != nil {
		return domain.InvokeResult{}, err
	}
	if err := s.ApplyInvokeSessionBindings(ctx, ns, o.taskName, sid, o.req.WorkspaceName, o.req.EnvProfileIDs); err != nil {
		return domain.InvokeResult{}, err
	}
	normAtts, userArts, attKeys, attErr := s.PrepareTurnAttachments(ctx, ns, o.taskName, o.req.Attachments)
	if attErr != nil {
		return domain.InvokeResult{}, attErr
	}
	mergedInputs := dedupeTrimStrings(append(append([]string{}, o.req.InputArtifacts...), attKeys...))
	promptText := defaultStr(o.req.Message, FormatAttachmentSummary(userArts, normAtts))
	idleTimeout := time.Duration(pick(o.req.TimeoutSeconds > 0 && o.req.TimeoutSeconds <= 900, o.req.TimeoutSeconds, 180)) * pick(s.idleTimeoutUnit > 0, s.idleTimeoutUnit, time.Second)
	hardCap := max(30*time.Minute, idleTimeout)
	wakeCtx, cancelWake := context.WithTimeout(ctx, 90*time.Second)
	defer cancelWake()
	if err := s.EnsureBridgeOnline(wakeCtx, ns, o.taskName, sid, ptrOr(o.req.AutoResume, true), nil); err != nil {
		return domain.InvokeResult{}, err
	}
	started, reqID := time.Now(), NewReqID()
	traceID := s.StartRunWithOptions(ctx, StartRunOptions{RunID: reqID, TraceID: o.traceID, ParentRunID: o.parentRunID, Atespace: ns, TaskName: o.taskName, TeamID: o.teamID, SessionID: sid, Prompt: promptText, Source: o.source, CallerType: o.callerType, CallerName: o.callerName, Model: o.req.Model, CallbackURL: cbURL, CallbackSecret: o.req.CallbackSecret, CallbackHeaders: o.req.CallbackHeaders, UserAttachments: userArts})
	if o.parentRunID != "" && o.source == domain.RunSourceCollab {
		s.notifyParentSubAgentStarted(ns, o.parentRunID, reqID, o.taskName, "", "", "")
	}
	downlink := protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: reqID, TraceID: traceID, TeamID: o.teamID, CallDepth: o.callDepth, SessionID: sid, Content: o.req.Message, Model: o.req.Model, ReasoningEffort: effort, Attachments: normAtts, ResponseFormat: o.req.ResponseFormat, InputArtifacts: mergedInputs}
	s.EnrichDownlinkForSession(ctx, ns, o.taskName, sid, &downlink)
	if o.req.Async {
		if err := s.DispatchAsyncRun(ctx, ns, o.taskName, downlink); err != nil {
			s.failOrphanedRun(ctx, reqID, err.Error())
			return domain.InvokeResult{}, errUp(err)
		}
		_, runner, _ := s.hub.IsOnline(ns, o.taskName)
		if runner == "" && s.isHarnessAgent(ctx, ns, o.taskName) {
			runner = "builtin-react"
		}
		return domain.InvokeResult{Task: o.taskName, Atespace: ns, ReqID: reqID, RunID: reqID, TraceID: traceID, Status: "running", Runner: runner, SessionID: cleanSID, EndUserID: endUserID, CurrentPhase: "running", CurrentStep: "任务已派发，等待执行", Steps: []domain.TranscriptStep{}, Artifacts: []protocol.ArtifactInfo{}, CallbackURL: cbURL}, nil
	}
	evCh, cleanup, err := s.OpenRunRequest(ctx, ns, o.taskName, downlink)
	if err != nil {
		s.failOrphanedRun(ctx, reqID, err.Error())
		return domain.InvokeResult{}, errUp(err)
	}
	defer cleanup()
	tb, sessionID, idleTimer, hardTimer := NewTurnBuilder("Agent"), sid, time.NewTimer(idleTimeout), time.NewTimer(hardCap)
	defer idleTimer.Stop()
	defer hardTimer.Stop()
	for {
		select {
		case <-ctx.Done():
			return domain.InvokeResult{ReqID: reqID}, errWrap(domain.ErrTimeout, "caller canceled (%w)", ctx.Err())
		case <-idleTimer.C:
			return domain.InvokeResult{ReqID: reqID}, errWrap(domain.ErrTimeout, "no activity from agent for %s (run_id=%s)", idleTimeout, reqID)
		case <-hardTimer.C:
			return domain.InvokeResult{ReqID: reqID}, errWrap(domain.ErrTimeout, "invoke reached max duration %s (run_id=%s)", hardCap, reqID)
		case ev := <-evCh:
			idleTimer.Reset(idleTimeout)
			tb.Apply(ev)
			sessionID = cmp.Or(ev.SessionID, sessionID)
			if ev.Type == protocol.EventDone || ev.Type == protocol.EventError {
				turnMsg := tb.Build(time.Now().UTC())
				if s.meta == nil {
					s.SaveTurnBackground(ns, o.taskName, sid, o.req.Message, started, turnMsg)
				}
				durMs := time.Since(started).Milliseconds()
				stepSum := turn.SummarizeTurn(turnMsg.Steps, turnMsg.Artifacts, durMs)
				stepCnt := max(ev.Step, deriveStepCountFromSteps(turnMsg.Steps))
				if sc := int(anyInt64(ev.Meta["step_count"])); sc > stepCnt {
					stepCnt = sc
				}
				statusStr := pick(ev.Type == protocol.EventError, "failed", "completed")
				res := domain.InvokeResult{Task: o.taskName, Atespace: ns, ReqID: reqID, RunID: reqID, TraceID: traceID, Status: statusStr, Error: ev.Error, Runner: turnMsg.Runner, SessionID: pick(endUserID != "", cleanSID, sessionID), EndUserID: endUserID, Content: turnMsg.Content, Messages: turnMsg.Messages, CurrentPhase: statusStr, CurrentStep: turnMsg.CurrentStep, StepCount: stepCnt, StepSummary: stepSum, Steps: nonNil(turnMsg.Steps), Artifacts: nonNil(turnMsg.Artifacts), DurationMs: durMs, CallbackURL: cbURL}
				if s.meta != nil {
					if p, gerr := s.meta.GetRun(ctx, reqID); gerr == nil && p != nil {
						res.Model, res.FirstTokenMs, res.InputTokens, res.OutputTokens, res.EstimatedCost, res.CostCurrency = p.Model, p.FirstTokenMs, p.InputTokens, p.OutputTokens, p.EstimatedCost, p.CostCurrency
					}
				}
				return res, rejectf(ev.Type == protocol.EventError, domain.ErrUpstream, "%s", ev.Error)
			}
		}
	}
}

func (s *HubService) StartAutoSuspender(ctx context.Context) {
	if s.cfg.AutoSuspendIdle <= 0 {
		return
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, pair := range s.hub.IdleBridges(s.cfg.AutoSuspendIdle) {
				if online, runner, _ := s.hub.IsOnline(pair[0], pair[1]); !online || runner == "tool-exec" {
					continue
				}
				// INV-10: Re-verify under lock before suspending to close TOCTOU window.
				if !s.hub.IsStillIdle(pair[0], pair[1], s.cfg.AutoSuspendIdle) {
					continue
				}
				s.log.Info("suspending idle task", "atespace", pair[0], "task", pair[1])
				withTimeout(ctx, 10*time.Second, func(sctx context.Context) {
					if _, err := s.ax.SuspendTask(sctx, pair[0], pair[1]); err != nil {
						s.log.Warn("auto-suspend failed", "atespace", pair[0], "task", pair[1], "error", err)
					} else {
						s.finishStart(sctx, pair[0], pair[1], 0, "", "suspended")
					}
				})
			}
		}
	}
}
