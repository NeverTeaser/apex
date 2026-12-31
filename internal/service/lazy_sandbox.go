package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	lazySandboxLabelKey = "apex.io/lazy-sandbox"
	lazySandboxLabelVal = "true"
)

type lazySandboxStore interface {
	GetHarnessAgent(ctx context.Context, atespace, name string) (*domain.HarnessAgent, error)
	UpdateHarnessSandboxState(ctx context.Context, atespace, name, sandboxTask, state string, lastUsed *time.Time) error
	ListIdleHarnessSandboxes(ctx context.Context, idleBefore time.Time, limit int) ([]domain.HarnessAgent, error)
	ClaimIdleHarnessSandbox(ctx context.Context, atespace, name, sandboxTask string, idleBefore time.Time) (bool, error)
	GetSessionSandbox(ctx context.Context, atespace, taskName, sessionID string) (string, error)
	UpdateSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, lastUsed *time.Time) error
	RenewSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, lastUsed time.Time) (bool, error)
	ListIdleSessionSandboxes(ctx context.Context, idleBefore time.Time, limit int) ([]domain.SessionSandboxLease, error)
	ClaimIdleSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, idleBefore time.Time) (bool, error)
	ListSessionSandboxesForTask(ctx context.Context, atespace, taskName string) ([]domain.SessionSandboxLease, error)
}

func isInternalLazySandboxTask(t map[string]any) bool {
	if meta := mapObj(t, "metadata"); meta != nil {
		switch m := meta["labels"].(type) {
		case map[string]any:
			if strVal(m[lazySandboxLabelKey]) == lazySandboxLabelVal || strVal(m["runner"]) == builtin.ToolExecRunnerName {
				return true
			}
		case map[string]string:
			if m[lazySandboxLabelKey] == lazySandboxLabelVal || m["runner"] == builtin.ToolExecRunnerName {
				return true
			}
		}
	}
	return false
}

type lazySandboxExecutor struct {
	svc         *HubService
	ha          domain.HarnessAgent
	mu          sync.Mutex
	boundTask   string
	boundShared bool
	mutated     bool
}

const sandboxTouchCacheTTL = 20 * time.Second

func (s *HubService) sandboxTouchCacheKey(ns, sbTask string) string {
	return "sb-touch:" + s.normalizeAtespace(ns) + ":" + sbTask
}

func (s *HubService) isSandboxRecentlyTouched(ns, sbTask string) bool {
	if s.keyTouchCache == nil || sbTask == "" {
		return false
	}
	_, ok := s.keyTouchCache.Get(s.sandboxTouchCacheKey(ns, sbTask))
	return ok
}

func (s *HubService) markSandboxTouched(ns, sbTask string) {
	if s.keyTouchCache == nil || sbTask == "" {
		return
	}
	s.keyTouchCache.Set(s.sandboxTouchCacheKey(ns, sbTask), struct{}{}, sandboxTouchCacheTTL)
}

func (s *HubService) newLazySandboxExecutor(ha domain.HarnessAgent) harness.SandboxToolExecutor {
	if s.ax == nil {
		return nil
	}
	return &lazySandboxExecutor{svc: s, ha: ha}
}

