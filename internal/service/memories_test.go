package service_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func newMemoryTestSvc() (*service.HubService, *testutil.MemMeta, *testutil.MemAX) {
	meta, ax := testutil.NewMemMeta(), testutil.NewMemAX()
	ax.Tasks["default/dev-box"] = map[string]any{"metadata": map[string]any{"name": "dev-box", "atespace": "default"}}
	ax.Tasks["other/other-box"] = map[string]any{"metadata": map[string]any{"name": "other-box", "atespace": "other"}}
	meta.Tenants["other"] = domain.Tenant{ID: "other", Slug: "other", Name: "Other"}
	_ = meta.UpsertTenantMember(context.Background(), "default", "u-dev", "developer")
	_ = meta.UpsertTenantMember(context.Background(), "other", "u-other", "developer")
	svc := service.NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, service.NewSessionHub(), nil, "").WithMetadataStore(meta)
	return svc, meta, ax
}

func adminCtx(tenant string) context.Context {
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		AuthType: "session",
		User:     domain.User{ID: "u-admin", Username: "admin", Role: "admin"},
	})
	if tenant != "" {
		ctx = domain.WithActiveTenant(ctx, tenant)
	}
	return ctx
}

func devCtx(tenant string) context.Context {
	uid := "u-dev"
	if tenant == "other" {
		uid = "u-other"
	}
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		AuthType: "session",
		TenantID: tenant,
		User:     domain.User{ID: uid, Username: uid, Role: "member"},
	})
	if tenant != "" {
		ctx = domain.WithActiveTenant(ctx, tenant)
	}
	return ctx
}

func TestMemoryUploadVersioningAndRollback(t *testing.T) {
	svc, _, _ := newMemoryTestSvc()
	ctx := devCtx("default")

	// Upload a markdown file and verify heading/summary extraction.
	uploaded, err := svc.UploadMemoryMarkdown(ctx, "go-style-guide.md", "# Go 工程规范\n\n所有错误必须用 fmt.Errorf(\"%w\") 包装。\n\n- 禁止忽略错误", "", "auto", nil)
	if err != nil {
		t.Fatalf("UploadMemoryMarkdown failed: %v", err)
	}
	if uploaded.Name != "Go 工程规范" || uploaded.Category != "uploaded" || uploaded.Version != 1 || uploaded.Slug != "go-style-guide" {
		t.Fatalf("unexpected uploaded memory: %+v", uploaded)
	}
	if !strings.Contains(uploaded.Summary, "fmt.Errorf") {
		t.Fatalf("expected extracted summary, got %q", uploaded.Summary)
	}

	// Update creates version 2.
	v2, err := svc.UpsertMemory(ctx, domain.UpsertMemoryRequest{
		ID: uploaded.ID, Name: uploaded.Name, Content: "# Go 工程规范\n\n新增：所有测试必须开 -race。", ChangeNote: "add race rule",
	})
	if err != nil || v2.Version != 2 {
		t.Fatalf("update failed: v2=%+v err=%v", v2, err)
	}

	versions, err := svc.ListMemoryVersions(ctx, uploaded.ID, 10)
	if err != nil || len(versions) != 2 || versions[0].Version != 2 || versions[1].Version != 1 {
		t.Fatalf("unexpected versions: %+v err=%v", versions, err)
	}

	// Rollback to v1 creates v3 with v1 content.
	restored, err := svc.RollbackMemory(ctx, uploaded.ID, 1)
	if err != nil || restored.Version != 3 || !strings.Contains(restored.Content, "禁止忽略错误") {
		t.Fatalf("rollback failed: %+v err=%v", restored, err)
	}

	// Cross-tenant access must be denied.
	if _, err := svc.GetMemory(devCtx("other"), uploaded.ID); err == nil {
		t.Fatalf("expected cross-tenant memory access to be forbidden")
	}
}

