package redis

import (
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/service"
)

func testRedisURL(t *testing.T) string {
	t.Helper()
	if u := strings.TrimSpace(os.Getenv("APEX_TEST_REDIS_URL")); u != "" {
		if c, err := Open(context.Background(), u); err == nil {
			_ = c.Raw().FlushDB(context.Background()).Err()
			_ = c.Close()
		}
		t.Cleanup(func() {
			if c, err := Open(context.Background(), u); err == nil {
				_ = c.Raw().FlushDB(context.Background()).Err()
				_ = c.Close()
			}
		})
		return u
	}
	return startMiniRedis(t).URL()
}

func TestNilClientGracefulFallback(t *testing.T) {
	var c *Client
	ctx := context.Background()
	unlock, err := c.AcquireSessionLock(ctx, "default:a:s1", 5*time.Second)
	if err != nil {
		t.Fatalf("nil client lock should succeed as no-op: %v", err)
	}
	unlock()
	var dst map[string]string
	ok, err := c.GetJSON(ctx, "k", &dst)
	if err != nil || ok {
		t.Fatalf("expected cache miss on nil client, got ok=%v err=%v", ok, err)
	}
	if err := c.SetJSON(ctx, "k", map[string]string{"a": "b"}, time.Minute); err != nil {
		t.Fatalf("nil SetJSON failed: %v", err)
	}
	if err := c.DeleteCache(ctx, "k"); err != nil {
		t.Fatalf("nil DeleteCache failed: %v", err)
	}
	if err := c.PublishCancel(ctx, "run-1"); err != nil {
		t.Fatalf("nil PublishCancel failed: %v", err)
	}
	if err := c.AppendRunStream(ctx, "run-1", 1, []byte(`{"type":"delta"}`), time.Minute); err != nil {
		t.Fatalf("nil AppendRunStream failed: %v", err)
	}
	if _, err := NewClusterBus(nil, "", nil); err == nil {
		t.Fatal("expected error creating ClusterBus with nil client")
	}
}

