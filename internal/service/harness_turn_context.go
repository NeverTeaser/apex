package service

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/runner/builtin"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	runMessagesStore interface {
		SaveRunMessages(ctx context.Context, runID string, messages []domain.TurnMessage) error
	}
	redisRunStreamReader interface {
		ReadRunStream(ctx context.Context, runID string, afterSeq, limit int) ([][]byte, error)
	}
	harnessTurnPrep struct {
		sessSysPrompt     string
		sessSysPromptMode string
		sessCollabEnabled *bool
		sessCollabAllowed []string
		compactionSummary string
		compactedBefore   *time.Time
		sessMaxSteps      int
		history           []domain.TranscriptMessage
		modelCfg          bridgecfg.ModelConfig
		modelName         string
		hdrName           string
		hdrPrefix         string
		skills            []harness.SkillDoc
		mcps              []protocol.BridgeRuntimeMCPServer
		llmAtts           []builtin.LLMAttachment
		attErr            error
	}
)

// loadHarnessTurnPrep loads session overrides first and then fans out independent
// I/O (transcript history, model/secret resolution, skills/MCP bindings, attachment downloads)
// concurrently so Turn startup latency is bounded by the slowest single hop.
func (s *HubService) loadHarnessTurnPrep(ctx context.Context, ns, sid string, ha domain.HarnessAgent, dl protocol.DownlinkMessage) harnessTurnPrep {
	var prep harnessTurnPrep
	var sessModelCfgID, sessEffort string
	if scStore, ok := s.meta.(sessionConfigStore); ok {
		if sc, err := scStore.GetSessionConfig(ctx, ns, ha.Name, sid); err == nil && sc != nil {
			sessModelCfgID = sc.ModelConfigID
			prep.sessSysPrompt, prep.sessSysPromptMode = sc.SystemPrompt, sc.SystemPromptMode
			sessEffort, prep.sessMaxSteps = sc.ReasoningEffort, sc.MaxSteps
			prep.sessCollabEnabled, prep.sessCollabAllowed = sc.CollabEnabled, sc.CollabAllowedAgents
			prep.compactionSummary, prep.compactedBefore = sc.CompactionSummary, sc.CompactedBefore
		}
	}
	prep.sessSysPrompt = cmp.Or(strings.TrimSpace(dl.SessionSystemPrompt), strings.TrimSpace(prep.sessSysPrompt))
	prep.sessSysPromptMode = cmp.Or(strings.TrimSpace(dl.SessionSystemPromptMode), strings.TrimSpace(prep.sessSysPromptMode))
	if dl.SessionCollabEnabled != nil {
		prep.sessCollabEnabled = dl.SessionCollabEnabled
	}
	if len(dl.SessionCollabAllowedAgents) > 0 {
		prep.sessCollabAllowed = dl.SessionCollabAllowedAgents
	}
	effectiveEffort := cmp.Or(strings.TrimSpace(dl.ReasoningEffort), strings.TrimSpace(sessEffort))

	var wg sync.WaitGroup
	wg.Go(func() {
		if s.meta != nil {
			maxMsgs := max(ha.ContextMaxTurns*2+20, 120)
			if msgs, err := s.meta.ListTranscript(ctx, ns, ha.Name, sid, maxMsgs); err == nil {
				prep.history = msgs
			}
		}
	})
	wg.Go(func() {
		prep.modelCfg, prep.modelName, prep.hdrName, prep.hdrPrefix = s.resolveDirectModelConfig(ctx, ha, sessModelCfgID, dl.Model, effectiveEffort)
	})
	wg.Go(func() {
		prep.skills, prep.mcps = s.resolveHarnessSkillsAndMCP(ctx, ha, dl)
	})
	if len(dl.Attachments) > 0 {
		wg.Go(func() {
			prep.llmAtts, prep.attErr = s.ResolveAttachmentsForLLM(ctx, ns, dl.Attachments)
		})
	}
	wg.Wait()
	return prep
}

func (s *HubService) saveRunMessagesIfSupported(ctx context.Context, runID string, messages []domain.TurnMessage) {
	if s.meta == nil || len(messages) == 0 {
		return
	}
	if rms, ok := s.meta.(runMessagesStore); ok {
		s.warnErr("save run messages failed", rms.SaveRunMessages(ctx, runID, messages), "run_id", runID)
	}
}

