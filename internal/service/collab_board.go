package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func standaloneBoardID(ns string) string {
	return "global:" + defaultStr(strings.TrimSpace(ns), "default")
}

func teamBoardKey(teamID string) string {
	return teamsPrefix + defaultStr(teamID, "global:default") + "/board.json"
}

func (s *HubService) checkTeamBoardAccess(ctx context.Context, teamID string) (string, error) {
	teamID = strings.TrimSpace(teamID)
	if teamID == "" || teamID == "global" {
		ns := s.activeTenantOf(ctx, "")
		return standaloneBoardID(ns), s.RequireTenantAccess(ctx, ns, "caller")
	}
	if rawNS, ok := strings.CutPrefix(teamID, "global:"); ok {
		ns := s.normalizeAtespace(rawNS)
		if activeNS := domain.ActiveTenantFrom(ctx); activeNS != "" && !strings.EqualFold(ns, activeNS) {
			return "", errForbid("禁止跨租户访问消息板")
		}
		return standaloneBoardID(ns), s.RequireTenantAccess(ctx, ns, "caller")
	}
	_, err := s.requireTeamAccess(ctx, teamID)
	return teamID, err
}

func (s *HubService) CheckTeamBoardAccess(ctx context.Context, teamID string) error {
	_, err := s.checkTeamBoardAccess(ctx, teamID)
	return err
}

func (s *HubService) GetTeamBoard(ctx context.Context, teamID string, limit int) []domain.TeamBoardMessage {
	return s.GetTeamBoardForSession(ctx, teamID, "", limit)
}

func (s *HubService) GetTeamBoardForSession(ctx context.Context, teamID, sessionID string, limit int) []domain.TeamBoardMessage {
	teamID, err := s.checkTeamBoardAccess(ctx, teamID)
	if err != nil {
		return []domain.TeamBoardMessage{}
	}
	sid := strings.TrimSpace(sessionID)
	if sid != "" {
		if msgs, ok := s.swarmBoardMessagesForSession(ctx, teamID, sid, limit); ok {
			return msgs
		}
	}
	if s.meta != nil {
		var msgs []domain.TeamBoardMessage
		var lerr error
		if sid != "" {
			msgs, lerr = s.meta.ListBoardMessagesBySession(ctx, teamID, sid, limit)
		} else {
			msgs, lerr = s.meta.ListBoardMessages(ctx, teamID, limit)
		}
		if lerr == nil {
			if msgs == nil {
				return []domain.TeamBoardMessage{}
			}
			return msgs
		}
	}
	if s.store == nil {
		return []domain.TeamBoardMessage{}
	}
	s.collabMu.Lock()
	defer s.collabMu.Unlock()
	var msgs []domain.TeamBoardMessage
	if !s.loadJSON(ctx, teamBoardKey(teamID), &msgs) || msgs == nil {
		return []domain.TeamBoardMessage{}
	}
	if sid != "" {
		want := defaultStr(sid, "default")
		filtered := make([]domain.TeamBoardMessage, 0, len(msgs))
		for _, m := range msgs {
			if m.Kind == "note" && m.From == "system" {
				continue
			}
			if defaultStr(strings.TrimSpace(m.SessionID), "default") == want {
				filtered = append(filtered, m)
			}
		}
		msgs = filtered
	}
	if limit > 0 && len(msgs) > limit {
		return msgs[len(msgs)-limit:]
	}
	return msgs
}