func (e *lazySandboxExecutor) ExecuteTool(ctx context.Context, req harness.SandboxToolCall) (string, int, []protocol.ArtifactInfo) {
	skills := make([]protocol.BridgeRuntimeSkill, 0, len(req.Skills))
	for _, sk := range req.Skills {
		skills = append(skills, protocol.BridgeRuntimeSkill{
			Name: sk.Name, Content: sk.Content, BundleURL: sk.BundleURL,
		})
	}
	ns := e.svc.normalizeAtespace(e.ha.Atespace)
	var (
		sbTask      string
		sharedAgent bool
		execID      string
		evCh        chan protocol.BridgeEvent
		cleanup     func()
		err         error
	)
	toolTimeoutSec := resolveSandboxToolTimeoutSeconds(req.ToolName, req.ToolArgs)
	for attempt := range 2 {
		sbTask, sharedAgent = "", false
		if attempt == 0 {
			e.mu.Lock()
			candTask, candShared := e.boundTask, e.boundShared
			e.mu.Unlock()
			if candTask != "" && e.svc.isSandboxRecentlyTouched(ns, candTask) {
				if online, _, _ := e.svc.hub.IsOnline(ns, candTask); online {
					sbTask, sharedAgent = candTask, candShared
				}
			}
		}
		if sbTask == "" {
			bootStart, bootNotified := time.Now(), false
			sbTask, sharedAgent, err = e.svc.acquireLazySandbox(ctx, e.ha, req.SessionID, func(msg string) {
				bootNotified = true
				if req.OnStatus != nil {
					req.OnStatus(msg)
				}
			})
			if err != nil {
				return fmt.Sprintf("lazy sandbox unavailable: %v", err), 1, nil
			}
			if bootDur := time.Since(bootStart).Milliseconds(); req.OnPhase != nil && (bootNotified || bootDur >= 50) {
				req.OnPhase(protocol.BridgeEvent{
					Type: protocol.EventStatus, Phase: "sandbox_boot", Summary: "执行环境就绪", DurationMs: max(int64(1), bootDur),
					Meta: map[string]any{"persist": true, "start_at": bootStart.UTC().Format(time.RFC3339Nano), "sandbox_task": sbTask},
				})
			}
			e.mu.Lock()
			e.boundTask, e.boundShared = sbTask, sharedAgent
			e.mu.Unlock()
		}
		leaseGen, leaseErr := e.svc.acquireLeaseRef(ctx, ns, e.ha.Name, req.SessionID, sbTask, sharedAgent)
		if leaseErr != nil {
			err = leaseErr
			if attempt == 0 {
				e.mu.Lock()
				e.boundTask = ""
				e.mu.Unlock()
				continue
			}
			break
		}
		execID = "exec-" + strings.TrimPrefix(NewReqID(), "req-")
		evCh, cleanup, err = e.svc.hub.OpenToolExec(e.ha.Atespace, sbTask, protocol.DownlinkMessage{
			Type:           protocol.DownlinkExecTool,
			ReqID:          req.ReqID,
			ExecID:         execID,
			LogicalTask:    e.ha.Name,
			SessionID:      req.SessionID,
			ToolName:       req.ToolName,
			ToolArgs:       req.ToolArgs,
			SessionSkills:  skills,
			SessionEnv:     req.Env,
			InputArtifacts: req.InputArtifacts,
			TimeoutSeconds: toolTimeoutSec,
			LeaseGen:       leaseGen,
		})
		if err == nil {
			defer e.svc.releaseLeaseRef(ns, e.ha.Name, req.SessionID, sbTask, sharedAgent)
			break
		}
		e.svc.releaseLeaseRef(ns, e.ha.Name, req.SessionID, sbTask, sharedAgent)
		if attempt == 0 {
			e.mu.Lock()
			e.boundTask = ""
			e.mu.Unlock()
			e.svc.hub.DisconnectBridge(e.ha.Atespace, sbTask)
		}
	}
	if err != nil {
		return fmt.Sprintf("dispatch tool-exec failed: %v", err), 1, nil
	}
	defer cleanup()

	waitSec := toolTimeoutSec + 20
	timer := time.NewTimer(time.Duration(waitSec) * time.Second)
	defer timer.Stop()
	var partialOut streamOutputBuffer
	for {
		select {
		case <-ctx.Done():
			_ = e.svc.hub.DispatchAsync(e.ha.Atespace, sbTask, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: execID})
			return partialOut.FormatWithFooter(fmt.Sprintf("[tool execution canceled: %v]", ctx.Err())), 1, nil
		case <-timer.C:
			_ = e.svc.hub.DispatchAsync(e.ha.Atespace, sbTask, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: execID})
			return partialOut.FormatWithFooter(fmt.Sprintf("[tool execution timed out after %ds waiting for sandbox response]", waitSec)), 124, nil
		case ev := <-evCh:
			if ev.Type == protocol.EventToolOutput {
				if ev.Content != "" {
					partialOut.WriteString(ev.Content)
					if req.OnToolOutput != nil {
						streamKind, _ := ev.Meta["stream"].(string)
						req.OnToolOutput(defaultStr(streamKind, "stdout"), ev.Content)
					}
				}
				continue
			}
			if ev.Type != protocol.EventToolExecDone {
				continue
			}
			e.svc.touchLazySandbox(ctx, e.ha, req.SessionID, sbTask, sharedAgent)
			if isWorkspaceMutatingTool(req.ToolName) {
				e.mu.Lock()
				e.mutated = true
				e.mu.Unlock()
				if !sharedAgent {
					if ss, ok := e.svc.meta.(sessionSnapshotStore); ok {
						_ = ss.MarkSessionSnapshotDirty(ctx, e.ha.Atespace, e.ha.Name, defaultStr(req.SessionID, "default"))
					}
				} else {
					e.svc.markHarnessSnapshotDirty(ctx, ns, e.ha.Name)
				}
			}
			code := 0
			if ev.ExitCode != nil {
				code = *ev.ExitCode
			}
			return ev.Content, code, ev.Artifacts
		}
	}
}

