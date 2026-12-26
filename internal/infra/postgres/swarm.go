package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

const swarmSelectSQL = `SELECT id, atespace, team_id, session_id, title, coordinator_task, gateway_name, workspace_name, workspace_path, channels_json, plan_json, done_json, monitor_json, next_seq, owner_id, owner_username, created_at, updated_at FROM agent_swarms`

const swarmMemberSelectSQL = `SELECT swarm_id, name, role, task_name, session_id, runtime, model_config_id, model, parent, group_name, channels_json, killed, done, brief_seq, last_read_seq, woke_at_seq, nudged_at_seq, answered_seq, active_run_id, workdir, workspace_mode, joined_at, updated_at FROM agent_swarm_members`

func marshalNullableJSON(v any) any {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return nil
	}
	return sanitizePGJSON(b)
}

func scanSwarm(sc rowScanner) (domain.Swarm, error) {
	var sw domain.Swarm
	var chRaw, planRaw, doneRaw, monRaw []byte
	err := sc.Scan(
		&sw.ID, &sw.Atespace, &sw.TeamID, &sw.SessionID, &sw.Title, &sw.CoordinatorTask,
		&sw.GatewayName, &sw.WorkspaceName, &sw.WorkspacePath,
		&chRaw, &planRaw, &doneRaw, &monRaw, &sw.NextSeq,
		&sw.OwnerID, &sw.OwnerUsername, &sw.CreatedAt, &sw.UpdatedAt,
	)
	if err != nil {
		return sw, err
	}
	unmarshalSlice(chRaw, &sw.Channels)
	if len(sw.Channels) == 0 {
		sw.Channels = []domain.SwarmChannel{{Name: domain.SwarmMainChannel}}
	}
	if len(planRaw) > 0 && string(planRaw) != "null" {
		var p domain.SwarmPlan
		unmarshalJSON(planRaw, &p)
		sw.Plan = &p
	}
	if len(doneRaw) > 0 && string(doneRaw) != "null" {
		var d domain.SwarmDone
		unmarshalJSON(doneRaw, &d)
		sw.Done = &d
	}
	unmarshalJSON(monRaw, &sw.Monitor)
	if sw.NextSeq <= 0 {
		sw.NextSeq = 1
	}
	return sw, nil
}

func scanSwarmMember(sc rowScanner) (domain.SwarmMember, error) {
	var m domain.SwarmMember
	var chRaw []byte
	err := sc.Scan(
		&m.SwarmID, &m.Name, &m.Role, &m.TaskName, &m.SessionID, &m.Runtime,
		&m.ModelConfigID, &m.Model, &m.Parent, &m.GroupName, &chRaw,
		&m.Killed, &m.Done, &m.BriefSeq, &m.LastReadSeq, &m.WokeAtSeq,
		&m.NudgedAtSeq, &m.AnsweredSeq, &m.ActiveRunID, &m.Workdir, &m.WorkspaceMode,
		&m.JoinedAt, &m.UpdatedAt,
	)
	if err != nil {
		return m, err
	}
	unmarshalSlice(chRaw, &m.Channels)
	if len(m.Channels) == 0 {
		m.Channels = []string{domain.SwarmMainChannel}
	}
	return m, nil
}

func scanSwarmPost(sc rowScanner) (domain.SwarmPost, error) {
	var p domain.SwarmPost
	var toRaw, artRaw []byte
	err := sc.Scan(
		&p.SwarmID, &p.Seq, &p.Agent, &p.Text, &p.Channel,
		&toRaw, &p.All, &p.Kind, &artRaw, &p.RunID, &p.DurationMs, &p.Time,
	)
	if err != nil {
		return p, err
	}
	unmarshalSlice(toRaw, &p.To)
	unmarshalSlice(artRaw, &p.Artifacts)
	return p, nil
}

