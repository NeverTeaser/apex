package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type runLiveSnapshot struct {
	Runner    string               `json:"runner,omitempty"`
	MessageID string               `json:"message_id,omitempty"`
	Content   string               `json:"content,omitempty"`
	Messages  []domain.TurnMessage `json:"messages,omitempty"`
	Thinking  string               `json:"thinking,omitempty"`
	Step      int                  `json:"step,omitempty"`
	LastSeq   int                  `json:"last_seq,omitempty"`
	UpdatedAt time.Time            `json:"updated_at"`
}

func runLiveRedisKey(runID string) string {
	return "runlive:" + strings.TrimSpace(runID)
}

func buildLiveRunSnapshot(snap domain.TranscriptMessage, seq int, now time.Time) *runLiveSnapshot {
	content, _ := truncateRunes(snap.Content, 4000)
	thinking, step := "", 0
	for i := len(snap.Steps) - 1; i >= 0; i-- {
		if snap.Steps[i].Kind == "thinking" && strings.TrimSpace(snap.Steps[i].Content) != "" {
			thinking, _ = truncateRunes(strings.TrimSpace(snap.Steps[i].Content), 1200)
			step = snap.Steps[i].Step
			break
		}
	}
	if strings.TrimSpace(content) == "" && thinking == "" && len(snap.Messages) == 0 {
		return nil
	}
	return &runLiveSnapshot{
		Runner: snap.Runner, Content: content, Messages: slices.Clone(snap.Messages), Thinking: thinking,
		Step: step, LastSeq: seq, UpdatedAt: now,
	}
}

func (s *HubService) saveLiveRunSnapshot(runID string, snap runLiveSnapshot) {
	if s.redis == nil || strings.TrimSpace(runID) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_ = s.redis.SetJSON(ctx, runLiveRedisKey(runID), snap, 5*time.Minute)
}

func (s *HubService) clearLiveRunSnapshot(runID string) {
	if s.redis == nil || strings.TrimSpace(runID) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_ = s.redis.DeleteCache(ctx, runLiveRedisKey(runID))
}

func (s *HubService) loadLiveRunSnapshot(ctx context.Context, runID string) (runLiveSnapshot, bool) {
	if strings.TrimSpace(runID) == "" {
		return runLiveSnapshot{}, false
	}
	// Fast path: in-process memory cache avoids any Redis round-trip when handled on the same replica.
	if entry, ok := s.activeTurnCache.Get(runID); ok && entry != nil {
		entry.mu.Lock()
		now := time.Now().UTC()
		snap := entry.tb.Snapshot(now)
		seq, lastAct := entry.lastSeq, nonZeroTime(entry.lastActivity, now)
		entry.mu.Unlock()
		if live := buildLiveRunSnapshot(snap, seq, lastAct); live != nil {
			return *live, true
		}
		return runLiveSnapshot{Runner: snap.Runner, LastSeq: seq, UpdatedAt: lastAct}, true
	}
	if s.redis == nil {
		return runLiveSnapshot{}, false
	}
	rctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	var live runLiveSnapshot
	ok, err := s.redis.GetJSON(rctx, runLiveRedisKey(runID), &live)
	if err != nil || !ok {
		return runLiveSnapshot{}, false
	}
	return live, true
}

func (s *HubService) liveCatchupEvents(ctx context.Context, runID string) []domain.RunEventRecord {
	live, ok := s.loadLiveRunSnapshot(ctx, runID)
	if !ok {
		return nil
	}
	ts := nonZeroTime(live.UpdatedAt, time.Now().UTC())
	var out []domain.RunEventRecord
	if live.Thinking != "" {
		out = append(out, domain.RunEventRecord{
			Seq: 0, RunID: runID, EventType: protocol.EventThinking, CreatedAt: ts,
			Event: protocol.BridgeEvent{Type: protocol.EventThinking, ReqID: runID, Step: live.Step, Content: live.Thinking, Timestamp: ts},
		})
	}
	hasFinal := false
	for _, msg := range live.Messages {
		if msg.Kind == "final" {
			hasFinal = true
		}
		out = append(out, domain.RunEventRecord{
			Seq: 0, RunID: runID, EventType: protocol.EventMessageCommit, CreatedAt: nonZeroTime(msg.Timestamp, ts),
			Event: protocol.BridgeEvent{Type: protocol.EventMessageCommit, ReqID: runID, Step: msg.Step, MessageID: msg.ID, MessageKind: msg.Kind, Content: msg.Content, Timestamp: nonZeroTime(msg.Timestamp, ts)},
		})
	}
	if !hasFinal && strings.TrimSpace(live.Content) != "" {
		out = append(out, domain.RunEventRecord{
			Seq: 0, RunID: runID, EventType: protocol.EventDelta, CreatedAt: ts,
			Event: protocol.BridgeEvent{Type: protocol.EventDelta, ReqID: runID, MessageID: live.MessageID, Content: live.Content, Timestamp: ts},
		})
	}
	return out
}

