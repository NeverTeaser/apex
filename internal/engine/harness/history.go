package harness

import (
	"strings"

	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
)

// buildHistoryMessages converts persisted PostgreSQL transcript messages into wire LLM messages
// purely in memory without ever reading or writing local session.json files (INV-H1/INV-H2).
func buildHistoryMessages(sysPrompt string, history []domain.TranscriptMessage, userMsg string, maxTurns int) []builtin.LLMMessage {
	if maxTurns <= 0 {
		maxTurns = 30
	}
	maxHistMsgs := maxTurns * 2
	if len(history) > maxHistMsgs {
		history = history[len(history)-maxHistMsgs:]
	}
	// Start cleanly on a user boundary when truncated.
	start := 0
	for start < len(history) && history[start].Role != "user" {
		start++
	}
	history = history[start:]

	msgs := make([]builtin.LLMMessage, 0, len(history)+2)
	if strings.TrimSpace(sysPrompt) != "" {
		msgs = append(msgs, builtin.LLMMessage{Role: "system", Content: sysPrompt})
	}
	for _, m := range history {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		msgs = append(msgs, builtin.LLMMessage{Role: role, Content: content})
	}
	msgs = append(msgs, builtin.LLMMessage{Role: "user", Content: userMsg})
	return msgs
}
