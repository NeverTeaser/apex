package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/domain"
)

// --- Async PostgreSQL-backed Dreaming Queue & Worker ---

func (s *HubService) wakeDreamWorker() {
	select {
	case s.dreamWake <- struct{}{}:
	default:
	}
}

func (s *HubService) CreateDreamJob(ctx context.Context, req domain.DreamMemoryRequest) (domain.MemoryDreamJob, error) {
	ms, err := s.memoryStore()
	if err != nil {
		return domain.MemoryDreamJob{}, err
	}
	return withTenant(ctx, s, "", "developer", true, func(ns string) (domain.MemoryDreamJob, error) {
		if len(req.Sessions) == 0 {
			return domain.MemoryDreamJob{}, errInvalid("请至少选择 1 个会话进行 Dreaming 提炼")
		}
		if len(req.Sessions) > 20 {
			return domain.MemoryDreamJob{}, errInvalid("单次 Dreaming 最多选择 20 个会话")
		}
		endUserID := domain.EndUserIDFrom(ctx)
		cleanSessions := make([]domain.MemorySourceSession, 0, len(req.Sessions))
		seen := map[string]bool{}
		for _, item := range req.Sessions {
			taskName := strings.TrimSpace(item.TaskName)
			saID := strings.TrimSpace(item.SmartAgentID)
			saName := strings.TrimSpace(item.SmartAgentName)
			rawSID := strings.TrimSpace(item.SessionID)
			var displaySID, storageSID string
			if saID != "" {
				sa, gerr := s.GetSmartAgent(ctx, saID)
				if gerr != nil {
					return domain.MemoryDreamJob{}, gerr
				}
				if sa.TargetTask == "" {
					return domain.MemoryDreamJob{}, errUnavail("智能体「%s」尚未绑定运行底座", sa.Name)
				}
				taskName, saName = sa.TargetTask, sa.Name
				callerPrefix := callerSessionPrefix(ctx, sa.ID)
				if endUserID == "" && domain.IsAdmin(ctx) && strings.HasPrefix(rawSID, "sa_") {
					norm, nerr := NormalizeSessionID(rawSID)
					if nerr != nil {
						return domain.MemoryDreamJob{}, nerr
					}
					displaySID, storageSID = norm, norm
				} else if strings.HasPrefix(rawSID, callerPrefix) {
					norm, nerr := NormalizeSessionID(rawSID)
					if nerr != nil {
						return domain.MemoryDreamJob{}, nerr
					}
					displaySID, storageSID = defaultStr(strings.TrimPrefix(norm, callerPrefix), "default"), norm
				} else {
					if strings.HasPrefix(rawSID, "sa_") {
						return domain.MemoryDreamJob{}, errForbid("无权对其他用户或调用方的智能体会话执行 Dreaming")
					}
					var merr error
					displaySID, storageSID, merr = MapSmartAgentSessionID(ctx, sa.ID, rawSID)
					if merr != nil {
						return domain.MemoryDreamJob{}, merr
					}
				}
			} else {
				if taskName == "" {
					return domain.MemoryDreamJob{}, errInvalid("会话缺少 task_name 或 smart_agent_id")
				}
				if err := s.CheckTaskAccess(ctx, ns, taskName); err != nil {
					return domain.MemoryDreamJob{}, err
				}
				if endUserID != "" && strings.HasPrefix(rawSID, "eu_") && !strings.HasPrefix(rawSID, EndUserSessionPrefix(endUserID)) {
					return domain.MemoryDreamJob{}, errForbid("无权对其他终端用户的会话执行 Dreaming")
				}
				var merr error
				displaySID, storageSID, merr = MapEndUserSessionID(ctx, rawSID)
				if merr != nil {
					return domain.MemoryDreamJob{}, merr
				}
			}
			key := ns + "|" + taskName + "|" + storageSID
			if seen[key] {
				continue
			}
			seen[key] = true
			cleanSessions = append(cleanSessions, domain.MemorySourceSession{
				Atespace: ns, TaskName: taskName, SessionID: displaySID, StorageSessionID: storageSID,
				EndUserID: endUserID, SmartAgentID: saID, SmartAgentName: saName, Title: strings.TrimSpace(item.Title),
			})
		}
		if len(cleanSessions) == 0 {
			return domain.MemoryDreamJob{}, errInvalid("未找到有效会话")
		}
		var prevContent, targetMemID string
		var targetMemVer int64
		if tid := strings.TrimSpace(req.TargetMemoryID); tid != "" {
			existing, gerr := mustGet(ctx, tid, ms.GetMemory, "目标记忆不存在")
			if gerr != nil {
				return domain.MemoryDreamJob{}, gerr
			}
			if !s.canEditMemory(ctx, *existing) {
				return domain.MemoryDreamJob{}, errForbid("无权更新目标记忆")
			}
			targetMemID, targetMemVer, prevContent = existing.ID, existing.Version, existing.Content
		}
		mcID := strings.TrimSpace(req.ModelConfigID)
		if mcID != "" {
			if _, merr := s.resolveModelConfig(ctx, mcID); merr != nil {
				return domain.MemoryDreamJob{}, merr
			}
		}
		ownerID, ownerUsername := domain.OwnerFromContext(ctx)
		now := time.Now().UTC()
		job := domain.MemoryDreamJob{
			ID: "drm-" + strings.TrimPrefix(NewReqID(), "req-"), TenantID: ns, EndUserID: endUserID, Status: "pending",
			Sessions: cleanSessions, TargetMemoryID: targetMemID, TargetMemoryVersion: targetMemVer, ModelConfigID: mcID,
			Template: normalizeMemoryCategory(req.Template), Instruction: strings.TrimSpace(req.Instruction),
			AutoSave: req.AutoSave, MemoryName: strings.TrimSpace(req.MemoryName),
			PreviousContent: prevContent, OwnerID: ownerID, OwnerUsername: ownerUsername,
			CreatedAt: now, UpdatedAt: now,
		}
		if err := ms.CreateDreamJob(ctx, job); err != nil {
			return domain.MemoryDreamJob{}, errUp(err)
		}
		s.RecordAudit(ctx, ns, "memory.dream.create", "memory_dream_job", job.ID, "ok", map[string]any{"sessions": len(cleanSessions), "target_memory_id": targetMemID, "end_user_id": endUserID})
		s.wakeDreamWorker()
		return job, nil
	})
}

