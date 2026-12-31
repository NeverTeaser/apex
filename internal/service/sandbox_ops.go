package service

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
)

func (s *HubService) isTaskInAnyWarmPool(ctx context.Context, ns, taskName string) bool {
	ns = s.normalizeAtespace(ns)
	if members, ok := s.listWarmPoolMembersByKey(ctx, s.warmPoolKey(ns)); ok {
		for _, m := range members {
			if strings.TrimSpace(m) == taskName {
				return true
			}
		}
	}
	if ts, hasTS := s.sandboxTemplateStore(); hasTS {
		if tpls, err := ts.ListSandboxTemplates(ctx, ns); err == nil {
			for i := range tpls {
				tpl := tpls[i]
				if tpl.WarmPoolSize <= 0 {
					continue
				}
				spec, serr := s.resolveSandboxSpecFromTemplate(ctx, ns, &tpl, nil)
				if serr != nil || spec.MatchesDefault {
					continue
				}
				if members, ok := s.listWarmPoolMembersByKey(ctx, s.warmPoolKeyForSpec(ns, spec)); ok {
					for _, m := range members {
						if strings.TrimSpace(m) == taskName {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

func (s *HubService) verifyInternalSandboxTask(ctx context.Context, ns, taskName string) bool {
	if s.ax != nil {
		raw, err := s.ax.GetTask(ctx, ns, taskName)
		if err == nil && raw != nil {
			return isInternalLazySandboxTask(raw)
		}
		if err != nil && !isNotFoundError(err) {
			return false
		}
	}
	return isSandboxTaskName(taskName)
}

type sandboxDebugBinding struct {
	bound           bool
	activeWriteLock bool
	sessionAgent    string
	sessionID       string
}

func (s *HubService) inspectSandboxDebugBinding(ctx context.Context, ns, taskName string) sandboxDebugBinding {
	var res sandboxDebugBinding
	now := time.Now().UTC()
	if st, ok := s.storageSpaceStore(); ok {
		var spaces []domain.StorageSpace
		if bs, hasBS := s.meta.(boundStorageSandboxStore); hasBS {
			spaces, _ = bs.ListBoundStorageSandboxes(ctx, ns)
		} else {
			spaces, _ = st.ListStorageSpaces(ctx, ns, "", "*", 200)
		}
		for _, sp := range spaces {
			if sp.WarmSandboxTask == taskName || sp.RecoverySandboxTask == taskName {
				res.bound = true
				if sp.WriterOwner != "" && (sp.WriterExpiresAt == nil || sp.WriterExpiresAt.After(now)) {
					res.activeWriteLock = true
				}
			}
		}
	}
	if hs, ok := s.harnessStore(); ok {
		if agents, err := hs.ListHarnessAgents(ctx, ns); err == nil {
			ls, hasLS := s.lazySandboxStore()
			for _, ag := range agents {
				if ag.SandboxTaskName == taskName {
					res.bound = true
				}
				if hasLS {
					if leases, lerr := ls.ListSessionSandboxesForTask(ctx, ns, ag.Name); lerr == nil {
						for _, l := range leases {
							if l.SandboxTaskName == taskName {
								res.bound = true
								res.sessionAgent = ag.Name
								res.sessionID = l.SessionID
							}
						}
					}
				}
			}
		}
	}
	return res
}

func (s *HubService) DestroySandboxInstance(ctx context.Context, atespace, taskName string) error {
	clean := strings.TrimSpace(taskName)
	if clean == "" || !taskNameRegexp.MatchString(clean) {
		return errInvalid("非法沙箱实例名称")
	}
	if domain.EndUserIDFrom(ctx) != "" {
		return errForbid("终端用户身份不允许直接销毁沙箱实例")
	}
	_, err := withTenant(ctx, s, atespace, "developer", true, func(ns string) (struct{}, error) {
		if err := s.requireSandboxAdminAccess(ctx, ns, "销毁沙箱实例"); err != nil {
			return struct{}{}, err
		}
		if !s.verifyInternalSandboxTask(ctx, ns, clean) {
			return struct{}{}, errForbid("仅允许回收沙箱实例")
		}
		if bs, ok := s.meta.(boundStorageSandboxStore); ok {
			_ = bs.ClearStorageSandboxBindingByTask(ctx, ns, clean)
		} else if st, ok := s.storageSpaceStore(); ok {
			if spaces, lerr := st.ListStorageSpaces(ctx, ns, "", "*", 200); lerr == nil {
				for _, sp := range spaces {
					if sp.WarmSandboxTask == clean {
						_ = st.UpdateStorageWarmSandbox(ctx, sp.StorageID, "", "", 0, nil)
					}
					if sp.RecoverySandboxTask == clean {
						_ = st.SetStorageRecoveryState(ctx, sp.StorageID, "", "", "")
					}
				}
			}
		}
		if hs, ok := s.harnessStore(); ok {
			if agents, lerr := hs.ListHarnessAgents(ctx, ns); lerr == nil {
				for _, ag := range agents {
					if ag.SandboxTaskName == clean {
						if ls, lok := s.lazySandboxStore(); lok {
							_ = ls.UpdateHarnessSandboxState(ctx, ns, ag.Name, "", "none", nil)
							s.setSandboxRecoveryState(ctx, ns, ag.Name, "default", "", "", true)
							s.invalidateHarnessAgentCache(ctx, ns, ag.Name)
						}
					}
					if ls, lok := s.lazySandboxStore(); lok {
						if leases, serr := ls.ListSessionSandboxesForTask(ctx, ns, ag.Name); serr == nil {
							for _, l := range leases {
								if l.SandboxTaskName == clean {
									_ = ls.UpdateSessionSandbox(ctx, ns, ag.Name, l.SessionID, "", nil)
									s.setSandboxRecoveryState(ctx, ns, ag.Name, l.SessionID, "", "", false)
								}
							}
						}
					}
				}
			}
		}
		s.destroyStandaloneSandbox(ns, clean)
		s.RecordAudit(ctx, ns, "sandbox.destroy", "sandbox_instance", clean, "ok", nil)
		return struct{}{}, nil
	})
	return err
}

func (s *HubService) requireSandboxAdminAccess(ctx context.Context, ns, actionDesc string) error {
	if !s.AuthEnabled() {
		return nil
	}
	p, ok := domain.AuthPrincipalFrom(ctx)
	if !ok {
		return nil
	}
	if p.AuthType == "api_key" {
		if !domain.PrincipalHasScope(p, "*") && !domain.PrincipalHasScope(p, "sandbox:admin") && !domain.PrincipalHasScope(p, "manage") {
			return errForbid("当前 API Key 缺少 sandbox:admin 权限")
		}
		if p.User.Role != "admin" && s.meta != nil {
			t, terr := s.meta.GetTenant(ctx, ns)
			if terr != nil || t == nil {
				return errForbid("无权%s", actionDesc)
			}
			mem, merr := s.meta.GetTenantMember(ctx, t.ID, p.User.ID)
			if merr != nil || mem == nil || mem.Role != "admin" {
				return errForbid("需要租户管理员权限%s", actionDesc)
			}
		}
		return nil
	}
	return s.RequireTenantAccess(ctx, ns, "admin")
}

func (s *HubService) DebugSandboxInstance(ctx context.Context, atespace string, req domain.SandboxDebugExecRequest) (domain.SandboxDebugExecResult, error) {
	if domain.EndUserIDFrom(ctx) != "" {
		return domain.SandboxDebugExecResult{}, errForbid("终端用户身份不允许执行沙箱内部调试")
	}
	clean := strings.TrimSpace(req.TaskName)
	if clean == "" || !taskNameRegexp.MatchString(clean) {
		return domain.SandboxDebugExecResult{}, errInvalid("非法沙箱实例名称")
	}
	if len(req.Command) == 0 || strings.TrimSpace(req.Command[0]) == "" {
		return domain.SandboxDebugExecResult{}, errInvalid("command 不能为空")
	}
	cmd := slices.Clone(req.Command)
	workdir := strings.TrimSpace(req.Workdir)
	if workdir != "" && workdir != "." {
		cleanWD, werr := normalizeStorageRelPath(workdir)
		if werr != nil {
			return domain.SandboxDebugExecResult{}, werr
		}
		workdir = cleanWD
	}
	timeoutSec := min(cmp.Or(max(req.TimeoutSeconds, 0), 30), 120)

	return withTenant(ctx, s, atespace, "developer", true, func(ns string) (domain.SandboxDebugExecResult, error) {
		if err := s.requireSandboxAdminAccess(ctx, ns, "执行沙箱内部调试"); err != nil {
			return domain.SandboxDebugExecResult{}, err
		}
		if !s.verifyInternalSandboxTask(ctx, ns, clean) {
			return domain.SandboxDebugExecResult{}, errForbid("仅允许对沙箱实例执行内部调试")
		}
		if s.isTaskInAnyWarmPool(ctx, ns, clean) {
			return domain.SandboxDebugExecResult{}, errForbid("禁止对预热池中的空闲沙箱执行调试命令")
		}
		binding := s.inspectSandboxDebugBinding(ctx, ns, clean)
		if strings.HasPrefix(clean, "sbw-") && !binding.bound {
			return domain.SandboxDebugExecResult{}, errForbid("禁止对未分配的预热池沙箱执行调试命令")
		}
		if s.hub.HasActiveRun(ns, clean) || binding.activeWriteLock {
			return domain.SandboxDebugExecResult{}, rejectf(true, domain.ErrConflict, "目标沙箱正在执行任务，请等待执行完成后再调试")
		}
		if online, _, _ := s.hub.IsOnline(ns, clean); !online {
			return domain.SandboxDebugExecResult{}, errUnavail("沙箱实例 %q 当前不在线", clean)
		}
		payload, _ := json.Marshal(builtin.ExecArgvArgs{
			Command:        cmd,
			Workdir:        workdir,
			TimeoutSeconds: timeoutSec,
		})
		start := time.Now()
		dctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec+10)*time.Second)
		defer cancel()
		out, code, err := s.dispatchInternalToolExecWithLease(dctx, ns, clean, sandboxArtifactTaskBucket, "debug", builtin.InternalToolExecArgv, string(payload), nil, timeoutSec, 0)
		if err != nil {
			return domain.SandboxDebugExecResult{}, errUp(err)
		}
		if binding.sessionAgent != "" {
			if ss, ok := s.meta.(sessionSnapshotStore); ok {
				_ = ss.MarkSessionSnapshotDirty(context.WithoutCancel(ctx), ns, binding.sessionAgent, binding.sessionID)
			}
		}
		s.RecordAudit(ctx, ns, "sandbox.debug_exec", "sandbox_instance", clean, "ok", map[string]any{"command": cmd[0], "exit_code": code})
		return domain.SandboxDebugExecResult{
			TaskName:   clean,
			ExitCode:   code,
			Output:     out,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	})
}
