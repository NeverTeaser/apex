package service

import (
	"cmp"
	"context"
	"encoding/json"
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
	spec := strings.TrimSpace(s.cfg.DefaultImage) + "|" + s.DefaultGatewayName() + "|" + s.defaultTaskCPU() + "|" + s.defaultTaskMemory()
	if strings.Trim(spec, "|") != "" {
		return warmPoolKeyPrefix + ns + ":" + workspace.ImageHash6(spec)
	}
	return warmPoolKeyPrefix + ns
}

func (s *HubService) warmPoolLen(ctx context.Context, ns string) (int, bool) {
	return s.warmPoolLenByKey(ctx, s.warmPoolKey(ns))
}

func (s *HubService) pushWarmSandbox(ctx context.Context, ns, sbTask string) bool {
	return s.pushWarmSandboxByKey(ctx, s.warmPoolKey(ns), sbTask)
}

func (s *HubService) popRawWarmSandbox(ctx context.Context, ns string) string {
	return s.popRawWarmSandboxByKey(ctx, s.warmPoolKey(ns))
}

// popWarmSandbox pops an already-online clean tool-exec sandbox for sub-second ephemeral allocation,
// discarding any offline stale entries and triggering background pool replenishment.
func (s *HubService) popWarmSandbox(ctx context.Context, ns string) string {
	if s.ax == nil || s.effectiveDefaultWarmPoolSize(ctx, ns) <= 0 {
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
	if s.ax == nil {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		ctx, cancel := s.backgroundContext(90 * time.Second)
		defer cancel()
		_ = s.EnsureWarmPoolOnce(ctx, ns)
	}()
}

// EnsureWarmPoolOnce tops up pre-warmed clean tool-exec sandboxes up to the effective default pool size.
func (s *HubService) EnsureWarmPoolOnce(ctx context.Context, ns string) int {
	if s.ax == nil {
		return 0
	}
	s.warmReplenishMu.Lock()
	defer s.warmReplenishMu.Unlock()

	ns = s.normalizeAtespace(ns)
	target := s.effectiveDefaultWarmPoolSize(ctx, ns)
	if target <= 0 {
		s.trimWarmPoolExcessByKey(ctx, ns, s.warmPoolKey(ns), 0)
		return 0
	}
	created := 0
	for ctx.Err() == nil {
		curTarget := s.effectiveDefaultWarmPoolSize(ctx, ns)
		curLen, ok := s.warmPoolLen(ctx, ns)
		if !ok || curLen >= curTarget {
			break
		}
		if err := s.CheckTaskQuota(ctx, ns); err != nil {
			s.log.Info("warm sandbox pool paused at tenant online sandbox quota", "atespace", ns, "error", err)
			break
		}
		h, _ := randomHexBytes(6)
		sbTask := "sbw-" + h
		if err := s.provisionToolExecTaskWithTemplate(ctx, ns, sbTask, s.DefaultGatewayName(), "", s.defaultTaskCPU(), s.defaultTaskMemory(), s.cfg.DefaultImage, "default"); err != nil {
			s.log.Warn("warm sandbox pool provision failed", "atespace", ns, "sandbox", sbTask, "error", err)
			break
		}
		if s.effectiveDefaultWarmPoolSize(ctx, ns) <= 0 || !s.pushWarmSandbox(ctx, ns, sbTask) {
			s.destroyStandaloneSandbox(ns, sbTask)
			break
		}
		created++
	}
	s.trimWarmPoolExcessByKey(ctx, ns, s.warmPoolKey(ns), max(s.effectiveDefaultWarmPoolSize(ctx, ns), 0))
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
	reconcileAll := func() {
		for _, ns := range s.allSandboxTenants(ctx) {
			if ctx.Err() != nil {
				return
			}
			withTimeout(ctx, 90*time.Second, func(wctx context.Context) {
				_ = s.EnsureWarmPoolOnce(wctx, ns)
			})
			withTimeout(ctx, 4*time.Minute, func(wctx context.Context) {
				_ = s.EnsureAllTemplateWarmPoolsOnce(wctx, ns)
			})
		}
	}
	reconcileAll()
	ticker := time.NewTicker(45 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reconcileAll()
		}
	}
}

