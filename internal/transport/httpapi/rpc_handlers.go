package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func (s *Server) registerRPCMethods(reg *rpcRegistry) {
	s.registerAgentRPCs(reg)
	s.registerSessionAndRunRPCs(reg)
	s.registerMemoryAndCollabRPCs(reg)
	s.registerAuthAndAdminRPCs(reg)
	s.registerPlatformRPCs(reg)
}

func (s *Server) registerAgentRPCs(reg *rpcRegistry) {
	svc := s.svc
	rpcRegister(reg, s, rpcMetaInput{
		Method: "agent.list", Group: "agent", Scope: "invoke",
		SummaryZH: "列出 Agent 实例", SummaryEN: "List Agent instances",
		DescZH: "查询当前租户空间下的全部 Agent 沙箱实例及其在线状态。", DescEN: "List all Agent sandbox instances and bridge status in the active tenant.",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (map[string]any, error) {
		return svc.ListTasks(ctx, ns)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "agent.get", Group: "agent", Scope: "invoke",
		SummaryZH: "获取 Agent 实例详情", SummaryEN: "Get Agent instance details",
		Example: map[string]any{"task": "my-agent"},
	}, func(ctx context.Context, ns string, req rpcTaskRefReq) (map[string]any, error) {
		if strings.TrimSpace(req.Task) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.GetTask(ctx, ns, req.Task)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "agent.create", Group: "agent", Scope: "manage",
		SummaryZH: "创建或重建 Agent 实例", SummaryEN: "Create or recreate an Agent instance",
		Example: map[string]any{"name": "my-agent", "runner": "builtin-react", "gateway_name": "platform-ai-gw"},
	}, func(ctx context.Context, ns string, req rpcAgentCreateReq) (map[string]any, error) {
		if req.CreateTaskRequest.Atespace == "" {
			req.CreateTaskRequest.Atespace = ns
		}
		return svc.CreateTask(ctx, req.CreateTaskRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "agent.suspend", Group: "agent", Scope: "manage",
		SummaryZH: "休眠 Agent 实例", SummaryEN: "Suspend an Agent instance",
		Example: map[string]any{"task": "my-agent"},
	}, func(ctx context.Context, ns string, req rpcTaskRefReq) (map[string]any, error) {
		if strings.TrimSpace(req.Task) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.SuspendTask(ctx, ns, req.Task)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "agent.resume", Group: "agent", Scope: "manage",
		SummaryZH: "唤醒 Agent 实例", SummaryEN: "Resume an Agent instance",
		Example: map[string]any{"task": "my-agent"},
	}, func(ctx context.Context, ns string, req rpcTaskRefReq) (map[string]any, error) {
		if strings.TrimSpace(req.Task) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.ResumeTask(ctx, ns, req.Task)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "agent.delete", Group: "agent", Scope: "manage",
		SummaryZH: "删除 Agent 实例", SummaryEN: "Delete an Agent instance",
		Example: map[string]any{"task": "my-agent"},
	}, func(ctx context.Context, ns string, req rpcTaskRefReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.Task) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteTask(ctx, ns, req.Task); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "agent.invoke", Group: "agent", Scope: "invoke",
		SummaryZH: "同步或异步调用 Agent", SummaryEN: "Invoke an Agent (sync or async)",
		DescZH:  "向指定 Agent 实例发送消息并等待结果；设置 async=true 与 callback_url 可异步执行并自动回调。",
		DescEN:  "Send a message to an Agent instance. Set async=true and callback_url for background execution with webhook delivery.",
		Example: map[string]any{"task": "my-agent", "session_id": "default", "message": "分析当前仓库的目录结构"},
	}, func(ctx context.Context, ns string, req rpcAgentInvokeReq) (domain.InvokeResult, error) {
		if strings.TrimSpace(req.Task) == "" {
			return domain.InvokeResult{}, domain.ErrInvalidArgument
		}
		return svc.InvokeTask(ctx, ns, req.Task, req.InvokeRequest)
	})

	rpcRegisterStream(reg, s, rpcMetaInput{
		Method: "agent.invokeStream", Group: "agent", Scope: "invoke",
		SummaryZH: "SSE 流式调用 Agent", SummaryEN: "Stream chat with an Agent via SSE",
		DescZH:  "以 text/event-stream 实时推送思考、工具调用、增量文本与产物事件。",
		DescEN:  "Streams thinking, tool calls, token deltas, and artifacts as Server-Sent Events.",
		Example: map[string]any{"task": "my-agent", "session_id": "default", "message": "列出工作区文件并总结架构"},
	}, func(w http.ResponseWriter, r *http.Request, ns string, req rpcAgentStreamReq) {
		taskName := strings.TrimSpace(req.Task)
		if taskName == "" || strings.TrimSpace(req.Message) == "" {
			writeRPCError(w, http.StatusBadRequest, "invalid_argument", "task and message are required")
			return
		}
		cleanSID, sid, err := service.MapEndUserSessionID(r.Context(), req.SessionID)
		if err != nil {
			writeRPCDomainError(w, err)
			return
		}
		if err := svc.CheckTaskAccess(r.Context(), ns, taskName); err != nil {
			writeRPCDomainError(w, err)
			return
		}
		endUserID := domain.EndUserIDFrom(r.Context())
		leaderTeamID := ""
		if tm := svc.FindTeamByLeaderTask(r.Context(), ns, taskName); tm != nil {
			leaderTeamID = tm.ID
		}
		s.streamChatSSE(w, r, chatStreamParams{
			execCtx: r.Context(), atespace: ns, taskName: taskName, mappedSID: sid, message: req.Message, model: req.Model,
			autoResume: req.AutoResume == nil || *req.AutoResume, runnerLabel: "Agent", wakingMsg: "沙箱休眠或启动中，正在自动唤醒云端环境...",
			startOpts: service.StartRunOptions{Atespace: ns, TaskName: taskName, TeamID: leaderTeamID, SessionID: sid, Prompt: req.Message, Source: domain.RunSourceAPIInvoke, Model: req.Model},
			downlink:  protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, SessionID: sid, Content: req.Message, Model: req.Model},
			startPayload: func(runID, traceID string) map[string]any {
				m := map[string]any{"run_id": runID, "req_id": runID, "trace_id": traceID, "session_id": cleanSID, "task": taskName}
				if endUserID != "" {
					m["end_user_id"] = endUserID
				}
				return m
			},
			errPayload: func(runID string, err error) any {
				return protocol.BridgeEvent{Task: taskName, Atespace: ns, ReqID: runID, Type: protocol.EventError, Error: err.Error(), Timestamp: time.Now()}
			},
		})
	})
}

