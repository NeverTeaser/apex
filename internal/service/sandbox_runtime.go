package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	defaultStorageWarmIdleSeconds = 180
	orphanWarmSandboxMinAge       = 5 * time.Minute
)

type redisListReader interface {
	ListRange(ctx context.Context, key string) ([]string, error)
}

func (s *HubService) listWarmPoolMembersByKey(ctx context.Context, key string) ([]string, bool) {
	if s.redis != nil {
		lr, ok := s.redis.(redisListReader)
		if !ok {
			return nil, false
		}
		items, err := lr.ListRange(ctx, key)
		if err != nil {
			return nil, false
		}
		return items, true
	}
	s.warmPoolMu.Lock()
	defer s.warmPoolMu.Unlock()
	q := s.warmPool[key]
	out := make([]string, len(q))
	copy(out, q)
	return out, true
}

func (s *HubService) backgroundContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	if s.shutdownCh == nil {
		return ctx, cancel
	}
	stop := make(chan struct{})
	go func() {
		select {
		case <-s.shutdownCh:
			cancel()
		case <-stop:
		}
	}()
	return ctx, func() {
		close(stop)
		cancel()
	}
}

func (s *HubService) allSandboxTenants(ctx context.Context) []string {
	seen := map[string]bool{}
	var out []string
	add := func(ns string) {
		ns = s.normalizeAtespace(ns)
		if ns != "" && !seen[ns] {
			seen[ns] = true
			out = append(out, ns)
		}
	}
	add(s.cfg.DefaultAtespace)
	if s.meta != nil {
		if tenants, err := s.meta.ListTenants(ctx); err == nil {
			for _, t := range tenants {
				add(t.Slug)
			}
		}
	}
	for ns := range s.loadAllSandboxPolicies(ctx) {
		add(ns)
	}
	return out
}

func (s *HubService) trimWarmPoolExcessByKey(ctx context.Context, ns, key string, target int) int {
	if s.ax == nil || key == "" || target < 0 {
		return 0
	}
	trimmed := 0
	for trimmed < 16 && ctx.Err() == nil {
		n, ok := s.warmPoolLenByKey(ctx, key)
		if !ok || n <= target {
			break
		}
		cand := s.popRawWarmSandboxByKey(ctx, key)
		if cand == "" {
			break
		}
		s.destroyStandaloneSandbox(ns, cand)
		trimmed++
	}
	return trimmed
}

func (s *HubService) warmPoolKeyForSpec(ns string, spec resolvedSandboxSpec) string {
	ns = s.normalizeAtespace(ns)
	if spec.MatchesDefault {
		return s.warmPoolKey(ns)
	}
	return warmPoolKeyPrefix + ns + ":tpl:" + spec.Hash
}

func (s *HubService) warmPoolLenByKey(ctx context.Context, key string) (int, bool) {
	if s.redis != nil {
		n, err := s.redis.ListLen(ctx, key)
		if err != nil {
			return 0, false
		}
		return int(n), true
	}
	s.warmPoolMu.Lock()
	defer s.warmPoolMu.Unlock()
	return len(s.warmPool[key]), true
}

func (s *HubService) pushWarmSandboxByKey(ctx context.Context, key, sbTask string) bool {
	if s.redis != nil {
		return s.redis.ListPush(ctx, key, sbTask) == nil
	}
	s.warmPoolMu.Lock()
	if s.warmPool == nil {
		s.warmPool = map[string][]string{}
	}
	s.warmPool[key] = append(s.warmPool[key], sbTask)
	s.warmPoolMu.Unlock()
	return true
}