func TestAsyncDreamWorkerAndAutoSave(t *testing.T) {
	svc, meta, _ := newMemoryTestSvc()
	ctx := adminCtx("default")

	// Seed two conversation transcripts.
	_ = meta.AppendTranscriptTurn(ctx, "default", "dev-box", "sess-1",
		domain.TranscriptMessage{Role: "user", Content: "请记住：我们的接口全部返回中文错误信息"},
		domain.TranscriptMessage{Role: "assistant", Content: "好的，已记住接口错误全部返回中文。"},
	)
	_ = meta.AppendTranscriptTurn(ctx, "default", "dev-box", "sess-2",
		domain.TranscriptMessage{Role: "user", Content: "发布前必须跑 golangci-lint"},
		domain.TranscriptMessage{Role: "assistant", Content: "明白，会在发布前执行 golangci-lint。"},
	)

	var llmCalls atomic.Int32
	svc.SetDreamLLMForTest(func(_ context.Context, _ domain.ModelConfig, _ string, userPrompt string) (string, int64, int64, error) {
		llmCalls.Add(1)
		if !strings.Contains(userPrompt, "中文错误信息") || !strings.Contains(userPrompt, "golangci-lint") {
			t.Errorf("dream prompt missing transcripts: %s", userPrompt)
		}
		return `{"name":"研发团队约定","description":"接口与质量约束","summary":"中文报错与发布前 lint 检查","content":"# 研发团队约定\n\n- 接口错误全部使用中文\n- 发布前必须通过 golangci-lint"}`, 420, 128, nil
	})

	workerCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.StartDreamWorker(workerCtx)
	for dl := time.Now().Add(time.Second); !svc.DreamWorkerRunning() && time.Now().Before(dl); time.Sleep(2 * time.Millisecond) {
	}

	job, err := svc.CreateDreamJob(ctx, domain.DreamMemoryRequest{
		Sessions: []domain.MemorySourceSession{
			{TaskName: "dev-box", SessionID: "sess-1", Title: "接口规范"},
			{TaskName: "dev-box", SessionID: "sess-2", Title: "发版流程"},
		},
		Template: "project",
		AutoSave: true,
	})
	if err != nil {
		t.Fatalf("CreateDreamJob failed: %v", err)
	}

	var done *domain.MemoryDreamJob
	for dl := time.Now().Add(3 * time.Second); time.Now().Before(dl); time.Sleep(15 * time.Millisecond) {
		j, gerr := svc.GetDreamJob(ctx, job.ID)
		if gerr == nil && j != nil && (j.Status == "completed" || j.Status == "failed") {
			done = j
			break
		}
	}
	if done == nil || done.Status != "completed" || done.SavedMemoryID == "" {
		t.Fatalf("expected completed dream job with saved memory, got %+v", done)
	}
	if llmCalls.Load() != 1 || done.InputTokens != 420 || done.OutputTokens != 128 {
		t.Fatalf("unexpected llm usage: calls=%d in=%d out=%d", llmCalls.Load(), done.InputTokens, done.OutputTokens)
	}
	savedMem, err := svc.GetMemory(ctx, done.SavedMemoryID)
	if err != nil || savedMem == nil || !strings.Contains(savedMem.Content, "golangci-lint") || len(savedMem.SourceSessions) != 2 {
		t.Fatalf("unexpected auto-saved memory: %+v err=%v", savedMem, err)
	}
}

