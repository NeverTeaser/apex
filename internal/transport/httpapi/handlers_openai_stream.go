package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func buildOpenAIProgressExt(ev protocol.BridgeEvent) map[string]any {
	ext := map[string]any{"event": ev.Type}
	if ev.Phase != "" {
		ext["phase"] = ev.Phase
	}
	if ev.Step > 0 {
		ext["step"] = ev.Step
	}
	if ev.Summary != "" {
		ext["summary"] = ev.Summary
	} else if ev.Type == protocol.EventStatus && ev.Content != "" {
		ext["summary"] = ev.Content
	}
	if ev.Tool != "" {
		ext["tool"] = ev.Tool
	}
	if ev.ToolCallID != "" {
		ext["tool_call_id"] = ev.ToolCallID
	}
	if ev.MessageID != "" {
		ext["message_id"] = ev.MessageID
	}
	if ev.MessageKind != "" {
		ext["message_kind"] = ev.MessageKind
	}
	if ev.DurationMs > 0 {
		ext["duration_ms"] = ev.DurationMs
	}
	if ev.ExitCode != nil {
		ext["exit_code"] = *ev.ExitCode
	}
	if ev.ApprovalID != "" {
		ext["approval_id"] = ev.ApprovalID
	}
	if ev.Artifact != nil {
		ext["artifact"] = ev.Artifact
	}
	return ext
}

func (s *Server) handleOpenAIStreaming(ctx context.Context, w http.ResponseWriter, r *http.Request, ns, modelName, targetID, sessionID, prompt, effort string, includeUsage bool, atts []protocol.Attachment, rf *protocol.ResponseFormat) {
	if err := s.svc.CheckTaskAccess(ctx, ns, targetID); err != nil {
		writeOpenAIDomainError(w, err)
		return
	}
	_, mappedSID, err := service.MapEndUserSessionID(ctx, sessionID)
	if err != nil {
		writeOpenAIDomainError(w, err)
		return
	}
	execCtx, taskNS, taskName := ctx, ns, targetID
	normAtts, userArts, attKeys, attErr := s.svc.PrepareTurnAttachments(execCtx, taskNS, taskName, atts)
	if attErr != nil {
		writeOpenAIDomainError(w, attErr)
		return
	}
	promptText := strings.TrimSpace(prompt)
	if promptText == "" {
		promptText = service.FormatAttachmentSummary(userArts, normAtts)
	}
	startOpts := service.StartRunOptions{
		Atespace: ns, TaskName: targetID, SessionID: mappedSID, Prompt: promptText, Source: domain.RunSourceOpenAI, UserAttachments: userArts,
	}
	downlink := protocol.DownlinkMessage{
		Type: protocol.DownlinkUserMsg, SessionID: mappedSID, Content: prompt, ReasoningEffort: effort, Attachments: normAtts, ResponseFormat: rf, InputArtifacts: attKeys,
	}

	if err := s.svc.CheckRunQuota(execCtx, taskNS); err != nil {
		writeOpenAIDomainError(w, err)
		return
	}
	if err := s.svc.EnsureBridgeOnline(execCtx, taskNS, taskName, mappedSID, true, nil); err != nil {
		writeOpenAIDomainError(w, err)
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
		writeOpenAIDomainError(w, err)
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
	needsParagraphBreak := false
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev := <-evCh:
			switch ev.Type {
			case protocol.EventStatus, protocol.EventToolCall, protocol.EventToolResult, protocol.EventArtifact, protocol.EventApprovalRequest:
				chunk := makeChunk(map[string]any{}, nil)
				chunk["apex"] = buildOpenAIProgressExt(ev)
				writeOpenAISSEChunk(w, flusher, chunk)
			case protocol.EventMessageCommit:
				chunk := makeChunk(map[string]any{}, nil)
				chunk["apex"] = buildOpenAIProgressExt(ev)
				writeOpenAISSEChunk(w, flusher, chunk)
				if ev.MessageKind == "progress" {
					needsParagraphBreak = true
				}
			case protocol.EventThinking:
				if ev.Content != "" {
					writeOpenAISSEChunk(w, flusher, makeChunk(map[string]any{"reasoning_content": ev.Content}, nil))
				}
			case protocol.EventDelta:
				if ev.Content != "" {
					content := ev.Content
					if needsParagraphBreak {
						content = "\n\n" + content
						needsParagraphBreak = false
					}
					writeOpenAISSEChunk(w, flusher, makeChunk(map[string]any{"content": content}, nil))
				}
			case protocol.EventDone:
				writeOpenAISSEChunk(w, flusher, makeChunk(map[string]any{}, "stop"))
				if includeUsage {
					var inTok, outTok int64
					var stepCount int
					if run, err := s.svc.GetRun(execCtx, reqID); err == nil && run != nil {
						inTok, outTok, stepCount = run.InputTokens, run.OutputTokens, run.StepCount
					}
					usageChunk := map[string]any{
						"id": cmplID, "object": "chat.completion.chunk", "created": created, "model": modelName,
						"choices": []any{},
						"usage": map[string]any{
							"prompt_tokens":     inTok,
							"completion_tokens": outTok,
							"total_tokens":      inTok + outTok,
						},
					}
					apexDone := map[string]any{}
					if sum, _ := ev.Meta["step_summary"].(string); sum != "" {
						apexDone["step_summary"] = sum
					}
					if stepCount > 0 {
						apexDone["step_count"] = stepCount
					}
					if len(apexDone) > 0 {
						usageChunk["apex"] = apexDone
					}
					writeOpenAISSEChunk(w, flusher, usageChunk)
				}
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
