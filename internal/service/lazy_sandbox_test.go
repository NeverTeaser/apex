package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type lazyMockAX struct {
	mu           sync.Mutex
	tasks        map[string]map[string]any
	createdNames []string
	resumedNames []string
	suspended    []string
	deleted      []string
	onResume     func(ns, name string)
}

func newLazyMockAX() *lazyMockAX {
	return &lazyMockAX{tasks: map[string]map[string]any{}}
}

func (a *lazyMockAX) ListGateways(context.Context, string) (map[string]any, error) {
	return map[string]any{"gateways": []any{}}, nil
}
func (a *lazyMockAX) CreateGateway(_ context.Context, gw map[string]any) (map[string]any, error) {
	return gw, nil
}
func (a *lazyMockAX) UpdateGateway(_ context.Context, gw map[string]any) (map[string]any, error) {
	return gw, nil
}
func (a *lazyMockAX) DeleteGateway(context.Context, string, string) error { return nil }
func (a *lazyMockAX) ListWorkspaces(context.Context, string) (map[string]any, error) {
	return map[string]any{"workspaces": []any{}}, nil
}
func (a *lazyMockAX) GetWorkspace(context.Context, string, string) (map[string]any, error) {
	return nil, errors.New("not found")
}
func (a *lazyMockAX) CreateWorkspace(_ context.Context, ws map[string]any) (map[string]any, error) {
	return ws, nil
}
func (a *lazyMockAX) DeleteWorkspace(context.Context, string, string) error { return nil }
func (a *lazyMockAX) ListTasks(_ context.Context, ns string) (map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]any, 0, len(a.tasks))
	for k, v := range a.tasks {
		if strings.HasPrefix(k, ns+"/") {
			out = append(out, v)
		}
	}
	return map[string]any{"tasks": out}, nil
}
func (a *lazyMockAX) GetTask(_ context.Context, ns, name string) (map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if t, ok := a.tasks[ns+"/"+name]; ok {
		return t, nil
	}
	return nil, errors.New("rpc error: code = NotFound desc = task not found")
}
func (a *lazyMockAX) CreateTask(_ context.Context, task map[string]any) (map[string]any, error) {
	ns := mapStr(task, "metadata", "atespace")
	name := mapStr(task, "metadata", "name")
	a.mu.Lock()
	a.tasks[ns+"/"+name] = task
	a.createdNames = append(a.createdNames, name)
	a.mu.Unlock()
	return task, nil
}
func (a *lazyMockAX) SuspendTask(_ context.Context, ns, name string) (map[string]any, error) {
	a.mu.Lock()
	a.suspended = append(a.suspended, name)
	t := a.tasks[ns+"/"+name]
	a.mu.Unlock()
	return t, nil
}
func (a *lazyMockAX) ResumeTask(_ context.Context, ns, name string) (map[string]any, error) {
	a.mu.Lock()
	a.resumedNames = append(a.resumedNames, name)
	t := a.tasks[ns+"/"+name]
	cb := a.onResume
	a.mu.Unlock()
	if cb != nil {
		go cb(ns, name)
	}
	return t, nil
}
func (a *lazyMockAX) DeleteTask(_ context.Context, ns, name string) error {
	a.mu.Lock()
	delete(a.tasks, ns+"/"+name)
	a.deleted = append(a.deleted, name)
	a.mu.Unlock()
	return nil
}

// attachFakeToolExecBridge registers a live fake tool-exec bridge on SessionHub that handles DownlinkExecTool.
func attachFakeToolExecBridge(hub *SessionHub, svc *HubService, ns, sbTask string, stopCh <-chan struct{}) {
	sess, cleanup := hub.RegisterBridge(ns, sbTask, builtin.ToolExecRunnerName)
	go func() {
		defer cleanup()
		for {
			select {
			case <-stopCh:
				return
			case <-sess.Done:
				return
			case dl := <-sess.Downlink:
				if dl.Type != protocol.DownlinkExecTool {
					continue
				}
				code := 0
				skillNames := make([]string, 0, len(dl.SessionSkills))
				for _, sk := range dl.SessionSkills {
					skillNames = append(skillNames, sk.Name)
				}
				ev := protocol.BridgeEvent{
					Task:      sbTask,
					Atespace:  ns,
					ReqID:     dl.ReqID,
					ExecID:    dl.ExecID,
					SessionID: dl.SessionID,
					Type:      protocol.EventToolExecDone,
					Tool:      dl.ToolName,
					Runner:    builtin.ToolExecRunnerName,
					Content:   fmt.Sprintf("ran:%s@%s|skills=%s|env=%s", dl.ToolName, sbTask, strings.Join(skillNames, ","), dl.SessionEnv["LOKI_TOKEN"]),
					ExitCode:  &code,
					Artifacts: []protocol.ArtifactInfo{{Key: ns + "/" + dl.LogicalTask + "/out.csv", Task: dl.LogicalTask, Atespace: ns, Filename: "out.csv", Size: 42}},
				}
				svc.RecordBridgeEvent(context.Background(), ev)
			}
		}
	}()
}

