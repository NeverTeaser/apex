package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestListGlobalSessionsExcludesCollabOnlySessions(t *testing.T) {
	s := isolatedStore(t)()
	ctx, h := context.Background(), pgT{t}

	now := time.Now().UTC()
	h.noErr(s.UpsertSessionConfig(ctx, "default", "planner", "sess-root", domain.SessionConfig{
		Title:            "Root Session",
		SystemPromptMode: "append",
	}))
	h.noErr(s.CreateRun(ctx, domain.AgentRun{
		ID:        "run-root",
		Atespace:  "default",
		TaskName:  "planner",
		SessionID: "sess-root",
		Source:    domain.RunSourceUIChat,
		Status:    "completed",
		Prompt:    "hello",
		CreatedAt: now,
	}))
	// Sub-agent collab-only session with transcript should be hidden when sessionID is empty.
	h.noErr(s.CreateRun(ctx, domain.AgentRun{
		ID:          "run-child",
		ParentRunID: "run-root",
		Atespace:    "default",
		TaskName:    "worker",
		SessionID:   "sub-only",
		Source:      domain.RunSourceCollab,
		Status:      "completed",
		Prompt:      "delegate",
		CreatedAt:   now,
	}))
	h.noErr(s.AppendTranscriptTurn(ctx, "default", "worker", "sub-only",
		domain.TranscriptMessage{Role: "user", Content: "delegate", Timestamp: now},
		domain.TranscriptMessage{Role: "assistant", Content: "done", Timestamp: now},
	))

	rows, err := s.ListGlobalSessions(ctx, "default", "", "", "", 50, 0)
	h.noErr(err)
	if len(rows) != 1 || rows[0].TaskName != "planner" || rows[0].SessionID != "sess-root" {
		t.Fatalf("unexpected sessions: %+v", rows)
	}

	// Verify explicit query filter and end_user_id path compile cleanly.
	euCtx := domain.WithEndUserID(ctx, "u-1")
	_, err = s.ListGlobalSessions(euCtx, "default", "", "", "root", 50, 0)
	h.noErr(err)

	_, err = s.ListRuns(ctx, domain.RunFilter{Atespace: "default", RootOnly: true, Limit: 20})
	h.noErr(err)
	_, err = s.GetRunStats(ctx, "default", "", "24h", nil)
	h.noErr(err)
}
