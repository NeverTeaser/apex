package service

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/infra/k8s"
)

const (
	standardSlotCPU = int64(500)
	standardSlotMem = int64(1024 * 1024 * 1024)
	proSlotCPU      = int64(1000)
	proSlotMem      = int64(2 * 1024 * 1024 * 1024)
)

func (s *HubService) GetSystemResourceStatus(ctx context.Context, forceRefresh bool) (domain.SystemResourceStatus, error) {
	if !domain.IsAdmin(ctx) {
		return domain.SystemResourceStatus{}, errForbid("仅管理员可查看系统资源状态")
	}
	if !forceRefresh && s.resourceCache != nil {
		if cached, ok := s.resourceCache.Get("admin:resources"); ok {
			return cached, nil
		}
	}

	now := time.Now().UTC()
	qctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	// Resolve tenant namespaces to scan across the platform.
	namespaces := []string{s.cfg.DefaultAtespace}
	if s.meta != nil {
		if tenants, err := s.meta.ListTenants(qctx); err == nil && len(tenants) > 0 {
			seen := map[string]struct{}{}
			namespaces = namespaces[:0]
			for _, tn := range tenants {
				slug := strings.TrimSpace(tn.Slug)
				if slug == "" {
					continue
				}
				if _, dup := seen[slug]; !dup {
					seen[slug] = struct{}{}
					namespaces = append(namespaces, slug)
				}
			}
			if len(namespaces) == 0 {
				namespaces = []string{s.cfg.DefaultAtespace}
			}
		}
	}

	var (
		clusterSnap domain.ClusterResourceSnapshot
		infra       domain.StorageInfraSummary
		nsTasks     = make([][]map[string]any, len(namespaces))
		nsWSLimits  = make([]map[string][2]int64, len(namespaces))
		nsOwners    = make([]map[string]domain.TaskOwnerRecord, len(namespaces))
		wg          sync.WaitGroup
	)

	// 1. K8s Nodes & Worker Pool Pods (gracefully degrades if RBAC/in-cluster unavailable)
	if cr, ok := s.secrets.(clusterResourceReader); ok {
		wg.Go(func() {
			snap, err := cr.GetClusterSnapshot(qctx)
			if err != nil {
				clusterSnap = domain.ClusterResourceSnapshot{Available: false, Error: err.Error(), Nodes: []domain.ClusterNodeInfo{}, Workers: []domain.WorkerPoolPodInfo{}}
				return
			}
			clusterSnap = snap
		})
	} else {
		clusterSnap = domain.ClusterResourceSnapshot{Available: false, Error: "Kubernetes 集群客户端未启用", Nodes: []domain.ClusterNodeInfo{}, Workers: []domain.WorkerPoolPodInfo{}}
	}

	// 2. Infra health: PostgreSQL, MinIO artifact summary, HA bus
	wg.Go(func() {
		busSt := s.hub.ClusterBusStatus(s.cfg.HAMode)
		infra.HABusMode = busSt.Mode
		infra.HABusReady = busSt.Ready
		if s.meta != nil {
			if err := s.meta.Ping(qctx); err == nil {
				infra.PostgresReady = true
				if v, verr := s.meta.CurrentMigrationVersion(qctx); verr == nil {
					infra.PostgresVersion = v
				}
			}
			if am, ok := s.meta.(artifactMetaStore); ok {
				if arts, err := am.ListArtifactMeta(qctx, "", ""); err == nil {
					infra.ArtifactCount = len(arts)
					for _, a := range arts {
						infra.ArtifactTotalBytes += a.Size
					}
				}
			}
		}
		if s.store != nil {
			infra.MinIOBucket = s.store.Bucket()
			if err := s.store.EnsureBucket(qctx); err == nil {
				infra.MinIOReady = true
			}
			if infra.ArtifactCount == 0 {
				if objs, err := s.store.ListObjects(qctx, ""); err == nil {
					infra.ArtifactCount = len(objs)
					for _, o := range objs {
						infra.ArtifactTotalBytes += o.Size
					}
				}
			}
		}
	})

	// 3. Fan out AX tasks, workspaces, and task owners per tenant namespace
	for i, ns := range namespaces {
		wg.Go(func() {
			var subWG sync.WaitGroup
			if s.ax != nil {
				subWG.Go(func() {
					if resp, err := s.ax.ListTasks(qctx, ns); err == nil {
						var list []map[string]any
						eachAXItem(resp, "tasks", func(m map[string]any, _ string) { list = append(list, m) })
						nsTasks[i] = list
					}
				})
				subWG.Go(func() {
					limMap := map[string][2]int64{}
					if resp, err := s.ax.ListWorkspaces(qctx, ns); err == nil {
						eachAXItem(resp, "workspaces", func(m map[string]any, wsName string) {
							c := k8s.ParseQuantityMillicores(mapStr(m, "spec", "profile", "resources", "limits", "cpu"))
							mem := k8s.ParseQuantityBytes(mapStr(m, "spec", "profile", "resources", "limits", "memory"))
							if c > 0 || mem > 0 {
								limMap[wsName] = [2]int64{c, mem}
							}
						})
					}
					nsWSLimits[i] = limMap
				})
			}
			if s.meta != nil {
				subWG.Go(func() {
					if om, err := s.meta.ListTaskOwners(qctx, ns); err == nil {
						nsOwners[i] = om
					}
				})
			}
			subWG.Wait()
		})
	}
	wg.Wait()

	// Aggregate pool capacity from ready worker pool pods.
	// When a worker pod has no explicit limits, Kubernetes Downward API falls back to its node's allocatable capacity.
	pool := aggregateWorkerPoolCapacity(clusterSnap.Nodes, clusterSnap.Workers)

	// Inspect all tasks and sum running sandbox allocations
	runningSandboxes := make([]domain.RunningSandboxResource, 0)
	defCPU := k8s.ParseQuantityMillicores(s.defaultTaskCPU())
	defMem := k8s.ParseQuantityBytes(s.defaultTaskMemory())
	if defCPU <= 0 {
		defCPU = standardSlotCPU
	}
	if defMem <= 0 {
		defMem = standardSlotMem
	}

	for i, ns := range namespaces {
		wsLimits := nsWSLimits[i]
		owners := nsOwners[i]
		for _, m := range nsTasks[i] {
			tname := mapStr(m, "metadata", "name")
			if tname == "" {
				continue
			}
			pool.TotalTasks++
			state := mapStr(m, "status", "state")
			if state == "TASK_STATE_SUSPENDED" {
				pool.SuspendedTasks++
				continue
			}
			if state != "TASK_STATE_RUNNING" {
				continue
			}
			pool.RunningTasks++

			online, bridgeRunner, lastActive := s.hub.IsOnline(ns, tname)
			activeRun := s.hub.HasActiveRun(ns, tname)
			runner := firstNonEmpty(bridgeRunner, taskEnvValue(m, "AX_BRIDGE_RUNNER"), mapStr(m, "metadata", "labels", "runner"), "builtin-react")
			wsName := mapStr(m, "spec", "workspace")
			teamID := firstNonEmpty(mapStr(m, "metadata", "labels", "team"), taskEnvValue(m, "AX_TEAM_ID"))

			cpuM := k8s.ParseQuantityMillicores(mapStr(m, "spec", "profile", "resources", "limits", "cpu"))
			memB := k8s.ParseQuantityBytes(mapStr(m, "spec", "profile", "resources", "limits", "memory"))
			if (cpuM <= 0 || memB <= 0) && wsName != "" && wsLimits != nil {
				if lim, ok := wsLimits[wsName]; ok {
					if cpuM <= 0 {
						cpuM = lim[0]
					}
					if memB <= 0 {
						memB = lim[1]
					}
				}
			}
			if cpuM <= 0 {
				if runner == "omp" || runner == "pi" || runner == "acp" {
					cpuM = proSlotCPU
				} else {
					cpuM = defCPU
				}
			}
			if memB <= 0 {
				if runner == "omp" || runner == "pi" || runner == "acp" {
					memB = proSlotMem
				} else {
					memB = defMem
				}
			}

			pool.AllocatedCPUMillicores += cpuM
			pool.AllocatedMemoryBytes += memB

			var lastPtr *time.Time
			var idleSec int64
			if !lastActive.IsZero() {
				la := lastActive.UTC()
				lastPtr = &la
				if !activeRun {
					idleSec = max(int64(0), int64(now.Sub(la).Seconds()))
				}
			} else if rawUpdated := firstNonEmpty(mapStr(m, "status", "updatedAt"), mapStr(m, "metadata", "createdAt")); rawUpdated != "" {
				if parsed, perr := time.Parse(time.RFC3339Nano, rawUpdated); perr == nil {
					pu := parsed.UTC()
					lastPtr = &pu
					if !activeRun {
						idleSec = max(int64(0), int64(now.Sub(pu).Seconds()))
					}
				}
			}
			ownerName := ""
			if owners != nil {
				ownerName = owners[tname].OwnerUsername
			}

			runningSandboxes = append(runningSandboxes, domain.RunningSandboxResource{
				Atespace:      ns,
				TaskName:      tname,
				Runner:        runner,
				State:         state,
				BridgeOnline:  online,
				ActiveRun:     activeRun,
				CPUMillicores: cpuM,
				MemoryBytes:   memB,
				OwnerUsername: ownerName,
				TeamID:        teamID,
				WorkspaceName: wsName,
				LastActiveAt:  lastPtr,
				IdleSeconds:   idleSec,
			})
		}
	}

	// Sort running sandboxes: active runs first, then highest CPU, then longest idle.
	slices.SortFunc(runningSandboxes, func(a, b domain.RunningSandboxResource) int {
		if a.ActiveRun != b.ActiveRun {
			if a.ActiveRun {
				return -1
			}
			return 1
		}
		if a.CPUMillicores != b.CPUMillicores {
			if a.CPUMillicores > b.CPUMillicores {
				return -1
			}
			return 1
		}
		if a.IdleSeconds != b.IdleSeconds {
			if a.IdleSeconds > b.IdleSeconds {
				return -1
			}
			return 1
		}
		return strings.Compare(a.TaskName, b.TaskName)
	})

	pool.OnlineBridges, pool.ActiveRuns = s.hub.Counts()
	if pool.CapacityCPUMillicores > 0 {
		pool.AvailableCPUMillicores = max(int64(0), pool.CapacityCPUMillicores-pool.AllocatedCPUMillicores)
		pool.CPUUtilizationPct = math.Round(float64(pool.AllocatedCPUMillicores)/float64(pool.CapacityCPUMillicores)*1000) / 10
	}
	if pool.CapacityMemoryBytes > 0 {
		pool.AvailableMemoryBytes = max(int64(0), pool.CapacityMemoryBytes-pool.AllocatedMemoryBytes)
		pool.MemoryUtilizationPct = math.Round(float64(pool.AllocatedMemoryBytes)/float64(pool.CapacityMemoryBytes)*1000) / 10
	}
	if pool.AvailableCPUMillicores > 0 && pool.AvailableMemoryBytes > 0 {
		pool.EstimatedStandardSlots = int(min(pool.AvailableCPUMillicores/standardSlotCPU, pool.AvailableMemoryBytes/standardSlotMem))
		if pool.MaxSingleWorkerCPUMillicores >= proSlotCPU {
			pool.EstimatedProSlots = int(min(pool.AvailableCPUMillicores/proSlotCPU, pool.AvailableMemoryBytes/proSlotMem))
		}
	}

	// Build actionable alerts
	alerts := make([]domain.ResourceAlert, 0)
	if clusterSnap.Available && pool.WorkerCount > 0 && pool.ReadyWorkerCount < pool.WorkerCount {
		alerts = append(alerts, domain.ResourceAlert{
			Level:   "critical",
			Code:    "worker_not_ready",
			Message: fmt.Sprintf("算力池有 %d/%d 个 Worker Pod 未就绪", pool.WorkerCount-pool.ReadyWorkerCount, pool.WorkerCount),
		})
	}
	if pool.CapacityCPUMillicores > 0 {
		if pool.CPUUtilizationPct >= 85 || pool.MemoryUtilizationPct >= 85 {
			alerts = append(alerts, domain.ResourceAlert{
				Level:   "critical",
				Code:    "pool_high_utilization",
				Message: fmt.Sprintf("沙箱算力池水位偏高（CPU %.1f%% / 内存 %.1f%%），建议休眠闲置实例或扩容 ax-pool", pool.CPUUtilizationPct, pool.MemoryUtilizationPct),
			})
		} else if pool.CPUUtilizationPct >= 70 || pool.MemoryUtilizationPct >= 70 {
			alerts = append(alerts, domain.ResourceAlert{
				Level:   "warn",
				Code:    "pool_moderate_utilization",
				Message: fmt.Sprintf("沙箱算力池使用率已超过 70%%（CPU %.1f%% / 内存 %.1f%%）", pool.CPUUtilizationPct, pool.MemoryUtilizationPct),
			})
		}
		if pool.ReadyWorkerCount > 0 && pool.EstimatedProSlots == 0 {
			alerts = append(alerts, domain.ResourceAlert{
				Level:   "warn",
				Code:    "no_pro_slots",
				Message: "当前剩余算力不足以调度 1C/2Gi 专业运行时（opencode / OMP / Pi），请休眠闲置实例或扩容 Worker 池",
			})
		}
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	uptime := int64(0)
	if !s.startedAt.IsZero() {
		uptime = max(int64(0), int64(time.Since(s.startedAt).Seconds()))
	}

	status := domain.SystemResourceStatus{
		CollectedAt:      now,
		K8sAvailable:     clusterSnap.Available,
		K8sError:         clusterSnap.Error,
		Pool:             pool,
		Nodes:            nonNil(clusterSnap.Nodes),
		Workers:          nonNil(clusterSnap.Workers),
		RunningSandboxes: runningSandboxes,
		Infra:            infra,
		Runtime: domain.ControlPlaneRuntime{
			GoVersion:      runtime.Version(),
			NumCPU:         runtime.NumCPU(),
			Goroutines:     runtime.NumGoroutine(),
			HeapAllocBytes: ms.HeapAlloc,
			SysBytes:       ms.Sys,
			UptimeSeconds:  uptime,
		},
		Alerts: alerts,
	}
	if s.resourceCache != nil {
		s.resourceCache.Set("admin:resources", status, 3*time.Second)
	}
	return status, nil
}

func (s *HubService) SuspendIdleSandboxes(ctx context.Context, req domain.SuspendIdleRequest) (domain.SuspendIdleResult, error) {
	if !domain.IsAdmin(ctx) {
		return domain.SuspendIdleResult{}, errForbid("仅管理员可执行批量休眠操作")
	}
	idleMin := req.IdleMinutes
	if idleMin < 0 {
		idleMin = 15
	}
	if idleMin > 1440 {
		idleMin = 1440
	}
	thresholdSec := int64(idleMin) * 60
	targetNS := strings.TrimSpace(req.Atespace)

	st, err := s.GetSystemResourceStatus(ctx, true)
	if err != nil {
		return domain.SuspendIdleResult{}, err
	}

	res := domain.SuspendIdleResult{
		Suspended:     []string{},
		SkippedActive: []string{},
		Failed:        []string{},
	}
	var targets []domain.RunningSandboxResource
	for _, sb := range st.RunningSandboxes {
		if targetNS != "" && !strings.EqualFold(sb.Atespace, targetNS) {
			continue
		}
		if sb.ActiveRun {
			res.SkippedActive = append(res.SkippedActive, sb.Atespace+"/"+sb.TaskName)
			continue
		}
		if thresholdSec == 0 || sb.IdleSeconds >= thresholdSec {
			targets = append(targets, sb)
		}
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, sb := range targets {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			_, serr := s.SuspendTask(sctx, sb.Atespace, sb.TaskName)
			mu.Lock()
			defer mu.Unlock()
			label := sb.Atespace + "/" + sb.TaskName
			if serr != nil {
				res.Failed = append(res.Failed, label+": "+serr.Error())
				return
			}
			res.Suspended = append(res.Suspended, label)
			res.FreedCPUMillicores += sb.CPUMillicores
			res.FreedMemoryBytes += sb.MemoryBytes
		})
	}
	wg.Wait()
	if s.resourceCache != nil {
		s.resourceCache.Delete("admin:resources")
	}
	return res, nil
}

