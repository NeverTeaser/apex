package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type memClusterRouter struct {
	mu   sync.RWMutex
	subs map[string]func(ClusterEnvelope)
}

func newMemClusterRouter() *memClusterRouter {
	return &memClusterRouter{subs: map[string]func(ClusterEnvelope){}}
}

type memClusterBus struct {
	id     string
	router *memClusterRouter
}

func (b *memClusterBus) InstanceID() string { return b.id }

func (b *memClusterBus) Publish(_ context.Context, env ClusterEnvelope) error {
	if env.Origin == "" {
		env.Origin = b.id
	}
	b.router.mu.RLock()
	fns := make([]func(ClusterEnvelope), 0, len(b.router.subs))
	for id, fn := range b.router.subs {
		if id != b.id {
			fns = append(fns, fn)
		}
	}
	b.router.mu.RUnlock()
	for _, fn := range fns {
		fn(env)
	}
	return nil
}

func (b *memClusterBus) Start(ctx context.Context, onMessage func(ClusterEnvelope)) error {
	b.router.mu.Lock()
	b.router.subs[b.id] = onMessage
	b.router.mu.Unlock()
	<-ctx.Done()
	b.router.mu.Lock()
	delete(b.router.subs, b.id)
	b.router.mu.Unlock()
	return ctx.Err()
}

func TestMultiReplicaHABusRoutingAndLargeEventFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	meta := testutil.NewMemMeta()
	loader := func(lctx context.Context, runID string, seq int) (*domain.RunEventRecord, error) {
		evs, err := meta.ListRunEvents(lctx, runID, max(0, seq-1))
		if err != nil {
			return nil, err
		}
		for i := range evs {
			if evs[i].Seq == seq {
				return &evs[i], nil
			}
		}
		return nil, nil
	}

	router := newMemClusterRouter()
	hubA, hubB := NewSessionHub(), NewSessionHub()
	busA, busB := &memClusterBus{id: "replica-a", router: router}, &memClusterBus{id: "replica-b", router: router}
	hubA.WithClusterBus(busA, loader)
	hubB.WithClusterBus(busB, loader)
	go hubA.StartClusterSync(ctx)
	go hubB.StartClusterSync(ctx)
	time.Sleep(15 * time.Millisecond)

	// WaitForBridge on Replica A wakes when bridge connects to Replica B.
	waitDone := make(chan error, 1)
	go func() {
		wctx, wcancel := context.WithTimeout(ctx, 2*time.Second)
		defer wcancel()
		waitDone <- hubA.WaitForBridge(wctx, "default", "coder")
	}()
	time.Sleep(10 * time.Millisecond)

	sessB, unregB := hubB.RegisterBridge("default", "coder", "builtin-react")
	if err := <-waitDone; err != nil {
		t.Fatalf("WaitForBridge on replica A failed: %v", err)
	}
	if online, runner, _ := hubA.IsOnline("default", "coder"); !online || runner != "builtin-react" {
		t.Fatalf("expected replica A to see remote bridge online, got online=%v runner=%q", online, runner)
	}
	if hubA.OnlineBridgeCount() != 1 {
		t.Fatalf("expected OnlineBridgeCount=1 on replica A, got %d", hubA.OnlineBridgeCount())
	}

	// OpenRequest on Replica A forwards downlink to Replica B's bridge!
	evChA, cleanupA, err := hubA.OpenRequest("default", "coder", protocol.DownlinkMessage{
		Type: protocol.DownlinkUserMsg, ReqID: "run-ha-1", SessionID: "s1", Content: "hello across replicas",
	})
	if err != nil {
		t.Fatalf("OpenRequest on replica A: %v", err)
	}
	defer cleanupA()

	select {
	case dm := <-sessB.Downlink:
		if dm.ReqID != "run-ha-1" || dm.Content != "hello across replicas" {
			t.Fatalf("unexpected downlink on replica B: %+v", dm)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cross-replica downlink on replica B")
	}

	subChA, unsubA := hubA.SubscribeRun("run-ha-1")
	defer unsubA()

	// Normal event emitted on Replica B arrives on Replica A.
	ev1 := protocol.BridgeEvent{Atespace: "default", Task: "coder", ReqID: "run-ha-1", Type: protocol.EventDelta, Content: "part-1"}
	seq1, _ := meta.AppendRunEvent(ctx, "run-ha-1", ev1)
	hubB.EmitRunEvent(ev1, seq1, time.Now().UTC())

	// Oversized (>7KB) event triggers run_event_ref pointer + PG reload on Replica A!
	bigContent := strings.Repeat("Z", 8192)
	ev2 := protocol.BridgeEvent{Atespace: "default", Task: "coder", ReqID: "run-ha-1", Type: protocol.EventDelta, Content: bigContent}
	seq2, _ := meta.AppendRunEvent(ctx, "run-ha-1", ev2)
	hubB.EmitRunEvent(ev2, seq2, time.Now().UTC())

	ev3 := protocol.BridgeEvent{Atespace: "default", Task: "coder", ReqID: "run-ha-1", Type: protocol.EventDone}
	seq3, _ := meta.AppendRunEvent(ctx, "run-ha-1", ev3)
	hubB.EmitRunEvent(ev3, seq3, time.Now().UTC())

	got1, got2, got3 := <-evChA, <-evChA, <-evChA
	if got1.Content != "part-1" || got2.Content != bigContent || got3.Type != protocol.EventDone {
		t.Fatalf("unexpected events on replica A: len1=%d len2=%d type3=%s", len(got1.Content), len(got2.Content), got3.Type)
	}
	rec1, rec2, rec3 := <-subChA, <-subChA, <-subChA
	if rec1.Seq != 1 || rec2.Seq != 2 || len(rec2.Event.Content) != 8192 || rec3.EventType != protocol.EventDone {
		t.Fatalf("unexpected run records on replica A: %d %d %s", rec1.Seq, rec2.Seq, rec3.EventType)
	}

	// Cancel downlink from Replica A arrives on Replica B.
	if err := hubA.DispatchAsync("default", "coder", protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: "run-ha-cancel"}); err != nil {
		t.Fatalf("cross-replica cancel: %v", err)
	}
	select {
	case dm := <-sessB.Downlink:
		if dm.Type != protocol.DownlinkCancel || dm.ReqID != "run-ha-cancel" {
			t.Fatalf("unexpected cancel downlink: %+v", dm)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cross-replica cancel")
	}

	// Bridge disconnects on Replica B -> Replica A marks offline.
	unregB()
	if online, _, _ := hubA.IsOnline("default", "coder"); online {
		t.Fatalf("expected replica A to see bridge offline after unregister on replica B")
	}
}

