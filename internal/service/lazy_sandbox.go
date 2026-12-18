package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/service/workspace"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	lazySandboxLabelKey = "apex.io/lazy-sandbox"
	lazySandboxLabelVal = "true"
)

type lazySandboxStore interface {
	GetHarnessAgent(ctx context.Context, atespace, name string) (*domain.HarnessAgent, error)
	UpdateHarnessSandboxState(ctx context.Context, atespace, name, sandboxTask, state string, lastUsed *time.Time) error
	ListIdleHarnessSandboxes(ctx context.Context, idleBefore time.Time, limit int) ([]domain.HarnessAgent, error)
	GetSessionSandbox(ctx context.Context, atespace, taskName, sessionID string) (string, error)
	UpdateSessionSandbox(ctx context.Context, atespace, taskName, sessionID, sandboxTask string, lastUsed *time.Time) error
	ListIdleSessionSandboxes(ctx context.Context, idleBefore time.Time, limit int) ([]domain.SessionSandboxLease, error)
}

func isInternalLazySandboxTask(t map[string]any) bool {
	if meta := mapObj(t, "metadata"); meta != nil {
		switch m := meta["labels"].(type) {
		case map[string]any:
			if strVal(m[lazySandboxLabelKey]) == lazySandboxLabelVal || strVal(m["runner"]) == builtin.ToolExecRunnerName {
				return true
			}
		case map[string]string:
			if m[lazySandboxLabelKey] == lazySandboxLabelVal || m["runner"] == builtin.ToolExecRunnerName {
				return true
			}
		}
	}
	return false
}

type lazySandboxExecutor struct {
	svc *HubService
	ha  domain.HarnessAgent
}

func (s *HubService) newLazySandboxExecutor(ha domain.HarnessAgent) harness.SandboxToolExecutor {
	if s.ax == nil {
		return nil
	}
	return &lazySandboxExecutor{svc: s, ha: ha}
}

func (e *lazySandboxExecutor) ExecuteTool(ctx context.Context, req harness.SandboxToolCall) (string, int, []protocol.ArtifactInfo) {
	sbTask, err := e.svc.acquireLazySandbox(ctx, e.ha, req.SessionID, req.OnStatus)
	if err != nil {
		return fmt.Sprintf("lazy sandbox unavailable: %v", err), 1, nil
	}
	skills := make([]protocol.BridgeRuntimeSkill, 0, len(req.Skills))
	for _, sk := range req.Skills {
		skills = append(skills, protocol.BridgeRuntimeSkill{
			Name: sk.Name, Content: sk.Content, BundleURL: sk.BundleURL,
		})
	}
	execID := "exec-" + strings.TrimPrefix(NewReqID(), "req-")
	evCh, cleanup, err := e.svc.hub.OpenToolExec(e.ha.Atespace, sbTask, protocol.DownlinkMessage{
		Type:           protocol.DownlinkExecTool,
		ReqID:          req.ReqID,
		ExecID:         execID,
		LogicalTask:    e.ha.Name,
		SessionID:      req.SessionID,
		ToolName:       req.ToolName,
		ToolArgs:       req.ToolArgs,
		SessionSkills:  skills,
		SessionEnv:     req.Env,
		TimeoutSeconds: 180,
	})
	if err != nil {
		return fmt.Sprintf("dispatch tool-exec failed: %v", err), 1, nil
	}
	defer cleanup()

	timer := time.NewTimer(190 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		_ = e.svc.hub.DispatchAsync(e.ha.Atespace, sbTask, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: execID})
		return fmt.Sprintf("tool execution canceled: %v", ctx.Err()), 1, nil
	case <-timer.C:
		_ = e.svc.hub.DispatchAsync(e.ha.Atespace, sbTask, protocol.DownlinkMessage{Type: protocol.DownlinkCancel, ReqID: execID})
		return "tool execution timed out waiting for sandbox response", 1, nil
	case ev := <-evCh:
		e.svc.touchLazySandbox(ctx, e.ha, req.SessionID, sbTask)
		code := 0
		if ev.ExitCode != nil {
			code = *ev.ExitCode
		}
		return ev.Content, code, ev.Artifacts
	}
}

