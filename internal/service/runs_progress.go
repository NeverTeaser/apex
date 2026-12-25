package service

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service/turn"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type runProgressCacheEntry struct {
	Phase     string    `json:"phase,omitempty"`
	Step      string    `json:"step,omitempty"`
	StepCount int       `json:"step_count,omitempty"`
	Status    string    `json:"status,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func runProgressRedisKey(runID string) string {
	return "runprog:" + runID
}

// syncRunProgress publishes phase/step transitions for running tasks to Redis so peer replicas
// serving run.get or run.list return accurate live status without polling PostgreSQL events.
func (s *HubService) syncRunProgress(ev protocol.BridgeEvent) {
	if s.redis == nil || ev.ReqID == "" {
		return
	}
	// Skip high-frequency token chunks; publish phase transitions, tool calls, status, and terminal states.
	if ev.Type == protocol.EventDelta || ev.Type == protocol.EventThinking || ev.Type == protocol.EventToolOutput {
		return
	}
	phase, sum := turn.SummarizeEvent(ev)
	snap := runProgressCacheEntry{
		Phase:     cmp.Or(ev.Phase, phase),
		Step:      cmp.Or(ev.Summary, sum),
		StepCount: ev.Step,
		Status:    cmp.Or(terminalStatusFor(ev.Type, ev.Meta), "running"),
		UpdatedAt: time.Now().UTC(),
	}
	if s.hub != nil {
		if prog, ok := s.hub.GetRunProgress(ev.ReqID); ok {
			snap.StepCount = max(snap.StepCount, prog.StepCount)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_ = s.redis.SetJSON(ctx, runProgressRedisKey(ev.ReqID), snap, 20*time.Minute)
}

func (s *HubService) loadRemoteRunProgress(ctx context.Context, runID string) (runProgressCacheEntry, bool) {
	if s.redis == nil || runID == "" {
		return runProgressCacheEntry{}, false
	}
	rctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	var snap runProgressCacheEntry
	ok, err := s.redis.GetJSON(rctx, runProgressRedisKey(runID), &snap)
	if err != nil || !ok {
		return runProgressCacheEntry{}, false
	}
	return snap, true
}

func deriveStepCountFromSteps(steps []domain.TranscriptStep) int {
	maxStep, toolCalls := 0, 0
	for i := range steps {
		if steps[i].Step > maxStep {
			maxStep = steps[i].Step
		}
		if steps[i].Kind == "tool_call" {
			toolCalls++
		}
	}
	if maxStep > 0 {
		return maxStep
	}
	if toolCalls > 0 {
		return toolCalls + 1
	}
	if len(steps) > 0 {
		return 1
	}
	return 0
}

func (s *HubService) enrichRunStepSummary(ctx context.Context, run *domain.AgentRun) {
	if run == nil {
		return
	}
	for i := range run.Steps {
		if run.Steps[i].Summary == "" {
			run.Steps[i].Summary = turn.SummarizeStep(run.Steps[i])
		}
	}
	if run.Status == "running" {
		if s.hub != nil {
			if prog, ok := s.hub.GetRunProgress(run.ID); ok {
				run.CurrentPhase = cmp.Or(prog.LastPhase, run.CurrentPhase)
				run.CurrentStep = cmp.Or(prog.LastStep, run.CurrentStep)
				run.StepCount = max(run.StepCount, prog.StepCount)
			}
		}
		if (run.CurrentStep == "" || run.CurrentPhase == "") && s.redis != nil {
			if remote, ok := s.loadRemoteRunProgress(ctx, run.ID); ok {
				run.CurrentPhase = cmp.Or(run.CurrentPhase, remote.Phase)
				run.CurrentStep = cmp.Or(run.CurrentStep, remote.Step)
				run.StepCount = max(run.StepCount, remote.StepCount)
			}
		}
		if run.CurrentPhase == "" {
			run.CurrentPhase = "running"
		}
		if run.CurrentStep == "" {
			run.CurrentStep = "正在执行"
		}
		return
	}
	run.CurrentPhase = run.Status
	if run.StepCount == 0 {
		run.StepCount = deriveStepCountFromSteps(run.Steps)
		if run.StepCount == 0 && run.Status == "completed" && strings.TrimSpace(run.Content) != "" {
			run.StepCount = 1
		}
	}
	if run.StepSummary == "" {
		run.StepSummary = turn.SummarizeTurn(run.Steps, run.Artifacts, run.DurationMs)
	}
}
