package service

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func isSandboxTaskName(name string) bool {
	for _, p := range []string{"sbx-", "sbe-", "sbp-", "sbw-", "sb-"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func (s *HubService) isSandboxOperator(ctx context.Context, ns string) bool {
	if !s.AuthEnabled() {
		return true
	}
	if domain.EndUserIDFrom(ctx) != "" {
		return false
	}
	return s.requireSandboxAdminAccess(ctx, ns, "") == nil
}

func parseAXTime(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if ts, err := time.Parse(layout, raw); err == nil {
			u := ts.UTC()
			return &u
		}
	}
	return nil
}

func sandboxInstanceSortRank(inst domain.SandboxInstance) int {
	switch {
	case inst.RecoveryState != "":
		return 0
	case inst.ActiveRun || inst.ExecStatus == domain.SandboxExecRunning || inst.ExecStatus == domain.SandboxExecQueued:
		return 1
	case inst.Online:
		return 2
	default:
		return 3
	}
}

func (s *HubService) ListSandboxInstances(ctx context.Context, atespace string) ([]domain.SandboxInstance, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) ([]domain.SandboxInstance, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return nil, err
		}
		isOp := s.isSandboxOperator(ctx, ns)
		filterCaller, filterEU := "", "*"
		if !isOp {
			filterCaller, filterEU = callerScopeOf(ctx)
		}
		qctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()

		var (
			axTasks     []map[string]any
			spaces      []domain.StorageSpace
			execs       []domain.SandboxExecution
			agents      []domain.HarnessAgent
			sessLeases  []domain.SessionSandboxLease
			tplLookup   sandboxTemplateLookup
			sessLeaseMu sync.Mutex
			wg          sync.WaitGroup
		)
		wg.Go(func() { tplLookup = s.buildSandboxTemplateLookup(qctx, ns) })
		if s.ax != nil {
			wg.Go(func() {
				if resp, err := s.ax.ListTasks(qctx, ns); err == nil {
					eachAXItem(resp, "tasks", func(m map[string]any, _ string) {
						if isInternalLazySandboxTask(m) {
							axTasks = append(axTasks, m)
						}
					})
				}
			})
		}
		if st, ok := s.storageSpaceStore(); ok {
			wg.Go(func() {
				if list, err := st.ListStorageSpaces(qctx, ns, filterCaller, filterEU, 200); err == nil {
					spaces = list
				}
			})
		}
		if es, ok := s.sandboxExecutionStore(); ok {
			wg.Go(func() {
				if list, err := es.ListSandboxExecutions(qctx, ns, filterCaller, filterEU, 120); err == nil {
					execs = list
				}
			})
		}
		if isOp {
			if hs, ok := s.harnessStore(); ok {
				wg.Go(func() {
					list, err := hs.ListHarnessAgents(qctx, ns)
					if err != nil {
						return
					}
					agents = list
					if ls, lok := s.lazySandboxStore(); lok {
						var lwg sync.WaitGroup
						for _, ag := range list {
							lwg.Go(func() {
								if leases, lerr := ls.ListSessionSandboxesForTask(qctx, ns, ag.Name); lerr == nil && len(leases) > 0 {
									sessLeaseMu.Lock()
									sessLeases = append(sessLeases, leases...)
									sessLeaseMu.Unlock()
								}
							})
						}
						lwg.Wait()
					}
				})
			}
		}
		wg.Wait()

		spaceByTask := map[string]domain.StorageSpace{}
		recoveryByTask := map[string]domain.StorageSpace{}
		for _, sp := range spaces {
			if sp.WarmSandboxTask != "" {
				spaceByTask[sp.WarmSandboxTask] = sp
			}
			if sp.RecoverySandboxTask != "" {
				recoveryByTask[sp.RecoverySandboxTask] = sp
			}
		}
		execByTask := map[string]domain.SandboxExecution{}
		for _, ex := range execs {
			if ex.SandboxTask != "" {
				if _, exists := execByTask[ex.SandboxTask]; !exists {
					execByTask[ex.SandboxTask] = ex
				}
			}
		}
		agentByTask := map[string]domain.HarnessAgent{}
		for _, ag := range agents {
			if ag.SandboxTaskName != "" {
				agentByTask[ag.SandboxTaskName] = ag
			}
		}
		leaseByTask := map[string]domain.SessionSandboxLease{}
		for _, l := range sessLeases {
			if l.SandboxTaskName != "" {
				leaseByTask[l.SandboxTaskName] = l
			}
		}

		now := time.Now().UTC()
		byTask := map[string]domain.SandboxInstance{}
		populate := func(taskName string, raw map[string]any) {
			if taskName == "" {
				return
			}
			online, _, _ := s.hub.IsOnline(ns, taskName)
			activeRun := s.hub.HasActiveRun(ns, taskName)
			inst := domain.SandboxInstance{
				TaskName:  taskName,
				Atespace:  ns,
				Online:    online,
				ActiveRun: activeRun,
			}
			if raw != nil {
				inst.State = strings.TrimPrefix(mapStr(raw, "status", "state"), "TASK_STATE_")
				inst.Image = cmp.Or(mapStr(raw, "spec", "profile", "image"), mapStr(raw, "spec", "workspace", "image"))
				inst.CPU = mapStr(raw, "spec", "profile", "resources", "limits", "cpu")
				inst.Memory = mapStr(raw, "spec", "profile", "resources", "limits", "memory")
				inst.GatewayName = mapStr(raw, "spec", "gateway", "name")
				inst.CreatedAt = axTaskCreatedAt(raw)
			}
			var matchedSpace *domain.StorageSpace
			if sp, ok := recoveryByTask[taskName]; ok {
				cp := sp
				matchedSpace = &cp
				inst.Kind = "standalone_recovery"
				inst.StorageID, inst.StorageKey = sp.StorageID, sp.StorageKey
				inst.HeadVersion, inst.WarmVersion = sp.HeadVersion, sp.WarmVersion
				inst.RecoveryState, inst.RecoveryError = sp.RecoveryState, sp.RecoveryError
				inst.LastUsedAt = sp.WarmLastUsedAt
			} else if sp, ok := spaceByTask[taskName]; ok {
				cp := sp
				matchedSpace = &cp
				inst.Kind = "standalone_warm"
				inst.StorageID, inst.StorageKey = sp.StorageID, sp.StorageKey
				inst.HeadVersion, inst.WarmVersion = sp.HeadVersion, sp.WarmVersion
				inst.RecoveryState, inst.RecoveryError = sp.RecoveryState, sp.RecoveryError
				inst.LastUsedAt = sp.WarmLastUsedAt
			}
			if ex, ok := execByTask[taskName]; ok {
				inst.ExecID, inst.ExecStatus = ex.ExecID, ex.Status
				inst.Template = cmp.Or(inst.Template, ex.Template)
				if inst.StorageID == "" {
					inst.StorageID, inst.StorageKey = ex.StorageID, ex.StorageKey
				}
				if inst.Kind == "" {
					if ex.Status == domain.SandboxExecRunning || ex.Status == domain.SandboxExecQueued || activeRun {
						inst.Kind = "standalone_active"
					} else {
						inst.Kind = "standalone"
					}
				}
				if inst.LastUsedAt == nil {
					t := ex.UpdatedAt
					inst.LastUsedAt = &t
				}
			}
			if ag, ok := agentByTask[taskName]; ok {
				if inst.Kind == "" {
					inst.Kind = "agent_shared"
				}
				inst.AgentName = ag.Name
				inst.Image = cmp.Or(inst.Image, ag.Image)
				inst.CPU = cmp.Or(inst.CPU, ag.CPU)
				inst.Memory = cmp.Or(inst.Memory, ag.Memory)
				inst.GatewayName = cmp.Or(inst.GatewayName, ag.GatewayName)
				inst.RecoveryState = cmp.Or(inst.RecoveryState, ag.SandboxRecoveryState)
				inst.RecoveryError = cmp.Or(inst.RecoveryError, ag.SandboxRecoveryError)
				if inst.LastUsedAt == nil {
					inst.LastUsedAt = ag.SandboxLastUsedAt
				}
			} else if l, ok := leaseByTask[taskName]; ok {
				if inst.Kind == "" {
					inst.Kind = "agent_session"
				}
				inst.AgentName, inst.SessionID = l.TaskName, l.SessionID
				inst.RecoveryState = cmp.Or(inst.RecoveryState, l.SandboxRecoveryState)
				inst.RecoveryError = cmp.Or(inst.RecoveryError, l.SandboxRecoveryError)
				if inst.LastUsedAt == nil && !l.SandboxLastUsedAt.IsZero() {
					t := l.SandboxLastUsedAt
					inst.LastUsedAt = &t
				}
			}
			if inst.Kind == "" {
				switch {
				case strings.HasPrefix(taskName, "sbw-"):
					inst.Kind = "warm_pool"
				case strings.HasPrefix(taskName, "sbx-"):
					inst.Kind = "standalone"
				default:
					inst.Kind = "agent_sandbox"
				}
			}
			applySandboxTemplateMetadata(&inst, raw, matchedSpace, tplLookup)
			if inst.State == "" {
				if inst.Online {
					inst.State = "RUNNING"
				} else {
					inst.State = "OFFLINE"
				}
			}
			refTime := inst.LastUsedAt
			if refTime == nil {
				refTime = inst.CreatedAt
			}
			if refTime != nil && !inst.ActiveRun {
				if sec := int64(now.Sub(*refTime).Seconds()); sec > 0 {
					inst.IdleSeconds = sec
				}
			}
			if !isOp {
				if _, okR := recoveryByTask[taskName]; !okR {
					if _, okW := spaceByTask[taskName]; !okW {
						if _, okE := execByTask[taskName]; !okE {
							return
						}
					}
				}
			}
			byTask[taskName] = inst
		}

		for _, raw := range axTasks {
			populate(mapStr(raw, "metadata", "name"), raw)
		}
		for taskName := range recoveryByTask {
			if _, exists := byTask[taskName]; !exists {
				populate(taskName, nil)
			}
		}
		for taskName := range spaceByTask {
			if _, exists := byTask[taskName]; !exists {
				populate(taskName, nil)
			}
		}

		out := make([]domain.SandboxInstance, 0, len(byTask))
		for _, inst := range byTask {
			out = append(out, inst)
		}
		slices.SortFunc(out, func(a, b domain.SandboxInstance) int {
			if r := cmp.Compare(sandboxInstanceSortRank(a), sandboxInstanceSortRank(b)); r != 0 {
				return r
			}
			var at, bt int64
			if a.LastUsedAt != nil {
				at = a.LastUsedAt.UnixNano()
			} else if a.CreatedAt != nil {
				at = a.CreatedAt.UnixNano()
			}
			if b.LastUsedAt != nil {
				bt = b.LastUsedAt.UnixNano()
			} else if b.CreatedAt != nil {
				bt = b.CreatedAt.UnixNano()
			}
			if c := cmp.Compare(bt, at); c != 0 {
				return c
			}
			return strings.Compare(a.TaskName, b.TaskName)
		})
		return out, nil
	})
}

