package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func newSwarmTestService(t *testing.T) (*HubService, *testutil.MemMeta, *fakeCollabAXClient) {
	t.Helper()
	ax := &fakeCollabAXClient{tasks: map[string]map[string]any{}}
	meta := testutil.NewMemMeta()
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultGatewayName: "platform-ai-gw", DefaultModel: "gpt-4o-mini"}, ax, nil, nil, hub, nil, "").
		WithMetadataStore(meta).
		WithHarnessEngine(harness.NewEngine(8, nil))
	meta.Models["mc-default"] = domain.ModelConfig{ID: "mc-default", Name: "Default", ModelID: "gpt-4o-mini", IsDefault: true, IsShared: true, GatewayName: "platform-ai-gw"}
	meta.Models["mc-pro"] = domain.ModelConfig{ID: "mc-pro", Name: "Pro", ModelID: "gpt-5-pro", IsShared: true, GatewayName: "platform-ai-gw"}
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	return svc, meta, ax
}

func TestSwarmLifecycleDoorbellNudgeStallAndControls(t *testing.T) {
	svc, meta, _ := newSwarmTestService(t)
	ctx := context.Background()

	// Prevent background auto-dispatch during deterministic step verification by registering
	// an OMP leader + OMP workers backed by a mock bridge channel we read directly.
	team, err := svc.CreateTeam(ctx, domain.CreateTeamRequest{
		ID: "swarm-eng", Name: "蜂群研发队", LeaderRunner: "omp",
		AllowedTemplates: []string{"omp", "pi", "builtin-react"}, MaxSubagents: 6,
	})
	if err != nil {
		t.Fatalf("CreateTeam failed: %v", err)
	}
	if !strings.Contains(team.LeaderTask, "team-swarm-eng-leader") {
		t.Fatalf("unexpected leader task: %s", team.LeaderTask)
	}

	// Register online mock bridge for leader so doorbell dispatches cleanly and we can inspect DownlinkMessages.
	leaderBridge, leaderUnreg := svc.hub.RegisterBridge("default", team.LeaderTask, "omp")
	defer leaderUnreg()

	now := time.Now().UTC()
	var clockMu sync.Mutex
	svc.swarmClock = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now }
	svc.swarmStallThreshold = 10 * time.Millisecond

	// 1. StartSwarm creates swarm and rings @coordinator doorbell.
	started, err := svc.StartSwarm(ctx, domain.SwarmStartRequest{
		TeamID: team.ID, SessionID: "sess-alpha", Goal: "重写解析器并补充测试",
	})
	if err != nil {
		t.Fatalf("StartSwarm failed: %v", err)
	}
	swarmID := started["swarm_id"].(string)
	var coordDL protocol.DownlinkMessage
	select {
	case coordDL = <-leaderBridge.Downlink:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for coordinator doorbell wakeup")
	}
	if coordDL.SwarmID != swarmID || coordDL.SwarmMember != domain.SwarmCoordinator || !strings.Contains(coordDL.Content, "重写解析器并补充测试") {
		t.Fatalf("unexpected coordinator downlink: %+v", coordDL)
	}

	// 2. Coordinator sets title, plan, creates channel, adds single worker + sharded group.
	if _, err := svc.SwarmTitle(ctx, swarmID, "default", domain.SwarmCoordinator, "", "Parser Rewrite"); err != nil {
		t.Fatalf("SwarmTitle failed: %v", err)
	}
	if _, err := svc.SwarmPlan(ctx, swarmID, "default", domain.SwarmCoordinator, "", domain.SwarmPlan{
		Goal:    &domain.SwarmPlanGoal{Title: "Parser Rewrite", Line: "Clean RD parser + tests"},
		Tasks:   map[string]string{"parser": "Implement RD parser", "verifier": "Run suite"},
		Threads: []domain.SwarmPlanThread{{ID: "core", Title: "Core", Tasks: []string{"parser", "web-1", "web-2"}}},
	}); err != nil {
		t.Fatalf("SwarmPlan failed: %v", err)
	}
	if _, err := svc.SwarmChannel(ctx, domain.SwarmChannelRequest{SwarmID: swarmID, CallerMember: domain.SwarmCoordinator, Action: "create", Name: "backend"}); err != nil {
		t.Fatalf("SwarmChannel create failed: %v", err)
	}

	// Complete coordinator's initial turn before workers report back.
	svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: team.LeaderTask, ReqID: coordDL.ReqID, Type: protocol.EventDone, Runner: "omp", Content: "已拆分给 Worker"})

	// Add worker "parser" (omp) and numbered group "web" (tasks len 2).
	add1, err := svc.SwarmAdd(ctx, domain.SwarmAddRequest{
		SwarmID: swarmID, Atespace: "default", CallerMember: domain.SwarmCoordinator,
		Name: "parser", Template: "omp", Brief: "Own parser.go and pass tests", Channels: []string{"backend"},
	})
	if err != nil || len(add1.Added) != 1 || add1.Added[0].Name != "parser" {
		t.Fatalf("SwarmAdd parser failed: %+v err=%v", add1, err)
	}
	parserTask := add1.Added[0].TaskName
	parserBridge, parserUnreg := svc.hub.RegisterBridge("default", parserTask, "omp")
	defer parserUnreg()

	var parserDL protocol.DownlinkMessage
	select {
	case parserDL = <-parserBridge.Downlink:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for parser initial brief dispatch")
	}
	if parserDL.SwarmID != swarmID || parserDL.SwarmMember != "parser" || !strings.Contains(parserDL.Content, "Own parser.go") {
		t.Fatalf("unexpected parser downlink: %+v", parserDL)
	}

	// 3. Pending HITL approval surfaces member as "blocked" in snapshot.
	svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{
		Atespace: "default", Task: parserTask, ReqID: parserDL.ReqID,
		Type: protocol.EventApprovalRequest, ApprovalID: "ap-parser-1", Tool: "run_shell", ToolInput: `{"command":"go test ./..."}`,
	})
	snap, err := svc.GetSwarmSnapshot(ctx, swarmID, "", "", "")
	if err != nil || snap.Swarm == nil || len(snap.Swarm.Blocked) != 1 || snap.Swarm.Blocked[0].ApprovalID != "ap-parser-1" {
		t.Fatalf("expected parser blocked on approval, got %+v err=%v", snap.Swarm, err)
	}
	// Conditional ETag check returns Unchanged=true.
	snapUnchanged, err := svc.GetSwarmSnapshot(ctx, swarmID, "", "", snap.ETag)
	if err != nil || !snapUnchanged.Unchanged {
		t.Fatalf("expected unchanged snapshot on matching ETag, got %+v err=%v", snapUnchanged, err)
	}

	// 4. Silent-turn nudge: parser finishes turn WITHOUT posting to board -> doorbell nudges parser once!
	svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: parserTask, ReqID: parserDL.ReqID, Type: protocol.EventDone, Runner: "omp", Content: "silent finish"})
	var nudgeDL protocol.DownlinkMessage
	select {
	case nudgeDL = <-parserBridge.Downlink:
	case <-time.After(3 * time.Second):
		t.Fatal("expected silent-turn nudge for parser")
	}
	if !strings.Contains(nudgeDL.Content, "ended without posting") {
		t.Fatalf("expected nudge prompt, got: %s", nudgeDL.Content)
	}

	// 5. Parser posts @you question -> OpenAsks includes that seq; human replies -> clears OpenAsks!
	askPost, err := svc.SwarmPost(ctx, domain.SwarmPostRequest{
		SwarmID: swarmID, Atespace: "default", CallerMember: "parser", Text: "@you should parser support strict mode?",
	})
	if err != nil {
		t.Fatalf("parser ask post failed: %v", err)
	}
	svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: parserTask, ReqID: nudgeDL.ReqID, Type: protocol.EventDone, Runner: "omp", Content: "asked user"})
	snapAsk, _ := svc.GetSwarmSnapshot(ctx, swarmID, "", "", "")
	if len(snapAsk.Swarm.Asks) != 1 || snapAsk.Swarm.Asks[0] != askPost.Seq {
		t.Fatalf("expected open ask #%d, got %v", askPost.Seq, snapAsk.Swarm.Asks)
	}

	// Human replies on board as "you" mentioning @parser -> clears ask AND wakes @parser!
	if _, err := svc.SwarmPost(ctx, domain.SwarmPostRequest{
		SwarmID: swarmID, As: domain.SwarmYou, Text: "@parser yes, enable strict mode",
	}); err != nil {
		t.Fatalf("human reply failed: %v", err)
	}
	var replyWakeDL protocol.DownlinkMessage
	select {
	case replyWakeDL = <-parserBridge.Downlink:
	case <-time.After(3 * time.Second):
		t.Fatal("expected @parser woken by human reply")
	}
	if !strings.Contains(replyWakeDL.Content, "enable strict mode") {
		t.Fatalf("unexpected wake content: %s", replyWakeDL.Content)
	}

	// 6. Parser posts @coordinator [done] -> marks parser done=true & wakes coordinator!
	if _, err := svc.SwarmPost(ctx, domain.SwarmPostRequest{
		SwarmID: swarmID, Atespace: "default", CallerMember: "parser", Text: "@coordinator [done] strict parser implemented",
	}); err != nil {
		t.Fatalf("parser done post failed: %v", err)
	}
	svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: parserTask, ReqID: replyWakeDL.ReqID, Type: protocol.EventDone, Runner: "omp"})
	select {
	case coordDL = <-leaderBridge.Downlink:
	case <-time.After(3 * time.Second):
		t.Fatal("expected @coordinator woken by parser [done]")
	}
	svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: team.LeaderTask, ReqID: coordDL.ReqID, Type: protocol.EventDone, Runner: "omp"})

	// 7. Hot-switch parser's model while waiting.
	swModel, err := svc.SwarmModel(ctx, domain.SwarmModelRequest{
		SwarmID: swarmID, CallerMember: domain.SwarmCoordinator, Name: "parser", ModelConfigID: "mc-pro",
	})
	if err != nil || swModel["model"] != "gpt-5-pro" {
		t.Fatalf("SwarmModel failed: %+v err=%v", swModel, err)
	}

	// 8. Stall monitor fires after quiet threshold when all members are waiting and swarm not done.
	svc.SweepSwarm(ctx, swarmID) // starts QuietSince clock
	clockMu.Lock()
	now = now.Add(5 * time.Minute)
	clockMu.Unlock()
	svc.SweepSwarm(ctx, swarmID) // triggers @coordinator [stall]
	select {
	case stallDL := <-leaderBridge.Downlink:
		if !strings.Contains(stallDL.Content, "[stall]") {
			t.Fatalf("expected stall alert in coordinator wake, got %s", stallDL.Content)
		}
		svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: team.LeaderTask, ReqID: stallDL.ReqID, Type: protocol.EventDone, Runner: "omp"})
	case <-time.After(3 * time.Second):
		t.Fatal("expected stall alert to wake coordinator")
	}

	// 9. Coordinator cannot reuse killed member name; kill removes worker cleanly.
	if _, err := svc.SwarmKill(ctx, domain.SwarmKillRequest{SwarmID: swarmID, CallerMember: domain.SwarmCoordinator, Name: "parser"}); err != nil {
		t.Fatalf("SwarmKill failed: %v", err)
	}
	if _, err := svc.SwarmAdd(ctx, domain.SwarmAddRequest{
		SwarmID: swarmID, Atespace: "default", CallerMember: domain.SwarmCoordinator, Name: "parser", Brief: "reuse attempt",
	}); err == nil {
		t.Fatal("expected reusing killed name to fail")
	}

	// 10. Coordinator posts [done] summary -> marks Swarm done!
	if _, err := svc.SwarmPost(ctx, domain.SwarmPostRequest{
		SwarmID: swarmID, Atespace: "default", CallerMember: domain.SwarmCoordinator, Text: "[done] Parser rewrite complete and verified.",
	}); err != nil {
		t.Fatalf("coordinator done post failed: %v", err)
	}
	finalSnap, err := svc.GetSwarmSnapshot(ctx, swarmID, "", "", "")
	if err != nil || finalSnap.Swarm == nil || finalSnap.Swarm.Done == nil || !strings.Contains(finalSnap.Swarm.Done.Summary, "Parser rewrite complete") {
		t.Fatalf("expected swarm done summary, got %+v", finalSnap.Swarm)
	}

	// 11. Legacy team.sessions & team.listBoard see Swarm session/posts seamlessly!
	sessions, err := svc.ListTeamSessions(ctx, team.ID)
	if err != nil || len(sessions) == 0 || sessions[0].SessionID != "sess-alpha" || sessions[0].Status != "completed" {
		t.Fatalf("expected Swarm session in ListTeamSessions, got %+v err=%v", sessions, err)
	}
	legacyBoard := svc.GetTeamBoardForSession(ctx, team.ID, "sess-alpha", 50)
	if len(legacyBoard) == 0 {
		t.Fatal("expected legacy board view to project Swarm posts")
	}

	// 12. Tenant isolation: another tenant cannot read this Swarm.
	otherCtx := domain.WithActiveTenant(ctx, "tenant-other")
	if _, err := svc.GetSwarmSnapshot(otherCtx, swarmID, "", "", ""); err == nil {
		t.Fatal("expected cross-tenant GetSwarmSnapshot rejected")
	}

	// 13. Deleting team cleans up swarms.
	if err := svc.DeleteTeam(ctx, team.ID); err != nil {
		t.Fatalf("DeleteTeam failed: %v", err)
	}
	if sw, _ := meta.GetSwarm(ctx, swarmID); sw != nil {
		t.Fatalf("expected swarm cleaned up on DeleteTeam")
	}
}

