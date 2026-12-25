package app

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/artifact"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type fakeRunner struct {
	name string
	fn   func(context.Context, string, string, string, string, runtime.EmitFunc) error
}
type rtFunc func(*http.Request) (*http.Response, error)

func (f *fakeRunner) Name() string { return f.name }
func (f *fakeRunner) HandleTurn(c context.Context, r, s, m, mo string, e runtime.EmitFunc) error {
	return f.fn(c, r, s, m, mo, e)
}
func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func srvHTTP(t *testing.T, fn http.HandlerFunc) *httptest.Server {
	s := httptest.NewServer(fn)
	t.Cleanup(s.Close)
	return s
}
func waitCh(ch <-chan struct{}, d time.Duration) bool {
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}
func TestCancelRegistryAndSeenReqSet(t *testing.T) {
	reg, s := NewCancelRegistry(), NewSeenReqSet(3)
	ctx, cancel := context.WithCancel(context.Background())
	reg.Register("req-1", cancel)
	defer reg.Done("req-1")
	if !reg.Cancel("req-1") || ctx.Err() != context.Canceled || reg.Cancel("req-nonexistent") || reg.Cancel("") || !s.MarkSeen("") || !s.MarkSeen("r1") || s.MarkSeen("r1") || !s.MarkSeen("r2") || !s.MarkSeen("r3") || s.Len() != 3 || !s.MarkSeen("r4") || s.Len() != 3 || s.MarkSeen("r2") || s.MarkSeen("r3") || s.MarkSeen("r4") || !s.MarkSeen("r1") {
		t.Fatalf("cancel/seen failed: ctx=%v len=%d", ctx.Err(), s.Len())
	}
}
func TestPostEventWithRetry(t *testing.T) {
	for _, tc := range [][3]int{{1, 502, 2}, {0, 400, 1}} {
		var tries atomic.Int32
		tok, ev := "", protocol.BridgeEvent{}
		srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
			tok = r.Header.Get("X-Bridge-Token")
			if n := tries.Add(1); tc[0] == 0 || n == 1 {
				http.Error(w, "err", tc[1])
			} else {
				_ = json.NewDecoder(r.Body).Decode(&ev)
			}
		})
		if postEventWithRetry(context.Background(), srv.Client(), srv.URL, "tok-retry", protocol.BridgeEvent{ReqID: "req-r1", Type: protocol.EventDelta, Content: "hi"}); tries.Load() != int32(tc[2]) || (tc[0] == 1 && (tok != "tok-retry" || ev.ReqID != "req-r1" || ev.Content != "hi")) {
			t.Fatalf("code=%d tries=%d tok=%q ev=%+v", tc[1], tries.Load(), tok, ev)
		}
	}
}
func TestConnectAndServeTurnDedupProfileCancelAndAuth(t *testing.T) {
	wsDir, sendCh, t2Start, allDone := t.TempDir(), make(chan string, 10), make(chan struct{}), make(chan struct{})
	srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Bridge-Token") != "tok-bridge" {
			http.Error(w, "unauth", http.StatusUnauthorized)
		} else if r.URL.Path == "/internal/bridge/stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			for line := range sendCh {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", line)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
			}
		} else if r.URL.Path == "/internal/bridge/profile" && r.URL.Query().Get("id") == "agt-missing" {
			http.Error(w, "missing", 500)
		} else if r.URL.Path == "/internal/bridge/profile" {
			_ = json.NewEncoder(w).Encode(protocol.BridgeRuntimeProfile{ProfileID: r.URL.Query().Get("id"), AgentName: "分析师", TeamID: "team-from-profile", ConfigVersion: 3, Model: "gpt-5"})
		} else if r.URL.Path == "/internal/bridge/artifact" {
			_, _ = w.Write([]byte("csv,data\n1,2\n"))
		}
	})
	if err401 := connectAndServe(context.Background(), bridgecfg.Config{PlatformURL: srv.URL, BridgeToken: "wrong", Atespace: "default", TaskName: "t1"}, &fakeRunner{name: "builtin-react"}, nil, nil, func(protocol.BridgeEvent) {}, nil, nil); err401 == nil || !strings.Contains(err401.Error(), "HTTP 401") {
		t.Fatalf("expected 401, got %v", err401)
	}
	var mu sync.Mutex
	var doneCnt atomic.Int32
	emitted, calls, cc, tr, inS, pr := []protocol.BridgeEvent(nil), []string(nil), runtime.CollabContext{}, "", "", (*protocol.BridgeRuntimeProfile)(nil)
	emit := func(ev protocol.BridgeEvent) {
		runtime.WithLock(&mu, func() { emitted = append(emitted, ev) })
		if (ev.Type == protocol.EventDone || ev.Type == protocol.EventError) && doneCnt.Add(1) == 3 {
			close(allDone)
		}
	}
	runner := &fakeRunner{"builtin-react", func(ctx context.Context, reqID, _, msg, _ string, emit runtime.EmitFunc) error {
		runtime.WithLock(&mu, func() { calls = append(calls, reqID) })
		if reqID == "req-1" {
			runtime.WithLock(&mu, func() {
				cc, tr, pr, inS = runtime.CollabFrom(ctx), runtime.TraceIDFrom(ctx), runtime.RuntimeProfileFrom(ctx), msg
			})
			emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventDelta, Content: "ok"})
			emit(protocol.BridgeEvent{ReqID: reqID, Type: protocol.EventDone})
			return nil
		}
		close(t2Start)
		<-ctx.Done()
		return ctx.Err()
	}}
	cfg, errCh := bridgecfg.Config{PlatformURL: srv.URL, BridgeToken: "tok-bridge", Atespace: "default", TaskName: "worker-1", WorkspaceDir: wsDir}, make(chan error, 1)
	go func() {
		errCh <- connectAndServe(context.Background(), cfg, runner, artifact.NewPublisher(srv.URL, "tok-bridge", "default", "worker-1", wsDir), runtime.NewProfileManager(srv.URL, "tok-bridge"), emit, NewSeenReqSet(16).MarkSeen, NewCancelRegistry())
	}()
	push := func(ms ...protocol.DownlinkMessage) {
		for _, m := range ms {
			b, _ := json.Marshal(m)
			sendCh <- string(b)
		}
	}
	push(protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: "req-1", TraceID: "trace-99", SessionID: "sess/1", ProfileID: "agt-analyst", ConfigVersion: 3, CallDepth: 1, Content: "analyze data", InputArtifacts: []string{"tasks/default/up/outputs/data.csv"}}, protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: "req-1", Content: "dup"}, protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: "req-bad-prof", ProfileID: "agt-missing", Content: "fail"}, protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: "req-cancel", Content: "long"})
	if !waitCh(t2Start, 3*time.Second) || func() bool {
		push(protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: "req-cancel"})
		return !waitCh(allDone, 3*time.Second)
	}() {
		t.Fatal("timeout waiting for cancel/done")
	}
	close(sendCh)
	err := <-errCh
	mu.Lock()
	defer mu.Unlock()
	_, statErr := os.Stat(filepath.Join(wsDir, "inputs/data.csv"))
	var sawDone, sawProfErr, sawCancel bool
	for _, ev := range emitted {
		sawDone, sawProfErr, sawCancel = sawDone || (ev.ReqID == "req-1" && ev.Type == protocol.EventDone && ev.SessionID == runtime.NormalizeSessionKey("sess/1")), sawProfErr || (ev.ReqID == "req-bad-prof" && ev.Type == protocol.EventError && strings.Contains(ev.Error, "加载智能体配置失败")), sawCancel || (ev.ReqID == "req-cancel" && ev.Type == protocol.EventError && ev.Meta != nil && ev.Meta["canceled"] == true)
	}
	if err == nil || !strings.Contains(err.Error(), "stream closed") || len(calls) != 2 || tr != "trace-99" || pr == nil || pr.ProfileID != "agt-analyst" || statErr != nil || !strings.Contains(inS, "data.csv") || !strings.Contains(inS, "analyze data") || cc != (runtime.CollabContext{CallerAgentID: "agt-analyst", CallerAgentName: "分析师", TeamID: "team-from-profile", CallDepth: 1}) || !sawDone || !sawProfErr || !sawCancel {
		t.Fatalf("connectAndServe failed: err=%v calls=%v tr=%q cc=%+v flags=(%v,%v,%v)", err, calls, tr, cc, sawDone, sawProfErr, sawCancel)
	}
}
func TestRunGracefulShutdownDrainsEventWorker(t *testing.T) {
	conn, done, once := make(chan struct{}), make(chan struct{}), sync.Once{}
	srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/bridge/stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			once.Do(func() { close(conn) })
			<-r.Context().Done()
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	var runErr error
	go func() {
		runErr = Run(ctx, bridgecfg.Config{PlatformURL: srv.URL, BridgeToken: "tok", Atespace: "default", TaskName: "t-shutdown", WorkspaceDir: t.TempDir(), Runner: "tool-exec"})
		close(done)
	}()
	if !waitCh(conn, 3*time.Second) || func() bool { cancel(); return !waitCh(done, 3*time.Second) }() || runErr != nil {
		t.Fatalf("graceful shutdown failed: err=%v", runErr)
	}
	if err := Run(context.Background(), bridgecfg.Config{Runner: "builtin-react"}); err == nil || !strings.Contains(err.Error(), "unsupported sandbox bridge runner") {
		t.Fatalf("expected unsupported sandbox bridge runner error for legacy builtin-react, got %v", err)
	}
}
func TestINV15TurnPanicRecoveryAndEventCoalescingBatch(t *testing.T) {
	var gotErr protocol.BridgeEvent
	ctx, cancel := context.WithCancel(context.Background())
	runTurnSafe(context.Background(), ctx, cancel, protocol.DownlinkMessage{ReqID: "req-panic", SessionID: "s1"}, &fakeRunner{"panic", func(context.Context, string, string, string, string, runtime.EmitFunc) error { panic("boom") }}, nil, nil, func(ev protocol.BridgeEvent) { gotErr = ev }, NewCancelRegistry())
	var singles, batches atomic.Int32
	var merged string
	srv := srvHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/bridge/events/batch" {
			batches.Add(1)
			http.NotFound(w, r)
			return
		}
		singles.Add(1)
		var ev protocol.BridgeEvent
		_ = json.NewDecoder(r.Body).Decode(&ev)
		merged += runtime.If(ev.Type == protocol.EventDelta, ev.Content, "")
	})
	q, done, wd := make(chan queuedEvent, 16), make(chan struct{}), make(chan struct{})
	wctx, wcancel := context.WithCancel(context.Background())
	for _, it := range []queuedEvent{{ev: protocol.BridgeEvent{ReqID: "r1", SessionID: "s1", Type: protocol.EventDelta, Content: "hel"}}, {ev: protocol.BridgeEvent{ReqID: "r1", SessionID: "s1", Type: protocol.EventDelta, Content: "lo"}}, {ev: protocol.BridgeEvent{ReqID: "r1", SessionID: "s1", Type: protocol.EventDone}, done: wd}} {
		q <- it
	}
	go runEventWorker(wctx, srv.Client(), srv.URL, "tok", q, done)
	<-wd
	wcancel()
	<-done
	if gotErr.Type != protocol.EventError || !strings.Contains(gotErr.Error, "boom") || merged != "hello" || batches.Load() != 1 || singles.Load() != 2 {
		t.Fatalf("panic/coalesce: err=%+v merged=%q b=%d s=%d", gotErr, merged, batches.Load(), singles.Load())
	}
}
func TestProp_BUG15_SeenReqSetFIFORingExactness(t *testing.T) {
	type in struct {
		c   int
		ops []string
	}
	testutil.Check(t, "BUG-15 SeenReqSet FIFO ring", 315, 150, func(rng *rand.Rand) in {
		c, ops := 1+rng.Intn(32), make([]string, 1+rng.Intn(120))
		for i := range ops {
			ops[i] = runtime.If(rng.Intn(5) == 0, "", runtime.If(rng.Intn(2) == 0, fmt.Sprintf("k%d", rng.Intn(c*2+1)), testutil.RandIdent(rng, 2, 10)))
		}
		return in{c, ops}
	}, nil, func(tr in) error {
		s, ring := NewSeenReqSet(tr.c), []string(nil)
		for i, id := range tr.ops {
			got, want := s.MarkSeen(id), id == "" || !slices.Contains(ring, id)
			if id != "" && want {
				ring = append(ring[runtime.If(len(ring) == tr.c, 1, 0):], id)
			}
			if got != want || s.Len() != len(ring) || s.Len() > tr.c {
				return fmt.Errorf("step %d id=%q got=%v/%v len=%d/%d cap=%d", i, id, got, want, s.Len(), len(ring), tr.c)
			}
		}
		return nil
	})
}
func TestProp_BUG16_EventQueueClosesDoneOnCancel(t *testing.T) {
	testutil.Check(t, "BUG-16 eventQueue closes done on ctx.Done", 316, 60, func(rng *rand.Rand) []bool {
		m := make([]bool, 2+rng.Intn(100))
		for i := range m {
			m[i] = rng.Intn(2) == 0
		}
		m[len(m)-1] = true
		return m
	}, nil, func(m []bool) error {
		q, wDone, waiters := make(chan queuedEvent, len(m)+4), make(chan struct{}), []chan struct{}(nil)
		for i, w := range m[1:] {
			ch := runtime.If[chan struct{}](w, make(chan struct{}), nil)
			if ch != nil {
				waiters = append(waiters, ch)
			}
			q <- queuedEvent{ev: protocol.BridgeEvent{ReqID: fmt.Sprintf("r%d", i), Type: protocol.EventDone}, done: ch}
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if m[0] {
			cancel()
		}
		go runEventWorker(ctx, &http.Client{Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
			cancel()
			<-req.Context().Done()
			return nil, req.Context().Err()
		})}, "http://127.0.0.1", "tok", q, wDone)
		if !waitCh(wDone, 500*time.Millisecond) {
			return fmt.Errorf("worker hung")
		}
		for i, ch := range waiters {
			select {
			case <-ch:
			default:
				return fmt.Errorf("waiter %d not closed", i)
			}
		}
		return nil
	})
}
