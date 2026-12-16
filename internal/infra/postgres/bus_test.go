package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/service"
)

func TestPostgresClusterBusListenNotifyIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	h, s := pgT{t}, isolatedStore(t)()
	chName := fmt.Sprintf("apex_ha_t_%d", time.Now().UnixNano()%1_000_000_000)

	busA, err := NewClusterBus(s, chName, nil)
	h.noErr(err)
	h.noErr(busA.Verify(ctx))
	busB, err := NewClusterBus(s, chName, nil)
	h.noErr(err)
	h.noErr(busB.Verify(ctx))

	// Unreachable DSN must fail Verify immediately (never silently degrade).
	badBus, err := NewClusterBus(&Store{dsn: "postgres://invalid:invalid@127.0.0.1:1/nope?connect_timeout=1"}, chName, nil)
	h.noErr(err)
	if verr := badBus.Verify(ctx); verr == nil {
		t.Fatal("expected Verify to fail on unreachable postgres DSN")
	}

	gotA := make(chan service.ClusterEnvelope, 4)
	gotB := make(chan service.ClusterEnvelope, 4)

	go func() { _ = busA.Start(ctx, func(e service.ClusterEnvelope) { gotA <- e }) }()
	go func() { _ = busB.Start(ctx, func(e service.ClusterEnvelope) { gotB <- e }) }()

	// Wait briefly for both LISTEN connections to attach.
	deadline := time.Now().Add(3 * time.Second)
	for {
		h.noErr(busA.Publish(ctx, service.ClusterEnvelope{Kind: "bridge_online", Atespace: "default", Task: "ha-worker", Runner: "builtin-react"}))
		select {
		case env := <-gotB:
			h.chk(env.Kind == "bridge_online" && env.Task == "ha-worker" && env.Origin == busA.InstanceID(), "unexpected env on B: %+v", env)
			h.chk(busA.Status().Ready && busB.Status().Ready, "expected both buses ready: A=%+v B=%+v", busA.Status(), busB.Status())
			goto verifyNoSelfEcho
		case <-time.After(80 * time.Millisecond):
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for PG NOTIFY delivery from busA to busB")
			}
		}
	}

verifyNoSelfEcho:
	// Bus A must NOT echo its own notification back to itself.
	select {
	case selfEnv := <-gotA:
		t.Fatalf("busA unexpectedly received its own message: %+v", selfEnv)
	case <-time.After(150 * time.Millisecond):
	}
}
