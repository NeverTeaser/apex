package harness

import (
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
)

func filterActiveTranscript(history []domain.TranscriptMessage, compactedBefore *time.Time) []domain.TranscriptMessage {
	if len(history) == 0 {
		return nil
	}
	out := make([]domain.TranscriptMessage, 0, len(history))
	for _, m := range history {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		if strings.TrimSpace(m.Content) == "" && len(m.Artifacts) == 0 {
			continue
		}
		if compactedBefore != nil && !m.Timestamp.IsZero() && !m.Timestamp.After(*compactedBefore) {
			continue
		}
		out = append(out, m)
	}
	return out
}

func alignTranscriptCut(active []domain.TranscriptMessage, cut int) int {
	if cut <= 0 {
		return 0
	}
	if cut >= len(active) {
		cut = len(active) - 1
	}
	// Prefer starting retained messages cleanly on a user boundary.
	for cut < len(active) && strings.ToLower(strings.TrimSpace(active[cut].Role)) != "user" {
		cut++
	}
	if cut >= len(active) {
		cut = len(active) - 1
		for cut > 0 && strings.ToLower(strings.TrimSpace(active[cut].Role)) != "user" {
			cut--
		}
	}
	return cut
}

func transcriptToWireMessages(items []domain.TranscriptMessage) []builtin.LLMMessage {
	msgs := make([]builtin.LLMMessage, 0, len(items))
	for _, m := range items {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		content := strings.TrimSpace(m.Content)
		if role == "assistant" && content == "" && len(m.Messages) > 0 {
			for i := len(m.Messages) - 1; i >= 0; i-- {
				if c := strings.TrimSpace(m.Messages[i].Content); c != "" {
					content = c
					break
				}
			}
		}
		if role == "user" && len(m.Artifacts) > 0 {
			names := make([]string, 0, len(m.Artifacts))
			for _, a := range m.Artifacts {
				if fn := strings.TrimSpace(a.Filename); fn != "" {
					names = append(names, fn)
				}
			}
			if len(names) > 0 && !strings.Contains(content, "[附件") {
				note := "[附件: " + strings.Join(names, ", ") + "]"
				if content != "" {
					content = note + "\n" + content
				} else {
					content = note
				}
			}
		}
		if (role == "user" || role == "assistant") && content != "" {
			// Guard against consecutive same-role assistant rows breaking strict provider role alternation.
			if role == "assistant" && len(msgs) > 0 && msgs[len(msgs)-1].Role == "assistant" {
				msgs[len(msgs)-1].Content += "\n\n" + content
			} else {
				msgs = append(msgs, builtin.LLMMessage{Role: role, Content: content})
			}
		}
	}
	return msgs
}

// buildHistoryMessages converts persisted PostgreSQL transcript messages into wire LLM messages
// purely in memory without ever reading or writing local session.json files (INV-H1/INV-H2).
func buildHistoryMessages(sysPrompt string, history []domain.TranscriptMessage, userMsg string, maxTurns int) []builtin.LLMMessage {
	return buildHistoryMessagesWithSummary(sysPrompt, "", nil, history, userMsg, maxTurns)
}

func buildHistoryMessagesWithSummary(sysPrompt, priorSummary string, compactedBefore *time.Time, history []domain.TranscriptMessage, userMsg string, maxTurns int) []builtin.LLMMessage {
	return buildHistoryMessagesWithAttachments(sysPrompt, priorSummary, compactedBefore, history, userMsg, nil, maxTurns)
}

func buildHistoryMessagesWithAttachments(sysPrompt, priorSummary string, compactedBefore *time.Time, history []domain.TranscriptMessage, userMsg string, userAttachments []builtin.LLMAttachment, maxTurns int) []builtin.LLMMessage {
	active := filterActiveTranscript(history, compactedBefore)
	if maxTurns <= 0 {
		maxTurns = 30
	}
	maxHistMsgs := maxTurns * 2
	if len(active) > maxHistMsgs {
		cut := alignTranscriptCut(active, len(active)-maxHistMsgs)
		active = active[cut:]
	} else if len(active) > 0 && strings.ToLower(strings.TrimSpace(active[0].Role)) != "user" {
		start := 0
		for start < len(active) && strings.ToLower(strings.TrimSpace(active[start].Role)) != "user" {
			start++
		}
		active = active[start:]
	}

	msgs := make([]builtin.LLMMessage, 0, len(active)+3)
	if strings.TrimSpace(sysPrompt) != "" {
		msgs = append(msgs, builtin.LLMMessage{Role: "system", Content: sysPrompt})
	}
	if strings.TrimSpace(priorSummary) != "" {
		msgs = append(msgs, formatSummaryMessage(priorSummary))
	}
	msgs = append(msgs, transcriptToWireMessages(active)...)
	msgs = append(msgs, builtin.LLMMessage{Role: "user", Content: userMsg, Attachments: userAttachments})
	return msgs
}
