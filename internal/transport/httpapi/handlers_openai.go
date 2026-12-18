package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	openAIChatMessage struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	openAIChatRequest struct {
		Model          string              `json:"model"`
		Messages       []openAIChatMessage `json:"messages"`
		Stream         bool                `json:"stream,omitempty"`
		User           string              `json:"user,omitempty"`
		SessionID      string              `json:"session_id,omitempty"`
		TimeoutSeconds int                 `json:"timeout_seconds,omitempty"`
		Metadata       map[string]any      `json:"metadata,omitempty"`
	}
	openAIModelEntry struct {
		ID       string `json:"id"`
		Object   string `json:"object"`
		Created  int64  `json:"created"`
		OwnedBy  string `json:"owned_by"`
		ApexKind string `json:"apex_kind,omitempty"`
		Name     string `json:"name,omitempty"`
	}
)

func extractOpenAIMessageText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var sb strings.Builder
		for _, p := range parts {
			if strings.TrimSpace(p.Text) != "" {
				if sb.Len() > 0 {
					sb.WriteByte('\n')
				}
				sb.WriteString(p.Text)
			}
		}
		return sb.String()
	}
	return trimmed
}

func buildPromptFromOpenAIMessages(msgs []openAIChatMessage, statefulSession bool) string {
	type parsedMsg struct{ role, text string }
	var cleaned []parsedMsg
	for _, m := range msgs {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		text := strings.TrimSpace(extractOpenAIMessageText(m.Content))
		if text != "" {
			cleaned = append(cleaned, parsedMsg{role: role, text: text})
		}
	}
	if len(cleaned) == 0 {
		return ""
	}
	if statefulSession {
		for i := len(cleaned) - 1; i >= 0; i-- {
			if cleaned[i].role == "user" {
				return cleaned[i].text
			}
		}
		return cleaned[len(cleaned)-1].text
	}
	if len(cleaned) == 1 {
		return cleaned[0].text
	}
	// Stateless OpenAI client passing multi-turn messages[]: preserve context clearly.
	var sb strings.Builder
	for i, m := range cleaned {
		if i > 0 {
			sb.WriteString("\n\n")
		}
		switch m.role {
		case "system", "developer":
			sb.WriteString("[System]: ")
		case "assistant":
			sb.WriteString("[Assistant]: ")
		default:
			sb.WriteString("[User]: ")
		}
		sb.WriteString(m.text)
	}
	return sb.String()
}