func (s *HubService) popRawWarmSandboxByKey(ctx context.Context, key string) string {
	if s.redis != nil {
		if v, ok, err := s.redis.ListPop(ctx, key); err == nil && ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	s.warmPoolMu.Lock()
	defer s.warmPoolMu.Unlock()
	q := s.warmPool[key]
	if len(q) == 0 {
		return ""
	}
	v := q[0]
	s.warmPool[key] = q[1:]
	return v
}

func (s *HubService) drainWarmPoolByKey(ctx context.Context, ns, key string) int {
	if s.ax == nil || key == "" {
		return 0
	}
	s.warmReplenishMu.Lock()
	defer s.warmReplenishMu.Unlock()
	ns = s.normalizeAtespace(ns)
	drained := 0
	for range 32 {
		cand := s.popRawWarmSandboxByKey(ctx, key)
		if cand == "" {
			break
		}
		s.destroyStandaloneSandbox(ns, cand)
		drained++
	}
	return drained
}

func (s *HubService) drainWarmPoolAsync(ns, key string) {
	if s.ax == nil || key == "" {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		ctx, cancel := s.backgroundContext(30 * time.Second)
		defer cancel()
		_ = s.drainWarmPoolByKey(ctx, ns, key)
	}()
}

func (s *HubService) replenishTemplateWarmPoolAsync(ns string, spec resolvedSandboxSpec) {
	if s.ax == nil || spec.MatchesDefault || spec.WarmPoolSize <= 0 {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		ctx, cancel := s.backgroundContext(4 * time.Minute)
		defer cancel()
		_ = s.EnsureTemplateWarmPoolOnce(ctx, ns, spec)
	}()
}

// EnsureTemplateWarmPoolOnce tops up pre-warmed sandboxes for a custom sandbox template,
// executing any configured startup_script during pre-warm so hot requests execute immediately.
func (s *HubService) EnsureTemplateWarmPoolOnce(ctx context.Context, ns string, spec resolvedSandboxSpec) int {
	if s.ax == nil || spec.MatchesDefault || spec.WarmPoolSize <= 0 {
		return 0
	}
	s.warmReplenishMu.Lock()
	defer s.warmReplenishMu.Unlock()

	ns = s.normalizeAtespace(ns)
	key := s.warmPoolKeyForSpec(ns, spec)
	created := 0
	for ctx.Err() == nil {
		curLen, ok := s.warmPoolLenByKey(ctx, key)
		if !ok || curLen >= spec.WarmPoolSize {
			break
		}
		if err := s.CheckTaskQuota(ctx, ns); err != nil {
			s.log.Info("template warm sandbox pool paused at tenant quota", "atespace", ns, "template", spec.Name, "error", err)
			break
		}
		h, rerr := randomHexBytes(6)
		if rerr != nil {
			break
		}
		sbTask := "sbw-" + h
		if err := s.provisionToolExecTaskWithTemplate(ctx, ns, sbTask, spec.Gateway, "", spec.CPU, spec.Memory, spec.Image, spec.Name); err != nil {
			s.log.Warn("template warm sandbox provision failed", "atespace", ns, "template", spec.Name, "sandbox", sbTask, "error", err)
			break
		}
		if err := s.runStandaloneStartup(ctx, ns, sbTask, spec, 0); err != nil {
			s.destroyStandaloneSandbox(ns, sbTask)
			s.log.Warn("template warm sandbox startup failed", "atespace", ns, "template", spec.Name, "sandbox", sbTask, "error", err)
			break
		}
		if !s.pushWarmSandboxByKey(ctx, key, sbTask) {
			s.destroyStandaloneSandbox(ns, sbTask)
			break
		}
		created++
	}
	s.trimWarmPoolExcessByKey(ctx, ns, key, spec.WarmPoolSize)
	return created
}

// EnsureAllTemplateWarmPoolsOnce tops up warm pools for all templates in a tenant with warm_pool_size > 0.
func (s *HubService) EnsureAllTemplateWarmPoolsOnce(ctx context.Context, ns string) int {
	if s.ax == nil {
		return 0
	}
	st, ok := s.sandboxTemplateStore()
	if !ok {
		return 0
	}
	ns = s.normalizeAtespace(ns)
	templates, err := st.ListSandboxTemplates(ctx, ns)
	if err != nil {
		return 0
	}
	created := 0
	for i := range templates {
		tpl := templates[i]
		if tpl.WarmPoolSize <= 0 || s.normalizeAtespace(tpl.Atespace) != ns {
			continue
		}
		spec, serr := s.resolveSandboxSpecFromTemplate(ctx, ns, &tpl, nil)
		if serr != nil || spec.MatchesDefault {
			continue
		}
		created += s.EnsureTemplateWarmPoolOnce(ctx, ns, spec)
	}
	return created
}

func (s *HubService) popWarmSandboxForSpec(ctx context.Context, ns string, spec resolvedSandboxSpec) string {
	if s.ax == nil {
		return ""
	}
	if spec.MatchesDefault {
		return s.popWarmSandbox(ctx, ns)
	}
	if spec.WarmPoolSize <= 0 {
		return ""
	}
	ns = s.normalizeAtespace(ns)
	key := s.warmPoolKeyForSpec(ns, spec)
	for range 8 {
		cand := s.popRawWarmSandboxByKey(ctx, key)
		if cand == "" {
			return ""
		}
		if online, _, _ := s.hub.IsOnline(ns, cand); online {
			s.replenishTemplateWarmPoolAsync(ns, spec)
			return cand
		}
		s.hub.DisconnectBridge(ns, cand)
		_ = s.ax.DeleteTask(ctx, ns, cand)
	}
	return ""
}

func (s *HubService) acquireStandaloneSandbox(ctx context.Context, ns string, spec resolvedSandboxSpec, sp *domain.StorageSpace, allowWarmReuse bool, lockOwn string, leaseGen int64) (string, bool, error) {
	if s.ax == nil {
		return "", false, errUnavail("AX 沙箱后端未启用")
	}
	if sp != nil && sp.WarmSandboxTask != "" {
		if allowWarmReuse && sp.WarmTemplateHash == spec.Hash {
			if online, _, _ := s.hub.IsOnline(ns, sp.WarmSandboxTask); online {
				now := time.Now().UTC()
				if fl, hasFL := s.meta.(fencedStorageLeaseStore); hasFL && lockOwn != "" {
					if applied, uerr := fl.UpdateStorageWarmSandboxFenced(ctx, sp.StorageID, lockOwn, leaseGen, sp.WarmSandboxTask, spec.Hash, sp.WarmVersion, &now); uerr == nil && !applied {
						return "", false, rejectf(true, domain.ErrConflict, "存储写租约已失效，无法复用保温沙箱")
					}
				} else if st, ok := s.storageSpaceStore(); ok {
					_ = st.UpdateStorageWarmSandbox(ctx, sp.StorageID, sp.WarmSandboxTask, spec.Hash, sp.WarmVersion, &now)
				}
				return sp.WarmSandboxTask, true, nil
			}
		}
		// Replace offline or mismatched warm sandbox cleanly so it never leaks in AX.
		if allowWarmReuse {
			if fl, hasFL := s.meta.(fencedStorageLeaseStore); hasFL && lockOwn != "" {
				if applied, uerr := fl.UpdateStorageWarmSandboxFenced(ctx, sp.StorageID, lockOwn, leaseGen, "", "", 0, nil); uerr == nil && !applied {
					return "", false, rejectf(true, domain.ErrConflict, "存储写租约已失效，无法替换保温沙箱")
				}
			} else if st, ok := s.storageSpaceStore(); ok {
				_ = st.UpdateStorageWarmSandbox(ctx, sp.StorageID, "", "", 0, nil)
			}
			s.destroyStandaloneSandbox(ns, sp.WarmSandboxTask)
		}
	}
	if warmTask := s.popWarmSandboxForSpec(ctx, ns, spec); warmTask != "" {
		// Template warm sandboxes already executed startup_script during pre-warm.
		return warmTask, false, nil
	}
	if err := s.CheckTaskQuota(ctx, ns); err != nil {
		return "", false, err
	}
	h, rerr := randomHexBytes(6)
	if rerr != nil {
		return "", false, errUp(rerr)
	}
	sbTask := "sbx-" + h
	if err := s.provisionToolExecTaskWithTemplate(ctx, ns, sbTask, spec.Gateway, "", spec.CPU, spec.Memory, spec.Image, spec.Name); err != nil {
		return "", false, err
	}
	if err := s.runStandaloneStartup(ctx, ns, sbTask, spec, leaseGen); err != nil {
		s.destroyStandaloneSandbox(ns, sbTask)
		return "", false, err
	}
	return sbTask, false, nil
}

func (s *HubService) runStandaloneStartup(ctx context.Context, ns, sbTask string, spec resolvedSandboxSpec, leaseGen int64) error {
	if strings.TrimSpace(spec.StartupScript) == "" {
		return nil
	}
	payload, _ := json.Marshal(map[string]any{"script": spec.StartupScript, "timeout_seconds": 60})
	sctx, cancel := context.WithTimeout(ctx, 70*time.Second)
	defer cancel()
	out, code, err := s.dispatchInternalToolExecWithLease(sctx, ns, sbTask, sandboxArtifactTaskBucket, "standalone", builtin.InternalToolRunStartup, string(payload), spec.TemplateEnv, 65, leaseGen)
	if err != nil || code != 0 {
		s.log.Warn("standalone template startup_script failed", "atespace", ns, "sandbox", sbTask, "template", spec.Name, "code", code, "err", err, "out", out)
		return errUp(fmt.Errorf("模板初始化脚本执行失败 (exit_code=%d)", code))
	}
	return nil
}

func (s *HubService) startStorageLeaseRenewer(ctx context.Context, storageID, lockOwn string, leaseGen int64, lockTTL time.Duration, onLost func()) func() {
	if lockOwn == "" || storageID == "" {
		return func() {}
	}
	fl, ok := s.meta.(fencedStorageLeaseStore)
	if !ok {
		return func() {}
	}
	renewEvery := min(max(lockTTL/3, 50*time.Millisecond), 2*time.Minute)
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(renewEvery)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				renewed, err := fl.RenewStorageWriteLock(rctx, storageID, lockOwn, leaseGen, lockTTL)
				cancel()
				if err == nil && !renewed {
					if onLost != nil {
						onLost()
					}
					return
				}
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stopCh)
			<-doneCh
		})
	}
}

