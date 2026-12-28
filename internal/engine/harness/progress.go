package harness

import (
	"fmt"
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

// stepMessageTracker assigns stable per-message IDs within a single LLM step and
// commits pre-tool progress text or final text as explicit EventMessageCommit records.
type stepMessageTracker struct {
	reqID   string
	sid     string
	stepNum int
	part    int
	buf     strings.Builder
}

func newStepMessageTracker(reqID, sid string, stepNum int) *stepMessageTracker {
	return &stepMessageTracker{reqID: reqID, sid: sid, stepNum: stepNum, part: 1}
}

func (m *stepMessageTracker) currentID() string {
	base := strings.TrimSpace(m.reqID)
	if base == "" {
		base = "turn"
	}
	if m.part <= 1 {
		return fmt.Sprintf("%s-m%d", base, m.stepNum)
	}
	return fmt.Sprintf("%s-m%d-%d", base, m.stepNum, m.part)
}

func (m *stepMessageTracker) wrapEmit(emit runtime.EmitFunc) runtime.EmitFunc {
	if emit == nil {
		return nil
	}
	return func(ev protocol.BridgeEvent) {
		switch ev.Type {
		case protocol.EventDelta:
			if ev.MessageID == "" {
				ev.MessageID = m.currentID()
			}
			if ev.MessageKind == "" {
				ev.MessageKind = "pending"
			}
			m.buf.WriteString(ev.Content)
			emit(ev)
		case protocol.EventToolCall:
			// Server-side tool call (e.g. native web_search) mid-step: commit any preceding delta as progress.
			if pre := strings.TrimSpace(m.buf.String()); pre != "" {
				emit(protocol.BridgeEvent{
					ReqID:       m.reqID,
					Type:        protocol.EventMessageCommit,
					Step:        m.stepNum,
					MessageID:   m.currentID(),
					MessageKind: "progress",
					Content:     pre,
					SessionID:   m.sid,
					Runner:      RunnerName,
				})
				m.buf.Reset()
				m.part++
			}
			emit(ev)
		default:
			emit(ev)
		}
	}
}

func (m *stepMessageTracker) commit(emit runtime.EmitFunc, kind, fallbackContent string) bool {
	if emit == nil {
		return false
	}
	text := m.buf.String()
	if strings.TrimSpace(text) == "" {
		text = fallbackContent
	}
	if kind == "progress" {
		text = strings.TrimSpace(text)
	}
	if strings.TrimSpace(text) == "" {
		return false
	}
	emit(protocol.BridgeEvent{
		ReqID:       m.reqID,
		Type:        protocol.EventMessageCommit,
		Step:        m.stepNum,
		MessageID:   m.currentID(),
		MessageKind: kind,
		Content:     text,
		SessionID:   m.sid,
		Runner:      RunnerName,
	})
	m.buf.Reset()
	m.part++
	return true
}

// emitSilentToolFallback emits a truthful status hint when the model invokes tools
// on step 1 without emitting any pre-tool progress text.
func emitSilentToolFallback(emit runtime.EmitFunc, reqID, sid string, stepNum int, calls []builtin.LLMToolCall) {
	if emit == nil || len(calls) == 0 || stepNum != 1 {
		return
	}
	hasSandbox, hasRead, hasRemote := false, false, false
	for _, tc := range calls {
		switch strings.ToLower(strings.TrimSpace(tc.Function.Name)) {
		case "run_shell", "shell_job", "write_file", "edit_file", "publish_artifact":
			hasSandbox = true
		case "read_file", "find_files", "grep_search", "read_skill", "read_memory":
			hasRead = true
		default:
			hasRemote = true
		}
	}
	msg := "正在调用工具处理请求…"
	switch {
	case hasSandbox:
		msg = "正在执行工作区工具…"
	case hasRead && !hasRemote:
		msg = "正在读取相关上下文与文件…"
	case hasRemote:
		msg = "正在调用外部工具获取信息…"
	}
	emit(protocol.BridgeEvent{
		ReqID:     reqID,
		Type:      protocol.EventStatus,
		Step:      stepNum,
		Phase:     "tool_prepare",
		Summary:   msg,
		Content:   msg,
		SessionID: sid,
		Runner:    RunnerName,
	})
}
