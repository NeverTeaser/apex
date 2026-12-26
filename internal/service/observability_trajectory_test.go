package service

import (
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestGetSessionTrajectoryChronologicalWithSubCallsAndCompaction(t *testing.T) {
	ax, meta, hub := testutil.NewMemAX(), testutil.NewMemMeta(), NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, hub, nil, "").WithMetadataStore(meta)
	ctx := domain.WithAuthPrincipal(t.Context(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})

	t1 := time.Now().UTC().Add(-2 * time.Minute)
	t2 := t1.Add(30 * time.Second)
	t3 := t1.Add(60 * time.Second)
	exitZero := 0

	_ = meta.CreateRun(ctx, domain.AgentRun{
		ID: "run-1", TraceID: "tr-1", Atespace: "default", TaskName: "coder", SessionID: "s1",
		Prompt: "inspect repo", Status: "completed", DurationMs: 1200, InputTokens: 100, OutputTokens: 50,
		CreatedAt: t1, FinishedAt: &t2,
	})
	_, _ = meta.AppendRunEvent(ctx, "run-1", protocol.BridgeEvent{ReqID: "run-1", Type: protocol.EventToolCall, Step: 1, Tool: "run_shell", ToolInput: `{"command":"ls"}`, Timestamp: t1.Add(time.Second)})
	_, _ = meta.AppendRunEvent(ctx, "run-1", protocol.BridgeEvent{ReqID: "run-1", Type: protocol.EventToolResult, Step: 1, Tool: "run_shell", Content: "main.go", ExitCode: &exitZero, Timestamp: t1.Add(2 * time.Second)})

	// Child sub-agent run under run-1
	_ = meta.CreateRun(ctx, domain.AgentRun{
		ID: "run-1-sub", TraceID: "tr-1", ParentRunID: "run-1", Atespace: "default", TaskName: "reviewer", SessionID: "sub-s1",
		Prompt: "review diff", Status: "completed", DurationMs: 500, InputTokens: 60, OutputTokens: 40,
		CreatedAt: t1.Add(3 * time.Second), FinishedAt: &t2,
	})

	// Second turn with compaction status event
	_ = meta.CreateRun(ctx, domain.AgentRun{
		ID: "run-2", TraceID: "tr-2", Atespace: "default", TaskName: "coder", SessionID: "s1",
		Prompt: "continue task", Status: "completed", DurationMs: 800, InputTokens: 80, OutputTokens: 30,
		CreatedAt: t3, FinishedAt: &t3,
	})
	_, _ = meta.AppendRunEvent(ctx, "run-2", protocol.BridgeEvent{
		ReqID: "run-2", Type: protocol.EventStatus, Phase: "compaction",
		Content: "auto compacted", Meta: map[string]any{"summary": "Handoff Summary Goal"}, Timestamp: t3,
	})
	_ = meta.SaveSessionCompaction(ctx, "default", "coder", "s1", "Handoff Summary Goal", t2)

	traj, err := svc.GetSessionTrajectory(ctx, "default", "coder", "s1", 50)
	if err != nil {
		t.Fatalf("GetSessionTrajectory failed: %v", err)
	}
	if traj.TotalRuns != 2 || len(traj.Runs) != 2 {
		t.Fatalf("expected 2 root runs, got %+v", traj)
	}
	if traj.Runs[0].Run.ID != "run-1" || traj.Runs[1].Run.ID != "run-2" {
		t.Fatalf("expected chronological order run-1 then run-2, got %s -> %s", traj.Runs[0].Run.ID, traj.Runs[1].Run.ID)
	}
	if traj.SubCallCount != 1 || traj.ToolCallCount < 1 {
		t.Fatalf("expected sub_call_count=1 and tool_call_count>=1, got sub=%d tool=%d", traj.SubCallCount, traj.ToolCallCount)
	}
	if traj.CompactionSummary != "Handoff Summary Goal" || traj.CompactionCount != 1 {
		t.Fatalf("expected compaction checkpoint metadata, got summary=%q count=%d", traj.CompactionSummary, traj.CompactionCount)
	}
	foundCompaction := false
	for _, sp := range traj.Runs[1].Spans {
		if sp.Kind == "compaction" && sp.Output == "Handoff Summary Goal" {
			foundCompaction = true
		}
	}
	if !foundCompaction {
		t.Fatalf("expected compaction span with summary output, got %+v", traj.Runs[1].Spans)
	}
}

