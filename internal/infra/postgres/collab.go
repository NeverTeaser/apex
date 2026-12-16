package postgres

import (
	"context"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

// --- Multi-Agent Teams & Shared Board ---

func (s *Store) teamSelectSQL() string {
	cols := "t.mode, t.leader_agent_id, t.member_agent_ids_json"
	if !s.portalTeams {
		cols = "'instance'::text, ''::text, '[]'::jsonb"
	}
	return `SELECT t.id, t.name, t.description, t.atespace, t.gateway_name, t.workspace_name, t.workspace_path, ` + cols + `, t.leader_runner, t.leader_task, t.leader_model, t.model_config_id, t.allowed_templates_json, t.max_subagents, t.max_calls, t.owner_id, t.owner_username, t.created_at, COALESCE((SELECT COUNT(*) FROM team_board_messages b WHERE b.team_id=t.id),0) FROM agent_teams t`
}
func scanTeam(sc rowScanner) (domain.AgentTeam, error) {
	var t domain.AgentTeam
	var allowedRaw, memberIDsRaw []byte
	err := sc.Scan(&t.ID, &t.Name, &t.Description, &t.Atespace, &t.GatewayName, &t.WorkspaceName, &t.WorkspacePath, &t.Mode, &t.LeaderAgentID, &memberIDsRaw, &t.LeaderRunner, &t.LeaderTask, &t.LeaderModel, &t.ModelConfigID, &allowedRaw, &t.MaxSubagents, &t.MaxCalls, &t.OwnerID, &t.OwnerUsername, &t.CreatedAt, &t.BoardCount)
	if err == nil {
		if t.Mode == "" {
			t.Mode = "instance"
			if t.LeaderAgentID != "" {
				t.Mode = "smart_agent"
			}
		}
		unmarshalJSON(allowedRaw, &t.AllowedTemplates)
		unmarshalJSON(memberIDsRaw, &t.MemberAgentIDs)
	}
	return t, err
}
func (s *Store) ListTeams(ctx context.Context) ([]domain.AgentTeam, error) {
	return queryAll(ctx, s.db, s.teamSelectSQL()+` ORDER BY t.created_at DESC`, scanTeam)
}
func (s *Store) GetTeam(ctx context.Context, id string) (*domain.AgentTeam, error) {
	return queryOne(ctx, s.db, s.teamSelectSQL()+` WHERE t.id=$1`, scanTeam, id)
}
func (s *Store) UpsertTeam(ctx context.Context, t domain.AgentTeam) error {
	args := []any{t.ID, t.Name, t.Description, t.Atespace, t.GatewayName, t.WorkspaceName, t.WorkspacePath, t.LeaderRunner, t.LeaderTask, t.LeaderModel, t.ModelConfigID, mustJSONSlice(t.AllowedTemplates), t.MaxSubagents, t.MaxCalls, t.OwnerID, t.OwnerUsername, utcOrNow(t.CreatedAt)}
	var cols, vals, upds string
	if s.portalTeams {
		mode := defaultStr(t.Mode, "instance")
		if t.Mode == "" && t.LeaderAgentID != "" {
			mode = "smart_agent"
		}
		cols, vals, upds = ", mode, leader_agent_id, member_agent_ids_json", ", $18, $19, $20", ", mode=EXCLUDED.mode, leader_agent_id=EXCLUDED.leader_agent_id, member_agent_ids_json=EXCLUDED.member_agent_ids_json"
		args = append(args, mode, t.LeaderAgentID, mustJSONSlice(t.MemberAgentIDs))
	} else if t.Mode == "smart_agent" || t.LeaderAgentID != "" || len(t.MemberAgentIDs) > 0 {
		return domain.ErrUnavailable
	}
	return s.exec(ctx, `INSERT INTO agent_teams (id, name, description, atespace, gateway_name, workspace_name, workspace_path, leader_runner, leader_task, leader_model, model_config_id, allowed_templates_json, max_subagents, max_calls, owner_id, owner_username, created_at, updated_at`+cols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,NOW()`+vals+`) ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, description=EXCLUDED.description, gateway_name=EXCLUDED.gateway_name, workspace_name=EXCLUDED.workspace_name, workspace_path=EXCLUDED.workspace_path, leader_runner=EXCLUDED.leader_runner, leader_task=EXCLUDED.leader_task, leader_model=EXCLUDED.leader_model, model_config_id=EXCLUDED.model_config_id, allowed_templates_json=EXCLUDED.allowed_templates_json, max_subagents=EXCLUDED.max_subagents, max_calls=EXCLUDED.max_calls, owner_id=CASE WHEN EXCLUDED.owner_id<>'' THEN EXCLUDED.owner_id ELSE agent_teams.owner_id END, owner_username=CASE WHEN EXCLUDED.owner_username<>'' THEN EXCLUDED.owner_username ELSE agent_teams.owner_username END, updated_at=NOW()`+upds, args...)
}
func (s *Store) DeleteTeam(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `WITH board AS (DELETE FROM team_board_messages WHERE team_id=$1) DELETE FROM agent_teams WHERE id=$1`, id)
}
func scanTeamBoardMessage(sc rowScanner) (domain.TeamBoardMessage, error) {
	var m domain.TeamBoardMessage
	var artsRaw []byte
	err := sc.Scan(&m.ID, &m.TeamID, &m.SessionID, &m.Kind, &m.From, &m.To, &m.Template, &m.Content, &artsRaw, &m.DurationMs, &m.Timestamp)
	unmarshalJSON(artsRaw, &m.Artifacts)
	return m, err
}
func (s *Store) ListBoardMessages(ctx context.Context, teamID string, limit int) ([]domain.TeamBoardMessage, error) {
	return queryAll(ctx, s.db, `SELECT id, team_id, COALESCE(session_id,''), kind, sender, recipient, template, content, artifacts_json, duration_ms, created_at FROM (SELECT id, team_id, session_id, kind, sender, recipient, template, content, artifacts_json, duration_ms, created_at FROM team_board_messages WHERE team_id=$1 ORDER BY created_at DESC LIMIT $2) sub ORDER BY created_at ASC`,
		scanTeamBoardMessage, teamID, clampLimit(limit, 100, 200))
}
func (s *Store) ListBoardMessagesBySession(ctx context.Context, teamID, sessionID string, limit int) ([]domain.TeamBoardMessage, error) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || sid == "default" {
		return queryAll(ctx, s.db, `SELECT id, team_id, COALESCE(session_id,''), kind, sender, recipient, template, content, artifacts_json, duration_ms, created_at FROM (SELECT id, team_id, session_id, kind, sender, recipient, template, content, artifacts_json, duration_ms, created_at FROM team_board_messages WHERE team_id=$1 AND (session_id='' OR session_id='default') AND NOT (kind='note' AND sender='system') ORDER BY created_at DESC LIMIT $2) sub ORDER BY created_at ASC`,
			scanTeamBoardMessage, teamID, clampLimit(limit, 100, 200))
	}
	return queryAll(ctx, s.db, `SELECT id, team_id, COALESCE(session_id,''), kind, sender, recipient, template, content, artifacts_json, duration_ms, created_at FROM (SELECT id, team_id, session_id, kind, sender, recipient, template, content, artifacts_json, duration_ms, created_at FROM team_board_messages WHERE team_id=$1 AND session_id=$2 ORDER BY created_at DESC LIMIT $3) sub ORDER BY created_at ASC`,
		scanTeamBoardMessage, teamID, sid, clampLimit(limit, 100, 200))
}
func (s *Store) ListTeamSessions(ctx context.Context, teamID string) ([]domain.TeamSessionSummary, error) {
	return queryAll(ctx, s.db, `WITH scoped AS (
		SELECT COALESCE(NULLIF(session_id,''), 'default') AS sid, kind, sender, content, created_at
		FROM team_board_messages
		WHERE team_id=$1 AND NOT (kind='note' AND sender='system')
	), agg AS (
		SELECT sid, COUNT(*) AS msg_count, COUNT(*) FILTER (WHERE kind='goal') AS round_count, MIN(created_at) AS created_at, MAX(created_at) AS last_activity_at
		FROM scoped
		GROUP BY sid
	), first_goal AS (
		SELECT DISTINCT ON (sid) sid, content
		FROM scoped
		WHERE kind='goal'
		ORDER BY sid, created_at ASC
	), last_ev AS (
		SELECT DISTINCT ON (sid) sid, kind
		FROM scoped
		WHERE kind IN ('goal','delegate','result','summary','error')
		ORDER BY sid, created_at DESC
	)
	SELECT a.sid, COALESCE(fg.content,''), COALESCE(le.kind,''), a.round_count, a.msg_count, a.created_at, a.last_activity_at
	FROM agg a
	LEFT JOIN first_goal fg ON fg.sid = a.sid
	LEFT JOIN last_ev le ON le.sid = a.sid
	ORDER BY a.last_activity_at DESC
	LIMIT 50`,
		func(sc rowScanner) (domain.TeamSessionSummary, error) {
			var item domain.TeamSessionSummary
			var firstGoal, lastKind string
			err := sc.Scan(&item.SessionID, &firstGoal, &lastKind, &item.RoundCount, &item.MessageCount, &item.CreatedAt, &item.LastActivityAt)
			if err != nil {
				return item, err
			}
			item.Title = truncRunes(strings.TrimSpace(firstGoal), 80)
			switch lastKind {
			case "summary":
				item.Status = "completed"
			case "error":
				item.Status = "error"
			case "goal", "delegate", "result":
				if time.Since(item.LastActivityAt) <= 12*time.Minute {
					item.Status = "running"
				} else {
					item.Status = "completed"
				}
			default:
				if item.RoundCount > 0 || item.MessageCount > 0 {
					item.Status = "completed"
				} else {
					item.Status = "idle"
				}
			}
			return item, nil
		}, teamID)
}
func (s *Store) AppendBoardMessage(ctx context.Context, msg domain.TeamBoardMessage) error {
	return s.exec(ctx, `INSERT INTO team_board_messages (id, team_id, session_id, kind, sender, recipient, template, content, artifacts_json, duration_ms, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT (id) DO NOTHING`,
		msg.ID, msg.TeamID, strings.TrimSpace(msg.SessionID), msg.Kind, msg.From, msg.To, msg.Template, msg.Content, mustJSONSlice(msg.Artifacts), msg.DurationMs, utcOrNow(msg.Timestamp))
}
