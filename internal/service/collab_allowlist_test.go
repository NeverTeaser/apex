package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type fakeCollabAXClient struct {
	fakeAXClient
	tasks     map[string]map[string]any
	resumeErr error
}

func (f *fakeCollabAXClient) ResumeTask(ctx context.Context, ns, name string) (map[string]any, error) {
	if f.resumeErr != nil {
		return nil, f.resumeErr
	}
	return f.fakeAXClient.ResumeTask(ctx, ns, name)
}

func (f *fakeCollabAXClient) CreateTask(ctx context.Context, t map[string]any) (map[string]any, error) {
	if f.tasks == nil {
		f.tasks = map[string]map[string]any{}
	}
	if name := mapStr(t, "metadata", "name"); name != "" {
		f.tasks[name] = t
	}
	return f.fakeAXClient.CreateTask(ctx, t)
}
func (f *fakeCollabAXClient) DeleteTask(ctx context.Context, ns, name string) error {
	delete(f.tasks, name)
	return f.fakeAXClient.DeleteTask(ctx, ns, name)
}
func (f *fakeCollabAXClient) GetTask(_ context.Context, _, name string) (map[string]any, error) {
	if t, ok := f.tasks[name]; ok {
		return t, nil
	}
	return nil, errors.New("not found")
}
func (f *fakeCollabAXClient) ListTasks(context.Context, string) (map[string]any, error) {
	items := make([]any, 0, len(f.tasks))
	for _, t := range f.tasks {
		items = append(items, t)
	}
	return map[string]any{"tasks": items}, nil
}

