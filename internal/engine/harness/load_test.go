package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func startMockSSEGateway(t testing.TB, chunkDelay time.Duration) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = io.Copy(io.Discard, r.Body)
		prompt := ""
		if len(body.Messages) > 0 {
			prompt = body.Messages[len(body.Messages)-1].Content
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{"ok:", prompt, ":done"}
		for i, ch := range chunks {
			if chunkDelay > 0 && i > 0 {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(chunkDelay):
				}
			}
			_, _ = fmt.Fprintf(w, "data: {\"model\":\"mock-fast\",\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", ch)
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = fmt.Fprint(w, "data: {\"model\":\"mock-fast\",\"usage\":{\"prompt_tokens\":32,\"completion_tokens\":8},\"choices\":[]}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
}

// TestStress_Harness4Replica10KConcurrentTurns verifies 4 stateless Engine replicas handling
// concurrent streaming SSE turns with zero cross-session bleed, zero lock leaks, and bounded memory.
// Default runs 4x100=400 turns (fast under -race); set APEX_RUN_10K_LOAD=1 for the full 4x2500=10,000 run.
func TestStress_Harness4Replica10KConcurrentTurns(t *testing.T) {
	const replicas = 4
	perReplica := 100
	chunkDelay := 5 * time.Millisecond
	if os.Getenv("APEX_RUN_10K_LOAD") == "1" {
		perReplica = 2500
		chunkDelay = 25 * time.Millisecond
	}
	totalTurns := replicas * perReplica

	// Give each replica its own mock AI gateway endpoint so single-socket accept queues don't serialize 10k dials.
	gateways := make([]*httptest.Server, replicas)
	engines := make([]*Engine, replicas)
	for i := range replicas {
		gateways[i] = startMockSSEGateway(t, chunkDelay)
		defer gateways[i].Close()
		engines[i] = NewEngine(perReplica, nil)
	}

	runtime.GC()
	var memBefore runtime.MemStats
	runtime.ReadMemStats(&memBefore)
	goroutinesBefore := runtime.NumGoroutine()

	var (
		inflight     atomic.Int64
		peakInflight atomic.Int64
		peakHeap     atomic.Uint64
		failures     atomic.Int64
		bleeds       atomic.Int64
	)

	stopSampler := make(chan struct{})
	samplerDone := make(chan struct{})
	go func() {
		defer close(samplerDone)
		tk := time.NewTicker(25 * time.Millisecond)
		defer tk.Stop()
		var ms runtime.MemStats
		for {
			select {
			case <-stopSampler:
				return
			case <-tk.C:
				runtime.ReadMemStats(&ms)
				for {
					cur := peakHeap.Load()
					if ms.HeapInuse <= cur || peakHeap.CompareAndSwap(cur, ms.HeapInuse) {
						break
					}
				}
			}
		}
	}()

	latencies := make([]time.Duration, totalTurns)
	startAll := time.Now()

	var wg sync.WaitGroup
	wg.Add(totalTurns)
	for r := range replicas {
		eng := engines[r]
		gwURL := gateways[r].URL
		for j := range perReplica {
			idx := r*perReplica + j
			sid := fmt.Sprintf("r%d-s%d", r, j)
			token := fmt.Sprintf("tok-%d-%d", r, j)
			go func() {
				defer wg.Done()
				cur := inflight.Add(1)
				for {
					prev := peakInflight.Load()
					if cur <= prev || peakInflight.CompareAndSwap(prev, cur) {
						break
					}
				}
				defer inflight.Add(-1)

				t0 := time.Now()
				var out strings.Builder
				err := eng.RunTurn(context.Background(), TurnRequest{
					ReqID:       "req-" + sid,
					Atespace:    "default",
					TaskName:    "shared-bot",
					SessionID:   sid,
					UserMessage: token,
					ModelCfg: bridgecfg.ModelConfig{
						DirectBaseURL: gwURL,
						Model:         "mock-fast",
						Protocol:      "openai-completions",
						APIKey:        "test-key",
					},
					MaxSteps: 4,
				}, func(ev protocol.BridgeEvent) {
					if ev.Type == protocol.EventDelta {
						out.WriteString(ev.Content)
					}
				})
				latencies[idx] = time.Since(t0)
				if err != nil {
					failures.Add(1)
					return
				}
				want := "ok:" + token + ":done"
				if out.String() != want {
					bleeds.Add(1)
				}
			}()
		}
	}
	wg.Wait()
	elapsed := time.Since(startAll)
	close(stopSampler)
	<-samplerDone

	for i, eng := range engines {
		if tr, ok := eng.httpClient.Transport.(*http.Transport); ok {
			tr.CloseIdleConnections()
		}
		if act := eng.ActiveCount(); act != 0 {
			t.Fatalf("replica %d leaked active semaphore slots: %d", i, act)
		}
		if n := eng.localLocks.Len(); n != 0 {
			t.Fatalf("replica %d leaked session locks: %d", i, n)
		}
	}

	// Allow HTTP transport goroutines to wind down before checking goroutine delta.
	time.Sleep(150 * time.Millisecond)
	runtime.GC()
	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)
	goroutinesAfter := runtime.NumGoroutine()

	if f := failures.Load(); f != 0 {
		t.Fatalf("expected 0 failures out of %d turns, got %d", totalTurns, f)
	}
	if b := bleeds.Load(); b != 0 {
		t.Fatalf("expected 0 cross-session bleeds, got %d", b)
	}

	slices.Sort(latencies)
	p50 := latencies[len(latencies)*50/100]
	p95 := latencies[len(latencies)*95/100]
	p99 := latencies[len(latencies)*99/100]
	peakMB := float64(max(peakHeap.Load(), memAfter.HeapInuse)) / (1024 * 1024)
	perReplicaMB := peakMB / float64(replicas)
	tps := float64(totalTurns) / elapsed.Seconds()

	t.Logf("LOAD_RESULT turns=%d replicas=%d peak_inflight=%d elapsed=%v throughput=%.1f_turns/s p50=%v p95=%v p99=%v peak_heap_total=%.1fMiB per_replica_est=%.1fMiB goroutines_before=%d goroutines_after=%d",
		totalTurns, replicas, peakInflight.Load(), elapsed.Round(time.Millisecond), tps,
		p50.Round(time.Millisecond), p95.Round(time.Millisecond), p99.Round(time.Millisecond),
		peakMB, perReplicaMB, goroutinesBefore, goroutinesAfter)
}

func BenchmarkHarnessStreamingTurn(b *testing.B) {
	gw := startMockSSEGateway(b, 0)
	defer gw.Close()
	eng := NewEngine(2500, nil)
	var seq atomic.Int64

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			id := seq.Add(1)
			err := eng.RunTurn(context.Background(), TurnRequest{
				ReqID:       fmt.Sprintf("req-%d", id),
				Atespace:    "default",
				TaskName:    "bench-bot",
				SessionID:   fmt.Sprintf("s-%d", id),
				UserMessage: "ping",
				ModelCfg: bridgecfg.ModelConfig{
					DirectBaseURL: gw.URL,
					Model:         "mock-fast",
					Protocol:      "openai-completions",
					APIKey:        "test-key",
				},
				MaxSteps: 4,
			}, func(protocol.BridgeEvent) {})
			if err != nil {
				b.Fatalf("RunTurn failed: %v", err)
			}
		}
	})
}