func TestSessionConfigMemoriesEnvMaskingAndDownlinkEnrichment(t *testing.T) {
	svc, _, _ := newMemoryTestSvc()
	ctx := adminCtx("default")

	mem, err := svc.UpsertMemory(ctx, domain.UpsertMemoryRequest{
		Name: "支付规范", Content: "# 支付规范\n金额单位统一为分。", InjectMode: "inline",
	})
	if err != nil {
		t.Fatalf("UpsertMemory failed: %v", err)
	}
	envProf, err := svc.UpsertEnvProfile(ctx, domain.UpsertEnvProfileRequest{
		Name: "Staging Env",
		Entries: []domain.EnvVarEntry{
			{Key: "APP_ENV", Value: "staging"},
			{Key: "PAY_API_TOKEN", Value: "sk-staging-secret", Secret: true},
		},
	})
	if err != nil {
		t.Fatalf("UpsertEnvProfile failed: %v", err)
	}

	// Reserved system env keys must be rejected (INV-19).
	if _, err := svc.CreateTaskSessionWithConfig(ctx, "default", "dev-box", domain.CreateSessionRequest{
		Title:    "Bad Session",
		ExtraEnv: map[string]string{"AX_BRIDGE_TOKEN": "hijack"},
	}); err == nil {
		t.Fatalf("expected reserved AX_BRIDGE_TOKEN to be rejected")
	}

	// Create session with memory, env profile, extra env (including secret), and max_steps.
	sess, err := svc.CreateTaskSessionWithConfig(ctx, "default", "dev-box", domain.CreateSessionRequest{
		SessionID:     "sess-pay",
		Title:         "支付联调",
		MemoryIDs:     []string{mem.ID},
		EnvProfileIDs: []string{envProf.ID},
		ExtraEnv:      map[string]string{"APP_ENV": "canary", "CUSTOM_API_KEY": "raw-secret-123"},
		MaxSteps:      18,
	})
	if err != nil {
		t.Fatalf("CreateTaskSessionWithConfig failed: %v", err)
	}
	if sess.Title != "支付联调" || len(sess.MemoryIDs) != 1 || sess.MaxSteps != 18 {
		t.Fatalf("unexpected session summary: %+v", sess)
	}
	// INV-16: Secret extra_env values must be masked in API response.
	if sess.ExtraEnv["CUSTOM_API_KEY"] != "********" || sess.ExtraEnv["APP_ENV"] != "canary" {
		t.Fatalf("expected secret extra_env to be masked, got %+v", sess.ExtraEnv)
	}

	// Updating session config with masked sentinel preserves raw secret.
	if _, err := svc.UpdateTaskSessionConfig(ctx, "default", "dev-box", "sess-pay", domain.SessionConfig{
		Title:         "支付联调 v2",
		MemoryIDs:     []string{mem.ID},
		EnvProfileIDs: []string{envProf.ID},
		ExtraEnv:      map[string]string{"APP_ENV": "canary", "CUSTOM_API_KEY": "********"},
		MaxSteps:      20,
	}); err != nil {
		t.Fatalf("UpdateTaskSessionConfig failed: %v", err)
	}

	// Verify DownlinkMessage enrichment resolves memories, merges EnvProfile + ExtraEnv (ExtraEnv wins), and sets MaxSteps.
	dl := protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, SessionID: "sess-pay", Content: "hi"}
	svc.EnrichDownlinkForSession(ctx, "default", "dev-box", "sess-pay", &dl)
	if len(dl.Memories) != 1 || dl.Memories[0].ID != mem.ID || dl.MaxSteps != 20 {
		t.Fatalf("unexpected enriched memories/maxSteps: %+v", dl)
	}
	if dl.SessionEnv["APP_ENV"] != "canary" || dl.SessionEnv["PAY_API_TOKEN"] != "sk-staging-secret" || dl.SessionEnv["CUSTOM_API_KEY"] != "raw-secret-123" {
		t.Fatalf("unexpected resolved session env: %+v", dl.SessionEnv)
	}
}