func (s *HubService) GetDreamJob(ctx context.Context, id string) (*domain.MemoryDreamJob, error) {
	ms, err := s.memoryStore()
	if err != nil {
		return nil, err
	}
	job, err := mustGet(ctx, id, ms.GetDreamJob, "Dreaming 任务不存在")
	if err != nil {
		return nil, err
	}
	if (!domain.IsAdmin(ctx) || domain.EndUserIDFrom(ctx) != "") && (!strings.EqualFold(job.TenantID, s.activeTenantOf(ctx, "")) || s.RequireTenantAccess(ctx, job.TenantID, "caller") != nil) {
		return nil, errForbid("无权访问该 Dreaming 任务")
	}
	if job.EndUserID != domain.EndUserIDFrom(ctx) {
		return nil, errForbid("无权访问其他终端用户的 Dreaming 任务")
	}
	return job, nil
}

func (s *HubService) ListDreamJobs(ctx context.Context, atespace string, limit int) ([]domain.MemoryDreamJob, error) {
	return withTenant(ctx, s, atespace, "caller", false, func(ns string) ([]domain.MemoryDreamJob, error) {
		ms, ok := s.meta.(memoryStore)
		if !ok {
			return []domain.MemoryDreamJob{}, nil
		}
		items, err := wrapUp(ms.ListDreamJobs(ctx, ns, domain.EndUserIDFrom(ctx), limit))
		if err != nil {
			return nil, err
		}
		return nonNil(items), nil
	})
}

// StartDreamWorker polls and executes durable memory_dream_jobs using PostgreSQL FOR UPDATE SKIP LOCKED.
func (s *HubService) StartDreamWorker(ctx context.Context) {
	ms, ok := s.meta.(memoryStore)
	if !ok {
		return
	}
	s.dreamWorkerRunning.Store(true)
	defer s.dreamWorkerRunning.Store(false)

	poll := time.NewTicker(3 * time.Second)
	defer poll.Stop()
	recoverTick := time.NewTicker(2 * time.Minute)
	defer recoverTick.Stop()

	sem := make(chan struct{}, dreamMaxConcurrent)
	var wg sync.WaitGroup
	defer wg.Wait()

	dispatch := func() {
		free := cap(sem) - len(sem)
		if free <= 0 || ctx.Err() != nil {
			return
		}
		var jobs []domain.MemoryDreamJob
		withTimeout(ctx, 5*time.Second, func(cctx context.Context) {
			var err error
			if jobs, err = ms.ClaimDueDreamJobs(cctx, free); err != nil && ctx.Err() == nil {
				s.warnErr("claim dream jobs failed", err)
			}
		})
		for _, job := range jobs {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			wg.Add(1)
			go func(j domain.MemoryDreamJob) {
				defer wg.Done()
				defer func() { <-sem }()
				s.executeDreamJob(ctx, ms, j)
			}(job)
		}
	}

	dispatch()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.dreamWake:
			dispatch()
		case <-poll.C:
			dispatch()
		case <-recoverTick.C:
			withTimeout(ctx, 5*time.Second, func(rctx context.Context) {
				if n, err := ms.RecoverStaleDreamJobs(rctx, time.Now().UTC().Add(-5*time.Minute)); err == nil && n > 0 {
					s.log.Warn("recovered stale dream jobs", "count", n)
					s.wakeDreamWorker()
				}
			})
		}
	}
}

