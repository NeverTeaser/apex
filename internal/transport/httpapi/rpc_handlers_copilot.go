package httpapi

import (
	"net/http"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type rpcCopilotChatReq struct {
	rpcScopeMeta
	domain.CopilotChatRequest
}

func (s *Server) registerCopilotRPCs(reg *rpcRegistry) {
	svc := s.svc
	rpcRegisterStream(reg, s, rpcMetaInput{
		Method: "copilot.chat", Group: "copilot", Scope: "invoke",
		SummaryZH: "流式调用内置平台助手", SummaryEN: "Stream chat with built-in platform copilot",
		DescZH:  "在当前租户权限边界内运行无状态控制面助手，支持调用链路诊断与生成智能体创建方案。",
		DescEN:  "Runs the stateless control-plane assistant within the active tenant boundary for trace diagnosis and guided agent creation.",
		Example: map[string]any{"mode": "trace_analysis", "context": map[string]any{"run_id": "req-123456"}, "messages": []map[string]any{{"role": "user", "content": "分析这次调用为什么慢"}}},
	}, func(w http.ResponseWriter, r *http.Request, ns string, req rpcCopilotChatReq) {
		ctx := r.Context()
		if err := svc.RequireTenantAccess(ctx, ns, "caller"); err != nil {
			writeRPCDomainError(w, err)
			return
		}
		if len(req.Messages) == 0 {
			writeRPCError(w, http.StatusBadRequest, "invalid_argument", "messages is required")
			return
		}
		flusher, ok := initSSE(w)
		if !ok {
			writeRPCError(w, http.StatusInternalServerError, "internal", "streaming unsupported")
			return
		}

		var sentTerminal bool
		emit := func(ev protocol.BridgeEvent) {
			if ev.Type == protocol.EventDone || ev.Type == protocol.EventError {
				sentTerminal = true
			}
			sendSSE(w, flusher, ev.Type, ev)
		}

		if err := svc.RunCopilotStream(ctx, ns, req.CopilotChatRequest, emit); err != nil {
			if !sentTerminal && ctx.Err() == nil {
				sendSSE(w, flusher, protocol.EventError, protocol.BridgeEvent{
					Type:      protocol.EventError,
					Error:     err.Error(),
					Timestamp: time.Now().UTC(),
				})
			}
			return
		}
		if !sentTerminal {
			sendSSE(w, flusher, protocol.EventDone, protocol.BridgeEvent{
				Type:      protocol.EventDone,
				Timestamp: time.Now().UTC(),
			})
		}
	})
}