func (s *HubService) ListTeamSessions(ctx context.Context, teamID string) ([]domain.TeamSessionSummary, error) {
	if _, err := s.requireTeamAccess(ctx, teamID); err != nil {
		return nil, err
	}
	if s.meta != nil {
		items, err := s.meta.ListTeamSessions(ctx, teamID)
		if err != nil {
			return nil, errUp(err)
		}
		if items == nil {
			items = []domain.TeamSessionSummary{}
		}
		return s.mergeSwarmTeamSessions(ctx, teamID, items), nil
	}
	all := s.GetTeamBoard(ctx, teamID, 200)
	type acc struct {
		s        domain.TeamSessionSummary
		lastKind string
	}
	bySID := map[string]*acc{}
	for _, m := range all {
		if m.Kind == "note" && m.From == "system" {
			continue
		}
		sid := defaultStr(strings.TrimSpace(m.SessionID), "default")
		a, ok := bySID[sid]
		if !ok {
			a = &acc{s: domain.TeamSessionSummary{SessionID: sid, CreatedAt: m.Timestamp, LastActivityAt: m.Timestamp}}
			bySID[sid] = a
		}
		a.s.MessageCount++
		if m.Kind == "goal" {
			a.s.RoundCount++
			if a.s.Title == "" {
				a.s.Title = clipStr(strings.TrimSpace(m.Content), 80)
			}
		}
		if m.Timestamp.After(a.s.LastActivityAt) {
			a.s.LastActivityAt = m.Timestamp
		}
		switch m.Kind {
		case "goal", "delegate", "result", "summary", "error":
			a.lastKind = m.Kind
		}
	}
	out := make([]domain.TeamSessionSummary, 0, len(bySID))
	for _, a := range bySID {
		switch a.lastKind {
		case "summary":
			a.s.Status = "completed"
		case "error":
			a.s.Status = "error"
		case "goal", "delegate", "result":
			if time.Since(a.s.LastActivityAt) <= 12*time.Minute {
				a.s.Status = "running"
			} else {
				a.s.Status = "completed"
			}
		default:
			a.s.Status = "completed"
		}
		out = append(out, a.s)
	}
	slices.SortFunc(out, func(a, b domain.TeamSessionSummary) int { return b.LastActivityAt.Compare(a.LastActivityAt) })
	return out, nil
}

func (s *HubService) resolveBoardSessionID(ctx context.Context, parentRunID, fallback string) string {
	if pid := strings.TrimSpace(parentRunID); pid != "" && s.meta != nil {
		if pr, err := s.meta.GetRun(ctx, pid); err == nil && pr != nil && strings.TrimSpace(pr.SessionID) != "" {
			return strings.TrimSpace(pr.SessionID)
		}
	}
	return strings.TrimSpace(fallback)
}

func (s *HubService) PostTeamBoard(ctx context.Context, teamID string, msg domain.TeamBoardMessage) (domain.TeamBoardMessage, error) {
	if strings.TrimSpace(msg.Content) == "" {
		return domain.TeamBoardMessage{}, errInvalid("content is required")
	} else if teamID, err := s.checkTeamBoardAccess(ctx, teamID); err != nil {
		return domain.TeamBoardMessage{}, err
	} else {
		msg.ID, msg.TeamID, msg.Kind, msg.From, msg.Timestamp = NewReqID(), teamID, defaultStr(msg.Kind, "note"), defaultStr(msg.From, "user"), nonZeroTime(msg.Timestamp, time.Now().UTC())
		if ss, ok := s.swarmStore(); ok && !strings.HasPrefix(teamID, "global:") && msg.From != "system" {
			sid := defaultStr(strings.TrimSpace(msg.SessionID), "default")
			if sw, serr := ss.GetSwarmByTeamSession(ctx, teamID, sid); serr == nil && sw != nil {
				text := strings.TrimSpace(msg.Content)
				if to := strings.TrimSpace(msg.To); to != "" && !strings.Contains(text, "@") {
					if strings.EqualFold(to, "all") {
						text = "@all " + text
					} else {
						text = "@" + strings.ToLower(to) + " " + text
					}
				}
				as, caller := "", ""
				if msg.From == "user" || msg.From == domain.SwarmYou || msg.From == "" {
					as = domain.SwarmYou
				} else {
					caller = msg.From
				}
				if post, perr := s.SwarmPost(ctx, domain.SwarmPostRequest{
					SwarmID: sw.ID, As: as, CallerMember: caller, Text: text, Artifacts: msg.Artifacts,
				}); perr == nil {
					msg.ID = fmt.Sprintf("%s#%d", sw.ID, post.Seq)
					msg.Timestamp = post.Time
					return msg, nil
				}
			}
		}
		if s.meta != nil {
			return wrapUp(msg, s.meta.AppendBoardMessage(ctx, msg))
		}
		if s.store == nil {
			return msg, nil
		}
		s.collabMu.Lock()
		defer s.collabMu.Unlock()
		var msgs []domain.TeamBoardMessage
		_ = s.loadJSON(ctx, teamBoardKey(teamID), &msgs)
		msgs = append(msgs, msg)
		return msg, s.saveJSON(ctx, teamBoardKey(teamID), msgs[max(0, len(msgs)-120):])
	}
}
