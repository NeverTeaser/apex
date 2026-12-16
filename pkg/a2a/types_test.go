package a2a

import (
	"strings"
	"testing"
)

func TestExtractTextAndIsTerminalState(t *testing.T) {
	msg := Message{
		Role: "user",
		Parts: []Part{
			{Text: "  hello world  "},
			{Data: map[string]any{"k": "v"}},
			{URL: "https://example.com/a.pdf", Filename: "report.pdf"},
			{URL: "https://example.com/raw.bin"},
		},
	}
	got := ExtractText(msg)
	for _, want := range []string{
		"hello world",
		`{"k":"v"}`,
		"[file: report.pdf (https://example.com/a.pdf)]",
		"[file: https://example.com/raw.bin]",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in ExtractText output:\n%s", want, got)
		}
	}

	for _, st := range []string{TaskStateCompleted, TaskStateFailed, TaskStateCanceled, TaskStateRejected} {
		if !IsTerminalState(st) {
			t.Fatalf("expected %q to be terminal", st)
		}
	}
	for _, st := range []string{TaskStateSubmitted, TaskStateWorking, ""} {
		if IsTerminalState(st) {
			t.Fatalf("expected %q to be non-terminal", st)
		}
	}
}
