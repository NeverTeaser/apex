package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestToolApprovalsAndSmartAgentVersionsIntegration(t *testing.T) {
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

	// Smart Agent version snapshots.
	h.noErr(
		s.SaveSmartAgentVersion(ctx, domain.SmartAgentVersion{AgentID: "agt-1", Version: 1, Snapshot: domain.SmartAgent{ID: "agt-1", Name: "V1", SystemPrompt: "p1"}, EditedBy: "alice", ChangeNote: "init"}),
		s.SaveSmartAgentVersion(ctx, domain.SmartAgentVersion{AgentID: "agt-1", Version: 2, Snapshot: domain.SmartAgent{ID: "agt-1", Name: "V2", SystemPrompt: "p2"}, EditedBy: "bob", ChangeNote: "update"}),
	)
	vers, err := s.ListSmartAgentVersions(ctx, "agt-1", 10)
	h.noErr(err)
	h.chk(len(vers) == 2 && vers[0].Version == 2 && vers[1].Version == 1 && vers[1].Snapshot.SystemPrompt == "p1", "vers: %+v", vers)

	v1, err := s.GetSmartAgentVersion(ctx, "agt-1", 1)
	h.noErr(err)
	h.chk(v1 != nil && v1.Snapshot.Name == "V1", "v1: %+v", v1)

	// Approval policies sidecar.
	h.noErr(s.UpsertAgentApprovalTools(ctx, "agt-1", []string{"run_shell", "write_file"}))
	tools, err := s.GetAgentApprovalTools(ctx, "agt-1")
	h.noErr(err)
	h.chk(len(tools) == 2 && tools[0] == "run_shell", "tools: %v", tools)
	h.noErr(s.UpsertAgentApprovalTools(ctx, "agt-1", nil))
	tools, err = s.GetAgentApprovalTools(ctx, "agt-1")
	h.noErr(err)
	h.chk(len(tools) == 0, "expected cleared tools, got %v", tools)
}