func TestDreamEndUserSessionIsolation(t *testing.T) {
	svc, meta, _ := newMemoryTestSvc()
	aliceCtx := domain.WithEndUserID(devCtx("default"), "alice")
	bobCtx := domain.WithEndUserID(devCtx("default"), "bob")

	_, aliceMapped, _ := service.MapEndUserSessionID(aliceCtx, "default")
	_, bobMapped, _ := service.MapEndUserSessionID(bobCtx, "default")

	_ = meta.AppendTranscriptTurn(context.Background(), "default", "dev-box", "default",
		domain.TranscriptMessage{Role: "user", Content: "RAW_DEFAULT_SECRET"},
		domain.TranscriptMessage{Role: "assistant", Content: "ok"},
	)
	_ = meta.AppendTranscriptTurn(context.Background(), "default", "dev-box", aliceMapped,
		domain.TranscriptMessage{Role: "user", Content: "ALICE_ONLY_FACT"},
		domain.TranscriptMessage{Role: "assistant", Content: "noted alice"},
	)
	_ = meta.AppendTranscriptTurn(context.Background(), "default", "dev-box", bobMapped,
		domain.TranscriptMessage{Role: "user", Content: "BOB_PRIVATE_SECRET"},
		domain.TranscriptMessage{Role: "assistant", Content: "noted bob"},
	)

	// Alice must NOT be allowed to spoof Bob's eu_ prefixed session ID.
	if _, err := svc.CreateDreamJob(aliceCtx, domain.DreamMemoryRequest{
		Sessions: []domain.MemorySourceSession{{TaskName: "dev-box", SessionID: bobMapped}},
	}); err == nil {
		t.Fatalf("expected Alice spoofing Bob's eu_ session to be forbidden")
	}

	var seenPrompt string
	svc.SetDreamLLMForTest(func(_ context.Context, _ domain.ModelConfig, _, userPrompt string) (string, int64, int64, error) {
		seenPrompt = userPrompt
		return `{"name":"Alice 记忆","summary":"alice","content":"# Alice\n- ALICE_ONLY_FACT"}`, 10, 5, nil
	})

	job, err := svc.CreateDreamJob(aliceCtx, domain.DreamMemoryRequest{
		Sessions: []domain.MemorySourceSession{{TaskName: "dev-box", SessionID: "default"}},
	})
	if err != nil {
		t.Fatalf("Alice CreateDreamJob failed: %v", err)
	}
	if n := svc.ProcessDreamJobBatch(context.Background()); n != 1 {
		t.Fatalf("expected 1 processed dream job, got %d", n)
	}
	if !strings.Contains(seenPrompt, "ALICE_ONLY_FACT") || strings.Contains(seenPrompt, "BOB_PRIVATE_SECRET") || strings.Contains(seenPrompt, "RAW_DEFAULT_SECRET") {
		t.Fatalf("end-user isolation violated in dream prompt: %s", seenPrompt)
	}
	// Bob must NOT be able to read Alice's dream job.
	if _, err := svc.GetDreamJob(bobCtx, job.ID); err == nil {
		t.Fatalf("expected Bob reading Alice's dream job to be forbidden")
	}
}

