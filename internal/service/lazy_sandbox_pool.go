package service

import (
	"context"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/workspace"
)

const warmPoolKeyPrefix = "apex:sb:pool:"

// matchesWarmPoolSpec reports whether a harness agent's effective runtime spec matches
// the default pre-warmed sandbox pool (gateway, image, CPU, and memory).
func (s *HubService) matchesWarmPoolSpec(ha domain.HarnessAgent) bool {
	gw := defaultStr(ha.GatewayName, s.DefaultGatewayName())
	if gw != s.DefaultGatewayName() {
		return false
	}
	cpu := defaultStr(ha.CPU, s.defaultTaskCPU())
	if cpu != s.defaultTaskCPU() {
		return false
	}
	mem := defaultStr(ha.Memory, s.defaultTaskMemory())
	if mem != s.defaultTaskMemory() {
		return false
	}
	img := defaultStr(ha.Image, s.cfg.DefaultImage)
	return img == s.cfg.DefaultImage
}

func (s *HubService) warmPoolKey(ns string) string {
	ns = s.normalizeAtespace(ns)
	spec := strings.TrimSpace(s.cfg.DefaultImage) + "|" + s.defaultTaskCPU() + "|" + s.defaultTaskMemory()
	if strings.Trim(spec, "|") != "" {
		return warmPoolKeyPrefix + ns + ":" + workspace.ImageHash6(spec)
	}
	return warmPoolKeyPrefix + ns
}

func (s *HubService) warmPoolLen(ctx context.Context, ns string) int {
	ns = s.normalizeAtespace(ns)
	if s.redis != nil {
		if n, err := s.redis.ListLen(ctx, s.warmPoolKey(ns)); err == nil {
			return int(n)
		}
	}
	s.warmPoolMu.Lock()
	defer s.warmPoolMu.Unlock()
	return len(s.warmPool[ns])
}

func (s *HubService) pushWarmSandbox(ctx context.Context, ns, sbTask string) {
	ns = s.normalizeAtespace(ns)
	if s.redis != nil {
		_ = s.redis.ListPush(ctx, s.warmPoolKey(ns), sbTask)
		return
	}
	s.warmPoolMu.Lock()
	if s.warmPool == nil {
		s.warmPool = map[string][]string{}
	}
	s.warmPool[ns] = append(s.warmPool[ns], sbTask)
	s.warmPoolMu.Unlock()
}