func TestCollabAllowedAgentsDiscoveryAndCallEnforcement(t *testing.T) {
	axFake := &fakeCollabAXClient{tasks: map[string]map[string]any{
		"leader-1": {
			"metadata": map[string]any{"name": "leader-1", "labels": map[string]any{"runner": "builtin-react"}},
			"spec":     map[string]any{"env": []any{map[string]any{"name": "AX_ENABLE_COLLAB", "value": "1"}, map[string]any{"name": "AX_COLLAB_ALLOWED_AGENTS", "value": "worker-ok,worker-suspended"}}},
		},
		"worker-ok":        {"metadata": map[string]any{"name": "worker-ok", "labels": map[string]any{"runner": "demo-script-agent"}}},
		"worker-suspended": {"metadata": map[string]any{"name": "worker-suspended", "labels": map[string]any{"runner": "demo-image-agent"}}},
		"worker-forbidden": {"metadata": map[string]any{"name": "worker-forbidden", "labels": map[string]any{"runner": "pi"}}},
	}}
	hub := NewSessionHub()
	_, c1 := hub.RegisterBridge("default", "worker-ok", "cli-json")
	defer c1()
	_, c2 := hub.RegisterBridge("default", "worker-forbidden", "pi")
	defer c2()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, nil, nil, hub, nil, "")

	found := map[string]bool{}
	for _, c := range svc.ListCollabAgents(context.Background(), "default", "", "leader-1", "") {
		found[c.ID] = true
	}
	if !found["worker-ok"] || !found["worker-suspended"] || found["worker-forbidden"] || found["builtin-react"] || found["omp"] {
		t.Fatalf("unexpected discovery: %+v", found)
	}
	if _, err := svc.CallSubAgent(context.Background(), domain.CollabCallRequest{Atespace: "default", CallerTask: "leader-1", TaskName: "worker-forbidden", Prompt: "x"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden calling worker-forbidden, got %v", err)
	}
	if _, err := svc.CallSubAgent(context.Background(), domain.CollabCallRequest{Atespace: "default", CallerTask: "leader-1", TargetTemplate: "pi", Prompt: "x"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden spawning pi, got %v", err)
	}

	autoResume := false
	axFake.existingWS = map[string]any{"metadata": map[string]any{"name": "platform-go-ws-500m-1gi"}}
	if _, err := svc.CreateTask(context.Background(), domain.CreateTaskRequest{
		Name: "leader-new", Runner: "builtin-react", GatewayName: "platform-ai-gw", CPULimit: "500m", MemoryLimit: "1Gi",
		EnableCollab: true, CollabAllowedAgents: []string{"worker-ok", "leader-new", "worker-ok", "worker-suspended"}, AutoResume: &autoResume,
	}); err != nil {
		t.Fatal(err)
	}
	gotAllow := ""
	for _, raw := range axFake.lastTask["spec"].(map[string]any)["env"].([]any) {
		if m := raw.(map[string]any); m["name"] == "AX_COLLAB_ALLOWED_AGENTS" {
			gotAllow = m["value"].(string)
		}
	}
	if gotAllow != "worker-ok,worker-suspended" || strings.Contains(gotAllow, "leader-new") {
		t.Fatalf("unexpected AX_COLLAB_ALLOWED_AGENTS=%q", gotAllow)
	}
	if _, err := svc.CreateTask(context.Background(), domain.CreateTaskRequest{Name: "readonly-agent", Runner: "builtin-react", GatewayName: "platform-ai-gw", CPULimit: "500m", MemoryLimit: "1Gi", ToolPreset: "readonly", AutoResume: &autoResume}); err != nil {
		t.Fatal(err)
	}
	roEnv := map[string]string{}
	for _, raw := range axFake.lastTask["spec"].(map[string]any)["env"].([]any) {
		m := raw.(map[string]any)
		roEnv[m["name"].(string)] = m["value"].(string)
	}
	if roEnv["AX_TOOL_PRESET"] != "readonly" || roEnv["AX_TOOL_MODE"] != "allowlist" || roEnv["AX_ENABLED_TOOLS"] != "read,grep,glob" {
		t.Fatalf("unexpected tool env vars: %+v", roEnv)
	}
}

func TestCallSubAgentSpawnsWhenTargetTemplateAndCustomTaskNameProvided(t *testing.T) {
	axFake := &fakeCollabAXClient{tasks: map[string]map[string]any{
		"team-team-4625-leader": {
			"metadata": map[string]any{"name": "team-team-4625-leader", "labels": map[string]any{"runner": "builtin-react"}},
			"spec":     map[string]any{"env": []any{map[string]any{"name": "AX_ENABLE_COLLAB", "value": "1"}}},
		},
	}}
	axFake.existingWS = map[string]any{"metadata": map[string]any{"name": "ws-tpl-opencode-1-2gi"}}
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "platform-ai-gw"}, axFake, nil, nil, hub, nil, "")

	// 1. Missing task_name without target_template fails fast with ErrNotFound (never hangs 90s).
	if _, err := svc.CallSubAgent(context.Background(), domain.CollabCallRequest{
		Atespace: "default", CallerTask: "team-team-4625-leader", TeamID: "team-4625",
		TaskName: "ghost-nonexistent", Prompt: "ping",
	}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for nonexistent task without target_template, got %v", err)
	}

	// 2. Providing BOTH target_template + nonexistent custom task_name auto-spawns `sub-team-4625-opencode-env-probe`.
	wantWorker := "sub-team-4625-opencode-env-probe"
	sess, unreg := hub.RegisterBridge("default", wantWorker, "acp")
	defer unreg()
	go func() {
		msg := <-sess.Downlink
		hub.PublishEvent(protocol.BridgeEvent{Atespace: "default", Task: wantWorker, ReqID: msg.ReqID, SessionID: msg.SessionID, Runner: "acp", Type: protocol.EventDelta, Content: "probe-ok"})
		hub.PublishEvent(protocol.BridgeEvent{Atespace: "default", Task: wantWorker, ReqID: msg.ReqID, SessionID: msg.SessionID, Runner: "acp", Type: protocol.EventDone})
	}()
	res, err := svc.CallSubAgent(context.Background(), domain.CollabCallRequest{
		Atespace: "default", CallerTask: "team-team-4625-leader", TeamID: "team-4625",
		TargetTemplate: "omp", TaskName: "opencode-env-probe", Prompt: "inspect workspace",
	})
	if err != nil {
		t.Fatalf("CallSubAgent failed: %v", err)
	}
	if res.WorkerTask != wantWorker || res.Content != "probe-ok" {
		t.Fatalf("unexpected CallSubAgent result: %+v", res)
	}
	if axFake.lastTask == nil || axFake.lastTask["metadata"].(map[string]any)["name"] != wantWorker {
		t.Fatalf("expected CreateTask called for %q, got %+v", wantWorker, axFake.lastTask)
	}
}