func TestDreamAutoSaveVersionConflictProtection(t *testing.T) {
	svc, _, _ := newMemoryTestSvc()
	ctx := adminCtx("default")

	mem, err := svc.UpsertMemory(ctx, domain.UpsertMemoryRequest{
		Name: "发布手册", Content: "# 发布手册\n初始版本 v1",
	})
	if err != nil || mem.Version != 1 {
		t.Fatalf("UpsertMemory failed: %+v err=%v", mem, err)
	}
	_, _ = svc.CreateTaskSessionWithConfig(ctx, "default", "dev-box", domain.CreateSessionRequest{SessionID: "sess-v"})
	// Seed a transcript via meta.
	svc2, meta, _ := newMemoryTestSvc()
	mem, _ = svc2.UpsertMemory(ctx, domain.UpsertMemoryRequest{Name: "发布手册", Content: "# 发布手册\n初始版本 v1"})
	_ = meta.AppendTranscriptTurn(ctx, "default", "dev-box", "sess-v",
		domain.TranscriptMessage{Role: "user", Content: "补充灰度比例 10%"},
		domain.TranscriptMessage{Role: "assistant", Content: "已记录灰度比例 10%"},
	)

	// Simulate a human editing the memory to v2 WHILE Dreaming is running.
	svc2.SetDreamLLMForTest(func(_ context.Context, _ domain.ModelConfig, _, _ string) (string, int64, int64, error) {
		if _, uerr := svc2.UpsertMemory(ctx, domain.UpsertMemoryRequest{
			ID: mem.ID, Name: mem.Name, Content: "# 发布手册\n人工紧急修改：必须先备份数据库",
		}); uerr != nil {
			t.Errorf("concurrent human edit failed: %v", uerr)
		}
		return `{"name":"发布手册","summary":"ai","content":"# 发布手册\nAI 生成版本（不应覆盖人工修改）"}`, 50, 20, nil
	})

	job, err := svc2.CreateDreamJob(ctx, domain.DreamMemoryRequest{
		Sessions:       []domain.MemorySourceSession{{TaskName: "dev-box", SessionID: "sess-v"}},
		TargetMemoryID: mem.ID,
		AutoSave:       true,
	})
	if err != nil {
		t.Fatalf("CreateDreamJob failed: %v", err)
	}
	if job.TargetMemoryVersion != 1 {
		t.Fatalf("expected snapshot target_memory_version=1, got %d", job.TargetMemoryVersion)
	}
	svc2.ProcessDreamJobBatch(context.Background())

	done, err := svc2.GetDreamJob(ctx, job.ID)
	if err != nil || done.Status != "completed" || done.SavedMemoryID != "" || !strings.Contains(done.ErrorMessage, "跳过自动保存") {
		t.Fatalf("expected conflict-protected dream job, got %+v err=%v", done, err)
	}
	// Human v2 content must be completely untouched.
	cur, err := svc2.GetMemory(ctx, mem.ID)
	if err != nil || cur.Version != 2 || !strings.Contains(cur.Content, "必须先备份数据库") {
		t.Fatalf("human edit was overwritten! cur=%+v err=%v", cur, err)
	}
}

func TestDreamLongSingleSessionPreservesFinalDecision(t *testing.T) {
	svc, meta, _ := newMemoryTestSvc()
	ctx := adminCtx("default")

	// Seed a single very long session (>45KB) where the final decision is at the very end.
	filler := strings.Repeat("早期讨论背景与测试日志详情。", 120) // ~1680 runes / ~5000 bytes
	for i := 0; i < 12; i++ {
		_ = meta.AppendTranscriptTurn(ctx, "default", "dev-box", "sess-long",
			domain.TranscriptMessage{Role: "user", Content: "早期讨论阶段 " + filler},
			domain.TranscriptMessage{Role: "assistant", Content: "收到早期背景 " + filler},
		)
	}
	_ = meta.AppendTranscriptTurn(ctx, "default", "dev-box", "sess-long",
		domain.TranscriptMessage{Role: "user", Content: "最终拍板决策：数据库统一使用 PostgreSQL 16 + pgvector"},
		domain.TranscriptMessage{Role: "assistant", Content: "已确认最终架构决策：PostgreSQL 16 + pgvector"},
	)

	var calls int
	var finalReducePrompt string
	svc.SetDreamLLMForTest(func(_ context.Context, _ domain.ModelConfig, sysPrompt, userPrompt string) (string, int64, int64, error) {
		calls++
		if strings.Contains(sysPrompt, "精确的记忆提炼助手") {
			if strings.Contains(userPrompt, "PostgreSQL 16 + pgvector") {
				return "- 最终决策：数据库统一使用 PostgreSQL 16 + pgvector", 100, 30, nil
			}
			return "- 早期背景讨论要点", 100, 20, nil
		}
		finalReducePrompt = userPrompt
		return `{"name":"架构决策","summary":"PG16","content":"# 架构决策\n- 最终采用 PostgreSQL 16 + pgvector"}`, 120, 40, nil
	})

	job, err := svc.CreateDreamJob(ctx, domain.DreamMemoryRequest{
		Sessions: []domain.MemorySourceSession{{TaskName: "dev-box", SessionID: "sess-long"}},
	})
	if err != nil {
		t.Fatalf("CreateDreamJob failed: %v", err)
	}
	svc.ProcessDreamJobBatch(context.Background())

	done, err := svc.GetDreamJob(ctx, job.ID)
	if err != nil || done.Status != "completed" {
		t.Fatalf("long session dream failed: %+v err=%v", done, err)
	}
	if calls < 3 {
		t.Fatalf("expected multi-chunk Map-Reduce (>=3 LLM calls) for oversized single session, got %d", calls)
	}
	if !strings.Contains(finalReducePrompt, "PostgreSQL 16 + pgvector") {
		t.Fatalf("final decision at tail of long conversation was lost! reduce prompt:\n%s", finalReducePrompt)
	}
}

