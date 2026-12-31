package turn

import (
	"cmp"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

// SummarizeEvent generates a concise, human-readable phase and one-line summary for a BridgeEvent.
// It uses deterministic field extraction with zero external calls and minimal allocations.
func SummarizeEvent(ev protocol.BridgeEvent) (phase, summary string) {
	if s := strings.TrimSpace(ev.Summary); s != "" {
		return cmp.Or(strings.TrimSpace(ev.Phase), phaseForEventType(ev.Type)), s
	}
	switch ev.Type {
	case protocol.EventStatus:
		if p := strings.TrimSpace(ev.Phase); p != "" && p != "status" {
			return p, cmp.Or(compactLine(ev.Summary, 72), compactLine(ev.Content, 72), p)
		}
		msg := compactLine(ev.Content, 72)
		if strings.Contains(msg, "沙箱") || strings.Contains(msg, "执行环境") || strings.Contains(strings.ToLower(msg), "sandbox") {
			return "sandbox_boot", cmp.Or(msg, "准备执行环境")
		}
		return "status", cmp.Or(msg, "准备中")
	case protocol.EventThinking:
		return "thinking", "分析问题中"
	case protocol.EventDelta:
		return "generating", "生成回复中"
	case protocol.EventMessageCommit:
		if ev.MessageKind == "progress" {
			return "progress", cmp.Or(compactLine(ev.Content, 72), "同步执行进展")
		}
		return "generating", cmp.Or(compactLine(ev.Content, 72), "生成回复完成")
	case protocol.EventApprovalRequest:
		return "awaiting_approval", "等待人工审批：" + formatToolCallSummary(ev.Tool, ev.ToolInput)
	case protocol.EventToolCall:
		return "tool_call", formatToolCallSummary(ev.Tool, ev.ToolInput)
	case protocol.EventToolOutput:
		return "tool_output", compactLine(ev.Content, 72)
	case protocol.EventToolResult:
		return "tool_result", formatToolResultSummary(ev.Tool, ev.ExitCode, ev.DurationMs)
	case protocol.EventArtifact:
		name := ""
		if ev.Artifact != nil {
			name = cmp.Or(strings.TrimSpace(ev.Artifact.Filename), path.Base(ev.Artifact.Key))
		}
		if name != "" {
			return "artifact", "生成产物：" + compactLine(name, 60)
		}
		return "artifact", "生成产物"
	case protocol.EventDone:
		return "completed", "执行完成"
	case protocol.EventError:
		if canceled, _ := ev.Meta["canceled"].(bool); canceled {
			return "canceled", "执行已取消"
		}
		return "error", "执行失败"
	default:
		return ev.Type, ev.Type
	}
}

// SummarizeStep populates a concise human-readable summary for a persisted TranscriptStep.
func SummarizeStep(st domain.TranscriptStep) string {
	if s := strings.TrimSpace(st.Summary); s != "" {
		return s
	}
	switch st.Kind {
	case "thinking":
		n := len([]rune(strings.TrimSpace(st.Content)))
		if n > 0 {
			return fmt.Sprintf("思考过程 · %d 字", n)
		}
		return "思考过程"
	case "tool_call":
		return formatToolCallSummary(st.Tool, st.Input)
	case "tool_result":
		return formatToolResultSummary(st.Tool, st.ExitCode, st.DurationMs)
	default:
		return st.Kind
	}
}

// SummarizeTurn builds a single-line digest of all steps, artifacts, and total duration.
func SummarizeTurn(steps []domain.TranscriptStep, artifacts []protocol.ArtifactInfo, durationMs int64) string {
	toolCalls, failedTools, thinkSteps := 0, 0, 0
	for i := range steps {
		switch steps[i].Kind {
		case "thinking":
			thinkSteps++
		case "tool_call":
			toolCalls++
		case "tool_result":
			if steps[i].ExitCode != nil && *steps[i].ExitCode != 0 {
				failedTools++
			}
		}
	}
	parts := make([]string, 0, 5)
	if toolCalls > 0 {
		parts = append(parts, fmt.Sprintf("工具调用 %d 次", toolCalls))
	}
	if failedTools > 0 {
		parts = append(parts, fmt.Sprintf("异常 %d 次", failedTools))
	}
	if thinkSteps > 0 && toolCalls == 0 {
		parts = append(parts, "深度思考")
	}
	if len(artifacts) > 0 {
		parts = append(parts, fmt.Sprintf("生成产物 %d 个", len(artifacts)))
	}
	if len(parts) == 0 {
		parts = append(parts, "直接回复")
	}
	if durationMs > 0 {
		parts = append(parts, formatStepDuration(durationMs))
	}
	return strings.Join(parts, " · ")
}

func phaseForEventType(t string) string {
	switch t {
	case protocol.EventThinking:
		return "thinking"
	case protocol.EventDelta:
		return "generating"
	case protocol.EventToolCall:
		return "tool_call"
	case protocol.EventToolResult:
		return "tool_result"
	case protocol.EventApprovalRequest:
		return "awaiting_approval"
	case protocol.EventArtifact:
		return "artifact"
	case protocol.EventDone:
		return "completed"
	case protocol.EventError:
		return "error"
	default:
		return cmp.Or(t, "status")
	}
}

func formatToolCallSummary(tool, rawArgs string) string {
	name := strings.TrimSpace(tool)
	low := strings.ToLower(name)
	var args map[string]any
	if trimmed := strings.TrimSpace(rawArgs); strings.HasPrefix(trimmed, "{") {
		_ = json.Unmarshal([]byte(trimmed), &args)
	}
	strArg := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := args[k].(string); ok && strings.TrimSpace(v) != "" {
				return compactLine(v, 56)
			}
		}
		return ""
	}
	switch low {
	case "run_shell", "bash", "shell":
		if cmd := strArg("command", "cmd"); cmd != "" {
			return "执行命令：" + cmd
		}
		return "执行终端命令"
	case "shell_job":
		act := strings.ToLower(strArg("action"))
		jid := strArg("job_id")
		switch act {
		case "wait":
			if jid != "" {
				return "等待后台任务：" + jid
			}
			return "等待后台任务"
		case "stop", "kill":
			if jid != "" {
				return "停止后台任务：" + jid
			}
			return "停止后台任务"
		case "list":
			return "查看后台任务列表"
		default:
			if jid != "" {
				return "查询后台任务：" + jid
			}
			return "查询后台任务"
		}
	case "read_file", "read":
		if p := strArg("path", "file_path"); p != "" {
			return "读取文件：" + p
		}
		return "读取文件"
	case "write_file", "write":
		if p := strArg("path", "file_path"); p != "" {
			return "写入文件：" + p
		}
		return "写入文件"
	case "edit_file", "edit":
		if p := strArg("path", "file_path"); p != "" {
			return "编辑文件：" + p
		}
		return "编辑文件"
	case "find_files", "glob", "ls":
		if p := strArg("pattern", "path"); p != "" {
			return "查找文件：" + p
		}
		return "查找文件"
	case "grep_search", "grep":
		if p := strArg("pattern", "query"); p != "" {
			return "检索代码：" + p
		}
		return "检索代码"
	case "publish_artifact":
		if p := strArg("name", "path"); p != "" {
			return "发布产物：" + p
		}
		return "发布产物"
	case "read_skill":
		if n := strArg("name"); n != "" {
			return "查阅技能：" + n
		}
		return "查阅技能"
	case "read_memory":
		if n := strArg("name"); n != "" {
			return "读取记忆：" + n
		}
		return "读取记忆"
	case "web_search":
		if q := strArg("query", "q"); q != "" {
			return "联网搜索：" + q
		}
		return "联网搜索"
	case "hub_list_agents":
		return "发现协作 Agent"
	case "hub_call_agent":
		if tgt := strArg("target_agent_id", "target_template", "task_name"); tgt != "" {
			return "委派子智能体：" + tgt
		}
		return "委派子智能体"
	case "hub_check_run":
		if rid := strArg("run_id"); rid != "" {
			return "查询子任务进度：" + rid
		}
		return "查询子任务进度"
	case "hub_board_post":
		return "发布团队协作消息"
	case "hub_board_read":
		return "读取团队协作消息"
	case "hub_fetch_artifact":
		if k := strArg("artifact_key"); k != "" {
			return "获取协作产物：" + path.Base(k)
		}
		return "获取协作产物"
	case "swarm_add":
		if n := strArg("name"); n != "" {
			return "添加协作专家：@" + n
		}
		return "添加协作专家"
	case "swarm_post":
		return "在协作消息板发言"
	case "swarm_read":
		return "读取协作消息板"
	case "swarm_wait":
		return "等待协作新消息"
	case "swarm_status":
		return "查看协作状态"
	case "swarm_title":
		return "更新协作标题"
	case "swarm_plan":
		return "更新协作计划"
	case "swarm_model":
		if n := strArg("name"); n != "" {
			return "切换成员模型：@" + n
		}
		return "切换成员模型"
	case "swarm_kill":
		if n := strArg("name"); n != "" {
			return "终止协作成员：@" + n
		}
		return "终止协作成员"
	case "swarm_channel":
		return "管理协作频道"
	case "platform_get_run_trace":
		if rid := strArg("run_id"); rid != "" {
			return "读取调用链路：" + rid
		}
		return "读取调用链路"
	case "platform_list_runs":
		if tn := strArg("task_name"); tn != "" {
			return "查询运行记录：" + tn
		}
		return "查询运行记录"
	case "platform_get_session_messages":
		if sid := strArg("session_id"); sid != "" {
			return "读取会话记录：" + sid
		}
		return "读取会话记录"
	case "platform_get_agent_config":
		if tn := strArg("task_name"); tn != "" {
			return "检查智能体配置：" + tn
		}
		return "检查智能体配置"
	case "platform_list_agents":
		return "查询租户智能体列表"
	case "platform_list_resources":
		return "查询模型、技能与网关配置"
	case "platform_get_lifecycle":
		return "查询启动与会话统计"
	case "platform_propose_agent":
		if n := strArg("name"); n != "" {
			return "生成智能体配置方案：" + n
		}
		return "生成智能体配置方案"
	default:
		if name == "" {
			return "调用工具"
		}
		return "调用工具：" + name
	}
}

func formatToolResultSummary(tool string, exitCode *int, durationMs int64) string {
	name := cmp.Or(strings.TrimSpace(tool), "工具")
	code := 0
	if exitCode != nil {
		code = *exitCode
	}
	base := name + " 完成"
	if code != 0 {
		base = fmt.Sprintf("%s 失败 · exit %d", name, code)
	}
	if durationMs > 0 {
		return base + " · " + formatStepDuration(durationMs)
	}
	return base
}

func formatStepDuration(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
}

func compactLine(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}