func (s *Server) handleOpenAIListModels(w http.ResponseWriter, r *http.Request) {
	ns := s.atespaceOf(r)
	data := make([]openAIModelEntry, 0, 16)

	if agents, err := s.svc.ListSmartAgents(r.Context(), ns); err == nil {
		for _, a := range agents {
			created := a.CreatedAt.Unix()
			if created <= 0 {
				created = time.Now().UTC().Unix()
			}
			data = append(data, openAIModelEntry{
				ID:       "apex/" + a.ID,
				Object:   "model",
				Created:  created,
				OwnedBy:  "apex",
				ApexKind: "smart_agent",
				Name:     a.Name,
			})
		}
	}
	if resp, err := s.svc.ListTasks(r.Context(), ns); err == nil {
		if items, ok := resp["tasks"].([]any); ok {
			nowUnix := time.Now().UTC().Unix()
			for _, it := range items {
				m, _ := it.(map[string]any)
				meta, _ := m["metadata"].(map[string]any)
				name, _ := meta["name"].(string)
				if name != "" {
					data = append(data, openAIModelEntry{
						ID:       "task:" + name,
						Object:   "model",
						Created:  nowUnix,
						OwnedBy:  "apex",
						ApexKind: "task",
						Name:     name,
					})
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (s *Server) resolveOpenAITarget(ctx context.Context, rawModel string) (isSmartAgent bool, targetID string) {
	m := strings.TrimSpace(rawModel)
	if name, ok := strings.CutPrefix(m, "task:"); ok {
		return false, strings.TrimSpace(name)
	}
	cand := strings.TrimPrefix(m, "apex/")
	cand = strings.TrimSpace(cand)
	if cand == "" {
		return false, ""
	}
	if s.svc.HasMetadataStore() {
		if sa, err := s.svc.GetSmartAgent(ctx, cand); err == nil && sa != nil {
			return true, sa.ID
		} else if err != nil && !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrUnavailable) {
			// If explicitly prefixed with apex/, treat as Smart Agent so RBAC errors surface.
			if strings.HasPrefix(m, "apex/") {
				return true, cand
			}
		}
	}
	return false, cand
}

func writeOpenAISSEChunk(w http.ResponseWriter, flusher http.Flusher, payload any) {
	b, _ := json.Marshal(payload)
	fmt.Fprintf(w, "data: %s\n\n", b)
	flusher.Flush()
}

func (s *Server) handleOpenAIChatCompletions(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeBody[openAIChatRequest](w, r)
	if !ok {
		return
	}
	modelName := strings.TrimSpace(req.Model)
	if modelName == "" {
		writeError(w, http.StatusBadRequest, "model is required (e.g. apex/<agent-id> or task:<task-name>)")
		return
	}

	ctx := r.Context()
	// Map OpenAI standard `user` field to end-user isolation for API-Key backend callers (when header unset).
	if eu := strings.TrimSpace(req.User); eu != "" && domain.EndUserIDFrom(ctx) == "" {
		if p, hasP := domain.AuthPrincipalFrom(ctx); hasP && p.AuthType == "api_key" {
			if normEU, err := domain.NormalizeEndUserID(eu); err == nil && normEU != "" {
				ctx = domain.WithEndUserID(ctx, normEU)
			}
		}
	}

	explicitSID := strings.TrimSpace(req.SessionID)
	if explicitSID == "" {
		explicitSID = strings.TrimSpace(r.Header.Get("X-Session-Id"))
	}
	if explicitSID == "" && req.Metadata != nil {
		if ms, ok := req.Metadata["session_id"].(string); ok {
			explicitSID = strings.TrimSpace(ms)
		}
	}
	stateful := explicitSID != ""
	prompt := buildPromptFromOpenAIMessages(req.Messages, stateful)
	if prompt == "" {
		writeError(w, http.StatusBadRequest, "messages must contain at least one non-empty message")
		return
	}
	sessionID := explicitSID
	if sessionID == "" {
		sessionID = "oai-" + strings.TrimPrefix(service.NewReqID(), "req-")[:8]
	}

	isSA, targetID := s.resolveOpenAITarget(ctx, modelName)
	if targetID == "" {
		writeError(w, http.StatusBadRequest, "invalid model identifier")
		return
	}
	ns := s.atespaceOf(r)
	if ns == "" {
		ns = s.svc.Config().DefaultAtespace
	}

	if !req.Stream {
		s.handleOpenAINonStreaming(ctx, w, ns, modelName, isSA, targetID, sessionID, prompt, req.TimeoutSeconds)
		return
	}
	s.handleOpenAIStreaming(ctx, w, r, ns, modelName, isSA, targetID, sessionID, prompt)
}

func (s *Server) handleOpenAINonStreaming(ctx context.Context, w http.ResponseWriter, ns, modelName string, isSA bool, targetID, sessionID, prompt string, timeoutSec int) {
	invReq := domain.InvokeRequest{Message: prompt, SessionID: sessionID, TimeoutSeconds: timeoutSec}
	var runID, traceID, outSID, content string
	var inTok, outTok int64
	if isSA {
		res, err := s.svc.InvokeSmartAgent(ctx, targetID, invReq)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		runID, traceID, outSID, content, inTok, outTok = res.RunID, res.TraceID, res.SessionID, res.Content, res.InputTokens, res.OutputTokens
	} else {
		res, err := s.svc.InvokeTask(ctx, ns, targetID, invReq)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		runID, traceID, outSID, content, inTok, outTok = res.RunID, res.TraceID, res.SessionID, res.Content, res.InputTokens, res.OutputTokens
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      "chatcmpl-" + runID,
		"object":  "chat.completion",
		"created": time.Now().UTC().Unix(),
		"model":   modelName,
		"choices": []map[string]any{
			{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": content},
				"finish_reason": "stop",
			},
		},
		"usage": map[string]any{
			"prompt_tokens":     inTok,
			"completion_tokens": outTok,
			"total_tokens":      inTok + outTok,
		},
		"apex": map[string]any{
			"run_id":     runID,
			"trace_id":   traceID,
			"session_id": outSID,
		},
	})
}

func (s *Server) handleOpenAIStreaming(ctx context.Context, w http.ResponseWriter, r *http.Request, ns, modelName string, isSA bool, targetID, sessionID, prompt string) {
	var (
		execCtx   = ctx
		taskNS    = ns
		taskName  = targetID
		mappedSID string
		startOpts service.StartRunOptions
		downlink  protocol.DownlinkMessage
	)
	if isSA {
		prep, err := s.svc.PrepareSmartAgentChat(ctx, targetID, sessionID, "")
		if err != nil {
			writeDomainError(w, err)
			return
		}
		sa := prep.SmartAgent
		execCtx, taskNS, taskName, mappedSID = prep.ExecCtx, sa.Atespace, sa.TargetTask, prep.MappedSessionID
		startOpts = service.StartRunOptions{
			Atespace: sa.Atespace, TaskName: sa.TargetTask, SmartAgentID: sa.ID, SmartAgentName: sa.Name,
			SessionID: mappedSID, Prompt: prompt, Source: domain.RunSourceOpenAI, Model: prep.Model, ModelConfigID: sa.ModelConfigID,
		}
		downlink = protocol.DownlinkMessage{
			Type: protocol.DownlinkUserMsg, ProfileID: sa.ID, ConfigVersion: sa.ConfigVersion,
			SessionID: mappedSID, Content: prompt, Model: prep.Model,
		}
	} else {
		if err := s.svc.CheckTaskAccess(ctx, ns, targetID); err != nil {
			writeDomainError(w, err)
			return
		}
		_, sid, err := service.MapEndUserSessionID(ctx, sessionID)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		mappedSID = sid
		startOpts = service.StartRunOptions{
			Atespace: ns, TaskName: targetID, SessionID: mappedSID, Prompt: prompt, Source: domain.RunSourceOpenAI,
		}
		downlink = protocol.DownlinkMessage{
			Type: protocol.DownlinkUserMsg, SessionID: mappedSID, Content: prompt,
		}
	}

	if err := s.svc.CheckRunQuota(execCtx, taskNS); err != nil {
		writeDomainError(w, err)
		return
	}
	if err := s.svc.EnsureBridgeOnline(execCtx, taskNS, taskName, mappedSID, true, nil); err != nil {
		writeDomainError(w, err)
		return
	}

	reqID := service.NewReqID()
	startOpts.RunID = reqID
	s.svc.EnrichDownlinkForSession(execCtx, taskNS, taskName, mappedSID, &downlink)
	traceID := s.svc.StartRunWithOptions(execCtx, startOpts)
	downlink.ReqID, downlink.TraceID = reqID, traceID

	evCh, cleanup, err := s.svc.OpenRunRequest(execCtx, taskNS, taskName, downlink)
	if err != nil {
		s.svc.FailOrphanedRun(execCtx, reqID, err.Error())
		writeDomainError(w, err)
		return
	}
	defer cleanup()

	w.Header().Set("X-Apex-Run-Id", reqID)
	w.Header().Set("X-Apex-Trace-Id", traceID)
	flusher, ok := initSSE(w)
	if !ok {
		return
	}

	cmplID := "chatcmpl-" + reqID
	created := time.Now().UTC().Unix()
	makeChunk := func(delta map[string]any, finishReason any) map[string]any {
		return map[string]any{
			"id":      cmplID,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   modelName,
			"choices": []map[string]any{
				{"index": 0, "delta": delta, "finish_reason": finishReason},
			},
		}
	}
	writeOpenAISSEChunk(w, flusher, makeChunk(map[string]any{"role": "assistant", "content": ""}, nil))

	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev := <-evCh:
			switch ev.Type {
			case protocol.EventThinking:
				if ev.Content != "" {
					writeOpenAISSEChunk(w, flusher, makeChunk(map[string]any{"reasoning_content": ev.Content}, nil))
				}
			case protocol.EventDelta:
				if ev.Content != "" {
					writeOpenAISSEChunk(w, flusher, makeChunk(map[string]any{"content": ev.Content}, nil))
				}
			case protocol.EventDone:
				writeOpenAISSEChunk(w, flusher, makeChunk(map[string]any{}, "stop"))
				fmt.Fprint(w, "data: [DONE]\n\n")
				flusher.Flush()
				return
			case protocol.EventError:
				if ev.Error != "" {
					writeOpenAISSEChunk(w, flusher, makeChunk(map[string]any{"content": "\n\n[Error]: " + ev.Error}, nil))
				}
				writeOpenAISSEChunk(w, flusher, makeChunk(map[string]any{}, "stop"))
				fmt.Fprint(w, "data: [DONE]\n\n")
				flusher.Flush()
				return
			}
		}
	}
}