func TestDreamPureChineseNamesGenerateUniqueSlugs(t *testing.T) {
	svc, meta, _ := newMemoryTestSvc()
	ctx := adminCtx("default")

	_ = meta.AppendTranscriptTurn(ctx, "default", "dev-box", "sess-cn",
		domain.TranscriptMessage{Role: "user", Content: "记住中文规范"},
		domain.TranscriptMessage{Role: "assistant", Content: "好的"},
	)

	names := []string{"研发团队约定", "接口规范总结", "研发团队约定"}
	slugs := map[string]bool{}
	for _, nm := range names {
		wantName := nm
		svc.SetDreamLLMForTest(func(_ context.Context, _ domain.ModelConfig, _, _ string) (string, int64, int64, error) {
			return `{"name":"` + wantName + `","summary":"摘要","content":"# ` + wantName + `\n- 规则"}`, 20, 10, nil
		})
		job, err := svc.CreateDreamJob(ctx, domain.DreamMemoryRequest{
			Sessions: []domain.MemorySourceSession{{TaskName: "dev-box", SessionID: "sess-cn"}},
			AutoSave: true,
		})
		if err != nil {
			t.Fatalf("CreateDreamJob(%s) failed: %v", wantName, err)
		}
		svc.ProcessDreamJobBatch(context.Background())
		done, err := svc.GetDreamJob(ctx, job.ID)
		if err != nil || done.Status != "completed" || done.SavedMemoryID == "" {
			t.Fatalf("expected auto-saved Chinese memory for %q, got %+v err=%v", wantName, done, err)
		}
		m, err := svc.GetMemory(ctx, done.SavedMemoryID)
		if err != nil || m.Slug == "" || m.Slug == "agent" {
			t.Fatalf("invalid slug for Chinese memory %q: %+v err=%v", wantName, m, err)
		}
		if slugs[m.Slug] {
			t.Fatalf("duplicate slug generated for Chinese memories: %q", m.Slug)
		}
		slugs[m.Slug] = true
	}
	if len(slugs) != 3 {
		t.Fatalf("expected 3 unique slugs, got %d: %+v", len(slugs), slugs)
	}
}

