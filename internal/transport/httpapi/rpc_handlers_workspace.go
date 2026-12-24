package httpapi

import (
	"context"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
)

func (s *Server) registerSessionWorkspaceRPCs(reg *rpcRegistry) {
	svc := s.svc

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.snapshot", Group: "session", Scope: "invoke",
		SummaryZH: "保存会话工作区快照并可选休眠沙箱", SummaryEN: "Snapshot session workspace and optionally suspend sandbox",
		DescZH:  "将当前会话沙箱 /workspace 打包归档至对象存储；设置 suspend=true 可立即释放沙箱算力，下次唤醒自动还原。",
		DescEN:  "Archives the active session sandbox workspace into object storage; set suspend=true to release compute immediately and auto-restore on next wake.",
		Example: map[string]any{"task": "my-agent", "session_id": "default", "suspend": true},
	}, func(ctx context.Context, ns string, req rpcSessionSnapshotReq) (domain.SessionSnapshotResult, error) {
		if strings.TrimSpace(req.Task) == "" {
			return domain.SessionSnapshotResult{}, domain.ErrInvalidArgument
		}
		return svc.SaveSessionSnapshotNow(ctx, ns, req.Task, req.SessionID, req.Suspend)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.workspaceTree", Group: "session", Scope: "invoke",
		SummaryZH: "浏览会话工作区文件树", SummaryEN: "List session workspace file tree",
		DescZH:  "沙箱在线时实时探测目录树与 Git 状态；沙箱已休眠时直接读取对象存储快照索引，不唤醒 Pod。",
		DescEN:  "Probes the live workspace tree and Git status when online, or reads the persisted snapshot index with zero pod wake when suspended.",
		Example: map[string]any{"task": "my-agent", "session_id": "default"},
	}, func(ctx context.Context, ns string, req rpcSessionWorkspaceTreeReq) (service.SessionWorkspaceTreeResult, error) {
		if strings.TrimSpace(req.Task) == "" {
			return service.SessionWorkspaceTreeResult{}, domain.ErrInvalidArgument
		}
		return svc.GetSessionWorkspaceTree(ctx, ns, req.Task, req.SessionID, req.Path, req.MaxEntries)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.workspaceFile", Group: "session", Scope: "invoke",
		SummaryZH: "读取会话工作区文件内容", SummaryEN: "Read a file from session workspace",
		DescZH:  "读取在线沙箱或已休眠快照中的单个文本文件内容，受路径越界与大小限制保护。",
		DescEN:  "Reads a text file from the live sandbox or persisted snapshot with path confinement and size limits.",
		Example: map[string]any{"task": "my-agent", "session_id": "default", "path": "README.md"},
	}, func(ctx context.Context, ns string, req rpcSessionWorkspaceFileReq) (service.SessionWorkspaceFileResult, error) {
		if strings.TrimSpace(req.Task) == "" || strings.TrimSpace(req.Path) == "" {
			return service.SessionWorkspaceFileResult{}, domain.ErrInvalidArgument
		}
		return svc.ReadSessionWorkspaceFile(ctx, ns, req.Task, req.SessionID, req.Path, req.MaxBytes)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.workspaceDiff", Group: "session", Scope: "invoke",
		SummaryZH: "查看会话工作区 Git 变更 Diff", SummaryEN: "Get session workspace Git diff",
		DescZH:  "沙箱在线时返回实时 git status 与 unified diff；休眠态返回快照文件清单。",
		DescEN:  "Returns live git status and unified diff when the sandbox is online, or the snapshot file inventory when suspended.",
		Example: map[string]any{"task": "my-agent", "session_id": "default"},
	}, func(ctx context.Context, ns string, req rpcSessionWorkspaceDiffReq) (service.SessionWorkspaceDiffResult, error) {
		if strings.TrimSpace(req.Task) == "" {
			return service.SessionWorkspaceDiffResult{}, domain.ErrInvalidArgument
		}
		return svc.GetSessionWorkspaceDiff(ctx, ns, req.Task, req.SessionID, req.Path)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "session.trajectory", Group: "session", Scope: "invoke",
		SummaryZH: "获取会话完整调用轨迹", SummaryEN: "Get full chronological session trajectory",
		DescZH:  "单次请求聚合当前会话全部轮次的模型推理、工具调用、上下文压缩摘要与子 Agent 委派轨迹。",
		DescEN:  "Aggregates all turns, model steps, tool invocations, compaction checkpoints, and nested sub-agent calls for a session in a single call.",
		Example: map[string]any{"task": "my-agent", "session_id": "default", "limit": 50},
	}, func(ctx context.Context, ns string, req rpcSessionTrajectoryReq) (domain.SessionTrajectory, error) {
		if strings.TrimSpace(req.Task) == "" {
			return domain.SessionTrajectory{}, domain.ErrInvalidArgument
		}
		return svc.GetSessionTrajectory(ctx, ns, req.Task, req.SessionID, req.Limit)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "workspace.listMountObjects", Group: "workspace", Scope: "invoke",
		SummaryZH: "按需列举工作区数据卷对象", SummaryEN: "List mounted object-store items on demand",
		DescZH:  "由控制面按租户隔离前缀受控列举工作区挂载的数据卷对象，不向沙箱暴露存储密钥。",
		DescEN:  "Lists objects under a workspace storage mount via the control plane without exposing storage credentials to sandboxes.",
		Example: map[string]any{"workspace_name": "repo-env", "mount_name": "datasets", "limit": 50},
	}, func(ctx context.Context, ns string, req rpcWorkspaceMountListReq) (rpcWorkspaceMountListResp, error) {
		if strings.TrimSpace(req.WorkspaceName) == "" || strings.TrimSpace(req.MountName) == "" {
			return rpcWorkspaceMountListResp{}, domain.ErrInvalidArgument
		}
		items, err := svc.ListWorkspaceMountObjects(ctx, ns, req.WorkspaceName, req.MountName, req.Prefix, req.Limit)
		if err != nil {
			return rpcWorkspaceMountListResp{}, err
		}
		return rpcWorkspaceMountListResp{Objects: items}, nil
	})
}

type rpcSessionTrajectoryReq struct {
	rpcScopeMeta
	Task      string `json:"task" required:"true" doc:"Agent 实例名称"`
	SessionID string `json:"session_id,omitempty" doc:"会话 ID，留空默认 default"`
	Limit     int    `json:"limit,omitempty" doc:"最多返回的对话轮次数，默认 50，上限 100"`
}

type rpcWorkspaceMountListReq struct {
	rpcScopeMeta
	WorkspaceName string `json:"workspace_name" required:"true" doc:"工作区名称"`
	MountName     string `json:"mount_name" required:"true" doc:"数据卷挂载名称"`
	Prefix        string `json:"prefix,omitempty" doc:"可选子目录前缀"`
	Limit         int    `json:"limit,omitempty" doc:"返回条数，默认 100"`
}

type rpcWorkspaceMountListResp struct {
	Objects []service.WorkspaceMountObject `json:"objects"`
}
