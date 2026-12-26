package harness

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

// compactionSummarizerTimeout bounds a single summarization LLM call (aligned with kagent's 60s bound)
// so a stalled summarizer can never block a turn indefinitely.
const compactionSummarizerTimeout = 60 * time.Second

const compactionSystemPrompt = `You are a conversation context compactor. Compress the earlier conversation into a concise, structured working summary so the agent can seamlessly continue.

Use concise bullet sections (omit empty sections):
- **Goal & Constraints**: Core user objective, requirements, preferences, and hard constraints.
- **Decisions & Verified Facts**: Confirmed findings, answers, schemas, config values, and decisions.
- **Files, Artifacts & State**: Exact file paths, artifact keys, commands run, and workspace state.
- **Errors & Open Items**: Unresolved issues, blockers, and remaining next steps.

IMPORTANT: When referencing any tools, MCP tools, skills, memories, or sub-agents that were used, you MUST preserve their exact registered names including any namespace prefixes (for example: 'mcp__loki__query', 'hub_call_agent', 'read_file'). Never shorten, abbreviate, or rephrase tool, skill, file, or agent names.
Write in the user's primary language. Be concise and factual; drop raw verbose tool logs.`

const microCompactMinBytes = 1200

type compactionBudget struct {
	contextWindow   int
	usable          int
	microTrigger    int
	autoTrigger     int
	microKeepRecent int
	tailRetention   int
}

type compactionTracker struct {
	budget           compactionBudget
	nextMicroTrigger int
}

func computeCompactionBudget(cfg bridgecfg.ModelConfig) compactionBudget {
	ctxWin := cfg.ContextWindow
	if ctxWin <= 0 {
		ctxWin = 131072
	}
	maxOut := cfg.MaxTokens
	if maxOut <= 0 {
		maxOut = 8192
	}
	if maxOut > ctxWin/3 {
		maxOut = ctxWin / 3
	}
	usable := max(ctxWin-maxOut, 4096)
	return compactionBudget{
		contextWindow:   ctxWin,
		usable:          usable,
		microTrigger:    int(float64(usable) * 0.72),
		autoTrigger:     int(float64(usable) * 0.80),
		microKeepRecent: 6,
		tailRetention:   6,
	}
}

func newCompactionTracker(budget compactionBudget) compactionTracker {
	return compactionTracker{
		budget:           budget,
		nextMicroTrigger: budget.microTrigger,
	}
}

// ensureStepBudget performs batch micro-compaction with a forward watermark so we do not mutate
// earlier tool results on consecutive steps and thrash upstream KV/prompt caches.
func (t *compactionTracker) ensureStepBudget(ctx context.Context, e *Engine, req TurnRequest, model, upstreamSID string, msgs []builtin.LLMMessage, emit runtime.EmitFunc) []builtin.LLMMessage {
	curTokens := estimateMessagesTokens(msgs)
	if curTokens < t.nextMicroTrigger && curTokens < t.budget.autoTrigger {
		return msgs
	}
	if curTokens >= t.nextMicroTrigger {
		if _, cnt := microCompactToolResults(msgs, t.budget.microKeepRecent); cnt > 0 {
			emit(protocol.BridgeEvent{
				ReqID: req.ReqID, Type: protocol.EventStatus, SessionID: req.SessionID, Runner: RunnerName,
				Content: fmt.Sprintf("已微压缩 %d 条早期工具输出", cnt),
			})
		}
		curTokens = estimateMessagesTokens(msgs)
		stepHeadroom := max(t.budget.usable/10, 2048)
		t.nextMicroTrigger = max(t.budget.microTrigger, curTokens+stepHeadroom)
	}
	if curTokens >= t.budget.autoTrigger {
		var compacted bool
		msgs, compacted = e.compactTurnMessages(ctx, req, model, upstreamSID, msgs, t.budget.tailRetention, emit)
		if compacted {
			t.nextMicroTrigger = t.budget.microTrigger
		}
	}
	return msgs
}

// estimateTextTokens provides a fast, conservative token estimate for mixed CJK and ASCII text.
func estimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	var ascii, nonASCII int
	for _, r := range s {
		if r < utf8.RuneSelf {
			ascii++
		} else {
			nonASCII++
		}
	}
	return nonASCII + (ascii+3)/4
}

