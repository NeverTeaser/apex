package httpapi

import (
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type rpcTaskRefReq struct {
	rpcScopeMeta
	Task string `json:"task" required:"true" doc:"Agent 实例名称"`
}

type rpcIDReq struct {
	rpcScopeMeta
	ID string `json:"id" required:"true" doc:"资源唯一 ID"`
}

type rpcDeletedResp struct {
	Deleted bool `json:"deleted"`
}

type rpcAgentInvokeReq struct {
	rpcScopeMeta
	Task string `json:"task" required:"true" doc:"Agent 实例名称"`
	domain.InvokeRequest
}

type rpcAgentStreamReq struct {
	rpcScopeMeta
	Task string `json:"task" required:"true" doc:"Agent 实例名称"`
	domain.ChatRequest
}

type rpcAgentCreateReq struct {
	Tenant    string `json:"tenant,omitempty" doc:"目标租户空间标识，留空默认使用当前空间"`
	EndUserID string `json:"end_user_id,omitempty" doc:"终端用户标识，仅 API Key 后端代理调用可用"`
	domain.CreateTaskRequest
}

type rpcSessionListReq struct {
	rpcScopeMeta
	Task         string `json:"task,omitempty" doc:"按实例名称筛选，留空返回全局会话"`
	SmartAgentID string `json:"agent_id,omitempty" doc:"按智能体应用 ID 筛选"`
	SessionID    string `json:"session_id,omitempty" doc:"按会话 ID 筛选"`
	Query        string `json:"q,omitempty" doc:"关键词搜索"`
	Limit        int    `json:"limit,omitempty" doc:"返回条数，默认 50"`
	Offset       int    `json:"offset,omitempty" doc:"分页偏移"`
}

type rpcSessionCreateReq struct {
	rpcScopeMeta
	Task string `json:"task" required:"true" doc:"目标复用实例名称"`
	domain.CreateSessionRequest
}

type rpcSessionRefReq struct {
	rpcScopeMeta
	Task      string `json:"task" required:"true" doc:"Agent 实例名称"`
	SessionID string `json:"session_id" required:"true" doc:"会话 ID"`
}

type rpcSessionConfigureReq struct {
	rpcScopeMeta
	Task      string `json:"task" required:"true" doc:"Agent 实例名称"`
	SessionID string `json:"session_id" required:"true" doc:"会话 ID"`
	domain.SessionConfig
}

type rpcRunListReq struct {
	rpcScopeMeta
	Task         string `json:"task,omitempty" doc:"按实例名称筛选"`
	SmartAgentID string `json:"agent_id,omitempty" doc:"按智能体应用 ID 筛选"`
	SessionID    string `json:"session_id,omitempty" doc:"按会话 ID 筛选"`
	Source       string `json:"source,omitempty" doc:"调用来源：api_invoke / a2a / ui_chat / team / collab"`
	Status       string `json:"status,omitempty" doc:"运行状态：running / completed / failed / canceled"`
	Caller       string `json:"caller,omitempty" doc:"发起人用户名"`
	TraceID      string `json:"trace_id,omitempty" doc:"按链路 ID 筛选"`
	Query        string `json:"q,omitempty" doc:"关键词检索"`
	From         string `json:"from,omitempty" doc:"起始时间，RFC3339 或 YYYY-MM-DD"`
	To           string `json:"to,omitempty" doc:"截止时间，RFC3339 或 YYYY-MM-DD"`
	Limit        int    `json:"limit,omitempty" doc:"返回条数，默认 30"`
	Offset       int    `json:"offset,omitempty" doc:"分页偏移"`
}

type rpcLifecycleReq struct {
	rpcScopeMeta
	Task   string `json:"task,omitempty" doc:"按实例名称筛选"`
	Range  string `json:"range,omitempty" doc:"统计窗口：24h / 7d / 30d / all" enum:"24h,7d,30d,all"`
	Kind   string `json:"kind,omitempty" doc:"生命周期事件类型筛选"`
	Limit  int    `json:"limit,omitempty" doc:"返回条数"`
	Offset int    `json:"offset,omitempty" doc:"分页偏移"`
}

type rpcRunStatsReq struct {
	rpcScopeMeta
	Task         string `json:"task,omitempty" doc:"按实例名称筛选"`
	SmartAgentID string `json:"agent_id,omitempty" doc:"按智能体应用 ID 筛选"`
	Range        string `json:"range,omitempty" doc:"统计窗口：24h / 7d / 30d / all" enum:"24h,7d,30d,all"`
}

type rpcMemorySaveReq struct {
	rpcScopeMeta
	domain.UpsertMemoryRequest
}

type rpcMemoryVersionsReq struct {
	rpcScopeMeta
	ID    string `json:"id" required:"true" doc:"记忆文档 ID"`
	Limit int    `json:"limit,omitempty" doc:"返回条数，默认 30"`
}

type rpcMemoryRollbackReq struct {
	rpcScopeMeta
	ID              string `json:"id" required:"true" doc:"记忆文档 ID"`
	Version         int64  `json:"version" required:"true" doc:"目标回滚版本号"`
	ExpectedVersion int64  `json:"expected_version,omitempty" doc:"可选 CAS 乐观锁版本号"`
}

type rpcMemoryDreamReq struct {
	rpcScopeMeta
	domain.DreamMemoryRequest
}

type rpcMemoryDreamListReq struct {
	rpcScopeMeta
	Limit int `json:"limit,omitempty" doc:"返回条数，默认 30"`
}

type rpcTeamRunReq struct {
	rpcScopeMeta
	TeamID string `json:"team_id" required:"true" doc:"协作团队 ID"`
	domain.RunTeamRequest
}

type rpcTeamBoardListReq struct {
	rpcScopeMeta
	TeamID    string `json:"team_id" required:"true" doc:"协作团队 ID"`
	SessionID string `json:"session_id,omitempty" doc:"按团队会话 ID 筛选"`
	Limit     int    `json:"limit,omitempty" doc:"返回条数，默认 100"`
}

type rpcTeamBoardPostReq struct {
	rpcScopeMeta
	TeamID    string `json:"team_id" required:"true" doc:"协作团队 ID"`
	SessionID string `json:"session_id,omitempty" doc:"所属团队会话 ID"`
	From      string `json:"from,omitempty" doc:"发送者名称"`
	To        string `json:"to,omitempty" doc:"接收者，填写 all 或成员名"`
	Kind      string `json:"kind,omitempty" doc:"消息类型"`
	Content   string `json:"content" required:"true" doc:"消息正文"`
}

type rpcArtifactListReq struct {
	rpcScopeMeta
	Task string `json:"task,omitempty" doc:"按实例名称筛选，留空返回当前租户全部产物"`
}

type rpcArtifactItem struct {
	protocol.ArtifactInfo
	DownloadPath string `json:"download_path" doc:"二进制文件 HTTP GET 下载路径"`
}

type rpcArtifactListResp struct {
	Bucket    string            `json:"bucket"`
	Artifacts []rpcArtifactItem `json:"artifacts"`
}

type rpcArtifactDeleteReq struct {
	rpcScopeMeta
	Key string `json:"key" required:"true" doc:"产物对象 Key"`
}

type rpcApprovalListReq struct {
	rpcScopeMeta
	Status string `json:"status,omitempty" doc:"状态筛选：pending / approved / rejected"`
	RunID  string `json:"run_id,omitempty" doc:"按运行 ID 筛选"`
	Limit  int    `json:"limit,omitempty" doc:"返回条数，默认 50"`
}

type rpcApprovalDecideReq struct {
	rpcScopeMeta
	ID string `json:"id" required:"true" doc:"审批单 ID"`
	domain.ApprovalDecisionRequest
}
