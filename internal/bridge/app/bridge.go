package app

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/artifact"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
	"github.com/NeverTeaser/apex/internal/bridge/runner/acp"
	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/bridge/runner/clijson"
	"github.com/NeverTeaser/apex/internal/bridge/runner/omp"
	"github.com/NeverTeaser/apex/internal/bridge/runner/pi"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	queuedEvent struct {
		ev   protocol.BridgeEvent
		done chan struct{}
	}
	SeenReqSet struct {
		mu        sync.Mutex
		max, head int
		set       map[string]struct{}
		order     []string
	}
	CancelRegistry struct {
		mu      sync.Mutex
		cancels map[string]context.CancelFunc
	}
)

func Run(ctx context.Context, cfg bridgecfg.Config) error {
	runnerName := cmp.Or(strings.TrimSpace(cfg.Runner), builtin.ToolExecRunnerName)
	if runnerName != builtin.ToolExecRunnerName {
		if origBaseURL := strings.TrimSpace(cfg.Model.BaseURL); origBaseURL != "" {
			if ws, err := proxy.StartAIProxy(ctx, origBaseURL, true, cfg.Model.AuthHeaderMode, cfg.Model.APIKey); err == nil {
				defer ws.Close()
				ws.SetSessionPrefix(cfg.Atespace, cfg.TaskName)
				cfg.Model.DirectBaseURL = origBaseURL
				// Always route non-websearch external runner traffic (omp/pi/acp/cli-json) through the local
				// loopback proxy as well so Bun/Node SDKs inherit IPv4 preference, HTTP/1.1 framing, 20s idle
				// eviction, and bounded ResponseHeaderTimeout against upstream LLM/egress stalls.
				if dp, derr := proxy.StartAIProxy(ctx, origBaseURL, false, cfg.Model.AuthHeaderMode, cfg.Model.APIKey); derr == nil {
					defer dp.Close()
					dp.SetSessionPrefix(cfg.Atespace, cfg.TaskName)
					cfg.Model.DirectBaseURL = dp.BaseURL()
				}
				cfg.Model.BaseURL = ws.BaseURL()
			}
		}
	}
	pub := artifact.NewPublisher(cfg.PlatformURL, cfg.BridgeToken, cfg.Atespace, cfg.TaskName, cfg.WorkspaceDir)
	factory := map[string]func() runtime.Runner{
		"omp":                      func() runtime.Runner { return omp.New(cfg) },
		"pi":                       func() runtime.Runner { return pi.New(cfg) },
		"acp":                      func() runtime.Runner { return acp.New(cfg) },
		"cli-json":                 func() runtime.Runner { return clijson.New(cfg) },
		builtin.ToolExecRunnerName: func() runtime.Runner { return builtin.NewToolExecutor(cfg, pub) },
	}[runnerName]
	if factory == nil {
		return fmt.Errorf("unsupported sandbox bridge runner %q (builtin-react runs in hub-server harness; sandboxes use tool-exec, omp, pi, acp, or cli-json)", runnerName)
	}
	r := factory()
	if closer, ok := r.(io.Closer); ok {
		defer func() { _ = closer.Close() }()
	}
	eq, done := make(chan queuedEvent, 1024), make(chan struct{})
	go runEventWorker(ctx, &http.Client{Timeout: 15 * time.Second, Transport: runtime.NewBridgeHTTPTransport()}, cfg.PlatformURL, cfg.BridgeToken, eq, done)
	defer func() { <-done }()
	emit := func(ev protocol.BridgeEvent) {
		ev.Task, ev.Atespace, ev.Runner, ev.Timestamp = cfg.TaskName, cfg.Atespace, cmp.Or(ev.Runner, r.Name()), runtime.If(ev.Timestamp.IsZero(), time.Now(), ev.Timestamp)
		var ch chan struct{}
		if ev.Type == protocol.EventDone || ev.Type == protocol.EventError || ev.Type == protocol.EventToolExecDone {
			ch = make(chan struct{})
		}
		select {
		case eq <- queuedEvent{ev, ch}:
			if ch != nil {
				select {
				case <-ch:
				case <-ctx.Done():
				}
			}
		case <-ctx.Done():
		}
	}
	seen, cancels, profiles := NewSeenReqSet(4096), NewCancelRegistry(), runtime.NewProfileManager(cfg.PlatformURL, cfg.BridgeToken)
	ctx = runtime.WithApprovalBroker(ctx, runtime.NewApprovalBroker())
	for backoff := 250 * time.Millisecond; ctx.Err() == nil; {
		t0 := time.Now()
		err := connectAndServe(ctx, cfg, r, pub, profiles, emit, seen.MarkSeen, cancels)
		if ctx.Err() != nil {
			return nil
		}
		backoff = runtime.If(time.Since(t0) >= 5*time.Second, 250*time.Millisecond, backoff)
		log.Printf("[agent-bridge] stream disconnected (%v), reconnecting in %s...", err, backoff)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
			backoff = min(backoff*2, 2*time.Second)
		}
	}
	return nil
}
func postUplink(ctx context.Context, cli *http.Client, u, token string, v any) int {
	if raw, err := json.Marshal(v); err == nil {
		if resp, err := runtime.PostWithRetry(ctx, cli, u, map[string]string{"Content-Type": "application/json", "X-Bridge-Token": token}, raw, 0, 45*time.Second, 400*time.Millisecond, 2*time.Second); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			return resp.StatusCode
		}
	}
	return 0
}
func postEventWithRetry(ctx context.Context, client *http.Client, platformURL, bridgeToken string, ev protocol.BridgeEvent) {
	postUplink(ctx, client, platformURL+"/internal/bridge/events", bridgeToken, ev)
}
func runEventWorker(ctx context.Context, client *http.Client, platformURL, token string, queue <-chan queuedEvent, done chan<- struct{}) {
	defer close(done)
	batchUnsupported := false
	for {
		select {
		case first := <-queue:
			const maxBatchBytes = 2 << 20
			approxBytes := func(ev protocol.BridgeEvent) int {
				return len(ev.Content) + len(ev.ToolInput) + len(ev.Error) + 256
			}
			items, batchBytes := []queuedEvent{first}, approxBytes(first.ev)
			for drain := true; drain && len(items) < 64 && batchBytes < maxBatchBytes; {
				select {
				case next := <-queue:
					items = append(items, next)
					batchBytes += approxBytes(next.ev)
				default:
					drain = false
				}
			}
			evs, waiters := make([]protocol.BridgeEvent, 0, len(items)), make([]chan struct{}, 0, 2)
			for _, it := range items {
				if it.done != nil {
					waiters = append(waiters, it.done)
				}
				ev := it.ev
				if n := len(evs); n > 0 && (ev.Type == protocol.EventDelta || ev.Type == protocol.EventThinking) && ev.Meta == nil {
					if p := &evs[n-1]; p.Type == ev.Type && p.ReqID == ev.ReqID && p.SessionID == ev.SessionID && p.Meta == nil {
						p.Content += ev.Content
						continue
					}
				}
				evs = append(evs, ev)
			}
			sent := false
			if len(evs) > 1 && !batchUnsupported {
				code := postUplink(ctx, client, platformURL+"/internal/bridge/events/batch", token, evs)
				batchUnsupported = code == http.StatusNotFound || code == http.StatusMethodNotAllowed
				// Only fall back to per-event delivery if batch endpoint is unsupported or rejected payload size/format.
				sent = !batchUnsupported && code != http.StatusBadRequest && code != http.StatusRequestEntityTooLarge
			}
			if !sent {
				for _, ev := range evs {
					postEventWithRetry(ctx, client, platformURL, token, ev)
				}
			}
			for _, ch := range waiters {
				close(ch)
			}
		case <-ctx.Done():
			for {
				select {
				case it := <-queue:
					if it.done != nil {
						close(it.done)
					}
				default:
					return
				}
			}
		}
	}
}
func NewSeenReqSet(maxCap int) *SeenReqSet {
	if maxCap <= 0 {
		maxCap = 4096
	}
	return &SeenReqSet{max: maxCap, set: make(map[string]struct{}, min(maxCap, 256)), order: make([]string, 0, min(maxCap, 256))}
}
func (s *SeenReqSet) MarkSeen(reqID string) bool {
	if reqID == "" {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.set[reqID]; dup {
		return false
	}
	if len(s.order) < s.max {
		s.order = append(s.order, reqID)
	} else {
		delete(s.set, s.order[s.head])
		s.order[s.head], s.head = reqID, (s.head+1)%s.max
	}
	s.set[reqID] = struct{}{}
	return true
}
func (s *SeenReqSet) Len() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.set) }
func NewCancelRegistry() *CancelRegistry {
	return &CancelRegistry{cancels: map[string]context.CancelFunc{}}
}
func (c *CancelRegistry) Register(id string, fn context.CancelFunc) {
	if id != "" && fn != nil {
		runtime.WithLock(&c.mu, func() { c.cancels[id] = fn })
	}
}
func (c *CancelRegistry) Done(id string) {
	if id != "" {
		runtime.WithLock(&c.mu, func() { delete(c.cancels, id) })
	}
}
func (c *CancelRegistry) Cancel(id string) bool {
	var fn context.CancelFunc
	runtime.WithLock(&c.mu, func() { fn = c.cancels[id] })
	if id != "" && fn != nil {
		fn()
		return true
	}
	return false
}
func connectAndServe(ctx context.Context, cfg bridgecfg.Config, runner runtime.Runner, publisher *artifact.Publisher, profiles *runtime.ProfileManager, emit runtime.EmitFunc, markSeen func(string) bool, cancels *CancelRegistry) error {
	q := url.Values{"atespace": {cfg.Atespace}, "task": {cfg.TaskName}, "runner": {runner.Name()}}
	resp, err := runtime.DoHTTP(ctx, &http.Client{Transport: runtime.NewBridgeHTTPTransport()}, http.MethodGet, cfg.PlatformURL+"/internal/bridge/stream?"+q.Encode(), map[string]string{"Accept": "text/event-stream", "X-Bridge-Token": cfg.BridgeToken}, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected HTTP %d from bridge stream", resp.StatusCode)
	}
	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	if rep, ok := runner.(activeJobReporter); ok {
		go runJobHeartbeatLoop(hbCtx, rep, emit)
	}
	err = runtime.ScanSSE(resp.Body, func(_, data []byte) bool {
		var msg protocol.DownlinkMessage
		if json.Unmarshal(data, &msg) != nil {
			return true
		}
		if msg.Type == protocol.DownlinkCancel && cancels != nil {
			cancels.Cancel(msg.ReqID)
		} else if msg.Type == protocol.DownlinkApprovalResp {
			if broker := runtime.ApprovalBrokerFrom(ctx); broker != nil {
				broker.Resolve(msg.ApprovalID, runtime.ApprovalDecision{
					Approved: msg.Approved != nil && *msg.Approved,
					Reason:   msg.Reason,
				})
			}
		} else if msg.Type == protocol.DownlinkExecTool && (markSeen == nil || markSeen(cmp.Or(msg.ExecID, msg.ReqID))) {
			execKey := cmp.Or(msg.ExecID, msg.ReqID)
			tctx, tcancel := context.WithCancel(runtime.WithTraceContext(ctx, msg.TraceID, msg.ReqID))
			if cancels != nil {
				cancels.Register(execKey, tcancel)
			}
			go runToolExecSafe(tctx, tcancel, msg, runner, emit, cancels)
		} else if msg.Type == protocol.DownlinkUserMsg && (markSeen == nil || markSeen(msg.ReqID)) {
			tctx, tcancel := context.WithCancel(runtime.WithTraceContext(ctx, msg.TraceID, msg.ReqID))
			if cancels != nil {
				cancels.Register(msg.ReqID, tcancel)
			}
			go runTurnSafe(ctx, tctx, tcancel, msg, runner, publisher, profiles, emit, cancels)
		}
		return true
	})
	return cmp.Or(err, fmt.Errorf("stream closed by server"))
}
func runTurnSafe(parentCtx, tctx context.Context, cancel context.CancelFunc, m protocol.DownlinkMessage, runner runtime.Runner, publisher *artifact.Publisher, profiles *runtime.ProfileManager, emit runtime.EmitFunc, cancels *CancelRegistry) {
	sid := runtime.NormalizeSessionKey(m.SessionID)
	defer func() {
		if rec := recover(); rec != nil {
			emit(protocol.BridgeEvent{ReqID: m.ReqID, SessionID: sid, Type: protocol.EventError, Error: fmt.Sprintf("internal bridge panic: %v", rec)})
		}
		if cancels != nil {
			cancels.Done(m.ReqID)
		}
		cancel()
	}()
	var prof *protocol.BridgeRuntimeProfile
	if profiles != nil && strings.TrimSpace(m.ProfileID) != "" {
		var perr error
		if prof, perr = profiles.Resolve(tctx, m.ProfileID, m.TeamID, m.ConfigVersion); perr != nil && prof == nil {
			emit(protocol.BridgeEvent{ReqID: m.ReqID, SessionID: sid, Type: protocol.EventError, Error: "加载智能体配置失败: " + perr.Error()})
			return
		}
		tctx = runtime.WithRuntimeProfile(tctx, prof)
	}
	callerName, teamID := "", strings.TrimSpace(m.TeamID)
	if prof != nil {
		callerName, teamID = strings.TrimSpace(prof.AgentName), cmp.Or(teamID, strings.TrimSpace(prof.TeamID))
	}
	tctx = runtime.WithCollabContext(tctx, strings.TrimSpace(m.ProfileID), callerName, teamID, m.CallDepth)
	tctx = runtime.WithSwarmContext(tctx, m.SwarmID, m.SwarmMember)
	if len(m.Memories) > 0 {
		if err := profiles.LoadMemoryFiles(tctx, m.Memories); err != nil {
			emit(protocol.BridgeEvent{ReqID: m.ReqID, SessionID: sid, Type: protocol.EventError, Error: err.Error()})
			return
		}
	}
	tctx = runtime.WithSessionTurnConfig(tctx, runtime.SessionTurnConfig{
		Memories:            m.Memories,
		Env:                 m.SessionEnv,
		Skills:              m.SessionSkills,
		MCPServers:          m.SessionMCPServers,
		SystemPrompt:        m.SessionSystemPrompt,
		SystemPromptMode:    m.SessionSystemPromptMode,
		CollabEnabled:       m.SessionCollabEnabled,
		CollabAllowedAgents: m.SessionCollabAllowedAgents,
		MaxSteps:            m.MaxSteps,
	})
	content := m.Content
	if publisher != nil && len(m.InputArtifacts) > 0 {
		if saved := publisher.DownloadInputs(tctx, m.InputArtifacts); len(saved) > 0 {
			content = fmt.Sprintf("[系统已自动将上游交接产物下载至沙箱本地：%s]\n\n%s", strings.Join(saved, ", "), content)
		}
	}
	turnEmit := func(ev protocol.BridgeEvent) {
		ev.SessionID = cmp.Or(ev.SessionID, sid)
		if ev.Type == protocol.EventDone && publisher != nil {
			publisher.SyncOutputs(parentCtx, m.ReqID)
		}
		emit(ev)
	}
	if err := runner.HandleTurn(tctx, m.ReqID, sid, content, m.Model, turnEmit); err != nil {
		if tctx.Err() == context.Canceled && parentCtx.Err() == nil {
			emit(protocol.BridgeEvent{ReqID: m.ReqID, SessionID: sid, Type: protocol.EventError, Error: "canceled by client", Meta: map[string]any{"canceled": true}})
			return
		}
		if publisher != nil {
			publisher.SyncOutputs(parentCtx, m.ReqID)
		}
		emit(protocol.BridgeEvent{ReqID: m.ReqID, SessionID: sid, Type: protocol.EventError, Error: err.Error()})
	}
}

