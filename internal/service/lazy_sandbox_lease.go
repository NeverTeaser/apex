package service

import (
	"cmp"
	"context"
	"strings"
	"time"
)

type sandboxLeaseFencingStore interface {
	ClaimPersistentSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, idleBefore time.Time) (bool, error)
	AcquireSandboxLeaseRef(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, sharedAgent bool) (int64, error)
	ReleaseSandboxLeaseRef(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, sharedAgent bool) error
	UpdateSandboxActiveJobs(ctx context.Context, atespace, sandboxTask string, activeJobs int) error
	MarkSandboxStartupDone(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, sharedAgent, done bool) error
	SetSandboxRecoveryState(ctx context.Context, atespace, taskName, sessionID, state, errMsg string, sharedAgent bool) error
}

func (s *HubService) leaseFencingStore() (sandboxLeaseFencingStore, bool) {
	if s.meta == nil {
		return nil, false
	}
	fs, ok := s.meta.(sandboxLeaseFencingStore)
	return fs, ok
}

func (s *HubService) acquireLeaseRef(ctx context.Context, ns, taskName, sid, sbTask string, sharedAgent bool) int64 {
	fs, ok := s.leaseFencingStore()
	if !ok || sbTask == "" {
		return 0
	}
	gen, err := fs.AcquireSandboxLeaseRef(ctx, ns, taskName, defaultStr(sid, "default"), sbTask, sharedAgent)
	if err != nil {
		s.log.Warn("acquire sandbox lease ref failed", "atespace", ns, "task", taskName, "sandbox", sbTask, "error", err)
		return 0
	}
	return gen
}

func (s *HubService) releaseLeaseRef(ns, taskName, sid, sbTask string, sharedAgent bool) {
	fs, ok := s.leaseFencingStore()
	if !ok || sbTask == "" {
		return
	}
	rctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := fs.ReleaseSandboxLeaseRef(rctx, ns, taskName, defaultStr(sid, "default"), sbTask, sharedAgent); err != nil {
		s.log.Warn("release sandbox lease ref failed", "atespace", ns, "task", taskName, "sandbox", sbTask, "error", err)
	}
}

func (s *HubService) recordBridgeActiveJobs(ctx context.Context, ns, sbTask string, count int) {
	if sbTask == "" {
		return
	}
	ns = s.normalizeAtespace(ns)
	if s.hub != nil {
		s.hub.SetBridgeActiveJobs(ns, sbTask, count)
	}
	if fs, ok := s.leaseFencingStore(); ok {
		jctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = fs.UpdateSandboxActiveJobs(jctx, ns, sbTask, count)
	}
}

func (s *HubService) markSandboxStartupDone(ctx context.Context, ns, taskName, sid, sbTask string, sharedAgent, done bool) {
	if fs, ok := s.leaseFencingStore(); ok && sbTask != "" {
		_ = fs.MarkSandboxStartupDone(ctx, ns, taskName, defaultStr(sid, "default"), sbTask, sharedAgent, done)
	}
}

func (s *HubService) setSandboxRecoveryState(ctx context.Context, ns, taskName, sid, state, errMsg string, sharedAgent bool) {
	if fs, ok := s.leaseFencingStore(); ok {
		_ = fs.SetSandboxRecoveryState(ctx, ns, taskName, defaultStr(sid, "default"), state, errMsg, sharedAgent)
	}
}

func (s *HubService) claimPersistentSessionSandbox(ctx context.Context, ns, taskName, sid, sbTask string, cutoff time.Time) bool {
	fs, ok := s.leaseFencingStore()
	if !ok {
		return true
	}
	claimed, err := fs.ClaimPersistentSessionSandbox(ctx, ns, taskName, defaultStr(sid, "default"), sbTask, cutoff)
	return err == nil && claimed
}

func (s *HubService) persistentIdleSeconds() int {
	return cmp.Or(s.cfg.LazySandboxPersistentIdleSeconds, s.cfg.LazySandboxIdleSeconds, 1800)
}