func TestRunTeamSyncAutoCompletesDirectCoordinatorAnswer(t *testing.T) {
	svc, _, _ := newSwarmTestService(t)
	ctx := context.Background()

	team, err := svc.CreateTeam(ctx, domain.CreateTeamRequest{
		ID: "sync-team", Name: "同步兼容团队", LeaderRunner: "omp",
	})
	if err != nil {
		t.Fatalf("CreateTeam failed: %v", err)
	}
	leaderBridge, unreg := svc.hub.RegisterBridge("default", team.LeaderTask, "omp")
	defer unreg()

	go func() {
		dl := <-leaderBridge.Downlink
		svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
			Atespace: "default", Task: team.LeaderTask, ReqID: dl.ReqID, Type: protocol.EventDelta, Runner: "omp", Content: "Direct answer 42",
		})
		svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
			Atespace: "default", Task: team.LeaderTask, ReqID: dl.ReqID, Type: protocol.EventDone, Runner: "omp",
		})
	}()

	res, err := svc.RunTeam(ctx, team.ID, domain.RunTeamRequest{Goal: "What is 6*7?", SessionID: "s-sync", TimeoutSeconds: 10})
	if err != nil {
		t.Fatalf("RunTeam sync failed: %v", err)
	}
	inv, ok := res["result"].(domain.InvokeResult)
	if !ok || !strings.Contains(inv.Content, "Direct answer 42") {
		t.Fatalf("expected direct answer wrapped in TeamRunResponse, got %+v", res)
	}
}

