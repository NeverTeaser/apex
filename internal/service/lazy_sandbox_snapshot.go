package service

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	sessionSnapshotPrefix        = "_session_snapshots/"
	sharedAgentSnapshotSessionID = "__shared_agent__"
	MaxSessionSnapshotBytes      = 256 << 20
)

type sessionSnapshotStore interface {
	MarkSessionSnapshotDirty(ctx context.Context, atespace, taskName, sessionID string) error
	SaveSessionSnapshotMeta(ctx context.Context, atespace, taskName, sessionID, key string, size int64, sha string, updatedAt time.Time) error
}

// SessionSnapshotObjectKey returns the deterministic MinIO object key for a session workspace snapshot.
func SessionSnapshotObjectKey(atespace, taskName, sessionID string) string {
	ns := defaultStr(strings.TrimSpace(atespace), "default")
	sid := defaultStr(strings.TrimSpace(sessionID), "default")
	sum := sha256.Sum256([]byte(ns + "/" + taskName + "/" + sid))
	return path.Join(sessionSnapshotPrefix, sanitizeSlug(ns, 32), sanitizeSlug(taskName, 40), hex.EncodeToString(sum[:12])+".tar.gz")
}

func (s *HubService) sessionSnapshotSignature(op, ns, taskName, sid, exp string) string {
	payload := strings.Join([]string{op, ns, taskName, sid, exp}, "|")
	return hmacHex32(s.controlPlaneSigningKey("session-snapshot"), payload)
}

func (s *HubService) SignedSessionSnapshotURL(op, atespace, taskName, sessionID string, ttl time.Duration) string {
	ns := s.normalizeAtespace(atespace)
	sid := defaultStr(strings.TrimSpace(sessionID), "default")
	exp := strconv.FormatInt(time.Now().UTC().Add(cmp.Or(ttl, 5*time.Minute)).Unix(), 10)
	sig := s.sessionSnapshotSignature(op, ns, taskName, sid, exp)
	q := url.Values{}
	q.Set("atespace", ns)
	q.Set("task", taskName)
	q.Set("session_id", sid)
	q.Set("exp", exp)
	q.Set("sig", sig)
	return fmt.Sprintf("%s/internal/bridge/session-snapshot?%s", s.cfg.BridgeBaseURL(), q.Encode())
}

func (s *HubService) VerifySessionSnapshotSignature(op, atespace, taskName, sessionID, expRaw, sig string) bool {
	ns := s.normalizeAtespace(atespace)
	sid := defaultStr(strings.TrimSpace(sessionID), "default")
	expUnix, err := strconv.ParseInt(strings.TrimSpace(expRaw), 10, 64)
	if err != nil || time.Now().UTC().Unix() > expUnix || strings.TrimSpace(sig) == "" {
		return false
	}
	expected := s.sessionSnapshotSignature(op, ns, strings.TrimSpace(taskName), sid, strings.TrimSpace(expRaw))
	return hmac.Equal([]byte(expected), []byte(strings.TrimSpace(sig)))
}

func (s *HubService) signedSnapshotToolArgs(op, ns, taskName, sid string) string {
	raw, _ := json.Marshal(map[string]string{"url": s.SignedSessionSnapshotURL(op, ns, taskName, sid, 5*time.Minute)})
	return string(raw)
}