type singleToolExecutor interface {
	ExecuteSingleTool(ctx context.Context, m protocol.DownlinkMessage) (string, int, []protocol.ArtifactInfo)
}

type streamingToolExecutor interface {
	ExecuteSingleToolStream(ctx context.Context, m protocol.DownlinkMessage, emit runtime.EmitFunc) (string, int, []protocol.ArtifactInfo)
}

type activeJobReporter interface {
	ActiveJobCount() int
}

func runJobHeartbeatLoop(ctx context.Context, rep activeJobReporter, emit runtime.EmitFunc) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	lastReported := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cur := rep.ActiveJobCount()
			if cur > 0 || lastReported > 0 {
				n := cur
				emit(protocol.BridgeEvent{
					Type:       protocol.EventStatus,
					Phase:      "bridge_heartbeat",
					ActiveJobs: &n,
				})
				lastReported = cur
			}
		}
	}
}

func runToolExecSafe(tctx context.Context, cancel context.CancelFunc, m protocol.DownlinkMessage, runner runtime.Runner, emit runtime.EmitFunc, cancels *CancelRegistry) {
	sid, execKey := runtime.NormalizeSessionKey(m.SessionID), cmp.Or(m.ExecID, m.ReqID)
	defer func() {
		if rec := recover(); rec != nil {
			code := 1
			emit(protocol.BridgeEvent{ReqID: m.ReqID, ExecID: m.ExecID, SessionID: sid, Type: protocol.EventToolExecDone, Tool: m.ToolName, Content: fmt.Sprintf("tool-exec panic: %v", rec), ExitCode: &code})
		}
		if cancels != nil {
			cancels.Done(execKey)
		}
		cancel()
	}()
	if m.TimeoutSeconds > 0 {
		var tcancel context.CancelFunc
		tctx, tcancel = context.WithTimeout(tctx, time.Duration(min(m.TimeoutSeconds, 600)+10)*time.Second)
		defer tcancel()
	}
	var (
		out  string
		code int
		arts []protocol.ArtifactInfo
	)
	if se, ok := runner.(streamingToolExecutor); ok {
		out, code, arts = se.ExecuteSingleToolStream(tctx, m, emit)
	} else if execRunner, ok := runner.(singleToolExecutor); ok {
		out, code, arts = execRunner.ExecuteSingleTool(tctx, m)
	} else {
		code = 1
		emit(protocol.BridgeEvent{ReqID: m.ReqID, ExecID: m.ExecID, SessionID: sid, Type: protocol.EventToolExecDone, Tool: m.ToolName, Content: "bridge runner does not support tool-exec", ExitCode: &code})
		return
	}
	var activeJobs *int
	if rep, ok := runner.(activeJobReporter); ok {
		n := rep.ActiveJobCount()
		activeJobs = &n
	}
	emit(protocol.BridgeEvent{
		ReqID: m.ReqID, ExecID: m.ExecID, SessionID: sid,
		Type: protocol.EventToolExecDone, Tool: m.ToolName,
		Content: out, ExitCode: &code, Artifacts: arts, ActiveJobs: activeJobs,
	})
}