func TestCallSubAgentAutoPromoteAndTeamDiscoveryScoping(t *testing.T) {
	axFake := &fakeCollabAXClient{tasks: map[string]map[string]any{
		"team-t1-leader": {
			"metadata": map[string]any{"name": "team-t1-leader", "labels": map[string]any{"runner": "builtin-react", "team": "t1"}},
			"spec":     map[string]any{"env": []any{map[string]any{"name": "AX_ENABLE_COLLAB", "value": "1"}}},
		},
		"unrelated-task": {
			"metadata": map[string]any{"name": "unrelated-task", "labels": map[string]any{"runner": "builtin-react"}},
		},
		"sub-t1-worker1": {
			"metadata": map[string]any{"name": "sub-t1-worker1", "labels": map[string]any{"runner": "omp", "team": "t1"}},
		},
	}}
	axFake.existingWS = map[string]any{"metadata": map[string]any{"name": "platform-omp-ws-1-2gi"}}
	hub := NewSessionHub()
	_, u1 := hub.RegisterBridge("default", "unrelated-task", "builtin-react")
	defer u1()
	_, u2 := hub.RegisterBridge("default", "sub-t1-worker1", "omp")
	defer u2()
	meta := testutil.NewMemMeta()
	if _, err := meta.UpsertSmartAgent(context.Background(), domain.SmartAgent{ID: "agt-marketing", Name: "营销助手", Atespace: "default", TargetTask: "unrelated-task"}); err != nil {
		t.Fatal(err)
	}
	if err := meta.UpsertTeam(context.Background(), domain.AgentTeam{
		ID: "t1", Name: "Team 1", Mode: "instance", Atespace: "default", GatewayName: "platform-ai-gw",
		LeaderRunner: "builtin-react", LeaderTask: "team-t1-leader",
		AllowedTemplates: []string{"omp"}, MaxSubagents: 4, MaxCalls: 1,
	}); err != nil {
		t.Fatal(err)
	}
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "platform-ai-gw"}, axFake, nil, nil, hub, nil, "").WithMetadataStore(meta)

	// 1. Instance team discovery excludes unrelated online tasks, unrelated SmartAgents (when AllowedTemplates is set), and disallowed templates.
	cards := svc.ListCollabAgents(context.Background(), "default", "t1", "team-t1-leader", "")
	found := map[string]bool{}
	for _, c := range cards {
		found[c.Kind+":"+c.ID] = true
	}
	if !found["template:omp"] || !found["online_task:sub-t1-worker1"] || found["online_task:unrelated-task"] || found["template:pi"] || found["smart_agent:agt-marketing"] {
		t.Fatalf("unexpected scoped team discovery: %+v", found)
	}

	// 2. Putting template ID in target_agent_id or task_name auto-promotes and STILL enforces team AllowedTemplates.
	if _, err := svc.CallSubAgent(context.Background(), domain.CollabCallRequest{
		Atespace: "default", CallerTask: "team-t1-leader", TeamID: "t1",
		TargetAgentID: "pi", Prompt: "disallowed template via target_agent_id",
	}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for disallowed template via target_agent_id, got %v", err)
	}
	if _, err := svc.CallSubAgent(context.Background(), domain.CollabCallRequest{
		Atespace: "default", CallerTask: "team-t1-leader", TeamID: "t1",
		TaskName: "pi", Prompt: "disallowed template via task_name",
	}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for disallowed template via task_name, got %v", err)
	}

	// 3. Allowed template via target_agent_id auto-spawns `sub-t1-omp`, and ParentRunID isolates per-turn call budget (MaxCalls=1).
	wantWorker := "sub-t1-omp"
	sess, unreg := hub.RegisterBridge("default", wantWorker, "omp")
	defer unreg()
	go func() {
		for i := 0; i < 2; i++ {
			msg := <-sess.Downlink
			svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{Atespace: "default", Task: wantWorker, ReqID: msg.ReqID, SessionID: msg.SessionID, Runner: "omp", Type: protocol.EventDelta, Content: "ok-" + msg.Content})
			svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{Atespace: "default", Task: wantWorker, ReqID: msg.ReqID, SessionID: msg.SessionID, Runner: "omp", Type: protocol.EventDone})
		}
	}()
	r1, err := svc.CallSubAgent(context.Background(), domain.CollabCallRequest{
		Atespace: "default", CallerTask: "team-t1-leader", TeamID: "t1", ParentRunID: "run-turn-1",
		TargetAgentID: "omp", Prompt: "first",
	})
	if err != nil || r1.WorkerTask != wantWorker || r1.Content != "ok-first" {
		t.Fatalf("expected auto-promoted spawn on turn 1, got res=%+v err=%v", r1, err)
	}
	// Same ParentRunID hits MaxCalls=1 guard.
	if _, err := svc.CallSubAgent(context.Background(), domain.CollabCallRequest{
		Atespace: "default", CallerTask: "team-t1-leader", TeamID: "t1", ParentRunID: "run-turn-1",
		TaskName: "omp", Prompt: "exceed",
	}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("expected MaxCalls=1 enforcement within same ParentRunID, got %v", err)
	}
	// Fresh ParentRunID gets a fresh budget and succeeds via task_name="omp" auto-promotion.
	r2, err := svc.CallSubAgent(context.Background(), domain.CollabCallRequest{
		Atespace: "default", CallerTask: "team-t1-leader", TeamID: "t1", ParentRunID: "run-turn-2",
		TaskName: "omp", Prompt: "second",
	})
	if err != nil || r2.WorkerTask != wantWorker || r2.Content != "ok-second" {
		t.Fatalf("expected auto-promoted spawn on fresh turn 2, got res=%+v err=%v", r2, err)
	}
	// 4. Verify PG-mode postTeamBoardForTerminalRun writes `result` messages with non-empty Template & matching From!
	board := svc.GetTeamBoard(context.Background(), "t1", 20)
	results := 0
	for _, m := range board {
		if m.Kind == "result" && m.From == wantWorker && m.Template == "omp" {
			results++
		}
	}
	if results != 2 {
		t.Fatalf("expected 2 board result messages with From=%q Template=omp, got %d (board=%+v)", wantWorker, results, board)
	}
}

