package service

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/NeverTeaser/apex/internal/domain"
)

// GetSessionTrajectory returns a chronological, single-round-trip trajectory across all turns
// (root runs, spans, recursive sub-agent delegations, and persisted compaction state) for a session.
func (s *HubService) GetSessionTrajectory(ctx context.Context, atespace, taskName, sessionID string, limit int) (domain.SessionTrajectory, error) {
	taskName = strings.TrimSpace(taskName)
	if taskName == "" {
		return domain.SessionTrajectory{}, errInvalid("task is required")
	}
	ns, err := s.authorizeObsScope(ctx, atespace, taskName)
	if err != nil {
		return domain.SessionTrajectory{}, err
	}
	eu := domain.EndUserIDFrom(ctx)
	cleanSID := defaultStr(strings.TrimSpace(sessionID), "default")
	mappedSID := mapEUSession(ctx, eu, cleanSID)
	maxRuns := min(max(limit, 1), 100)
	if limit <= 0 {
		maxRuns = 50
	}

	listRes, err := wrapUp(s.meta.ListRuns(ctx, domain.RunFilter{
		Atespace:  ns,
		TaskName:  taskName,
		SessionID: mappedSID,
		EndUserID: eu,
		RootOnly:  true,
		Limit:     maxRuns,
		Offset:    0,
	}))
	if err != nil {
		return domain.SessionTrajectory{}, err
	}
	if len(listRes.Runs) == 0 {
		// Collab / Swarm sessions (both @coordinator and workers) record runs with source='collab';
		// fall back to all session runs when explicitly inspecting their trajectory.
		listRes, err = wrapUp(s.meta.ListRuns(ctx, domain.RunFilter{
			Atespace:  ns,
			TaskName:  taskName,
			SessionID: mappedSID,
			EndUserID: eu,
			RootOnly:  false,
			Limit:     maxRuns,
			Offset:    0,
		}))
		if err != nil {
			return domain.SessionTrajectory{}, err
		}
	}

	out := domain.SessionTrajectory{
		Atespace:     ns,
		TaskName:     taskName,
		SessionID:    cleanSID,
		Runs:         make([]domain.TraceRunNode, 0, len(listRes.Runs)),
		CostCurrency: "CNY",
	}

	if scStore, ok := s.meta.(sessionConfigStore); ok {
		if cfg, cerr := scStore.GetSessionConfig(ctx, ns, taskName, mappedSID); cerr == nil && cfg != nil {
			out.CompactionSummary = cfg.CompactionSummary
			out.CompactedBefore = cfg.CompactedBefore
			out.CompactionCount = cfg.CompactionCount
		}
	}

	if len(listRes.Runs) == 0 {
		return out, nil
	}

	// Sort oldest-first so the trajectory reads chronologically from turn 1 to latest turn.
	roots := slices.Clone(listRes.Runs)
	slices.SortFunc(roots, func(a, b domain.AgentRun) int {
		if a.CreatedAt.Before(b.CreatedAt) {
			return -1
		}
		if a.CreatedAt.After(b.CreatedAt) {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})

	// Fan out trace resolution with bounded concurrency so multi-turn sessions load in one RTT.
	results := make([]domain.TraceRunNode, len(roots))
	valid := make([]bool, len(roots))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, rootRun := range roots {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, run domain.AgentRun) {
			defer wg.Done()
			defer func() { <-sem }()
			tr, terr := s.GetRunTrace(ctx, run.ID)
			if terr != nil {
				run.SessionID = stripEndUserPrefix(eu, run.SessionID)
				results[idx] = domain.TraceRunNode{Run: run, Spans: []domain.TraceSpan{}}
				valid[idx] = true
				return
			}
			stripTraceNodeEndUser(&tr.Root, eu)
			results[idx] = tr.Root
			valid[idx] = true
		}(i, rootRun)
	}
	wg.Wait()

	var totalDur, totalTok int64
	var totalCost float64
	var toolCalls, subCalls int
	for i := range results {
		if !valid[i] {
			continue
		}
		node := results[i]
		out.Runs = append(out.Runs, node)
		totalDur += max(int64(0), node.Run.DurationMs)
		addNodeTrajectoryMetrics(&node, 0, &totalTok, &totalCost, &out.CostCurrency, &toolCalls, &subCalls)
	}
	out.TotalRuns = len(out.Runs)
	out.SubCallCount = subCalls
	out.ToolCallCount = toolCalls
	out.TotalDurationMs = totalDur
	out.TotalTokens = totalTok
	out.EstimatedCost = roundCost(totalCost)
	return out, nil
}

func stripTraceNodeEndUser(node *domain.TraceRunNode, eu string) {
	if node == nil {
		return
	}
	node.Run.SessionID = stripEndUserPrefix(eu, node.Run.SessionID)
	for i := range node.Children {
		stripTraceNodeEndUser(&node.Children[i], eu)
	}
}

func addNodeTrajectoryMetrics(node *domain.TraceRunNode, depth int, totalTok *int64, totalCost *float64, currency *string, toolCalls, subCalls *int) {
	if node == nil {
		return
	}
	if depth > 0 {
		*subCalls++
	}
	*totalTok += node.Run.InputTokens + node.Run.OutputTokens
	*totalCost += node.Run.EstimatedCost
	if node.Run.CostCurrency != "" && node.Run.EstimatedCost > 0 {
		*currency = node.Run.CostCurrency
	}
	spanTools := 0
	for i := range node.Spans {
		if node.Spans[i].Kind == "tool_call" {
			spanTools++
		}
	}
	*toolCalls += max(spanTools, node.Run.ToolCallCount)
	for i := range node.Children {
		addNodeTrajectoryMetrics(&node.Children[i], depth+1, totalTok, totalCost, currency, toolCalls, subCalls)
	}
}