func (s *HubService) popRawWarmSandbox(ctx context.Context, ns string) string {
	ns = s.normalizeAtespace(ns)
	if s.redis != nil {
		if v, ok, err := s.redis.ListPop(ctx, s.warmPoolKey(ns)); err == nil && ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	s.warmPoolMu.Lock()
	defer s.warmPoolMu.Unlock()
	q := s.warmPool[ns]
	if len(q) == 0 {
		return ""
	}
	v := q[0]
	s.warmPool[ns] = q[1:]
	return v
}

// popWarmSandbox pops an already-online clean tool-exec sandbox for sub-second ephemeral allocation,
// discarding any offline stale entries and triggering background pool replenishment.
func (s *HubService) popWarmSandbox(ctx context.Context, ns string) string {
	if s.cfg.LazySandboxWarmPoolSize <= 0 || s.ax == nil {
		return ""
	}
	ns = s.normalizeAtespace(ns)
	for range 8 {
		cand := s.popRawWarmSandbox(ctx, ns)
		if cand == "" {
			return ""
		}
		if online, _, _ := s.hub.IsOnline(ns, cand); online {
			s.replenishWarmPoolAsync(ns)
			return cand
		}
		// Stale offline warm sandbox: delete cleanly so it never leaks.
		s.hub.DisconnectBridge(ns, cand)
		_ = s.ax.DeleteTask(ctx, ns, cand)
	}
	return ""
}

func (s *HubService) replenishWarmPoolAsync(ns string) {
	if s.cfg.LazySandboxWarmPoolSize <= 0 || s.ax == nil {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		_ = s.EnsureWarmPoolOnce(ctx, ns)
	}()
}

// EnsureWarmPoolOnce tops up pre-warmed clean tool-exec sandboxes up to LazySandboxWarmPoolSize.
func (s *HubService) EnsureWarmPoolOnce(ctx context.Context, ns string) int {
	target := s.cfg.LazySandboxWarmPoolSize
	if target <= 0 || s.ax == nil {
		return 0
	}
	s.warmReplenishMu.Lock()
	defer s.warmReplenishMu.Unlock()

	ns = s.normalizeAtespace(ns)
	created := 0
	for s.warmPoolLen(ctx, ns) < target && ctx.Err() == nil {
		if err := s.CheckTaskQuota(ctx, ns); err != nil {
			s.log.Info("warm sandbox pool paused at tenant online sandbox quota", "atespace", ns, "error", err)
			break
		}
		h, _ := randomHexBytes(6)
		sbTask := "sbw-" + h
		if err := s.provisionToolExecTask(ctx, ns, sbTask, s.DefaultGatewayName(), "", s.defaultTaskCPU(), s.defaultTaskMemory(), s.cfg.DefaultImage); err != nil {
			s.log.Warn("warm sandbox pool provision failed", "atespace", ns, "sandbox", sbTask, "error", err)
			break
		}
		s.pushWarmSandbox(ctx, ns, sbTask)
		created++
	}
	return created
}

func (s *HubService) StartWarmSandboxPool(ctx context.Context) {
	if s.ax == nil {
		return
	}
	defNS := s.normalizeAtespace(s.cfg.DefaultAtespace)
	// Always pre-ensure the default system workspace in the background so the first user turn
	// does not block waiting for AX workspace image pull and setup.
	withTimeout(ctx, 90*time.Second, func(wctx context.Context) {
		gw := s.DefaultGatewayName()
		s.ensureTenantDefaultGateway(wctx, defNS)
		cpu, mem := s.defaultTaskCPU(), s.defaultTaskMemory()
		baseWS := workspace.SystemNameForResources("platform-go-ws", cpu, mem)
		_, _ = s.ensureSystemWorkspaceForRunner(wctx, defNS, baseWS, gw, s.cfg.DefaultImage, "builtin-react", cpu, mem, nil)
	})
	if s.cfg.LazySandboxWarmPoolSize <= 0 {
		return
	}
	withTimeout(ctx, 90*time.Second, func(wctx context.Context) {
		_ = s.EnsureWarmPoolOnce(wctx, defNS)
	})
	ticker := time.NewTicker(45 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			withTimeout(ctx, 90*time.Second, func(wctx context.Context) {
				_ = s.EnsureWarmPoolOnce(wctx, defNS)
			})
		}
	}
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
		baseWS := workspace.SystemNameForResources("platform-go-ws", effectiveCPU, effectiveMem)
		var err error
		wsName, err = s.ensureSystemWorkspaceForRunner(ctx, ns, baseWS, gwName, targetImg, "builtin-react", effectiveCPU, effectiveMem, nil)
		if err != nil {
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
	bootCmd := workspace.BridgeBootCmd("/workspace", s.cfg.BridgeBaseURL()+"/downloads/agent-bridge", s.bridgeBinarySHA256())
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
	createdFresh := false
	if _, err := s.ax.CreateTask(ctx, task); err != nil {
		if !isAlreadyExists(err) {
			return errUp(err)
		}
	} else {
		createdFresh = true
	}
	cleanupFresh := func() {
		if createdFresh {
			s.hub.DisconnectBridge(ns, sbTask)
			_ = s.ax.DeleteTask(context.WithoutCancel(ctx), ns, sbTask)
		}
	}
	if _, err := s.ax.ResumeTask(ctx, ns, sbTask); err != nil {
		if isResourceExhaustedError(err) {
			cleanupFresh()
			return errUnavail("云端沙箱算力池已满，无法按需分配执行环境")
		}
		s.log.Debug("resume lazy sandbox note", "atespace", ns, "sandbox", sbTask, "error", err)
	}
	if err := s.waitSandboxReady(ctx, ns, sbTask); err != nil {
		cleanupFresh()
		return err
	}
	return nil
}

func (s *HubService) waitSandboxReady(ctx context.Context, ns, sbTask string) error {
	waitCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err := s.hub.WaitForBridge(waitCtx, ns, sbTask); err != nil {
		return rejectf(true, domain.ErrTimeout, "按需执行环境启动超时: %v", err)
	}
	return nil
}