func TestPersonalMemoryScopePaginationAndMerge(t *testing.T) {
	svc, m, _ := newMemoryTestSvc()
	ctx := devCtx("default")
	p, _ := domain.AuthPrincipalFrom(ctx)
	p.AuthType = "api_key"
	p.Scopes = []string{"manage"}
	p.AllowedAgents = []string{"dev-box"}
	a := domain.WithEndUserID(domain.WithAuthPrincipal(ctx, p), "alice")
	b := domain.WithEndUserID(domain.WithAuthPrincipal(ctx, p), "bob")
	_, mapped, _ := service.MapEndUserSessionID(a, "demo")
	if err := m.AppendTranscriptTurn(a, "default", "dev-box", mapped, domain.TranscriptMessage{Role: "user", Content: "alice sample"}, domain.TranscriptMessage{}); err != nil {
		t.Fatal(err)
	}

	svc.SetDreamLLMForTest(func(_ context.Context, _ domain.ModelConfig, _ string, q string) (string, int64, int64, error) {

		return "# Notes\nalice sample", 1, 1, nil
	})
	req := domain.DreamMemoryRequest{Sessions: []domain.MemorySourceSession{{TaskName: "dev-box", SessionID: "demo"}}, AutoSave: true}
	run := func(target string) domain.MemoryDreamJob {
		req.TargetMemoryID = target
		j, e := svc.CreateDreamJob(a, req)
		if e != nil {
			t.Fatal(e)
		}
		svc.ProcessDreamJobBatch(ctx)
		v, e := svc.GetDreamJob(a, j.ID)
		if e != nil || v.SavedMemoryID == "" {
			t.Fatal(e, v)
		}
		return *v
	}
	j := run("")

	id := j.SavedMemoryID
	mine, err := svc.GetMemory(a, id)
	if err != nil || mine.EndUserID != "alice" {
		t.Fatalf("missing owner: %v", err)
	}
	for _, other := range []context.Context{b, ctx, devCtx("other")} {
		if _, err := svc.GetMemory(other, id); err == nil {
			t.Fatal("read outside personal scope")
		}
		if _, err := svc.ListMemoryVersions(other, id, 1); err == nil {
			t.Fatal("version outside personal scope")
		}
		if items, err := svc.ListMemories(other, ""); err != nil || len(items) != 0 {
			t.Fatalf("personal list visible: %v", err)
		}
		if _, err := svc.UpsertMemory(other, domain.UpsertMemoryRequest{ID: id, Name: "new", Content: "change"}); err == nil {
			t.Fatal("edit outside personal scope")
		}
		if err := svc.DeleteMemory(other, id); err == nil {
			t.Fatal("delete outside personal scope")
		}
		if _, err := svc.CreateTaskSessionWithConfig(other, "default", "dev-box", domain.CreateSessionRequest{SessionID: "demo2", MemoryIDs: []string{id}}); err == nil {
			t.Fatal("mount outside personal scope")
		}
	}
	team, err := svc.UpsertMemory(ctx, domain.UpsertMemoryRequest{Name: "Team", Content: "shared rules"})
	if err != nil {
		t.Fatal(err)
	}
	req.TargetMemoryID = team.ID
	if _, err := svc.CreateDreamJob(a, req); err == nil {
		t.Fatal("personal dream may overwrite team memory")
	}
	if _, err := svc.CreateTaskSessionWithConfig(a, "default", "dev-box", domain.CreateSessionRequest{SessionID: "demo", MemoryIDs: []string{id, team.ID}}); err != nil {
		t.Fatal(err)
	}
	for caller, want := range map[context.Context]int{a: 2, b: 1} {
		var dl protocol.DownlinkMessage
		svc.EnrichDownlinkForSession(caller, "default", "dev-box", mapped, &dl)
		if len(dl.Memories) != want || dl.Memories[want-1].ID != team.ID {
			t.Fatalf("downlink has wrong scope: %v", dl.Memories)
		}
	}
	req.TargetMemoryID = ""
	_, err = svc.CreateDreamJob(b, req)
	if err != nil {
		t.Fatal(err)
	}
	items, err := svc.ListDreamJobs(a, "default", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != j.ID {
		t.Fatal("jobs limited before filtering")
	}
	orig, err := svc.UpsertMemory(a, domain.UpsertMemoryRequest{Name: "Rules", Content: strings.Repeat("a", 12000) + "MIDDLE_RULE" + strings.Repeat("b", 12000), InjectMode: "on_demand", Category: "sop"})
	if err != nil {
		t.Fatal(err)
	}
	run(orig.ID)
	updated, err := svc.GetMemory(a, orig.ID)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(updated.Content, orig.Content) || !strings.Contains(updated.Content, "alice sample") || updated.InjectMode != "on_demand" || updated.Category != "sop" {
		t.Fatal("lost original content or settings")
	}
	stale := domain.UpsertMemoryRequest{ID: orig.ID, Name: "Rules", Content: "stale", ExpectedVersion: orig.Version}
	if _, err := svc.UpsertMemory(a, stale); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale write: %v", err)
	}
	if _, err := svc.RollbackMemoryAtVersion(a, orig.ID, 1, 1); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale rollback: %v", err)
	}
	if err := svc.DeleteMemory(a, orig.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertMemory(a, stale); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale save after delete: %v", err)
	}
}

