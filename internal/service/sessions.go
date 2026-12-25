package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
)

func (s *HubService) ListTaskSessions(ctx context.Context, atespace, task string) ([]domain.TaskSessionSummary, error) {
	return withTask(ctx, s, atespace, task, false, func(ns string) ([]domain.TaskSessionSummary, error) {
		eu := domain.EndUserIDFrom(ctx)
		if s.meta == nil {
			return []domain.TaskSessionSummary{{SessionID: "default", EndUserID: eu}}, nil
		}
		sessions, err := wrapUp(s.meta.ListTaskSessions(ctx, ns, task))
		if err != nil {
			return nil, err
		}
		if eu != "" {
			euPrefix, scoped := EndUserSessionPrefix(eu), make([]domain.TaskSessionSummary, 0, len(sessions))
			for _, item := range sessions {
				if trimmed, ok := strings.CutPrefix(item.SessionID, euPrefix); ok && trimmed != "" {
					item.SessionID, item.EndUserID = trimmed, eu
					scoped = append(scoped, item)
				} else if item.EndUserID == eu {
					scoped = append(scoped, item)
				}
			}
			sessions = scoped
		}
		for i := range sessions {
			sessions[i].ExtraEnv = maskSessionExtraEnv(sessions[i].ExtraEnv)
		}
		if !slices.ContainsFunc(sessions, func(it domain.TaskSessionSummary) bool { return it.SessionID == "default" }) {
			sessions = append([]domain.TaskSessionSummary{{SessionID: "default", EndUserID: eu}}, sessions...)
		}
		return sessions, nil
	})
}

func (s *HubService) CreateTaskSession(ctx context.Context, atespace, task, sessionID, title string) (domain.TaskSessionSummary, error) {
	return s.CreateTaskSessionWithConfig(ctx, atespace, task, domain.CreateSessionRequest{SessionID: sessionID, Title: title})
}

func (s *HubService) CreateTaskSessionWithConfig(ctx context.Context, atespace, task string, req domain.CreateSessionRequest) (domain.TaskSessionSummary, error) {
	return withTask(ctx, s, atespace, task, false, func(ns string) (domain.TaskSessionSummary, error) {
		if err := s.EnsureTaskExists(ctx, ns, task); err != nil {
			return domain.TaskSessionSummary{}, err
		}
		cleanSID, mappedSID, err := MapEndUserSessionID(ctx, defaultStr(req.SessionID, "sess-"+strings.TrimPrefix(NewReqID(), "req-")[:8]))
		if err != nil {
			return domain.TaskSessionSummary{}, err
		}
		cfg, err := s.validateAndNormalizeSessionConfig(ctx, ns, task, domain.SessionConfig{
			Title:               req.Title,
			WorkspaceName:       req.WorkspaceName,
			SandboxIsolation:    req.SandboxIsolation,
			MemoryIDs:           req.MemoryIDs,
			EnvProfileIDs:       req.EnvProfileIDs,
			ExtraEnv:            req.ExtraEnv,
			SkillIDs:            req.SkillIDs,
			MCPBindings:         req.MCPBindings,
			SystemPrompt:        req.SystemPrompt,
			SystemPromptMode:    req.SystemPromptMode,
			CollabEnabled:       req.CollabEnabled,
			CollabAllowedAgents: req.CollabAllowedAgents,
			ModelConfigID:       req.ModelConfigID,
			ReasoningEffort:     req.ReasoningEffort,
			MaxSteps:            req.MaxSteps,
		}, nil)
		if err != nil {
			return domain.TaskSessionSummary{}, err
		}
		out := domain.TaskSessionSummary{
			SessionID:           cleanSID,
			Title:               cfg.Title,
			EndUserID:           domain.EndUserIDFrom(ctx),
			WorkspaceName:       cfg.WorkspaceName,
			SandboxIsolation:    cfg.SandboxIsolation,
			MemoryIDs:           cfg.MemoryIDs,
			EnvProfileIDs:       cfg.EnvProfileIDs,
			ExtraEnv:            maskSessionExtraEnv(cfg.ExtraEnv),
			SkillIDs:            cfg.SkillIDs,
			MCPBindings:         cfg.MCPBindings,
			SystemPrompt:        cfg.SystemPrompt,
			SystemPromptMode:    cfg.SystemPromptMode,
			CollabEnabled:       cfg.CollabEnabled,
			CollabAllowedAgents: cfg.CollabAllowedAgents,
			ModelConfigID:       cfg.ModelConfigID,
			ReasoningEffort:     cfg.ReasoningEffort,
			MaxSteps:            cfg.MaxSteps,
			LastUpdatedAt:       time.Now().UTC(),
		}
		if scStore, ok := s.meta.(sessionConfigStore); ok {
			err = errUp(scStore.UpsertSessionConfig(ctx, ns, task, mappedSID, cfg))
		} else if s.meta != nil {
			err = errUp(s.meta.UpsertTaskSession(ctx, ns, task, mappedSID, cfg.Title))
		}
		return out, err
	})
}