func TestEnsureBridgeOnlineFailsFastOnResourceExhaustedAndFindLeaderTeam(t *testing.T) {
	axFake := &fakeCollabAXClient{
		tasks: map[string]map[string]any{
			"sub-t1-omp": {"metadata": map[string]any{"name": "sub-t1-omp"}},
		},
		resumeErr: errors.New("rpc error: code = ResourceExhausted desc = no worker has room for the actor"),
	}
	meta := testutil.NewMemMeta()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	_ = meta.UpsertTeam(context.Background(), domain.AgentTeam{ID: "t1", Atespace: "default", Name: "Team 1", Mode: "instance", LeaderTask: "team-t1-leader"})

	start := time.Now()
	err := svc.EnsureBridgeOnline(context.Background(), "default", "sub-t1-omp", "default", true, nil)
	if !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable on ResourceExhausted, got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("EnsureBridgeOnline did not fail fast on ResourceExhausted: took %v", time.Since(start))
	}

	tm := svc.FindTeamByLeaderTask(context.Background(), "default", "team-t1-leader")
	if tm == nil || tm.ID != "t1" {
		t.Fatalf("expected FindTeamByLeaderTask to resolve team t1, got %+v", tm)
	}
	if got := svc.FindTeamByLeaderTask(context.Background(), "default", "other-task"); got != nil {
		t.Fatalf("expected nil for non-leader task, got %+v", got)
	}
}

