package service

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

type triggerStore interface {
	ListTriggers(ctx context.Context, atespace string) ([]domain.AgentTrigger, error)
	GetTrigger(ctx context.Context, id string) (*domain.AgentTrigger, error)
	UpsertTrigger(ctx context.Context, t domain.AgentTrigger) error
	DeleteTrigger(ctx context.Context, id string) (bool, error)
	ClaimDueCronTriggers(ctx context.Context, now, holdUntil time.Time, limit int) ([]domain.AgentTrigger, error)
	UpdateTriggerRunState(ctx context.Context, id, runID, status, errMsg string, nextRun *time.Time, failed bool) error
	CreateTriggerDelivery(ctx context.Context, d domain.TriggerDelivery) error
	ListTriggerDeliveries(ctx context.Context, atespace, triggerID string, limit int) ([]domain.TriggerDelivery, error)
}

func (s *HubService) triggerStore() (triggerStore, error) {
	if s.meta == nil {
		return nil, errUnavail("触发器需要 PostgreSQL 存储支持")
	}
	ts, ok := s.meta.(triggerStore)
	if !ok {
		return nil, errUnavail("当前存储不支持触发器")
	}
	return ts, nil
}

func validTriggerKind(k string) bool {
	switch k {
	case domain.TriggerKindCron, domain.TriggerKindWebhook, domain.TriggerKindGitHub, domain.TriggerKindGitLab,
		domain.TriggerKindFeishu, domain.TriggerKindDingTalk, domain.TriggerKindSlack:
		return true
	default:
		return false
	}
}

func (s *HubService) triggerHookURL(t domain.AgentTrigger) string {
	if t.Kind == domain.TriggerKindCron {
		return ""
	}
	return "/hooks/v1/" + t.ID
}

func (s *HubService) ListTriggers(ctx context.Context, atespace string) ([]domain.AgentTrigger, error) {
	return withTenant(ctx, s, atespace, "developer", false, func(ns string) ([]domain.AgentTrigger, error) {
		ts, err := s.triggerStore()
		if err != nil {
			return nil, err
		}
		list, err := wrapUp(ts.ListTriggers(ctx, ns))
		if err != nil {
			return nil, err
		}
		for i := range list {
			list[i].Secret = ""
			list[i].HookURL = s.triggerHookURL(list[i])
		}
		return list, nil
	})
}

func (s *HubService) UpsertTrigger(ctx context.Context, atespace string, req domain.UpsertTriggerRequest) (domain.AgentTrigger, error) {
	return withTenant(ctx, s, atespace, "developer", false, func(ns string) (domain.AgentTrigger, error) {
		ts, err := s.triggerStore()
		if err != nil {
			return domain.AgentTrigger{}, err
		}
		name := strings.TrimSpace(req.Name)
		kind := strings.ToLower(cmp.Or(strings.TrimSpace(req.Kind), domain.TriggerKindCron))
		taskName := strings.TrimSpace(req.TaskName)
		policy := strings.ToLower(cmp.Or(strings.TrimSpace(req.SessionPolicy), domain.TriggerSessionPerRun))
		if err := firstErr(
			invalidIf(name == "", "触发器名称不能为空"),
			invalidIf(!validTriggerKind(kind), "不支持的触发器类型 %q", kind),
			invalidIf(taskName == "", "目标 Agent 实例名称不能为空"),
			invalidIf(policy != domain.TriggerSessionPerRun && policy != domain.TriggerSessionFixed && policy != domain.TriggerSessionPerThread, "session_policy 仅支持 per_run / fixed / per_thread"),
		); err != nil {
			return domain.AgentTrigger{}, err
		}
		if err := s.EnsureTaskExists(ctx, ns, taskName); err != nil {
			return domain.AgentTrigger{}, err
		}
		tz := defaultStr(strings.TrimSpace(req.Timezone), "UTC")
		enabled := ptrOr(req.Enabled, true)
		var nextRun *time.Time
		if kind == domain.TriggerKindCron {
			nt, cerr := NextCronTime(req.CronExpr, tz, time.Now().UTC())
			if cerr != nil {
				return domain.AgentTrigger{}, errInvalid("Cron 表达式无效: %v", cerr)
			}
			if enabled {
				nextRun = &nt
			}
		}
		id := strings.TrimSpace(req.ID)
		var prev *domain.AgentTrigger
		if id != "" {
			prev, _ = ts.GetTrigger(ctx, id)
			if prev != nil && prev.Atespace != ns {
				return domain.AgentTrigger{}, errForbid("无权修改其他租户空间的触发器")
			}
		} else {
			h, _ := randomHexBytes(8)
			id = "trg-" + h
		}
		prevOwnerID, prevOwnerName := "", ""
		if prev != nil {
			prevOwnerID, prevOwnerName = prev.OwnerID, prev.OwnerUsername
		}
		ownerID, ownerName := preserveOwner(ctx, prevOwnerID, prevOwnerName)
		secret := strings.TrimSpace(req.Secret)
		generatedSecret := ""
		if secret == "" && prev != nil {
			secret = prev.Secret
		}
		if secret == "" && kind != domain.TriggerKindCron {
			h, _ := randomHexBytes(16)
			secret = "whsec_" + h
			generatedSecret = secret
		}
		rec := domain.AgentTrigger{
			ID:             id,
			Atespace:       ns,
			Name:           name,
			Kind:           kind,
			TaskName:       taskName,
			WorkspaceName:  strings.TrimSpace(req.WorkspaceName),
			EnvProfileIDs:  dedupeTrimStrings(req.EnvProfileIDs),
			SessionPolicy:  policy,
			FixedSessionID: strings.TrimSpace(req.FixedSessionID),
			CronExpr:       strings.TrimSpace(req.CronExpr),
			Timezone:       tz,
			PromptTemplate: defaultStr(strings.TrimSpace(req.PromptTemplate), "触发事件：{{event}}\n\n{{payload}}"),
			Secret:         secret,
			HasSecret:      secret != "",
			Config:         req.Config,
			Enabled:        enabled,
			NextRunAt:      nextRun,
			OwnerID:        ownerID,
			OwnerUsername:  ownerName,
		}
		if err := ts.UpsertTrigger(ctx, rec); err != nil {
			return domain.AgentTrigger{}, errUp(err)
		}
		saved, _ := ts.GetTrigger(ctx, id)
		if saved != nil {
			rec = *saved
		}
		rec.Secret = ""
		rec.GeneratedSecret = generatedSecret
		rec.HookURL = s.triggerHookURL(rec)
		return rec, nil
	})
}

