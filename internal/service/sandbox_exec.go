package service

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	maxSandboxExecInputs  = 32
	maxSandboxExecOutputs = 32
)

func (s *HubService) checkSandboxExecScopes(ctx context.Context, hasStorage, readOnly bool) error {
	p, ok := domain.AuthPrincipalFrom(ctx)
	if !ok || p.AuthType != "api_key" {
		return nil
	}
	if domain.PrincipalHasScope(p, "*") || domain.PrincipalHasScope(p, "manage") {
		return nil
	}
	hasSandboxExec := domain.PrincipalHasScope(p, "sandbox:exec")
	hasInvoke := domain.PrincipalHasScope(p, "invoke")
	if !hasSandboxExec && hasInvoke && !domain.PrincipalAllowsAllAgents(p) {
		return errForbid("受限于指定 Agent 的 API Key 无权直接调用通用沙箱执行")
	}
	if hasStorage && !readOnly && !domain.PrincipalHasScope(p, "files:write") && !hasInvoke {
		return errForbid("读写模式持久化存储需要 files:write 权限")
	}
	return nil
}

func normalizeMountPaths(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		clean, err := normalizeStorageRelPath(item)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, clean) {
			out = append(out, clean)
		}
	}
	return out, nil
}

func (s *HubService) ExecSandbox(ctx context.Context, atespace string, req domain.SandboxExecRequest) (domain.SandboxExecution, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (domain.SandboxExecution, error) {
		if len(req.Command) == 0 || strings.TrimSpace(req.Command[0]) == "" {
			return domain.SandboxExecution{}, errInvalid("command 不能为空")
		}
		if len(req.Inputs) > maxSandboxExecInputs {
			return domain.SandboxExecution{}, errInvalid("单次执行最多传入 %d 个输入文件", maxSandboxExecInputs)
		}
		if len(req.Outputs) > maxSandboxExecOutputs {
			return domain.SandboxExecution{}, errInvalid("单次执行最多声明 %d 个输出产物", maxSandboxExecOutputs)
		}
		if s.ax == nil {
			return domain.SandboxExecution{}, errUnavail("AX 沙箱后端未启用")
		}
		waitSec := min(max(req.WaitSeconds, 0), 120)
		callerID, endUserID := callerScopeOf(ctx)
		idempKey := strings.TrimSpace(req.IdempotencyKey)
		execStore, hasExecStore := s.sandboxExecutionStore()
		if idempKey != "" && hasExecStore {
			if existing, err := execStore.GetSandboxExecutionByIdempotencyKey(ctx, ns, callerID, endUserID, idempKey); err == nil && existing != nil {
				return s.waitForSandboxExec(ctx, *existing, waitSec), nil
			}
		}

		hasStorage := strings.TrimSpace(req.StorageKey) != ""
		storageMode := ""
		if hasStorage {
			storageMode = strings.ToLower(defaultStr(req.StorageMode, domain.StorageModeReadWrite))
			if storageMode != domain.StorageModeReadWrite && storageMode != domain.StorageModeReadOnly {
				return domain.SandboxExecution{}, errInvalid("storage_mode 仅支持 read_write 或 read_only")
			}
		}
		if err := s.checkSandboxExecScopes(ctx, hasStorage, storageMode == domain.StorageModeReadOnly); err != nil {
			return domain.SandboxExecution{}, err
		}
		if err := s.CheckRunQuota(ctx, ns); err != nil {
			return domain.SandboxExecution{}, err
		}
		mountPaths, err := normalizeMountPaths(req.MountPaths)
		if err != nil {
			return domain.SandboxExecution{}, err
		}
		cleanOutputs := make([]string, 0, len(req.Outputs))
		for _, o := range req.Outputs {
			co, oerr := normalizeStorageRelPath(o)
			if oerr != nil {
				return domain.SandboxExecution{}, oerr
			}
			cleanOutputs = append(cleanOutputs, co)
		}
		spec, err := s.resolveSandboxSpec(ctx, ns, req.Template, req.Env)
		if err != nil {
			return domain.SandboxExecution{}, err
		}
		timeoutSec := min(cmp.Or(max(req.TimeoutSeconds, 0), spec.DefaultTimeoutSec), spec.MaxTimeoutSec)

		storageKey, storageID, commitPolicy := "", "", ""
		var (
			sp       *domain.StorageSpace
			leaseGen int64
			lockOwn  string
			lockTTL  time.Duration
		)
		if hasStorage {
			storageKey, err = normalizeStorageKey(req.StorageKey)
			if err != nil {
				return domain.SandboxExecution{}, err
			}
			commitPolicy = strings.ToLower(defaultStr(req.CommitPolicy, domain.CommitPolicyOnSuccess))
			if commitPolicy != domain.CommitPolicyOnSuccess && commitPolicy != domain.CommitPolicyAlways {
				return domain.SandboxExecution{}, errInvalid("commit_policy 仅支持 on_success 或 always")
			}
			st, ok := s.storageSpaceStore()
			if !ok || s.store == nil {
				return domain.SandboxExecution{}, errUnavail("文件持久化服务未启用")
			}
			storageID = DeriveStorageID(ns, callerID, endUserID, storageKey)
			ensured, eerr := st.EnsureStorageSpace(ctx, domain.StorageSpace{
				StorageID:  storageID,
				Atespace:   ns,
				CallerID:   callerID,
				EndUserID:  endUserID,
				StorageKey: storageKey,
			})
			if eerr != nil {
				return domain.SandboxExecution{}, errUp(eerr)
			}
			sp = &ensured
			if storageMode == domain.StorageModeReadWrite {
				if ensured.RecoveryState != "" {
					return domain.SandboxExecution{}, errUnavail("存储空间 %q 处于恢复隔离状态 %s，请先处理未提交异常", storageKey, ensured.RecoveryState)
				}
				lockOwn = "exec-" + strings.TrimPrefix(NewReqID(), "req-")
				lockTTL = max(time.Duration(timeoutSec+300)*time.Second, defaultStorageWriteLockTTL)
				locked, acquired, lerr := st.AcquireStorageWriteLock(ctx, storageID, lockOwn, lockTTL)
				if lerr != nil {
					return domain.SandboxExecution{}, errUp(lerr)
				}
				if !acquired {
					if idempKey != "" && hasExecStore {
						for attempt := range 6 {
							if existing, gerr := execStore.GetSandboxExecutionByIdempotencyKey(ctx, ns, callerID, endUserID, idempKey); gerr == nil && existing != nil {
								return s.waitForSandboxExec(ctx, *existing, waitSec), nil
							}
							if attempt < 5 {
								select {
								case <-ctx.Done():
									return domain.SandboxExecution{}, ctx.Err()
								case <-time.After(50 * time.Millisecond):
								}
							}
						}
					}
					return domain.SandboxExecution{}, rejectf(true, domain.ErrConflict, "存储空间 %q 当前已有活跃写入任务，请稍后重试", storageKey)
				}
				sp = &locked
				leaseGen = locked.LeaseGen
			}
		}

		releaseLock := func() {
			if lockOwn != "" {
				if st, ok := s.storageSpaceStore(); ok {
					_ = st.ReleaseStorageWriteLock(context.WithoutCancel(ctx), storageID, lockOwn, leaseGen)
				}
			}
		}
		execInputs, err := s.prepareSandboxExecInputs(ns, callerID, endUserID, req.Inputs)
		if err != nil {
			releaseLock()
			return domain.SandboxExecution{}, err
		}

		execID := cmp.Or(lockOwn, "exec-"+strings.TrimPrefix(NewReqID(), "req-"))
		now := time.Now().UTC()
		rec := domain.SandboxExecution{
			ExecID: execID, Atespace: ns, CallerID: callerID, EndUserID: endUserID,
			IdempotencyKey: idempKey, Template: spec.Name, Command: slices.Clone(req.Command),
			Workdir: strings.TrimSpace(req.Workdir), Status: domain.SandboxExecQueued,
			StorageID: storageID, StorageKey: storageKey, StorageMode: storageMode, CommitPolicy: commitPolicy,
			CreatedAt: now, UpdatedAt: now,
		}
		if sp != nil {
			rec.BaseVersion = sp.HeadVersion
		}
		if hasExecStore {
			saved, cerr := execStore.CreateSandboxExecution(ctx, rec)
			if cerr != nil {
				releaseLock()
				if idempKey != "" && (errors.Is(cerr, domain.ErrConflict) || strings.Contains(strings.ToLower(cerr.Error()), "duplicate")) {
					if existing, gerr := execStore.GetSandboxExecutionByIdempotencyKey(ctx, ns, callerID, endUserID, idempKey); gerr == nil && existing != nil {
						return s.waitForSandboxExec(ctx, *existing, waitSec), nil
					}
				}
				return domain.SandboxExecution{}, errUp(cerr)
			}
			rec = saved
		}

		runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		live := newLiveSandboxExec(rec, cancel)
		s.registerLiveSandboxExec(execID, live)
		s.goBackground(func() {
			defer cancel()
			defer s.cleanupLiveSandboxExecAfter(execID, 5*time.Minute)
			s.runSandboxExec(runCtx, live, rec, spec, sp, leaseGen, lockOwn, lockTTL, timeoutSec, execInputs, cleanOutputs, mountPaths)
		})
		return s.waitForSandboxExec(ctx, rec, waitSec), nil
	})
}

