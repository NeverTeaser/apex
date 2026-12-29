package postgres

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type stubRowScanner struct{ vals []any }

func (s stubRowScanner) Scan(dest ...any) error {
	if len(dest) != len(s.vals) {
		return fmt.Errorf("scan count %d != %d", len(dest), len(s.vals))
	}
	for i, v := range s.vals {
		if p, ok := dest[i].(**time.Time); ok && v != nil {
			tv := v.(time.Time)
			*p = &tv
		} else if v != nil {
			reflect.ValueOf(dest[i]).Elem().Set(reflect.ValueOf(v))
		}
	}
	return nil
}
func TestScanAgentRunClampsNegativeDuration(t *testing.T) {
	h, now := pgT{t}, time.Now().UTC().Truncate(time.Millisecond)
	for _, tc := range [][3]any{{now.Add(-5 * time.Second), int64(0), true}, {now.Add(1250 * time.Millisecond), int64(1250), true}, {nil, int64(0), false}} {
		run, err := scanAgentRun(stubRowScanner{[]any{
			"run-1", "", "", "default", "worker", "", "", "user", "u1", "alice", "", "pi", "gpt", "m1", "hi", "completed", "ok",
			[]byte("[]"), []byte("[]"), []byte("[]"), "default", "", "", "", []byte("{}"), int64(50), int64(10), int64(20), int64(0), int64(0), 0.01, "", 1, now, tc[0],
		}})
		h.chk(err == nil && run.DurationMs == tc[1].(int64) && (run.FinishedAt != nil) == tc[2].(bool), "fin=%v got %d %v %v", tc[0], run.DurationMs, run.FinishedAt, err)
	}
}
func TestWhereBuilderAndHelpers(t *testing.T) {
	h := pgT{t}
	var w whereBuilder
	w.addTrim("atespace = $?", "  demo ")
	w.addTrim("ignored = $?", "   ")
	w.addTrim("(trace_id = $? OR id = $?)", "tr-1")
	h.chk(w.sql() == "WHERE atespace = $1 AND (trace_id = $2 OR id = $2)" && w.and("end_user_id<>''") == "WHERE atespace = $1 AND (trace_id = $2 OR id = $2) AND end_user_id<>''" &&
		string(mustJSONSlice[string](nil)) == "[]" && string(mustJSONMap(nil)) == "{}" && clampLimit(0, 30, 200) == 30 && clampLimit(500, 30, 200) == 200 && clampLimit(10, 30, 200) == 10 && truncRunes("你好世界测试", 4) == "你好世界…", "helpers failed")
}
func TestCurrentMigrationVersionCacheHit(t *testing.T) {
	s := &Store{} // nil db — proves cache hits & empty batch calls never touch DB
	s.migrationVer.Store(19)
	if m1, e1 := s.GetSkillsByIDs(context.Background(), nil); e1 != nil || len(m1) != 0 {
		t.Fatalf("empty GetSkillsByIDs: %v %v", m1, e1)
	}
	if m2, e2 := s.GetMCPServersByIDs(context.Background(), nil); e2 != nil || len(m2) != 0 {
		t.Fatalf("empty GetMCPServersByIDs: %v %v", m2, e2)
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if v, err := s.CurrentMigrationVersion(context.Background()); err != nil || v != 18 {
				t.Errorf("cached migration version: %d, %v", v, err)
			}
		})
	}
	wg.Wait()
}
func TestAppendRunEventsBatchAndConcurrency(t *testing.T) {
	ctx, h, s, runID := context.Background(), pgT{t}, isolatedStore(t)(), "run-events-batch"
	h.noErr(s.CreateRun(ctx, domain.AgentRun{ID: runID, Atespace: "default", TaskName: "worker", Prompt: "go"}))
	s1, e1 := s.AppendRunEvent(ctx, runID, protocol.BridgeEvent{Type: "start", Content: "a"})
	empty, e2 := s.AppendRunEventsBatch(ctx, runID, nil)
	batch, e3 := s.AppendRunEventsBatch(ctx, runID, []protocol.BridgeEvent{{Type: "chunk", Content: "b"}, {Type: "chunk", Content: "c"}, {Type: "done", Content: "d"}})
	h.noErr(e1, e2, e3)
	h.chk(s1 == 1 && len(empty) == 0 && len(batch) == 3 && batch[0] == 2 && batch[1] == 3 && batch[2] == 4, "seqs: %d %v %v", s1, empty, batch)
	errs := make(chan error, 12)
	for i := range 12 {
		go func() {
			var err error
			if i < 8 {
				_, err = s.AppendRunEvent(ctx, runID, protocol.BridgeEvent{Type: "chunk", Content: fmt.Sprintf("s-%d", i)})
			} else {
				_, err = s.AppendRunEventsBatch(ctx, runID, []protocol.BridgeEvent{{Type: "chunk", Content: fmt.Sprintf("b-%d-0", i)}, {Type: "chunk", Content: fmt.Sprintf("b-%d-1", i)}, {Type: "chunk", Content: fmt.Sprintf("b-%d-2", i)}})
			}
			errs <- err
		}()
	}
	for range 12 {
		h.noErr(<-errs)
	}
	events, err := s.ListRunEvents(ctx, runID, 0)
	h.chk(err == nil && len(events) == 24, "events: %d %v", len(events), err)
	for i, ev := range events {
		h.chk(ev.Seq == i+1, "seq mismatch at %d: %d", i, ev.Seq)
	}
}
func TestPostgresOptimizationsIntegration(t *testing.T) {
	ctx, h, s := context.Background(), pgT{t}, isolatedStore(t)()
	v1, e1 := s.CurrentMigrationVersion(ctx)
	missing, e2 := s.GetTeam(ctx, "nope")
	h.noErr(e1, e2)
	h.chk(v1 >= 18 && s.migrationVer.Load() == v1+1 && missing == nil, "ver=%d cached=%d missing=%v", v1, s.migrationVer.Load(), missing)
	baseTime, now := time.Now().UTC().Add(-time.Minute).Truncate(time.Second), time.Now().UTC().Truncate(time.Microsecond)
	h.noErr(
		s.UpsertTeam(ctx, domain.AgentTeam{ID: "t1", Name: "Alpha", Atespace: "default", GatewayName: "gw", LeaderRunner: "pi", LeaderTask: "lead", AllowedTemplates: []string{"coder"}}), s.AppendBoardMessage(ctx, domain.TeamBoardMessage{ID: "m1", TeamID: "t1", Kind: "goal", From: "user", Content: "ship"}),
		s.AppendTranscriptTurn(ctx, "default", "worker", "s1", domain.TranscriptMessage{Role: "user", Content: "first question"}, domain.TranscriptMessage{Role: "assistant", Runner: "pi", Content: "final answer"}),
		s.CreateRun(ctx, domain.AgentRun{ID: "r-skew", Atespace: "default", TaskName: "worker", SessionID: "s1", EndUserID: "alice", Prompt: "old prompt", CreatedAt: baseTime}), s.CreateRun(ctx, domain.AgentRun{ID: "r-ok", Atespace: "default", TaskName: "worker", SessionID: "s1", EndUserID: "alice", Prompt: "latest prompt", CreatedAt: baseTime.Add(10 * time.Second)}),
		s.CreateRun(ctx, domain.AgentRun{ID: "r-bob", Atespace: "default", TaskName: "worker", SessionID: "s2", EndUserID: "bob", Prompt: "bob prompt", CreatedAt: baseTime.Add(20 * time.Second)}),
		s.UpsertModelConfig(ctx, domain.ModelConfig{ID: "m1", Name: "M1", APIProtocol: "openai-completions", BaseURL: "http://x", ModelID: "m1", GatewayName: "gw", IsDefault: true, IsShared: true}), s.UpsertModelConfig(ctx, domain.ModelConfig{ID: "m2", Name: "M2", APIProtocol: "openai-completions", BaseURL: "http://x", ModelID: "m2", GatewayName: "gw", IsDefault: true, IsShared: true}),
		s.CreateUser(ctx, domain.User{ID: "u1", Username: "alice", DisplayName: "Alice", Role: "admin", PasswordHash: "h"}), s.CreateAPIKey(ctx, domain.APIKey{ID: "k1", UserID: "u1", Name: "K1", KeyPrefix: "apx_", KeyHash: "kh1", Scopes: []string{"*"}}),
		s.UpsertSkill(ctx, domain.Skill{ID: "sk1", TenantID: "default", Slug: "s", Name: "S", Content: "c", SourceType: "local"}), s.UpsertMCPServer(ctx, domain.MCPServer{ID: "mcp1", TenantID: "default", Slug: "m", Name: "M", Transport: "http", SourceType: "local", SyncedAt: &now, Enabled: true}), s.UpdateMCPServerTools(ctx, "mcp1", []domain.MCPToolDescriptor{{Name: "echo"}}),
		s.UpsertTemplate(ctx, domain.AgentTemplate{ID: "tpl1", Name: "T1", DefaultImage: "img", DefaultWorkspace: "/w"}), s.UpsertUserWorkspace(ctx, domain.UserWorkspaceRecord{Atespace: "default", Name: "ws1", GatewayName: "gw", Image: "img"}), s.UpsertTaskOwner(ctx, domain.TaskOwnerRecord{Atespace: "default", TaskName: "worker", OwnerID: "u1", OwnerUsername: "alice"}),
		s.CreateSession(ctx, domain.UserSession{TokenHash: "th1", UserID: "u1", ExpiresAt: now.Add(time.Hour)}), s.CreateTenant(ctx, domain.Tenant{ID: "ten1", Slug: "team-a", Name: "Team A", CreatedBy: "u1"}), s.UpsertTenantMember(ctx, "ten1", "u1", "admin"),
		s.UpsertWebhook(ctx, domain.Webhook{ID: "wh1", TenantID: "default", Name: "W1", TaskName: "*", URL: "https://example.com", Secret: "sec", Events: []string{domain.WebhookEventCompleted}, Enabled: true}), s.CreateWebhookDelivery(ctx, domain.WebhookDelivery{ID: "wd1", TenantID: "default", WebhookID: "wh1", RunID: "r-ok", Event: domain.WebhookEventCompleted, URL: "https://example.com", Status: "succeeded", HTTPStatus: 200, Attempts: 1}),
		s.UpsertEnvProfile(ctx, domain.EnvProfile{ID: "ep1", TenantID: "default", Name: "EP1", Entries: []domain.EnvVarEntry{{Key: "K", Value: "V"}}, Enabled: true}),
	)
	h.exec(s, `UPDATE agent_runs SET status='completed', finished_at=CASE WHEN id='r-skew' THEN created_at - interval '10 seconds' ELSE created_at + interval '2 seconds' END, input_tokens=CASE WHEN id='r-skew' THEN 10 ELSE 20 END, output_tokens=CASE WHEN id='r-skew' THEN 5 ELSE 10 END WHERE id IN ('r-skew','r-ok')`)
	team, e1 := s.GetTeam(ctx, "t1")
	tr, e2 := s.ListTranscript(ctx, "default", "worker", "s1", 10)
	sessions, e3 := s.ListTaskSessions(ctx, "default", "worker")
	skewRun, e4 := s.GetRun(ctx, "r-skew")
	stats, e5 := s.GetRunStats(ctx, "default", "worker", "24h", nil)
	gs, e6 := s.ListGlobalSessions(domain.WithEndUserID(ctx, "alice"), "default", "worker", "", "", 10, 0)
	h.noErr(e1, e2, e3, e4, e5, e6)
	h.chk(team != nil && team.BoardCount == 1 && len(team.AllowedTemplates) == 1 && len(tr) == 2 && tr[0].Role == "user" && tr[1].Content == "final answer" && len(sessions) == 1 && sessions[0].MessageCount == 2 && sessions[0].LastMessage == "final answer" && skewRun != nil && skewRun.DurationMs == 0 && stats.AvgDurationMs == 1000 && stats.P50DurationMs >= 0 && stats.P95DurationMs >= 0 && stats.MaxDurationMs == 2000 && len(gs) == 1 && gs[0].SessionID == "s1" && gs[0].LastPrompt == "latest prompt" && gs[0].LastMessage == "final answer" && gs[0].LastDurationMs == 2000 && gs[0].TotalDurationMs == 2000 && gs[0].AvgDurationMs == 1000, "core reads failed")
	m1, e1 := s.GetModelConfig(ctx, "m1")
	m2, e2 := s.GetModelConfig(ctx, "m2")
	k1, e3 := s.GetAPIKeyByHash(ctx, "kh1")
	sk, e4 := s.GetSkill(ctx, "sk1")
	skMap, e4b := s.GetSkillsByIDs(ctx, []string{"sk1", "missing"})
	mcp, e5 := s.GetMCPServer(ctx, "mcp1")
	mcpMap, e5b := s.GetMCPServersByIDs(ctx, []string{"mcp1", "missing"})
	mcps, e6 := s.ListMCPServers(ctx, "default")
	h.noErr(e1, e2, e3, e4, e4b, e5, e5b, e6)
	h.chk(m1 != nil && m2 != nil && !m1.IsDefault && m2.IsDefault && k1 != nil && k1.ExpiresAt == nil && k1.LastUsedAt == nil && sk != nil && sk.SyncedAt == nil && len(skMap) == 1 && skMap["sk1"].ID == "sk1" && mcp != nil && mcp.SyncedAt != nil && len(mcpMap) == 1 && mcpMap["mcp1"].ID == "mcp1" && len(mcps) == 1 && len(mcps[0].CachedTools) == 1, "studio reads failed")
	o, e1 := s.GetTaskOwner(ctx, "default", "worker")
	owners, e2 := s.ListTaskOwners(ctx, "default")
	sess, e3 := s.GetSession(ctx, "th1")
	ten, e4 := s.GetTenant(ctx, "team-a")
	ut, e5 := s.ListUserTenants(ctx, "u1")
	tm, e6 := s.GetTenantMember(ctx, "ten1", "u1")
	h.noErr(e1, e2, e3, e4, e5, e6, s.TouchAPIKeyLastUsed(ctx, "k1"))
	kByID, e1 := s.GetAPIKeyByID(ctx, "k1")
	wh, e2 := s.GetWebhook(ctx, "wh1")
	ep, e3 := s.GetEnvProfile(ctx, "ep1")
	latest, e4 := s.GetLatestRunningRun(ctx, "default", "worker", "s2")
	h.noErr(e1, e2, e3, e4, s.UpdateRunMetrics(ctx, "r-bob", domain.RunFinishMetrics{Model: "m2", FirstTokenMs: 42, InputTokens: 5, OutputTokens: 7}))
	h.chk(o != nil && o.OwnerID == "u1" && len(owners) == 1 && sess != nil && sess.UserID == "u1" && ten != nil && ten.ID == "ten1" && len(ut) == 1 && ut[0].MemberRole == "admin" && tm != nil && tm.Role == "admin" && kByID != nil && kByID.LastUsedAt != nil && wh != nil && wh.HasSecret && ep != nil && len(ep.Entries) == 1 && latest != nil && latest.ID == "r-bob", "entity reads failed")
	h.noErr(
		n1E(s.ListTemplates(ctx)), n1E(s.ListUserWorkspaces(ctx, "default")), n1E(s.ListAPIKeys(ctx, "u1")), n1E(s.ListWebhookDeliveries(ctx, "default", "r-ok", 10)), n1E(s.ListEnvProfiles(ctx, "default")),
		okE(s.FinishRun(ctx, "r-bob", "completed", "pi", "s2", "done", nil, nil, "")), n1E(s.ListRunsByTrace(ctx, "r-bob")),
		okE(s.DeleteTeam(ctx, "t1")), okE(s.DeleteMCPServer(ctx, "mcp1")), okE(s.DeleteSkill(ctx, "sk1")), okE(s.DeleteTemplate(ctx, "tpl1")), okE(s.RevokeAPIKey(ctx, "k1")), okE(s.DeleteAPIKey(ctx, "k1")),
		okE(s.DeleteTenantMember(ctx, "ten1", "u1")), okE(s.DeleteTenant(ctx, "ten1")), okE(s.DeleteWebhook(ctx, "wh1")), okE(s.DeleteEnvProfile(ctx, "ep1")),
		s.DeleteUserWorkspace(ctx, "default", "ws1"), s.DeleteTaskOwner(ctx, "default", "worker"), s.DeleteSession(ctx, "th1"), s.ClearTranscript(ctx, "default", "worker", "s1"),
	)
	del2, err := s.DeleteTeam(ctx, "t1")
	h.chk(err == nil && !del2, "second DeleteTeam: %v %v", del2, err)
}