func (s *Server) registerSessionAndRunRPCs(reg *rpcRegistry) {
	svc := s.svc
	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.list", Group: "session", Scope: "invoke",
		SummaryZH: "查询会话列表", SummaryEN: "List sessions",
		Example: map[string]any{"task": "my-agent", "limit": 20},
	}, func(ctx context.Context, ns string, req rpcSessionListReq) (map[string]any, error) {
		limit := req.Limit
		if limit <= 0 {
			limit = 50
		}
		items, err := svc.ListGlobalSessions(ctx, ns, strings.TrimSpace(req.Task), strings.TrimSpace(req.SmartAgentID), strings.TrimSpace(req.SessionID), strings.TrimSpace(req.Query), limit, max(0, req.Offset))
		if err != nil {
			return nil, err
		}
		return map[string]any{"sessions": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.listByAgent", Group: "session", Scope: "invoke",
		SummaryZH: "查询指定实例的会话列表", SummaryEN: "List sessions of a specific agent instance",
		Example: map[string]any{"task": "my-agent"},
	}, func(ctx context.Context, ns string, req rpcTaskRefReq) (map[string]any, error) {
		if strings.TrimSpace(req.Task) == "" {
			return nil, domain.ErrInvalidArgument
		}
		items, err := svc.ListTaskSessions(ctx, ns, req.Task)
		if err != nil {
			return nil, err
		}
		return map[string]any{"sessions": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.create", Group: "session", Scope: "invoke",
		SummaryZH: "在复用实例上创建会话", SummaryEN: "Create a session on a reused instance",
		DescZH:  "可一次指定会话标题、挂载记忆文档、环境变量模板与最大执行步数。",
		DescEN:  "Creates a session with optional title, mounted memories, env profiles, extra env vars, and max_steps.",
		Example: map[string]any{"task": "my-agent", "title": "需求评审会话", "memory_ids": []string{}, "max_steps": 30},
	}, func(ctx context.Context, ns string, req rpcSessionCreateReq) (domain.TaskSessionSummary, error) {
		if strings.TrimSpace(req.Task) == "" {
			return domain.TaskSessionSummary{}, domain.ErrInvalidArgument
		}
		return svc.CreateTaskSessionWithConfig(ctx, ns, req.Task, req.CreateSessionRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.getConfig", Group: "session", Scope: "invoke",
		SummaryZH: "读取会话配置", SummaryEN: "Get session configuration",
		Example: map[string]any{"task": "my-agent", "session_id": "default"},
	}, func(ctx context.Context, ns string, req rpcSessionRefReq) (domain.SessionConfig, error) {
		if strings.TrimSpace(req.Task) == "" || strings.TrimSpace(req.SessionID) == "" {
			return domain.SessionConfig{}, domain.ErrInvalidArgument
		}
		return svc.GetTaskSessionConfig(ctx, ns, req.Task, req.SessionID)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.configure", Group: "session", Scope: "invoke",
		SummaryZH: "更新会话配置", SummaryEN: "Update session configuration",
		DescZH:  "配置复用实例会话挂载的记忆文档、环境变量模板、额外变量与最大执行步数。",
		DescEN:  "Configure mounted memories, env profiles, extra env vars, and max_steps for a session.",
		Example: map[string]any{"task": "my-agent", "session_id": "default", "memory_ids": []string{"mem-..."}, "max_steps": 40},
	}, func(ctx context.Context, ns string, req rpcSessionConfigureReq) (domain.SessionConfig, error) {
		if strings.TrimSpace(req.Task) == "" || strings.TrimSpace(req.SessionID) == "" {
			return domain.SessionConfig{}, domain.ErrInvalidArgument
		}
		return svc.UpdateTaskSessionConfig(ctx, ns, req.Task, req.SessionID, req.SessionConfig)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.delete", Group: "session", Scope: "invoke",
		SummaryZH: "删除会话", SummaryEN: "Delete a session",
		Example: map[string]any{"task": "my-agent", "session_id": "sess-1"},
	}, func(ctx context.Context, ns string, req rpcSessionRefReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.Task) == "" || strings.TrimSpace(req.SessionID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteTaskSession(ctx, ns, req.Task, req.SessionID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.messages", Group: "session", Scope: "invoke",
		SummaryZH: "获取会话消息历史", SummaryEN: "Get session messages",
		Example: map[string]any{"task": "my-agent", "session_id": "default"},
	}, func(ctx context.Context, ns string, req rpcSessionRefReq) (map[string]any, error) {
		if strings.TrimSpace(req.Task) == "" {
			return nil, domain.ErrInvalidArgument
		}
		if err := svc.CheckTaskAccess(ctx, ns, req.Task); err != nil {
			return nil, err
		}
		cleanSID, _, err := service.MapEndUserSessionID(ctx, req.SessionID)
		if err != nil {
			return nil, err
		}
		resp := map[string]any{"session_id": cleanSID, "messages": svc.LoadTranscript(ctx, ns, req.Task, cleanSID)}
		if eu := domain.EndUserIDFrom(ctx); eu != "" {
			resp["end_user_id"] = eu
		}
		if active := svc.GetActiveSessionRun(ctx, ns, req.Task, cleanSID); active != nil {
			active.SessionID = cleanSID
			resp["active_run"] = active
		}
		return resp, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.clearMessages", Group: "session", Scope: "invoke",
		SummaryZH: "清空会话消息", SummaryEN: "Clear session messages",
		Example: map[string]any{"task": "my-agent", "session_id": "default"},
	}, func(ctx context.Context, ns string, req rpcSessionRefReq) (map[string]any, error) {
		if strings.TrimSpace(req.Task) == "" {
			return nil, domain.ErrInvalidArgument
		}
		if err := svc.CheckTaskAccess(ctx, ns, req.Task); err != nil {
			return nil, err
		}
		cleanSID, _, err := service.MapEndUserSessionID(ctx, req.SessionID)
		if err != nil {
			return nil, err
		}
		if err := svc.ClearTranscript(ctx, ns, req.Task, cleanSID); err != nil {
			return nil, err
		}
		return map[string]any{"cleared": true, "deleted": true, "session_id": cleanSID}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "run.list", Group: "run", Scope: "invoke",
		SummaryZH: "查询运行记录", SummaryEN: "List runs",
		Example: map[string]any{"task": "my-agent", "limit": 20},
	}, func(ctx context.Context, ns string, req rpcRunListReq) (domain.RunListResult, error) {
		limit := req.Limit
		if limit <= 0 {
			limit = 30
		}
		f := domain.RunFilter{
			Atespace: ns, TaskName: strings.TrimSpace(req.Task), SmartAgentID: strings.TrimSpace(req.SmartAgentID),
			SessionID: strings.TrimSpace(req.SessionID), Source: strings.TrimSpace(req.Source),
			Status: strings.TrimSpace(req.Status), CallerName: strings.TrimSpace(req.Caller),
			EndUserID: domain.EndUserIDFrom(ctx), TraceID: strings.TrimSpace(req.TraceID), Query: strings.TrimSpace(req.Query),
			Limit: limit, Offset: max(0, req.Offset),
		}
		if t, err := parseFlexibleTime(strings.TrimSpace(req.From)); err == nil {
			f.From = &t
		}
		if t, err := parseFlexibleTime(strings.TrimSpace(req.To)); err == nil {
			f.To = &t
		}
		return svc.ListRuns(ctx, f)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "run.get", Group: "run", Scope: "invoke",
		SummaryZH: "获取单次运行详情", SummaryEN: "Get run details",
		Example: map[string]any{"id": "req-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (*domain.AgentRun, error) {
		if strings.TrimSpace(req.ID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.GetRun(ctx, req.ID)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "run.trace", Group: "run", Scope: "invoke",
		SummaryZH: "获取运行链路树", SummaryEN: "Get run trace tree",
		Example: map[string]any{"id": "req-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (domain.RunTraceDetail, error) {
		if strings.TrimSpace(req.ID) == "" {
			return domain.RunTraceDetail{}, domain.ErrInvalidArgument
		}
		return svc.GetRunTrace(ctx, req.ID)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "run.cancel", Group: "run", Scope: "invoke",
		SummaryZH: "取消运行中任务", SummaryEN: "Cancel a running task",
		Example: map[string]any{"id": "req-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (*domain.AgentRun, error) {
		if strings.TrimSpace(req.ID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.CancelRun(ctx, "", "", req.ID)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "run.stats", Group: "run", Scope: "invoke",
		SummaryZH: "查询运行统计与费用汇总", SummaryEN: "Get run stats and cost summary",
		Example: map[string]any{"task": "my-agent", "range": "7d"},
	}, func(ctx context.Context, ns string, req rpcRunStatsReq) (domain.RunStats, error) {
		rng := strings.TrimSpace(req.Range)
		if rng == "" {
			rng = "7d"
		}
		return svc.GetRunStats(ctx, ns, strings.TrimSpace(req.Task), strings.TrimSpace(req.SmartAgentID), rng)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "run.lifecycle", Group: "run", Scope: "invoke",
		SummaryZH: "查询沙箱生命周期事件与统计", SummaryEN: "Get sandbox lifecycle report",
		Example: map[string]any{"range": "7d", "limit": 50},
	}, func(ctx context.Context, ns string, req rpcLifecycleReq) (domain.LifecycleReport, error) {
		return svc.Lifecycle(ctx, ns, strings.TrimSpace(req.Task), strings.TrimSpace(req.Range), strings.TrimSpace(req.Kind), req.Limit, max(0, req.Offset))
	})

	rpcRegisterStream(reg, s, rpcMetaInput{
		Method: "run.stream", Group: "run", Scope: "invoke",
		SummaryZH: "订阅运行实时事件流", SummaryEN: "Stream run events over SSE",
		Example: map[string]any{"id": "req-...", "after_seq": 0},
	}, func(w http.ResponseWriter, r *http.Request, _ string, req rpcRunStreamReq) {
		if strings.TrimSpace(req.ID) == "" {
			writeRPCError(w, http.StatusBadRequest, "invalid_argument", "id is required")
			return
		}
		s.streamRunEvents(w, r, req.ID, max(0, req.AfterSeq))
	})
}