func TestSwarmDoneCancelsLingeringWorkerAndPreventsLateWake(t *testing.T) {
	svc, meta, _ := newSwarmTestService(t)
	ctx := context.Background()

	team, err := svc.CreateTeam(ctx, domain.CreateTeamRequest{
		ID: "done-guard-team", Name: "Done Guard Team", LeaderRunner: "omp",
	})
	if err != nil {
		t.Fatalf("CreateTeam failed: %v", err)
	}
	leaderBridge, unregLeader := svc.hub.RegisterBridge("default", team.LeaderTask, "omp")
	defer unregLeader()

	startRes, err := svc.StartSwarm(ctx, domain.SwarmStartRequest{TeamID: team.ID, SessionID: "s-guard", Goal: "run"})
	if err != nil {
		t.Fatalf("StartSwarm failed: %v", err)
	}
	swarmID := startRes["swarm_id"].(string)
	dl := <-leaderBridge.Downlink

	addRes, err := svc.SwarmAdd(ctx, domain.SwarmAddRequest{
		SwarmID: swarmID, Atespace: "default", CallerMember: domain.SwarmCoordinator,
		Name: "slow", Brief: "slow task", Template: "omp",
	})
	if err != nil {
		t.Fatalf("SwarmAdd failed: %v", err)
	}
	slowTask := addRes.Added[0].TaskName
	slowBridge, unregSlow := svc.hub.RegisterBridge("default", slowTask, "omp")
	defer unregSlow()

	// Drain initial brief on slow worker (now actively running and NOT done).
	<-slowBridge.Downlink

	// Coordinator posts a mention to @slow, then decides to wrap up with [done] anyway.
	if _, err := svc.SwarmPost(ctx, domain.SwarmPostRequest{
		SwarmID: swarmID, Atespace: "default", CallerMember: domain.SwarmCoordinator,
		Text: "@slow hurry up",
	}); err != nil {
		t.Fatalf("mention post failed: %v", err)
	}
	if _, err := svc.SwarmPost(ctx, domain.SwarmPostRequest{
		SwarmID: swarmID, Atespace: "default", CallerMember: domain.SwarmCoordinator,
		Text: "[done] Final summary without waiting for slow worker.",
	}); err != nil {
		t.Fatalf("done post failed: %v", err)
	}
	svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: team.LeaderTask, ReqID: dl.ReqID, Type: protocol.EventDone, Runner: "omp"})

	// Sweep should NOT wake @slow on the stale "@slow hurry up" mention, and @slow's lingering run is cleared.
	svc.SweepSwarm(ctx, swarmID)
	members, _ := meta.ListSwarmMembers(ctx, swarmID)
	for _, m := range members {
		if m.Name == "slow" && m.ActiveRunID != "" {
			t.Fatalf("expected lingering @slow ActiveRunID canceled on [done], got %q", m.ActiveRunID)
		}
	}
	select {
	case unexpected := <-slowBridge.Downlink:
		if unexpected.Type == "chat" {
			t.Fatalf("unexpected late wake delivered to @slow after [done]: %+v", unexpected)
		}
	case <-time.After(150 * time.Millisecond):
	}
}