func TestTurnMessagesAndSandboxFencingIntegration(t *testing.T) {
	ctx, h, s := context.Background(), pgT{t}, isolatedStore(t)()
	runID := "run-p0-p1-pg"
	h.noErr(s.CreateRun(ctx, domain.AgentRun{ID: runID, Atespace: "default", TaskName: "agent-a", SessionID: "s1", Prompt: "check"}))

	// Explicit monotonic sequence preservation across sparse seq values.
	seqs, err := s.AppendRunEventsBatch(ctx, runID, []protocol.BridgeEvent{
		{Seq: 5, Type: protocol.EventMessageCommit, MessageID: "m1", MessageKind: "progress", Content: "checking"},
		{Seq: 9, Type: protocol.EventToolCall, ToolCallID: "call_1", Tool: "run_shell"},
		{Seq: 0, Type: protocol.EventDone, Content: "done"},
	})
	h.noErr(err)
	h.chk(len(seqs) == 3 && seqs[0] == 5 && seqs[1] == 9 && seqs[2] == 10, "expected sparse monotonic seqs [5 9 10], got %v", seqs)

	msgs := []domain.TurnMessage{
		{ID: "m1", Kind: "progress", Step: 1, Content: "checking"},
		{ID: "m2", Kind: "final", Step: 2, Content: "done"},
	}
	h.noErr(s.SaveRunMessages(ctx, runID, msgs))
	gotRun, err := s.GetRun(ctx, runID)
	h.noErr(err)
	h.chk(gotRun != nil && len(gotRun.Messages) == 2 && gotRun.Messages[0].Kind == "progress", "run messages: %+v", gotRun)

	h.noErr(s.AppendTranscriptTurn(ctx, "default", "agent-a", "s1",
		domain.TranscriptMessage{Role: "user", Content: "check"},
		domain.TranscriptMessage{Role: "assistant", Runner: "harness", Content: "done", Messages: msgs},
	))
	tr, err := s.ListTranscript(ctx, "default", "agent-a", "s1", 10)
	h.noErr(err)
	h.chk(len(tr) == 2 && len(tr[1].Messages) == 2 && tr[1].Messages[0].Content == "checking", "transcript messages: %+v", tr)

	// Sandbox fencing, active refs/jobs guards, startup_done, recovery state, and persistent claim.
	old := time.Now().UTC().Add(-time.Hour)
	_, err = s.UpsertHarnessAgent(ctx, domain.HarnessAgent{ID: "ha-1", Atespace: "default", Name: "agent-a", SandboxTaskName: "sb-1", SandboxState: "running", SandboxLastUsedAt: &old})
	h.noErr(err)
	h.noErr(s.UpdateSessionSandbox(ctx, "default", "agent-a", "s1", "sb-sess-1", &old))

	gen, err := s.AcquireSandboxLeaseRef(ctx, "default", "agent-a", "s1", "sb-sess-1", false)
	h.noErr(err)
	h.chk(gen == 1, "expected lease gen 1, got %d", gen)
	// While active ref > 0, idle listing and claim must skip it.
	idleSess, err := s.ListIdleSessionSandboxes(ctx, time.Now().UTC().Add(time.Minute), 10)
	h.noErr(err)
	h.chk(len(idleSess) == 0, "expected 0 idle sessions with active ref, got %d", len(idleSess))

	h.noErr(s.ReleaseSandboxLeaseRef(ctx, "default", "agent-a", "s1", "sb-sess-1", false))
	h.noErr(s.UpdateSandboxActiveJobs(ctx, "default", "sb-sess-1", 1))
	idleSess, err = s.ListIdleSessionSandboxes(ctx, time.Now().UTC().Add(time.Minute), 10)
	h.noErr(err)
	h.chk(len(idleSess) == 0, "expected 0 idle sessions with active background job, got %d", len(idleSess))

	h.noErr(s.UpdateSandboxActiveJobs(ctx, "default", "sb-sess-1", 0))
	h.noErr(s.MarkSandboxStartupDone(ctx, "default", "agent-a", "s1", "sb-sess-1", false, true))
	h.noErr(s.SetSandboxRecoveryState(ctx, "default", "agent-a", "s1", "recovery_required", "offline dirty", false))
	cfg, err := s.GetSessionConfig(ctx, "default", "agent-a", "s1")
	h.noErr(err)
	h.chk(cfg != nil && cfg.SandboxStartupDone && cfg.SandboxRecoveryState == "recovery_required" && cfg.SandboxRecoveryError == "offline dirty", "cfg=%+v", cfg)

	// Rewind last_used_at and verify ClaimPersistentSessionSandbox increments lease_gen while keeping sandbox_task_name.
	h.noErr(s.UpdateSessionSandbox(ctx, "default", "agent-a", "s1", "sb-sess-1", &old))
	claimed, err := s.ClaimPersistentSessionSandbox(ctx, "default", "agent-a", "s1", "sb-sess-1", time.Now().UTC())
	h.noErr(err)
	h.chk(claimed, "expected persistent claim true")
	cfg2, err := s.GetSessionConfig(ctx, "default", "agent-a", "s1")
	h.noErr(err)
	h.chk(cfg2 != nil && cfg2.SandboxLeaseGen == 2 && cfg2.SandboxStartupDone, "cfg2=%+v", cfg2)

	// Shared harness agent snapshot dirty/meta roundtrip.
	h.noErr(s.MarkHarnessSnapshotDirty(ctx, "default", "agent-a"))
	ha1, err := s.GetHarnessAgent(ctx, "default", "agent-a")
	h.noErr(err)
	h.chk(ha1 != nil && ha1.SnapshotDirty, "expected ha1.SnapshotDirty=true, got %+v", ha1)
	h.noErr(s.SaveHarnessSnapshotMeta(ctx, "default", "agent-a", "_session_snapshots/default/agent-a/shared.tar.gz", time.Now().UTC()))
	ha2, err := s.GetHarnessAgent(ctx, "default", "agent-a")
	h.noErr(err)
	h.chk(ha2 != nil && !ha2.SnapshotDirty && ha2.SnapshotKey == "_session_snapshots/default/agent-a/shared.tar.gz" && ha2.SnapshotUpdatedAt != nil, "ha2=%+v", ha2)
}