func (s *HubService) acquireLazySandbox(ctx context.Context, ha domain.HarnessAgent, sessionID string, onStatus func(string)) (string, bool, error) {
	if s.ax == nil {
		return "", false, errUnavail("AX sandbox backend unavailable")
	}
	ns := s.normalizeAtespace(ha.Atespace)
	sid := defaultStr(sessionID, "default")
	now := time.Now().UTC()

	sessWS, isolation, snapKey := "", "", ""
	var sessSnapAt *time.Time
	sessStartupDone := false
	if scStore, ok := s.meta.(sessionConfigStore); ok {
		if sc, err := scStore.GetSessionConfig(ctx, ns, ha.Name, sid); err == nil && sc != nil {
			sessWS = strings.TrimSpace(sc.WorkspaceName)
			isolation = strings.TrimSpace(sc.SandboxIsolation)
			snapKey = strings.TrimSpace(sc.SnapshotKey)
			sessSnapAt = sc.SnapshotUpdatedAt
			sessStartupDone = sc.SandboxStartupDone
		}
	}
	hasEndUser := domain.EndUserIDFrom(ctx) != ""
	_, callerID, _ := domain.CallerIdentityFrom(ctx)
	differentPlatformUser := callerID != "" && strings.TrimSpace(ha.OwnerID) != "" && callerID != strings.TrimSpace(ha.OwnerID)
	agentWS := strings.TrimSpace(ha.WorkspaceName)
	effectiveWS := cmp.Or(sessWS, agentWS)
	sameAsAgentWS := sessWS == "" || sessWS == agentWS
	useSharedAgentSandbox := !hasEndUser && !differentPlatformUser && sameAsAgentWS && isolation != "session" && isolation != "persistent"
	if useSharedAgentSandbox {
		sbTask, err := s.acquirePersistentAgentSandbox(ctx, ns, ha, sid, effectiveWS, snapKey, sessSnapAt, now, onStatus)
		return sbTask, true, err
	}
	persistentSession := isolation == "persistent" || (!hasEndUser && !differentPlatformUser && isolation != "session" && sessWS != "")
	sbTask, err := s.acquireEphemeralSessionSandbox(ctx, ns, ha, sid, effectiveWS, snapKey, sessStartupDone, persistentSession, now, onStatus)
	return sbTask, false, err
}

