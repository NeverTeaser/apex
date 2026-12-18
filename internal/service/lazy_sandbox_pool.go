package service

import (
	"context"
	"strings"
	"time"
)

const warmPoolKeyPrefix = "apex:sb:pool:"

func (s *HubService) warmPoolKey(ns string) string {
	return warmPoolKeyPrefix + s.normalizeAtespace(ns)
}

func (s *HubService) warmPoolLen(ctx context.Context, ns string) int {
	ns = s.normalizeAtespace(ns)
	if s.redis != nil {
		if n, err := s.redis.ListLen(ctx, s.warmPoolKey(ns)); err == nil {
			return int(n)
		}
	}
	s.warmPoolMu.Lock()
	defer s.warmPoolMu.Unlock()
	return len(s.warmPool[ns])
}

func (s *HubService) pushWarmSandbox(ctx context.Context, ns, sbTask string) {
	ns = s.normalizeAtespace(ns)
	if s.redis != nil {
		_ = s.redis.ListPush(ctx, s.warmPoolKey(ns), sbTask)
		return
	}
	s.warmPoolMu.Lock()
	if s.warmPool == nil {
		s.warmPool = map[string][]string{}
	}
	s.warmPool[ns] = append(s.warmPool[ns], sbTask)
	s.warmPoolMu.Unlock()
}

func (s *HubService) popRawWarmSandbox(ctx context.Context, ns string) string {
	ns = s.normalizeAtespace(ns)
	if s.redis != nil {
		if v, ok, err := s.redis.ListPop(ctx, s.warmPoolKey(ns)); err == nil && ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	s.warmPoolMu.Lock()
	defer s.warmPoolMu.Unlock()
	q := s.warmPool[ns]
	if len(q) == 0 {
		return ""
	}
	v := q[0]
	s.warmPool[ns] = q[1:]
	return v
}

// popWarmSandbox pops an already-online clean tool-exec sandbox for sub-second ephemeral allocation,
// discarding any offline stale entries and triggering background pool replenishment.
func (s *HubService) popWarmSandbox(ctx context.Context, ns string) string {
	if s.cfg.LazySandboxWarmPoolSize <= 0 || s.ax == nil {
		return ""
	}
	ns = s.normalizeAtespace(ns)
	for range 8 {
		cand := s.popRawWarmSandbox(ctx, ns)
		if cand == "" {
			return ""
		}
		if online, _, _ := s.hub.IsOnline(ns, cand); online {
			s.replenishWarmPoolAsync(ns)
			return cand
		}
		// Stale offline warm sandbox: delete cleanly so it never leaks.
		s.hub.DisconnectBridge(ns, cand)
		_ = s.ax.DeleteTask(ctx, ns, cand)
	}
	return ""
}

func (s *HubService) replenishWarmPoolAsync(ns string) {
	if s.cfg.LazySandboxWarmPoolSize <= 0 || s.ax == nil {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		_ = s.EnsureWarmPoolOnce(ctx, ns)
	}()
}

// EnsureWarmPoolOnce tops up pre-warmed clean tool-exec sandboxes up to LazySandboxWarmPoolSize.
func (s *HubService) EnsureWarmPoolOnce(ctx context.Context, ns string) int {
	target := s.cfg.LazySandboxWarmPoolSize
	if target <= 0 || s.ax == nil {
		return 0
	}
	ns = s.normalizeAtespace(ns)
	cur := s.warmPoolLen(ctx, ns)
	created := 0
	for cur < target && ctx.Err() == nil {
		h, _ := randomHexBytes(6)
		sbTask := "sbw-" + h
		if err := s.provisionToolExecTask(ctx, ns, sbTask, s.DefaultGatewayName(), "", s.defaultTaskCPU(), s.defaultTaskMemory(), s.cfg.DefaultImage); err != nil {
			s.log.Warn("warm sandbox pool provision failed", "atespace", ns, "sandbox", sbTask, "error", err)
			break
		}
		s.pushWarmSandbox(ctx, ns, sbTask)
		cur++
		created++
	}
	return created
}

func (s *HubService) StartWarmSandboxPool(ctx context.Context) {
	if s.cfg.LazySandboxWarmPoolSize <= 0 || s.ax == nil {
		return
	}
	defNS := s.normalizeAtespace(s.cfg.DefaultAtespace)
	withTimeout(ctx, 90*time.Second, func(wctx context.Context) {
		_ = s.EnsureWarmPoolOnce(wctx, defNS)
	})
	ticker := time.NewTicker(45 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			withTimeout(ctx, 90*time.Second, func(wctx context.Context) {
				_ = s.EnsureWarmPoolOnce(wctx, defNS)
			})
		}
	}
}