func TestTeamBoardSessionIsolationAndSummary(t *testing.T) {
	meta := testutil.NewMemMeta()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	ctx := context.Background()
	_ = meta.UpsertTeam(ctx, domain.AgentTeam{ID: "t-sess", Atespace: "default", Name: "Session Team", Mode: "instance", LeaderTask: "team-t-sess-leader"})

	// System ready note should not create a fake session entry
	_, _ = svc.PostTeamBoard(ctx, "t-sess", domain.TeamBoardMessage{Kind: "note", From: "system", To: "all", Content: "ready"})

	// Session A: completed 1-round session
	_, _ = svc.PostTeamBoard(ctx, "t-sess", domain.TeamBoardMessage{SessionID: "sess-a", Kind: "goal", From: "user", To: "team-t-sess-leader", Content: "Goal Alpha"})
	_, _ = svc.PostTeamBoard(ctx, "t-sess", domain.TeamBoardMessage{SessionID: "sess-a", Kind: "delegate", From: "team-t-sess-leader", To: "sub-a", Template: "omp", Content: "subtask A"})
	_, _ = svc.PostTeamBoard(ctx, "t-sess", domain.TeamBoardMessage{SessionID: "sess-a", Kind: "result", From: "sub-a", To: "team-t-sess-leader", Template: "omp", Content: "done A"})
	_, _ = svc.PostTeamBoard(ctx, "t-sess", domain.TeamBoardMessage{SessionID: "sess-a", Kind: "summary", From: "team-t-sess-leader", To: "user", Content: "Alpha summary"})

	// Session B: active running session
	_, _ = svc.PostTeamBoard(ctx, "t-sess", domain.TeamBoardMessage{SessionID: "sess-b", Kind: "goal", From: "user", To: "team-t-sess-leader", Content: "Goal Beta"})
	_, _ = svc.PostTeamBoard(ctx, "t-sess", domain.TeamBoardMessage{SessionID: "sess-b", Kind: "delegate", From: "team-t-sess-leader", To: "sub-b", Template: "pi", Content: "subtask B"})

	// Verify session-scoped board isolation
	boardA := svc.GetTeamBoardForSession(ctx, "t-sess", "sess-a", 50)
	if len(boardA) != 4 {
		t.Fatalf("expected 4 messages in sess-a, got %d: %+v", len(boardA), boardA)
	}
	boardB := svc.GetTeamBoardForSession(ctx, "t-sess", "sess-b", 50)
	if len(boardB) != 2 {
		t.Fatalf("expected 2 messages in sess-b, got %d: %+v", len(boardB), boardB)
	}
	boardEmpty := svc.GetTeamBoardForSession(ctx, "t-sess", "sess-fresh", 50)
	if len(boardEmpty) != 0 {
		t.Fatalf("expected 0 messages in fresh session, got %d", len(boardEmpty))
	}

	// Verify ListTeamSessions returns accurate statuses & excludes system ready note
	sessions, err := svc.ListTeamSessions(ctx, "t-sess")
	if err != nil {
		t.Fatalf("ListTeamSessions error: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("expected 2 sessions (sess-a, sess-b), got %d: %+v", len(sessions), sessions)
	}
	byID := map[string]domain.TeamSessionSummary{}
	for _, s := range sessions {
		byID[s.SessionID] = s
	}
	if byID["sess-a"].Status != "completed" || byID["sess-a"].RoundCount != 1 || byID["sess-a"].MessageCount != 4 {
		t.Fatalf("unexpected sess-a summary: %+v", byID["sess-a"])
	}
	if byID["sess-b"].Status != "running" || byID["sess-b"].RoundCount != 1 || byID["sess-b"].MessageCount != 2 {
		t.Fatalf("unexpected sess-b summary: %+v", byID["sess-b"])
	}
}

func TestUpdateTeamPersistsEditableFields(t *testing.T) {
	meta := testutil.NewMemMeta()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	ctx := context.Background()
	_ = meta.UpsertTeam(ctx, domain.AgentTeam{
		ID: "t-edit", Atespace: "default", Name: "Old Name", Description: "old",
		Mode: "instance", LeaderTask: "team-t-edit-leader", LeaderRunner: "builtin-react",
		GatewayName: "gw-old", MaxSubagents: 4, MaxCalls: 8,
	})

	newName, newDesc, newGW := "Updated Team Name", "new desc", "gw-new"
	newSub, newCalls := 3, 7
	newAllowed := []string{"omp", "pi"}
	updated, err := svc.UpdateTeam(ctx, "t-edit", domain.UpdateTeamRequest{
		Name: &newName, Description: &newDesc, GatewayName: &newGW,
		AllowedTemplates: &newAllowed, MaxSubagents: &newSub, MaxCalls: &newCalls,
	})
	if err != nil {
		t.Fatalf("UpdateTeam failed: %v", err)
	}
	if updated.Name != newName || updated.Description != newDesc || updated.GatewayName != newGW || updated.MaxSubagents != 3 || updated.MaxCalls != 7 || len(updated.AllowedTemplates) != 2 {
		t.Fatalf("unexpected updated team: %+v", updated)
	}

	// Clearing AllowedTemplates to empty slice resets to "all runtimes"
	emptyAllowed := []string{}
	updated2, err := svc.UpdateTeam(ctx, "t-edit", domain.UpdateTeamRequest{AllowedTemplates: &emptyAllowed})
	if err != nil || len(updated2.AllowedTemplates) != 0 {
		t.Fatalf("expected clearing AllowedTemplates to succeed, got %+v err=%v", updated2.AllowedTemplates, err)
	}

	// Out-of-range quota rejected
	badSub := 99
	if _, err := svc.UpdateTeam(ctx, "t-edit", domain.UpdateTeamRequest{MaxSubagents: &badSub}); !errors.Is(err, errInv) {
		t.Fatalf("expected errInv for max_subagents=99, got %v", err)
	}
}

func TestAsyncCollabWatchdogTimesOutCancelsSandboxAndRefundsZeroEventBudget(t *testing.T) {
	axFake := &fakeCollabAXClient{
		tasks: map[string]map[string]any{
			"team-t-wd-leader": {"metadata": map[string]any{"name": "team-t-wd-leader"}},
			"sub-t-wd-omp":     {"metadata": map[string]any{"name": "sub-t-wd-omp", "labels": map[string]any{"runner": "omp", "team": "t-wd"}}},
		},
	}
	hub := NewSessionHub()
	sess, unregister := hub.RegisterBridge("default", "sub-t-wd-omp", "omp")
	defer unregister()

	meta := testutil.NewMemMeta()
	ctx := context.Background()
	_ = meta.UpsertTeam(ctx, domain.AgentTeam{
		ID: "t-wd", Atespace: "default", Name: "Watchdog Team", Mode: "instance",
		LeaderTask: "team-t-wd-leader", MaxSubagents: 4, MaxCalls: 1,
	})
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, axFake, nil, nil, hub, nil, "").WithMetadataStore(meta)
	svc.idleTimeoutUnit = 25 * time.Millisecond
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := svc.Shutdown(shutCtx); err != nil {
			t.Fatalf("Shutdown timed out: %v", err)
		}
	}()

	res, err := svc.CallSubAgent(ctx, domain.CollabCallRequest{
		Atespace:           "default",
		TeamID:             "t-wd",
		ParentRunID:        "run-leader-1",
		CallerTask:         "team-t-wd-leader",
		TaskName:           "sub-t-wd-omp",
		Prompt:             "compute 17*23+89",
		Async:              true,
		IdleTimeoutSeconds: 2, // 50ms with idleTimeoutUnit=25ms
	})
	if err != nil || res.Status != "running" || res.RunID == "" {
		t.Fatalf("expected async dispatch running, got res=%+v err=%v", res, err)
	}

	// Drain initial DownlinkUserMsg from sandbox bridge.
	select {
	case msg := <-sess.Downlink:
		if msg.Type != protocol.DownlinkUserMsg || msg.ReqID != res.RunID {
			t.Fatalf("unexpected first downlink: %+v", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("did not receive DownlinkUserMsg")
	}

	// Watchdog must send DownlinkCancel after ~50ms of zero events.
	select {
	case msg := <-sess.Downlink:
		if msg.Type != protocol.DownlinkCancel || msg.ReqID != res.RunID {
			t.Fatalf("expected DownlinkCancel for %s, got %+v", res.RunID, msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watchdog did not send DownlinkCancel on idle timeout")
	}

	// Wait for watchdog completeRun -> onFinished -> MarkRunTerminal.
	hub.WaitRunDone(ctx, res.RunID, 2*time.Second)
	probed, err := svc.ProbeCollabRun(ctx, res.RunID)
	if probed.Status != "failed" || !strings.Contains(probed.Error, "超时") {
		t.Fatalf("expected failed timeout run, got %+v (err=%v)", probed, err)
	}
	if hub.HasActiveRun("default", "sub-t-wd-omp") {
		t.Fatal("expected activeRuns released after async timeout")
	}

	// Because 0 events were emitted, MaxCalls=1 budget was rolled back so a retry dispatch succeeds.
	res2, err := svc.CallSubAgent(ctx, domain.CollabCallRequest{
		Atespace:           "default",
		TeamID:             "t-wd",
		ParentRunID:        "run-leader-1",
		CallerTask:         "team-t-wd-leader",
		TaskName:           "sub-t-wd-omp",
		Prompt:             "retry after stall",
		Async:              true,
		IdleTimeoutSeconds: 10,
	})
	if err != nil || res2.RunID == "" {
		t.Fatalf("expected refunded budget to allow retry dispatch, got res=%+v err=%v", res2, err)
	}
}

func TestProbeCollabRunCancelsStaleSandboxRun(t *testing.T) {
	hub := NewSessionHub()
	sess, unregister := hub.RegisterBridge("default", "sub-stale-omp", "omp")
	defer unregister()

	meta := testutil.NewMemMeta()
	ctx := context.Background()
	staleAt := time.Now().UTC().Add(-6 * time.Minute)
	_ = meta.CreateRun(ctx, domain.AgentRun{
		ID: "run-stale-1", Atespace: "default", TaskName: "sub-stale-omp",
		SessionID: "default", Runner: "omp", Status: "running", CreatedAt: staleAt,
	})
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, hub, nil, "").WithMetadataStore(meta)

	probed, err := svc.ProbeCollabRun(ctx, "run-stale-1")
	if err != nil {
		t.Fatalf("ProbeCollabRun error: %v", err)
	}
	if probed.Status != "failed" {
		t.Fatalf("expected stale run finalized as failed, got %+v", probed)
	}
	select {
	case msg := <-sess.Downlink:
		if msg.Type != protocol.DownlinkCancel || msg.ReqID != "run-stale-1" {
			t.Fatalf("expected DownlinkCancel for stale run, got %+v", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("expected ProbeCollabRun -> CheckStaleRun to cancel hung sandbox turn")
	}
}