func (s *HubService) ProcessDreamJobBatch(ctx context.Context) int {
	ms, ok := s.meta.(memoryStore)
	if !ok || ctx.Err() != nil {
		return 0
	}
	jobs, err := ms.ClaimDueDreamJobs(ctx, dreamMaxConcurrent)
	if err != nil {
		return 0
	}
	for _, j := range jobs {
		s.executeDreamJob(ctx, ms, j)
	}
	return len(jobs)
}

func (s *HubService) executeDreamJob(ctx context.Context, ms memoryStore, job domain.MemoryDreamJob) {
	fail := func(msg string) {
		job.Status, job.ErrorMessage = "failed", clipStr(strings.TrimSpace(msg), 1000)
		withTimeout(context.Background(), 5*time.Second, func(fctx context.Context) {
			_ = ms.FinishDreamJob(fctx, job)
		})
	}
	runCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()

	mc, err := s.resolveDreamModelConfig(runCtx, job.ModelConfigID)
	if err != nil {
		fail("加载模型配置失败: " + err.Error())
		return
	}
	var entries []string
	for idx, ref := range job.Sessions {
		ns := defaultStr(ref.Atespace, job.TenantID)
		storageSID := defaultStr(ref.StorageSessionID, ref.SessionID)
		msgs, lerr := s.meta.ListTranscript(runCtx, ns, ref.TaskName, storageSID, 200)
		if lerr != nil || len(msgs) == 0 {
			continue
		}
		label := defaultStr(ref.Title, ref.TaskName+"/"+ref.SessionID)
		entries = append(entries, fmt.Sprintf("### 会话 %d: %s (task=%s, session=%s)\n", idx+1, label, ref.TaskName, ref.SessionID))
		for _, m := range msgs {
			txt := strings.TrimSpace(m.Content)
			if txt == "" {
				continue
			}
			entries = append(entries, fmt.Sprintf("[%s] %s\n", strings.ToUpper(defaultStr(m.Role, "user")), clipHeadTail(txt, 2500)))
		}
	}
	if len(entries) == 0 {
		fail("所选会话暂无可提炼的对话消息")
		return
	}

	var totalIn, totalOut int64
	chunks := buildDreamChunks(entries, dreamChunkBudgetChars, dreamMaxChunks)
	combined := chunks[0]
	if len(chunks) > 1 {
		// Chronological Map-Reduce across ALL chunks (including single very long sessions) so final decisions are never truncated.
		partials := make([]string, 0, len(chunks))
		for i, chunk := range chunks {
			hdr := fmt.Sprintf("（第 %d/%d 段对话%s）\n", i+1, len(chunks), pick(i == len(chunks)-1, "，为最新/最终阶段，请务必完整保留最终结论与决策", ""))
			res, rerr := s.invokeDreamLLM(runCtx, mc, dreamMapSystemPrompt, hdr+chunk)
			if rerr != nil {
				fail("分段提炼失败: " + rerr.Error())
				return
			}
			totalIn += res.InputTokens
			totalOut += res.OutputTokens
			partials = append(partials, fmt.Sprintf("### 分段 %d/%d 提炼要点\n%s", i+1, len(chunks), strings.TrimSpace(res.Content)))
		}
		combined = strings.Join(partials, "\n\n---\n\n")
		if len(combined) > dreamChunkBudgetChars {
			// Hierarchical reduce keeping tail conclusions intact if map summaries are still huge.
			combined = clipHeadTail(combined, dreamChunkBudgetChars)
		}
	}

	sysPrompt := buildDreamSystemPrompt(job.Template, job.Instruction)
	var userPrompt strings.Builder
	// Never replace a document from a partial snapshot. For large documents
	// ask only for additions and append them to the exact version read at enqueue.
	appendOnly := utf8.RuneCountInString(job.PreviousContent) > 16000
	if appendOnly {
		sysPrompt += "\n只输出新会话中值得追加的 Markdown 内容，原文由系统完整保留。"
	} else if strings.TrimSpace(job.PreviousContent) != "" {
		userPrompt.WriteString("## 已有记忆文档（请基于新对话进行去重、冲突修正和增量更新，保留仍然有效的历史信息）\n\n")
		userPrompt.WriteString(job.PreviousContent)
		userPrompt.WriteString("\n\n---\n\n")
	}
	userPrompt.WriteString("## 待提炼的会话记录\n\n")
	userPrompt.WriteString(combined)

	res, err := s.invokeDreamLLM(runCtx, mc, sysPrompt, userPrompt.String())
	if err != nil {
		fail("LLM Dreaming 执行失败: " + err.Error())
		return
	}
	totalIn += res.InputTokens
	totalOut += res.OutputTokens

	parsed := parseDreamOutput(res.Content, job.MemoryName)
	if strings.TrimSpace(parsed.Content) == "" {
		fail("模型返回了空的记忆内容")
		return
	}
	if appendOnly {
		parsed.Content = job.PreviousContent + "\n\n" + parsed.Content
	}
	if len(parsed.Content) > maxMemoryContentBytes {
		fail("合并结果超过 512 KiB，请拆分记忆后重试。原文已保留。")
		return
	}
	job.Status = "completed"
	job.ResultName = parsed.Name
	job.ResultDescription = parsed.Description
	job.ResultSummary = parsed.Summary
	job.ResultContent = parsed.Content
	job.InputTokens = totalIn
	job.OutputTokens = totalOut

	if job.AutoSave {
		var target *domain.Memory
		if job.TargetMemoryID != "" {
			target, err = ms.GetMemory(runCtx, job.TargetMemoryID)
			if err != nil {
				job.ErrorMessage = "读取目标记忆失败，已保留提炼结果"
			}
		}
		memID := defaultStr(job.TargetMemoryID, "mem-"+strings.TrimPrefix(NewReqID(), "req-"))
		name := defaultStr(job.MemoryName, defaultStr(parsed.Name, "Dreamed Memory"))
		tenantID, isShared, createdAt := job.TenantID, false, time.Now().UTC()
		sources := job.Sessions
		var slug string
		category, mode := normalizeMemoryCategory(job.Template), "auto"
		if target != nil && (target.EndUserID != job.EndUserID || job.TargetMemoryVersion <= 0) {
			job.ErrorMessage = "无法确认目标记忆的归属或版本，已跳过自动保存"
		}
		if target != nil {
			category, mode = target.Category, target.InjectMode
			if appendOnly {
				parsed.Summary, parsed.Description = target.Summary, target.Description
			}
			memID, slug, tenantID, isShared, createdAt = target.ID, target.Slug, target.TenantID, target.IsShared, target.CreatedAt
			if job.MemoryName == "" {
				name = target.Name
			}
			sources = mergeSourceSessions(target.SourceSessions, job.Sessions)
		} else if job.TargetMemoryID != "" {
			if err == nil {
				job.ErrorMessage = "目标记忆在 Dreaming 期间已被删除，已保留提炼结果供手动另存"
			}
		} else {
			slug = resolveUniqueMemorySlug(runCtx, ms, tenantID, memID, "", name, memID)
		}
		if job.ErrorMessage == "" {
			mem := domain.Memory{
				ID: memID, TenantID: tenantID, EndUserID: job.EndUserID, Slug: slug, Name: name,
				Description: defaultStr(parsed.Description, parsed.Summary), Summary: parsed.Summary,
				Content: parsed.Content, Category: category, InjectMode: mode,
				SourceSessions: sources, IsShared: isShared, OwnerID: job.OwnerID, OwnerUsername: job.OwnerUsername,
				CreatedAt: createdAt,
			}
			saved, serr := ms.UpsertMemoryCAS(runCtx, mem, job.TargetMemoryVersion, "dream:"+job.ID, defaultStr(job.OwnerUsername, "dream-worker"))
			if serr == nil {
				job.SavedMemoryID = saved.ID
			} else if errors.Is(serr, domain.ErrConflict) {
				curVer := int64(0)
				if cur, _ := ms.GetMemory(runCtx, job.TargetMemoryID); cur != nil {
					curVer = cur.Version
				}
				job.ErrorMessage = fmt.Sprintf("目标记忆在 Dreaming 期间已被修改（期望 v%d，当前 v%d），为避免覆盖人工修改已跳过自动保存，请预览对比后手动保存", job.TargetMemoryVersion, curVer)
			} else {
				job.ErrorMessage = "提炼成功但自动保存失败: " + serr.Error()
			}
		}
	}

	withTimeout(context.Background(), 5*time.Second, func(fctx context.Context) {
		_ = ms.FinishDreamJob(fctx, job)
	})
}

// SetDreamLLMForTest overrides the LLM invocation function in unit tests.
func (s *HubService) SetDreamLLMForTest(fn func(ctx context.Context, mc domain.ModelConfig, systemPrompt, userPrompt string) (string, int64, int64, error)) {
	if fn == nil {
		s.dreamLLM = nil
		return
	}
	s.dreamLLM = func(ctx context.Context, mc domain.ModelConfig, systemPrompt, userPrompt string) (dreamLLMResult, error) {
		c, in, out, err := fn(ctx, mc, systemPrompt, userPrompt)
		return dreamLLMResult{Content: c, InputTokens: in, OutputTokens: out}, err
	}
}

func (s *HubService) DreamWorkerRunning() bool { return s.dreamWorkerRunning.Load() }