func TestAgentDefaultMemoriesEnrichAndMerge(t *testing.T) {
	svc, meta, _ := newMemoryTestSvc()
	svc.WithHarnessEngine(&harness.Engine{})
	ctx := adminCtx("default")

	memDefault, err := svc.UpsertMemory(ctx, domain.UpsertMemoryRequest{
		Name:    "Agent Default SOP",
		Content: "always inspect logs before restarting",
	})
	if err != nil {
		t.Fatalf("upsert default memory: %v", err)
	}
	memSession, err := svc.UpsertMemory(ctx, domain.UpsertMemoryRequest{
		Name:    "Session Extra Note",
		Content: "focus on production latency",
	})
	if err != nil {
		t.Fatalf("upsert session memory: %v", err)
	}

	task, err := svc.CreateTask(ctx, domain.CreateTaskRequest{
		Name:        "mem-agent",
		Atespace:    "default",
		GatewayName: "default-gw",
		Runner:      "builtin-react",
		Model:       "gpt-4o",
		MemoryIDs:   []string{memDefault.ID},
	})
	if err != nil {
		t.Fatalf("create harness agent with memory_ids: %v", err)
	}
	if task == nil {
		t.Fatalf("expected non-nil task")
	}
	ha, err := meta.GetHarnessAgent(ctx, "default", "mem-agent")
	if err != nil || ha == nil {
		t.Fatalf("expected harness agent stored, err=%v", err)
	}
	if len(ha.MemoryIDs) != 1 || ha.MemoryIDs[0] != memDefault.ID {
		t.Fatalf("expected HarnessAgent.MemoryIDs=[%q], got %+v", memDefault.ID, ha.MemoryIDs)
	}

	// Verify AX_MEMORY_IDS env is projected onto the task response.
	var foundEnv string
	if spec, ok := task["spec"].(map[string]any); ok {
		if envs, ok := spec["env"].([]any); ok {
			for _, raw := range envs {
				if m, ok := raw.(map[string]any); ok && m["name"] == "AX_MEMORY_IDS" {
					foundEnv, _ = m["value"].(string)
				}
			}
		}
	}
	if foundEnv != memDefault.ID {
		t.Fatalf("expected AX_MEMORY_IDS=%q, got %q", memDefault.ID, foundEnv)
	}

	// Brand-new session without explicit SessionConfig should still receive agent default memories.
	var dlFresh protocol.DownlinkMessage
	svc.EnrichDownlinkForSession(ctx, "default", "mem-agent", "brand-new-session", &dlFresh)
	if len(dlFresh.Memories) != 1 || dlFresh.Memories[0].ID != memDefault.ID {
		t.Fatalf("expected agent default memory on fresh session, got %+v", dlFresh.Memories)
	}

	// Session with its own memory should merge with agent default memory without duplicates.
	if _, err := svc.CreateTaskSessionWithConfig(ctx, "default", "mem-agent", domain.CreateSessionRequest{
		SessionID: "sess-merged",
		MemoryIDs: []string{memDefault.ID, memSession.ID},
	}); err != nil {
		t.Fatalf("create session config: %v", err)
	}
	var dlMerged protocol.DownlinkMessage
	svc.EnrichDownlinkForSession(ctx, "default", "mem-agent", "sess-merged", &dlMerged)
	if len(dlMerged.Memories) != 2 {
		t.Fatalf("expected 2 merged memories, got %+v", dlMerged.Memories)
	}
	if dlMerged.Memories[0].ID != memDefault.ID || dlMerged.Memories[1].ID != memSession.ID {
		t.Fatalf("unexpected merged memory order: %+v", dlMerged.Memories)
	}
}
