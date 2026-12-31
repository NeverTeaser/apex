package service

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type SandboxStreamEvent struct {
	Type             string                  `json:"type"`
	ExecID           string                  `json:"exec_id"`
	Stream           string                  `json:"stream,omitempty"`
	Content          string                  `json:"content,omitempty"`
	Status           string                  `json:"status,omitempty"`
	ExitCode         *int                    `json:"exit_code,omitempty"`
	CommitStatus     string                  `json:"commit_status,omitempty"`
	CommittedVersion int64                   `json:"committed_version,omitempty"`
	Error            string                  `json:"error,omitempty"`
	Artifacts        []protocol.ArtifactInfo `json:"artifacts,omitempty"`
	Timestamp        time.Time               `json:"timestamp"`
}

type liveSandboxExec struct {
	mu            sync.Mutex
	exec          domain.SandboxExecution
	cancel        context.CancelFunc
	done          chan struct{}
	doneOnce      sync.Once
	history       []SandboxStreamEvent
	subs          map[int]chan SandboxStreamEvent
	nextSub       int
	uploadedBlobs map[string]int64
}

func newLiveSandboxExec(exec domain.SandboxExecution, cancel context.CancelFunc) *liveSandboxExec {
	return &liveSandboxExec{
		exec:          exec,
		cancel:        cancel,
		done:          make(chan struct{}),
		subs:          map[int]chan SandboxStreamEvent{},
		uploadedBlobs: map[string]int64{},
	}
}

func (l *liveSandboxExec) recordUploadedBlob(sha string, sizeBytes int64) {
	l.mu.Lock()
	l.uploadedBlobs[sha] = max(sizeBytes, 0)
	l.mu.Unlock()
}

func (l *liveSandboxExec) uploadedBlobSize(sha string) (int64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	sz, ok := l.uploadedBlobs[sha]
	return sz, ok
}

func (l *liveSandboxExec) snapshotUploadedBlobs() map[string]int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return maps.Clone(l.uploadedBlobs)
}

func (l *liveSandboxExec) publish(ev SandboxStreamEvent) {
	l.mu.Lock()
	if len(l.history) < 256 {
		l.history = append(l.history, ev)
	}
	for _, ch := range l.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	l.mu.Unlock()
}

func (l *liveSandboxExec) terminalEvent() SandboxStreamEvent {
	l.mu.Lock()
	exec := l.exec
	l.mu.Unlock()
	return SandboxStreamEvent{
		Type:             "done",
		ExecID:           exec.ExecID,
		Status:           exec.Status,
		ExitCode:         exec.ExitCode,
		CommitStatus:     exec.CommitStatus,
		CommittedVersion: exec.CommittedVersion,
		Error:            cmp.Or(exec.Error, exec.CommitError),
		Artifacts:        exec.Artifacts,
		Timestamp:        time.Now().UTC(),
	}
}

func (l *liveSandboxExec) finish(exec domain.SandboxExecution) {
	l.mu.Lock()
	l.exec = exec
	termEv := SandboxStreamEvent{
		Type:             "done",
		ExecID:           exec.ExecID,
		Status:           exec.Status,
		ExitCode:         exec.ExitCode,
		CommitStatus:     exec.CommitStatus,
		CommittedVersion: exec.CommittedVersion,
		Error:            cmp.Or(exec.Error, exec.CommitError),
		Artifacts:        exec.Artifacts,
		Timestamp:        time.Now().UTC(),
	}
	l.history = append(l.history, termEv)
	for _, ch := range l.subs {
		select {
		case ch <- termEv:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- termEv:
			default:
			}
		}
	}
	l.mu.Unlock()
	l.doneOnce.Do(func() { close(l.done) })
}

func (l *liveSandboxExec) subscribe() ([]SandboxStreamEvent, <-chan SandboxStreamEvent, <-chan struct{}, func()) {
	l.mu.Lock()
	id := l.nextSub
	l.nextSub++
	ch := make(chan SandboxStreamEvent, 64)
	l.subs[id] = ch
	hist := slices.Clone(l.history)
	l.mu.Unlock()
	return hist, ch, l.done, func() {
		l.mu.Lock()
		delete(l.subs, id)
		l.mu.Unlock()
	}
}

func (l *liveSandboxExec) snapshot() domain.SandboxExecution {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.exec
}

func (s *HubService) registerLiveSandboxExec(execID string, l *liveSandboxExec) {
	s.sandboxExecMu.Lock()
	if s.sandboxExecs == nil {
		s.sandboxExecs = map[string]*liveSandboxExec{}
	}
	s.sandboxExecs[execID] = l
	s.sandboxExecMu.Unlock()
}

func (s *HubService) getLiveSandboxExec(execID string) *liveSandboxExec {
	s.sandboxExecMu.Lock()
	defer s.sandboxExecMu.Unlock()
	return s.sandboxExecs[execID]
}

