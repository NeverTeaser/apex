package httpapi

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	rpcSandboxTemplateListResp struct {
		Items []domain.SandboxTemplate `json:"items"`
	}
	rpcSandboxTemplateRefReq struct {
		rpcScopeMeta
		Name string `json:"name" required:"true"`
	}
	rpcSandboxTemplateUpsertReq struct {
		rpcScopeMeta
		domain.UpsertSandboxTemplateRequest
	}
	rpcSandboxExecReq struct {
		rpcScopeMeta
		domain.SandboxExecRequest
	}
	rpcSandboxExecRefReq struct {
		rpcScopeMeta
		ExecID string `json:"exec_id" required:"true"`
	}
	rpcSandboxListReq struct {
		rpcScopeMeta
		Limit int `json:"limit,omitempty"`
	}
	rpcSandboxListResp struct {
		Executions []domain.SandboxExecution `json:"executions"`
	}
	rpcSandboxInstancesResp struct {
		Instances []domain.SandboxInstance `json:"instances"`
	}
	rpcSandboxInstanceRefReq struct {
		rpcScopeMeta
		TaskName string `json:"task_name" required:"true"`
	}
	rpcSandboxDebugExecReq struct {
		rpcScopeMeta
		domain.SandboxDebugExecRequest
	}
	rpcSandboxPolicyUpdateReq struct {
		rpcScopeMeta
		domain.UpdateSandboxPolicyRequest
	}
	rpcStorageSpacesResp struct {
		Spaces []domain.StorageSpace `json:"spaces"`
	}
	rpcFilesUploadReq struct {
		rpcScopeMeta
		Filename    string `json:"filename" required:"true"`
		Content     string `json:"content,omitempty"`
		ContentB64  string `json:"content_base64,omitempty"`
		ContentType string `json:"content_type,omitempty"`
	}
	rpcFilesListReq struct {
		rpcScopeMeta
		domain.StorageListRequest
	}
	rpcFilesReadReq struct {
		rpcScopeMeta
		domain.StorageReadRequest
	}
	rpcFilesWriteReq struct {
		rpcScopeMeta
		domain.StorageWriteRequest
	}
	rpcFilesDeleteReq struct {
		rpcScopeMeta
		domain.StorageDeleteRequest
	}
	rpcFilesPublishReq struct {
		rpcScopeMeta
		domain.StoragePublishRequest
	}
)