func TestLazySandboxLifecycleIsolationWarmPoolAndReaper(t *testing.T) {
	var triggerShell atomic.Bool
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		last := body.Messages[len(body.Messages)-1]
		w.Header().Set("Content-Type", "text/event-stream")
		if triggerShell.Load() && last.Role == "user" {
			fmt.Fprint(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc_sh\",\"type\":\"function\",\"function\":{\"name\":\"run_shell\",\"arguments\":\"{\\\"command\\\":\\\"python3 run.py\\\"}\"}}]}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		if last.Role == "tool" {
			fmt.Fprintf(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", "shell-done:"+last.Content)
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		fmt.Fprintf(w, "data: {\"model\":\"mock-1\",\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", "chat-ok:"+last.Content)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer llmSrv.Close()

	meta := testutil.NewMemMeta()
	axFake := newLazyMockAX()
	hub := NewSessionHub()
	secFake := &fakeSecretStore{saved: map[string]string{"default/llm-creds/api-key": "sk-super-secret-do-not-leak"}}
	cfg := config.Config{
		DefaultAtespace:         "default",
		DefaultGatewayName:      "platform-ai-gw",
		DefaultSecret:           "llm-creds",
		DefaultAIBaseURL:        llmSrv.URL,
		DefaultModel:            "mock-1",
		PlatformHost:            "ax-platform.ax-system.svc.cluster.local",
		PlatformPort:            8080,
		LazySandboxIdleSeconds:  60,
		LazySandboxWarmPoolSize: 2,
	}
	svc := NewHubService(cfg, axFake, secFake, nil, hub, nil, "").
		WithMetadataStore(meta).
		WithHarnessEngine(harness.NewEngine(64, nil))

	stopBridges := make(chan struct{})
	defer close(stopBridges)
	axFake.onResume = func(ns, name string) {
		attachFakeToolExecBridge(hub, svc, ns, name, stopBridges)
	}

	adminCtx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		AuthType: "user", TenantID: "default", User: domain.User{ID: "u-admin", Username: "admin", Role: "admin"},
	})
	_ = meta.UpsertModelConfig(adminCtx, domain.ModelConfig{
		ID: "mc-1", Name: "Mock", TenantID: "default", IsShared: true,
		BaseURL: llmSrv.URL, ModelID: "mock-1", SecretName: "llm-creds",
		GatewayName: "platform-ai-gw", APIProtocol: "openai-completions",
	})
	_ = meta.UpsertSkill(adminCtx, domain.Skill{ID: "sk-loki", TenantID: "default", Slug: "loki-logs", Name: "Loki", Content: "Run python3 run.py"})

	// 1. Create ephemeral built-in agent (no workspace) + run 10 pure chat turns -> ZERO AX sandboxes created!
	if _, err := svc.CreateTask(adminCtx, domain.CreateTaskRequest{
		Name: "ephem-bot", Runner: "builtin-react", ModelConfigID: "mc-1", SkillIDs: []string{"sk-loki"},
	}); err != nil {
		t.Fatalf("CreateTask ephem-bot failed: %v", err)
	}
	for i := range 10 {
		res, err := svc.InvokeTask(adminCtx, "default", "ephem-bot", domain.InvokeRequest{Message: fmt.Sprintf("q-%d", i), SessionID: "s1"})
		if err != nil || !strings.Contains(res.Content, "chat-ok:") {
			t.Fatalf("pure chat turn %d failed: err=%v res=%+v", i, err, res)
		}
	}
	axFake.mu.Lock()
	createdSoFar := len(axFake.createdNames)
	axFake.mu.Unlock()
	if createdSoFar != 0 {
		t.Fatalf("expected 0 AX sandboxes after 10 pure chat turns, got %d", createdSoFar)
	}

	// 2. Turn 11 triggers run_shell on s1 & s2 with explicit session isolation -> lazily creates TWO DISTINCT ephemeral sandboxes (INV-H2) with ZERO AI API keys (INV-H3)!
	_, _ = svc.CreateTaskSessionWithConfig(adminCtx, "default", "ephem-bot", domain.CreateSessionRequest{
		SessionID: "s1", SandboxIsolation: "session", ExtraEnv: map[string]string{"LOKI_TOKEN": "tok-s1"},
	})
	_, _ = svc.CreateTaskSessionWithConfig(adminCtx, "default", "ephem-bot", domain.CreateSessionRequest{
		SessionID: "s2", SandboxIsolation: "session", ExtraEnv: map[string]string{"LOKI_TOKEN": "tok-s2"},
	})
	triggerShell.Store(true)
	res1, err := svc.InvokeTask(adminCtx, "default", "ephem-bot", domain.InvokeRequest{Message: "query loki", SessionID: "s1"})
	if err != nil {
		t.Fatalf("turn 11 s1 failed: %v", err)
	}
	res2, err := svc.InvokeTask(adminCtx, "default", "ephem-bot", domain.InvokeRequest{Message: "query loki", SessionID: "s2"})
	if err != nil {
		t.Fatalf("turn 11 s2 failed: %v", err)
	}
	if !strings.Contains(res1.Content, "skills=loki-logs") || !strings.Contains(res1.Content, "env=tok-s1") {
		t.Fatalf("unexpected s1 tool-exec output: %s", res1.Content)
	}
	if !strings.Contains(res2.Content, "env=tok-s2") {
		t.Fatalf("unexpected s2 tool-exec output: %s", res2.Content)
	}
	if len(res1.Artifacts) != 1 || res1.Artifacts[0].Filename != "out.csv" {
		t.Fatalf("expected artifact propagated from tool-exec, got %+v", res1.Artifacts)
	}

	sb1, _ := meta.GetSessionSandbox(adminCtx, "default", "ephem-bot", "s1")
	sb2, _ := meta.GetSessionSandbox(adminCtx, "default", "ephem-bot", "s2")
	if sb1 == "" || sb2 == "" || sb1 == sb2 {
		t.Fatalf("INV-H2 violated: sessions must have distinct ephemeral sandboxes, got sb1=%q sb2=%q", sb1, sb2)
	}

	// Verify INV-H3: no AI API key or OPENAI_API_KEY env var in tool-exec AX task spec.
	axFake.mu.Lock()
	sb1SpecJSON, _ := json.Marshal(axFake.tasks["default/"+sb1])
	axFake.mu.Unlock()
	if strings.Contains(string(sb1SpecJSON), "OPENAI_API_KEY") || strings.Contains(string(sb1SpecJSON), "sk-super-secret") {
		t.Fatalf("INV-H3 violated: lazy tool-exec sandbox contains AI key env: %s", sb1SpecJSON)
	}

	// ListTasks must hide internal lazy sandboxes from user-facing agent list.
	listResp, _ := svc.ListTasks(adminCtx, "default")
	for _, raw := range listResp["tasks"].([]any) {
		n := mapStr(asMap(raw), "metadata", "name")
		if n == sb1 || n == sb2 {
			t.Fatalf("internal lazy sandbox %q leaked into ListTasks", n)
		}
	}

	// 3. Persistent workspace Agent -> 1 lazy sandbox suspended on idle, then woken via ResumeTask!
	if _, err := svc.CreateTask(adminCtx, domain.CreateTaskRequest{
		Name: "repo-bot", Runner: "builtin-react", ModelConfigID: "mc-1", WorkspaceName: "my-repo",
	}); err != nil {
		t.Fatalf("CreateTask repo-bot failed: %v", err)
	}
	if _, err := svc.InvokeTask(adminCtx, "default", "repo-bot", domain.InvokeRequest{Message: "inspect repo", SessionID: "default"}); err != nil {
		t.Fatalf("repo-bot run_shell failed: %v", err)
	}
	haRepo, _ := meta.GetHarnessAgent(adminCtx, "default", "repo-bot")
	if haRepo == nil || haRepo.SandboxTaskName == "" || haRepo.SandboxState != "running" {
		t.Fatalf("expected running persistent sandbox for repo-bot, got %+v", haRepo)
	}

	// Backdate last_used timestamps to trigger idle reaper.
	old := time.Now().UTC().Add(-10 * time.Minute)
	_ = meta.UpdateHarnessSandboxState(adminCtx, "default", "repo-bot", haRepo.SandboxTaskName, "running", &old)
	_ = meta.UpdateSessionSandbox(adminCtx, "default", "ephem-bot", "s1", sb1, &old)
	_ = meta.UpdateSessionSandbox(adminCtx, "default", "ephem-bot", "s2", sb2, &old)

	susp, del := svc.ReapIdleLazySandboxesOnce(adminCtx)
	if susp != 1 || del != 2 {
		t.Fatalf("expected 1 persistent suspended and 2 ephemeral deleted, got susp=%d del=%d", susp, del)
	}
	haAfter, _ := meta.GetHarnessAgent(adminCtx, "default", "repo-bot")
	if haAfter.SandboxState != "suspended" {
		t.Fatalf("expected repo-bot sandbox suspended, got %q", haAfter.SandboxState)
	}
	if rem, _ := meta.GetSessionSandbox(adminCtx, "default", "ephem-bot", "s1"); rem != "" {
		t.Fatalf("expected ephemeral s1 lease cleared, got %q", rem)
	}

	// Disconnect repo-bot bridge to simulate real AX suspend, then invoke again to verify wake via ResumeTask.
	hub.DisconnectBridge("default", haRepo.SandboxTaskName)
	axFake.mu.Lock()
	createdBeforeWake := len(axFake.createdNames)
	resumesBeforeWake := len(axFake.resumedNames)
	axFake.mu.Unlock()
	if _, err := svc.InvokeTask(adminCtx, "default", "repo-bot", domain.InvokeRequest{Message: "wake repo", SessionID: "default"}); err != nil {
		t.Fatalf("repo-bot wake turn failed: %v", err)
	}
	axFake.mu.Lock()
	createdAfterWake := len(axFake.createdNames)
	resumedAfterWake := slices.Clone(axFake.resumedNames)
	axFake.mu.Unlock()
	if createdAfterWake != createdBeforeWake {
		t.Fatalf("expected wake to reuse suspended sandbox without CreateTask, created grew %d -> %d", createdBeforeWake, createdAfterWake)
	}
	if len(resumedAfterWake) <= resumesBeforeWake || resumedAfterWake[len(resumedAfterWake)-1] != haRepo.SandboxTaskName {
		t.Fatalf("expected ResumeTask for %q, got %v", haRepo.SandboxTaskName, resumedAfterWake)
	}
	haWoken, _ := meta.GetHarnessAgent(adminCtx, "default", "repo-bot")
	if haWoken.SandboxState != "running" || haWoken.SandboxTaskName != haRepo.SandboxTaskName {
		t.Fatalf("expected woken persistent sandbox %q running, got %+v", haRepo.SandboxTaskName, haWoken)
	}

	// 4. M3 Warm Sandbox Pool: pre-warm 2 sandboxes -> sub-second lease without calling CreateTask during turn!
	warmed := svc.EnsureWarmPoolOnce(adminCtx, "default")
	if warmed != 2 {
		t.Fatalf("expected 2 warm sandboxes provisioned, got %d", warmed)
	}
	axFake.mu.Lock()
	createdBeforeWarmUse := slices.Clone(axFake.createdNames)
	axFake.mu.Unlock()

	_, _ = svc.CreateTaskSessionWithConfig(adminCtx, "default", "ephem-bot", domain.CreateSessionRequest{
		SessionID: "s-warm", SandboxIsolation: "session",
	})
	t0 := time.Now()
	if _, err := svc.InvokeTask(adminCtx, "default", "ephem-bot", domain.InvokeRequest{Message: "use warm", SessionID: "s-warm"}); err != nil {
		t.Fatalf("warm pool turn failed: %v", err)
	}
	elapsed := time.Since(t0)
	sbWarm, _ := meta.GetSessionSandbox(adminCtx, "default", "ephem-bot", "s-warm")
	if !strings.HasPrefix(sbWarm, "sbw-") || !slices.Contains(createdBeforeWarmUse, sbWarm) {
		t.Fatalf("expected session s-warm to lease pre-warmed sbw-* sandbox, got %q (warm list=%v)", sbWarm, createdBeforeWarmUse)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected sub-second warm pool allocation, took %v", elapsed)
	}

	// 5. Default persistent shared Agent also claims a pre-warmed sandbox without cold CreateTask.
	if _, err := svc.CreateTask(adminCtx, domain.CreateTaskRequest{
		Name: "warm-agent", Runner: harness.RunnerName, GatewayName: "platform-ai-gw",
	}); err != nil {
		t.Fatalf("create warm-agent failed: %v", err)
	}
	if _, err := svc.InvokeTask(adminCtx, "default", "warm-agent", domain.InvokeRequest{Message: "use warm shared", SessionID: "s1"}); err != nil {
		t.Fatalf("warm-agent turn failed: %v", err)
	}
	haWarm, _ := meta.GetHarnessAgent(adminCtx, "default", "warm-agent")
	if haWarm == nil || !strings.HasPrefix(haWarm.SandboxTaskName, "sbw-") || !slices.Contains(createdBeforeWarmUse, haWarm.SandboxTaskName) {
		t.Fatalf("expected warm-agent to claim pre-warmed sbw-* sandbox, got %+v (warm list=%v)", haWarm, createdBeforeWarmUse)
	}
}

func TestLazySandboxTimeoutPropagationAndPartialOutput(t *testing.T) {
	// 1. Timeout parsing clamps run_shell to [default=60, max=600] and keeps 180s for other tools.
	if got := resolveSandboxToolTimeoutSeconds("run_shell", `{"command":"ls"}`); got != 60 {
		t.Fatalf("expected default run_shell timeout 60, got %d", got)
	}
	if got := resolveSandboxToolTimeoutSeconds("run_shell", `{"command":"make","timeout_seconds":420}`); got != 420 {
		t.Fatalf("expected run_shell timeout 420, got %d", got)
	}
	if got := resolveSandboxToolTimeoutSeconds("run_shell", `{"command":"make","timeout_seconds":9999}`); got != 600 {
		t.Fatalf("expected run_shell timeout clamped to 600, got %d", got)
	}
	if got := resolveSandboxToolTimeoutSeconds("run_shell", `{"command":"npm run dev","background":true,"timeout_seconds":1200}`); got != 30 {
		t.Fatalf("expected background run_shell start timeout 30, got %d", got)
	}
	if got := resolveSandboxToolTimeoutSeconds("shell_job", `{"action":"wait","job_id":"job-1","wait_seconds":45}`); got != 60 {
		t.Fatalf("expected shell_job wait timeout 60 (45+15), got %d", got)
	}
	if got := resolveSandboxToolTimeoutSeconds("read_file", `{"path":"a.txt"}`); got != 180 {
		t.Fatalf("expected non-shell tool timeout 180, got %d", got)
	}

	// 2. streamOutputBuffer retains latest tail slice and preserves partial output with timeout footer.
	var sb streamOutputBuffer
	sb.WriteString("step-1\n" + strings.Repeat("x", maxControlPlanePartialOut) + "\nFINAL_PROGRESS_LINE")
	formatted := sb.FormatWithFooter("[tool execution timed out after 75s waiting for sandbox response]")
	if !strings.Contains(formatted, "... [earlier streamed output omitted]") || !strings.Contains(formatted, "FINAL_PROGRESS_LINE") || !strings.Contains(formatted, "timed out after 75s") {
		t.Fatalf("unexpected formatted partial output: %q", formatted)
	}

	// 3. DownlinkExecTool propagates requested timeout_seconds to bridge.
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, newLazyMockAX(), nil, nil, hub, nil, "")
	sess, cleanup := hub.RegisterBridge("default", "sb-timeout-test", builtin.ToolExecRunnerName)
	defer cleanup()
	var gotTimeout atomic.Int32
	go func() {
		dl := <-sess.Downlink
		gotTimeout.Store(int32(dl.TimeoutSeconds))
		code := 0
		svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
			Task: "sb-timeout-test", Atespace: "default", ReqID: dl.ReqID, ExecID: dl.ExecID,
			SessionID: dl.SessionID, Type: protocol.EventToolExecDone, Tool: dl.ToolName,
			Content: "done", ExitCode: &code,
		})
	}()
	svc.markSandboxTouched("default", "sb-timeout-test")
	exec := &lazySandboxExecutor{
		svc:         svc,
		ha:          domain.HarnessAgent{Atespace: "default", Name: "bot"},
		boundTask:   "sb-timeout-test",
		boundShared: true,
	}
	out, code, _ := exec.ExecuteTool(context.Background(), harness.SandboxToolCall{
		ReqID: "req-tp", Atespace: "default", TaskName: "bot", SessionID: "s1",
		ToolName: "run_shell", ToolArgs: `{"command":"make test","timeout_seconds":360}`,
	})
	if code != 0 || out != "done" || gotTimeout.Load() != 360 {
		t.Fatalf("timeout propagation failed: code=%d out=%q gotTimeout=%d", code, out, gotTimeout.Load())
	}
}