// PutSessionSnapshot stores an uploaded gzip snapshot archive in MinIO and updates session metadata in PostgreSQL.
func (s *HubService) PutSessionSnapshot(ctx context.Context, atespace, taskName, sessionID string, data []byte) (domain.SessionSnapshotResult, error) {
	if s.store == nil {
		return domain.SessionSnapshotResult{}, errUnavail("MinIO 对象存储未启用，无法保存会话快照")
	}
	if len(data) == 0 {
		return domain.SessionSnapshotResult{}, errInvalid("empty snapshot payload")
	}
	if len(data) > MaxSessionSnapshotBytes {
		return domain.SessionSnapshotResult{}, errInvalid("snapshot exceeds 256 MiB limit")
	}
	ns := s.normalizeAtespace(atespace)
	sid := defaultStr(strings.TrimSpace(sessionID), "default")
	key := SessionSnapshotObjectKey(ns, taskName, sid)
	sum := sha256.Sum256(data)
	shaHex := hex.EncodeToString(sum[:])
	now := time.Now().UTC()
	if err := s.store.PutObject(ctx, key, "application/gzip", data); err != nil {
		return domain.SessionSnapshotResult{}, errUp(err)
	}
	if sid == sharedAgentSnapshotSessionID {
		if hs, ok := s.meta.(harnessSnapshotStore); ok {
			if err := hs.SaveHarnessSnapshotMeta(ctx, ns, taskName, key, now); err != nil {
				return domain.SessionSnapshotResult{}, errUp(err)
			}
			s.invalidateHarnessAgentCache(ctx, ns, taskName)
		}
	} else if ss, ok := s.meta.(sessionSnapshotStore); ok {
		if err := ss.SaveSessionSnapshotMeta(ctx, ns, taskName, sid, key, int64(len(data)), shaHex, now); err != nil {
			return domain.SessionSnapshotResult{}, errUp(err)
		}
	}
	return domain.SessionSnapshotResult{
		Saved:       true,
		SnapshotKey: key,
		Size:        int64(len(data)),
		SHA256:      shaHex,
		UpdatedAt:   &now,
	}, nil
}

// GetSessionSnapshot loads the persisted tar.gz snapshot archive for a session from MinIO.
func (s *HubService) GetSessionSnapshot(ctx context.Context, atespace, taskName, sessionID string) ([]byte, string, error) {
	if s.store == nil {
		return nil, "", errNotFound("snapshot store unavailable")
	}
	ns := s.normalizeAtespace(atespace)
	sid := defaultStr(strings.TrimSpace(sessionID), "default")
	key := SessionSnapshotObjectKey(ns, taskName, sid)
	if sid == sharedAgentSnapshotSessionID {
		if ls, ok := s.lazySandboxStore(); ok {
			if ha, err := ls.GetHarnessAgent(ctx, ns, taskName); err == nil && ha != nil && strings.TrimSpace(ha.SnapshotKey) != "" {
				key = strings.TrimSpace(ha.SnapshotKey)
			}
		}
	} else if scStore, ok := s.meta.(sessionConfigStore); ok {
		if cfg, err := scStore.GetSessionConfig(ctx, ns, taskName, sid); err == nil && cfg != nil && strings.TrimSpace(cfg.SnapshotKey) != "" {
			key = strings.TrimSpace(cfg.SnapshotKey)
		}
	}
	data, _, err := s.store.GetObject(ctx, key)
	if err != nil {
		if isNotFoundError(err) || strings.Contains(strings.ToLower(err.Error()), "nosuchkey") {
			return nil, "", errNotFound("session snapshot not found")
		}
		return nil, "", errUp(err)
	}
	return data, key, nil
}

func (s *HubService) deleteSessionSnapshotObject(ctx context.Context, atespace, taskName, sessionID string) {
	if s.store == nil {
		return
	}
	ns := s.normalizeAtespace(atespace)
	sid := defaultStr(strings.TrimSpace(sessionID), "default")
	_ = s.store.DeleteObject(ctx, SessionSnapshotObjectKey(ns, taskName, sid))
}

func (s *HubService) dispatchInternalToolExec(ctx context.Context, ns, sbTask, logicalTask, sid, toolName, toolArgs string, env map[string]string, timeoutSec int) (string, int, error) {
	return s.dispatchInternalToolExecWithLease(ctx, ns, sbTask, logicalTask, sid, toolName, toolArgs, env, timeoutSec, 0)
}