func (s *HubService) cleanupLiveSandboxExecAfter(execID string, d time.Duration) {
	s.goBackground(func() {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
		case <-s.shutdownCh:
		}
		s.sandboxExecMu.Lock()
		delete(s.sandboxExecs, execID)
		s.sandboxExecMu.Unlock()
	})
}

func isSandboxExecTerminal(status string) bool {
	switch status {
	case domain.SandboxExecSucceeded, domain.SandboxExecFailed, domain.SandboxExecCanceled, domain.SandboxExecTimedOut, domain.SandboxExecUnknown:
		return true
	default:
		return false
	}
}

func (s *HubService) waitForSandboxExec(ctx context.Context, initial domain.SandboxExecution, waitSec int) domain.SandboxExecution {
	if waitSec <= 0 || isSandboxExecTerminal(initial.Status) {
		return initial
	}
	deadline := time.Now().Add(time.Duration(waitSec) * time.Second)
	if live := s.getLiveSandboxExec(initial.ExecID); live != nil {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		select {
		case <-live.done:
			return live.snapshot()
		case <-timer.C:
			return live.snapshot()
		case <-ctx.Done():
			return live.snapshot()
		}
	}
	// Cross-replica or pre-registration fallback: poll persisted status until terminal or deadline.
	st, ok := s.sandboxExecutionStore()
	if !ok {
		return initial
	}
	cur := initial
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for time.Now().Before(deadline) {
		if live := s.getLiveSandboxExec(initial.ExecID); live != nil {
			rem := time.Until(deadline)
			if rem <= 0 {
				return live.snapshot()
			}
			timer := time.NewTimer(rem)
			select {
			case <-live.done:
				timer.Stop()
				return live.snapshot()
			case <-timer.C:
				return live.snapshot()
			case <-ctx.Done():
				timer.Stop()
				return live.snapshot()
			}
		}
		if rec, err := st.GetSandboxExecution(ctx, initial.ExecID); err == nil && rec != nil {
			cur = *rec
			if isSandboxExecTerminal(cur.Status) {
				return cur
			}
		}
		select {
		case <-ctx.Done():
			return cur
		case <-ticker.C:
		}
	}
	return cur
}

func (s *HubService) ListSandboxExecutions(ctx context.Context, atespace string, limit int) ([]domain.SandboxExecution, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) ([]domain.SandboxExecution, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return nil, err
		}
		st, ok := s.sandboxExecutionStore()
		if !ok {
			return []domain.SandboxExecution{}, nil
		}
		callerID, endUserID := callerScopeOf(ctx)
		filterCaller, filterEU := callerID, endUserID
		if domain.IsAdmin(ctx) && endUserID == "" {
			filterCaller, filterEU = "", "*"
		}
		items, err := st.ListSandboxExecutions(ctx, ns, filterCaller, filterEU, limit)
		if err != nil {
			return nil, errUp(err)
		}
		return nonNil(items), nil
	})
}

func (s *HubService) GetSandboxExecution(ctx context.Context, atespace, execID string) (domain.SandboxExecution, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) (domain.SandboxExecution, error) {
		if err := s.checkStandaloneAPIKeyAllowed(ctx); err != nil {
			return domain.SandboxExecution{}, err
		}
		id := strings.TrimSpace(execID)
		if id == "" {
			return domain.SandboxExecution{}, errInvalid("exec_id 不能为空")
		}
		if live := s.getLiveSandboxExec(id); live != nil {
			snap := live.snapshot()
			if err := s.checkSandboxExecOwner(ctx, ns, snap); err != nil {
				return domain.SandboxExecution{}, err
			}
			return snap, nil
		}
		st, ok := s.sandboxExecutionStore()
		if !ok {
			return domain.SandboxExecution{}, errNotFound("执行记录 %q 不存在", id)
		}
		rec, err := st.GetSandboxExecution(ctx, id)
		if err != nil {
			return domain.SandboxExecution{}, errUp(err)
		}
		if rec == nil {
			return domain.SandboxExecution{}, errNotFound("执行记录 %q 不存在", id)
		}
		if err := s.checkSandboxExecOwner(ctx, ns, *rec); err != nil {
			return domain.SandboxExecution{}, err
		}
		return *rec, nil
	})
}

func (s *HubService) cancelLocalSandboxExec(execID string) {
	if live := s.getLiveSandboxExec(execID); live != nil && live.cancel != nil {
		live.cancel()
	}
}

func (s *HubService) CancelSandboxExec(ctx context.Context, atespace, execID string) (domain.SandboxExecution, error) {
	rec, err := s.GetSandboxExecution(ctx, atespace, execID)
	if err != nil {
		return domain.SandboxExecution{}, err
	}
	if live := s.getLiveSandboxExec(rec.ExecID); live != nil && live.cancel != nil {
		live.cancel()
		return live.snapshot(), nil
	}
	if !isSandboxExecTerminal(rec.Status) {
		if s.hub != nil {
			s.hub.PublishSandboxCancel(rec.ExecID)
			if rec.Status == domain.SandboxExecRunning && rec.SandboxTask != "" {
				_ = s.hub.DispatchAsync(rec.Atespace, rec.SandboxTask, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: rec.ExecID})
			}
		}
	}
	return rec, nil
}

