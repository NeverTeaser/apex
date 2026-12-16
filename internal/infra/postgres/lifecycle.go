package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/NeverTeaser/apex/internal/domain"
)

const (
	startDeadline   = "started_at + interval '60 seconds'"
	lifecycleTiming = `CASE WHEN finished_at IS NULL AND ` + startDeadline + ` <= NOW() THEN 'timeout' ELSE failure END AS failure, finished_at IS NULL AND ` + startDeadline + ` > NOW() AS pending, GREATEST(0, (EXTRACT(EPOCH FROM (COALESCE(finished_at, LEAST(NOW(), ` + startDeadline + `)) - started_at)) * 1000)::bigint) AS duration_ms`
)

func (s *Store) BeginAgentStart(ctx context.Context, ns, task, source, sessionID string) (int64, error) {
	_, _, caller := domain.CallerIdentityFrom(ctx)
	var id int64
	err := s.db.QueryRowContext(ctx, `WITH expired AS (UPDATE lifecycle_events SET finished_at=`+startDeadline+`, failure='timeout' WHERE atespace=$1 AND task_name=$2 AND kind='agent_start' AND finished_at IS NULL AND `+startDeadline+` <= NOW() RETURNING id)
		INSERT INTO lifecycle_events (atespace, task_name, kind, source, caller_name, end_user_id, session_id)
		SELECT $1, $2, 'agent_start', $3, $4, $5, $6 FROM (SELECT count(*) FROM expired) e ON CONFLICT DO NOTHING RETURNING id`,
		ns, task, source, caller, domain.EndUserIDFrom(ctx), sessionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func (s *Store) FinishAgentStart(ctx context.Context, ns, task string, id int64, runner, failure string) error {
	return s.exec(ctx, `UPDATE lifecycle_events SET finished_at=LEAST(NOW(), `+startDeadline+`), runner=$4, failure=CASE WHEN `+startDeadline+` <= NOW() THEN 'timeout' ELSE $5 END WHERE atespace=$1 AND task_name=$2 AND kind='agent_start' AND finished_at IS NULL AND ($3::bigint=0 OR id=$3)`,
		ns, task, id, runner, failure)
}

func (s *Store) Lifecycle(ctx context.Context, f domain.LifecycleFilter) (domain.LifecycleReport, error) {
	var r domain.LifecycleReport
	var events []byte
	err := s.db.QueryRowContext(ctx, `WITH scoped AS (
			SELECT id, task_name, kind, source, session_id, caller_name, end_user_id, runner, started_at, retired_at IS NOT NULL AS retired, `+lifecycleTiming+`
			FROM lifecycle_events WHERE atespace=$1 AND ($2='' OR task_name=$2) AND ($3::timestamptz IS NULL OR started_at>=$3) AND ($4::text[] IS NULL OR lower(task_name)=ANY($4)) AND ($8='' OR end_user_id=$8)
		), page AS (
			SELECT *, CASE WHEN pending THEN 'pending' WHEN failure<>'' THEN 'failed' ELSE 'success' END AS status
			FROM scoped WHERE ($5='' OR kind=$5) ORDER BY started_at DESC, id DESC LIMIT $6 OFFSET $7
		)
		SELECT count(*) FILTER (WHERE kind='agent_start'), count(*) FILTER (WHERE kind='agent_start' AND NOT pending AND failure=''), count(*) FILTER (WHERE failure<>''), COALESCE(avg(duration_ms) FILTER (WHERE kind='agent_start' AND NOT pending AND failure=''), 0)::bigint, count(*) FILTER (WHERE kind='session_create'), count(*) FILTER (WHERE source='historical'), count(*) FILTER (WHERE $5='' OR kind=$5), COALESCE((SELECT json_agg(page ORDER BY started_at DESC, id DESC) FROM page), '[]')
		FROM scoped`, f.Atespace, f.TaskName, f.From, f.AllowedTasks, f.Kind, f.Limit, f.Offset, f.EndUserID).
		Scan(&r.Starts, &r.Ready, &r.Failed, &r.AvgReadyMs, &r.Sessions, &r.Historical, &r.Total, &events)
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(events, &r.Events)
}
