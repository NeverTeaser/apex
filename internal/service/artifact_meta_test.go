package service

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestArtifactMetadataIndexAvoidsMinIOScanInListTasks(t *testing.T) {
	ax := testutil.NewMemAX()
	obj := testutil.NewMemObj()
	meta := testutil.NewMemMeta()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, obj, NewSessionHub(), nil, "").WithMetadataStore(meta)
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})

	_, _ = ax.CreateTask(ctx, axResource("Task", "default", "t1", map[string]any{}))
	_, _ = ax.CreateTask(ctx, axResource("Task", "default", "t2", map[string]any{}))

	if _, err := svc.StoreArtifact(ctx, "default", "t1", "", "report.md", "text/markdown", []byte("# hi")); err != nil {
		t.Fatalf("StoreArtifact 1: %v", err)
	}
	if _, err := svc.StoreArtifact(ctx, "default", "t1", "", "chart.png", "image/png", []byte("png")); err != nil {
		t.Fatalf("StoreArtifact 2: %v", err)
	}
	if _, err := svc.StoreArtifact(ctx, "default", "t2", "", "out.txt", "text/plain", []byte("ok")); err != nil {
		t.Fatalf("StoreArtifact 3: %v", err)
	}

	var listCalls atomic.Int32
	obj.OnList = func(string) { listCalls.Add(1) }

	resp, err := svc.ListTasks(ctx, "default")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if listCalls.Load() != 0 {
		t.Fatalf("expected 0 MinIO ListObjects calls when artifactMetaStore is active, got %d", listCalls.Load())
	}
	counts := map[string]int{}
	eachAXItem(resp, "tasks", func(m map[string]any, name string) {
		counts[name] = int(anyInt64(m["artifact_count"]))
	})
	if counts["t1"] != 2 || counts["t2"] != 1 {
		t.Fatalf("unexpected artifact counts: %v", counts)
	}

	if err := svc.DeleteArtifact(ctx, "default/t1/chart.png"); err != nil {
		t.Fatalf("DeleteArtifact: %v", err)
	}
	resp, err = svc.ListTasks(ctx, "default")
	if err != nil {
		t.Fatalf("ListTasks after delete: %v", err)
	}
	eachAXItem(resp, "tasks", func(m map[string]any, name string) {
		counts[name] = int(anyInt64(m["artifact_count"]))
	})
	if counts["t1"] != 1 {
		t.Fatalf("expected t1 artifact_count=1 after delete, got %d", counts["t1"])
	}

	if err := svc.DeleteTask(ctx, "default", "t1"); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
	remaining, err := meta.ListArtifactMeta(ctx, "default", "t1")
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected t1 artifact meta cleaned on DeleteTask, got %v (err=%v)", remaining, err)
	}
}

func TestSyncLegacyFromMinIOBackfillsArtifactMeta(t *testing.T) {
	obj := testutil.NewMemObj()
	meta := testutil.NewMemMeta()
	ctx := context.Background()
	_ = obj.PutObject(ctx, "default/legacy-task/a.txt", "text/plain", []byte("abc"))
	_ = obj.PutObject(ctx, "_transcripts/default/legacy-task.json", "application/json", []byte("[]"))

	svc := NewHubService(config.Config{DefaultAtespace: "default"}, testutil.NewMemAX(), nil, obj, NewSessionHub(), nil, "").WithMetadataStore(meta)
	svc.SyncLegacyFromMinIO(ctx)

	counts, err := meta.CountArtifactsByTask(ctx, "default")
	if err != nil {
		t.Fatalf("CountArtifactsByTask: %v", err)
	}
	if counts["legacy-task"] != 1 || len(counts) != 1 {
		t.Fatalf("expected only legacy-task=1 backfilled, got %v", counts)
	}
}
