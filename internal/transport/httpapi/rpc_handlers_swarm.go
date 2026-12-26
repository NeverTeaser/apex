package httpapi

import (
	"context"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

type rpcSwarmListReq struct {
	rpcScopeMeta
	TeamID string `json:"team_id,omitempty" doc:"可选团队 ID 过滤"`
	Limit  int    `json:"limit,omitempty" doc:"返回条数，默认 50"`
}

type rpcSwarmGetReq struct {
	rpcScopeMeta
	SwarmID   string `json:"swarm_id,omitempty" doc:"Swarm 唯一 ID"`
	TeamID    string `json:"team_id,omitempty" doc:"按团队 ID + session_id 查询"`
	SessionID string `json:"session_id,omitempty" doc:"团队会话 ID"`
	ETag      string `json:"etag,omitempty" doc:"上次快照 ETag，未变更时返回 unchanged=true"`
}

type rpcSwarmStartReq struct {
	rpcScopeMeta
	domain.SwarmStartRequest
}

type rpcSwarmPostReq struct {
	rpcScopeMeta
	SwarmID   string `json:"swarm_id,omitempty" doc:"Swarm ID"`
	TeamID    string `json:"team_id,omitempty" doc:"可选团队 ID（与 session_id 组合定位）"`
	SessionID string `json:"session_id,omitempty" doc:"可选团队会话 ID"`
	Text      string `json:"text" required:"true" doc:"消息内容，支持 @成员 / @all / @#频道 / #序号"`
	Channel   string `json:"channel,omitempty" doc:"可选频道名，默认 main"`
}

type rpcSwarmKillReq struct {
	rpcScopeMeta
	SwarmID string `json:"swarm_id" required:"true" doc:"Swarm ID"`
	Name    string `json:"name" required:"true" doc:"要终止的成员名或分组名"`
}

type rpcSwarmModelReq struct {
	rpcScopeMeta
	SwarmID       string `json:"swarm_id" required:"true" doc:"Swarm ID"`
	Name          string `json:"name" required:"true" doc:"目标成员名或分组名"`
	ModelConfigID string `json:"model_config_id,omitempty" doc:"模型配置 ID"`
	Model         string `json:"model,omitempty" doc:"模型 ID"`
}

type rpcSwarmEndReq struct {
	rpcScopeMeta
	SwarmID string `json:"swarm_id" required:"true" doc:"Swarm ID"`
	Summary string `json:"summary,omitempty" doc:"结束说明"`
}

type rpcSwarmChannelReq struct {
	rpcScopeMeta
	SwarmID string `json:"swarm_id" required:"true" doc:"Swarm ID"`
	Action  string `json:"action" required:"true" enum:"list,create,archive" doc:"频道操作"`
	Name    string `json:"name,omitempty" doc:"频道名称"`
}

func (s *Server) registerSwarmRPCs(reg *rpcRegistry) {
	svc := s.svc

	rpcRegister(reg, s, rpcMetaInput{
		Method: "swarm.list", Group: "team", Scope: "invoke",
		SummaryZH: "列出多智能体协作实例", SummaryEN: "List Agent Swarms",
		Example: map[string]any{"team_id": "my-team"},
	}, func(ctx context.Context, _ string, req rpcSwarmListReq) (map[string]any, error) {
		items, err := svc.ListSwarms(ctx, req.TeamID, req.Limit)
		if err != nil {
			return nil, err
		}
		return map[string]any{"swarms": items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "swarm.get", Group: "team", Scope: "invoke",
		SummaryZH: "获取 Swarm 实时快照", SummaryEN: "Get Swarm live snapshot",
		DescZH:  "返回成员实时状态、消息板、提及关系边、频道、计划及待人类介入列表，支持 ETag 增量轮询。",
		DescEN:  "Returns live member states, board posts, mention graph edges, channels, plan, and open asks with ETag support.",
		Example: map[string]any{"team_id": "my-team", "session_id": "sess-1"},
	}, func(ctx context.Context, _ string, req rpcSwarmGetReq) (domain.SwarmSnapshot, error) {
		return svc.GetSwarmSnapshot(ctx, req.SwarmID, req.TeamID, req.SessionID, req.ETag)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "swarm.start", Group: "team", Scope: "invoke",
		SummaryZH: "启动或追问多智能体协作", SummaryEN: "Start or follow up an Agent Swarm",
		Example: map[string]any{"team_id": "my-team", "session_id": "sess-1", "goal": "并行调研并输出架构设计文档"},
	}, func(ctx context.Context, _ string, req rpcSwarmStartReq) (map[string]any, error) {
		return svc.StartSwarm(ctx, req.SwarmStartRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "swarm.post", Group: "team", Scope: "invoke",
		SummaryZH: "以用户身份向 Swarm 消息板发言", SummaryEN: "Post to Swarm board as user",
		Example: map[string]any{"swarm_id": "sw_abc1234567", "text": "@coordinator 请优先补充性能基准测试"},
	}, func(ctx context.Context, _ string, req rpcSwarmPostReq) (domain.SwarmPost, error) {
		if strings.TrimSpace(req.Text) == "" {
			return domain.SwarmPost{}, domain.ErrInvalidArgument
		}
		return svc.SwarmPost(ctx, domain.SwarmPostRequest{
			SwarmID: req.SwarmID, TeamID: req.TeamID, SessionID: req.SessionID,
			As: domain.SwarmYou, Text: req.Text, Channel: req.Channel,
		})
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "swarm.kill", Group: "team", Scope: "invoke",
		SummaryZH: "永久终止 Swarm 成员或分组", SummaryEN: "Kill a Swarm worker or group",
		Example: map[string]any{"swarm_id": "sw_abc1234567", "name": "parser"},
	}, func(ctx context.Context, _ string, req rpcSwarmKillReq) (map[string]any, error) {
		if strings.TrimSpace(req.SwarmID) == "" || strings.TrimSpace(req.Name) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.SwarmKill(ctx, domain.SwarmKillRequest{SwarmID: req.SwarmID, As: domain.SwarmYou, Name: req.Name})
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "swarm.model", Group: "team", Scope: "invoke",
		SummaryZH: "热切换 Swarm 成员模型", SummaryEN: "Switch a Swarm member model",
		Example: map[string]any{"swarm_id": "sw_abc1234567", "name": "parser", "model_config_id": "mc-pro"},
	}, func(ctx context.Context, _ string, req rpcSwarmModelReq) (map[string]any, error) {
		if strings.TrimSpace(req.SwarmID) == "" || strings.TrimSpace(req.Name) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.SwarmModel(ctx, domain.SwarmModelRequest{
			SwarmID: req.SwarmID, As: domain.SwarmYou, Name: req.Name,
			ModelConfigID: req.ModelConfigID, Model: req.Model,
		})
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "swarm.end", Group: "team", Scope: "invoke",
		SummaryZH: "手动结束 Swarm 协作", SummaryEN: "End an active Swarm",
		Example: map[string]any{"swarm_id": "sw_abc1234567"},
	}, func(ctx context.Context, _ string, req rpcSwarmEndReq) (*domain.Swarm, error) {
		if strings.TrimSpace(req.SwarmID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.SwarmEnd(ctx, req.SwarmID, req.Summary)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "swarm.channel", Group: "team", Scope: "invoke",
		SummaryZH: "管理 Swarm 频道", SummaryEN: "Manage Swarm board channels",
		Example: map[string]any{"swarm_id": "sw_abc1234567", "action": "create", "name": "backend"},
	}, func(ctx context.Context, _ string, req rpcSwarmChannelReq) (map[string]any, error) {
		if strings.TrimSpace(req.SwarmID) == "" {
			return nil, domain.ErrInvalidArgument
		}
		return svc.SwarmChannel(ctx, domain.SwarmChannelRequest{
			SwarmID: req.SwarmID, As: domain.SwarmYou, Action: req.Action, Name: req.Name,
		})
	})
}
