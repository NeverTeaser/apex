package postgres

import (
	"cmp"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
)

func (h pgT) rep(s *Store, f domain.LifecycleFilter) domain.LifecycleReport {
	f.Atespace, f.Limit = "tenant", cmp.Or(f.Limit, 20)
	r, err := s.Lifecycle(context.Background(), f)
	h.noErr(err)
	return r
}
func TestLifecycle(t *testing.T) {
	ctx, h, s := context.Background(), pgT{t}, isolatedStore(t)()
	h.chk(h.i64(s.BeginAgentStart(ctx, "tenant", "a", "manual", "")) != 0 && h.i64(s.BeginAgentStart(ctx, "tenant", "a", "manual", "")) == 0, "concurrent wakes were not coalesced")
	r := h.rep(s, domain.LifecycleFilter{})
	h.chk(r.Starts == 1 && r.Events[0].Status == "pending", "pending: %+v", r)
	h.exec(s, "UPDATE lifecycle_events SET started_at=NOW()-interval '3 seconds'")
	h.noErr(s.FinishAgentStart(ctx, "tenant", "a", 0, "pi", ""), s.FinishAgentStart(ctx, "tenant", "a", 0, "reconnect", ""))
	r = h.rep(s, domain.LifecycleFilter{})
	h.chk(r.Ready == 1 && r.AvgReadyMs >= 3000 && r.Events[0].Runner == "pi", "ready: %+v", r)
	id := h.i64(s.BeginAgentStart(ctx, "tenant", "b", "manual", ""))
	h.exec(s, "UPDATE lifecycle_events SET started_at=NOW()-interval '61 seconds' WHERE id=$1", id)
	r = h.rep(s, domain.LifecycleFilter{TaskName: "b"})
	h.chk(r.Failed == 1 && r.Events[0].Failure == "timeout" && r.Events[0].DurationMs == 60000, "timeout: %+v", r)
	retry := h.i64(s.BeginAgentStart(ctx, "tenant", "b", "manual", ""))
	h.chk(retry != 0, "expired start blocked retry")
	h.noErr(s.FinishAgentStart(ctx, "tenant", "b", id, "", "resume_failed"), s.FinishAgentStart(ctx, "tenant", "b", retry, "", "resume_failed"), s.UpsertTaskSession(ctx, "tenant", "a", "notes", ""), s.UpsertTaskSession(ctx, "tenant", "a", "notes", "updated"), s.CreateRun(ctx, domain.AgentRun{ID: "one", Atespace: "tenant", TaskName: "a", SessionID: "notes"}), s.CreateRun(ctx, domain.AgentRun{ID: "one", Atespace: "tenant", TaskName: "a", SessionID: "duplicate"}))
	errs := make(chan error, 8)
	for i := range 8 {
		go func() {
			errs <- s.CreateRun(ctx, domain.AgentRun{ID: fmt.Sprint(i), Atespace: "tenant", TaskName: "a"})
		}()
	}
	for range 8 {
		h.noErr(<-errs)
	}
	h.noErr(s.UpsertTaskSession(ctx, "other", "a", "notes", ""))
	r, rScoped := h.rep(s, domain.LifecycleFilter{}), h.rep(s, domain.LifecycleFilter{AllowedTasks: []string{"a"}, Kind: "session_create", Limit: 1, Offset: 1})
	future := time.Now().Add(time.Hour)
	rEmpty, rRange := h.rep(s, domain.LifecycleFilter{AllowedTasks: []string{}}), h.rep(s, domain.LifecycleFilter{From: &future})
	h.chk(r.Sessions == 2 && r.Starts == 3 && r.Failed == 2 && r.Total == 5 && rScoped.Total == 2 && rScoped.Starts == 1 && rScoped.Failed == 0 && len(rScoped.Events) == 1 && rScoped.Events[0].Source == "explicit" && rEmpty.Total == 0 && rEmpty.Sessions == 0 && rRange.Total == 0 && len(rRange.Events) == 0, "reports failed")
	h.noErr(s.DeleteTaskSession(ctx, "tenant", "a", "notes"), s.UpsertTaskSession(ctx, "tenant", "a", "notes", ""))
	r = h.rep(s, domain.LifecycleFilter{Kind: "session_create"})
	rows, err := s.ListGlobalSessions(ctx, "tenant", "a", "", "notes", "", 10, 0)
	h.chk(err == nil && r.Sessions == 3 && r.Events[2].Retired && len(rows) == 1 && rows[0].SessionID == "notes", "recreated/exact: %+v %+v %v", r, rows, err)
}
func TestLifecycleBackfill(t *testing.T) {
	ctx, h, s := context.Background(), pgT{t}, isolatedStore(t)()
	created := time.Now().Add(-24 * time.Hour).UTC().Truncate(time.Second)
	h.noErr(s.UpsertTaskSession(ctx, "demo", "a", "empty", ""), s.CreateRun(ctx, domain.AgentRun{ID: "first", Atespace: "demo", TaskName: "a", CreatedAt: created}), s.AppendTranscriptTurn(ctx, "demo", "a", "default", domain.TranscriptMessage{Role: "user"}, domain.TranscriptMessage{Role: "assistant"}))
	p, err := s.gooseProvider()
	h.noErr(err)
	_, err = p.DownTo(ctx, 15)
	h.noErr(err, s.Migrate(ctx), s.CreateRun(ctx, domain.AgentRun{ID: "again", Atespace: "demo", TaskName: "a"}))
	r, err := s.Lifecycle(ctx, domain.LifecycleFilter{Atespace: "demo", Limit: 10})
	h.chk(err == nil && r.Starts == 0 && r.Sessions == 2 && r.Historical == 2 && r.Events[1].StartedAt.Equal(created), "history: %+v %v", r, err)
}
func (h pgT) lookup(s *Store, ns, sid string) domain.GlobalSessionSummary {
	rows, err := s.ListGlobalSessions(context.Background(), ns, "worker", "", sid, "", 10, 0)
	h.chk(err == nil && len(rows) == 1, "sessions: %+v %v", rows, err)
	return rows[0]
}
func TestSessionTimings(t *testing.T) {
	ctx, h, s := context.Background(), pgT{t}, isolatedStore(t)()
	h.noErr(s.UpsertTaskSession(ctx, "tenant", "worker", "empty", ""), s.UpsertTaskSession(ctx, "other", "worker", "default", ""))
	for i := range 3 {
		h.noErr(s.CreateRun(ctx, domain.AgentRun{ID: fmt.Sprint(i), Atespace: "tenant", TaskName: "worker", CreatedAt: time.Now().Add(time.Duration(i-5) * time.Second)}))
	}
	h.exec(s, `UPDATE agent_runs SET finished_at=created_at + (id::int+1) * interval '1 second', first_token_ms=CASE WHEN id='0' THEN 125 ELSE 0 END, status=CASE WHEN id='0' THEN 'completed' ELSE 'failed' END WHERE id<>'2'`)
	r := h.lookup(s, "tenant", "default")
	h.chk(r.Running && r.RunCount == 3 && r.TotalDurationMs == 3000 && r.LastDurationMs == 2000 && r.AvgDurationMs == 1500 && r.AvgFirstTokenMs == 125 && r.LatestStart == nil, "timing: %+v", r)
	id := h.i64(s.BeginAgentStart(ctx, "tenant", "worker", "wake", "default"))
	w := h.lookup(s, "tenant", "default").LatestWake
	h.chk(w != nil && w.Pending, "pending wake: %+v", w)
	h.exec(s, "UPDATE lifecycle_events SET started_at=NOW()-interval '2 seconds' WHERE id=$1", id)
	h.noErr(s.FinishAgentStart(ctx, "tenant", "worker", id, "pi", ""))
	r = h.lookup(s, "tenant", "empty")
	h.chk(r.LatestWake == nil && r.LatestStart != nil && r.LatestStart.DurationMs >= 2000 && r.AvgDurationMs == 0 && !r.Running, "unrelated: %+v", r)
	id = h.i64(s.BeginAgentStart(ctx, "tenant", "worker", "manual", ""))
	h.noErr(s.FinishAgentStart(ctx, "tenant", "worker", id, "", "resume_failed"))
	r, rOther := h.lookup(s, "tenant", "default"), h.lookup(s, "other", "default")
	h.chk(r.LatestStart != nil && r.LatestStart.Failure == "resume_failed" && r.LatestWake != nil && !r.LatestWake.Pending && r.LatestWake.DurationMs >= 2000 && rOther.LatestStart == nil && rOther.LatestWake == nil && rOther.RunCount == 0, "distinct/cross-tenant: %+v %+v", r, rOther)
}
