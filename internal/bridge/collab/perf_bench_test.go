package collab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func BenchmarkCollabCallAgentCompletionLatency(b *testing.B) {
	var completed atomic.Bool
	var doneCh atomic.Pointer[chan struct{}]

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/internal/collab/call":
			completed.Store(false)
			ch := make(chan struct{})
			doneCh.Store(&ch)
			go func(c chan struct{}) {
				time.Sleep(1 * time.Millisecond)
				completed.Store(true)
				close(c)
			}(ch)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"run_id": "req-sub-bench", "status": "running", "worker_task": "sub-1", "last_step": "dispatched",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/internal/collab/runs/req-sub-bench":
			if r.URL.Query().Get("wait") == "1" && !completed.Load() {
				if p := doneCh.Load(); p != nil {
					select {
					case <-*p:
					case <-r.Context().Done():
						return
					case <-time.After(2 * time.Second):
					}
				}
			}
			st := "running"
			if completed.Load() {
				st = "completed"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"run_id": "req-sub-bench", "status": st, "worker_task": "sub-1", "content": "ok",
			})
		}
	}))
	defer srv.Close()

	c := &Client{platformURL: srv.URL, bridgeToken: "tok", atespace: "default", callerTask: "leader", httpClient: srv.Client(), probeClient: srv.Client()}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.CallAgent(context.Background(), CallArgs{TaskName: "sub-1", Prompt: "go"}); err != nil {
			b.Fatalf("CallAgent failed: %v", err)
		}
	}
}
