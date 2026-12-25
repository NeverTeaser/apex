package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
)

type rpcTriggerUpsertReq struct {
	rpcScopeMeta
	domain.UpsertTriggerRequest
}

type rpcTriggerFireReq struct {
	rpcScopeMeta
	ID      string         `json:"id" required:"true" doc:"触发器 ID"`
	Event   string         `json:"event,omitempty" doc:"自定义触发事件名"`
	Payload map[string]any `json:"payload,omitempty" doc:"附加事件载荷"`
}

type rpcTriggerDeliveriesReq struct {
	rpcScopeMeta
	TriggerID string `json:"trigger_id,omitempty" doc:"按触发器 ID 筛选"`
	Limit     int    `json:"limit,omitempty" doc:"返回条数，默认 50"`
}

type rpcTriggerListResp struct {
	Triggers []domain.AgentTrigger `json:"triggers"`
}

type rpcTriggerDeliveriesResp struct {
	Deliveries []domain.TriggerDelivery `json:"deliveries"`
}

func (s *Server) registerTriggerRPCs(reg *rpcRegistry) {
	svc := s.svc

	rpcRegister(reg, s, rpcMetaInput{
		Method: "trigger.list", Group: "trigger", Scope: "manage",
		SummaryZH: "列出入站触发器", SummaryEN: "List inbound triggers",
		DescZH:  "查询当前租户下的定时 Cron、Webhook、Git 事件及 IM 渠道触发器。",
		DescEN:  "List Cron schedules, inbound webhooks, Git triggers, and IM channel triggers in the active tenant.",
		Example: map[string]any{},
	}, func(ctx context.Context, ns string, _ rpcScopeMeta) (rpcTriggerListResp, error) {
		items, err := svc.ListTriggers(ctx, ns)
		if err != nil {
			return rpcTriggerListResp{}, err
		}
		return rpcTriggerListResp{Triggers: items}, nil
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "trigger.upsert", Group: "trigger", Scope: "manage",
		SummaryZH: "创建或更新入站触发器", SummaryEN: "Create or update an inbound trigger",
		DescZH:  "配置定时任务、GitHub/GitLab Webhook 或飞书/Slack 渠道触发器并绑定目标 Agent 与运行环境。",
		DescEN:  "Configure a Cron schedule, GitHub/GitLab webhook, or Feishu/Slack trigger bound to a target Agent and optional workspace environment.",
		Example: map[string]any{"name": "每日巡检", "kind": "cron", "task_name": "my-agent", "cron_expr": "0 9 * * *", "timezone": "Asia/Shanghai", "prompt_template": "请执行每日巡检"},
	}, func(ctx context.Context, ns string, req rpcTriggerUpsertReq) (domain.AgentTrigger, error) {
		return svc.UpsertTrigger(ctx, ns, req.UpsertTriggerRequest)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "trigger.delete", Group: "trigger", Scope: "manage",
		SummaryZH: "删除入站触发器", SummaryEN: "Delete an inbound trigger",
		Example: map[string]any{"id": "trg-..."},
	}, func(ctx context.Context, ns string, req rpcIDReq) (rpcDeletedResp, error) {
		if strings.TrimSpace(req.ID) == "" {
			return rpcDeletedResp{}, domain.ErrInvalidArgument
		}
		deleted, err := svc.DeleteTrigger(ctx, ns, req.ID)
		return rpcDeletedResp{Deleted: deleted}, err
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "trigger.fire", Group: "trigger", Scope: "manage",
		SummaryZH: "手动立即触发一次任务", SummaryEN: "Manually fire a trigger once",
		Example: map[string]any{"id": "trg-...", "event": "manual.test"},
	}, func(ctx context.Context, ns string, req rpcTriggerFireReq) (domain.TriggerFireResult, error) {
		if strings.TrimSpace(req.ID) == "" {
			return domain.TriggerFireResult{}, domain.ErrInvalidArgument
		}
		return svc.FireTriggerManual(ctx, ns, req.ID, req.Event, req.Payload)
	})

	rpcRegister(reg, s, rpcMetaInput{
		Method: "trigger.deliveries", Group: "trigger", Scope: "manage",
		SummaryZH: "查询触发器执行投递记录", SummaryEN: "List trigger execution deliveries",
		Example: map[string]any{"limit": 30},
	}, func(ctx context.Context, ns string, req rpcTriggerDeliveriesReq) (rpcTriggerDeliveriesResp, error) {
		items, err := svc.ListTriggerDeliveries(ctx, ns, req.TriggerID, req.Limit)
		if err != nil {
			return rpcTriggerDeliveriesResp{}, err
		}
		return rpcTriggerDeliveriesResp{Deliveries: items}, nil
	})
}

func (s *Server) handleInboundHook(w http.ResponseWriter, r *http.Request) {
	triggerID := strings.TrimSpace(r.PathValue("id"))
	if triggerID == "" {
		writeError(w, http.StatusBadRequest, "trigger id is required")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "webhook payload exceeds 2 MiB limit")
			return
		}
		writeError(w, http.StatusBadRequest, "failed to read webhook body")
		return
	}
	out, herr := s.svc.HandleInboundHook(r.Context(), triggerID, r.Header, body)
	if herr != nil {
		writeDomainError(w, herr)
		return
	}
	if len(out.Challenge) > 0 {
		writeJSON(w, http.StatusOK, out.Challenge)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