func firstPositive(a, b int64) int64 {
	if a > 0 {
		return a
	}
	return b
}

func aggregateWorkerPoolCapacity(nodes []domain.ClusterNodeInfo, workers []domain.WorkerPoolPodInfo) domain.ResourcePoolSummary {
	nodeByName := make(map[string]domain.ClusterNodeInfo, len(nodes))
	for _, nd := range nodes {
		nodeByName[nd.Name] = nd
	}

	var pool domain.ResourcePoolSummary
	explicitCPU, explicitMem := map[string]int64{}, map[string]int64{}
	unboundedCPU, unboundedMem := map[string]int64{}, map[string]int64{}
	for i := range workers {
		w := &workers[i]
		pool.WorkerCount++
		cpuUnbounded, memUnbounded := w.CPULimitMillicores <= 0, w.MemoryLimitBytes <= 0
		if nd, ok := nodeByName[w.NodeName]; ok {
			if cpuUnbounded {
				w.CPULimitMillicores = firstPositive(nd.CPUAllocatableMillis, nd.CPUCapacityMillicores)
			}
			if memUnbounded {
				w.MemoryLimitBytes = firstPositive(nd.MemoryAllocatableBytes, nd.MemoryCapacityBytes)
			}
		}
		if !w.Ready {
			continue
		}
		pool.ReadyWorkerCount++
		if cpuUnbounded {
			unboundedCPU[w.NodeName] = max(unboundedCPU[w.NodeName], w.CPULimitMillicores)
		} else {
			pool.CapacityCPUMillicores += w.CPULimitMillicores
			explicitCPU[w.NodeName] += w.CPULimitMillicores
		}
		if memUnbounded {
			unboundedMem[w.NodeName] = max(unboundedMem[w.NodeName], w.MemoryLimitBytes)
		} else {
			pool.CapacityMemoryBytes += w.MemoryLimitBytes
			explicitMem[w.NodeName] += w.MemoryLimitBytes
		}
		pool.MaxSingleWorkerCPUMillicores = max(pool.MaxSingleWorkerCPUMillicores, w.CPULimitMillicores)
	}
	for nodeName, nodeCPU := range unboundedCPU {
		pool.CapacityCPUMillicores += max(int64(0), nodeCPU-explicitCPU[nodeName])
	}
	for nodeName, nodeMem := range unboundedMem {
		pool.CapacityMemoryBytes += max(int64(0), nodeMem-explicitMem[nodeName])
	}
	return pool
}
