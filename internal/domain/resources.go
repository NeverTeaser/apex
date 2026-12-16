package domain

import "time"

type ClusterNodeInfo struct {
	Name                   string `json:"name"`
	Ready                  bool   `json:"ready"`
	CPUCapacityMillicores  int64  `json:"cpu_capacity_millicores"`
	CPUAllocatableMillis   int64  `json:"cpu_allocatable_millicores"`
	MemoryCapacityBytes    int64  `json:"memory_capacity_bytes"`
	MemoryAllocatableBytes int64  `json:"memory_allocatable_bytes"`
	KubeletVersion         string `json:"kubelet_version,omitempty"`
	OSImage                string `json:"os_image,omitempty"`
}

type WorkerPoolPodInfo struct {
	Name               string     `json:"name"`
	Namespace          string     `json:"namespace"`
	Pool               string     `json:"pool"`
	NodeName           string     `json:"node_name,omitempty"`
	PodIP              string     `json:"pod_ip,omitempty"`
	Phase              string     `json:"phase"`
	Ready              bool       `json:"ready"`
	CPULimitMillicores int64      `json:"cpu_limit_millicores"`
	MemoryLimitBytes   int64      `json:"memory_limit_bytes"`
	CPURequestMillis   int64      `json:"cpu_request_millicores"`
	MemoryRequestBytes int64      `json:"memory_request_bytes"`
	Restarts           int32      `json:"restarts"`
	StartedAt          *time.Time `json:"started_at,omitempty"`
}

type ClusterResourceSnapshot struct {
	Available bool                `json:"available"`
	Error     string              `json:"error,omitempty"`
	Nodes     []ClusterNodeInfo   `json:"nodes"`
	Workers   []WorkerPoolPodInfo `json:"workers"`
}

type RunningSandboxResource struct {
	Atespace      string     `json:"atespace"`
	TaskName      string     `json:"task_name"`
	Runner        string     `json:"runner"`
	State         string     `json:"state"`
	BridgeOnline  bool       `json:"bridge_online"`
	ActiveRun     bool       `json:"active_run"`
	CPUMillicores int64      `json:"cpu_millicores"`
	MemoryBytes   int64      `json:"memory_bytes"`
	OwnerUsername string     `json:"owner_username,omitempty"`
	TeamID        string     `json:"team_id,omitempty"`
	WorkspaceName string     `json:"workspace_name,omitempty"`
	LastActiveAt  *time.Time `json:"last_active_at,omitempty"`
	IdleSeconds   int64      `json:"idle_seconds"`
}

type ResourcePoolSummary struct {
	WorkerCount                  int     `json:"worker_count"`
	ReadyWorkerCount             int     `json:"ready_worker_count"`
	CapacityCPUMillicores        int64   `json:"capacity_cpu_millicores"`
	CapacityMemoryBytes          int64   `json:"capacity_memory_bytes"`
	AllocatedCPUMillicores       int64   `json:"allocated_cpu_millicores"`
	AllocatedMemoryBytes         int64   `json:"allocated_memory_bytes"`
	AvailableCPUMillicores       int64   `json:"available_cpu_millicores"`
	AvailableMemoryBytes         int64   `json:"available_memory_bytes"`
	CPUUtilizationPct            float64 `json:"cpu_utilization_pct"`
	MemoryUtilizationPct         float64 `json:"memory_utilization_pct"`
	MaxSingleWorkerCPUMillicores int64   `json:"max_single_worker_cpu_millicores"`
	EstimatedStandardSlots       int     `json:"estimated_standard_slots"`
	EstimatedProSlots            int     `json:"estimated_pro_slots"`
	RunningTasks                 int     `json:"running_tasks"`
	SuspendedTasks               int     `json:"suspended_tasks"`
	TotalTasks                   int     `json:"total_tasks"`
	OnlineBridges                int     `json:"online_bridges"`
	ActiveRuns                   int     `json:"active_runs"`
}

type StorageInfraSummary struct {
	PostgresReady      bool   `json:"postgres_ready"`
	PostgresVersion    int64  `json:"postgres_version"`
	MinIOReady         bool   `json:"minio_ready"`
	MinIOBucket        string `json:"minio_bucket,omitempty"`
	ArtifactCount      int    `json:"artifact_count"`
	ArtifactTotalBytes int64  `json:"artifact_total_bytes"`
	HABusMode          string `json:"ha_bus_mode"`
	HABusReady         bool   `json:"ha_bus_ready"`
}

type ControlPlaneRuntime struct {
	GoVersion      string `json:"go_version"`
	NumCPU         int    `json:"num_cpu"`
	Goroutines     int    `json:"goroutines"`
	HeapAllocBytes uint64 `json:"heap_alloc_bytes"`
	SysBytes       uint64 `json:"sys_bytes"`
	UptimeSeconds  int64  `json:"uptime_seconds"`
}

type ResourceAlert struct {
	Level   string `json:"level"` // "warn" | "critical"
	Code    string `json:"code"`
	Message string `json:"message"`
}

type SystemResourceStatus struct {
	CollectedAt      time.Time                `json:"collected_at"`
	K8sAvailable     bool                     `json:"k8s_available"`
	K8sError         string                   `json:"k8s_error,omitempty"`
	Pool             ResourcePoolSummary      `json:"pool"`
	Nodes            []ClusterNodeInfo        `json:"nodes"`
	Workers          []WorkerPoolPodInfo      `json:"workers"`
	RunningSandboxes []RunningSandboxResource `json:"running_sandboxes"`
	Infra            StorageInfraSummary      `json:"infra"`
	Runtime          ControlPlaneRuntime      `json:"runtime"`
	Alerts           []ResourceAlert          `json:"alerts"`
}

type SuspendIdleRequest struct {
	IdleMinutes int    `json:"idle_minutes"`
	Atespace    string `json:"atespace,omitempty"`
}

type SuspendIdleResult struct {
	Suspended          []string `json:"suspended"`
	SkippedActive      []string `json:"skipped_active"`
	Failed             []string `json:"failed"`
	FreedCPUMillicores int64    `json:"freed_cpu_millicores"`
	FreedMemoryBytes   int64    `json:"freed_memory_bytes"`
}