func (s *HubService) acquirePersistentAgentSandbox(ctx context.Context, ns string, ha domain.HarnessAgent, sid, wsName, snapKey string, sessSnapAt *time.Time, now time.Time, onStatus func(string)) (string, error) {
	unlock := s.lazyAcquireLocks.Lock("agent:" + ns + ":" + ha.Name)
	defer unlock()

	ls, hasStore := s.lazySandboxStore()
	sbTask := strings.TrimSpace(ha.SandboxTaskName)
	sbState := strings.TrimSpace(ha.SandboxState)
	startupDone := ha.SandboxStartupDone
	recoveryState := strings.TrimSpace(ha.SandboxRecoveryState)
	recoveryErr := strings.TrimSpace(ha.SandboxRecoveryError)
	agentSnapKey, agentSnapAt := strings.TrimSpace(ha.SnapshotKey), ha.SnapshotUpdatedAt
	if hasStore {
		if fresh, err := ls.GetHarnessAgent(ctx, ns, ha.Name); err == nil && fresh != nil {
			sbTask = strings.TrimSpace(fresh.SandboxTaskName)
			sbState = strings.TrimSpace(fresh.SandboxState)
			startupDone = fresh.SandboxStartupDone
			recoveryState = strings.TrimSpace(fresh.SandboxRecoveryState)
			recoveryErr = strings.TrimSpace(fresh.SandboxRecoveryError)
			agentSnapKey, agentSnapAt = strings.TrimSpace(fresh.SnapshotKey), fresh.SnapshotUpdatedAt
		}
	}
	restoreKey, restoreSID := pickSharedRestoreSnapshot(sid, snapKey, sessSnapAt, agentSnapKey, agentSnapAt)
	if recoveryState == "recovery_required" {
		return "", errUnavail("工作区存在未保存的脏数据，已阻止在不一致环境中执行: %s", defaultStr(recoveryErr, "recovery_required"))
	}
	if recoveryState == "restore_failed" && (strings.TrimSpace(restoreKey) == "" || s.store == nil) {
		return "", errUnavail("上次工作区快照恢复失败，无法确认数据一致: %s", defaultStr(recoveryErr, "restore_failed"))
	}
	if sbTask != "" && sbState != "suspending" {
		if online, _, _ := s.hub.IsOnline(ns, sbTask); online {
			if verr := s.verifySandboxRecoveryReady(ctx, ns, ha, sid, sbTask, wsName, restoreKey, restoreSID, recoveryState, recoveryErr, true, startupDone, onStatus); verr != nil {
				s.rollbackUnrestoredSandbox(ctx, ns, ha.Name, sid, sbTask, true, false)
				return "", verr
			}
			if hasStore {
				_ = ls.UpdateHarnessSandboxState(ctx, ns, ha.Name, sbTask, "running", &now)
			}
			s.markSandboxTouched(ns, sbTask)
			return sbTask, nil
		}
		if err := s.CheckTaskQuota(ctx, ns); err != nil {
			return "", err
		}
		if onStatus != nil {
			onStatus("正在按需唤醒执行环境…")
		}
		if _, err := s.ax.ResumeTask(ctx, ns, sbTask); err == nil {
			if err := s.waitSandboxReady(ctx, ns, sbTask); err == nil {
				if hasStore {
					_ = ls.UpdateHarnessSandboxState(ctx, ns, ha.Name, sbTask, "running", &now)
					s.invalidateHarnessAgentCache(ctx, ns, ha.Name)
				}
				s.markSandboxTouched(ns, sbTask)
				resumeSnap := pick(recoveryState == "restore_failed", restoreKey, "")
				resumeSID := pick(recoveryState == "restore_failed", restoreSID, "")
				if rerr := s.restoreSnapshotAndRunStartup(ctx, ns, ha, sid, sbTask, wsName, resumeSnap, resumeSID, true, startupDone, onStatus); rerr != nil {
					s.rollbackUnrestoredSandbox(ctx, ns, ha.Name, sid, sbTask, true, false)
					return "", rerr
				}
				return sbTask, nil
			}
		}
	}
	if wsName == "" && s.matchesWarmPoolSpec(ha) {
		if warmTask := s.popWarmSandbox(ctx, ns); warmTask != "" {
			if hasStore {
				_ = ls.UpdateHarnessSandboxState(ctx, ns, ha.Name, warmTask, "running", &now)
				s.invalidateHarnessAgentCache(ctx, ns, ha.Name)
			}
			s.markSandboxTouched(ns, warmTask)
			if rerr := s.restoreSnapshotAndRunStartup(ctx, ns, ha, sid, warmTask, wsName, restoreKey, restoreSID, true, false, onStatus); rerr != nil {
				s.rollbackUnrestoredSandbox(ctx, ns, ha.Name, sid, warmTask, true, true)
				return "", rerr
			}
			return warmTask, nil
		}
	}
	if err := s.CheckTaskQuota(ctx, ns); err != nil {
		return "", err
	}
	if onStatus != nil {
		onStatus("正在按需准备执行环境…")
	}
	sum := sha256.Sum256([]byte(ns + ":" + ha.Name))
	sbTask = fmt.Sprintf("sb-%s-%s", sanitizeSlug(ha.Name, 28), hex.EncodeToString(sum[:4]))
	if hasStore {
		_ = ls.UpdateHarnessSandboxState(ctx, ns, ha.Name, sbTask, "starting", &now)
	}
	if err := s.provisionToolExecTask(ctx, ns, sbTask, ha.GatewayName, wsName, ha.CPU, ha.Memory, ha.Image); err != nil {
		if hasStore {
			_ = ls.UpdateHarnessSandboxState(ctx, ns, ha.Name, "", "none", nil)
			s.invalidateHarnessAgentCache(ctx, ns, ha.Name)
		}
		return "", err
	}
	if hasStore {
		_ = ls.UpdateHarnessSandboxState(ctx, ns, ha.Name, sbTask, "running", &now)
		s.invalidateHarnessAgentCache(ctx, ns, ha.Name)
	}
	s.markSandboxTouched(ns, sbTask)
	if rerr := s.restoreSnapshotAndRunStartup(ctx, ns, ha, sid, sbTask, wsName, restoreKey, restoreSID, true, false, onStatus); rerr != nil {
		s.rollbackUnrestoredSandbox(ctx, ns, ha.Name, sid, sbTask, true, true)
		return "", rerr
	}
	return sbTask, nil
}

