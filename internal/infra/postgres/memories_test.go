package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/NeverTeaser/apex/internal/domain"
)

func TestMemoryVersionAndDreamQueue(t *testing.T) {
	ctx := context.Background()
	s := isolatedStore(t)()
	m, err := s.UpsertMemoryCAS(ctx, domain.Memory{ID: "mem-id", TenantID: "default", Name: "约定", Slug: "id", Content: "first"}, 0, "initial", "tester")
	if err != nil {
		t.Fatal(err)
	}
	j := domain.MemoryDreamJob{ID: "job", TenantID: "default", EndUserID: "u1", TargetMemoryID: m.ID, TargetMemoryVersion: m.Version, Sessions: []domain.MemorySourceSession{{TaskName: "test", SessionID: "a", StorageSessionID: "mapped_a"}}}
	if err := s.CreateDreamJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.ClaimDueDreamJobs(ctx, 1)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("claim: %v %v", err, jobs)
	}
	a := jobs[0]
	if a.TargetMemoryVersion != 1 || a.EndUserID != "u1" || a.Sessions[0].StorageSessionID != "mapped_a" {
		t.Fatal(a)
	}
	res := make(chan error, 2)
	for _, v := range []string{"second", "another"} {
		go func() {
			c := m
			c.Content = v
			_, e := s.UpsertMemoryCAS(ctx, c, m.Version, "update", "tester")
			res <- e
		}()
	}
	x, y := <-res, <-res
	if x == nil {
		x, y = y, x
	}
	if y != nil || !errors.Is(x, domain.ErrConflict) {
		t.Fatalf("CAS: %v %v", x, y)
	}
	versions, err := s.ListMemoryVersions(ctx, m.ID, 10)
	if err != nil || len(versions) != 2 {
		t.Fatalf("versions: %v %v", versions, err)
	}
	a.Status = "completed"
	a.ErrorMessage = "skipped"
	if err := s.FinishDreamJob(ctx, a); err != nil {
		t.Fatal(err)
	}
	b, err := s.GetDreamJob(ctx, j.ID)
	if err != nil || b.ErrorMessage != "skipped" || b.TargetMemoryVersion != 1 {
		t.Fatal(err, b)
	}
}

func TestMemoryScopeMigrationAndBatchReads(t *testing.T) {
	s := isolatedStore(t)()
	ctx := t.Context()
	provider, err := s.gooseProvider()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = provider.DownTo(ctx, 24); err != nil {
		t.Fatal(err)
	}
	h := pgT{t}
	h.exec(s, `INSERT INTO memories(id,tenant_id,slug,name,content,inject_mode) VALUES
 ('doc','default','guide','Guide',repeat('大',100000),'auto'),
 ('team','default','team','Team','shared','inline'),
 ('mixed','default','mixed','Mixed','do not expose','inline')`)
	h.exec(s, `INSERT INTO memory_dream_jobs(id,tenant_id,end_user_id,saved_memory_id,created_at) VALUES
 ('a','default','alice','doc',NOW()-interval '1 minute'),
 ('b','default','bob','',NOW()),
 ('c','default','alice','mixed',NOW()-interval '3 minutes'),
 ('d','default','bob','mixed',NOW()-interval '2 minutes')`)
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for user, count := range map[string]int{"": 1, "bob": 1, "alice": 2} {
		items, err := s.ListMemories(ctx, "default", user)
		if err != nil || len(items) != count {
			t.Fatalf("visible after migration %q: %d %v", user, len(items), err)
		}
	}
	jobs, err := s.ListDreamJobs(ctx, "default", "alice", 1)
	if err != nil || len(jobs) != 1 || jobs[0].ID != "a" {
		t.Fatalf("job scope: %v %v", jobs, err)
	}
	mounts, err := s.GetMemoryMounts(ctx, []string{"doc", "team", "mixed"})
	if err != nil || len(mounts) != 2 || mounts["doc"].Content != "" || mounts["doc"].EndUserID != "alice" || mounts["team"].Content != "shared" {
		t.Fatalf("batch: %v", err)
	}
	key := mounts["doc"].ReadKey
	bodies, err := s.ReadMemoryBodies(ctx, []string{key})
	if err != nil || len(bodies[key]) != 300000 {
		t.Fatalf("deferred body: %v", err)
	}
	m, err := s.GetMemory(ctx, "doc")
	if err != nil || m == nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertMemoryCAS(ctx, *m, m.Version, "updated", "tester"); err != nil {
		t.Fatal(err)
	}
	bodies, err = s.ReadMemoryBodies(ctx, []string{key})
	if err != nil || len(bodies) != 0 {
		t.Fatalf("old read key is still valid: %v", err)
	}
}
