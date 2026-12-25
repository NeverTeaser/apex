package httpapi

import (
	"cmp"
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
	openAIStreamOptions struct {
		IncludeUsage bool `json:"include_usage,omitempty"`
	}
	openAIReasoningOption struct {
		Effort string `json:"effort,omitempty"`
	}
	openAIChatRequest struct {
		Model           string                   `json:"model"`
		Messages        []openAIChatMessage      `json:"messages"`
		Stream          bool                     `json:"stream,omitempty"`
		StreamOptions   *openAIStreamOptions     `json:"stream_options,omitempty"`
		ReasoningEffort string                   `json:"reasoning_effort,omitempty"`
		Reasoning       *openAIReasoningOption   `json:"reasoning,omitempty"`
		ResponseFormat  *protocol.ResponseFormat `json:"response_format,omitempty"`
		User            string                   `json:"user,omitempty"`
		SessionID       string                   `json:"session_id,omitempty"`
		TimeoutSeconds  int                      `json:"timeout_seconds,omitempty"`
		Metadata        map[string]any           `json:"metadata,omitempty"`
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

func extractOpenAIMessageParts(raw json.RawMessage) (string, []protocol.Attachment) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "", nil
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain, nil
	}
	var parts []struct {
		Type     string          `json:"type"`
		Text     string          `json:"text"`
		ImageURL json.RawMessage `json:"image_url"`
		File     *struct {
			Filename    string `json:"filename"`
			FileData    string `json:"file_data"`
			FileURL     string `json:"file_url"`
			ArtifactKey string `json:"artifact_key"`
			MimeType    string `json:"mime_type"`
		} `json:"file"`
		FileData    string `json:"file_data"`
		FileURL     string `json:"file_url"`
		Filename    string `json:"filename"`
		ArtifactKey string `json:"artifact_key"`
		MimeType    string `json:"mime_type"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var sb strings.Builder
		var atts []protocol.Attachment
		extractURL := func(rawVal json.RawMessage) string {
			var s string
			if json.Unmarshal(rawVal, &s) == nil {
				return strings.TrimSpace(s)
			}
			var obj struct {
				URL string `json:"url"`
			}
			if json.Unmarshal(rawVal, &obj) == nil {
				return strings.TrimSpace(obj.URL)
			}
			return ""
		}
		for _, p := range parts {
			switch strings.ToLower(strings.TrimSpace(p.Type)) {
			case "image_url", "input_image":
				if u := extractURL(p.ImageURL); u != "" {
					atts = append(atts, protocol.Attachment{URL: u, MimeType: strings.TrimSpace(p.MimeType), Filename: strings.TrimSpace(p.Filename)})
				}
			case "file", "input_file":
				fData, fURL, fName, aKey, mType := strings.TrimSpace(p.FileData), strings.TrimSpace(p.FileURL), strings.TrimSpace(p.Filename), strings.TrimSpace(p.ArtifactKey), strings.TrimSpace(p.MimeType)
				if p.File != nil {
					fData = cmp.Or(strings.TrimSpace(p.File.FileData), fData)
					fURL = cmp.Or(strings.TrimSpace(p.File.FileURL), fURL)
					fName = cmp.Or(strings.TrimSpace(p.File.Filename), fName)
					aKey = cmp.Or(strings.TrimSpace(p.File.ArtifactKey), aKey)
					mType = cmp.Or(strings.TrimSpace(p.File.MimeType), mType)
				}
				if aKey != "" || fData != "" || fURL != "" {
					atts = append(atts, protocol.Attachment{ArtifactKey: aKey, DataBase64: fData, URL: fURL, Filename: fName, MimeType: mType})
				}
			case "artifact":
				if k := strings.TrimSpace(p.ArtifactKey); k != "" {
					atts = append(atts, protocol.Attachment{ArtifactKey: k, Filename: strings.TrimSpace(p.Filename), MimeType: strings.TrimSpace(p.MimeType)})
				}
			default:
				if strings.TrimSpace(p.Text) != "" {
					if sb.Len() > 0 {
						sb.WriteByte('\n')
					}
					sb.WriteString(p.Text)
				}
			}
		}
		return sb.String(), atts
	}
	return trimmed, nil
}

func buildTurnFromOpenAIMessages(msgs []openAIChatMessage, statefulSession bool) (string, []protocol.Attachment) {
	type parsedMsg struct {
		role, text string
		atts       []protocol.Attachment
	}
	var cleaned []parsedMsg
	for _, m := range msgs {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		text, atts := extractOpenAIMessageParts(m.Content)
		text = strings.TrimSpace(text)
		if text != "" || len(atts) > 0 {
			cleaned = append(cleaned, parsedMsg{role: role, text: text, atts: atts})
		}
	}
	if len(cleaned) == 0 {
		return "", nil
	}
	if statefulSession {
		for i := len(cleaned) - 1; i >= 0; i-- {
			if cleaned[i].role == "user" {
				return cleaned[i].text, cleaned[i].atts
			}
		}
		last := cleaned[len(cleaned)-1]
		return last.text, last.atts
	}
	if len(cleaned) == 1 {
		return cleaned[0].text, cleaned[0].atts
	}
	var lastAtts []protocol.Attachment
	for i := len(cleaned) - 1; i >= 0; i-- {
		if cleaned[i].role == "user" && len(cleaned[i].atts) > 0 {
			lastAtts = cleaned[i].atts
			break
		}
	}
	var sb strings.Builder
	for _, m := range cleaned {
		if m.text == "" {
			continue
		}
		if sb.Len() > 0 {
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
	return sb.String(), lastAtts
}

func (s *Server) handleOpenAIListModels(w http.ResponseWriter, r *http.Request) {
	ns := s.atespaceOf(r)
	data := make([]openAIModelEntry, 0, 16)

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

func resolveOpenAITarget(rawModel string) string {
	m := strings.TrimSpace(rawModel)
	if name, ok := strings.CutPrefix(m, "task:"); ok {
		return strings.TrimSpace(name)
	}
	return strings.TrimSpace(strings.TrimPrefix(m, "apex/"))
}

func writeOpenAIError(w http.ResponseWriter, status int, errType, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    errType,
			"code":    code,
		},
	})
}

func writeOpenAIDomainError(w http.ResponseWriter, err error) {
	status, code := rpcErrorCodeAndStatus(err)
	errType := "invalid_request_error"
	switch {
	case status == http.StatusUnauthorized:
		errType = "authentication_error"
	case status == http.StatusForbidden:
		errType = "permission_error"
	case status == http.StatusTooManyRequests:
		errType = "rate_limit_error"
	case status >= 500:
		errType = "server_error"
	}
	writeOpenAIError(w, status, errType, code, err.Error())
}

func writeOpenAISSEChunk(w http.ResponseWriter, flusher http.Flusher, payload any) {
	b, _ := json.Marshal(payload)
	fmt.Fprintf(w, "data: %s\n\n", b)
	flusher.Flush()
}

func (s *Server) handleOpenAIChatCompletions(w http.ResponseWriter, r *http.Request) {
	var req openAIChatRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024*1024)).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeOpenAIError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "payload_too_large", "request body exceeds limit")
			return
		}
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_json", "invalid JSON: "+err.Error())
		return
	}
	modelName := strings.TrimSpace(req.Model)
	if modelName == "" {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "missing_model", "model is required (e.g. apex/<agent-id> or task:<task-name>)")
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
	prompt, atts := buildTurnFromOpenAIMessages(req.Messages, stateful)
	if prompt == "" && len(atts) == 0 {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "empty_messages", "messages must contain at least one non-empty message")
		return
	}
	if err := service.ValidateResponseFormat(req.ResponseFormat); err != nil {
		writeOpenAIDomainError(w, err)
		return
	}
	sessionID := explicitSID
	if sessionID == "" {
		sessionID = "oai-" + strings.TrimPrefix(service.NewReqID(), "req-")[:8]
	}

	targetID := resolveOpenAITarget(modelName)
	if targetID == "" {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_model", "invalid model identifier")
		return
	}
	ns := s.atespaceOf(r)
	if ns == "" {
		ns = s.svc.Config().DefaultAtespace
	}

	rawEffort := strings.TrimSpace(req.ReasoningEffort)
	if rawEffort == "" && req.Reasoning != nil {
		rawEffort = strings.TrimSpace(req.Reasoning.Effort)
	}
	effort, effErr := service.NormalizeReasoningEffort(rawEffort)
	if effErr != nil {
		writeOpenAIDomainError(w, effErr)
		return
	}

	if !req.Stream {
		s.handleOpenAINonStreaming(ctx, w, ns, modelName, targetID, sessionID, prompt, effort, req.TimeoutSeconds, atts, req.ResponseFormat)
		return
	}
	includeUsage := req.StreamOptions != nil && req.StreamOptions.IncludeUsage
	s.handleOpenAIStreaming(ctx, w, r, ns, modelName, targetID, sessionID, prompt, effort, includeUsage, atts, req.ResponseFormat)
}

func (s *Server) handleOpenAINonStreaming(ctx context.Context, w http.ResponseWriter, ns, modelName, targetID, sessionID, prompt, effort string, timeoutSec int, atts []protocol.Attachment, rf *protocol.ResponseFormat) {
	invReq := domain.InvokeRequest{Message: prompt, SessionID: sessionID, ReasoningEffort: effort, TimeoutSeconds: timeoutSec, Attachments: atts, ResponseFormat: rf}
	res, err := s.svc.InvokeTaskWithSource(ctx, ns, targetID, domain.RunSourceOpenAI, invReq)
	if err != nil {
		writeOpenAIDomainError(w, err)
		return
	}
	runID, traceID, outSID, content, stepSummary, inTok, outTok, stepCount := res.RunID, res.TraceID, res.SessionID, res.Content, res.StepSummary, res.InputTokens, res.OutputTokens, res.StepCount
	apexExt := map[string]any{
		"run_id":     runID,
		"trace_id":   traceID,
		"session_id": outSID,
	}
	if stepSummary != "" {
		apexExt["step_summary"] = stepSummary
	}
	if stepCount > 0 {
		apexExt["step_count"] = stepCount
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      "chatcmpl-" + runID,
		"object":  "chat.completion",
		"created": time.Now().UTC().Unix(),
		"model":   cmp.Or(modelName, targetID),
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
		"apex": apexExt,
	})
}