func (s *HubService) dispatchInternalToolExecWithLease(ctx context.Context, ns, sbTask, logicalTask, sid, toolName, toolArgs string, env map[string]string, timeoutSec int, leaseGen int64) (string, int, error) {
	execID := "int-" + strings.TrimPrefix(NewReqID(), "req-")
	evCh, cleanup, err := s.hub.OpenToolExec(ns, sbTask, protocol.DownlinkMessage{
		Type:           protocol.DownlinkExecTool,
		ReqID:          execID,
		ExecID:         execID,
		LogicalTask:    logicalTask,
		SessionID:      sid,
		ToolName:       toolName,
		ToolArgs:       toolArgs,
		SessionEnv:     env,
		TimeoutSeconds: cmp.Or(timeoutSec, 45),
		LeaseGen:       leaseGen,
	})
	if err != nil {
		return "", 1, err
	}
	defer cleanup()
	timer := time.NewTimer(time.Duration(cmp.Or(timeoutSec, 45)+10) * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = s.hub.DispatchAsync(ns, sbTask, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: execID})
			return "", 1, ctx.Err()
		case <-timer.C:
			_ = s.hub.DispatchAsync(ns, sbTask, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: execID})
			return "", 1, fmt.Errorf("internal tool %s timed out", toolName)
		case ev := <-evCh:
			if ev.Type != protocol.EventToolExecDone {
				continue
			}
			code := 0
			if ev.ExitCode != nil {
				code = *ev.ExitCode
			}
			return ev.Content, code, nil
		}
	}
}

func (s *HubService) restoreSnapshotAndRunStartup(ctx context.Context, ns string, ha domain.HarnessAgent, sid, sbTask, wsName, snapKey, snapSID string, sharedAgent, startupDone bool, onStatus func(string)) error {
	if snapKey != "" && s.store != nil {
		if onStatus != nil {
			onStatus("正在恢复会话工作区快照…")
		}
		sourceSID := cmp.Or(strings.TrimSpace(snapSID), sid)
		rctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		out, code, err := s.dispatchInternalToolExec(rctx, ns, sbTask, ha.Name, sid, builtin.InternalToolSnapshotRestore, s.signedSnapshotToolArgs("get", ns, ha.Name, sourceSID), nil, 40)
		cancel()
		if err != nil || code != 0 {
			detail := fmt.Sprintf("restore session snapshot failed (code=%d): %v %s", code, err, strings.TrimSpace(out))
			s.log.Warn("restore session snapshot failed", "atespace", ns, "task", ha.Name, "session_id", sid, "code", code, "err", err, "out", out)
			s.setSandboxRecoveryState(ctx, ns, ha.Name, sid, "restore_failed", detail, sharedAgent)
			return errUp(fmt.Errorf("工作区快照恢复失败，已中止在不一致环境中继续执行: %s", strings.TrimSpace(detail)))
		}
		s.setSandboxRecoveryState(ctx, ns, ha.Name, sid, "", "", sharedAgent)
	}
	if wsName != "" && !startupDone {
		if rec, err := s.findUserWorkspaceRecord(ctx, ns, wsName); err == nil && rec != nil {
			startupOK := true
			if script := strings.TrimSpace(rec.StartupScript); script != "" {
				if onStatus != nil {
					onStatus("正在执行环境启动脚本…")
				}
				payload, _ := json.Marshal(map[string]any{"script": script, "timeout_seconds": 60})
				sctx, cancel := context.WithTimeout(ctx, 70*time.Second)
				out, code, serr := s.dispatchInternalToolExec(sctx, ns, sbTask, ha.Name, sid, builtin.InternalToolRunStartup, string(payload), ha.Env, 65)
				cancel()
				if serr != nil || code != 0 {
					startupOK = false
					s.log.Warn("workspace startup_script failed", "atespace", ns, "workspace", wsName, "session_id", sid, "code", code, "err", serr, "out", out)
				}
			}
			s.syncWorkspaceMountsToSandbox(ctx, ns, ha.Name, sid, sbTask, rec.Mounts)
			if startupOK {
				s.markSandboxStartupDone(ctx, ns, ha.Name, sid, sbTask, sharedAgent, true)
			}
		}
	}
	return nil
}

