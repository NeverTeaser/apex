package service

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

type lifecycleStore interface {
	BeginAgentStart(ctx context.Context, ns, task, source, sessionID string) (int64, error)
	FinishAgentStart(ctx context.Context, ns, task string, id int64, runner, failure string) error
	Lifecycle(ctx context.Context, f domain.LifecycleFilter) (domain.LifecycleReport, error)
}

func (s *HubService) beginStart(ctx context.Context, ns, task, source, sessionID string) (id int64) {
	store, ok := s.meta.(lifecycleStore)
	if !ok {
		return 0
	} else if online, _, _ := s.hub.IsOnline(ns, task); online && source != "create" {
		return 0
	}
	withTimeout(ctx, time.Second, func(wctx context.Context) {
		var err error
		if id, err = store.BeginAgentStart(wctx, ns, task, source, sessionID); err != nil {
			s.log.Warn("record agent start failed", "task", task, "error", err)
			id = 0
		}
	})
	if id != 0 && source != "create" {
		if online, runner, _ := s.hub.IsOnline(ns, task); online {
			s.finishStart(ctx, ns, task, id, runner, "")
		}
	}
	return id
}
func (s *HubService) finishStart(ctx context.Context, ns, task string, id int64, runner, failure string) {
	if store, ok := s.meta.(lifecycleStore); ok {
		withTimeout(context.WithoutCancel(ctx), time.Second, func(wctx context.Context) {
			s.warnErr("finish agent start failed", store.FinishAgentStart(wctx, ns, task, id, runner, failure), "task", task)
		})
	}
}
func (s *HubService) BridgeReady(ctx context.Context, ns, task, runner string) {
	s.finishStart(ctx, ns, task, 0, runner, "")
}
func (s *HubService) resumeInstance(ctx context.Context, ns, task, source string) (map[string]any, error) {
	id := s.beginStart(ctx, ns, task, source, "")
	resp, err := s.ax.ResumeTask(ctx, ns, task)
	if err != nil && id != 0 {
		s.finishStart(ctx, ns, task, id, "", "resume_failed")
	}
	return resp, err
}
func (s *HubService) Lifecycle(ctx context.Context, ns, task, period, kind string, limit, offset int) (domain.LifecycleReport, error) {
	ns, task = s.activeTenantOf(ctx, ns), strings.TrimSpace(task)
	store, ok := s.meta.(lifecycleStore)
	if err := firstErr(s.requireTaskAccess(ctx, ns, task), rejectf(!ok, errUna, "lifecycle store not enabled"), invalidIf(kind != "" && kind != "agent_start" && kind != "session_create", "invalid kind")); err != nil {
		return domain.LifecycleReport{}, err
	}
	_, from := observationRange(period)
	filter := domain.LifecycleFilter{Atespace: ns, TaskName: task, EndUserID: domain.EndUserIDFrom(ctx), From: from, Kind: kind, Limit: min(100, pick(limit > 0, limit, 25)), Offset: max(0, offset)}
	if allowed, all := s.allowedTaskSetForCaller(ctx, ns); !all {
		filter.AllowedTasks = nonNil(slices.Collect(maps.Keys(allowed)))
	}
	return wrapUp(store.Lifecycle(ctx, filter))
}
