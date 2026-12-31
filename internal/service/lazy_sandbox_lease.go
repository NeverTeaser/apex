package service

import (
	"context"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
)

type harnessSnapshotStore interface {
	MarkHarnessSnapshotDirty(ctx context.Context, atespace, name string) error
	SaveHarnessSnapshotMeta(ctx context.Context, atespace, name, key string, updatedAt time.Time) error
}

func (e *lazySandboxExecutor) checkpointTarget() (sbTask string, shared, mutated bool) {
	if e == nil {
		return "", false, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.boundTask, e.boundShared, e.mutated
}

func pickSharedRestoreSnapshot(sid, sessKey string, sessAt *time.Time, agentKey string, agentAt *time.Time) (key, sourceSID string) {
	sessKey, agentKey = strings.TrimSpace(sessKey), strings.TrimSpace(agentKey)
	if sessKey == "" {
		return agentKey, sharedAgentSnapshotSessionID
	}
	if agentKey == "" {
		return sessKey, sid
	}
	if agentAt != nil && (sessAt == nil || agentAt.After(*sessAt)) {
		return agentKey, sharedAgentSnapshotSessionID
	}
	return sessKey, sid
}

type sandboxLeaseFencingStore interface {
	ClaimPersistentSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, idleBefore time.Time) (bool, error)
	AcquireSandboxLeaseRef(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, sharedAgent bool) (int64, error)
	ReleaseSandboxLeaseRef(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, sharedAgent bool) error
	UpdateSandboxActiveJobs(ctx context.Context, atespace, sandboxTask string, activeJobs int) error
	MarkSandboxStartupDone(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, sharedAgent, done bool) error
	SetSandboxRecoveryState(ctx context.Context, atespace, taskName, sessionID, state, errMsg string, sharedAgent bool) error
}

type sessionSuspendFinalizeStore interface {
	FinalizeIdleSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, clearBinding bool) error
	RestoreSuspendingSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string) error
}

func (s *HubService) leaseFencingStore() (sandboxLeaseFencingStore, bool) {
	if s.meta == nil {
		return nil, false
	}
	fs, ok := s.meta.(sandboxLeaseFencingStore)
	return fs, ok
}

func isWorkspaceMutatingTool(name string) bool {
	switch name {
	case "run_shell", "shell_job", "write_file", "edit_file":
		return true
	default:
		return false
	}
}

func (s *HubService) lazySandboxStore() (lazySandboxStore, bool) {
	if s.meta == nil {
		return nil, false
	}
	ls, ok := s.meta.(lazySandboxStore)
	return ls, ok
}

func (s *HubService) touchLazySandbox(ctx context.Context, ha domain.HarnessAgent, sid, sbTask string, sharedAgent bool) {
	ls, ok := s.lazySandboxStore()
	if !ok {
		return
	}
	ns := s.normalizeAtespace(ha.Atespace)
	if s.isSandboxRecentlyTouched(ns, sbTask) {
		return
	}
	now := time.Now().UTC()
	if !sharedAgent {
		_ = ls.UpdateSessionSandbox(ctx, ns, ha.Name, defaultStr(sid, "default"), sbTask, &now)
	} else {
		_ = ls.UpdateHarnessSandboxState(ctx, ns, ha.Name, sbTask, "running", &now)
	}
	s.markSandboxTouched(ns, sbTask)
}

func (s *HubService) acquireLeaseRef(ctx context.Context, ns, taskName, sid, sbTask string, sharedAgent bool) (int64, error) {
	fs, ok := s.leaseFencingStore()
	if !ok {
		return 0, nil
	}
	if sbTask == "" {
		return 0, errUnavail("sandbox lease target is empty")
	}
	gen, err := fs.AcquireSandboxLeaseRef(ctx, ns, taskName, defaultStr(sid, "default"), sbTask, sharedAgent)
	if err != nil {
		s.log.Warn("acquire sandbox lease ref failed", "atespace", ns, "task", taskName, "sandbox", sbTask, "error", err)
		return 0, errUp(err)
	}
	if gen <= 0 {
		s.log.Warn("sandbox lease ref missing or stale", "atespace", ns, "task", taskName, "sandbox", sbTask)
		return 0, errUnavail("sandbox lease %s is no longer held", sbTask)
	}
	return gen, nil
}