func estimateMessageTokens(m builtin.LLMMessage) int {
	toks := 6 + estimateTextTokens(m.Content) + estimateTextTokens(m.ReasoningContent)
	for _, tc := range m.ToolCalls {
		toks += 6 + estimateTextTokens(tc.Function.Name) + estimateTextTokens(tc.Function.Arguments)
	}
	return toks
}

func estimateMessagesTokens(msgs []builtin.LLMMessage) int {
	total := 0
	for _, m := range msgs {
		total += estimateMessageTokens(m)
	}
	return total
}

func estimateTranscriptTokens(summary string, msgs []domain.TranscriptMessage) int {
	total := estimateTextTokens(summary)
	for _, m := range msgs {
		total += 6 + estimateTextTokens(m.Content)
	}
	return total
}

func formatSummaryMessage(summary string) builtin.LLMMessage {
	return builtin.LLMMessage{
		Role:    "user",
		Content: "[Earlier Conversation Summary — compacted for context efficiency]\n" + strings.TrimSpace(summary),
	}
}

func extractCompactedToolMeta(orig string) string {
	var hints []string
	if _, rest, ok := strings.Cut(orig, "[exit_code:"); ok {
		if code, _, ok2 := strings.Cut(rest, "]"); ok2 && strings.TrimSpace(code) != "" {
			hints = append(hints, "exit_code="+strings.TrimSpace(code))
		}
	}
	if strings.Contains(orig, "[command timed out") || strings.Contains(orig, "[tool execution timed out") {
		hints = append(hints, "timed out")
	}
	if _, rest, ok := strings.Cut(orig, "full output saved to "); ok {
		if p, _, ok2 := strings.Cut(rest, "]"); ok2 {
			if p, _, _ = strings.Cut(p, " ("); strings.TrimSpace(p) != "" {
				hints = append(hints, "full log: "+strings.TrimSpace(p))
			}
		}
	}
	if len(hints) == 0 {
		return ""
	}
	return "; " + strings.Join(hints, "; ")
}

// microCompactToolResults (Tier 1) folds oversized earlier tool results in-place at zero LLM cost,
// keeping the most recent keepRecent tool messages intact.
func microCompactToolResults(msgs []builtin.LLMMessage, keepRecent int) (int, int) {
	if keepRecent < 0 {
		keepRecent = 0
	}
	var toolIndices []int
	for i, m := range msgs {
		if m.Role == "tool" {
			toolIndices = append(toolIndices, i)
		}
	}
	cutoff := len(toolIndices) - keepRecent
	if cutoff <= 0 {
		return 0, 0
	}
	var reclaimed, count int
	for _, idx := range toolIndices[:cutoff] {
		orig := msgs[idx].Content
		if len(orig) <= microCompactMinBytes || strings.HasPrefix(orig, "[compacted earlier ") {
			continue
		}
		toolName := cmp.Or(strings.TrimSpace(msgs[idx].Name), "tool")
		meta := extractCompactedToolMeta(orig)
		placeholder := fmt.Sprintf("[compacted earlier %s output (%d bytes%s) — re-invoke or read log if full details needed]", toolName, len(orig), meta)
		reclaimed += len(orig) - len(placeholder)
		msgs[idx].Content = placeholder
		count++
	}
	return reclaimed, count
}