type mockVerifiableBus struct {
	id        string
	verifyErr error
	ready     atomic.Bool
	lastErr   string
}

func (m *mockVerifiableBus) InstanceID() string                             { return m.id }
func (m *mockVerifiableBus) Publish(context.Context, ClusterEnvelope) error { return nil }
func (m *mockVerifiableBus) Start(ctx context.Context, _ func(ClusterEnvelope)) error {
	<-ctx.Done()
	return ctx.Err()
}
func (m *mockVerifiableBus) Verify(context.Context) error { return m.verifyErr }
func (m *mockVerifiableBus) Status() ClusterBusStatus {
	return ClusterBusStatus{Mode: "postgres", Enabled: true, Ready: m.ready.Load(), InstanceID: m.id, LastError: m.lastErr}
}

func TestEnableClusterBusFailFastAndReadyCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 1. Failing Verify returns error and does NOT silently attach or degrade to ready!
	svc := NewHubService(config.Config{HAMode: "postgres"}, nil, nil, nil, NewSessionHub(), nil, "")
	badBus := &mockVerifiableBus{id: "bad-1", verifyErr: errors.New("LISTEN rejected by pgbouncer")}
	if err := svc.EnableClusterBus(ctx, ctx, badBus); err == nil || !strings.Contains(err.Error(), "pgbouncer") {
		t.Fatalf("expected EnableClusterBus to fail fast on Verify error, got %v", err)
	}
	if ok, info := svc.ReadyCheck(ctx); ok || info["status"] != "not_ready" {
		t.Fatalf("expected ReadyCheck=not_ready when HA_MODE=postgres has no active bus, got ok=%v info=%+v", ok, info)
	}

	// 2. Passing Verify attaches bus; ReadyCheck tracks live bus Ready flag accurately.
	goodBus := &mockVerifiableBus{id: "good-1"}
	if err := svc.EnableClusterBus(ctx, ctx, goodBus); err != nil {
		t.Fatalf("unexpected EnableClusterBus error: %v", err)
	}
	if ok, _ := svc.ReadyCheck(ctx); ok {
		t.Fatalf("expected ReadyCheck=false while bus has not yet attached LISTEN")
	}
	goodBus.ready.Store(true)
	if ok, info := svc.ReadyCheck(ctx); !ok || info["status"] != "ready" {
		t.Fatalf("expected ReadyCheck=true once bus is connected, got ok=%v info=%+v", ok, info)
	}

	// 3. Local mode is ready without a cluster bus.
	localSvc := NewHubService(config.Config{HAMode: "local"}, nil, nil, nil, NewSessionHub(), nil, "")
	if ok, _ := localSvc.ReadyCheck(ctx); !ok {
		t.Fatalf("expected local mode ReadyCheck=true")
	}
}
