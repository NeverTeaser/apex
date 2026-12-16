package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func TestReview_IsOnlineAndPublishEventRace(t *testing.T) {
	hub := NewSessionHub()
	_, cleanup := hub.RegisterBridge("default", "agent-race", "builtin")
	defer cleanup()

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_, _, _ = hub.IsOnline("default", "agent-race")
				}
			}
		}()
	}
	for i := range 200 {
		runner := "omp"
		if i%2 == 0 {
			runner = "pi"
		}
		hub.PublishEvent(protocol.BridgeEvent{Atespace: "default", Task: "agent-race", ReqID: "r1", Runner: runner, Type: protocol.EventDelta, Content: "x"})
	}
	close(stop)
	wg.Wait()
}

func TestReview_AttachEventSeqDoesNotMutateSharedMeta(t *testing.T) {
	origMeta := map[string]any{"k": "v"}
	ev := protocol.BridgeEvent{Atespace: "default", Task: "t1", ReqID: "r-meta", Type: protocol.EventDelta, Content: "hi", Meta: origMeta}
	attachEventSeq(&ev, 42)
	if _, leaked := origMeta["seq"]; leaked {
		t.Fatalf("attachEventSeq mutated caller Meta map in place: %v", origMeta)
	}
	if ev.Meta["seq"] != 42 || ev.Meta["k"] != "v" {
		t.Fatalf("unexpected cloned meta: %v", ev.Meta)
	}
}

type batchTestMeta struct {
	*testutil.MemMeta
}

func (b *batchTestMeta) AppendRunEventsBatch(ctx context.Context, runID string, events []protocol.BridgeEvent) ([]int, error) {
	seqs := make([]int, len(events))
	for i, ev := range events {
		seq, err := b.AppendRunEvent(ctx, runID, ev)
		if err != nil {
			return nil, err
		}
		seqs[i] = seq
	}
	return seqs, nil
}

func TestReview_RecordBridgeEventsBatchFinalizesBeforeWake(t *testing.T) {
	meta := &batchTestMeta{MemMeta: testutil.NewMemMeta()}
	hub := NewSessionHub()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, hub, nil, "# Spec").WithMetadataStore(meta)
	ctx := context.Background()
	svc.StartRunWithOptions(ctx, StartRunOptions{RunID: "run-batch-1", Atespace: "default", TaskName: "agent-1", Prompt: "hello"})

	done := make(chan string, 1)
	go func() {
		hub.WaitRunDone(ctx, "run-batch-1", 5*time.Second)
		r, err := meta.GetRun(ctx, "run-batch-1")
		if err != nil || r == nil {
			done <- "missing"
			return
		}
		done <- r.Status
	}()
	time.Sleep(15 * time.Millisecond)

	svc.RecordBridgeEventsBatch(ctx, []protocol.BridgeEvent{
		{Atespace: "default", Task: "agent-1", ReqID: "run-batch-1", Type: protocol.EventDelta, Content: "hello world"},
		{Atespace: "default", Task: "agent-1", ReqID: "run-batch-1", Type: protocol.EventDone},
	})
	if st := <-done; st != "completed" {
		t.Fatalf("WaitRunDone woke before FinishRun committed: got status %q, want completed", st)
	}
}

func TestReview_DeleteMethodsNilMetaNoPanic(t *testing.T) {
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "# Spec")
	ctx := context.Background()
	for name, err := range map[string]error{
		"DeleteModelConfig": svc.DeleteModelConfig(ctx, "m1"),
		"DeleteEnvProfile":  svc.DeleteEnvProfile(ctx, "p1"),
		"DeleteSkill":       svc.DeleteSkill(ctx, "s1"),
		"DeleteMCPServer":   svc.DeleteMCPServer(ctx, "mcp1"),
		"DeleteSmartAgent":  svc.DeleteSmartAgent(ctx, "sa1"),
	} {
		if err == nil {
			t.Fatalf("%s with nil meta should return error", name)
		}
	}
}

func TestReview_UpsertGatewayPreservesBearerSpace(t *testing.T) {
	ax := testutil.NewMemAX()
	svc := NewHubService(config.Config{DefaultAtespace: "default", DefaultSecret: "sec-1", PlatformHost: "hub", PlatformPort: 8080}, ax, nil, nil, NewSessionHub(), nil, "# Spec")
	gw, err := svc.UpsertGateway(context.Background(), domain.CreateGatewayRequest{Name: "gw-space", AIHostname: "api.openai.com", HeaderPrefix: "Bearer "})
	if err != nil {
		t.Fatalf("UpsertGateway: %v", err)
	}
	egress := mapObj(gw, "spec")["egress"].([]any)
	rhs := mapObj(asMap(asMap(egress[0])["https"]), "effects")["replaceHeaders"].([]any)
	if got := strVal(asMap(rhs[0])["prefix"]); got != "Bearer " {
		t.Fatalf("expected HeaderPrefix %q, got %q", "Bearer ", got)
	}
}