func TestBuildTraceSpansDeduplicatesRepeatedArtifactEvents(t *testing.T) {
	t0 := time.Now().UTC().Add(-10 * time.Second)
	run := domain.AgentRun{ID: "run-art-dedup", CreatedAt: t0}
	events := []domain.RunEventRecord{
		{
			RunID: "run-art-dedup", Seq: 1, EventType: protocol.EventArtifact, CreatedAt: t0.Add(time.Second),
			Event: protocol.BridgeEvent{
				Type: protocol.EventArtifact, Step: 1,
				Artifact: &protocol.ArtifactInfo{Key: "default/bot/report.txt", Filename: "report.txt", Size: 19, DownloadPath: "rpc/v1/files/artifacts/download?key=default%2Fbot%2Freport.txt"},
			},
		},
		{
			RunID: "run-art-dedup", Seq: 2, EventType: protocol.EventArtifact, CreatedAt: t0.Add(2 * time.Second),
			Event: protocol.BridgeEvent{
				Type: protocol.EventArtifact, Step: 1,
				Artifact: &protocol.ArtifactInfo{Key: "default/bot/report.txt", Filename: "report.txt", Size: 42, DownloadPath: "rpc/v1/files/artifacts/download?key=default%2Fbot%2Freport.txt"},
			},
		},
	}
	spans := buildTraceSpans(run, events, nil)
	var artSpans []domain.TraceSpan
	for _, sp := range spans {
		if sp.Kind == "artifact" {
			artSpans = append(artSpans, sp)
		}
	}
	if len(artSpans) != 1 {
		t.Fatalf("expected 1 deduplicated artifact span, got %d: %+v", len(artSpans), artSpans)
	}
	if gotSize, _ := artSpans[0].Meta["size"].(int64); gotSize != 42 {
		t.Fatalf("expected updated artifact size 42, got %+v", artSpans[0].Meta)
	}
}

func TestGetSessionTrajectorySupportsCollabAndSwarmWorkerSessions(t *testing.T) {
	ax, meta, hub := testutil.NewMemAX(), testutil.NewMemMeta(), NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, ax, nil, nil, hub, nil, "").WithMetadataStore(meta)
	ctx := domain.WithAuthPrincipal(t.Context(), domain.AuthPrincipal{User: domain.User{ID: "u1", Username: "admin", Role: "admin"}})

	t1 := time.Now().UTC().Add(-20 * time.Second)
	t2 := t1.Add(4 * time.Second)
	exitZero := 0
	_ = meta.CreateRun(ctx, domain.AgentRun{
		ID: "run-sw-worker-1", TraceID: "tr-sw-1", Atespace: "default", TaskName: "sub-demo-backend", SessionID: "sw-abc-backend",
		Source: domain.RunSourceCollab, CallerType: "swarm", Prompt: "build schema", Status: "completed",
		DurationMs: 4000, InputTokens: 200, OutputTokens: 120, CreatedAt: t1, FinishedAt: &t2,
	})
	_, _ = meta.AppendRunEvent(ctx, "run-sw-worker-1", protocol.BridgeEvent{
		ReqID: "run-sw-worker-1", Type: protocol.EventToolCall, Step: 1, Tool: "write_file", ToolInput: `{"path":"schema.sql"}`, Timestamp: t1.Add(time.Second),
	})
	_, _ = meta.AppendRunEvent(ctx, "run-sw-worker-1", protocol.BridgeEvent{
		ReqID: "run-sw-worker-1", Type: protocol.EventToolResult, Step: 1, Tool: "write_file", Content: "ok", ExitCode: &exitZero, Timestamp: t1.Add(2 * time.Second),
	})

	traj, err := svc.GetSessionTrajectory(ctx, "default", "sub-demo-backend", "sw-abc-backend", 50)
	if err != nil {
		t.Fatalf("GetSessionTrajectory failed: %v", err)
	}
	if traj.TotalRuns != 1 || len(traj.Runs) != 1 || traj.Runs[0].Run.ID != "run-sw-worker-1" {
		t.Fatalf("expected 1 swarm worker run in trajectory, got %+v", traj)
	}
	if traj.ToolCallCount < 1 || traj.TotalTokens != 320 {
		t.Fatalf("expected tool_call_count>=1 and total_tokens=320, got tools=%d tokens=%d", traj.ToolCallCount, traj.TotalTokens)
	}
}
