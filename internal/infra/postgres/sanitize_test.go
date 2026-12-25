package postgres

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestSanitizePGTextAndJSON(t *testing.T) {
	if got := sanitizePGText("clean 正常"); got != "clean 正常" {
		t.Fatalf("clean text mutated: %q", got)
	}
	dirtyText := "a\x00b\xffc"
	cleanText := sanitizePGText(dirtyText)
	if strings.ContainsRune(cleanText, 0) || !utf8.ValidString(cleanText) || !strings.HasPrefix(cleanText, "ab") {
		t.Fatalf("unexpected sanitizePGText result: %q", cleanText)
	}

	steps := []domain.TranscriptStep{{
		Kind:    "tool_result",
		Tool:    "run_shell",
		Content: "ELF\x00header\x00literal:\\u0000:end",
	}}
	raw := mustJSONSlice(steps)
	if strings.Contains(string(raw), `\u0000`) && !strings.Contains(string(raw), `\\u0000`) {
		t.Fatalf("unescaped \\u0000 leaked into JSONB payload: %s", raw)
	}
	var decoded []domain.TranscriptStep
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("sanitized JSON failed to unmarshal: %v (raw=%s)", err, raw)
	}
	if len(decoded) != 1 || decoded[0].Content != `ELFheaderliteral:\u0000:end` {
		t.Fatalf("unexpected decoded content: %+v", decoded)
	}
}
