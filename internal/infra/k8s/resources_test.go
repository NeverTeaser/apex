package k8s

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQuantityParsers(t *testing.T) {
	if got := ParseQuantityMillicores("500m"); got != 500 {
		t.Fatalf("500m -> %d", got)
	}
	if got := ParseQuantityMillicores("6"); got != 6000 {
		t.Fatalf("6 -> %d", got)
	}
	if got := ParseQuantityMillicores("1.5"); got != 1500 {
		t.Fatalf("1.5 -> %d", got)
	}
	if got := ParseQuantityBytes("16Gi"); got != 16*1024*1024*1024 {
		t.Fatalf("16Gi -> %d", got)
	}
	if got := ParseQuantityBytes("512Mi"); got != 512*1024*1024 {
		t.Fatalf("512Mi -> %d", got)
	}
	if got := ParseQuantityBytes("49224452Ki"); got != 49224452*1024 {
		t.Fatalf("Ki -> %d", got)
	}
}

func TestGetClusterSnapshotParsesNodesAndWorkerPods(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/nodes":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"master"},"status":{"capacity":{"cpu":"16","memory":"48Gi"},"allocatable":{"cpu":"16","memory":"47Gi"},"conditions":[{"type":"Ready","status":"True"}],"nodeInfo":{"kubeletVersion":"v1.31.0"}}}]}`))
		case "/api/v1/pods":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"ax-pool-abc","namespace":"default","labels":{"ate.dev/worker-pool":"ax-pool"}},"spec":{"nodeName":"master","containers":[{"resources":{"limits":{"cpu":"6","memory":"16Gi"},"requests":{"cpu":"250m","memory":"1Gi"}}}]},"status":{"phase":"Running","podIP":"10.0.0.5","containerStatuses":[{"ready":true,"restartCount":1}]}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := &Client{baseURL: srv.URL, token: "tok", httpClient: srv.Client()}
	snap, err := cli.GetClusterSnapshot(context.Background())
	if err != nil {
		t.Fatalf("GetClusterSnapshot err: %v", err)
	}
	if !snap.Available || len(snap.Nodes) != 1 || len(snap.Workers) != 1 {
		t.Fatalf("unexpected snap: %+v", snap)
	}
	if snap.Nodes[0].CPUCapacityMillicores != 16000 || !snap.Nodes[0].Ready {
		t.Fatalf("unexpected node: %+v", snap.Nodes[0])
	}
	if snap.Workers[0].CPULimitMillicores != 6000 || snap.Workers[0].MemoryLimitBytes != 16*1024*1024*1024 || !snap.Workers[0].Ready {
		t.Fatalf("unexpected worker: %+v", snap.Workers[0])
	}
}