func (s *HubService) GetSandboxInstance(ctx context.Context, atespace, taskName string) (domain.SandboxInstanceDetail, error) {
	clean := strings.TrimSpace(taskName)
	if clean == "" || !taskNameRegexp.MatchString(clean) {
		return domain.SandboxInstanceDetail{}, errInvalid("非法沙箱实例名称")
	}
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (domain.SandboxInstanceDetail, error) {
		instances, err := s.ListSandboxInstances(ctx, ns)
		if err != nil {
			return domain.SandboxInstanceDetail{}, err
		}
		var found *domain.SandboxInstance
		for i := range instances {
			if instances[i].TaskName == clean {
				cp := instances[i]
				found = &cp
				break
			}
		}
		if found == nil {
			return domain.SandboxInstanceDetail{}, errNotFound("沙箱实例 %q 不存在或已回收", clean)
		}
		detail := domain.SandboxInstanceDetail{
			Instance:   *found,
			Executions: []domain.SandboxExecution{},
		}
		if found.StorageID != "" {
			if st, ok := s.storageSpaceStore(); ok {
				if sp, gerr := st.GetStorageSpace(ctx, found.StorageID); gerr == nil && sp != nil {
					detail.StorageSpace = sp
				}
			}
		}
		if es, ok := s.sandboxExecutionStore(); ok {
			isOp := s.isSandboxOperator(ctx, ns)
			filterCaller, filterEU := "", "*"
			if !isOp {
				filterCaller, filterEU = callerScopeOf(ctx)
			}
			if list, lerr := es.ListSandboxExecutions(ctx, ns, filterCaller, filterEU, 60); lerr == nil {
				for _, ex := range list {
					if ex.SandboxTask == clean || (found.StorageID != "" && ex.StorageID == found.StorageID) {
						detail.Executions = append(detail.Executions, ex)
					}
				}
			}
		}
		return detail, nil
	})
}
