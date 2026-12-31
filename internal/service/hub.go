package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	BridgeSession struct {
		Task, Atespace, Runner  string
		Downlink                chan protocol.DownlinkMessage
		Done                    chan struct{}
		closeOnce               sync.Once
		ConnectedAt, LastActive time.Time
		ActiveReqs              int
		lastActiveNano          atomic.Int64
		lastSyncNano            int64
	}
	SessionHub struct {
		mu                 sync.RWMutex
		bridges            map[string]*BridgeSession
		remoteBridges      map[string]remoteBridgeState
		bus                ClusterBus
		eventLoader        runEventLoader
		eventSaver         runEventSaver
		onApprovalDecision func(approvalID string, approved bool, reason string)
		onSandboxCancel    func(execID string)
		waiters            map[string][]chan struct{}
		requests           map[string]chan protocol.BridgeEvent
		execAcks           map[string]chan struct{}
		activeRuns         map[string]int
		activeJobs         map[string]int
		asyncReqKey        map[string]string
		runMu              sync.RWMutex
		runSubs            map[string]map[chan domain.RunEventRecord]struct{}
		runDone            map[string][]chan struct{}
		runProg            map[string]*runProgressEntry
		runOrder           []string
	}
)

func (s *BridgeSession) Close() { s.closeOnce.Do(func() { close(s.Done) }) }
func (s *BridgeSession) touchNow() {
	now := time.Now()
	s.LastActive, s.lastSyncNano = now, now.UnixNano()
	s.lastActiveNano.Store(s.lastSyncNano)
}
func (s *BridgeSession) effectiveLastActive() time.Time {
	if ns := s.lastActiveNano.Load(); s.LastActive.UnixNano() == s.lastSyncNano && ns > 0 {
		return time.Unix(0, ns)
	}
	return s.LastActive
}
func NewSessionHub() *SessionHub {
	return &SessionHub{bridges: map[string]*BridgeSession{}, waiters: map[string][]chan struct{}{}, requests: map[string]chan protocol.BridgeEvent{}, activeRuns: map[string]int{}, activeJobs: map[string]int{}, asyncReqKey: map[string]string{}, runSubs: map[string]map[chan domain.RunEventRecord]struct{}{}, runDone: map[string][]chan struct{}{}, runProg: map[string]*runProgressEntry{}}
}
func sessionKey(atespace, task string) string { return cmp.Or(atespace, "default") + "/" + task }
func (h *SessionHub) decActiveRunLocked(key string) {
	if h.activeRuns[key]--; h.activeRuns[key] <= 0 {
		delete(h.activeRuns, key)
	}
}
func (h *SessionHub) RegisterBridge(atespace, task, runner string) (*BridgeSession, func()) {
	key, now := sessionKey(atespace, task), time.Now()
	sess := &BridgeSession{Task: task, Atespace: atespace, Runner: runner, Downlink: make(chan protocol.DownlinkMessage, 32), Done: make(chan struct{}), ConnectedAt: now, LastActive: now, lastSyncNano: now.UnixNano()}
	sess.lastActiveNano.Store(sess.lastSyncNano)
	h.mu.Lock()
	old, waiters := h.bridges[key], h.waiters[key]
	h.bridges[key] = sess
	delete(h.waiters, key)
	h.mu.Unlock()
	for _, ch := range waiters {
		close(ch)
	}
	if old != nil {
		old.Close()
	}
	if h.clusterBus() != nil {
		h.publishBus(ClusterEnvelope{Kind: haKindBridgeOnline, Atespace: cmp.Or(atespace, "default"), Task: task, Runner: runner})
	}
	return sess, func() {
		sess.Close()
		removed := false
		h.mu.Lock()
		if h.bridges[key] == sess {
			delete(h.bridges, key)
			delete(h.activeJobs, key)
			removed = true
		}
		h.mu.Unlock()
		if removed && h.clusterBus() != nil {
			h.publishBus(ClusterEnvelope{Kind: haKindBridgeOffline, Atespace: cmp.Or(atespace, "default"), Task: task})
		}
	}
}
func (h *SessionHub) DisconnectBridge(atespace, task string) {
	key := sessionKey(atespace, task)
	h.mu.Lock()
	sess := h.bridges[key]
	delete(h.bridges, key)
	delete(h.remoteBridges, key)
	delete(h.activeJobs, key)
	h.mu.Unlock()
	if sess != nil {
		sess.Close()
	}
	if h.clusterBus() != nil {
		h.publishBus(ClusterEnvelope{Kind: haKindBridgeOffline, Atespace: cmp.Or(atespace, "default"), Task: task})
	}
}