// provisionToolExecTask creates and boots a lightweight AGENT_RUNNER=tool-exec AX Task.
// INV-H3: zero AI API keys or OPENAI_API_KEY/ANTHROPIC_API_KEY credentials are injected.
func (s *HubService) provisionToolExecTask(ctx context.Context, ns, sbTask, gwName, wsName, cpu, mem, img string) error {
	return s.provisionToolExecTaskWithTemplate(ctx, ns, sbTask, gwName, wsName, cpu, mem, img, "")
}

func (s *HubService) provisionToolExecTaskWithTemplate(ctx context.Context, ns, sbTask, gwName, wsName, cpu, mem, img, tplName string) error {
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
		map[string]any{"name": "AX_BRIDGE_TOKEN", "value": s.ScopedSandboxBridgeToken(ns, sbTask)},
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
	labels := map[string]any{
		"platform":          "ax-agent-hub",
		"runner":            builtin.ToolExecRunnerName,
		lazySandboxLabelKey: lazySandboxLabelVal,
	}
	if cleanTpl := strings.TrimSpace(tplName); cleanTpl != "" {
		labels[sandboxTemplateLabelKey] = cleanTpl
	}
	mapObj(task, "metadata")["labels"] = labels
	createdFresh := false
	if _, err := s.ax.CreateTask(ctx, task); err != nil {
		if isWorkspaceStillPreparingErr(err) {
			if werr := s.waitWorkspaceReady(ctx, ns, wsName); werr != nil {
				return werr
			}
			if _, retryErr := s.ax.CreateTask(ctx, task); retryErr != nil && !isAlreadyExists(retryErr) {
				return errUp(retryErr)
			} else if retryErr == nil {
				createdFresh = true
			}
		} else if !isAlreadyExists(err) {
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

const (
	defaultShellToolTimeoutSec = 60
	maxShellToolTimeoutSec     = 600
	defaultOtherToolTimeoutSec = 180
	maxControlPlanePartialOut  = 16 * 1024
)

func resolveSandboxToolTimeoutSeconds(toolName, rawArgs string) int {
	switch toolName {
	case "run_shell":
		var a struct {
			Background     bool `json:"background"`
			TimeoutSeconds int  `json:"timeout_seconds"`
		}
		if strings.TrimSpace(rawArgs) != "" {
			_ = json.Unmarshal([]byte(rawArgs), &a)
		}
		if a.Background {
			return 30
		}
		return min(cmp.Or(max(a.TimeoutSeconds, 0), defaultShellToolTimeoutSec), maxShellToolTimeoutSec)
	case "shell_job":
		var a struct {
			WaitSeconds int `json:"wait_seconds"`
		}
		if strings.TrimSpace(rawArgs) != "" {
			_ = json.Unmarshal([]byte(rawArgs), &a)
		}
		return min(cmp.Or(max(a.WaitSeconds, 0), 15), 60) + 15
	default:
		return defaultOtherToolTimeoutSec
	}
}

// streamOutputBuffer retains the latest bounded slice of streamed tool output on the control plane
// so timeout or cancellation errors preserve partial progress logs for the LLM.
type streamOutputBuffer struct {
	buf       []byte
	truncated bool
}

func (b *streamOutputBuffer) WriteString(s string) {
	if s == "" {
		return
	}
	if len(s) >= maxControlPlanePartialOut {
		b.buf = append(b.buf[:0], s[len(s)-maxControlPlanePartialOut:]...)
		b.truncated = true
		return
	}
	b.buf = append(b.buf, s...)
	if len(b.buf) > maxControlPlanePartialOut {
		excess := len(b.buf) - maxControlPlanePartialOut
		copy(b.buf, b.buf[excess:])
		b.buf = b.buf[:maxControlPlanePartialOut]
		b.truncated = true
	}
}

func (b *streamOutputBuffer) FormatWithFooter(footer string) string {
	raw := b.buf
	for dropped := 0; len(raw) > 0 && dropped < 3 && (raw[0]&0xC0) == 0x80; dropped++ {
		raw = raw[1:]
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return footer
	}
	if b.truncated {
		text = "... [earlier streamed output omitted]\n" + text
	}
	return text + "\n" + footer
}
