package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/pkg/a2a"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const maxApexHop = 3

func extractA2APathTenant(p string) string {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(p, "/a2a/"), "/")
	if parts := strings.Split(trimmed, "/"); (len(parts) == 4 && parts[2] == ".well-known" && parts[3] == "agent-card.json") || (len(parts) == 2 && parts[1] != ".well-known") {
		return parts[0]
	}
	return ""
}
func (s *Server) a2aTenantOf(r *http.Request) string {
	if t := strings.TrimSpace(r.PathValue("tenant")); t != "" {
		return t
	}
	if t := s.atespaceOf(r); t != "" {
		return t
	}
	return s.svc.Config().DefaultAtespace
}
func (s *Server) externalBaseURL(r *http.Request) string {
	scheme := "http"
	if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto != "" {
		scheme = strings.Split(proto, ",")[0]
	} else if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if fh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fh != "" {
		host = strings.TrimSpace(strings.Split(fh, ",")[0])
	}
	prefix := strings.TrimRight(strings.TrimSpace(r.Header.Get("X-Forwarded-Prefix")), "/")
	if prefix == "" {
		prefix = pathPrefixFrom(r.Context())
	}
	return fmt.Sprintf("%s://%s%s", scheme, host, prefix)
}
func writeJSONRPCResult(w http.ResponseWriter, id, result any) {
	w.Header().Set(a2a.HeaderVersion, a2a.ProtocolVersion)
	writeJSON(w, http.StatusOK, a2a.JSONRPCResponse{JSONRPC: "2.0", ID: id, Result: result})
}
func writeJSONRPCError(w http.ResponseWriter, httpStatus int, id any, code int, message string, data any) {
	w.Header().Set(a2a.HeaderVersion, a2a.ProtocolVersion)
	writeJSON(w, httpStatus, a2a.JSONRPCResponse{JSONRPC: "2.0", ID: id, Error: &a2a.JSONRPCError{Code: code, Message: message, Data: data}})
}
func writeA2ADomainError(w http.ResponseWriter, id any, err error) {
	switch {
	case errors.Is(err, domain.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, domain.ErrForbidden):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, domain.ErrNotFound):
		writeJSONRPCError(w, http.StatusOK, id, a2a.CodeTaskNotFound, "TaskNotFoundError: "+err.Error(), nil)
	case errors.Is(err, domain.ErrConflict):
		writeJSONRPCError(w, http.StatusOK, id, a2a.CodeTaskNotCancelable, "TaskNotCancelableError: "+err.Error(), nil)
	case errors.Is(err, domain.ErrInvalidArgument):
		writeJSONRPCError(w, http.StatusOK, id, a2a.CodeInvalidParams, err.Error(), nil)
	default:
		writeJSONRPCError(w, http.StatusOK, id, a2a.CodeInternalError, err.Error(), nil)
	}
}
func decodeRPCParams[T any](w http.ResponseWriter, id any, raw json.RawMessage, name string) (T, bool) {
	var p T
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			writeJSONRPCError(w, http.StatusOK, id, a2a.CodeInvalidParams, "Invalid "+name+" params: "+err.Error(), nil)
			return p, false
		}
	}
	return p, true
}
func handleRPC[Req, Res any](w http.ResponseWriter, rpc a2a.JSONRPCRequest, name string, fn func(Req) (Res, error)) {
	if p, ok := decodeRPCParams[Req](w, rpc.ID, rpc.Params, name); ok {
		if res, err := fn(p); err != nil {
			writeA2ADomainError(w, rpc.ID, err)
		} else {
			writeJSONRPCResult(w, rpc.ID, res)
		}
	}
}

func (s *Server) handleA2AAgentCard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(a2a.HeaderVersion, a2a.ProtocolVersion)
	card, err := s.svc.BuildA2AAgentCard(r.Context(), s.externalBaseURL(r), s.a2aTenantOf(r), strings.TrimSpace(r.PathValue("slug")))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, card)
}

