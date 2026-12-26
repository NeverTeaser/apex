package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

func (s *HubService) deleteSwarmWorkerRuntime(ctx context.Context, ns, taskName string) {
	if strings.TrimSpace(taskName) == "" {
		return
	}
	if s.isHarnessAgent(ctx, ns, taskName) {
		_, _ = s.deleteHarnessAgent(ctx, ns, taskName)
		return
	}
	if s.ax != nil {
		s.hub.DisconnectBridge(ns, taskName)
		_ = s.ax.DeleteTask(ctx, ns, taskName)
	}
	if s.meta != nil {
		_ = s.meta.DeleteTaskOwner(ctx, ns, taskName)
	}
}

func (s *HubService) cleanupTeamSwarms(ctx context.Context, teamID string) {
	ss, ok := s.swarmStore()
	if !ok {
		return
	}
	swarms, err := ss.ListSwarms(ctx, "", teamID, 200)
	if err != nil {
		return
	}
	for _, sw := range swarms {
		members, _ := ss.ListSwarmMembers(ctx, sw.ID)
		for _, m := range members {
			if m.ActiveRunID != "" {
				s.cancelSwarmMemberRun(ctx, sw.Atespace, m.TaskName, m.ActiveRunID, "团队已删除")
			}
			if m.Role == "worker" {
				s.deleteSwarmWorkerRuntime(ctx, sw.Atespace, m.TaskName)
			}
		}
		s.clearSwarmRuntimeState(sw.ID, "")
	}
	_ = ss.DeleteSwarmsByTeam(ctx, teamID)
}

func (s *HubService) swarmBoardMessagesForSession(ctx context.Context, teamID, sessionID string, limit int) ([]domain.TeamBoardMessage, bool) {
	ss, ok := s.swarmStore()
	if !ok || strings.TrimSpace(teamID) == "" || strings.HasPrefix(teamID, "global") {
		return nil, false
	}
	sid := defaultStr(strings.TrimSpace(sessionID), "default")
	sw, err := ss.GetSwarmByTeamSession(ctx, teamID, sid)
	if err != nil || sw == nil {
		return nil, false
	}
	posts, err := ss.ListSwarmPosts(ctx, sw.ID, 0, clampPosInt(limit, 100, 600))
	if err != nil {
		return nil, false
	}
	out := make([]domain.TeamBoardMessage, 0, len(posts))
	for _, p := range posts {
		kind := p.Kind
		switch kind {
		case "":
			kind = "note"
		case "brief":
			kind = "delegate"
		case "done":
			if p.Agent == domain.SwarmCoordinator {
				kind = "summary"
			} else {
				kind = "result"
			}
		}
		to := strings.Join(p.To, ", ")
		if p.All {
			to = "all"
		}
		out = append(out, domain.TeamBoardMessage{
			ID:         fmt.Sprintf("%s#%d", sw.ID, p.Seq),
			TeamID:     teamID,
			SessionID:  sid,
			Kind:       kind,
			From:       p.Agent,
			To:         to,
			Content:    p.Text,
			Artifacts:  p.Artifacts,
			DurationMs: p.DurationMs,
			Timestamp:  p.Time,
		})
	}
	return out, true
}

func (s *HubService) mergeSwarmTeamSessions(ctx context.Context, teamID string, legacy []domain.TeamSessionSummary) []domain.TeamSessionSummary {
	ss, ok := s.swarmStore()
	if !ok {
		return legacy
	}
	swarms, err := ss.ListSwarms(ctx, "", teamID, 50)
	if err != nil || len(swarms) == 0 {
		return legacy
	}
	bySID := make(map[string]domain.TeamSessionSummary, len(legacy)+len(swarms))
	for _, item := range legacy {
		bySID[item.SessionID] = item
	}
	for _, sw := range swarms {
		if sw.SessionID == "" {
			continue
		}
		posts, _ := ss.ListSwarmPosts(ctx, sw.ID, 0, 200)
		rounds := 0
		for _, p := range posts {
			if p.Kind == "goal" {
				rounds++
			}
		}
		status := "running"
		if sw.Done != nil {
			status = "completed"
		} else if time.Since(sw.UpdatedAt) > 15*time.Minute {
			status = "completed"
		}
		bySID[sw.SessionID] = domain.TeamSessionSummary{
			SessionID:      sw.SessionID,
			Title:          clipStr(sw.Title, 80),
			Status:         status,
			RoundCount:     max(rounds, 1),
			MessageCount:   len(posts),
			LastActivityAt: sw.UpdatedAt,
			CreatedAt:      sw.CreatedAt,
		}
	}
	out := make([]domain.TeamSessionSummary, 0, len(bySID))
	for _, v := range bySID {
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b domain.TeamSessionSummary) int { return b.LastActivityAt.Compare(a.LastActivityAt) })
	return out
}

func clampPosInt(v, def, maxV int) int {
	if v <= 0 {
		return def
	}
	return min(v, maxV)
}

// runTeamSwarm executes RunTeam via the Swarm engine while preserving TeamRunResponse compatibility.
func (s *HubService) runTeamSwarm(ctx context.Context, team domain.AgentTeam, req domain.RunTeamRequest) (map[string]any, error) {
	sid := defaultStr(strings.TrimSpace(req.SessionID), "default")
	started := time.Now()
	startRes, err := s.StartSwarm(ctx, domain.SwarmStartRequest{
		TeamID:    team.ID,
		SessionID: sid,
		Goal:      req.Goal,
	})
	if err != nil {
		return nil, err
	}
	swarmID, _ := startRes["swarm_id"].(string)
	if req.Async {
		return map[string]any{
			"status":       "running",
			"swarm_id":     swarmID,
			"session_id":   sid,
			"team":         team,
			"callback_url": req.CallbackURL,
		}, nil
	}
	timeoutSec := min(pick(req.TimeoutSeconds > 0, req.TimeoutSeconds, 600), 900)
	timer := time.NewTimer(time.Duration(timeoutSec) * time.Second)
	defer timer.Stop()
	ss, _ := s.swarmStore()
	for {
		ch, unsub := s.subscribeSwarmWait(swarmID)
		sw, _ := ss.GetSwarm(ctx, swarmID)
		if sw != nil && sw.Done != nil {
			unsub()
			snap, _ := s.GetSwarmSnapshot(ctx, swarmID, "", "", "")
			content := sw.Done.Summary
			var arts []protocol.ArtifactInfo
			for i := len(snap.Posts) - 1; i >= 0; i-- {
				if snap.Posts[i].Seq == sw.Done.Seq {
					arts = snap.Posts[i].Artifacts
					break
				}
			}
			res := domain.InvokeResult{
				Task:       team.LeaderTask,
				Atespace:   team.Atespace,
				Status:     "completed",
				Runner:     team.LeaderRunner,
				SessionID:  sid,
				Content:    content,
				Artifacts:  nonNil(arts),
				DurationMs: time.Since(started).Milliseconds(),
			}
			return map[string]any{
				"team":       team,
				"swarm_id":   swarmID,
				"session_id": sid,
				"result":     res,
				"board":      s.GetTeamBoardForSession(ctx, team.ID, sid, 80),
				"swarm":      snap,
			}, nil
		}
		select {
		case <-ch:
			unsub()
		case <-timer.C:
			unsub()
			return nil, errWrap(domain.ErrTimeout, "Swarm 执行超时 (%ds, swarm_id=%s)", timeoutSec, swarmID)
		case <-ctx.Done():
			unsub()
			return nil, ctx.Err()
		}
	}
}
