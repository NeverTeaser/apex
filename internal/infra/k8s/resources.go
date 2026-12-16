package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

// ParseQuantityMillicores converts Kubernetes CPU strings ("500m", "2", "1.5") to millicores.
func ParseQuantityMillicores(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	if strings.HasSuffix(s, "m") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "m"), 64)
		if err != nil || v < 0 {
			return 0
		}
		return int64(math.Round(v))
	}
	if strings.HasSuffix(s, "n") {
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "n"), 64)
		if err != nil || v < 0 {
			return 0
		}
		return int64(math.Round(v / 1e6))
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0
	}
	return int64(math.Round(v * 1000))
}

// ParseQuantityBytes converts Kubernetes memory strings ("1Gi", "512Mi", "49224452Ki", "2G") to bytes.
func ParseQuantityBytes(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	suffixes := []struct {
		suf  string
		mult float64
	}{
		{"Ki", 1024},
		{"Mi", 1024 * 1024},
		{"Gi", 1024 * 1024 * 1024},
		{"Ti", 1024 * 1024 * 1024 * 1024},
		{"Pi", 1024 * 1024 * 1024 * 1024 * 1024},
		{"k", 1e3},
		{"K", 1e3},
		{"M", 1e6},
		{"G", 1e9},
		{"T", 1e12},
		{"P", 1e15},
	}
	for _, entry := range suffixes {
		if strings.HasSuffix(s, entry.suf) {
			v, err := strconv.ParseFloat(strings.TrimSuffix(s, entry.suf), 64)
			if err != nil || v < 0 {
				return 0
			}
			return int64(math.Round(v * entry.mult))
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0
	}
	return int64(math.Round(v))
}

func (c *Client) getRawJSON(ctx context.Context, fullPath string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+fullPath, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("k8s GET %s failed (HTTP %d): %s", fullPath, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return resp.StatusCode, json.Unmarshal(body, out)
}

// GetClusterSnapshot fetches cluster nodes and AX worker pool pods concurrently.
// If RBAC is not granted or K8s is unavailable, it degrades cleanly with Available=false.
func (c *Client) GetClusterSnapshot(ctx context.Context) (domain.ClusterResourceSnapshot, error) {
	if c == nil {
		return domain.ClusterResourceSnapshot{Available: false, Error: "in-cluster Kubernetes client unavailable", Nodes: []domain.ClusterNodeInfo{}, Workers: []domain.WorkerPoolPodInfo{}}, nil
	}
	snap := domain.ClusterResourceSnapshot{Available: true, Nodes: []domain.ClusterNodeInfo{}, Workers: []domain.WorkerPoolPodInfo{}}

	type k8sNodeList struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Status struct {
				Capacity    map[string]string `json:"capacity"`
				Allocatable map[string]string `json:"allocatable"`
				Conditions  []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
				} `json:"conditions"`
				NodeInfo struct {
					KubeletVersion string `json:"kubeletVersion"`
					OSImage        string `json:"osImage"`
				} `json:"nodeInfo"`
			} `json:"status"`
		} `json:"items"`
	}
	type k8sPodList struct {
		Items []struct {
			Metadata struct {
				Name      string            `json:"name"`
				Namespace string            `json:"namespace"`
				Labels    map[string]string `json:"labels"`
			} `json:"metadata"`
			Spec struct {
				NodeName   string `json:"nodeName"`
				Containers []struct {
					Resources struct {
						Limits   map[string]string `json:"limits"`
						Requests map[string]string `json:"requests"`
					} `json:"resources"`
				} `json:"containers"`
			} `json:"spec"`
			Status struct {
				Phase             string     `json:"phase"`
				PodIP             string     `json:"podIP"`
				StartTime         *time.Time `json:"startTime"`
				ContainerStatuses []struct {
					Ready        bool  `json:"ready"`
					RestartCount int32 `json:"restartCount"`
				} `json:"containerStatuses"`
			} `json:"status"`
		} `json:"items"`
	}

	var (
		nodeList         k8sNodeList
		podList          k8sPodList
		nodeErr, podErr  error
		nodeCode, podCod int
		wg               sync.WaitGroup
	)
	wg.Go(func() { nodeCode, nodeErr = c.getRawJSON(ctx, "/api/v1/nodes", &nodeList) })
	wg.Go(func() {
		podCod, podErr = c.getRawJSON(ctx, "/api/v1/pods?labelSelector=ate.dev%2Fworker-pool", &podList)
	})
	wg.Wait()

	if nodeErr != nil && podErr != nil {
		snap.Available = false
		if nodeCode == http.StatusForbidden || podCod == http.StatusForbidden {
			snap.Error = "Kubernetes 只读 RBAC 未配置（缺少 nodes / pods list 权限）"
		} else {
			snap.Error = podErr.Error()
		}
		return snap, nil
	}
	if nodeErr == nil {
		for _, item := range nodeList.Items {
			ready := false
			for _, cond := range item.Status.Conditions {
				if cond.Type == "Ready" && strings.EqualFold(cond.Status, "True") {
					ready = true
					break
				}
			}
			snap.Nodes = append(snap.Nodes, domain.ClusterNodeInfo{
				Name:                   item.Metadata.Name,
				Ready:                  ready,
				CPUCapacityMillicores:  ParseQuantityMillicores(item.Status.Capacity["cpu"]),
				CPUAllocatableMillis:   ParseQuantityMillicores(item.Status.Allocatable["cpu"]),
				MemoryCapacityBytes:    ParseQuantityBytes(item.Status.Capacity["memory"]),
				MemoryAllocatableBytes: ParseQuantityBytes(item.Status.Allocatable["memory"]),
				KubeletVersion:         item.Status.NodeInfo.KubeletVersion,
				OSImage:                item.Status.NodeInfo.OSImage,
			})
		}
	}
	if podErr == nil {
		for _, item := range podList.Items {
			var cpuLim, memLim, cpuReq, memReq int64
			for _, ctr := range item.Spec.Containers {
				cpuLim += ParseQuantityMillicores(ctr.Resources.Limits["cpu"])
				memLim += ParseQuantityBytes(ctr.Resources.Limits["memory"])
				cpuReq += ParseQuantityMillicores(ctr.Resources.Requests["cpu"])
				memReq += ParseQuantityBytes(ctr.Resources.Requests["memory"])
			}
			ready := len(item.Status.ContainerStatuses) > 0
			var restarts int32
			for _, cs := range item.Status.ContainerStatuses {
				if !cs.Ready {
					ready = false
				}
				restarts += cs.RestartCount
			}
			snap.Workers = append(snap.Workers, domain.WorkerPoolPodInfo{
				Name:               item.Metadata.Name,
				Namespace:          item.Metadata.Namespace,
				Pool:               item.Metadata.Labels["ate.dev/worker-pool"],
				NodeName:           item.Spec.NodeName,
				PodIP:              item.Status.PodIP,
				Phase:              item.Status.Phase,
				Ready:              ready && item.Status.Phase == "Running",
				CPULimitMillicores: cpuLim,
				MemoryLimitBytes:   memLim,
				CPURequestMillis:   cpuReq,
				MemoryRequestBytes: memReq,
				Restarts:           restarts,
				StartedAt:          item.Status.StartTime,
			})
		}
	}
	if nodeErr != nil {
		snap.Error = nodeErr.Error()
	} else if podErr != nil {
		snap.Error = podErr.Error()
	}
	return snap, nil
}