func (s *HubService) rollbackUnrestoredSandbox(ctx context.Context, ns, taskName, sid, sbTask string, sharedAgent, deleteAX bool) {
	if sbTask == "" {
		return
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	s.hub.DisconnectBridge(ns, sbTask)
	if !deleteAX {
		return
	}
	if s.ax != nil {
		_ = s.ax.DeleteTask(context.WithoutCancel(ctx), ns, sbTask)
	}
	if ls, ok := s.lazySandboxStore(); ok {
		if sharedAgent {
			_ = ls.UpdateHarnessSandboxState(rctx, ns, taskName, "", "none", nil)
			s.invalidateHarnessAgentCache(rctx, ns, taskName)
		} else {
			_ = ls.UpdateSessionSandbox(rctx, ns, taskName, defaultStr(sid, "default"), "", nil)
		}
	}
}

func (s *HubService) verifySandboxRecoveryReady(ctx context.Context, ns string, ha domain.HarnessAgent, sid, sbTask, wsName, snapKey, snapSID, recoveryState, recoveryErr string, sharedAgent, startupDone bool, onStatus func(string)) error {
	switch strings.TrimSpace(recoveryState) {
	case "":
		return nil
	case "recovery_required":
		return errUnavail("工作区存在未保存的脏数据，已阻止在不一致环境中执行: %s", defaultStr(strings.TrimSpace(recoveryErr), "recovery_required"))
	case "restore_failed":
		if strings.TrimSpace(snapKey) == "" {
			return errUnavail("上次工作区快照恢复失败，无法确认数据一致: %s", defaultStr(strings.TrimSpace(recoveryErr), "restore_failed"))
		}
		return s.restoreSnapshotAndRunStartup(ctx, ns, ha, sid, sbTask, wsName, snapKey, snapSID, sharedAgent, startupDone, onStatus)
	default:
		return nil
	}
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
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = fs.SetSandboxRecoveryState(rctx, ns, taskName, defaultStr(sid, "default"), state, errMsg, sharedAgent)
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

func (s *HubService) markHarnessSnapshotDirty(ctx context.Context, ns, name string) {
	if hs, ok := s.meta.(harnessSnapshotStore); ok && name != "" {
		_ = hs.MarkHarnessSnapshotDirty(ctx, ns, name)
		s.invalidateHarnessAgentCache(ctx, ns, name)
	}
}

func (s *HubService) saveSharedAgentSnapshotBestEffort(ctx context.Context, ns, taskName, sbTask string) bool {
	if s.store == nil || sbTask == "" {
		return true
	}
	ns = s.normalizeAtespace(ns)
	if online, _, _ := s.hub.IsOnline(ns, sbTask); !online {
		return false
	}
	unlock := s.lazyAcquireLocks.Lock("snap:" + ns + ":" + sbTask)
	defer unlock()
	if online, _, _ := s.hub.IsOnline(ns, sbTask); !online {
		return false
	}
	sctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	out, code, err := s.dispatchInternalToolExec(sctx, ns, sbTask, taskName, sharedAgentSnapshotSessionID, builtin.InternalToolSnapshotSave, s.signedSnapshotToolArgs("put", ns, taskName, sharedAgentSnapshotSessionID), nil, 20)
	if err != nil || code != 0 {
		s.log.Warn("save shared agent snapshot failed", "atespace", ns, "task", taskName, "sandbox", sbTask, "code", code, "err", err, "out", out)
		return false
	}
	return true
}

func (s *HubService) scheduleTurnSandboxCheckpoint(ns, taskName, sid, sbTask string, sharedAgent bool) {
	if s.store == nil || sbTask == "" {
		return
	}
	ns = s.normalizeAtespace(ns)
	sid = defaultStr(strings.TrimSpace(sid), "default")
	s.goBackground(func() {
		ctx, cancel := s.backgroundContext(25 * time.Second)
		defer cancel()
		if sharedAgent {
			_ = s.saveSharedAgentSnapshotBestEffort(ctx, ns, taskName, sbTask)
			return
		}
		if online, _, _ := s.hub.IsOnline(ns, sbTask); !online {
			return
		}
		unlock := s.lazyAcquireLocks.Lock("snap:" + ns + ":" + sbTask)
		defer unlock()
		if online, _, _ := s.hub.IsOnline(ns, sbTask); !online {
			return
		}
		_, _, _ = s.dispatchInternalToolExec(ctx, ns, sbTask, taskName, sid, builtin.InternalToolSnapshotSave, s.signedSnapshotToolArgs("put", ns, taskName, sid), nil, 20)
	})
}

// ReapIdleLazySandboxesOnce suspends idle persistent agent sandboxes and destroys idle ephemeral session sandboxes.
// It honors tiered idle thresholds (persistent vs ephemeral), per-tenant policies, active cross-replica refs, and pinned background jobs.
func (s *HubService) ReapIdleLazySandboxesOnce(ctx context.Context) (suspended, deleted int) {
	ls, ok := s.lazySandboxStore()
	if !ok || s.ax == nil {
		return 0, 0
	}
	policies := s.loadAllSandboxPolicies(ctx)
	defs := s.defaultSandboxPolicyDefaultsForTenant(s.cfg.DefaultAtespace)
	minPersistSec := defs.PersistentIdleSeconds
	minSessionSec := defs.EphemeralIdleSeconds
	if defs.PersistentIdleSeconds > 0 && (minSessionSec <= 0 || defs.PersistentIdleSeconds < minSessionSec) {
		minSessionSec = defs.PersistentIdleSeconds
	}
	for _, p := range policies {
		if p.PersistentIdleSeconds > 0 && (minPersistSec <= 0 || p.PersistentIdleSeconds < minPersistSec) {
			minPersistSec = p.PersistentIdleSeconds
		}
		if p.EphemeralIdleSeconds > 0 && (minSessionSec <= 0 || p.EphemeralIdleSeconds < minSessionSec) {
			minSessionSec = p.EphemeralIdleSeconds
		}
		if p.PersistentIdleSeconds > 0 && (minSessionSec <= 0 || p.PersistentIdleSeconds < minSessionSec) {
			minSessionSec = p.PersistentIdleSeconds
		}
	}
	now := time.Now().UTC()
	if minPersistSec > 0 {
		listCutoff := now.Add(-time.Duration(minPersistSec) * time.Second)
		if agents, err := ls.ListIdleHarnessSandboxes(ctx, listCutoff, 50); err == nil {
			for _, a := range agents {
				_, persistSec, _ := s.effectiveIdleThresholdsForTenant(policies, a.Atespace)
				if persistSec <= 0 {
					continue
				}
				pCutoff := now.Add(-time.Duration(persistSec) * time.Second)
				if a.SandboxLastUsedAt != nil && !a.SandboxLastUsedAt.Before(pCutoff) {
					continue
				}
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
				if a.SnapshotDirty {
					_ = s.saveSharedAgentSnapshotBestEffort(ctx, a.Atespace, a.Name, a.SandboxTaskName)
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
	if minSessionSec > 0 {
		listCutoff := now.Add(-time.Duration(minSessionSec) * time.Second)
		if leases, err := ls.ListIdleSessionSandboxes(ctx, listCutoff, 50); err == nil {
			for _, l := range leases {
				ephemSec, persistSec, _ := s.effectiveIdleThresholdsForTenant(policies, l.Atespace)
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
	deleted += s.reapIdleWarmStorageSandboxesWithPolicies(ctx, policies)
	deleted += s.reapOrphanWarmPoolSandboxes(ctx)
	if rs, ok := s.storageUploadReceiptStore(); ok {
		_ = rs.CleanupExpiredStorageUploadReceipts(ctx, now.Add(-24*time.Hour))
	}
	return suspended, deleted
}

func (s *HubService) StartLazySandboxReaper(ctx context.Context) {
	if s.ax == nil {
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