// CloseAllLocalBridges gracefully closes every local sandbox bridge SSE stream during pod shutdown
// so bridges immediately reconnect to healthy replicas and peers drop stale remote presence.
func (h *SessionHub) CloseAllLocalBridges() {
	if h == nil {
		return
	}
	h.mu.Lock()
	sessions := make([]*BridgeSession, 0, len(h.bridges))
	for key, sess := range h.bridges {
		sessions = append(sessions, sess)
		delete(h.bridges, key)
	}
	h.mu.Unlock()
	hasBus := h.clusterBus() != nil
	for _, sess := range sessions {
		sess.Close()
		if hasBus {
			h.publishBus(ClusterEnvelope{Kind: haKindBridgeOffline, Atespace: cmp.Or(sess.Atespace, "default"), Task: sess.Task})
		}
	}
}
func (h *SessionHub) HasActiveRun(atespace, task string) bool {
	if h == nil {
		return false
	}
	key := sessionKey(atespace, task)
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.activeRuns[key] > 0 || h.activeJobs[key] > 0
}
func (h *SessionHub) Counts() (onlineBridges, activeRuns int) {
	if h == nil {
		return 0, 0
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	seen := make(map[string]struct{}, len(h.bridges)+len(h.remoteBridges))
	for k := range h.bridges {
		seen[k] = struct{}{}
	}
	for k, rb := range h.remoteBridges {
		if time.Since(rb.LastSeen) <= haRemoteBridgeTTL {
			seen[k] = struct{}{}
		}
	}
	for _, cnt := range h.activeRuns {
		if cnt > 0 {
			activeRuns += cnt
		}
	}
	return len(seen), activeRuns
}
func (h *SessionHub) IsOnline(atespace, task string) (bool, string, time.Time) {
	key := sessionKey(atespace, task)
	h.mu.RLock()
	defer h.mu.RUnlock()
	if s := h.bridges[key]; s != nil {
		return true, s.Runner, s.effectiveLastActive()
	}
	if rb, ok := h.remoteBridges[key]; ok && time.Since(rb.LastSeen) <= haRemoteBridgeTTL {
		return true, rb.Runner, rb.LastSeen
	}
	return false, "", time.Time{}
}
func (h *SessionHub) WaitForBridge(ctx context.Context, atespace, task string) error {
	key := sessionKey(atespace, task)
	h.mu.Lock()
	if _, ok := h.bridges[key]; ok {
		h.mu.Unlock()
		return nil
	}
	if rb, ok := h.remoteBridges[key]; ok && time.Since(rb.LastSeen) <= haRemoteBridgeTTL {
		h.mu.Unlock()
		return nil
	}
	ch := make(chan struct{})
	h.waiters[key] = append(h.waiters[key], ch)
	h.mu.Unlock()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		// INV-12: Remove canceled waiter to avoid leaking channels.
		h.mu.Lock()
		if ws := slices.DeleteFunc(h.waiters[key], func(w chan struct{}) bool { return w == ch }); len(ws) == 0 {
			delete(h.waiters, key)
		} else {
			h.waiters[key] = ws
		}
		h.mu.Unlock()
		return ctx.Err()
	}
}
func (h *SessionHub) sendToBridge(atespace, task string, msg protocol.DownlinkMessage, onAcquire func(key string, sess *BridgeSession) func()) error {
	key := sessionKey(atespace, task)
	h.mu.Lock()
	sess, ok := h.bridges[key]
	if !ok {
		h.mu.Unlock()
		return fmt.Errorf("sandbox bridge for %s is offline", key)
	}
	sess.touchNow()
	onFull := onAcquire(key, sess)
	h.mu.Unlock()
	select {
	case sess.Downlink <- msg:
		return nil
	default:
		if onFull != nil {
			onFull()
		}
		return fmt.Errorf("sandbox downlink queue full for %s", key)
	}
}

// RegisterLocalRequest binds an in-process request channel (used by the stateless harness engine)
// without requiring a remote sandbox bridge tunnel.
func (h *SessionHub) RegisterLocalRequest(reqID string) (chan protocol.BridgeEvent, func()) {
	evCh := make(chan protocol.BridgeEvent, 128)
	h.mu.Lock()
	h.requests[reqID] = evCh
	h.mu.Unlock()
	var once sync.Once
	return evCh, func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.requests, reqID)
			h.mu.Unlock()
		})
	}
}