func (s *HubService) DeleteTrigger(ctx context.Context, atespace, id string) (bool, error) {
	return withTenant(ctx, s, atespace, "developer", false, func(ns string) (bool, error) {
		ts, err := s.triggerStore()
		if err != nil {
			return false, err
		}
		cur, err := ts.GetTrigger(ctx, strings.TrimSpace(id))
		if err != nil {
			return false, errUp(err)
		}
		if cur == nil || cur.Atespace != ns {
			return false, errNotFound("触发器不存在")
		}
		return wrapUp(ts.DeleteTrigger(ctx, cur.ID))
	})
}

func (s *HubService) ListTriggerDeliveries(ctx context.Context, atespace, triggerID string, limit int) ([]domain.TriggerDelivery, error) {
	return withTenant(ctx, s, atespace, "developer", false, func(ns string) ([]domain.TriggerDelivery, error) {
		ts, err := s.triggerStore()
		if err != nil {
			return nil, err
		}
		return wrapUp(ts.ListTriggerDeliveries(ctx, ns, strings.TrimSpace(triggerID), limit))
	})
}

func (s *HubService) FireTriggerManual(ctx context.Context, atespace, id, eventName string, payload map[string]any) (domain.TriggerFireResult, error) {
	return withTenant(ctx, s, atespace, "developer", false, func(ns string) (domain.TriggerFireResult, error) {
		ts, err := s.triggerStore()
		if err != nil {
			return domain.TriggerFireResult{}, err
		}
		trg, err := ts.GetTrigger(ctx, strings.TrimSpace(id))
		if err != nil {
			return domain.TriggerFireResult{}, errUp(err)
		}
		if trg == nil || trg.Atespace != ns {
			return domain.TriggerFireResult{}, errNotFound("触发器不存在")
		}
		return s.executeTrigger(ctx, *trg, cmp.Or(strings.TrimSpace(eventName), "manual"), payload, "", "")
	})
}