func TestTeamPresetRosterValidationAndSwarmAutoBinding(t *testing.T) {
	svc, _, ax := newSwarmTestService(t)
	ctx := context.Background()

	sk, err := svc.UpsertSkill(ctx, domain.UpsertSkillRequest{
		ID: "sk-go", Name: "Go Best Practices", Content: "Always run go test -race.",
	})
	if err != nil {
		t.Fatalf("UpsertSkill failed: %v", err)
	}
	mcpSrv, err := svc.UpsertMCPServer(ctx, domain.UpsertMCPServerRequest{
		ID: "mcp-db", Name: "DB Query", Transport: "http", Endpoint: "http://127.0.0.1:9999/mcp",
	})
	if err != nil {
		t.Fatalf("UpsertMCPServer failed: %v", err)
	}

	// Invalid duplicate callsign rejected.
	if _, err := svc.CreateTeam(ctx, domain.CreateTeamRequest{
		ID: "bad-roster", Name: "Bad", LeaderRunner: "omp",
		Roster: []domain.TeamExpert{{Name: "sec"}, {Name: "SEC"}},
	}); err == nil {
		t.Fatal("expected duplicate roster callsign rejected")
	}

	// Create team with 2 preset experts.
	team, err := svc.CreateTeam(ctx, domain.CreateTeamRequest{
		ID: "roster-team", Name: "专家蜂群", LeaderRunner: "omp",
		AllowedTemplates: []string{"omp", "pi"},
		Roster: []domain.TeamExpert{
			{
				Name: "backend", Title: "后端架构师", Description: "负责 Go API 与存储设计",
				SystemPrompt: "Always check concurrency safety and SQL indexes.",
				Runner:       "pi", Model: "deepseek-r1",
				SkillIDs:    []string{sk.ID},
				MCPBindings: []domain.MCPBinding{{MCPID: mcpSrv.ID, AllowedTools: []string{"query"}}},
				AutoJoin:    true,
			},
			{
				Name: "sec", Title: "安全评审", Description: "负责权限与隔离审计",
				SystemPrompt: "Audit multi-tenant boundaries strictly.",
				Runner:       "omp",
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateTeam with roster failed: %v", err)
	}
	if len(team.Roster) != 2 || team.Roster[0].Name != "backend" || !team.Roster[0].AutoJoin {
		t.Fatalf("unexpected persisted roster: %+v", team.Roster)
	}

	leaderBridge, unregLeader := svc.hub.RegisterBridge("default", team.LeaderTask, "omp")
	defer unregLeader()

	startRes, err := svc.StartSwarm(ctx, domain.SwarmStartRequest{TeamID: team.ID, SessionID: "s-roster", Goal: "Design quota system"})
	if err != nil {
		t.Fatalf("StartSwarm failed: %v", err)
	}
	swarmID := startRes["swarm_id"].(string)

	// Coordinator wake prompt must include preset roster section.
	dl := <-leaderBridge.Downlink
	if !strings.Contains(dl.Content, "@backend") || !strings.Contains(dl.Content, "后端架构师") || !strings.Contains(dl.Content, "默认优先参与") {
		t.Fatalf("expected coordinator wake to include preset roster, got:\n%s", dl.Content)
	}
	svc.RecordBridgeEvent(ctx, protocol.BridgeEvent{Atespace: "default", Task: team.LeaderTask, ReqID: dl.ReqID, Type: protocol.EventDone, Runner: "omp"})

	// Coordinator summons @backend without specifying template/model -> auto-inherits pi + deepseek-r1 + system prompt + skills + MCP!
	addRes, err := svc.SwarmAdd(ctx, domain.SwarmAddRequest{
		SwarmID: swarmID, Atespace: "default", CallerMember: domain.SwarmCoordinator,
		Name: "backend", Brief: "Design rate limiter storage",
	})
	if err != nil || len(addRes.Added) != 1 {
		t.Fatalf("SwarmAdd preset expert failed: %+v err=%v", addRes, err)
	}
	added := addRes.Added[0]
	if added.Runtime != "pi" || added.Model != "deepseek-r1" {
		t.Fatalf("expected preset runtime=pi model=deepseek-r1, got runtime=%q model=%q", added.Runtime, added.Model)
	}
	// Verify spawned task received expert's SystemPrompt, SkillIDs, and MCPBindings in its AX task spec env.
	taskMap, err := ax.GetTask(ctx, "default", added.TaskName)
	if err != nil {
		t.Fatalf("GetTask for spawned preset expert failed: %v", err)
	}
	envStr := fmt.Sprintf("%v", taskMap["spec"])
	for _, want := range []string{"Always check concurrency safety", "sk-go", "mcp-db"} {
		if !strings.Contains(envStr, want) {
			t.Fatalf("expected spawned preset task env to contain %q, got %s", want, envStr)
		}
	}

	// SwarmStatus should still list unjoined preset expert @sec (and omit already joined @backend from available roster).
	statusRes, err := svc.SwarmStatus(ctx, swarmID, "default", domain.SwarmCoordinator)
	if err != nil {
		t.Fatalf("SwarmStatus failed: %v", err)
	}
	statusText, _ := statusRes["text"].(string)
	if !strings.Contains(statusText, "@sec") || !strings.Contains(statusText, "安全评审") {
		t.Fatalf("expected SwarmStatus to advertise unjoined preset @sec, got:\n%s", statusText)
	}

	// UpdateTeam can update roster cleanly.
	updatedRoster := []domain.TeamExpert{{Name: "qa", Title: "测试专家", Description: "负责集成验证"}}
	updated, err := svc.UpdateTeam(ctx, team.ID, domain.UpdateTeamRequest{Roster: &updatedRoster})
	if err != nil || len(updated.Roster) != 1 || updated.Roster[0].Name != "qa" {
		t.Fatalf("UpdateTeam roster failed: %+v err=%v", updated, err)
	}
}

func TestClipStrPreservesUTF8Boundaries(t *testing.T) {
	sample := "我们要发布「Apex Agent Hub · Swarm 多智能体蜂群」新版本，核心亮点包括：对话优先交互与实时关系图回放。"
	for n := 0; n <= len(sample)+2; n++ {
		got := clipStr(sample, n)
		if !utf8.ValidString(got) {
			t.Fatalf("clipStr(sample, %d) produced invalid UTF-8: %x", n, []byte(got))
		}
		if len(got) > n {
			t.Fatalf("clipStr(sample, %d) exceeded byte cap: len=%d", n, len(got))
		}
	}
}

func TestSwarmWaitDoesNotClobberConcurrentMemberUpdates(t *testing.T) {
	svc, meta, _ := newSwarmTestService(t)
	ctx := context.Background()

	team, err := svc.CreateTeam(ctx, domain.CreateTeamRequest{
		ID: "swarm-race", Name: "Race Guard Team", LeaderRunner: "omp",
		AllowedTemplates: []string{"omp"}, MaxSubagents: 4,
	})
	if err != nil {
		t.Fatalf("CreateTeam failed: %v", err)
	}
	sw, err := svc.EnsureTeamSwarm(ctx, team.ID, "sess-race", "Race Test")
	if err != nil {
		t.Fatalf("EnsureTeamSwarm failed: %v", err)
	}
	// Insert a worker directly in waiting state.
	if err := meta.UpsertSwarmMember(ctx, domain.SwarmMember{
		SwarmID: sw.ID, Name: "worker", Role: "worker", TaskName: "sub-race-worker",
		SessionID: "sw-race-worker", Runtime: "omp", Model: "gpt-4o-mini",
		ModelConfigID: "mc-default", Parent: domain.SwarmCoordinator, LastReadSeq: 0,
	}); err != nil {
		t.Fatalf("UpsertSwarmMember failed: %v", err)
	}

	waitDone := make(chan error, 1)
	go func() {
		_, werr := svc.SwarmWait(ctx, sw.ID, "default", "worker", nil, false, 10)
		waitDone <- werr
	}()

	// Wait until the waiter subscription is registered, then concurrently switch model AND post a message.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		svc.swarmMu.Lock()
		nWaiters := len(svc.swarmWaiters[sw.ID])
		svc.swarmMu.Unlock()
		if nWaiters > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if _, err := svc.SwarmModel(ctx, domain.SwarmModelRequest{
		SwarmID: sw.ID, Atespace: "default", CallerMember: domain.SwarmCoordinator,
		Name: "worker", ModelConfigID: "mc-pro",
	}); err != nil {
		t.Fatalf("SwarmModel failed: %v", err)
	}
	post, err := svc.SwarmPost(ctx, domain.SwarmPostRequest{
		SwarmID: sw.ID, Atespace: "default", CallerMember: domain.SwarmCoordinator,
		Text: "@worker please proceed with pro model",
	})
	if err != nil {
		t.Fatalf("SwarmPost failed: %v", err)
	}
	if werr := <-waitDone; werr != nil {
		t.Fatalf("SwarmWait failed: %v", werr)
	}

	members, err := meta.ListSwarmMembers(ctx, sw.ID)
	if err != nil {
		t.Fatalf("ListSwarmMembers failed: %v", err)
	}
	var got *domain.SwarmMember
	for i := range members {
		if members[i].Name == "worker" {
			got = &members[i]
			break
		}
	}
	if got == nil {
		t.Fatal("worker member missing")
	}
	if got.ModelConfigID != "mc-pro" || got.Model != "gpt-5-pro" {
		t.Fatalf("SwarmWait clobbered concurrent SwarmModel update: got model=%q mc=%q", got.Model, got.ModelConfigID)
	}
	if got.LastReadSeq < post.Seq {
		t.Fatalf("expected LastReadSeq >= %d, got %d", post.Seq, got.LastReadSeq)
	}
}

func TestSwarmCrossTenantGuardsAndRuntimeMapCleanup(t *testing.T) {
	svc, meta, _ := newSwarmTestService(t)
	ctx := context.Background()

	team, err := svc.CreateTeam(ctx, domain.CreateTeamRequest{
		ID: "swarm-sec", Name: "Sec Team", LeaderRunner: "omp",
		AllowedTemplates: []string{"omp"}, MaxSubagents: 4,
	})
	if err != nil {
		t.Fatalf("CreateTeam failed: %v", err)
	}
	sw, err := svc.EnsureTeamSwarm(ctx, team.ID, "sess-sec", "Sec Test")
	if err != nil {
		t.Fatalf("EnsureTeamSwarm failed: %v", err)
	}
	if err := meta.UpsertSwarmMember(ctx, domain.SwarmMember{
		SwarmID: sw.ID, Name: "worker", Role: "worker", TaskName: "sub-sec-worker",
		SessionID: "sw-sec-worker", Runtime: "omp", Parent: domain.SwarmCoordinator,
	}); err != nil {
		t.Fatalf("UpsertSwarmMember failed: %v", err)
	}

	// Cross-tenant calls on SwarmModel, SwarmKill, SwarmChannel must be rejected.
	if _, err := svc.SwarmModel(ctx, domain.SwarmModelRequest{
		SwarmID: sw.ID, Atespace: "other-tenant", CallerMember: domain.SwarmCoordinator, Name: "worker", Model: "gpt-5-pro",
	}); err == nil {
		t.Fatal("expected cross-tenant SwarmModel to be rejected")
	}
	if _, err := svc.SwarmKill(ctx, domain.SwarmKillRequest{
		SwarmID: sw.ID, Atespace: "other-tenant", CallerMember: domain.SwarmCoordinator, Name: "worker",
	}); err == nil {
		t.Fatal("expected cross-tenant SwarmKill to be rejected")
	}
	if _, err := svc.SwarmChannel(ctx, domain.SwarmChannelRequest{
		SwarmID: sw.ID, Atespace: "other-tenant", CallerMember: domain.SwarmCoordinator, Action: "create", Name: "evil",
	}); err == nil {
		t.Fatal("expected cross-tenant SwarmChannel to be rejected")
	}

	// Seed runtime tracking maps and verify SwarmKill + SwarmEnd evict entries cleanly.
	svc.swarmMu.Lock()
	svc.swarmEndedTurn[sw.ID+":worker"] = 3
	svc.swarmRetryAfter[sw.ID+":worker"] = time.Now().Add(time.Minute)
	svc.swarmEndedTurn[sw.ID+":coordinator"] = 2
	svc.swarmRetryAfter[sw.ID+":coordinator"] = time.Now().Add(time.Minute)
	svc.swarmMu.Unlock()

	if _, err := svc.SwarmKill(ctx, domain.SwarmKillRequest{
		SwarmID: sw.ID, Atespace: "default", CallerMember: domain.SwarmCoordinator, Name: "worker",
	}); err != nil {
		t.Fatalf("SwarmKill failed: %v", err)
	}
	svc.swarmMu.Lock()
	_, hasWorkerEnded := svc.swarmEndedTurn[sw.ID+":worker"]
	_, hasWorkerRetry := svc.swarmRetryAfter[sw.ID+":worker"]
	svc.swarmMu.Unlock()
	if hasWorkerEnded || hasWorkerRetry {
		t.Fatalf("expected SwarmKill to evict worker runtime tracking entries")
	}

	if _, err := svc.SwarmEnd(ctx, sw.ID, "all done"); err != nil {
		t.Fatalf("SwarmEnd failed: %v", err)
	}
	svc.swarmMu.Lock()
	_, hasCoordEnded := svc.swarmEndedTurn[sw.ID+":coordinator"]
	_, hasCoordRetry := svc.swarmRetryAfter[sw.ID+":coordinator"]
	svc.swarmMu.Unlock()
	if hasCoordEnded || hasCoordRetry {
		t.Fatalf("expected SwarmEnd to evict all swarm runtime tracking entries")
	}
}