func (s *HubService) prepareSandboxExecInputs(ns, callerID, endUserID string, inputs []domain.SandboxExecInput) ([]builtin.ExecArgvInput, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	out := make([]builtin.ExecArgvInput, 0, len(inputs))
	for _, inp := range inputs {
		rel, err := normalizeStorageRelPath(inp.Path)
		if err != nil {
			return nil, err
		}
		item := builtin.ExecArgvInput{Path: rel}
		switch {
		case strings.TrimSpace(inp.FileRef) != "":
			ref := strings.TrimSpace(inp.FileRef)
			if !sandboxRefRegexp.MatchString(ref) {
				return nil, errInvalid("无效的临时输入引用 %q", ref)
			}
			item.URL = s.SignedSandboxInputURL(sandboxInputObjectKey(ns, callerID, endUserID, ref), 15*time.Minute)
		case inp.ContentB64 != "":
			if _, err := base64.StdEncoding.DecodeString(inp.ContentB64); err != nil {
				return nil, errInvalid("输入文件 %q 的 content_base64 无效", rel)
			}
			item.ContentB64 = inp.ContentB64
		default:
			item.ContentB64 = base64.StdEncoding.EncodeToString([]byte(inp.Content))
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *HubService) runSandboxExec(
	ctx context.Context, live *liveSandboxExec, rec domain.SandboxExecution, spec resolvedSandboxSpec,
	sp *domain.StorageSpace, leaseGen int64, lockOwn string, lockTTL time.Duration, timeoutSec int,
	inputs []builtin.ExecArgvInput, outputs, mountPaths []string,
) {
	execStore, hasExecStore := s.sandboxExecutionStore()
	storageStore, hasStorageStore := s.storageSpaceStore()
	persist := func() {
		rec.UpdatedAt = time.Now().UTC()
		if rec.FinishedAt != nil {
			base := rec.CreatedAt
			if rec.StartedAt != nil && !rec.StartedAt.IsZero() {
				base = *rec.StartedAt
			}
			if !base.IsZero() {
				if d := rec.FinishedAt.Sub(base).Milliseconds(); d > 0 {
					rec.DurationMs = d
				}
			}
		}
		live.mu.Lock()
		live.exec = rec
		live.mu.Unlock()
		if hasExecStore {
			_ = execStore.UpdateSandboxExecution(context.WithoutCancel(ctx), rec)
		}
	}
	defer func() { live.finish(rec) }()
	defer func() {
		if lockOwn != "" && hasStorageStore {
			_ = storageStore.ReleaseStorageWriteLock(context.WithoutCancel(ctx), rec.StorageID, lockOwn, leaseGen)
		}
	}()
	execCtx, execCancel := context.WithCancel(ctx)
	defer execCancel()
	var leaseLost atomic.Bool
	stopRenew := s.startStorageLeaseRenewer(execCtx, rec.StorageID, lockOwn, leaseGen, lockTTL, func() {
		leaseLost.Store(true)
		execCancel()
	})
	defer stopRenew()

	started := time.Now().UTC()
	rec.Status, rec.StartedAt = domain.SandboxExecRunning, &started
	persist()

	readOnly := rec.StorageMode == domain.StorageModeReadOnly
	allowWarm := !readOnly && rec.StorageID != "" && len(mountPaths) == 0
	sbTask, reusedWarm, err := s.acquireStandaloneSandbox(execCtx, rec.Atespace, spec, sp, allowWarm, lockOwn, max(leaseGen, int64(1)))
	if err != nil {
		fin := time.Now().UTC()
		rec.Status, rec.Error, rec.FinishedAt = domain.SandboxExecFailed, err.Error(), &fin
		persist()
		return
	}
	rec.SandboxTask = sbTask
	persist()

	keepWarm, preserveOnCommitErr := false, false
	finalVersion := rec.BaseVersion
	defer func() {
		s.releaseStandaloneSandbox(execCtx, rec.Atespace, sbTask, spec, rec.StorageID, lockOwn, leaseGen, finalVersion, reusedWarm, keepWarm, preserveOnCommitErr, leaseLost.Load(), rec.CommitError)
	}()

	var baseEntries []domain.StorageEntry
	baseline := map[string]string{}
	if rec.StorageID != "" && hasStorageStore {
		if rec.BaseVersion > 0 {
			baseEntries, err = storageStore.ListAllStorageEntries(ctx, rec.StorageID, rec.BaseVersion)
			if err != nil {
				fin := time.Now().UTC()
				rec.Status, rec.Error, rec.FinishedAt = domain.SandboxExecFailed, "读取存储空间清单失败: "+err.Error(), &fin
				persist()
				return
			}
		}
		syncEntries := make([]builtin.StorageSyncEntry, 0, len(baseEntries))
		for _, e := range baseEntries {
			if len(mountPaths) > 0 && !matchesMountPathList(e.Path, mountPaths) {
				continue
			}
			baseline[e.Path] = e.SHA256
			syncEntries = append(syncEntries, builtin.StorageSyncEntry{Path: e.Path, Size: e.Size, Mode: e.Mode, SHA256: e.SHA256})
		}
		syncPayload, _ := json.Marshal(builtin.StorageSyncArgs{
			StorageID:   rec.StorageID,
			Version:     rec.BaseVersion,
			BlobBaseURL: s.SignedStorageBlobGetURL(rec.Atespace, rec.StorageID, rec.BaseVersion, mountPaths, 15*time.Minute),
			Entries:     syncEntries,
			MountPaths:  mountPaths,
			CleanExtra:  true,
		})
		sctx, scancel := context.WithTimeout(execCtx, 90*time.Second)
		syncOut, syncCode, syncErr := s.dispatchInternalToolExecWithLease(sctx, rec.Atespace, sbTask, sandboxArtifactTaskBucket, rec.ExecID, builtin.InternalToolStorageSync, string(syncPayload), nil, 85, max(leaseGen, int64(1)))
		scancel()
		if syncErr != nil || syncCode != 0 {
			fin := time.Now().UTC()
			rec.Status, rec.Error, rec.FinishedAt = domain.SandboxExecFailed, fmt.Sprintf("工作目录文件同步失败，已中止执行: %v %s", syncErr, strings.TrimSpace(syncOut)), &fin
			persist()
			return
		}
	}

	outPrefix := path.Join(sandboxArtifactScopeHash(rec.CallerID, rec.EndUserID), rec.ExecID)
	outExp, outSig := s.SignSandboxArtifactUpload(rec.Atespace, sandboxArtifactTaskBucket, rec.ExecID, outPrefix, time.Duration(timeoutSec+300)*time.Second)
	argvPayload, _ := json.Marshal(builtin.ExecArgvArgs{
		Command: rec.Command, Workdir: rec.Workdir, TimeoutSeconds: timeoutSec,
		Inputs: inputs, Outputs: outputs, OutputPrefix: outPrefix,
		OutputSigExp: outExp, OutputSig: outSig,
	})
	evCh, cleanup, derr := s.hub.OpenToolExec(rec.Atespace, sbTask, protocol.DownlinkMessage{
		Type: protocol.DownlinkExecTool, ReqID: rec.ExecID, ExecID: rec.ExecID,
		LogicalTask: sandboxArtifactTaskBucket, SessionID: rec.ExecID,
		ToolName: builtin.InternalToolExecArgv, ToolArgs: string(argvPayload),
		SessionEnv: spec.ExecEnv, TimeoutSeconds: timeoutSec, LeaseGen: max(leaseGen, int64(1)),
	})
	if derr != nil {
		fin := time.Now().UTC()
		rec.Status, rec.Error, rec.FinishedAt = domain.SandboxExecFailed, "下发执行指令失败: "+derr.Error(), &fin
		persist()
		return
	}
	defer cleanup()

	timer := time.NewTimer(time.Duration(timeoutSec+20) * time.Second)
	defer timer.Stop()
	liveness := time.NewTicker(3 * time.Second)
	defer liveness.Stop()
	var partial streamOutputBuffer
	canceled, timedOut, unknown := false, false, false
	var exitCode int
	var finalOut string
	var arts []protocol.ArtifactInfo
	offlineChecks := 0

	for {
		select {
		case <-execCtx.Done():
			if leaseLost.Load() {
				unknown = true
				rec.Error = "存储写租约已失效，已中止执行"
				_ = s.hub.DispatchAsync(rec.Atespace, sbTask, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: rec.ExecID})
				finalOut, exitCode = partial.FormatWithFooter("[storage write lease lost]"), 130
			} else {
				canceled = true
				_ = s.hub.DispatchAsync(rec.Atespace, sbTask, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: rec.ExecID})
				finalOut, exitCode = partial.FormatWithFooter("[execution canceled]"), 130
			}
		case <-timer.C:
			timedOut = true
			_ = s.hub.DispatchAsync(rec.Atespace, sbTask, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: rec.ExecID})
			finalOut, exitCode = partial.FormatWithFooter(fmt.Sprintf("[execution timed out after %ds]", timeoutSec)), 124
		case <-liveness.C:
			if online, _, _ := s.hub.IsOnline(rec.Atespace, sbTask); !online {
				offlineChecks++
				if offlineChecks >= 2 {
					unknown = true
					finalOut = partial.FormatWithFooter("[sandbox bridge disconnected before execution receipt]")
					break
				}
			} else {
				offlineChecks = 0
			}
			continue
		case ev := <-evCh:
			if ev.Type == protocol.EventToolOutput {
				if ev.Content != "" {
					partial.WriteString(ev.Content)
					streamKind, _ := ev.Meta["stream"].(string)
					live.publish(SandboxStreamEvent{Type: "output", ExecID: rec.ExecID, Stream: defaultStr(streamKind, "stdout"), Content: ev.Content, Timestamp: time.Now().UTC()})
				}
				continue
			}
			if ev.Type != protocol.EventToolExecDone {
				continue
			}
			finalOut, arts = ev.Content, ev.Artifacts
			if ev.ExitCode != nil {
				exitCode = *ev.ExitCode
			}
			if exitCode == 124 && strings.Contains(finalOut, "command timed out") {
				timedOut = true
			}
		}
		break
	}

	rec.Output, rec.Artifacts = finalOut, arts
	if !unknown {
		rec.ExitCode = &exitCode
	}
	switch {
	case unknown:
		rec.Status = domain.SandboxExecUnknown
	case canceled:
		rec.Status = domain.SandboxExecCanceled
	case timedOut:
		rec.Status = domain.SandboxExecTimedOut
	case exitCode == 0:
		rec.Status = domain.SandboxExecSucceeded
	default:
		rec.Status = domain.SandboxExecFailed
	}

	if rec.StorageID != "" && !readOnly && hasStorageStore {
		shouldCommit := !unknown && !canceled && !timedOut && !leaseLost.Load() && (rec.CommitPolicy == domain.CommitPolicyAlways || exitCode == 0)
		if !shouldCommit {
			rec.CommitStatus = domain.CommitStatusSkipped
		} else {
			finalVersion, keepWarm, preserveOnCommitErr = s.commitSandboxExecStorage(
				execCtx, live, storageStore, &rec, sp, sbTask, lockOwn, leaseGen, baseEntries, baseline, mountPaths, &leaseLost,
			)
			if len(mountPaths) > 0 {
				keepWarm = false
			}
		}
	}

	fin := time.Now().UTC()
	rec.FinishedAt = &fin
	persist()
}