// OpenToolExec dispatches a single DownlinkExecTool message to a tool-exec sandbox bridge
// and registers a dedicated response channel keyed by msg.ExecID (isolated from parent ReqID).
func (h *SessionHub) OpenToolExec(atespace, sandboxTask string, msg protocol.DownlinkMessage) (chan protocol.BridgeEvent, func(), error) {
	execID := strings.TrimSpace(msg.ExecID)
	if execID == "" {
		return nil, nil, fmt.Errorf("exec_id is required")
	}
	evCh := make(chan protocol.BridgeEvent, 64)
	var cleanup func()
	err := h.sendToBridge(atespace, sandboxTask, msg, func(key string, sess *BridgeSession) func() {
		h.requests[execID] = evCh
		sess.ActiveReqs++
		h.activeRuns[key]++
		var once sync.Once
		cleanup = func() {
			once.Do(func() {
				h.mu.Lock()
				delete(h.requests, execID)
				sess.ActiveReqs = max(0, sess.ActiveReqs-1)
				h.decActiveRunLocked(key)
				sess.touchNow()
				h.mu.Unlock()
			})
		}
		return cleanup
	})
	if err == nil {
		return evCh, cleanup, nil
	}
	key := sessionKey(atespace, sandboxTask)
	h.mu.Lock()
	hasBus := h.bus != nil
	rb, hasRemote := h.remoteBridges[key]
	if hasBus && hasRemote && time.Since(rb.LastSeen) <= haRemoteBridgeTTL {
		h.requests[execID] = evCh
		h.activeRuns[key]++
		var once sync.Once
		cleanup = func() {
			once.Do(func() {
				h.mu.Lock()
				delete(h.requests, execID)
				h.decActiveRunLocked(key)
				h.mu.Unlock()
			})
		}
		h.mu.Unlock()
		ackCh, unregisterAck := h.registerToolExecAck(execID)
		if perr := h.publishDownlinkViaBus(atespace, sandboxTask, msg); perr != nil {
			unregisterAck()
			cleanup()
			return nil, nil, perr
		}
		if aerr := h.waitToolExecAck(key, ackCh, unregisterAck); aerr != nil {
			cleanup()
			return nil, nil, aerr
		}
		return evCh, cleanup, nil
	}
	h.mu.Unlock()
	return nil, nil, err
}