func TestRedisClientLockCacheListsStreamsAndPubSub(t *testing.T) {
	redisURL := testRedisURL(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c1, err := Open(ctx, redisURL)
	if err != nil {
		t.Fatalf("Open c1 failed: %v", err)
	}
	defer c1.Close()
	c2, err := Open(ctx, redisURL)
	if err != nil {
		t.Fatalf("Open c2 failed: %v", err)
	}
	defer c2.Close()
	if os.Getenv("APEX_TEST_REDIS_URL") != "" {
		_ = c1.Raw().FlushDB(ctx).Err()
		t.Cleanup(func() {
			_ = c1.Raw().FlushDB(context.Background()).Err()
		})
	}

	// 1. Distributed session lock serialization across two clients.
	unlock1, err := c1.AcquireSessionLock(ctx, "default:bot:s1", 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireSessionLock c1 failed: %v", err)
	}
	var c2Acquired atomic.Bool
	c2Done := make(chan error, 1)
	go func() {
		u2, lerr := c2.AcquireSessionLock(ctx, "default:bot:s1", 5*time.Second)
		if lerr != nil {
			c2Done <- lerr
			return
		}
		c2Acquired.Store(true)
		u2()
		c2Done <- nil
	}()
	time.Sleep(80 * time.Millisecond)
	if c2Acquired.Load() {
		t.Fatal("c2 acquired session lock while c1 still held it")
	}
	unlock1()
	select {
	case err := <-c2Done:
		if err != nil {
			t.Fatalf("c2 AcquireSessionLock failed after c1 release: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for c2 to acquire lock after c1 release")
	}
	if !c2Acquired.Load() {
		t.Fatal("expected c2Acquired=true")
	}

	// 2. Cache Get/Set/Delete + invalidation Pub/Sub.
	invalCh := make(chan string, 4)
	go c2.SubscribeInvalidations(ctx, func(k string) { invalCh <- k })
	time.Sleep(60 * time.Millisecond)

	type sample struct {
		Name string `json:"name"`
	}
	if err := c1.SetJSON(ctx, "harness:default:bot", sample{Name: "v1"}, time.Minute); err != nil {
		t.Fatalf("SetJSON failed: %v", err)
	}
	var got sample
	hit, err := c2.GetJSON(ctx, "harness:default:bot", &got)
	if err != nil || !hit || got.Name != "v1" {
		t.Fatalf("GetJSON mismatch: hit=%v err=%v got=%+v", hit, err, got)
	}
	if err := c1.DeleteCache(ctx, "harness:default:bot"); err != nil {
		t.Fatalf("DeleteCache failed: %v", err)
	}
	select {
	case k := <-invalCh:
		if k != "harness:default:bot" {
			t.Fatalf("unexpected invalidation key %q", k)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for cache invalidation event")
	}

	// 3. Cross-replica cancel PSubscribe.
	cancelCh := make(chan string, 4)
	go c2.SubscribeCancels(ctx, func(rid string) { cancelCh <- rid })
	time.Sleep(60 * time.Millisecond)
	if err := c1.PublishCancel(ctx, "run-xyz-99"); err != nil {
		t.Fatalf("PublishCancel failed: %v", err)
	}
	select {
	case rid := <-cancelCh:
		if rid != "run-xyz-99" {
			t.Fatalf("unexpected cancel run id %q", rid)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for remote cancel pubsub event")
	}

	// 4. Atomic warm pool list push/pop/len.
	if err := c1.ListPush(ctx, "apex:sb:pool:default", "sbw-1"); err != nil {
		t.Fatalf("ListPush 1 failed: %v", err)
	}
	if err := c1.ListPush(ctx, "apex:sb:pool:default", "sbw-2"); err != nil {
		t.Fatalf("ListPush 2 failed: %v", err)
	}
	n, err := c2.ListLen(ctx, "apex:sb:pool:default")
	if err != nil || n != 2 {
		t.Fatalf("expected ListLen=2, got n=%d err=%v", n, err)
	}
	var wg sync.WaitGroup
	popped := make(chan string, 4)
	for range 2 {
		wg.Go(func() {
			if v, ok, perr := c2.ListPop(ctx, "apex:sb:pool:default"); perr == nil && ok {
				popped <- v
			}
		})
	}
	wg.Wait()
	close(popped)
	seen := map[string]bool{}
	for v := range popped {
		seen[v] = true
	}
	if len(seen) != 2 || !seen["sbw-1"] || !seen["sbw-2"] {
		t.Fatalf("expected atomic distinct pops, got %v", seen)
	}
	if _, ok, err := c2.ListPop(ctx, "apex:sb:pool:default"); err != nil || ok {
		t.Fatalf("expected empty list pop, got ok=%v err=%v", ok, err)
	}

	// 5. Run stream append + read replay + ClusterBus >16KB payload delivery.
	if err := c1.AppendRunStream(ctx, "run-1", 1, []byte(`{"type":"delta","seq":1,"content":"hi"}`), time.Minute); err != nil {
		t.Fatalf("AppendRunStream failed: %v", err)
	}
	if err := c1.AppendRunStream(ctx, "run-1", 5, []byte(`{"type":"message_commit","seq":5,"message_kind":"progress","content":"checking"}`), time.Minute); err != nil {
		t.Fatalf("AppendRunStream seq 5 failed: %v", err)
	}
	replayed, err := c2.ReadRunStream(ctx, "run-1", 1, 100)
	if err != nil || len(replayed) != 1 || !strings.Contains(string(replayed[0]), `"message_commit"`) {
		t.Fatalf("ReadRunStream(afterSeq=1) failed: len=%d err=%v", len(replayed), err)
	}
	busA, err := NewClusterBus(c1, "apex:ha:test", nil)
	if err != nil {
		t.Fatalf("NewClusterBus A: %v", err)
	}
	busB, err := NewClusterBus(c2, "apex:ha:test", nil)
	if err != nil {
		t.Fatalf("NewClusterBus B: %v", err)
	}
	if err := busA.Verify(ctx); err != nil {
		t.Fatalf("busA Verify: %v", err)
	}
	if busA.MaxPayloadBytes() < 1<<20 {
		t.Fatalf("expected >=1MB MaxPayloadBytes, got %d", busA.MaxPayloadBytes())
	}
	recvB := make(chan service.ClusterEnvelope, 4)
	go func() { _ = busB.Start(ctx, func(env service.ClusterEnvelope) { recvB <- env }) }()
	deadline := time.Now().Add(3 * time.Second)
	for !busB.Status().Ready && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if !busB.Status().Ready {
		t.Fatal("busB never became ready")
	}
	bigStatus := strings.Repeat("A", 16*1024)
	if err := busA.Publish(ctx, service.ClusterEnvelope{Kind: "large_test", RunID: "r1", Status: bigStatus}); err != nil {
		t.Fatalf("busA Publish 16KB failed: %v", err)
	}
	select {
	case env := <-recvB:
		if env.RunID != "r1" || len(env.Status) != len(bigStatus) {
			t.Fatalf("unexpected large envelope: run=%q len=%d", env.RunID, len(env.Status))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for 16KB envelope on busB")
	}
}
