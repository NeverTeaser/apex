package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestToolApprovalsIntegration(t *testing.T) {
	ctx, h, s := context.Background(), pgT{t}, isolatedStore(t)()

	// Tool approvals CRUD + CAS decision.
	h.noErr(s.CreateToolApproval(ctx, domain.ToolApproval{
		ID: "apr-pg-1", RunID: "run-1", Atespace: "default", TaskName: "coder",
		ToolName: "run_shell", ToolInput: `{"command":"ls"}`, Status: "pending",
		ExpiresAt: time.Now().UTC().Add(10 * time.Minute),
	}))
	list, err := s.ListToolApprovals(ctx, "default", "pending", "run-1", 10)
	h.noErr(err)
	h.chk(len(list) == 1 && list[0].ID == "apr-pg-1", "list: %+v", list)

	ok1, err := s.DecideToolApproval(ctx, "apr-pg-1", "approved", "alice", "ok")
	h.noErr(err)
	ok2, err := s.DecideToolApproval(ctx, "apr-pg-1", "rejected", "bob", "late")
	h.noErr(err)
	h.chk(ok1 && !ok2, "CAS decision failed: ok1=%v ok2=%v", ok1, ok2)

	got, err := s.GetToolApproval(ctx, "apr-pg-1")
	h.noErr(err)
	h.chk(got != nil && got.Status == "approved" && got.DecisionBy == "alice" && got.DecidedAt != nil, "got: %+v", got)
}
