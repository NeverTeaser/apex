package service

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/turn"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	RunProgress struct {
		EventCount, LastSeq, StepCount int
		FirstActivity, LastActivity    time.Time
		LastPhase, LastStep, Status    string
	}
	runProgressEntry struct {
		eventCount, firstActNs, lastActNs, lastSeq, stepCount atomic.Int64
		lastPhase, lastStep, status                           atomic.Value
	}
)

var eventStepLabels = map[string]string{
	protocol.EventThinking: "thinking",
	protocol.EventDelta:    "generating response",
	protocol.EventArtifact: "publishing artifact",
	protocol.EventDone:     "completed",
	protocol.EventError:    "error",
}

func (e *runProgressEntry) snapshot() RunProgress {
	phase, _ := e.lastPhase.Load().(string)
	step, _ := e.lastStep.Load().(string)
	st, _ := e.status.Load().(string)
	fns, ns := e.firstActNs.Load(), e.lastActNs.Load()
	return RunProgress{
		EventCount:    int(e.eventCount.Load()),
		FirstActivity: pick(fns > 0, time.Unix(0, fns), time.Time{}),
		LastActivity:  pick(ns > 0, time.Unix(0, ns), time.Time{}),
		LastPhase:     phase,
		LastStep:      step,
		StepCount:     int(e.stepCount.Load()),
		Status:        st,
		LastSeq:       int(e.lastSeq.Load()),
	}
}

func terminalStatusFor(evType string, meta map[string]any) string {
	if evType == protocol.EventDone {
		return "completed"
	} else if evType == protocol.EventError {
		c, _ := meta["canceled"].(bool)
		return pick(c, "canceled", "failed")
	}
	return ""
}

func sendGuaranteed[T any](ch chan T, v T, guaranteed bool, attempts int) {
	for i := range pick(guaranteed, attempts+1, 1) {
		if i > 0 {
			// Make room so terminal EventDone/EventError is never silently dropped (INV-11).
			select {
			case <-ch:
			default:
			}
		}
		select {
		case ch <- v:
			return
		default:
		}
	}
}

func (h *SessionHub) publishEventLocal(ev protocol.BridgeEvent) {
	key, now, isTerminal := sessionKey(ev.Atespace, ev.Task), time.Now(), ev.Type == protocol.EventDone || ev.Type == protocol.EventError
	if (ev.Type == protocol.EventToolExecDone || ev.Type == protocol.EventToolOutput) && ev.ExecID != "" {
		h.mu.RLock()
		s, ch := h.bridges[key], h.requests[ev.ExecID]
		if s != nil {
			s.lastActiveNano.Store(now.UnixNano())
		}
		h.mu.RUnlock()
		if ch != nil {
			sendGuaranteed(ch, ev, ev.Type == protocol.EventToolExecDone, 4)
		}
		return
	}
	h.mu.RLock()
	s, ch := h.bridges[key], h.requests[ev.ReqID]
	if s != nil {
		s.lastActiveNano.Store(now.UnixNano())
	}
	needRunner := s != nil && ev.Runner != "" && s.Runner != ev.Runner
	h.mu.RUnlock()
	if needRunner {
		h.mu.Lock()
		if cur := h.bridges[key]; cur != nil {
			cur.Runner = ev.Runner
		}
		h.mu.Unlock()
	}
	if ev.ReqID != "" {
		if isTerminal {
			h.releaseAsyncRun(ev.ReqID)
		}
		h.recordProgress(ev, now)
	}
	if ch != nil {
		sendGuaranteed(ch, ev, isTerminal, 4)
	}
}

func (h *SessionHub) PublishEvent(ev protocol.BridgeEvent) {
	h.publishEventLocal(ev)
}

func stepLabelForEvent(ev protocol.BridgeEvent) string {
	if _, sum := turn.SummarizeEvent(ev); sum != "" {
		return sum
	}
	return cmp.Or(eventStepLabels[ev.Type], ev.Type)
}

func (h *SessionHub) ensureRunProgLocked(runID string) *runProgressEntry {
	if p := h.runProg[runID]; p != nil {
		return p
	}
	p := &runProgressEntry{}
	p.status.Store("running")
	h.runProg[runID], h.runOrder = p, append(h.runOrder, runID)
	if len(h.runOrder) > 4096 {
		delete(h.runProg, h.runOrder[0])
		h.runOrder = h.runOrder[1:]
	}
	return p
}

