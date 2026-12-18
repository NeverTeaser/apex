package service

import (
	"context"
	"errors"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
)

type fakeClusterSecrets struct {
	snap domain.ClusterResourceSnapshot
}

func (f fakeClusterSecrets) UpsertCredentialSecret(context.Context, string, string, string, string) error {
	return nil
}
func (f fakeClusterSecrets) GetCredentialSecret(context.Context, string, string, string) (string, error) {
	return "", nil
}
func (f fakeClusterSecrets) GetClusterSnapshot(context.Context) (domain.ClusterResourceSnapshot, error) {
	return f.snap, nil
}

func TestSystemResourceStatusAndSuspendIdle(t *testing.T) {
	axFake := testutil.NewMemAX()
	meta := testutil.NewMemMeta()
	hub := NewSessionHub()
	k8sFake := fakeClusterSecrets{
		snap: domain.ClusterResourceSnapshot{
			Available: true,
			Nodes:     []domain.ClusterNodeInfo{{Name: "master", Ready: true, CPUCapacityMillicores: 16000, CPUAllocatableMillis: 16000, MemoryCapacityBytes: 48 << 30, MemoryAllocatableBytes: 47 << 30}},
			Workers: []domain.WorkerPoolPodInfo{
				{Name: "ax-pool-1", Namespace: "default", Pool: "ax-pool", NodeName: "master", Phase: "Running", Ready: true, CPULimitMillicores: 2000, MemoryLimitBytes: 6 << 30},
				{Name: "ax-pool-2", Namespace: "default", Pool: "ax-pool", NodeName: "master", Phase: "Running", Ready: true, CPULimitMillicores: 2000, MemoryLimitBytes: 6 << 30},
			},
		},
	}

	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, k8sFake, nil, hub, nil, "").WithMetadataStore(meta)
	_, _ = axFake.CreateTask(context.Background(), map[string]any{
		"metadata": map[string]any{"atespace": "default", "name": "idle-omp", "labels": map[string]any{"runner": "omp"}},
		"spec":     map[string]any{"profile": map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "1", "memory": "2Gi"}}}},
		"status":   map[string]any{"state": "TASK_STATE_RUNNING"},
	})
	_, _ = axFake.CreateTask(context.Background(), map[string]any{
		"metadata": map[string]any{"atespace": "default", "name": "busy-react", "labels": map[string]any{"runner": "builtin-react"}},
		"spec":     map[string]any{"profile": map[string]any{"resources": map[string]any{"limits": map[string]any{"cpu": "500m", "memory": "1Gi"}}}},
		"status":   map[string]any{"state": "TASK_STATE_RUNNING"},
	})
	_, _ = axFake.CreateTask(context.Background(), map[string]any{
		"metadata": map[string]any{"atespace": "default", "name": "sleeping-pi"},
		"status":   map[string]any{"state": "TASK_STATE_SUSPENDED"},
	})

	// Mark busy-react as actively executing a run
	hub.mu.Lock()
	hub.activeRuns["default/busy-react"] = 1
	hub.mu.Unlock()

	// Non-admin must be rejected with ErrForbidden
	memberCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u2", Username: "member", Role: "member"}})
	if _, err := svc.GetSystemResourceStatus(memberCtx, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-admin, got %v", err)
	}

	// Admin gets full pool utilization & slot estimates
	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})
	st, err := svc.GetSystemResourceStatus(adminCtx, true)
	if err != nil {
		t.Fatalf("GetSystemResourceStatus err: %v", err)
	}
	if !st.K8sAvailable || st.Pool.CapacityCPUMillicores != 4000 || st.Pool.AllocatedCPUMillicores != 1500 || st.Pool.RunningTasks != 2 || st.Pool.SuspendedTasks != 1 {
		t.Fatalf("unexpected pool summary: %+v", st.Pool)
	}
	if st.Pool.EstimatedProSlots != 2 || st.Pool.EstimatedStandardSlots != 5 {
		t.Fatalf("unexpected slot estimates: pro=%d std=%d", st.Pool.EstimatedProSlots, st.Pool.EstimatedStandardSlots)
	}

	// Suspend idle (idle_minutes=0 -> all non-busy) must suspend idle-omp and skip busy-react
	res, err := svc.SuspendIdleSandboxes(adminCtx, domain.SuspendIdleRequest{IdleMinutes: 0})
	if err != nil {
		t.Fatalf("SuspendIdleSandboxes err: %v", err)
	}
	if len(res.Suspended) != 1 || res.Suspended[0] != "default/idle-omp" || len(res.SkippedActive) != 1 || res.SkippedActive[0] != "default/busy-react" {
		t.Fatalf("unexpected suspend-idle result: %+v", res)
	}
	if res.FreedCPUMillicores != 1000 || res.FreedMemoryBytes != 2<<30 {
		t.Fatalf("unexpected freed totals: cpu=%d mem=%d", res.FreedCPUMillicores, res.FreedMemoryBytes)
	}
}

func TestSystemResourceStatusFallbackToNodeAllocatableForUnboundedWorkers(t *testing.T) {
	axFake := testutil.NewMemAX()
	meta := testutil.NewMemMeta()
	hub := NewSessionHub()
	k8sFake := fakeClusterSecrets{
		snap: domain.ClusterResourceSnapshot{
			Available: true,
			Nodes: []domain.ClusterNodeInfo{
				{Name: "node-a", Ready: true, CPUCapacityMillicores: 16000, CPUAllocatableMillis: 16000, MemoryCapacityBytes: 40 << 30, MemoryAllocatableBytes: 38 << 30},
			},
			Workers: []domain.WorkerPoolPodInfo{
				{Name: "ax-workers-1", Namespace: "ate-workers", Pool: "ax-workers", NodeName: "node-a", Phase: "Running", Ready: true},
				{Name: "ax-workers-2", Namespace: "ate-workers", Pool: "ax-workers", NodeName: "node-a", Phase: "Running", Ready: true},
			},
		},
	}

	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, k8sFake, nil, hub, nil, "").WithMetadataStore(meta)
	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})
	st, err := svc.GetSystemResourceStatus(adminCtx, true)
	if err != nil {
		t.Fatalf("GetSystemResourceStatus err: %v", err)
	}
	// Multiple unbounded workers on the same node must not double-count node capacity.
	if st.Pool.CapacityCPUMillicores != 16000 || st.Pool.CapacityMemoryBytes != 38<<30 {
		t.Fatalf("expected node allocatable fallback 16000m / 38GiB, got cpu=%d mem=%d", st.Pool.CapacityCPUMillicores, st.Pool.CapacityMemoryBytes)
	}
	if st.Pool.MaxSingleWorkerCPUMillicores != 16000 {
		t.Fatalf("expected max single worker cpu=16000, got %d", st.Pool.MaxSingleWorkerCPUMillicores)
	}
	if len(st.Workers) != 2 || st.Workers[0].CPULimitMillicores != 16000 || st.Workers[0].MemoryLimitBytes != 38<<30 {
		t.Fatalf("expected worker effective capacity populated, got %+v", st.Workers)
	}
}