func (s *HubService) lazySandboxStore() (lazySandboxStore, bool) {
	if s.meta == nil {
		return nil, false
	}
	ls, ok := s.meta.(lazySandboxStore)
	return ls, ok
}

func (s *HubService) acquireLazySandbox(ctx context.Context, ha domain.HarnessAgent, sessionID string, onStatus func(string)) (string, error) {
	if s.ax == nil {
		return "", errUnavail("AX sandbox backend unavailable")
	}
	ns := s.normalizeAtespace(ha.Atespace)
	sid := defaultStr(sessionID, "default")
	now := time.Now().UTC()

	// Persistent workspace Agent: bind 1 lazy AX sandbox per Agent so edits survive across turns.
	if strings.TrimSpace(ha.WorkspaceName) != "" {
		return s.acquirePersistentAgentSandbox(ctx, ns, ha, now, onStatus)
	}
	// Ephemeral session sandbox (INV-H2): strictly isolated per session; never shared across users.
	return s.acquireEphemeralSessionSandbox(ctx, ns, ha, sid, now, onStatus)
}

func (s *HubService) acquirePersistentAgentSandbox(ctx context.Context, ns string, ha domain.HarnessAgent, now time.Time, onStatus func(string)) (string, error) {
	ls, hasStore := s.lazySandboxStore()
	sbTask := strings.TrimSpace(ha.SandboxTaskName)
	if hasStore {
		if fresh, err := ls.GetHarnessAgent(ctx, ns, ha.Name); err == nil && fresh != nil {
			sbTask = strings.TrimSpace(fresh.SandboxTaskName)
		}
	}
	if sbTask != "" {
		if online, _, _ := s.hub.IsOnline(ns, sbTask); online {
			if hasStore {
				_ = ls.UpdateHarnessSandboxState(ctx, ns, ha.Name, sbTask, "running", &now)
			}
			return sbTask, nil
		}
		if onStatus != nil {
			onStatus("正在按需唤醒执行环境…")
		}
		if _, err := s.ax.ResumeTask(ctx, ns, sbTask); err == nil {
			if err := s.waitSandboxReady(ctx, ns, sbTask); err == nil {
				if hasStore {
					_ = ls.UpdateHarnessSandboxState(ctx, ns, ha.Name, sbTask, "running", &now)
					s.invalidateHarnessAgentCache(ctx, ns, ha.Name)
				}
				return sbTask, nil
			}
		}
	}
	if onStatus != nil {
		onStatus("正在按需准备执行环境…")
	}
	sum := sha256.Sum256([]byte(ns + ":" + ha.Name))
	sbTask = fmt.Sprintf("sb-%s-%s", sanitizeSlug(ha.Name, 28), hex.EncodeToString(sum[:4]))
	if hasStore {
		_ = ls.UpdateHarnessSandboxState(ctx, ns, ha.Name, sbTask, "starting", &now)
	}
	if err := s.provisionToolExecTask(ctx, ns, sbTask, ha.GatewayName, ha.WorkspaceName, ha.CPU, ha.Memory, ha.Image); err != nil {
		return "", err
	}
	if hasStore {
		_ = ls.UpdateHarnessSandboxState(ctx, ns, ha.Name, sbTask, "running", &now)
		s.invalidateHarnessAgentCache(ctx, ns, ha.Name)
	}
	return sbTask, nil
}