// mergeRunEventsWithRedisStream merges hot Redis Stream events (seq > afterSeq) with PG events
// so cross-replica SSE reconnects never lose buffered progress or coarse events.
func (s *HubService) mergeRunEventsWithRedisStream(ctx context.Context, runID string, afterSeq int, dbEvents []domain.RunEventRecord) []domain.RunEventRecord {
	if s.redis == nil || strings.TrimSpace(runID) == "" {
		return dbEvents
	}
	reader, ok := s.redis.(redisRunStreamReader)
	if !ok {
		return dbEvents
	}
	rctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	rawEntries, err := reader.ReadRunStream(rctx, runID, afterSeq, 2048)
	cancel()
	if err != nil || len(rawEntries) == 0 {
		return dbEvents
	}
	seen := make(map[int]struct{}, len(dbEvents)+len(rawEntries))
	for i := range dbEvents {
		if dbEvents[i].Seq > 0 {
			seen[dbEvents[i].Seq] = struct{}{}
		}
	}
	merged := append(make([]domain.RunEventRecord, 0, len(dbEvents)+len(rawEntries)), dbEvents...)
	for _, raw := range rawEntries {
		var ev protocol.BridgeEvent
		if json.Unmarshal(raw, &ev) != nil {
			continue
		}
		seq := ev.Seq
		if seq <= 0 {
			seq = int(anyInt64(ev.Meta["seq"]))
		}
		if seq <= afterSeq {
			continue
		}
		if _, dup := seen[seq]; dup {
			continue
		}
		seen[seq] = struct{}{}
		ev.Seq = seq
		ts := nonZeroTime(ev.Timestamp, time.Now().UTC())
		merged = append(merged, domain.RunEventRecord{
			RunID:     runID,
			Seq:       seq,
			EventType: ev.Type,
			Event:     ev,
			CreatedAt: ts,
		})
	}
	slices.SortFunc(merged, func(a, b domain.RunEventRecord) int {
		if a.Seq != b.Seq {
			return cmp.Compare(a.Seq, b.Seq)
		}
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	return merged
}

func (s *HubService) hydrateActiveTurnFromLiveSnapshot(ctx context.Context, runID string, entry *cachedRunTurn) {
	if entry == nil || s.redis == nil {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	var live runLiveSnapshot
	ok, err := s.redis.GetJSON(rctx, runLiveRedisKey(runID), &live)
	cancel()
	if err != nil || !ok || live.LastSeq <= entry.lastSeq {
		return
	}
	ts := nonZeroTime(live.UpdatedAt, time.Now().UTC())
	for _, msg := range live.Messages {
		entry.tb.Apply(protocol.BridgeEvent{
			ReqID:       runID,
			Type:        protocol.EventMessageCommit,
			Step:        msg.Step,
			MessageID:   msg.ID,
			MessageKind: msg.Kind,
			Content:     msg.Content,
			Runner:      live.Runner,
			Timestamp:   nonZeroTime(msg.Timestamp, ts),
		})
	}
	if strings.TrimSpace(live.Content) != "" && strings.TrimSpace(entry.tb.Snapshot(ts).Content) == "" {
		entry.tb.Apply(protocol.BridgeEvent{
			ReqID:     runID,
			Type:      protocol.EventDelta,
			Step:      live.Step,
			MessageID: live.MessageID,
			Content:   live.Content,
			Runner:    live.Runner,
			Timestamp: ts,
		})
	}
	entry.lastSeq = max(entry.lastSeq, live.LastSeq)
	entry.lastActivity = nonZeroTime(live.UpdatedAt, entry.lastActivity)
}

func (s *HubService) postTeamBoardForTerminalRun(ctx context.Context, run *domain.AgentRun, status, content string, arts []protocol.ArtifactInfo, errMsg string) {
	if run == nil || run.TeamID == "" {
		return
	}
	team := s.findTeam(ctx, run.TeamID)
	if team == nil {
		return
	}
	isLeader := run.Source != domain.RunSourceCollab && team.LeaderTask == run.TaskName
	to := "user"
	if !isLeader {
		to = defaultStr(run.CallerName, team.LeaderTask)
	}
	boardSID := strings.TrimSpace(run.SessionID)
	if !isLeader {
		boardSID = s.resolveBoardSessionID(ctx, run.ParentRunID, boardSID)
	}
	msg := domain.TeamBoardMessage{SessionID: boardSID, Kind: pick(isLeader, "summary", "result"), From: run.TaskName, To: to, Template: pick(isLeader, "", run.Runner), Content: defaultStr(content, "(无文本输出)"), Artifacts: arts, DurationMs: pick(run.DurationMs > 0, run.DurationMs, max(int64(0), time.Since(run.CreatedAt).Milliseconds()))}
	if status != "completed" {
		msg.Kind, msg.Content, msg.Artifacts = "error", pick(isLeader, "协作执行失败: ", "子 Agent 执行失败: ")+errMsg, nil
	}
	_, _ = s.PostTeamBoard(ctx, run.TeamID, msg)
}