func TestReview_InvokeTaskCancelPreservesContextCanceled(t *testing.T) {
	hub := NewSessionHub()
	_, cleanup := hub.RegisterBridge("default", "agent-cancel", "builtin")
	defer cleanup()
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, hub, nil, "# Spec")

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	_, err := svc.InvokeTask(ctx, "default", "agent-cancel", domain.InvokeRequest{Message: "hi"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected errors.Is(err, context.Canceled), got %v", err)
	}
}

func TestReview_WaitRunDoneEventlessTerminalAndCleanup(t *testing.T) {
	hub := NewSessionHub()
	hub.MarkRunTerminal("run-eventless", "failed")
	start := time.Now()
	hub.WaitRunDone(context.Background(), "run-eventless", 2*time.Second)
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("WaitRunDone stalled %v after eventless MarkRunTerminal", time.Since(start))
	}

	hub.WaitRunDone(context.Background(), "run-timeout", 15*time.Millisecond)
	hub.runMu.RLock()
	_, leaked := hub.runDone["run-timeout"]
	hub.runMu.RUnlock()
	if leaked {
		t.Fatal("WaitRunDone leaked runDone entry after timeout")
	}
}

func TestReview_GetRunStatsRestrictedReconcilesAllFields(t *testing.T) {
	meta := testutil.NewMemMeta()
	ctx := context.Background()
	meta.Stats = domain.RunStats{
		Atespace:       "default",
		TotalRuns:      10,
		CompletedRuns:  4,
		FailedRuns:     1,
		CanceledRuns:   3,
		RunningRuns:    2,
		SuccessRate:    0.8,
		AvgDurationMs:  2500,
		P50DurationMs:  2000,
		P95DurationMs:  5000,
		MaxDurationMs:  9000,
		InputTokens:    1000,
		OutputTokens:   150,
		TotalTokens:    1150,
		EstimatedCost:  9.1,
		CostByCurrency: map[string]float64{"USD": 9.1},
		ByAgent: []domain.AgentStatsBreakdown{
			{TaskName: "agent-a", TotalRuns: 1, CompletedRuns: 1, InputTokens: 100, OutputTokens: 50, EstimatedCost: 0.1},
			{TaskName: "agent-b", TotalRuns: 9, CompletedRuns: 3, FailedRuns: 1, InputTokens: 900, OutputTokens: 100, EstimatedCost: 9.0},
		},
	}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "# Spec").WithMetadataStore(meta)
	restrictedCtx := domain.WithAuthPrincipal(ctx, domain.AuthPrincipal{
		User: domain.User{ID: "u1", Role: "member"}, AuthType: "api_key", Scopes: []string{"*"}, AllowedAgents: []string{"agent-a"},
	})
	_ = meta.UpsertTenantMember(ctx, "default", "u1", "caller")

	stats, err := svc.GetRunStats(restrictedCtx, "default", "", "", "7d")
	if err != nil {
		t.Fatalf("GetRunStats: %v", err)
	}
	if stats.TotalRuns != 1 || stats.TotalTokens != 150 || stats.CanceledRuns != 0 || stats.RunningRuns != 0 || stats.SuccessRate != 1.0 || stats.AvgDurationMs != 0 || stats.P95DurationMs != 0 || stats.CostByCurrency != nil {
		t.Fatalf("unexpected restricted stats reconciliation: %+v", stats)
	}
}

func TestReview_ArtifactKeyEmptyTaskAndIMDSAndTrimHelpers(t *testing.T) {
	meta := testutil.NewMemMeta()
	_ = meta.UpsertTenantMember(context.Background(), "default", "u1", "caller")
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, testutil.NewMemObj(), NewSessionHub(), nil, "# Spec").WithMetadataStore(meta)
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		User: domain.User{ID: "u1", Role: "member"}, AuthType: "api_key", Scopes: []string{"*"}, AllowedAgents: []string{"agent-a"},
	})
	if _, err := svc.validateArtifactKeyAccess(ctx, "default//secret.txt", false); err == nil {
		t.Fatal("expected empty task segment artifact key to be rejected for non-admin")
	}
	for _, blocked := range []string{"http://169.254.169.254/latest/meta-data", "http://metadata.google.internal/computeMetadata/v1/", "http://[fe80::1]/test"} {
		if _, err := ValidateCallbackURL(blocked); err == nil {
			t.Fatalf("expected IMDS/link-local URL %q to be blocked", blocked)
		}
	}
	got := trimNonEmptyStrings([]string{" -e ", "A=1", "", "-e", "B=2"})
	if len(got) != 4 || got[0] != "-e" || got[2] != "-e" {
		t.Fatalf("trimNonEmptyStrings dropped duplicate flags: %v", got)
	}
}