func (s *HubService) acquireEphemeralSessionSandbox(ctx context.Context, ns string, ha domain.HarnessAgent, sid string, now time.Time, onStatus func(string)) (string, error) {
	ls, hasStore := s.lazySandboxStore()
	sbTask := ""
	if hasStore {
		sbTask, _ = ls.GetSessionSandbox(ctx, ns, ha.Name, sid)
	}
	if sbTask != "" {
		if online, _, _ := s.hub.IsOnline(ns, sbTask); online {
			if hasStore {
				_ = ls.UpdateSessionSandbox(ctx, ns, ha.Name, sid, sbTask, &now)
			}
			return sbTask, nil
		}
		if onStatus != nil {
			onStatus("正在按需唤醒执行环境…")
		}
		if _, err := s.ax.ResumeTask(ctx, ns, sbTask); err == nil {
			if err := s.waitSandboxReady(ctx, ns, sbTask); err == nil {
				if hasStore {
					_ = ls.UpdateSessionSandbox(ctx, ns, ha.Name, sid, sbTask, &now)
				}
				return sbTask, nil
			}
		}
	}
	// Try M3 pre-warmed clean sandbox pool first for sub-second allocation.
	if warmTask := s.popWarmSandbox(ctx, ns); warmTask != "" {
		if hasStore {
			_ = ls.UpdateSessionSandbox(ctx, ns, ha.Name, sid, warmTask, &now)
		}
		return warmTask, nil
	}
	if onStatus != nil {
		onStatus("正在按需准备执行环境…")
	}
	h, _ := randomHexBytes(6)
	sbTask = "sbe-" + h
	if err := s.provisionToolExecTask(ctx, ns, sbTask, ha.GatewayName, "", ha.CPU, ha.Memory, ha.Image); err != nil {
		return "", err
	}
	if hasStore {
		_ = ls.UpdateSessionSandbox(ctx, ns, ha.Name, sid, sbTask, &now)
	}
	return sbTask, nil
}

// provisionToolExecTask creates and boots a lightweight AGENT_RUNNER=tool-exec AX Task.
// INV-H3: zero AI API keys or OPENAI_API_KEY/ANTHROPIC_API_KEY credentials are injected.
func (s *HubService) provisionToolExecTask(ctx context.Context, ns, sbTask, gwName, wsName, cpu, mem, img string) error {
	gwName = defaultStr(gwName, s.DefaultGatewayName())
	if gwName == s.DefaultGatewayName() {
		s.ensureTenantDefaultGateway(ctx, ns)
	}
	effectiveCPU, effectiveMem := defaultStr(cpu, s.defaultTaskCPU()), defaultStr(mem, s.defaultTaskMemory())
	targetImg := defaultStr(img, s.cfg.DefaultImage)
	if strings.TrimSpace(wsName) == "" {
		wsName = workspace.SystemNameForResources("platform-go-ws", effectiveCPU, effectiveMem)
		if err := s.ensureWorkspaceForRunner(ctx, ns, wsName, gwName, targetImg, "builtin-react", effectiveCPU, effectiveMem, nil); err != nil {
			return errUp(err)
		}
	}
	env := []any{
		map[string]any{"name": "AX_PLATFORM_URL", "value": s.cfg.BridgeBaseURL()},
		map[string]any{"name": "AX_TASK_NAME", "value": sbTask},
		map[string]any{"name": "AX_ATESPACE", "value": ns},
		map[string]any{"name": "AX_BRIDGE_TOKEN", "value": s.cfg.BridgeToken},
		map[string]any{"name": "AX_WORKSPACE_DIR", "value": "/workspace"},
		map[string]any{"name": "AGENT_RUNNER", "value": builtin.ToolExecRunnerName},
	}
	tmpBridge, finalBridge := "/workspace/.ax/bin/agent-bridge.new", "/workspace/.ax/bin/agent-bridge"
	bootCmd := fmt.Sprintf("mkdir -p /workspace/.ax/bin /workspace/outputs; (%s && mv -f '%s' '%s') 2>/dev/null || true; if [ -x '%s' ]; then exec '%s'; else exec /usr/local/bin/agent-bridge; fi",
		workspace.ShellDownloadCmd(s.cfg.BridgeBaseURL()+"/downloads/agent-bridge", tmpBridge), tmpBridge, finalBridge, finalBridge, finalBridge)
	taskSpec := map[string]any{
		"workspace": map[string]any{"name": wsName, "path": "/workspace"},
		"gateway":   map[string]any{"name": gwName},
		"goal":      map[string]any{"text": "On-demand tool-exec sandbox managed by Apex."},
		"commands":  []string{"sh", "-c", bootCmd},
		"env":       env,
		"debug":     true,
	}
	task := axResource("Task", ns, sbTask, taskSpec)
	mapObj(task, "metadata")["labels"] = map[string]any{
		"platform":          "ax-agent-hub",
		"runner":            builtin.ToolExecRunnerName,
		lazySandboxLabelKey: lazySandboxLabelVal,
	}
	if _, err := s.ax.CreateTask(ctx, task); err != nil && !isAlreadyExists(err) {
		return errUp(err)
	}
	if _, err := s.ax.ResumeTask(ctx, ns, sbTask); err != nil {
		if isResourceExhaustedError(err) {
			return errUnavail("云端沙箱算力池已满，无法按需分配执行环境")
		}
		s.log.Debug("resume lazy sandbox note", "atespace", ns, "sandbox", sbTask, "error", err)
	}
	return s.waitSandboxReady(ctx, ns, sbTask)
}