func (s *HubService) GetTaskSessionConfig(ctx context.Context, atespace, task, sessionID string) (domain.SessionConfig, error) {
	return withTask(ctx, s, atespace, task, false, func(ns string) (domain.SessionConfig, error) {
		_, mappedSID, err := MapEndUserSessionID(ctx, sessionID)
		if err != nil {
			return domain.SessionConfig{}, err
		}
		scStore, ok := s.meta.(sessionConfigStore)
		if !ok {
			return domain.SessionConfig{}, nil
		}
		cfg, err := wrapUp(scStore.GetSessionConfig(ctx, ns, task, mappedSID))
		if err != nil || cfg == nil {
			return domain.SessionConfig{}, err
		}
		cfg.ExtraEnv = maskSessionExtraEnv(cfg.ExtraEnv)
		return *cfg, nil
	})
}

func (s *HubService) UpdateTaskSessionConfig(ctx context.Context, atespace, task, sessionID string, req domain.SessionConfig) (domain.SessionConfig, error) {
	return withTask(ctx, s, atespace, task, false, func(ns string) (domain.SessionConfig, error) {
		if err := s.EnsureTaskExists(ctx, ns, task); err != nil {
			return domain.SessionConfig{}, err
		}
		_, mappedSID, err := MapEndUserSessionID(ctx, sessionID)
		if err != nil {
			return domain.SessionConfig{}, err
		}
		scStore, ok := s.meta.(sessionConfigStore)
		if !ok {
			return domain.SessionConfig{}, errUnavail("会话配置需要 PostgreSQL 存储支持")
		}
		prev, _ := scStore.GetSessionConfig(ctx, ns, task, mappedSID)
		cfg, err := s.validateAndNormalizeSessionConfig(ctx, ns, task, req, prev)
		if err != nil {
			return domain.SessionConfig{}, err
		}
		if err := scStore.UpsertSessionConfig(ctx, ns, task, mappedSID, cfg); err != nil {
			return domain.SessionConfig{}, errUp(err)
		}
		cfg.ExtraEnv = maskSessionExtraEnv(cfg.ExtraEnv)
		return cfg, nil
	})
}

func (s *HubService) DeleteTaskSession(ctx context.Context, atespace, task, sessionID string) error {
	if ns, err := s.taskScope(ctx, atespace, task, false); err != nil {
		return err
	} else if cleanSID, mappedSID, err := MapEndUserSessionID(ctx, sessionID); err != nil {
		return err
	} else if cleanSID == "default" {
		return s.ClearTranscript(ctx, ns, task, "default")
	} else {
		if ls, ok := s.lazySandboxStore(); ok && s.ax != nil {
			if sbTask, gerr := ls.GetSessionSandbox(ctx, ns, task, mappedSID); gerr == nil && sbTask != "" {
				s.hub.DisconnectBridge(ns, sbTask)
				_ = s.ax.DeleteTask(ctx, ns, sbTask)
			}
		}
		if s.meta != nil {
			if err := s.meta.DeleteTaskSession(ctx, ns, task, mappedSID); err != nil {
				return errUp(err)
			}
		}
		if s.store != nil {
			_ = s.store.DeleteObject(ctx, transcriptKey(ns, task, mappedSID))
			s.deleteSessionSnapshotObject(ctx, ns, task, mappedSID)
		}
		return nil
	}
}

func (s *HubService) LoadTranscript(ctx context.Context, atespace, task, sessionID string) []domain.TranscriptMessage {
	ns, err := s.taskScope(ctx, atespace, task, false)
	if err != nil {
		return []domain.TranscriptMessage{}
	}
	_, sid, err := MapEndUserSessionID(ctx, sessionID)
	sid = pick(err != nil, "default", sid)
	if s.meta != nil {
		if msgs, err := s.meta.ListTranscript(ctx, ns, task, sid, 100); err == nil {
			s.enrichTranscriptWithRuns(ctx, ns, task, sid, msgs)
			return msgs
		}
	}
	var msgs []domain.TranscriptMessage
	_ = s.loadJSON(ctx, transcriptKey(ns, task, sid), &msgs)
	return nonNil(msgs)
}

