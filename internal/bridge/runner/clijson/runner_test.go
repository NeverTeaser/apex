package clijson

import (
	"context"
	"testing"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestCLIJSONRunner(t *testing.T) {
	var evs []protocol.BridgeEvent
	if err := New(bridgecfg.Config{WorkspaceDir: t.TempDir()}).HandleTurn(context.Background(), "req-1", "sess-cli-1", "ping-cli", "", func(ev protocol.BridgeEvent) { evs = append(evs, ev) }); err != nil || len(evs) < 2 || evs[len(evs)-1].Type != protocol.EventDone || evs[len(evs)-1].SessionID != "sess-cli-1" {
		t.Fatalf("err=%v evs=%+v", err, evs)
	}
}

func TestCLIJSONRunnerCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- New(bridgecfg.Config{WorkspaceDir: t.TempDir(), CLICommand: `exec sleep 30`}).HandleTurn(ctx, "req-cancel-1", "sess-cancel", "wait", "", func(protocol.BridgeEvent) {})
	}()
	time.Sleep(80 * time.Millisecond)
	cancel()
	select {
	case err := <-errCh:
		if err == nil || ctx.Err() != context.Canceled {
			t.Fatalf("err=%v ctxErr=%v", err, ctx.Err())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel timeout")
	}
}

func TestCLIJSONUsageReporting(t *testing.T) {
	ws := t.TempDir()
	r := New(bridgecfg.Config{
		WorkspaceDir: ws,
		CLICommand: `printf '%s\n' ` +
			`'{"type":"session","session_id":"cli-s1"}' ` +
			`'{"type":"delta","content":"hello"}' ` +
			`'{"type":"usage","model":"custom-m1","input_tokens":120,"output_tokens":45,"cache_read_tokens":30}' ` +
			`'{"type":"result","content":" world","usage":{"input_tokens":10,"output_tokens":5}}'`,
	})
	var evs []protocol.BridgeEvent
	if err := r.HandleTurn(context.Background(), "req-1", "s1", "hi", "", func(ev protocol.BridgeEvent) {
		evs = append(evs, ev)
	}); err != nil {
		t.Fatalf("HandleTurn failed: %v", err)
	}
	var doneEv *protocol.BridgeEvent
	for i := range evs {
		if evs[i].Type == protocol.EventDone {
			doneEv = &evs[i]
		}
	}
	if doneEv == nil {
		t.Fatalf("missing EventDone: %+v", evs)
	}
	if doneEv.Meta["model"] != "custom-m1" {
		t.Fatalf("unexpected model: %+v", doneEv.Meta)
	}
	if doneEv.Meta["input_tokens"] != int64(130) || doneEv.Meta["output_tokens"] != int64(50) || doneEv.Meta["cache_read_tokens"] != int64(30) {
		t.Fatalf("unexpected usage meta: %+v", doneEv.Meta)
	}
}