func (s *HubService) waitSandboxReady(ctx context.Context, ns, sbTask string) error {
	waitCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err := s.hub.WaitForBridge(waitCtx, ns, sbTask); err != nil {
		return rejectf(true, domain.ErrTimeout, "按需执行环境启动超时: %v", err)
	}
	return nil
}

func (s *HubService) touchLazySandbox(ctx context.Context, ha domain.HarnessAgent, sid, sbTask string) {
	ls, ok := s.lazySandboxStore()
	if !ok {
		return
	}
	now := time.Now().UTC()
	if strings.TrimSpace(ha.WorkspaceName) != "" {
		_ = ls.UpdateHarnessSandboxState(ctx, ha.Atespace, ha.Name, sbTask, "running", &now)
	} else {
		_ = ls.UpdateSessionSandbox(ctx, ha.Atespace, ha.Name, defaultStr(sid, "default"), sbTask, &now)
	}
}

// ReapIdleLazySandboxesOnce suspends idle persistent agent sandboxes and destroys idle ephemeral session sandboxes.
func (s *HubService) ReapIdleLazySandboxesOnce(ctx context.Context) (suspended, deleted int) {
	ls, ok := s.lazySandboxStore()
	if !ok || s.ax == nil {
		return 0, 0
	}
	idleSec := cmp.Or(s.cfg.LazySandboxIdleSeconds, 300)
	if idleSec <= 0 {
		return 0, 0
	}
	cutoff := time.Now().UTC().Add(-time.Duration(idleSec) * time.Second)
	if agents, err := ls.ListIdleHarnessSandboxes(ctx, cutoff, 50); err == nil {
		for _, a := range agents {
			if s.hub.HasActiveRun(a.Atespace, a.SandboxTaskName) {
				continue
			}
			if _, serr := s.ax.SuspendTask(ctx, a.Atespace, a.SandboxTaskName); serr == nil || isNotFoundError(serr) {
				s.hub.DisconnectBridge(a.Atespace, a.SandboxTaskName)
				nextState := pick(isNotFoundError(serr), "none", "suspended")
				nextTask := pick(isNotFoundError(serr), "", a.SandboxTaskName)
				_ = ls.UpdateHarnessSandboxState(ctx, a.Atespace, a.Name, nextTask, nextState, a.SandboxLastUsedAt)
				s.invalidateHarnessAgentCache(ctx, a.Atespace, a.Name)
				suspended++
			}
		}
	}
	if leases, err := ls.ListIdleSessionSandboxes(ctx, cutoff, 50); err == nil {
		for _, l := range leases {
			if s.hub.HasActiveRun(l.Atespace, l.SandboxTaskName) {
				continue
			}
			s.hub.DisconnectBridge(l.Atespace, l.SandboxTaskName)
			if derr := s.ax.DeleteTask(ctx, l.Atespace, l.SandboxTaskName); derr == nil || isNotFoundError(derr) {
				_ = ls.UpdateSessionSandbox(ctx, l.Atespace, l.TaskName, l.SessionID, "", nil)
				deleted++
			}
		}
	}
	return suspended, deleted
}

func (s *HubService) StartLazySandboxReaper(ctx context.Context) {
	if s.cfg.LazySandboxIdleSeconds <= 0 {
		return
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			withTimeout(ctx, 20*time.Second, func(rctx context.Context) {
				susp, del := s.ReapIdleLazySandboxesOnce(rctx)
				if susp > 0 || del > 0 {
					s.log.Info("reaped idle lazy sandboxes", "suspended_persistent", susp, "deleted_ephemeral", del)
				}
			})
		}
	}
}
