package minio

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestReview_CheckBucketDetectsOutageAndPreservesTrailingSlash(t *testing.T) {
	var down atomic.Bool
	var lastPutPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if r.Method == http.MethodPut && r.URL.Path != "/test-bucket" {
			lastPutPath = r.URL.Path
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cli, err := New(srv.URL, "test-bucket", "ak", "sk")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	cli.httpClient = srv.Client()

	if err := cli.EnsureBucket(context.Background()); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}
	if err := cli.PutObject(context.Background(), "dir/sub/", "application/octet-stream", nil); err != nil {
		t.Fatalf("PutObject trailing slash: %v", err)
	}
	if lastPutPath != "/test-bucket/dir/sub/" {
		t.Fatalf("expected trailing slash preserved, got %q", lastPutPath)
	}

	down.Store(true)
	if err := cli.CheckBucket(context.Background()); err == nil {
		t.Fatal("expected CheckBucket to detect MinIO outage after EnsureBucket cached true")
	}
	if cli.bucketEnsured.Load() {
		t.Fatal("expected bucketEnsured cleared after outage")
	}
}