func (s *HubService) saveLeaseSnapshotBestEffort(ctx context.Context, lease domain.SessionSandboxLease) bool {
	if s.store == nil || !lease.SnapshotDirty {
		return true
	}
	if online, _, _ := s.hub.IsOnline(lease.Atespace, lease.SandboxTaskName); !online {
		msg := fmt.Sprintf("dirty sandbox %s went offline before workspace snapshot could be saved", lease.SandboxTaskName)
		s.log.Warn("dirty sandbox offline; blocking normal deletion and marking recovery_required", "atespace", lease.Atespace, "task", lease.TaskName, "session_id", lease.SessionID, "sandbox", lease.SandboxTaskName)
		s.setSandboxRecoveryState(ctx, lease.Atespace, lease.TaskName, lease.SessionID, "recovery_required", msg, false)
		return false
	}
	sctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	out, code, err := s.dispatchInternalToolExecWithLease(sctx, lease.Atespace, lease.SandboxTaskName, lease.TaskName, lease.SessionID, builtin.InternalToolSnapshotSave, s.signedSnapshotToolArgs("put", lease.Atespace, lease.TaskName, lease.SessionID), nil, 30, max(lease.SandboxLeaseGen+1, int64(1)))
	if err != nil || code != 0 {
		msg := fmt.Sprintf("save idle session snapshot failed (code=%d): %v %s", code, err, strings.TrimSpace(out))
		s.log.Warn("save idle session snapshot failed; deferring sandbox deletion", "atespace", lease.Atespace, "task", lease.TaskName, "session_id", lease.SessionID, "sandbox", lease.SandboxTaskName, "code", code, "err", err, "out", out)
		s.setSandboxRecoveryState(ctx, lease.Atespace, lease.TaskName, lease.SessionID, "save_failed", msg, false)
		return false
	}
	s.setSandboxRecoveryState(ctx, lease.Atespace, lease.TaskName, lease.SessionID, "", "", false)
	return true
}

// SaveSessionSnapshotNow snapshots a session's running sandbox workspace to MinIO and optionally releases the sandbox pod.
func (s *HubService) SaveSessionSnapshotNow(ctx context.Context, atespace, taskName, sessionID string, suspendAfter bool) (domain.SessionSnapshotResult, error) {
	return withTask(ctx, s, atespace, taskName, false, func(ns string) (domain.SessionSnapshotResult, error) {
		if s.store == nil {
			return domain.SessionSnapshotResult{}, errUnavail("MinIO 对象存储未启用，无法保存会话快照")
		}
		_, mappedSID, err := MapEndUserSessionID(ctx, defaultStr(sessionID, "default"))
		if err != nil {
			return domain.SessionSnapshotResult{}, err
		}
		sbTask, isSessionLease := s.resolveActiveSandboxForSession(ctx, ns, taskName, mappedSID)
		if sbTask == "" {
			if scStore, ok := s.meta.(sessionConfigStore); ok {
				if cfg, gerr := scStore.GetSessionConfig(ctx, ns, taskName, mappedSID); gerr == nil && cfg != nil && cfg.SnapshotKey != "" {
					return domain.SessionSnapshotResult{
						Saved: false, Suspended: true, SnapshotKey: cfg.SnapshotKey,
						Size: cfg.SnapshotSize, SHA256: cfg.SnapshotSHA256, UpdatedAt: cfg.SnapshotUpdatedAt,
						Message: "沙箱当前已休眠，已有最新工作区快照",
					}, nil
				}
			}
			return domain.SessionSnapshotResult{Saved: false, Message: "当前会话尚未启动沙箱，无需快照"}, nil
		}
		if online, _, _ := s.hub.IsOnline(ns, sbTask); !online {
			return domain.SessionSnapshotResult{Saved: false, Suspended: true, Message: "沙箱当前离线或已休眠"}, nil
		}
		out, code, derr := s.dispatchInternalToolExec(ctx, ns, sbTask, taskName, mappedSID, builtin.InternalToolSnapshotSave, s.signedSnapshotToolArgs("put", ns, taskName, mappedSID), nil, 45)
		if derr != nil {
			return domain.SessionSnapshotResult{}, errUp(fmt.Errorf("snapshot save failed (code=%d): %w %s", code, derr, out))
		}
		if code != 0 {
			return domain.SessionSnapshotResult{}, errUp(fmt.Errorf("snapshot save failed (code=%d): %s", code, out))
		}
		var parsed struct {
			Size      int64  `json:"size"`
			SHA256    string `json:"sha256"`
			FileCount int    `json:"file_count"`
		}
		_ = json.Unmarshal([]byte(out), &parsed)
		now := time.Now().UTC()
		res := domain.SessionSnapshotResult{
			Saved:       true,
			SnapshotKey: SessionSnapshotObjectKey(ns, taskName, mappedSID),
			Size:        parsed.Size,
			SHA256:      parsed.SHA256,
			FileCount:   parsed.FileCount,
			UpdatedAt:   &now,
			Message:     "会话工作区快照已保存",
		}
		if suspendAfter && s.ax != nil {
			persistentLease := isSessionLease && s.isSessionSandboxPersistent(ctx, ns, taskName, mappedSID)
			if isSessionLease && !persistentLease {
				s.hub.DisconnectBridge(ns, sbTask)
				_ = s.ax.DeleteTask(ctx, ns, sbTask)
				if ls, ok := s.lazySandboxStore(); ok {
					_ = ls.UpdateSessionSandbox(ctx, ns, taskName, mappedSID, "", nil)
				}
				res.Suspended = true
				res.Message = "快照已保存并释放沙箱算力，下次唤醒自动还原"
			} else if _, serr := s.ax.SuspendTask(ctx, ns, sbTask); serr == nil || isNotFoundError(serr) {
				s.hub.DisconnectBridge(ns, sbTask)
				if ls, ok := s.lazySandboxStore(); ok {
					if persistentLease {
						if isNotFoundError(serr) {
							_ = ls.UpdateSessionSandbox(ctx, ns, taskName, mappedSID, "", nil)
						}
					} else {
						_ = ls.UpdateHarnessSandboxState(ctx, ns, taskName, sbTask, "suspended", &now)
						s.invalidateHarnessAgentCache(ctx, ns, taskName)
					}
				}
				res.Suspended = true
				res.Message = "快照已保存并休眠沙箱，已安装环境保持不变"
			}
		}
		return res, nil
	})
}