func (s *HubService) SaveTurnBackground(atespace, task, sessionID, userMsg string, started time.Time, assistant domain.TranscriptMessage) {
	withTimeout(context.Background(), 5*time.Second, func(ctx context.Context) {
		ns, sid, err := s.normalizeAtespace(atespace), "", error(nil)
		sid, err = NormalizeSessionID(sessionID)
		sid, uMsg := pick(err != nil, "default", sid), domain.TranscriptMessage{Role: "user", Content: userMsg, Timestamp: started.UTC()}
		if s.meta != nil {
			_ = s.meta.AppendTranscriptTurn(ctx, ns, task, sid, uMsg, assistant)
		} else if s.store != nil {
			msgs := append(s.LoadTranscript(ctx, ns, task, sid), uMsg, assistant)
			_ = s.saveJSON(ctx, transcriptKey(ns, task, sid), msgs[max(0, len(msgs)-100):])
		}
	})
}

func (s *HubService) ClearTranscript(ctx context.Context, atespace, task, sessionID string) error {
	ns, err := s.taskScope(ctx, atespace, task, false)
	if err != nil {
		return err
	}
	_, sid, err := MapEndUserSessionID(ctx, sessionID)
	if err == nil && s.meta != nil {
		err = s.meta.ClearTranscript(ctx, ns, task, sid)
		if err == nil {
			if cs, ok := s.meta.(sessionCompactionStore); ok {
				_ = cs.ClearSessionCompaction(ctx, ns, task, sid)
			}
		}
	}
	if err == nil && s.store != nil {
		err = s.store.DeleteObject(ctx, transcriptKey(ns, task, sid))
	}
	return err
}

// CompactTaskSession explicitly summarizes earlier conversation messages for a built-in Harness
// session and persists the rolling compaction cursor in PostgreSQL.
func (s *HubService) CompactTaskSession(ctx context.Context, atespace, task, sessionID string, keepRecentTurns int) (domain.SessionCompactionResult, error) {
	return withTask(ctx, s, atespace, task, false, func(ns string) (domain.SessionCompactionResult, error) {
		if s.harness == nil || s.meta == nil {
			return domain.SessionCompactionResult{}, errUnavail("会话上下文压缩需要启用内置 Harness 与 PostgreSQL")
		}
		ha, err := s.getHarnessAgent(ctx, ns, task)
		if err != nil {
			return domain.SessionCompactionResult{}, errUp(err)
		}
		if ha == nil {
			return domain.SessionCompactionResult{}, errInvalid("当前仅内置默认运行时（Harness）支持控制面上下文压缩")
		}
		_, mappedSID, err := MapEndUserSessionID(ctx, defaultStr(sessionID, "default"))
		if err != nil {
			return domain.SessionCompactionResult{}, err
		}
		var sessModelCfgID, priorSummary string
		var compactedBefore *time.Time
		var compactCount int
		if scStore, ok := s.meta.(sessionConfigStore); ok {
			if sc, gerr := scStore.GetSessionConfig(ctx, ns, ha.Name, mappedSID); gerr == nil && sc != nil {
				sessModelCfgID, priorSummary, compactedBefore, compactCount = sc.ModelConfigID, sc.CompactionSummary, sc.CompactedBefore, sc.CompactionCount
			}
		}
		history, err := s.meta.ListTranscript(ctx, ns, ha.Name, mappedSID, 200)
		if err != nil {
			return domain.SessionCompactionResult{}, errUp(err)
		}
		modelCfg, modelName, hdrName, hdrPrefix := s.resolveDirectModelConfig(ctx, *ha, sessModelCfgID, "", "")
		keepMsgs := 4
		if keepRecentTurns > 0 {
			keepMsgs = min(keepRecentTurns*2, 20)
		}
		res, err := s.harness.CompactHistory(ctx, harness.CompactHistoryRequest{
			Atespace:               ns,
			TaskName:               ha.Name,
			SessionID:              mappedSID,
			ModelCfg:               modelCfg,
			Model:                  modelName,
			AuthHeaderName:         hdrName,
			AuthHeaderPrefix:       hdrPrefix,
			History:                history,
			PriorSummary:           priorSummary,
			CompactedBefore:        compactedBefore,
			KeepRecentMessages:     keepMsgs,
			CurrentCompactionCount: compactCount,
		})
		if err != nil {
			return domain.SessionCompactionResult{}, errUp(err)
		}
		if res.Compacted && res.CompactedBefore != nil {
			if cs, ok := s.meta.(sessionCompactionStore); ok {
				if serr := cs.SaveSessionCompaction(ctx, ns, ha.Name, mappedSID, res.Summary, *res.CompactedBefore); serr != nil {
					return domain.SessionCompactionResult{}, errUp(serr)
				}
			}
		}
		return res, nil
	})
}