func (h *SessionHub) recordProgress(ev protocol.BridgeEvent, now time.Time) {
	ts := nonZeroTime(ev.Timestamp, now)
	seq, _ := ev.Meta["seq"].(int)
	h.runMu.RLock()
	p := h.runProg[ev.ReqID]
	h.runMu.RUnlock()
	if p == nil {
		h.runMu.Lock()
		p = h.ensureRunProgLocked(ev.ReqID)
		h.runMu.Unlock()
	}
	p.eventCount.Add(1)
	p.firstActNs.CompareAndSwap(0, ts.UnixNano())
	p.lastActNs.Store(ts.UnixNano())
	phase, sum := turn.SummarizeEvent(ev)
	if phase != "" {
		p.lastPhase.Store(phase)
	}
	p.lastStep.Store(cmp.Or(sum, stepLabelForEvent(ev)))
	if ev.Step > 0 {
		for cur := p.stepCount.Load(); int64(ev.Step) > cur; cur = p.stepCount.Load() {
			if p.stepCount.CompareAndSwap(cur, int64(ev.Step)) {
				break
			}
		}
	}
	if int64(seq) > p.lastSeq.Load() {
		p.lastSeq.Store(int64(seq))
	}
	if st := terminalStatusFor(ev.Type, ev.Meta); st != "" {
		p.status.Store(st)
	}
}

func (h *SessionHub) finishRunLocked(runID, status string) []chan struct{} {
	p := h.ensureRunProgLocked(runID)
	p.status.Store(status)
	waiters := h.runDone[runID]
	delete(h.runDone, runID)
	return waiters
}

func (h *SessionHub) publishRunRecordLocal(rec domain.RunEventRecord) {
	termSt := terminalStatusFor(rec.EventType, rec.Event.Meta)
	h.runMu.Lock()
	targets := slices.Collect(maps.Keys(h.runSubs[rec.RunID]))
	var waiters []chan struct{}
	if termSt != "" {
		waiters = h.finishRunLocked(rec.RunID, termSt)
	}
	h.runMu.Unlock()
	for _, ch := range targets {
		sendGuaranteed(ch, rec, termSt != "", 1)
	}
	for _, ch := range waiters {
		close(ch)
	}
}

func (h *SessionHub) PublishRunRecord(rec domain.RunEventRecord) {
	h.publishRunRecordLocal(rec)
}

func (h *SessionHub) markRunTerminalLocal(runID, status string) {
	if runID == "" {
		return
	}
	h.releaseAsyncRun(runID)
	h.runMu.Lock()
	waiters := h.finishRunLocked(runID, status)
	h.runMu.Unlock()
	for _, ch := range waiters {
		close(ch)
	}
}

func (h *SessionHub) MarkRunTerminal(runID, status string) {
	h.markRunTerminalLocal(runID, status)
	if runID != "" && h.clusterBus() != nil {
		h.publishBus(ClusterEnvelope{Kind: haKindRunTerminal, RunID: runID, Status: status})
	}
}

func (h *SessionHub) SubscribeRun(runID string) (<-chan domain.RunEventRecord, func()) {
	ch := make(chan domain.RunEventRecord, 128)
	h.runMu.Lock()
	if h.runSubs[runID] == nil {
		h.runSubs[runID] = map[chan domain.RunEventRecord]struct{}{}
	}
	h.runSubs[runID][ch] = struct{}{}
	h.runMu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.runMu.Lock()
			if m := h.runSubs[runID]; m != nil {
				delete(m, ch)
				if len(m) == 0 {
					delete(h.runSubs, runID)
				}
			}
			h.runMu.Unlock()
		})
	}
}

func (h *SessionHub) WaitRunDone(ctx context.Context, runID string, timeout time.Duration) {
	h.runMu.Lock()
	if p := h.runProg[runID]; p != nil {
		if st, _ := p.status.Load().(string); st != "" && st != "running" {
			h.runMu.Unlock()
			return
		}
	}
	ch := make(chan struct{})
	h.runDone[runID] = append(h.runDone[runID], ch)
	h.runMu.Unlock()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
	case <-ctx.Done():
	}
	h.runMu.Lock()
	if ws := slices.DeleteFunc(h.runDone[runID], func(w chan struct{}) bool { return w == ch }); len(ws) == 0 {
		delete(h.runDone, runID)
	} else {
		h.runDone[runID] = ws
	}
	h.runMu.Unlock()
}

func (h *SessionHub) GetRunProgress(runID string) (RunProgress, bool) {
	h.runMu.RLock()
	p := h.runProg[runID]
	h.runMu.RUnlock()
	if p == nil {
		return RunProgress{}, false
	}
	return p.snapshot(), true
}

// SetBridgeActiveJobs records the latest background shell job count reported by a sandbox bridge.
func (h *SessionHub) SetBridgeActiveJobs(atespace, task string, count int) {
	if h == nil || strings.TrimSpace(task) == "" {
		return
	}
	key := sessionKey(atespace, task)
	h.mu.Lock()
	if h.activeJobs == nil {
		h.activeJobs = map[string]int{}
	}
	if count > 0 {
		h.activeJobs[key] = count
		if sess := h.bridges[key]; sess != nil {
			sess.touchNow()
		}
	} else {
		delete(h.activeJobs, key)
	}
	h.mu.Unlock()
}