func (s *HubService) isSessionSandboxPersistent(ctx context.Context, ns, taskName, sid string) bool {
	if scStore, ok := s.meta.(sessionConfigStore); ok {
		if sc, err := scStore.GetSessionConfig(ctx, ns, taskName, sid); err == nil && sc != nil {
			iso := strings.ToLower(strings.TrimSpace(sc.SandboxIsolation))
			return iso == "persistent" || iso == "shared"
		}
	}
	return false
}

func (s *HubService) reapIdleSessionLease(ctx context.Context, ls lazySandboxStore, l domain.SessionSandboxLease, cutoff time.Time) (suspended, deleted int) {
	if l.SandboxActiveJobs > 0 || s.hub.HasActiveRun(l.Atespace, l.SandboxTaskName) {
		return 0, 0
	}
	finStore, hasFin := s.meta.(sessionSuspendFinalizeStore)
	restoreSuspending := func() {
		if hasFin {
			_ = finStore.RestoreSuspendingSessionSandbox(context.WithoutCancel(ctx), l.Atespace, l.TaskName, l.SessionID, l.SandboxTaskName)
		}
	}
	iso := strings.ToLower(strings.TrimSpace(l.SandboxIsolation))
	if iso == "persistent" || iso == "shared" {
		if online, _, _ := s.hub.IsOnline(l.Atespace, l.SandboxTaskName); !online {
			return 0, 0
		}
		if !s.claimPersistentSessionSandbox(ctx, l.Atespace, l.TaskName, l.SessionID, l.SandboxTaskName, cutoff) {
			return 0, 0
		}
		if s.hub.HasActiveRun(l.Atespace, l.SandboxTaskName) {
			restoreSuspending()
			return 0, 0
		}
		if !s.saveLeaseSnapshotBestEffort(ctx, l) {
			restoreSuspending()
			return 0, 0
		}
		if _, serr := s.ax.SuspendTask(ctx, l.Atespace, l.SandboxTaskName); serr == nil || isNotFoundError(serr) {
			s.hub.DisconnectBridge(l.Atespace, l.SandboxTaskName)
			if hasFin {
				_ = finStore.FinalizeIdleSessionSandbox(context.WithoutCancel(ctx), l.Atespace, l.TaskName, l.SessionID, l.SandboxTaskName, isNotFoundError(serr))
			} else if isNotFoundError(serr) {
				_ = ls.UpdateSessionSandbox(ctx, l.Atespace, l.TaskName, l.SessionID, "", nil)
			}
			return 1, 0
		}
		restoreSuspending()
		return 0, 0
	}
	if l.SnapshotDirty && s.store != nil {
		if online, _, _ := s.hub.IsOnline(l.Atespace, l.SandboxTaskName); !online {
			msg := fmt.Sprintf("dirty sandbox %s went offline before workspace snapshot could be saved", l.SandboxTaskName)
			s.log.Warn("dirty sandbox offline; blocking normal deletion and marking recovery_required", "atespace", l.Atespace, "task", l.TaskName, "session_id", l.SessionID, "sandbox", l.SandboxTaskName)
			s.setSandboxRecoveryState(ctx, l.Atespace, l.TaskName, l.SessionID, "recovery_required", msg, false)
			return 0, 0
		}
	}
	claimed, cerr := ls.ClaimIdleSessionSandbox(ctx, l.Atespace, l.TaskName, l.SessionID, l.SandboxTaskName, cutoff)
	if cerr != nil || !claimed {
		return 0, 0
	}
	if s.hub.HasActiveRun(l.Atespace, l.SandboxTaskName) {
		restoreSuspending()
		return 0, 0
	}
	if !s.saveLeaseSnapshotBestEffort(ctx, l) {
		restoreSuspending()
		return 0, 0
	}
	s.hub.DisconnectBridge(l.Atespace, l.SandboxTaskName)
	if derr := s.ax.DeleteTask(ctx, l.Atespace, l.SandboxTaskName); derr == nil || isNotFoundError(derr) {
		if hasFin {
			_ = finStore.FinalizeIdleSessionSandbox(context.WithoutCancel(ctx), l.Atespace, l.TaskName, l.SessionID, l.SandboxTaskName, true)
		} else {
			_ = ls.UpdateSessionSandbox(context.WithoutCancel(ctx), l.Atespace, l.TaskName, l.SessionID, "", nil)
		}
		return 0, 1
	}
	restoreSuspending()
	return 0, 0
}

