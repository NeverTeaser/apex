package httpapi

import (
	"context"
	"net/url"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (s *Server) registerMemoryAndCollabRPCs(reg *rpcRegistry) {
	svc := s.svc
	rpcRegister(reg, s, rpcMetaInput{
		Method: "memory.list", Group: "memory", Scope: "invoke",
		SummaryZH: "列出记忆文档", SummaryEN: "List memory documents",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (map[string]any, error) {
		items, err := svc.ListMemories(ctx, ns)
		if err != nil {
			return nil, err
		}
		return map[string]any{"memories": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "memory.get", Group: "memory", Scope: "invoke",
		SummaryZH: "读取记忆文档详情", SummaryEN: "Get a memory document",
		Example: map[string]any{"id": "mem-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (*domain.Memory, error) {
		if strings.TrimSpace(req.ID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.GetMemory(ctx, req.ID)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "memory.save", Group: "memory", Scope: "manage",
		SummaryZH: "创建或更新记忆文档", SummaryEN: "Create or update a memory document",
		Example: map[string]any{"name": "项目规范", "category": "project", "inject_mode": "auto", "content": "# 规范\n- 保持文件小于 500 行"},
	}, func(ctx context.Context, ns string, req rpcMemorySaveReq) (domain.Memory, error) {
		return svc.UpsertMemory(domain.WithActiveTenant(ctx, ns), req.UpsertMemoryRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "memory.delete", Group: "memory", Scope: "manage",
		SummaryZH: "删除记忆文档", SummaryEN: "Delete a memory document",
		Example: map[string]any{"id": "mem-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.ID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteMemory(ctx, req.ID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "memory.versions", Group: "memory", Scope: "invoke",
		SummaryZH: "查询记忆版本历史", SummaryEN: "List memory version history",
		Example: map[string]any{"id": "mem-...", "limit": 20},
	}, func(ctx context.Context, _ string, req rpcMemoryVersionsReq) (map[string]any, error) {
		if strings.TrimSpace(req.ID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		limit := req.Limit
		if limit <= 0 {
			limit = 30
		}
		vers, err := svc.ListMemoryVersions(ctx, req.ID, limit)
		if err != nil {
			return nil, err
		}
		return map[string]any{"versions": vers}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "memory.rollback", Group: "memory", Scope: "manage",
		SummaryZH: "回滚记忆到指定版本", SummaryEN: "Rollback memory to a previous version",
		Example: map[string]any{"id": "mem-...", "version": 1},
	}, func(ctx context.Context, _ string, req rpcMemoryRollbackReq) (domain.Memory, error) {
		if strings.TrimSpace(req.ID) == "" || req.Version <= 0 {
			return domain.Memory{}, domain.ErrInvalidArgument
		}
		if req.ExpectedVersion > 0 {
			return svc.RollbackMemoryAtVersion(ctx, req.ID, req.Version, req.ExpectedVersion)
		}
		return svc.RollbackMemory(ctx, req.ID, req.Version)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "memory.dream", Group: "memory", Scope: "manage",
		SummaryZH: "发起异步会话 Dreaming 提炼", SummaryEN: "Start an async session Dreaming job",
		Example: map[string]any{"sessions": []map[string]string{{"task_name": "my-agent", "session_id": "default"}}, "template": "general"},
	}, func(ctx context.Context, ns string, req rpcMemoryDreamReq) (domain.MemoryDreamJob, error) {
		return svc.CreateDreamJob(domain.WithActiveTenant(ctx, ns), req.DreamMemoryRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "memory.listDreamJobs", Group: "memory", Scope: "invoke",
		SummaryZH: "查询 Dreaming 任务列表", SummaryEN: "List Dreaming jobs",
		Example: map[string]any{"limit": 20},
	}, func(ctx context.Context, ns string, req rpcMemoryDreamListReq) (map[string]any, error) {
		limit := req.Limit
		if limit <= 0 {
			limit = 30
		}
		jobs, err := svc.ListDreamJobs(ctx, ns, limit)
		if err != nil {
			return nil, err
		}
		return map[string]any{"jobs": jobs}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "memory.getDreamJob", Group: "memory", Scope: "invoke",
		SummaryZH: "查询 Dreaming 任务详情", SummaryEN: "Get Dreaming job status and draft",
		Example: map[string]any{"id": "drm-..."},
	}, func(ctx context.Context, _ string, req rpcIDReq) (*domain.MemoryDreamJob, error) {
		if strings.TrimSpace(req.ID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.GetDreamJob(ctx, req.ID)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "team.list", Group: "team", Scope: "invoke",
		SummaryZH: "列出多 Agent 协作团队", SummaryEN: "List multi-agent teams",
		Example: map[string]any{},
	}, func(ctx context.Context, _ string, _ rpcScopeMeta) (map[string]any, error) {
		return map[string]any{"teams": svc.ListTeams(ctx)}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "team.create", Group: "team", Scope: "manage",
		SummaryZH: "创建协作团队", SummaryEN: "Create a multi-agent team",
		Example: map[string]any{"id": "research-team", "name": "研报小组", "leader_runner": "builtin-react", "allowed_templates": []string{"builtin-react"}, "max_subagents": 3},
	}, func(ctx context.Context, ns string, req rpcTeamCreateReq) (domain.AgentTeam, error) {
		in := req.CreateTeamRequest
		if strings.TrimSpace(in.Atespace) == "" {
			in.Atespace = ns
		}
		return svc.CreateTeam(ctx, in)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "team.update", Group: "team", Scope: "manage",
		SummaryZH: "更新协作团队", SummaryEN: "Update a multi-agent team",
		Example: map[string]any{"team_id": "team-...", "name": "研报小组"},
	}, func(ctx context.Context, _ string, req rpcTeamUpdateReq) (domain.AgentTeam, error) {
		if strings.TrimSpace(req.TeamID) == "" {
			return domain.AgentTeam{}, domain.ErrInvalidArgument
		}
		return svc.UpdateTeam(ctx, req.TeamID, req.UpdateTeamRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "team.delete", Group: "team", Scope: "manage",
		SummaryZH: "删除协作团队", SummaryEN: "Delete a multi-agent team",
		Example: map[string]any{"team_id": "team-..."},
	}, func(ctx context.Context, _ string, req rpcTeamRefReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.TeamID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteTeam(ctx, req.TeamID); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "team.sessions", Group: "team", Scope: "invoke",
		SummaryZH: "列出团队协作会话", SummaryEN: "List team sessions",
		Example: map[string]any{"team_id": "team-..."},
	}, func(ctx context.Context, _ string, req rpcTeamRefReq) (map[string]any, error) {
		if strings.TrimSpace(req.TeamID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		sessions, err := svc.ListTeamSessions(ctx, req.TeamID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"team_id": req.TeamID, "sessions": sessions}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "team.run", Group: "team", Scope: "invoke",
		SummaryZH: "运行多 Agent 协作团队", SummaryEN: "Run a multi-agent team",
		Example: map[string]any{"team_id": "my-team", "goal": "并行调研并生成架构报告", "timeout_seconds": 300},
	}, func(ctx context.Context, _ string, req rpcTeamRunReq) (map[string]any, error) {
		if strings.TrimSpace(req.TeamID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.RunTeam(ctx, req.TeamID, req.RunTeamRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "team.listBoard", Group: "team", Scope: "invoke",
		SummaryZH: "读取团队消息板", SummaryEN: "List team message board",
		Example: map[string]any{"team_id": "my-team", "limit": 50},
	}, func(ctx context.Context, _ string, req rpcTeamBoardListReq) (map[string]any, error) {
		if strings.TrimSpace(req.TeamID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		if err := svc.CheckTeamBoardAccess(ctx, req.TeamID); err != nil {
			return nil, err
		}
		limit := req.Limit
		if limit <= 0 {
			limit = 100
		}
		sid := strings.TrimSpace(req.SessionID)
		payload := map[string]any{"team_id": req.TeamID, "messages": svc.GetTeamBoardForSession(ctx, req.TeamID, sid, limit)}
		if sid != "" {
			payload["session_id"] = sid
		}
		return payload, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "team.postBoard", Group: "team", Scope: "invoke",
		SummaryZH: "向团队消息板发送消息", SummaryEN: "Post a message to team board",
		Example: map[string]any{"team_id": "my-team", "from": "ci-bot", "to": "all", "content": "请重点检查并发安全"},
	}, func(ctx context.Context, _ string, req rpcTeamBoardPostReq) (domain.TeamBoardMessage, error) {
		if strings.TrimSpace(req.TeamID) == "" || strings.TrimSpace(req.Content) == "" {
			return domain.TeamBoardMessage{}, domain.ErrInvalidArgument
		}
		return svc.PostTeamBoard(ctx, req.TeamID, domain.TeamBoardMessage{
			SessionID: req.SessionID, From: req.From, To: req.To, Kind: req.Kind, Content: req.Content,
		})
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "artifact.list", Group: "artifact", Scope: "invoke",
		SummaryZH: "列出产物与下载路径", SummaryEN: "List artifacts with HTTP download paths",
		DescZH:  "返回产物元数据与二进制下载路径 download_path，实际文件下载走 HTTP GET。",
		DescEN:  "Returns artifact metadata with direct HTTP GET download_path for binary file transfer.",
		Example: map[string]any{"task": "my-agent"},
	}, func(ctx context.Context, ns string, req rpcArtifactListReq) (rpcArtifactListResp, error) {
		bucket, items, err := svc.ListArtifacts(ctx, ns, strings.TrimSpace(req.Task))
		if err != nil {
			return rpcArtifactListResp{}, err
		}
		out := make([]rpcArtifactItem, 0, len(items))
		for _, a := range items {
			out = append(out, rpcArtifactItem{
				ArtifactInfo: a,
				DownloadPath: "/rpc/v1/files/artifacts/download?key=" + url.QueryEscape(a.Key),
			})
		}
		return rpcArtifactListResp{Bucket: bucket, Artifacts: out}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "artifact.delete", Group: "artifact", Scope: "manage",
		SummaryZH: "删除产物文件", SummaryEN: "Delete an artifact",
		Example: map[string]any{"key": "default/my-agent/req-1/report.md"},
	}, func(ctx context.Context, _ string, req rpcArtifactDeleteReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.Key) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		if err := svc.DeleteArtifact(ctx, req.Key); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "approval.list", Group: "approval", Scope: "invoke",
		SummaryZH: "列出人工审批单", SummaryEN: "List tool approvals",
		Example: map[string]any{"status": "pending", "limit": 50},
	}, func(ctx context.Context, ns string, req rpcApprovalListReq) (map[string]any, error) {
		limit := req.Limit
		if limit <= 0 {
			limit = 50
		}
		items, err := svc.ListToolApprovals(ctx, ns, strings.TrimSpace(req.Status), strings.TrimSpace(req.RunID), limit)
		if err != nil {
			return nil, err
		}
		return map[string]any{"approvals": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "approval.decide", Group: "approval", Scope: "manage",
		SummaryZH: "审批通过或拒绝工具调用", SummaryEN: "Approve or reject a tool call",
		Example: map[string]any{"id": "apr-...", "approved": true, "reason": "确认允许执行"},
	}, func(ctx context.Context, _ string, req rpcApprovalDecideReq) (domain.ToolApproval, error) {
		if strings.TrimSpace(req.ID) == "" {
			return domain.ToolApproval{}, domain.ErrInvalidArgument
		}
		return svc.DecideToolApproval(ctx, req.ID, req.ApprovalDecisionRequest)
	})
}