func (s *Store) CreateSwarm(ctx context.Context, sw domain.Swarm, initialMembers []domain.SwarmMember) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := utcOrNow(sw.CreatedAt)
	if len(sw.Channels) == 0 {
		sw.Channels = []domain.SwarmChannel{{Name: domain.SwarmMainChannel}}
	}
	if sw.NextSeq <= 0 {
		sw.NextSeq = 1
	}
	monBytes, _ := json.Marshal(sw.Monitor)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO agent_swarms (id, atespace, team_id, session_id, title, coordinator_task, gateway_name, workspace_name, workspace_path, channels_json, plan_json, done_json, monitor_json, next_seq, owner_id, owner_username, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`,
		sw.ID, defaultStr(sw.Atespace, "default"), sw.TeamID, sw.SessionID, defaultStr(sw.Title, "Swarm"),
		sw.CoordinatorTask, sw.GatewayName, sw.WorkspaceName, sw.WorkspacePath,
		mustJSONSlice(sw.Channels), marshalNullableJSON(sw.Plan), marshalNullableJSON(sw.Done),
		sanitizePGJSON(monBytes), sw.NextSeq, sw.OwnerID, sw.OwnerUsername, now, now,
	); err != nil {
		return err
	}
	for _, m := range initialMembers {
		if len(m.Channels) == 0 {
			m.Channels = []string{domain.SwarmMainChannel}
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO agent_swarm_members (swarm_id, name, role, task_name, session_id, runtime, model_config_id, model, parent, group_name, channels_json, killed, done, brief_seq, last_read_seq, woke_at_seq, nudged_at_seq, answered_seq, active_run_id, workdir, workspace_mode, joined_at, updated_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)`,
			sw.ID, m.Name, defaultStr(m.Role, "worker"), m.TaskName, m.SessionID, m.Runtime,
			m.ModelConfigID, m.Model, m.Parent, m.GroupName, mustJSONSlice(m.Channels),
			m.Killed, m.Done, m.BriefSeq, m.LastReadSeq, m.WokeAtSeq, m.NudgedAtSeq, m.AnsweredSeq,
			m.ActiveRunID, m.Workdir, defaultStr(m.WorkspaceMode, "inherit"), utcOrNow(m.JoinedAt), now,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetSwarm(ctx context.Context, id string) (*domain.Swarm, error) {
	return queryOne(ctx, s.db, swarmSelectSQL+` WHERE id=$1`, scanSwarm, strings.TrimSpace(id))
}

func (s *Store) GetSwarmByTeamSession(ctx context.Context, teamID, sessionID string) (*domain.Swarm, error) {
	return queryOne(ctx, s.db, swarmSelectSQL+` WHERE team_id=$1 AND session_id=$2`, scanSwarm, strings.TrimSpace(teamID), strings.TrimSpace(sessionID))
}

func (s *Store) ListSwarms(ctx context.Context, atespace, teamID string, limit int) ([]domain.Swarm, error) {
	lim := clampLimit(limit, 50, 200)
	ns, tid := strings.TrimSpace(atespace), strings.TrimSpace(teamID)
	switch {
	case ns != "" && tid != "":
		return queryAll(ctx, s.db, swarmSelectSQL+` WHERE atespace=$1 AND team_id=$2 ORDER BY updated_at DESC LIMIT $3`, scanSwarm, ns, tid, lim)
	case tid != "":
		return queryAll(ctx, s.db, swarmSelectSQL+` WHERE team_id=$1 ORDER BY updated_at DESC LIMIT $2`, scanSwarm, tid, lim)
	case ns != "":
		return queryAll(ctx, s.db, swarmSelectSQL+` WHERE atespace=$1 ORDER BY updated_at DESC LIMIT $2`, scanSwarm, ns, lim)
	default:
		return queryAll(ctx, s.db, swarmSelectSQL+` ORDER BY updated_at DESC LIMIT $1`, scanSwarm, lim)
	}
}

func (s *Store) ListActiveSwarms(ctx context.Context, limit int) ([]domain.Swarm, error) {
	cutoff := time.Now().UTC().Add(-60 * time.Minute)
	return queryAll(ctx, s.db, swarmSelectSQL+` WHERE done_json IS NULL OR updated_at >= $1 ORDER BY updated_at DESC LIMIT $2`, scanSwarm, cutoff, clampLimit(limit, 100, 500))
}

func (s *Store) UpdateSwarm(ctx context.Context, sw domain.Swarm) error {
	if len(sw.Channels) == 0 {
		sw.Channels = []domain.SwarmChannel{{Name: domain.SwarmMainChannel}}
	}
	monBytes, _ := json.Marshal(sw.Monitor)
	return s.exec(ctx,
		`UPDATE agent_swarms SET title=$2, gateway_name=$3, workspace_name=$4, workspace_path=$5, channels_json=$6, plan_json=$7, done_json=$8, monitor_json=$9, updated_at=NOW() WHERE id=$1`,
		sw.ID, defaultStr(sw.Title, "Swarm"), sw.GatewayName, sw.WorkspaceName, sw.WorkspacePath,
		mustJSONSlice(sw.Channels), marshalNullableJSON(sw.Plan), marshalNullableJSON(sw.Done), sanitizePGJSON(monBytes),
	)
}

func (s *Store) DeleteSwarm(ctx context.Context, id string) (bool, error) {
	return s.execAffected(ctx, `DELETE FROM agent_swarms WHERE id=$1`, strings.TrimSpace(id))
}

func (s *Store) DeleteSwarmsByTeam(ctx context.Context, teamID string) error {
	return s.exec(ctx, `DELETE FROM agent_swarms WHERE team_id=$1`, strings.TrimSpace(teamID))
}

func (s *Store) UpsertSwarmMember(ctx context.Context, m domain.SwarmMember) error {
	if len(m.Channels) == 0 {
		m.Channels = []string{domain.SwarmMainChannel}
	}
	return s.exec(ctx,
		`INSERT INTO agent_swarm_members (swarm_id, name, role, task_name, session_id, runtime, model_config_id, model, parent, group_name, channels_json, killed, done, brief_seq, last_read_seq, woke_at_seq, nudged_at_seq, answered_seq, active_run_id, workdir, workspace_mode, joined_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,NOW())
		 ON CONFLICT (swarm_id, name) DO UPDATE SET
		   role=EXCLUDED.role, task_name=EXCLUDED.task_name, session_id=EXCLUDED.session_id,
		   runtime=EXCLUDED.runtime, model_config_id=EXCLUDED.model_config_id, model=EXCLUDED.model,
		   parent=EXCLUDED.parent, group_name=EXCLUDED.group_name, channels_json=EXCLUDED.channels_json,
		   killed=EXCLUDED.killed, done=EXCLUDED.done, brief_seq=EXCLUDED.brief_seq,
		   last_read_seq=EXCLUDED.last_read_seq, woke_at_seq=EXCLUDED.woke_at_seq,
		   nudged_at_seq=EXCLUDED.nudged_at_seq, answered_seq=EXCLUDED.answered_seq,
		   active_run_id=EXCLUDED.active_run_id, workdir=EXCLUDED.workdir, workspace_mode=EXCLUDED.workspace_mode,
		   updated_at=NOW()`,
		m.SwarmID, m.Name, defaultStr(m.Role, "worker"), m.TaskName, m.SessionID, m.Runtime,
		m.ModelConfigID, m.Model, m.Parent, m.GroupName, mustJSONSlice(m.Channels),
		m.Killed, m.Done, m.BriefSeq, m.LastReadSeq, m.WokeAtSeq, m.NudgedAtSeq, m.AnsweredSeq,
		m.ActiveRunID, m.Workdir, defaultStr(m.WorkspaceMode, "inherit"), utcOrNow(m.JoinedAt),
	)
}

func (s *Store) ListSwarmMembers(ctx context.Context, swarmID string) ([]domain.SwarmMember, error) {
	return queryAll(ctx, s.db, swarmMemberSelectSQL+` WHERE swarm_id=$1 ORDER BY CASE WHEN role='coordinator' THEN 0 ELSE 1 END ASC, joined_at ASC, name ASC`, scanSwarmMember, strings.TrimSpace(swarmID))
}

func (s *Store) FindSwarmMemberByRun(ctx context.Context, runID string) (*domain.SwarmMember, error) {
	rid := strings.TrimSpace(runID)
	if rid == "" {
		return nil, nil
	}
	return queryOne(ctx, s.db, swarmMemberSelectSQL+` WHERE active_run_id=$1`, scanSwarmMember, rid)
}

func (s *Store) ClaimSwarmMemberTurn(ctx context.Context, swarmID, name, runID string, lastReadSeq, wokeAtSeq int) (bool, error) {
	return s.execAffected(ctx,
		`UPDATE agent_swarm_members
		 SET active_run_id=$3,
		     last_read_seq=GREATEST(last_read_seq, $4),
		     woke_at_seq=CASE WHEN $5 > 0 THEN $5 ELSE woke_at_seq END,
		     updated_at=NOW()
		 WHERE swarm_id=$1 AND name=$2 AND killed=FALSE AND active_run_id=''`,
		swarmID, name, runID, lastReadSeq, wokeAtSeq,
	)
}

func (s *Store) ReleaseSwarmMemberTurn(ctx context.Context, swarmID, name, expectedRunID string) error {
	return s.exec(ctx,
		`UPDATE agent_swarm_members SET active_run_id='', updated_at=NOW()
		 WHERE swarm_id=$1 AND name=$2 AND ($3='' OR active_run_id=$3)`,
		swarmID, name, strings.TrimSpace(expectedRunID),
	)
}

func (s *Store) AdvanceSwarmMemberReadSeq(ctx context.Context, swarmID, name string, lastReadSeq int) error {
	if lastReadSeq <= 0 {
		return nil
	}
	return s.exec(ctx,
		`UPDATE agent_swarm_members SET last_read_seq=GREATEST(last_read_seq, $3), updated_at=NOW()
		 WHERE swarm_id=$1 AND name=$2 AND last_read_seq < $3`,
		swarmID, name, lastReadSeq,
	)
}

func (s *Store) AppendSwarmPost(ctx context.Context, post domain.SwarmPost) (domain.SwarmPost, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.SwarmPost{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var seq int
	if err := tx.QueryRowContext(ctx,
		`UPDATE agent_swarms SET next_seq = next_seq + 1, updated_at = NOW() WHERE id = $1 RETURNING next_seq - 1`,
		post.SwarmID,
	).Scan(&seq); err != nil {
		if err == sql.ErrNoRows {
			return domain.SwarmPost{}, domain.ErrNotFound
		}
		return domain.SwarmPost{}, err
	}
	post.Seq = seq
	post.Time = utcOrNow(post.Time)
	if post.To == nil {
		post.To = []string{}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO agent_swarm_posts (swarm_id, seq, agent, text, channel, recipients_json, mention_all, kind, artifacts_json, run_id, duration_ms, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		post.SwarmID, post.Seq, post.Agent, sanitizePGText(post.Text), post.Channel,
		mustJSONSlice(post.To), post.All, post.Kind, mustJSONSlice(post.Artifacts),
		post.RunID, post.DurationMs, post.Time,
	); err != nil {
		return domain.SwarmPost{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.SwarmPost{}, err
	}
	return post, nil
}

func (s *Store) UpdateSwarmPostRecipients(ctx context.Context, swarmID string, seq int, to []string) error {
	return s.exec(ctx, `UPDATE agent_swarm_posts SET recipients_json=$3 WHERE swarm_id=$1 AND seq=$2`, swarmID, seq, mustJSONSlice(to))
}

func (s *Store) ListSwarmPosts(ctx context.Context, swarmID string, afterSeq, limit int) ([]domain.SwarmPost, error) {
	lim := clampLimit(limit, 600, 2000)
	if afterSeq > 0 {
		return queryAll(ctx, s.db,
			`SELECT swarm_id, seq, agent, text, channel, recipients_json, mention_all, kind, artifacts_json, run_id, duration_ms, created_at
			 FROM agent_swarm_posts WHERE swarm_id=$1 AND seq>$2 ORDER BY seq ASC LIMIT $3`,
			scanSwarmPost, swarmID, afterSeq, lim,
		)
	}
	return queryAll(ctx, s.db,
		`SELECT swarm_id, seq, agent, text, channel, recipients_json, mention_all, kind, artifacts_json, run_id, duration_ms, created_at
		 FROM (SELECT swarm_id, seq, agent, text, channel, recipients_json, mention_all, kind, artifacts_json, run_id, duration_ms, created_at
		       FROM agent_swarm_posts WHERE swarm_id=$1 ORDER BY seq DESC LIMIT $2) sub
		 ORDER BY seq ASC`,
		scanSwarmPost, swarmID, lim,
	)
}

func (s *Store) CountSwarmPosts(ctx context.Context, swarmID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_swarm_posts WHERE swarm_id=$1`, swarmID).Scan(&n)
	return n, err
}