func (s *HubService) resolveActiveSandboxForSession(ctx context.Context, ns, taskName, mappedSID string) (sbTask string, isSessionLease bool) {
	if ls, ok := s.lazySandboxStore(); ok {
		if sb, err := ls.GetSessionSandbox(ctx, ns, taskName, mappedSID); err == nil && sb != "" {
			return sb, true
		}
		if ha, err := ls.GetHarnessAgent(ctx, ns, taskName); err == nil && ha != nil && ha.SandboxTaskName != "" {
			return ha.SandboxTaskName, false
		}
	}
	if online, _, _ := s.hub.IsOnline(ns, taskName); online {
		return taskName, false
	}
	return "", false
}

// ApplyInvokeSessionBindings binds optional per-invoke workspace_name / env_profile_ids onto a session
// so callers can dynamically combine Agent x Environment at Session start (4-entity model).
func (s *HubService) ApplyInvokeSessionBindings(ctx context.Context, ns, taskName, mappedSID, workspaceName string, envProfileIDs []string) error {
	ws := strings.TrimSpace(workspaceName)
	profs := dedupeTrimStrings(envProfileIDs)
	if ws == "" && len(profs) == 0 {
		return nil
	}
	scStore, ok := s.meta.(sessionConfigStore)
	if !ok {
		return nil
	}
	prev, _ := scStore.GetSessionConfig(ctx, ns, taskName, mappedSID)
	next := domain.SessionConfig{SandboxIsolation: "shared"}
	if prev != nil {
		next = *prev
	}
	changed := false
	if ws != "" && next.WorkspaceName == "" {
		next.WorkspaceName = ws
		changed = true
	}
	if len(profs) > 0 && len(next.EnvProfileIDs) == 0 {
		next.EnvProfileIDs = profs
		changed = true
	}
	if !changed {
		return nil
	}
	norm, err := s.validateAndNormalizeSessionConfig(ctx, ns, taskName, next, prev)
	if err != nil {
		return err
	}
	return errUp(scStore.UpsertSessionConfig(ctx, ns, taskName, mappedSID, norm))
}
