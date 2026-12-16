package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/testutil"
)

func TestMapEndUserSessionIDIsolation(t *testing.T) {
	if clean, mapped, err := MapEndUserSessionID(context.Background(), ""); err != nil || clean != "default" || mapped != "default" {
		t.Fatalf("no-end-user: %q %q %v", clean, mapped, err)
	}
	ctxA, ctxB := domain.WithEndUserID(context.Background(), "alice@corp.com"), domain.WithEndUserID(context.Background(), "bob@corp.com")
	cleanA, mappedA, errA := MapEndUserSessionID(ctxA, "default")
	cleanB, mappedB, errB := MapEndUserSessionID(ctxB, "default")
	if errA != nil || errB != nil || cleanA != "default" || cleanB != "default" || mappedA == mappedB || !strings.HasPrefix(mappedA, "eu_") || !strings.HasPrefix(mappedB, "eu_") {
		t.Fatalf("isolation: (%q,%q,%v) vs (%q,%q,%v)", cleanA, mappedA, errA, cleanB, mappedB, errB)
	}
	if c2, m2, err := MapEndUserSessionID(ctxA, mappedA); err != nil || c2 != "default" || m2 != mappedA {
		t.Fatalf("idempotency: %q %q %v", c2, m2, err)
	}
	if _, mappedLong, err := MapEndUserSessionID(ctxA, strings.Repeat("a", 60)); err != nil || len(mappedLong) > 64 {
		t.Fatalf("long sid: len=%d err=%v", len(mappedLong), err)
	}
}

func TestGetRunEnforcesEndUserIsolation(t *testing.T) {
	euPrefix, meta := EndUserSessionPrefix("alice"), testutil.NewMemMeta()
	meta.Runs["run-alice"] = &domain.AgentRun{ID: "run-alice", Atespace: "default", TaskName: "worker", SessionID: euPrefix + "chat-1", EndUserID: "alice", Status: "completed"}
	svc := &HubService{meta: meta}

	if got, err := svc.GetRun(domain.WithEndUserID(context.Background(), "alice"), "run-alice"); err != nil || got.SessionID != "chat-1" || got.EndUserID != "alice" {
		t.Fatalf("alice GetRun: %+v err=%v", got, err)
	}
	if _, err := svc.GetRun(domain.WithEndUserID(context.Background(), "bob"), "run-alice"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for bob, got %v", err)
	}
	if unscoped, err := svc.GetRun(context.Background(), "run-alice"); err != nil || unscoped.SessionID != euPrefix+"chat-1" {
		t.Fatalf("unscoped GetRun: %+v err=%v", unscoped, err)
	}
}