func (s *HubService) executeTrigger(ctx context.Context, trg domain.AgentTrigger, eventName string, vars map[string]any, threadKey, endUserID string) (domain.TriggerFireResult, error) {
	ts, err := s.triggerStore()
	if err != nil {
		return domain.TriggerFireResult{}, err
	}
	started := time.Now()
	dlvID := "tdlv-" + strings.TrimPrefix(NewReqID(), "req-")
	sid := resolveTriggerSessionID(trg, threadKey)
	prompt := renderTriggerPrompt(trg, eventName, vars)

	execCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User:          domain.User{ID: defaultStr(trg.OwnerID, "system"), Username: defaultStr(trg.OwnerUsername, "trigger:"+trg.Name), Role: "admin"},
		AuthType:      "trigger",
		TenantID:      trg.Atespace,
		AllowedAgents: []string{trg.TaskName},
	})
	execCtx = domain.WithActiveTenant(execCtx, trg.Atespace)
	if endUserID != "" {
		if norm, nerr := domain.NormalizeEndUserID(endUserID); nerr == nil && norm != "" {
			execCtx = domain.WithEndUserID(execCtx, norm)
		}
	}

	res, ierr := s.invokeTask(execCtx, invokeOpts{
		atespace:   trg.Atespace,
		taskName:   trg.TaskName,
		source:     domain.RunSourceTrigger,
		callerType: "trigger",
		callerName: "trigger:" + trg.Name,
		req: domain.InvokeRequest{
			Message:       prompt,
			SessionID:     sid,
			WorkspaceName: trg.WorkspaceName,
			EnvProfileIDs: trg.EnvProfileIDs,
			Async:         true,
		},
	})

	var nextRun *time.Time
	if trg.Kind == domain.TriggerKindCron && trg.Enabled {
		if nt, nerr := NextCronTime(trg.CronExpr, trg.Timezone, time.Now().UTC()); nerr == nil {
			nextRun = &nt
		}
	}
	durMs := time.Since(started).Milliseconds()
	dlv := domain.TriggerDelivery{
		ID:           dlvID,
		TriggerID:    trg.ID,
		Atespace:     trg.Atespace,
		Kind:         trg.Kind,
		EventSummary: cmp.Or(eventName, trg.Kind),
		SessionID:    sid,
		RunID:        res.RunID,
		Status:       "triggered",
		DurationMs:   durMs,
	}
	if ierr != nil {
		dlv.Status = "failed"
		dlv.ErrorMessage = ierr.Error()
		_ = ts.CreateTriggerDelivery(context.WithoutCancel(ctx), dlv)
		_ = ts.UpdateTriggerRunState(context.WithoutCancel(ctx), trg.ID, "", "failed", ierr.Error(), nextRun, true)
		return domain.TriggerFireResult{DeliveryID: dlvID, TriggerID: trg.ID, SessionID: sid, Status: "failed", Message: ierr.Error()}, ierr
	}
	_ = ts.CreateTriggerDelivery(context.WithoutCancel(ctx), dlv)
	_ = ts.UpdateTriggerRunState(context.WithoutCancel(ctx), trg.ID, res.RunID, "triggered", "", nextRun, false)
	return domain.TriggerFireResult{
		DeliveryID: dlvID,
		TriggerID:  trg.ID,
		RunID:      res.RunID,
		SessionID:  sid,
		Status:     "triggered",
		Message:    "任务已异步触发",
	}, nil
}

func resolveTriggerSessionID(trg domain.AgentTrigger, threadKey string) string {
	switch trg.SessionPolicy {
	case domain.TriggerSessionFixed:
		return defaultStr(trg.FixedSessionID, "trg-"+sanitizeSlug(trg.ID, 24))
	case domain.TriggerSessionPerThread:
		if tk := sanitizeSlug(threadKey, 36); tk != "" {
			return fmt.Sprintf("trg-%s-%s", sanitizeSlug(trg.Kind, 10), tk)
		}
		return "trg-" + strings.TrimPrefix(NewReqID(), "req-")[:10]
	default:
		return "trg-" + strings.TrimPrefix(NewReqID(), "req-")[:10]
	}
}

func renderTriggerPrompt(trg domain.AgentTrigger, eventName string, vars map[string]any) string {
	tmpl := defaultStr(strings.TrimSpace(trg.PromptTemplate), "触发事件：{{event}}\n\n{{payload}}")
	payloadJSON := "{}"
	if len(vars) > 0 {
		if b, err := json.MarshalIndent(vars, "", "  "); err == nil {
			payloadJSON = string(b)
			if len(payloadJSON) > 8192 {
				payloadJSON = payloadJSON[:8192] + "\n...(truncated)"
			}
		}
	}
	repl := []string{
		"{{trigger}}", trg.Name,
		"{{event}}", cmp.Or(eventName, trg.Kind),
		"{{now}}", time.Now().UTC().Format(time.RFC3339),
		"{{payload}}", payloadJSON,
	}
	for _, k := range []string{"title", "repo", "branch", "sender", "text", "url", "action"} {
		if v, ok := vars[k]; ok {
			repl = append(repl, "{{"+k+"}}", fmt.Sprint(v))
		} else {
			repl = append(repl, "{{"+k+"}}", "")
		}
	}
	return strings.NewReplacer(repl...).Replace(tmpl)
}

// RunDueCronTriggersOnce claims and dispatches due cron triggers atomically (HA safe via SKIP LOCKED).
func (s *HubService) RunDueCronTriggersOnce(ctx context.Context) int {
	ts, err := s.triggerStore()
	if err != nil {
		return 0
	}
	now := time.Now().UTC()
	due, err := ts.ClaimDueCronTriggers(ctx, now, now.Add(2*time.Minute), 10)
	if err != nil || len(due) == 0 {
		return 0
	}
	fired := 0
	for _, trg := range due {
		if _, ferr := s.executeTrigger(ctx, trg, "cron.tick", map[string]any{"cron": trg.CronExpr, "scheduled_at": now.Format(time.RFC3339)}, "", ""); ferr != nil {
			s.log.Warn("cron trigger execution failed", "trigger_id", trg.ID, "name", trg.Name, "error", ferr)
		} else {
			fired++
		}
	}
	return fired
}

func (s *HubService) StartTriggerScheduler(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			withTimeout(ctx, 25*time.Second, func(rctx context.Context) {
				if n := s.RunDueCronTriggersOnce(rctx); n > 0 {
					s.log.Info("dispatched scheduled cron triggers", "count", n)
				}
			})
		}
	}
}