func (s *Server) registerSandboxRPCs(reg *rpcRegistry) {
	svc := s.svc

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandboxTemplate.list", Group: "sandbox", Scope: "sandbox:exec",
		SummaryZH: "列出沙箱运行模板", SummaryEN: "List sandbox runtime templates",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (rpcSandboxTemplateListResp, error) {
		items, err := svc.ListSandboxTemplates(ctx, ns)
		if err != nil {
			return rpcSandboxTemplateListResp{}, err
		}
		return rpcSandboxTemplateListResp{Items: items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandboxTemplate.get", Group: "sandbox", Scope: "sandbox:exec",
		SummaryZH: "获取沙箱运行模板详情", SummaryEN: "Get sandbox runtime template",
		Example: map[string]any{"name": "python"},
	}, func(ctx context.Context, ns string, req rpcSandboxTemplateRefReq) (domain.SandboxTemplate, error) {
		return svc.GetSandboxTemplate(ctx, ns, req.Name)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandboxTemplate.upsert", Group: "sandbox", Scope: "sandbox:admin",
		SummaryZH: "创建或更新沙箱运行模板", SummaryEN: "Create or update a sandbox runtime template",
		Example: map[string]any{"name": "python", "image": "python:3.12-slim", "cpu": "1000m", "memory": "1Gi"},
	}, func(ctx context.Context, ns string, req rpcSandboxTemplateUpsertReq) (domain.SandboxTemplate, error) {
		return svc.UpsertSandboxTemplate(ctx, ns, req.UpsertSandboxTemplateRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandboxTemplate.delete", Group: "sandbox", Scope: "sandbox:admin",
		SummaryZH: "删除沙箱运行模板", SummaryEN: "Delete a sandbox runtime template",
		Example: map[string]any{"name": "python"},
	}, func(ctx context.Context, ns string, req rpcSandboxTemplateRefReq) (rpcDeletedResp, error) {
		if err := svc.DeleteSandboxTemplate(ctx, ns, req.Name); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandbox.list", Group: "sandbox", Scope: "sandbox:exec",
		SummaryZH: "列出最近的沙箱命令执行记录", SummaryEN: "List recent sandbox executions",
		Example: map[string]any{"limit": 30},
	}, func(ctx context.Context, ns string, req rpcSandboxListReq) (rpcSandboxListResp, error) {
		items, err := svc.ListSandboxExecutions(ctx, ns, req.Limit)
		if err != nil {
			return rpcSandboxListResp{}, err
		}
		return rpcSandboxListResp{Executions: items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandbox.instances", Group: "sandbox", Scope: "sandbox:exec",
		SummaryZH: "列出在线与关联的沙箱实例观测列表", SummaryEN: "List observable sandbox instances",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (rpcSandboxInstancesResp, error) {
		items, err := svc.ListSandboxInstances(ctx, ns)
		if err != nil {
			return rpcSandboxInstancesResp{}, err
		}
		return rpcSandboxInstancesResp{Instances: items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandbox.instance", Group: "sandbox", Scope: "sandbox:exec",
		SummaryZH: "获取单个沙箱实例详情与关联执行记录", SummaryEN: "Get sandbox instance detail and related executions",
		Example: map[string]any{"task_name": "sbx-123456"},
	}, func(ctx context.Context, ns string, req rpcSandboxInstanceRefReq) (domain.SandboxInstanceDetail, error) {
		return svc.GetSandboxInstance(ctx, ns, req.TaskName)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandbox.destroy", Group: "sandbox", Scope: "sandbox:admin",
		SummaryZH: "回收销毁指定沙箱实例并清理绑定状态", SummaryEN: "Destroy a sandbox instance and clear bindings",
		Example: map[string]any{"task_name": "sbx-123456"},
	}, func(ctx context.Context, ns string, req rpcSandboxInstanceRefReq) (rpcDeletedResp, error) {
		if err := svc.DestroySandboxInstance(ctx, ns, req.TaskName); err != nil {
			return rpcDeletedResp{}, err
		}
		return rpcDeletedResp{Deleted: true}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandbox.debugExec", Group: "sandbox", Scope: "sandbox:admin",
		SummaryZH: "在在线沙箱实例内执行内部调试命令", SummaryEN: "Run an internal debug command inside an online sandbox instance",
		Example: map[string]any{"task_name": "sbx-123456", "command": []string{"sh", "-c", "ls -la /workspace"}},
	}, func(ctx context.Context, ns string, req rpcSandboxDebugExecReq) (domain.SandboxDebugExecResult, error) {
		return svc.DebugSandboxInstance(ctx, ns, req.SandboxDebugExecRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandbox.getPolicy", Group: "sandbox", Scope: "sandbox:exec",
		SummaryZH: "获取当前租户的沙箱空闲回收与预热策略", SummaryEN: "Get tenant sandbox idle reclamation and warm pool policy",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (domain.SandboxPolicy, error) {
		return svc.GetSandboxPolicy(ctx, ns)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandbox.updatePolicy", Group: "sandbox", Scope: "sandbox:admin",
		SummaryZH: "更新当前租户的沙箱空闲回收与预热策略", SummaryEN: "Update tenant sandbox idle reclamation and warm pool policy",
		Example: map[string]any{"ephemeral_idle_seconds": 1800, "persistent_idle_seconds": 1800, "storage_warm_idle_seconds": 180, "default_warm_pool_size": 2},
	}, func(ctx context.Context, ns string, req rpcSandboxPolicyUpdateReq) (domain.SandboxPolicy, error) {
		return svc.UpdateSandboxPolicy(ctx, ns, req.UpdateSandboxPolicyRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandbox.exec", Group: "sandbox", Scope: "sandbox:exec",
		SummaryZH: "在隔离沙箱中执行命令", SummaryEN: "Execute a command in an isolated sandbox",
		DescZH:  "支持临时计算、输入输出产物交付，以及按 storage_key 持久化工作目录。",
		DescEN:  "Supports ephemeral compute, input/output artifact delivery, and persistent storage_key workspaces.",
		Example: map[string]any{"template": "default", "command": []string{"python3", "-c", "print(1 + 2)"}, "wait_seconds": 30},
	}, func(ctx context.Context, ns string, req rpcSandboxExecReq) (domain.SandboxExecution, error) {
		return svc.ExecSandbox(ctx, ns, req.SandboxExecRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandbox.status", Group: "sandbox", Scope: "sandbox:exec",
		SummaryZH: "查询沙箱命令执行状态", SummaryEN: "Get sandbox execution status",
		Example: map[string]any{"exec_id": "exec-123456"},
	}, func(ctx context.Context, ns string, req rpcSandboxExecRefReq) (domain.SandboxExecution, error) {
		return svc.GetSandboxExecution(ctx, ns, req.ExecID)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "sandbox.cancel", Group: "sandbox", Scope: "sandbox:exec",
		SummaryZH: "取消沙箱命令执行", SummaryEN: "Cancel a running sandbox execution",
		Example: map[string]any{"exec_id": "exec-123456"},
	}, func(ctx context.Context, ns string, req rpcSandboxExecRefReq) (domain.SandboxExecution, error) {
		return svc.CancelSandboxExec(ctx, ns, req.ExecID)
	})

	rpcRegisterStream(reg, s, rpcMetaInput{
		Method: "sandbox.stream", Group: "sandbox", Scope: "sandbox:exec",
		SummaryZH: "SSE 订阅沙箱执行实时输出", SummaryEN: "Stream sandbox execution output via SSE",
		Example: map[string]any{"exec_id": "exec-123456"},
	}, func(w http.ResponseWriter, r *http.Request, ns string, req rpcSandboxExecRefReq) {
		hist, ch, done, termFn, unsub, err := svc.SubscribeSandboxExec(r.Context(), ns, req.ExecID)
		if err != nil {
			writeRPCDomainError(w, err)
			return
		}
		defer unsub()
		flusher, ok := initSSE(w)
		if !ok {
			return
		}
		for _, ev := range hist {
			sendSSE(w, flusher, ev.Type, ev)
			if ev.Type == "done" {
				return
			}
		}
		if ch == nil {
			return
		}
		keepalive := time.NewTicker(15 * time.Second)
		defer keepalive.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case ev := <-ch:
				sendSSE(w, flusher, ev.Type, ev)
				if ev.Type == "done" {
					return
				}
			case <-done:
				sentDone := false
				for {
					select {
					case ev := <-ch:
						sendSSE(w, flusher, ev.Type, ev)
						if ev.Type == "done" {
							sentDone = true
						}
					default:
						if !sentDone && termFn != nil {
							term := termFn()
							sendSSE(w, flusher, term.Type, term)
						}
						return
					}
				}
			case <-keepalive.C:
				fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
			}
		}
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "files.spaces", Group: "files", Scope: "files:read",
		SummaryZH: "列出当前主体可见的持久化文件空间", SummaryEN: "List persistent file storage spaces",
		Example: map[string]any{"limit": 50},
	}, func(ctx context.Context, ns string, req rpcSandboxListReq) (rpcStorageSpacesResp, error) {
		spaces, err := svc.ListStorageSpaces(ctx, ns, req.Limit)
		if err != nil {
			return rpcStorageSpacesResp{}, err
		}
		return rpcStorageSpacesResp{Spaces: spaces}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "files.upload", Group: "files", Scope: "files:upload",
		SummaryZH: "上传沙箱临时输入文件", SummaryEN: "Upload a temporary input file for sandbox execution",
		Example: map[string]any{"filename": "sales.csv", "content": "a,b\n1,2\n"},
	}, func(ctx context.Context, ns string, req rpcFilesUploadReq) (domain.StorageUploadInputResult, error) {
		var data []byte
		if req.ContentB64 != "" {
			raw, err := base64.StdEncoding.DecodeString(req.ContentB64)
			if err != nil {
				return domain.StorageUploadInputResult{}, domain.ErrInvalidArgument
			}
			data = raw
		} else {
			data = []byte(req.Content)
		}
		return svc.UploadSandboxInputFile(ctx, ns, strings.TrimSpace(req.Filename), req.ContentType, data)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "files.list", Group: "files", Scope: "files:read",
		SummaryZH: "列出持久化存储空间文件", SummaryEN: "List files in a persistent storage space",
		Example: map[string]any{"storage_key": "user_10086"},
	}, func(ctx context.Context, ns string, req rpcFilesListReq) (domain.StorageListResult, error) {
		return svc.ListStorageFiles(ctx, ns, req.StorageListRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "files.read", Group: "files", Scope: "files:read",
		SummaryZH: "离线读取持久化文件", SummaryEN: "Read a persisted file without booting a sandbox",
		Example: map[string]any{"storage_key": "user_10086", "path": "main.py"},
	}, func(ctx context.Context, ns string, req rpcFilesReadReq) (domain.StorageReadResult, error) {
		return svc.ReadStorageFile(ctx, ns, req.StorageReadRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "files.write", Group: "files", Scope: "files:write",
		SummaryZH: "离线写入持久化文件", SummaryEN: "Write a persisted file and commit a new version",
		Example: map[string]any{"storage_key": "user_10086", "path": "main.py", "content": "print('hello')\n"},
	}, func(ctx context.Context, ns string, req rpcFilesWriteReq) (domain.StorageWriteResult, error) {
		return svc.WriteStorageFile(ctx, ns, req.StorageWriteRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "files.delete", Group: "files", Scope: "files:write",
		SummaryZH: "离线删除持久化文件", SummaryEN: "Delete a persisted file and commit a new version",
		Example: map[string]any{"storage_key": "user_10086", "path": "main.py"},
	}, func(ctx context.Context, ns string, req rpcFilesDeleteReq) (domain.StorageDeleteResult, error) {
		return svc.DeleteStorageFile(ctx, ns, req.StorageDeleteRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "files.publish", Group: "files", Scope: "files:write",
		SummaryZH: "将持久化文件发布为受控产物", SummaryEN: "Publish a persisted file as a downloadable artifact",
		Example: map[string]any{"storage_key": "user_10086", "path": "report.xlsx"},
	}, func(ctx context.Context, ns string, req rpcFilesPublishReq) (protocol.ArtifactInfo, error) {
		return svc.PublishStorageFile(ctx, ns, req.StoragePublishRequest)
	})
}