func isContextOverflowError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "http 400") && !strings.Contains(msg, "http 413") && !strings.Contains(msg, "context") && !strings.Contains(msg, "token") {
		return false
	}
	for _, needle := range []string{
		"context_length_exceeded",
		"maximum context length",
		"prompt is too long",
		"input is too long",
		"too many tokens",
		"exceeds the context window",
		"context window exceeded",
		"reduce the length of the messages",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func renderMessagesForSummary(priorSummary string, older []builtin.LLMMessage) string {
	var sb strings.Builder
	if ps := strings.TrimSpace(priorSummary); ps != "" {
		sb.WriteString("### Previous Summary\n")
		sb.WriteString(ps)
		sb.WriteString("\n\n")
	}
	sb.WriteString("### Conversation Segment to Compact\n")
	const maxTotalChars = 48000
	for _, m := range older {
		if sb.Len() >= maxTotalChars {
			sb.WriteString("\n...[earlier segment truncated before summarization]...\n")
			break
		}
		role := strings.ToUpper(m.Role)
		if m.Name != "" {
			role += "(" + m.Name + ")"
		}
		content := strings.TrimSpace(m.Content)
		if len(content) > 2400 {
			content = content[:2400] + "...[truncated]"
		}
		if content != "" {
			fmt.Fprintf(&sb, "[%s]: %s\n", role, content)
		}
		for _, tc := range m.ToolCalls {
			args := strings.TrimSpace(tc.Function.Arguments)
			if len(args) > 400 {
				args = args[:400] + "..."
			}
			fmt.Fprintf(&sb, "[TOOL_CALL %s]: %s\n", tc.Function.Name, args)
		}
	}
	return sb.String()
}

func fallbackSummary(priorSummary string, older []builtin.LLMMessage) string {
	var sb strings.Builder
	if ps := strings.TrimSpace(priorSummary); ps != "" {
		sb.WriteString(ps)
		sb.WriteString("\n\n")
	}
	sb.WriteString("Earlier turns summary (auto-condensed):")
	limit := min(len(older), 12)
	for _, m := range older[:limit] {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		line := strings.Join(strings.Fields(strings.TrimSpace(m.Content)), " ")
		if line == "" {
			continue
		}
		r := []rune(line)
		if len(r) > 160 {
			line = string(r[:160]) + "..."
		}
		fmt.Fprintf(&sb, "\n- %s: %s", m.Role, line)
	}
	return strings.TrimSpace(sb.String())
}

func (e *Engine) summarizeSegment(ctx context.Context, req TurnRequest, model, upstreamSID, priorSummary string, older []builtin.LLMMessage) string {
	sctx, cancel := context.WithTimeout(ctx, compactionSummarizerTimeout)
	defer cancel()
	rendered := renderMessagesForSummary(priorSummary, older)
	sumMsgs := []builtin.LLMMessage{
		{Role: "system", Content: compactionSystemPrompt},
		{Role: "user", Content: rendered},
	}
	var sumUsage runtime.TurnUsageAccumulator
	msg, err := builtin.CallLLMStream(sctx, e.httpClient, builtin.LLMStreamRequest{
		ReqID:             req.ReqID + "-compact",
		SessionID:         req.SessionID,
		UpstreamSessionID: upstreamSID,
		Atespace:          req.Atespace,
		TaskName:          req.TaskName,
		RunnerName:        RunnerName,
		ModelCfg:          req.ModelCfg,
		Model:             model,
		AuthHeaderName:    req.AuthHeaderName,
		AuthHeaderPrefix:  req.AuthHeaderPrefix,
		WebSearch:         false,
		WebSearchForced:   true,
		Messages:          sumMsgs,
	}, &sumUsage, func(protocol.BridgeEvent) {})
	if err != nil || strings.TrimSpace(msg.Content) == "" {
		return fallbackSummary(priorSummary, older)
	}
	return strings.TrimSpace(msg.Content)
}

// compactTurnMessages (Tier 2/3) compacts mid-turn message history in memory while keeping system prompt
// and the trailing operational window aligned on a safe non-tool boundary.
func (e *Engine) compactTurnMessages(ctx context.Context, req TurnRequest, model, upstreamSID string, msgs []builtin.LLMMessage, keepTail int, emit runtime.EmitFunc) ([]builtin.LLMMessage, bool) {
	startIdx := 0
	if len(msgs) > 0 && msgs[0].Role == "system" {
		startIdx = 1
	}
	body := msgs[startIdx:]
	if len(body) <= keepTail+1 {
		return msgs, false
	}
	cut := len(body) - keepTail
	for cut > 0 && body[cut].Role == "tool" {
		cut--
	}
	if cut <= 1 {
		return msgs, false
	}
	emit(protocol.BridgeEvent{
		ReqID: req.ReqID, Type: protocol.EventStatus, SessionID: req.SessionID, Runner: RunnerName,
		Content: "上下文较长，正在自动压缩历史摘要…",
	})
	priorSummary := ""
	older := body[:cut]
	if strings.HasPrefix(older[0].Content, "[Earlier Conversation Summary") {
		if _, rest, ok := strings.Cut(older[0].Content, "\n"); ok {
			priorSummary = strings.TrimSpace(rest)
			older = older[1:]
		}
	}
	summary := e.summarizeSegment(ctx, req, model, upstreamSID, priorSummary, older)
	out := make([]builtin.LLMMessage, 0, startIdx+1+len(body)-cut)
	if startIdx == 1 {
		out = append(out, msgs[0])
	}
	out = append(out, formatSummaryMessage(summary))
	out = append(out, body[cut:]...)
	emit(protocol.BridgeEvent{
		ReqID: req.ReqID, Type: protocol.EventStatus, Phase: "compaction", SessionID: req.SessionID, Runner: RunnerName,
		Content: "已自动压缩较早上下文",
		Meta:    map[string]any{"persist": true, "summary": runtime.TruncateToolText(summary, 4000)},
	})
	return out, true
}

// CompactHistoryRequest specifies inputs for explicit session compaction (e.g. session.compact RPC).
type CompactHistoryRequest struct {
	Atespace, TaskName, SessionID    string
	ModelCfg                         bridgecfg.ModelConfig
	Model                            string
	AuthHeaderName, AuthHeaderPrefix string
	History                          []domain.TranscriptMessage
	PriorSummary                     string
	CompactedBefore                  *time.Time
	KeepRecentMessages               int
	CurrentCompactionCount           int
}

// CompactHistory explicitly summarizes older transcript messages while preserving the tail window.
func (e *Engine) CompactHistory(ctx context.Context, req CompactHistoryRequest) (domain.SessionCompactionResult, error) {
	active := filterActiveTranscript(req.History, req.CompactedBefore)
	keep := cmp.Or(req.KeepRecentMessages, 4)
	if keep < 2 {
		keep = 2
	}
	tokensBefore := estimateTranscriptTokens(req.PriorSummary, active)
	if len(active) <= keep+1 {
		return domain.SessionCompactionResult{
			Compacted:             false,
			RetainedMessages:      len(active),
			EstimatedTokensBefore: tokensBefore,
			EstimatedTokensAfter:  tokensBefore,
			Summary:               req.PriorSummary,
			CompactedBefore:       req.CompactedBefore,
			CompactionCount:       req.CurrentCompactionCount,
			Message:               "当前会话较短，暂无需压缩",
		}, nil
	}
	cut := alignTranscriptCut(active, len(active)-keep)
	if cut <= 0 {
		return domain.SessionCompactionResult{
			Compacted:             false,
			RetainedMessages:      len(active),
			EstimatedTokensBefore: tokensBefore,
			EstimatedTokensAfter:  tokensBefore,
			Summary:               req.PriorSummary,
			CompactedBefore:       req.CompactedBefore,
			CompactionCount:       req.CurrentCompactionCount,
			Message:               "当前会话较短，暂无需压缩",
		}, nil
	}
	older, retained := active[:cut], active[cut:]
	olderWire := transcriptToWireMessages(older)
	model := cmp.Or(strings.TrimSpace(req.Model), strings.TrimSpace(req.ModelCfg.Model))
	turnReq := TurnRequest{
		ReqID:            "compact-" + req.SessionID,
		Atespace:         req.Atespace,
		TaskName:         req.TaskName,
		SessionID:        req.SessionID,
		ModelCfg:         req.ModelCfg,
		Model:            model,
		AuthHeaderName:   req.AuthHeaderName,
		AuthHeaderPrefix: req.AuthHeaderPrefix,
	}
	summary := e.summarizeSegment(ctx, turnReq, model, req.Atespace+":"+req.TaskName+":"+req.SessionID, req.PriorSummary, olderWire)
	cursor := older[len(older)-1].Timestamp.UTC()
	if cursor.IsZero() {
		cursor = time.Now().UTC()
	}
	tokensAfter := estimateTranscriptTokens(summary, retained)
	return domain.SessionCompactionResult{
		Compacted:             true,
		CompactedMessages:     len(older),
		RetainedMessages:      len(retained),
		EstimatedTokensBefore: tokensBefore,
		EstimatedTokensAfter:  tokensAfter,
		Summary:               summary,
		CompactedBefore:       &cursor,
		CompactionCount:       req.CurrentCompactionCount + 1,
		Message:               fmt.Sprintf("已压缩 %d 条早期消息，保留近期 %d 条消息", len(older), len(retained)),
	}, nil
}
