package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/pkg/a2a"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

//nolint:misspell // accept both US and UK spellings for canceled status
var runStatusA2AMap = map[string]string{"running": a2a.TaskStateWorking, "completed": a2a.TaskStateCompleted, "canceled": a2a.TaskStateCanceled, "cancelled": a2a.TaskStateCanceled, "failed": a2a.TaskStateFailed}

type (
	a2aRunPrep struct {
		prompt, ctxID, sid, runID string
		downlink                  protocol.DownlinkMessage
	}
	A2AStreamSession struct {
		RunID, ContextID, SessionID, Prompt string
		Events                              <-chan protocol.BridgeEvent
		Cleanup                             func()
	}
)

func a2aAgentMsg(msgID, taskID, ctxID, text string, meta map[string]any) *a2a.Message {
	return &a2a.Message{MessageID: msgID, TaskID: taskID, ContextID: ctxID, Role: a2a.RoleAgent, Parts: []a2a.Part{{Text: text, Metadata: meta}}}
}
func (s *HubService) BuildA2AAgentCard(ctx context.Context, baseURL, atespace, taskName string) (*a2a.AgentCard, error) {
	if taskName = strings.TrimSpace(taskName); taskName == "" {
		return nil, errInvalid("agent slug is required")
	}
	return withTask(ctx, s, atespace, taskName, false, func(ns string) (*a2a.AgentCard, error) {
		var runner, desc, wsName string
		if s.harness != nil {
			if ha, err := s.getHarnessAgent(ctx, ns, taskName); err == nil && ha != nil {
				runner = harness.RunnerName
				desc = defaultStr(ha.Description, fmt.Sprintf("%s hosted agent (%s runner) in tenant %s", s.BrandName(), runner, ns))
				wsName = ha.WorkspaceName
			}
		}
		if runner == "" {
			taskMap, err := s.ax.GetTask(ctx, ns, taskName)
			if err != nil {
				return nil, pick(isNotFoundError(err), errNotFound("agent %s/%s not found", ns, taskName), errUp(err))
			}
			online, liveRunner, _ := s.hub.IsOnline(ns, taskName)
			runner = defaultStr(pick(online, liveRunner, ""), defaultStr(mapStr(taskMap, "metadata", "labels", "runner"), "agent"))
			desc = defaultStr(mapStr(taskMap, "spec", "goal", "text"), fmt.Sprintf("%s hosted agent (%s runner) in tenant %s", s.BrandName(), runner, ns))
			wsName = mapStr(taskMap, "spec", "workspace", "name")
		}
		base, tags := strings.TrimRight(baseURL, "/"), []string{"apex", runner, "tenant:" + ns}
		if wsName != "" {
			tags = append(tags, "workspace:"+wsName)
		}
		return &a2a.AgentCard{
			Name: taskName, Description: desc, Version: "1.0.0",
			SupportedInterfaces: []a2a.AgentInterface{{URL: fmt.Sprintf("%s/a2a/%s/%s", base, ns, taskName), ProtocolBinding: a2a.ProtocolJSONRPC, Tenant: ns, ProtocolVersion: a2a.ProtocolVersion}},
			Provider:            &a2a.AgentProvider{Organization: s.BrandName(), URL: base}, Capabilities: a2a.AgentCapabilities{Streaming: true},
			SecuritySchemes:      map[string]a2a.SecurityScheme{"bearer": {HTTPAuthSecurityScheme: &a2a.HTTPAuthSecurityScheme{Description: "Scoped API Key (Authorization: Bearer <API Key>)", Scheme: "Bearer", BearerFormat: "API Key"}}},
			SecurityRequirements: []a2a.SecurityRequirement{{Schemes: map[string]a2a.StringList{"bearer": {}}}},
			DefaultInputModes:    []string{"text/plain"}, DefaultOutputModes: []string{"text/plain"},
			Skills: []a2a.AgentSkill{{ID: taskName + "-default", Name: taskName, Description: desc, Tags: tags, InputModes: []string{"text/plain"}, OutputModes: []string{"text/plain"}}},
		}, nil
	})
}
func ResolveA2AContextID(raw string) (string, string) {
	if trimmed := strings.TrimSpace(raw); trimmed == "" {
		gen := "ctx-" + strings.TrimPrefix(NewReqID(), "req-")
		return gen, gen
	} else if sid, err := NormalizeSessionID(trimmed); err == nil {
		return trimmed, sid
	} else {
		sum := sha256.Sum256([]byte(trimmed))
		return trimmed, "ctx-" + hex.EncodeToString(sum[:8])
	}
}
func (s *HubService) prepareA2ALiveRun(ctx context.Context, ns, taskName string, req a2a.SendMessageRequest, cbURL, cbSecret string, onWaking func()) (a2aRunPrep, error) {
	prompt := a2a.ExtractText(req.Message)
	if prompt == "" {
		return a2aRunPrep{}, errInvalid("message.parts must contain non-empty text, data, or file url")
	}
	ctxID, rawSID := ResolveA2AContextID(req.Message.ContextID)
	// INV-05a: Apply end-user session isolation on async & streaming A2A calls.
	_, sid, err := MapEndUserSessionID(ctx, rawSID)
	if err != nil {
		return a2aRunPrep{}, err
	}
	if err := s.CheckRunQuota(ctx, ns); err != nil {
		return a2aRunPrep{}, err
	}
	wakeCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err := s.EnsureBridgeOnline(wakeCtx, ns, taskName, sid, true, onWaking); err != nil {
		return a2aRunPrep{}, err
	}
	runID, model := NewReqID(), strVal(req.Metadata["model"])
	traceID := s.StartRunWithOptions(ctx, StartRunOptions{RunID: runID, Atespace: ns, TaskName: taskName, SessionID: sid, Prompt: prompt, Source: domain.RunSourceA2A, Model: model, CallbackURL: cbURL, CallbackSecret: cbSecret})
	dl := protocol.DownlinkMessage{Type: protocol.DownlinkUserMsg, ReqID: runID, TraceID: traceID, SessionID: sid, Content: prompt, Model: model}
	s.EnrichDownlinkForSession(ctx, ns, taskName, sid, &dl)
	return a2aRunPrep{prompt: prompt, ctxID: ctxID, sid: sid, runID: runID, downlink: dl}, nil
}
func (s *HubService) A2ASendMessage(ctx context.Context, baseURL, atespace, taskName string, req a2a.SendMessageRequest) (*a2a.SendMessageResponse, error) {
	return withTask(ctx, s, atespace, taskName, false, func(ns string) (*a2a.SendMessageResponse, error) {
		cbURL, err := ValidateCallbackURL(strVal(req.Metadata["callback_url"]))
		if err != nil {
			return nil, err
		}
		cbSecret := strVal(req.Metadata["callback_secret"])
		if req.Configuration != nil && req.Configuration.ReturnImmediately {
			if p, err := s.prepareA2ALiveRun(ctx, ns, taskName, req, cbURL, cbSecret, nil); err != nil {
				return nil, err
			} else if err := s.DispatchAsyncRun(ctx, ns, taskName, p.downlink); err != nil {
				s.failOrphanedRun(ctx, p.runID, err.Error())
				return nil, errUp(err)
			} else {
				return &a2a.SendMessageResponse{Task: &a2a.Task{ID: p.runID, ContextID: p.ctxID, Status: a2a.TaskStatus{State: a2a.TaskStateWorking, Timestamp: time.Now().UTC().Format(time.RFC3339)}, History: []a2a.Message{ensureUserMessage(req.Message, p.runID, p.ctxID, p.prompt)}, Metadata: map[string]any{"tenant": ns, "agent": taskName}}}, nil
			}
		}
		prompt := a2a.ExtractText(req.Message)
		if prompt == "" {
			return nil, errInvalid("message.parts must contain non-empty text, data, or file url")
		}
		ctxID, rawSID := ResolveA2AContextID(req.Message.ContextID)
		res, err := s.invokeTask(ctx, invokeOpts{atespace: ns, taskName: taskName, source: domain.RunSourceA2A, req: domain.InvokeRequest{Message: prompt, SessionID: rawSID, Model: strVal(req.Metadata["model"]), CallbackURL: cbURL, CallbackSecret: cbSecret}})
		if err != nil && res.ReqID == "" {
			return nil, err
		}
		task := buildA2ATaskFromInvokeResult(baseURL, ns, taskName, ctxID, req.Message, prompt, res, err)
		if req.Configuration != nil && req.Configuration.HistoryLength != nil && *req.Configuration.HistoryLength >= 0 {
			task.History = trimA2AHistory(task.History, *req.Configuration.HistoryLength)
		}
		return &a2a.SendMessageResponse{Task: task}, nil
	})
}
func (s *HubService) A2AStartStream(ctx context.Context, atespace, taskName string, req a2a.SendMessageRequest, onWaking func()) (*A2AStreamSession, error) {
	return withTask(ctx, s, atespace, taskName, false, func(ns string) (*A2AStreamSession, error) {
		if p, err := s.prepareA2ALiveRun(ctx, ns, taskName, req, "", "", onWaking); err != nil {
			return nil, err
		} else if evCh, cleanup, err := s.OpenRunRequest(ctx, ns, taskName, p.downlink); err != nil {
			s.failOrphanedRun(ctx, p.runID, err.Error())
			return nil, errUp(err)
		} else {
			return &A2AStreamSession{RunID: p.runID, ContextID: p.ctxID, SessionID: p.sid, Prompt: p.prompt, Events: evCh, Cleanup: cleanup}, nil
		}
	})
}
func (s *HubService) prepA2ATaskID(ctx context.Context, atespace, taskName, rawID string) (string, string, error) {
	ns, id := s.activeTenantOf(ctx, atespace), strings.TrimSpace(rawID)
	return ns, id, firstErr(s.requireTaskAccess(ctx, ns, taskName), invalidIf(id == "", "id is required"))
}
func (s *HubService) A2AGetTask(ctx context.Context, baseURL, atespace, taskName string, req a2a.GetTaskRequest) (*a2a.Task, error) {
	if ns, id, err := s.prepA2ATaskID(ctx, atespace, taskName, req.ID); err != nil {
		return nil, err
	} else if run, err := s.GetRun(ctx, id); err != nil {
		return nil, err
	} else if !strings.EqualFold(run.Atespace, ns) || run.TaskName != taskName {
		return nil, errNotFound("task %q not found", id)
	} else {
		task := A2ATaskFromRun(baseURL, run)
		if req.HistoryLength != nil && *req.HistoryLength >= 0 {
			task.History = trimA2AHistory(task.History, *req.HistoryLength)
		}
		return task, nil
	}
}
func (s *HubService) A2ACancelTask(ctx context.Context, baseURL, atespace, taskName string, req a2a.CancelTaskRequest) (*a2a.Task, error) {
	if ns, id, err := s.prepA2ATaskID(ctx, atespace, taskName, req.ID); err != nil {
		return nil, err
	} else if run, err := s.CancelRun(ctx, ns, taskName, id); err != nil {
		return nil, err
	} else {
		return A2ATaskFromRun(baseURL, run), nil
	}
}
func makeA2ATask(baseURL, id, ctxID, state string, ts time.Time, ns, agent, runner, content string, durMs int64, userMsg, statusMsg *a2a.Message, files []protocol.ArtifactInfo) *a2a.Task {
	history := make([]a2a.Message, 0, 2)
	for _, m := range [2]*a2a.Message{userMsg, statusMsg} {
		if m != nil {
			history = append(history, *m)
		}
	}
	arts := make([]a2a.Artifact, 0, len(files)+1)
	appendIf(&arts, strings.TrimSpace(content) != "", a2a.Artifact{ArtifactID: "response-" + id, Name: "response", Parts: []a2a.Part{{Text: content, MediaType: "text/plain"}}})
	for _, f := range files {
		arts = append(arts, artifactInfoToA2A(baseURL, id, f))
	}
	return &a2a.Task{ID: id, ContextID: ctxID, Status: a2a.TaskStatus{State: state, Message: statusMsg, Timestamp: ts.UTC().Format(time.RFC3339)}, Artifacts: arts, History: history, Metadata: map[string]any{"tenant": ns, "agent": agent, "runner": runner, "duration_ms": durMs}}
}
func A2ATaskFromRun(baseURL string, run *domain.AgentRun) *a2a.Task {
	if run == nil {
		return nil
	}
	state, ctxID := defaultStr(runStatusA2AMap[strings.ToLower(strings.TrimSpace(run.Status))], a2a.TaskStateSubmitted), defaultStr(run.SessionID, "default")
	var statusMsg, userMsg *a2a.Message
	if state == a2a.TaskStateCompleted && strings.TrimSpace(run.Content) != "" {
		statusMsg = a2aAgentMsg("msg-"+run.ID, run.ID, ctxID, run.Content, nil)
	} else if state == a2a.TaskStateFailed || state == a2a.TaskStateCanceled {
		statusMsg = a2aAgentMsg("msg-"+run.ID, run.ID, ctxID, defaultStr(run.ErrorMessage, pick(state == a2a.TaskStateCanceled, "Task canceled", "Task failed")), nil)
	}
	if strings.TrimSpace(run.Prompt) != "" {
		userMsg = &a2a.Message{MessageID: "req-" + run.ID, TaskID: run.ID, ContextID: ctxID, Role: a2a.RoleUser, Parts: []a2a.Part{{Text: run.Prompt}}}
	}
	return makeA2ATask(baseURL, run.ID, ctxID, state, ptrOr(run.FinishedAt, run.CreatedAt), run.Atespace, run.TaskName, run.Runner, run.Content, run.DurationMs, userMsg, statusMsg, run.Artifacts)
}
func A2AEventToStreamResponse(baseURL, runID, contextID string, ev protocol.BridgeEvent) (*a2a.StreamResponse, bool) {
	ts := nonZeroTime(ev.Timestamp, time.Now().UTC())
	enrichMeta := func(base map[string]any) map[string]any {
		if base == nil && ev.Phase == "" && ev.Summary == "" && ev.DurationMs <= 0 && (ev.Meta == nil || ev.Meta["step_summary"] == nil) {
			return nil
		}
		m := map[string]any{}
		for k, v := range base {
			m[k] = v
		}
		if ev.Phase != "" {
			m["phase"] = ev.Phase
		}
		if ev.Summary != "" {
			m["summary"] = ev.Summary
		}
		if ev.DurationMs > 0 {
			m["duration_ms"] = ev.DurationMs
		}
		if sum, ok := ev.Meta["step_summary"].(string); ok && sum != "" {
			m["step_summary"] = sum
		}
		return m
	}
	statusFrame := func(state string, msg *a2a.Message, meta map[string]any) *a2a.StreamResponse {
		return &a2a.StreamResponse{StatusUpdate: &a2a.TaskStatusUpdateEvent{TaskID: runID, ContextID: contextID, Status: a2a.TaskStatus{State: state, Timestamp: ts.UTC().Format(time.RFC3339), Message: msg}, Metadata: enrichMeta(meta)}}
	}
	switch ev.Type {
	case protocol.EventDelta:
		if ev.Content != "" {
			return &a2a.StreamResponse{ArtifactUpdate: &a2a.TaskArtifactUpdateEvent{TaskID: runID, ContextID: contextID, Append: true, Artifact: a2a.Artifact{ArtifactID: "response-" + runID, Name: "response", Parts: []a2a.Part{{Text: ev.Content, MediaType: "text/plain"}}}}}, false
		}
	case protocol.EventStatus:
		if txt := defaultStr(ev.Summary, ev.Content); txt != "" {
			return statusFrame(a2a.TaskStateWorking, a2aAgentMsg(NewReqID(), runID, contextID, txt, map[string]any{"kind": "status"}), map[string]any{"kind": "status"}), false
		}
	case protocol.EventThinking:
		if strings.TrimSpace(ev.Content) != "" {
			return statusFrame(a2a.TaskStateWorking, a2aAgentMsg(NewReqID(), runID, contextID, ev.Content, map[string]any{"kind": "thinking"}), map[string]any{"kind": "thinking"}), false
		}
	case protocol.EventToolCall:
		return statusFrame(a2a.TaskStateWorking, nil, map[string]any{"kind": "tool_call", "tool": ev.Tool, "input": ev.ToolInput}), false
	case protocol.EventToolResult:
		meta := map[string]any{"kind": "tool_result", "tool": ev.Tool}
		if ev.ExitCode != nil {
			meta["exit_code"] = *ev.ExitCode
		}
		return statusFrame(a2a.TaskStateWorking, nil, meta), false
	case protocol.EventApprovalRequest:
		meta := map[string]any{"kind": "approval_req", "approval_id": ev.ApprovalID, "tool": ev.Tool, "input": ev.ToolInput}
		return statusFrame(a2a.TaskStateInputRequired, a2aAgentMsg(NewReqID(), runID, contextID, "Approval required for tool: "+ev.Tool, meta), meta), false
	case protocol.EventArtifact:
		if ev.Artifact != nil {
			return &a2a.StreamResponse{ArtifactUpdate: &a2a.TaskArtifactUpdateEvent{TaskID: runID, ContextID: contextID, LastChunk: true, Artifact: artifactInfoToA2A(baseURL, runID, *ev.Artifact)}}, false
		}
	case protocol.EventDone:
		return statusFrame(a2a.TaskStateCompleted, nil, nil), true
	case protocol.EventError:
		canceled, _ := ev.Meta["canceled"].(bool)
		return statusFrame(pick(canceled, a2a.TaskStateCanceled, a2a.TaskStateFailed), a2aAgentMsg(NewReqID(), runID, contextID, defaultStr(ev.Error, pick(canceled, "Task canceled", "Task failed")), nil), nil), true
	}
	return nil, false
}
func buildA2ATaskFromInvokeResult(baseURL, ns, taskName, contextID string, inMsg a2a.Message, prompt string, res domain.InvokeResult, invokeErr error) *a2a.Task {
	state, statusMsg := a2a.TaskStateCompleted, (*a2a.Message)(nil)
	if invokeErr != nil || res.Error != "" {
		errText := strings.TrimSpace(res.Error)
		if errText == "" && invokeErr != nil {
			errText = invokeErr.Error()
		}
		// INV-37: Only classify as CANCELED on explicit context cancellation or client cancel sentinel.
		isCancel := errors.Is(invokeErr, context.Canceled) || strings.EqualFold(errText, "canceled by client") || strings.EqualFold(errText, "canceled")
		state, statusMsg = pick(isCancel, a2a.TaskStateCanceled, a2a.TaskStateFailed), a2aAgentMsg("msg-"+res.ReqID, res.ReqID, contextID, errText, nil)
	} else if strings.TrimSpace(res.Content) != "" {
		statusMsg = a2aAgentMsg("msg-"+res.ReqID, res.ReqID, contextID, res.Content, nil)
	}
	um := ensureUserMessage(inMsg, res.ReqID, contextID, prompt)
	return makeA2ATask(baseURL, res.ReqID, contextID, state, time.Now().UTC(), ns, taskName, res.Runner, res.Content, res.DurationMs, &um, statusMsg, res.Artifacts)
}
func ensureUserMessage(in a2a.Message, taskID, contextID, fallbackText string) a2a.Message {
	in.MessageID, in.TaskID, in.ContextID, in.Role = defaultStr(in.MessageID, "req-"+taskID), taskID, contextID, defaultStr(in.Role, a2a.RoleUser)
	if len(in.Parts) == 0 && fallbackText != "" {
		in.Parts = []a2a.Part{{Text: fallbackText}}
	}
	return in
}
func artifactInfoToA2A(baseURL, runID string, f protocol.ArtifactInfo) a2a.Artifact {
	dlURL := strings.TrimLeft(f.DownloadPath, "/")
	if baseURL != "" && dlURL != "" {
		dlURL = strings.TrimRight(baseURL, "/") + "/" + dlURL
	}
	artID := pick(len(f.SHA256) > 16, "file-"+clipStr(f.SHA256, 16), f.SHA256)
	return a2a.Artifact{ArtifactID: defaultStr(artID, "file-"+runID+"-"+f.Filename), Name: f.Filename, Parts: []a2a.Part{{URL: dlURL, Filename: f.Filename, MediaType: defaultStr(f.ContentType, "application/octet-stream")}}, Metadata: map[string]any{"key": f.Key, "size": f.Size, "sha256": f.SHA256}}
}
func trimA2AHistory(h []a2a.Message, n int) []a2a.Message {
	return pick(n == 0, nil, h[max(0, len(h)-n):])
}
func isNotFoundError(err error) bool {
	return err != nil && (strings.Contains(strings.ToLower(err.Error()), "not found") || strings.Contains(strings.ToLower(err.Error()), "notfound"))
}