func (s *HubService) acquireEphemeralSessionSandbox(ctx context.Context, ns string, ha domain.HarnessAgent, sid, wsName, snapKey string, startupDone, persistent bool, now time.Time, onStatus func(string)) (string, error) {
	unlock := s.lazyAcquireLocks.Lock("sess:" + ns + ":" + ha.Name + ":" + sid)
	defer unlock()

	ls, hasStore := s.lazySandboxStore()
	recoveryState, recoveryErr := "", ""
	snapshotDirty := false
	if scStore, ok := s.meta.(sessionConfigStore); ok {
		if sc, err := scStore.GetSessionConfig(ctx, ns, ha.Name, sid); err == nil && sc != nil {
			if k := strings.TrimSpace(sc.SnapshotKey); k != "" {
				snapKey = k
			}
			startupDone = sc.SandboxStartupDone
			snapshotDirty = sc.SnapshotDirty
			recoveryState = strings.TrimSpace(sc.SandboxRecoveryState)
			recoveryErr = strings.TrimSpace(sc.SandboxRecoveryError)
		}
	}
	if recoveryState == "recovery_required" {
		return "", errUnavail("工作区存在未保存的脏数据，已阻止在不一致环境中执行: %s", defaultStr(recoveryErr, "recovery_required"))
	}
	if recoveryState == "restore_failed" && (strings.TrimSpace(snapKey) == "" || s.store == nil) {
		return "", errUnavail("上次工作区快照恢复失败，无法确认数据一致: %s", defaultStr(recoveryErr, "restore_failed"))
	}
	sbTask := ""
	if hasStore {
		sbTask, _ = ls.GetSessionSandbox(ctx, ns, ha.Name, sid)
	}
	if sbTask != "" {
		if online, _, _ := s.hub.IsOnline(ns, sbTask); online {
			if verr := s.verifySandboxRecoveryReady(ctx, ns, ha, sid, sbTask, wsName, snapKey, sid, recoveryState, recoveryErr, false, startupDone, onStatus); verr != nil {
				s.rollbackUnrestoredSandbox(ctx, ns, ha.Name, sid, sbTask, false, !persistent)
				return "", verr
			}
			if !hasStore {
				s.markSandboxTouched(ns, sbTask)
				return sbTask, nil
			}
			if renewed, err := ls.RenewSessionSandbox(ctx, ns, ha.Name, sid, sbTask, now); err == nil && renewed {
				s.markSandboxTouched(ns, sbTask)
				return sbTask, nil
			}
			// If sandbox_task_name still points to sbTask, the reaper is actively saving/suspending it.
			if curTask, _ := ls.GetSessionSandbox(ctx, ns, ha.Name, sid); curTask == sbTask {
				return "", errUnavail("会话执行环境正在保存快照并休眠，请稍后重试")
			}
			sbTask = ""
		}
		if sbTask != "" {
			if err := s.CheckTaskQuota(ctx, ns); err != nil {
				return "", err
			}
			if onStatus != nil {
				onStatus("正在按需唤醒执行环境…")
			}
			if _, err := s.ax.ResumeTask(ctx, ns, sbTask); err == nil {
				if err := s.waitSandboxReady(ctx, ns, sbTask); err == nil {
					if !hasStore {
						s.markSandboxTouched(ns, sbTask)
						return sbTask, nil
					}
					if renewed, rerr := ls.RenewSessionSandbox(ctx, ns, ha.Name, sid, sbTask, now); rerr == nil && renewed {
						s.markSandboxTouched(ns, sbTask)
						resumeSnap := pick(recoveryState == "restore_failed", snapKey, "")
						resumeSID := pick(recoveryState == "restore_failed", sid, "")
						if serr := s.restoreSnapshotAndRunStartup(ctx, ns, ha, sid, sbTask, wsName, resumeSnap, resumeSID, false, startupDone, onStatus); serr != nil {
							s.rollbackUnrestoredSandbox(ctx, ns, ha.Name, sid, sbTask, false, !persistent)
							return "", serr
						}
						return sbTask, nil
					}
					if curTask, _ := ls.GetSessionSandbox(ctx, ns, ha.Name, sid); curTask == sbTask {
						return "", errUnavail("会话执行环境正在保存快照并休眠，请稍后重试")
					}
				}
			}
			if snapshotDirty && recoveryState == "save_failed" && s.store != nil {
				msg := fmt.Sprintf("dirty sandbox %s could not be resumed after save_failed", sbTask)
				s.setSandboxRecoveryState(ctx, ns, ha.Name, sid, "recovery_required", msg, false)
				return "", errUnavail("工作区存在未保存的脏数据，已阻止在不一致环境中执行: %s", msg)
			}
		}
	}
	// Try M3 pre-warmed clean sandbox pool when no custom workspace is bound and specs match.
	if wsName == "" && s.matchesWarmPoolSpec(ha) {
		if warmTask := s.popWarmSandbox(ctx, ns); warmTask != "" {
			if hasStore {
				if err := ls.UpdateSessionSandbox(ctx, ns, ha.Name, sid, warmTask, &now); err != nil {
					s.hub.DisconnectBridge(ns, warmTask)
					_ = s.ax.DeleteTask(ctx, ns, warmTask)
					return "", errUp(err)
				}
			}
			s.markSandboxTouched(ns, warmTask)
			if rerr := s.restoreSnapshotAndRunStartup(ctx, ns, ha, sid, warmTask, wsName, snapKey, sid, false, false, onStatus); rerr != nil {
				s.rollbackUnrestoredSandbox(ctx, ns, ha.Name, sid, warmTask, false, true)
				return "", rerr
			}
			return warmTask, nil
		}
	}
	if err := s.CheckTaskQuota(ctx, ns); err != nil {
		return "", err
	}
	if onStatus != nil {
		onStatus("正在按需准备执行环境…")
	}
	h, _ := randomHexBytes(6)
	sbTask = pick(persistent, "sbp-", "sbe-") + h
	if err := s.provisionToolExecTask(ctx, ns, sbTask, ha.GatewayName, wsName, ha.CPU, ha.Memory, ha.Image); err != nil {
		return "", err
	}
	if hasStore {
		if err := ls.UpdateSessionSandbox(ctx, ns, ha.Name, sid, sbTask, &now); err != nil {
			s.hub.DisconnectBridge(ns, sbTask)
			_ = s.ax.DeleteTask(ctx, ns, sbTask)
			return "", errUp(err)
		}
	}
	s.markSandboxTouched(ns, sbTask)
	if rerr := s.restoreSnapshotAndRunStartup(ctx, ns, ha, sid, sbTask, wsName, snapKey, sid, false, false, onStatus); rerr != nil {
		s.rollbackUnrestoredSandbox(ctx, ns, ha.Name, sid, sbTask, false, true)
		return "", rerr
	}
	return sbTask, nil
}