func (s *HubService) enrichLiveRunForTrace(ctx context.Context, r *domain.AgentRun, dbEvents []domain.RunEventRecord) ([]domain.RunEventRecord, []domain.TraceSpan) {
	if r == nil || r.Status != "running" {
		return dbEvents, nil
	}
	now := time.Now().UTC()
	if !r.CreatedAt.IsZero() {
		r.DurationMs = max(r.DurationMs, max(int64(0), now.Sub(r.CreatedAt).Milliseconds()))
	}
	live, ok := s.loadLiveRunSnapshot(ctx, r.ID)
	if !ok {
		return dbEvents, nil
	}
	if r.Content == "" && strings.TrimSpace(live.Content) != "" {
		r.Content = live.Content
	}
	if r.Runner == "" && live.Runner != "" {
		r.Runner = live.Runner
	}
	var extra []domain.TraceSpan
	base := nonZeroTime(r.CreatedAt, now)
	end := nonZeroTime(live.UpdatedAt, now)
	offsetMs := max(int64(0), end.Sub(base).Milliseconds())
	if live.Thinking != "" {
		extra = append(extra, domain.TraceSpan{
			ID: fmt.Sprintf("%s-live-think", r.ID), Kind: "thinking", Step: live.Step,
			Name: "模型思考中", Status: "running", StartAt: end, EndAt: now,
			OffsetMs: offsetMs, DurationMs: max(int64(1), now.Sub(end).Milliseconds()),
			Output: live.Thinking,
		})
	}
	hasPersistedFinal := slices.ContainsFunc(dbEvents, func(rec domain.RunEventRecord) bool {
		return (rec.EventType == protocol.EventMessageCommit && rec.Event.MessageKind == "final") ||
			(rec.EventType == protocol.EventStatus && rec.Event.Phase == "llm_step" && anyInt64(rec.Event.Meta["tool_calls"]) == 0 && (anyInt64(rec.Event.Meta["response_chars"]) > 0 || strings.TrimSpace(strVal(rec.Event.Meta["response_preview"])) != ""))
	})
	if !hasPersistedFinal && strings.TrimSpace(live.Content) != "" {
		preview, charLen := truncateRunes(live.Content, 2000)
		extra = append(extra, domain.TraceSpan{
			ID: fmt.Sprintf("%s-live-resp", r.ID), Kind: "response",
			Name: fmt.Sprintf("生成回复中 · %d 字", charLen), Status: "running",
			StartAt: end, EndAt: now, OffsetMs: offsetMs,
			DurationMs: max(int64(1), now.Sub(end).Milliseconds()),
			Output:     preview,
		})
	}
	return dbEvents, extra
}

func (s *HubService) notifyParentSubAgentStarted(ns, parentRunID, childRunID, workerTask, targetAgentID, targetName, template string) {
	if s.hub == nil || strings.TrimSpace(parentRunID) == "" || strings.TrimSpace(childRunID) == "" {
		return
	}
	label := cmp.Or(strings.TrimSpace(targetName), strings.TrimSpace(workerTask), strings.TrimSpace(template), "sub-agent")
	ev := protocol.BridgeEvent{
		Type:     protocol.EventStatus,
		Atespace: ns,
		ReqID:    strings.TrimSpace(parentRunID),
		Phase:    "subagent_start",
		Summary:  fmt.Sprintf("正在执行子智能体 %s", label),
		Meta: map[string]any{
			"child_run_id":      strings.TrimSpace(childRunID),
			"worker_task":       strings.TrimSpace(workerTask),
			"target_agent_id":   strings.TrimSpace(targetAgentID),
			"target_agent_name": strings.TrimSpace(targetName),
			"template":          strings.TrimSpace(template),
		},
	}
	s.emitRunEvent(ev, 0, time.Now().UTC())
}

type openToolSpan struct {
	idx, step  int
	name       string
	toolCallID string
	startAt    time.Time
}

func matchOpenToolSpan(open []openToolSpan, step int, tool, toolCallID string) int {
	if toolCallID != "" {
		if m := slices.IndexFunc(open, func(ot openToolSpan) bool {
			return ot.toolCallID == toolCallID
		}); m >= 0 {
			return m
		}
	}
	if step > 0 {
		if m := slices.IndexFunc(open, func(ot openToolSpan) bool {
			return ot.step == step && (ot.name == tool || tool == "")
		}); m >= 0 {
			return m
		}
	}
	return slices.IndexFunc(open, func(ot openToolSpan) bool {
		return ot.name == tool || tool == ""
	})
}