func (h *SessionHub) OpenRequest(atespace, task string, msg protocol.DownlinkMessage) (chan protocol.BridgeEvent, func(), error) {
	evCh := make(chan protocol.BridgeEvent, 128)
	var cleanup func()
	err := h.sendToBridge(atespace, task, msg, func(key string, sess *BridgeSession) func() {
		h.requests[msg.ReqID] = evCh
		sess.ActiveReqs++
		h.activeRuns[key]++
		var once sync.Once
		cleanup = func() {
			once.Do(func() {
				h.mu.Lock()
				delete(h.requests, msg.ReqID)
				sess.ActiveReqs = max(0, sess.ActiveReqs-1)
				h.decActiveRunLocked(key)
				sess.touchNow()
				h.mu.Unlock()
			})
		}
		return cleanup
	})
	if err == nil {
		return evCh, cleanup, nil
	}
	// Cross-replica fallback when the bridge tunnel is hosted on a peer replica.
	key := sessionKey(atespace, task)
	h.mu.Lock()
	hasBus := h.bus != nil
	rb, hasRemote := h.remoteBridges[key]
	if hasBus && hasRemote && time.Since(rb.LastSeen) <= haRemoteBridgeTTL {
		h.requests[msg.ReqID] = evCh
		h.activeRuns[key]++
		var once sync.Once
		cleanup = func() {
			once.Do(func() {
				h.mu.Lock()
				delete(h.requests, msg.ReqID)
				h.decActiveRunLocked(key)
				h.mu.Unlock()
			})
		}
		h.mu.Unlock()
		if perr := h.publishDownlinkViaBus(atespace, task, msg); perr != nil {
			cleanup()
			return nil, nil, perr
		}
		return evCh, cleanup, nil
	}
	h.mu.Unlock()
	return nil, nil, err
}
func (h *SessionHub) dispatchLocal(atespace, task string, msg protocol.DownlinkMessage) error {
	return h.sendToBridge(atespace, task, msg, func(key string, _ *BridgeSession) func() {
		if msg.Type == protocol.DownlinkUserMsg && msg.ReqID != "" {
			h.activeRuns[key]++
			h.asyncReqKey[msg.ReqID] = key
			return func() { h.releaseAsyncRun(msg.ReqID) }
		}
		return nil
	})
}
func (h *SessionHub) DispatchAsync(atespace, task string, msg protocol.DownlinkMessage) error {
	err := h.dispatchLocal(atespace, task, msg)
	if err == nil || h.clusterBus() == nil {
		return err
	}
	key := sessionKey(atespace, task)
	h.mu.RLock()
	rb, hasRemote := h.remoteBridges[key]
	remoteFresh := hasRemote && time.Since(rb.LastSeen) <= haRemoteBridgeTTL
	h.mu.RUnlock()
	if remoteFresh || msg.Type != protocol.DownlinkUserMsg {
		return h.publishDownlinkViaBus(atespace, task, msg)
	}
	return err
}
func (h *SessionHub) releaseAsyncRun(reqID string) {
	if reqID == "" {
		return
	}
	h.mu.Lock()
	if key, ok := h.asyncReqKey[reqID]; ok {
		delete(h.asyncReqKey, reqID)
		h.decActiveRunLocked(key)
		if s := h.bridges[key]; s != nil {
			s.touchNow()
		}
	}
	h.mu.Unlock()
}
func (h *SessionHub) isIdleLocked(key string, s *BridgeSession, cutoff time.Time) bool {
	return s != nil && s.ActiveReqs == 0 && h.activeRuns[key] == 0 && s.effectiveLastActive().Before(cutoff)
}
func (h *SessionHub) IdleBridges(maxIdle time.Duration) (out [][2]string) {
	cutoff := time.Now().Add(-maxIdle)
	h.mu.RLock()
	defer h.mu.RUnlock()
	for key, s := range h.bridges {
		appendIf(&out, h.isIdleLocked(key, s, cutoff), [2]string{s.Atespace, s.Task})
	}
	return out
}
func (h *SessionHub) IsStillIdle(atespace, task string, maxIdle time.Duration) bool {
	key := sessionKey(atespace, task)
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.isIdleLocked(key, h.bridges[key], time.Now().Add(-maxIdle))
}
func (h *SessionHub) ActiveRunsForTenant(atespace string) int {
	prefix := cmp.Or(atespace, "default") + "/"
	h.mu.RLock()
	defer h.mu.RUnlock()
	total := 0
	for k, n := range h.activeRuns {
		if len(k) > len(prefix) && k[:len(prefix)] == prefix {
			total += n
		}
	}
	return total
}
func (h *SessionHub) TotalActiveRuns() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	total := 0
	for _, n := range h.activeRuns {
		total += n
	}
	return total
}
func (h *SessionHub) OnlineBridgesForTenant(atespace string) int {
	ns := cmp.Or(atespace, "default")
	prefix := ns + "/"
	cutoff := time.Now().Add(-haRemoteBridgeTTL)
	h.mu.RLock()
	defer h.mu.RUnlock()
	total := 0
	for _, s := range h.bridges {
		if cmp.Or(s.Atespace, "default") == ns {
			total++
		}
	}
	for k, rb := range h.remoteBridges {
		if _, local := h.bridges[k]; !local && len(k) > len(prefix) && k[:len(prefix)] == prefix && !rb.LastSeen.Before(cutoff) {
			total++
		}
	}
	return total
}
func (h *SessionHub) OnlineBridgeCount() int {
	cutoff := time.Now().Add(-haRemoteBridgeTTL)
	h.mu.RLock()
	defer h.mu.RUnlock()
	total := len(h.bridges)
	for k, rb := range h.remoteBridges {
		if _, local := h.bridges[k]; !local && !rb.LastSeen.Before(cutoff) {
			total++
		}
	}
	return total
}
func (h *SessionHub) CloseAllBridges() {
	h.mu.Lock()
	sessions := make([]*BridgeSession, 0, len(h.bridges))
	for _, s := range h.bridges {
		sessions = append(sessions, s)
	}
	clear(h.bridges)
	h.mu.Unlock()
	for _, s := range sessions {
		s.Close()
	}
}