func sandboxTerminalStreamEvent(rec domain.SandboxExecution) SandboxStreamEvent {
	return SandboxStreamEvent{
		Type: "done", ExecID: rec.ExecID, Status: rec.Status, ExitCode: rec.ExitCode,
		CommitStatus: rec.CommitStatus, CommittedVersion: rec.CommittedVersion,
		Error: cmp.Or(rec.Error, rec.CommitError), Artifacts: rec.Artifacts, Timestamp: rec.UpdatedAt,
	}
}

func (s *HubService) SubscribeSandboxExec(ctx context.Context, atespace, execID string) ([]SandboxStreamEvent, <-chan SandboxStreamEvent, <-chan struct{}, func() SandboxStreamEvent, func(), error) {
	rec, err := s.GetSandboxExecution(ctx, atespace, execID)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if live := s.getLiveSandboxExec(rec.ExecID); live != nil {
		hist, ch, done, unsub := live.subscribe()
		return hist, ch, done, live.terminalEvent, unsub, nil
	}
	if isSandboxExecTerminal(rec.Status) {
		closedDone := make(chan struct{})
		close(closedDone)
		var replay []SandboxStreamEvent
		if rec.Output != "" {
			replay = append(replay, SandboxStreamEvent{Type: "output", ExecID: rec.ExecID, Stream: "stdout", Content: rec.Output, Timestamp: rec.UpdatedAt})
		}
		term := sandboxTerminalStreamEvent(rec)
		replay = append(replay, term)
		return replay, nil, closedDone, func() SandboxStreamEvent { return term }, func() {}, nil
	}
	// Cross-replica live execution: poll persisted execution state until terminal or unsubscribed.
	st, ok := s.sandboxExecutionStore()
	if !ok {
		closedDone := make(chan struct{})
		close(closedDone)
		term := sandboxTerminalStreamEvent(rec)
		return []SandboxStreamEvent{term}, nil, closedDone, func() SandboxStreamEvent { return term }, func() {}, nil
	}
	ch := make(chan SandboxStreamEvent, 32)
	done := make(chan struct{})
	stopCh := make(chan struct{})
	var stopOnce sync.Once
	var termMu sync.Mutex
	latestRec := rec
	var replay []SandboxStreamEvent
	emittedLen := 0
	if rec.Output != "" {
		replay = append(replay, SandboxStreamEvent{Type: "output", ExecID: rec.ExecID, Stream: "stdout", Content: rec.Output, Timestamp: rec.UpdatedAt})
		emittedLen = len(rec.Output)
	}
	go func() {
		defer close(done)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case <-s.shutdownCh:
				return
			case <-ticker.C:
				pctx, pcancel := context.WithTimeout(ctx, 3*time.Second)
				cur, gerr := st.GetSandboxExecution(pctx, rec.ExecID)
				pcancel()
				if gerr != nil || cur == nil {
					continue
				}
				termMu.Lock()
				latestRec = *cur
				termMu.Unlock()
				if len(cur.Output) > emittedLen {
					delta := cur.Output[emittedLen:]
					emittedLen = len(cur.Output)
					select {
					case ch <- SandboxStreamEvent{Type: "output", ExecID: cur.ExecID, Stream: "stdout", Content: delta, Timestamp: cur.UpdatedAt}:
					default:
					}
				}
				if isSandboxExecTerminal(cur.Status) {
					termEv := sandboxTerminalStreamEvent(*cur)
					select {
					case ch <- termEv:
					default:
					}
					return
				}
			}
		}
	}()
	termFn := func() SandboxStreamEvent {
		termMu.Lock()
		cp := latestRec
		termMu.Unlock()
		return sandboxTerminalStreamEvent(cp)
	}
	unsub := func() { stopOnce.Do(func() { close(stopCh) }) }
	return replay, ch, done, termFn, unsub, nil
}

func (s *HubService) checkSandboxExecOwner(ctx context.Context, ns string, rec domain.SandboxExecution) error {
	if !strings.EqualFold(rec.Atespace, ns) {
		return errForbid("无权访问其他租户的执行记录")
	}
	callerID, endUserID := callerScopeOf(ctx)
	if endUserID != "" {
		if rec.EndUserID != endUserID || (rec.CallerID != "" && rec.CallerID != callerID) {
			return errForbid("无权访问其他终端用户的执行记录")
		}
		return nil
	}
	if domain.IsAdmin(ctx) {
		return nil
	}
	if rec.EndUserID != "" {
		return errForbid("无权访问终端用户隔离的执行记录")
	}
	if rec.CallerID != "" && callerID != rec.CallerID {
		return errForbid("无权访问其他调用主体的执行记录")
	}
	return nil
}