func (s *Server) handleA2ARPC(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(a2a.HeaderVersion, a2a.ProtocolVersion)
	tenant, slug := s.a2aTenantOf(r), strings.TrimSpace(r.PathValue("slug"))
	if hop, err := strconv.Atoi(strings.TrimSpace(r.Header.Get(a2a.HeaderHop))); err == nil && hop >= maxApexHop {
		writeJSONRPCError(w, http.StatusOK, nil, a2a.CodeInternalError, fmt.Sprintf("cross-instance hop limit exceeded (%d >= %d)", hop, maxApexHop), nil)
		return
	}
	var rpcReq a2a.JSONRPCRequest
	if err := decodeJSON(r, &rpcReq); err != nil {
		writeJSONRPCError(w, http.StatusOK, nil, a2a.CodeParseError, "Parse error: "+err.Error(), nil)
		return
	}
	if rpcReq.JSONRPC != "2.0" || strings.TrimSpace(rpcReq.Method) == "" {
		writeJSONRPCError(w, http.StatusOK, rpcReq.ID, a2a.CodeInvalidRequest, "Invalid JSON-RPC 2.0 request", nil)
		return
	}
	if err := s.svc.CheckTaskAccess(r.Context(), tenant, slug); err != nil {
		writeA2ADomainError(w, rpcReq.ID, err)
		return
	}
	baseURL := s.externalBaseURL(r)
	switch rpcReq.Method {
	case a2a.MethodSendMessage:
		handleRPC(w, rpcReq, "SendMessage", func(p a2a.SendMessageRequest) (*a2a.SendMessageResponse, error) {
			return s.svc.A2ASendMessage(r.Context(), baseURL, tenant, slug, p)
		})
	case a2a.MethodSendStreamingMessage:
		if p, ok := decodeRPCParams[a2a.SendMessageRequest](w, rpcReq.ID, rpcReq.Params, "SendStreamingMessage"); ok {
			s.handleA2ASendStreamingMessage(w, r, rpcReq.ID, baseURL, tenant, slug, p)
		}
	case a2a.MethodGetTask:
		handleRPC(w, rpcReq, "GetTask", func(p a2a.GetTaskRequest) (*a2a.Task, error) {
			return s.svc.A2AGetTask(r.Context(), baseURL, tenant, slug, p)
		})
	case a2a.MethodSubscribeToTask:
		if p, ok := decodeRPCParams[a2a.SubscribeToTaskRequest](w, rpcReq.ID, rpcReq.Params, "SubscribeToTask"); ok {
			s.handleA2ASubscribeToTask(w, r, rpcReq.ID, baseURL, tenant, slug, p)
		}
	case a2a.MethodCancelTask:
		handleRPC(w, rpcReq, "CancelTask", func(p a2a.CancelTaskRequest) (*a2a.Task, error) {
			return s.svc.A2ACancelTask(r.Context(), baseURL, tenant, slug, p)
		})
	default:
		writeJSONRPCError(w, http.StatusOK, rpcReq.ID, a2a.CodeMethodNotFound, "Method not found: "+rpcReq.Method, nil)
	}
}