// ReapIdleLazySandboxesOnce suspends idle persistent agent sandboxes and destroys idle ephemeral session sandboxes.
// It honors tiered idle thresholds (persistent vs ephemeral), active cross-replica refs, and pinned background jobs.
func (s *HubService) ReapIdleLazySandboxesOnce(ctx context.Context) (suspended, deleted int) {
	ls, ok := s.lazySandboxStore()
	if !ok || s.ax == nil {
		return 0, 0
	}
	ephemSec := cmp.Or(s.cfg.LazySandboxIdleSeconds, 1800)
	persistSec := s.persistentIdleSeconds()
	if ephemSec <= 0 && persistSec <= 0 {
		return 0, 0
	}
	now := time.Now().UTC()
	if persistSec > 0 {
		pCutoff := now.Add(-time.Duration(persistSec) * time.Second)
		if agents, err := ls.ListIdleHarnessSandboxes(ctx, pCutoff, 50); err == nil {
			for _, a := range agents {
				if a.SandboxActiveRefs > 0 || a.SandboxActiveJobs > 0 || s.hub.HasActiveRun(a.Atespace, a.SandboxTaskName) {
					continue
				}
				claimed, cerr := ls.ClaimIdleHarnessSandbox(ctx, a.Atespace, a.Name, a.SandboxTaskName, pCutoff)
				if cerr != nil || !claimed {
					continue
				}
				if s.hub.HasActiveRun(a.Atespace, a.SandboxTaskName) {
					_ = ls.UpdateHarnessSandboxState(ctx, a.Atespace, a.Name, a.SandboxTaskName, "running", a.SandboxLastUsedAt)
					continue
				}
				if _, serr := s.ax.SuspendTask(ctx, a.Atespace, a.SandboxTaskName); serr == nil || isNotFoundError(serr) {
					s.hub.DisconnectBridge(a.Atespace, a.SandboxTaskName)
					nextState := pick(isNotFoundError(serr), "none", "suspended")
					nextTask := pick(isNotFoundError(serr), "", a.SandboxTaskName)
					_ = ls.UpdateHarnessSandboxState(ctx, a.Atespace, a.Name, nextTask, nextState, a.SandboxLastUsedAt)
					s.invalidateHarnessAgentCache(ctx, a.Atespace, a.Name)
					suspended++
				} else {
					_ = ls.UpdateHarnessSandboxState(ctx, a.Atespace, a.Name, a.SandboxTaskName, "running", a.SandboxLastUsedAt)
				}
			}
		}
	}
	listSec := ephemSec
	if persistSec > 0 && (listSec <= 0 || persistSec < listSec) {
		listSec = persistSec
	}
	if listSec > 0 {
		listCutoff := now.Add(-time.Duration(listSec) * time.Second)
		if leases, err := ls.ListIdleSessionSandboxes(ctx, listCutoff, 50); err == nil {
			for _, l := range leases {
				iso := strings.ToLower(strings.TrimSpace(l.SandboxIsolation))
				isPersistent := iso == "persistent" || iso == "shared"
				sec := pick(isPersistent, persistSec, ephemSec)
				if sec <= 0 {
					continue
				}
				cutoff := now.Add(-time.Duration(sec) * time.Second)
				if !l.SandboxLastUsedAt.Before(cutoff) {
					continue
				}
				sCnt, dCnt := s.reapIdleSessionLease(ctx, ls, l, cutoff)
				suspended += sCnt
				deleted += dCnt
			}
		}
	}
	return suspended, deleted
}

func (s *HubService) StartLazySandboxReaper(ctx context.Context) {
	if s.cfg.LazySandboxIdleSeconds <= 0 && s.cfg.LazySandboxPersistentIdleSeconds <= 0 {
		return
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			withTimeout(ctx, 20*time.Second, func(rctx context.Context) {
				susp, del := s.ReapIdleLazySandboxesOnce(rctx)
				if susp > 0 || del > 0 {
					s.log.Info("reaped idle lazy sandboxes", "suspended_persistent", susp, "deleted_ephemeral", del)
				}
			})
		}
	}
}