func (s *HubService) destroyStandaloneSandbox(ns, sbTask string) {
	if sbTask == "" {
		return
	}
	s.hub.DisconnectBridge(ns, sbTask)
	if s.ax != nil {
		dctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = s.ax.DeleteTask(dctx, ns, sbTask)
	}
}

func (s *HubService) releaseStandaloneSandbox(ctx context.Context, ns, sbTask string, spec resolvedSandboxSpec, storageID, lockOwn string, leaseGen, version int64, reusedWarm, keepWarm, preserveOnCommitErr, leaseLost bool, commitErr string) {
	if sbTask == "" {
		return
	}
	bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	fl, hasFL := s.meta.(fencedStorageLeaseStore)
	if leaseLost {
		// Never mutate storage metadata or destroy a warm sandbox that a newer writer may now own.
		if !reusedWarm {
			s.destroyStandaloneSandbox(ns, sbTask)
		}
		return
	}
	if preserveOnCommitErr {
		if storageID != "" {
			if hasFL && lockOwn != "" {
				applied, err := fl.SetStorageRecoveryStateFenced(bgCtx, storageID, lockOwn, leaseGen, "commit_failed", sbTask, commitErr)
				if err == nil && applied {
					return
				}
				if err == nil && !applied {
					if !reusedWarm {
						s.destroyStandaloneSandbox(ns, sbTask)
					}
					return
				}
			} else if st, ok := s.storageSpaceStore(); ok {
				if err := st.SetStorageRecoveryState(bgCtx, storageID, "commit_failed", sbTask, commitErr); err == nil {
					return
				}
			}
		}
		s.destroyStandaloneSandbox(ns, sbTask)
		return
	}
	if keepWarm && storageID != "" {
		now := time.Now().UTC()
		if hasFL && lockOwn != "" {
			if applied, err := fl.UpdateStorageWarmSandboxFenced(bgCtx, storageID, lockOwn, leaseGen, sbTask, spec.Hash, version, &now); err == nil && applied {
				return
			} else if err == nil && !applied {
				if !reusedWarm {
					s.destroyStandaloneSandbox(ns, sbTask)
				}
				return
			}
		} else if st, ok := s.storageSpaceStore(); ok {
			if err := st.UpdateStorageWarmSandbox(bgCtx, storageID, sbTask, spec.Hash, version, &now); err == nil {
				return
			}
		}
	}
	if storageID != "" && lockOwn != "" {
		if st, ok := s.storageSpaceStore(); ok {
			if sp, err := st.GetStorageSpace(bgCtx, storageID); err == nil && sp != nil && sp.WarmSandboxTask == sbTask {
				if hasFL {
					applied, uerr := fl.UpdateStorageWarmSandboxFenced(bgCtx, storageID, lockOwn, leaseGen, "", "", 0, nil)
					if uerr == nil && !applied {
						if !reusedWarm {
							s.destroyStandaloneSandbox(ns, sbTask)
						}
						return
					}
				} else {
					_ = st.UpdateStorageWarmSandbox(bgCtx, storageID, "", "", 0, nil)
				}
			}
		}
	}
	s.destroyStandaloneSandbox(ns, sbTask)
}