func sendA2AFrame(w http.ResponseWriter, flusher http.Flusher, rpcID any, seq int, sr *a2a.StreamResponse) {
	if sr == nil {
		return
	}
	b, _ := json.Marshal(a2a.JSONRPCResponse{JSONRPC: "2.0", ID: rpcID, Result: sr})
	if seq > 0 {
		fmt.Fprintf(w, "id: %d\ndata: %s\n\n", seq, b)
	} else {
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	flusher.Flush()
}

func (s *Server) handleA2ASendStreamingMessage(w http.ResponseWriter, r *http.Request, rpcID any, baseURL, tenant, slug string, params a2a.SendMessageRequest) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONRPCError(w, http.StatusOK, rpcID, a2a.CodeInternalError, "streaming unsupported", nil)
		return
	}
	started := time.Now()
	sess, err := s.svc.A2AStartStream(r.Context(), tenant, slug, params, nil)
	if err != nil {
		writeA2ADomainError(w, rpcID, err)
		return
	}
	defer sess.Cleanup()

	w.Header().Set(a2a.HeaderVersion, a2a.ProtocolVersion)
	initSSE(w)
	sendA2AFrame(w, flusher, rpcID, 0, &a2a.StreamResponse{Task: &a2a.Task{ID: sess.RunID, ContextID: sess.ContextID, Status: a2a.TaskStatus{State: a2a.TaskStateWorking, Timestamp: started.UTC().Format(time.RFC3339)}, Metadata: map[string]any{"tenant": tenant, "agent": slug}}})

	var tb *service.TurnBuilder
	if !s.svc.HasMetadataStore() {
		tb = service.NewTurnBuilder("Agent")
	}
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev := <-sess.Events:
			if tb != nil {
				tb.Apply(ev)
			}
			frame, terminal := service.A2AEventToStreamResponse(baseURL, sess.RunID, sess.ContextID, ev)
			sendA2AFrame(w, flusher, rpcID, 0, frame)
			if terminal {
				if tb != nil {
					s.svc.SaveTurnBackground(tenant, slug, sess.SessionID, sess.Prompt, started, tb.Build(time.Now().UTC()))
				}
				return
			}
		}
	}
}

func (s *Server) handleA2ASubscribeToTask(w http.ResponseWriter, r *http.Request, rpcID any, baseURL, tenant, slug string, params a2a.SubscribeToTaskRequest) {
	if strings.TrimSpace(params.ID) == "" {
		writeJSONRPCError(w, http.StatusOK, rpcID, a2a.CodeInvalidParams, "id is required", nil)
		return
	}
	task, err := s.svc.A2AGetTask(r.Context(), baseURL, tenant, slug, a2a.GetTaskRequest{ID: params.ID})
	if err != nil {
		writeA2ADomainError(w, rpcID, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONRPCError(w, http.StatusOK, rpcID, a2a.CodeInternalError, "streaming unsupported", nil)
		return
	}
	w.Header().Set(a2a.HeaderVersion, a2a.ProtocolVersion)
	initSSE(w)
	liveCh, unsub := s.svc.Hub().SubscribeRun(params.ID)
	defer unsub()

	sendA2AFrame(w, flusher, rpcID, 0, &a2a.StreamResponse{Task: task})
	if a2a.IsTerminalState(task.Status.State) {
		return
	}
	afterSeq := 0
	emitRec := func(rec domain.RunEventRecord) bool {
		if rec.Seq > 0 && rec.Seq <= afterSeq {
			return false
		}
		afterSeq = max(afterSeq, rec.Seq)
		frame, terminal := service.A2AEventToStreamResponse(baseURL, task.ID, task.ContextID, rec.Event)
		sendA2AFrame(w, flusher, rpcID, rec.Seq, frame)
		return terminal || rec.EventType == protocol.EventDone || rec.EventType == protocol.EventError
	}
	flushPending := func() bool {
		if records, lerr := s.svc.ListRunEvents(r.Context(), params.ID, afterSeq); lerr == nil {
			for _, rec := range records {
				if emitRec(rec) {
					return true
				}
			}
		}
		// INV-37: Reap stale/orphaned runs so A2A SubscribeToTask never hangs indefinitely.
		s.svc.CheckStaleRun(r.Context(), params.ID)
		if cur, gerr := s.svc.A2AGetTask(r.Context(), baseURL, tenant, slug, a2a.GetTaskRequest{ID: params.ID}); gerr == nil && cur != nil && a2a.IsTerminalState(cur.Status.State) {
			sendA2AFrame(w, flusher, rpcID, 0, &a2a.StreamResponse{StatusUpdate: &a2a.TaskStatusUpdateEvent{TaskID: cur.ID, ContextID: cur.ContextID, Status: cur.Status}})
			return true
		}
		return false
	}
	if flushPending() {
		return
	}
	fallback := time.NewTicker(15 * time.Second)
	defer fallback.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case rec := <-liveCh:
			if emitRec(rec) {
				return
			}
		case <-fallback.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
			if flushPending() {
				return
			}
		}
	}
}
