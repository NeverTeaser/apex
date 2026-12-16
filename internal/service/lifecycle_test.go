package service

import (
	"context"
	"errors"
	"testing"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
)

type lifecycleRecorder struct {
	MetadataStore
	filter                     domain.LifecycleFilter
	starts                     []string
	runner, failure, sessionID string
}

func (s *lifecycleRecorder) BeginAgentStart(_ context.Context, _, _, src, sid string) (int64, error) {
	s.sessionID, s.starts = sid, append(s.starts, src)
	return int64(len(s.starts)), nil
}
func (s *lifecycleRecorder) FinishAgentStart(_ context.Context, _, _ string, _ int64, runner, failure string) error {
	s.runner, s.failure = runner, failure
	return nil
}
func (s *lifecycleRecorder) Lifecycle(_ context.Context, f domain.LifecycleFilter) (domain.LifecycleReport, error) {
	s.filter = f
	return domain.LifecycleReport{}, nil
}

type lifecycleAX struct {
	AXClient
	onResume func()
}

func (ax lifecycleAX) GetTask(_ context.Context, ns, n string) (map[string]any, error) {
	return map[string]any{"metadata": map[string]any{"name": n, "atespace": ns}}, nil
}
func (ax lifecycleAX) ResumeTask(context.Context, string, string) (map[string]any, error) {
	if ax.onResume != nil {
		ax.onResume()
	}
	return nil, errors.New("internal upstream error")
}

func TestObserveStart(t *testing.T) {
	ctx, meta, ax, hub := context.Background(), &lifecycleRecorder{}, &lifecycleAX{}, NewSessionHub()
	s := NewHubService(config.Config{}, ax, nil, nil, hub, nil, "").WithMetadataStore(meta)
	if _, err := s.ResumeTask(ctx, "test", "a"); err == nil || meta.failure != "resume_failed" || len(meta.starts) != 1 || meta.starts[0] != "manual" {
		t.Fatalf("manual failure: %v %+v", err, meta)
	}
	ax.onResume = func() {
		_, cleanup := hub.RegisterBridge("test", "a", "pi")
		t.Cleanup(cleanup)
		s.BridgeReady(ctx, "test", "a", "pi")
	}
	if err := s.EnsureBridgeOnline(ctx, "test", "a", "chat", true, nil); err != nil || meta.failure != "" || meta.runner != "pi" || len(meta.starts) != 2 || meta.starts[1] != "wake" || meta.sessionID != "chat" {
		t.Fatalf("wake despite resume error: %v %+v", err, meta)
	}
	if err := s.EnsureBridgeOnline(ctx, "test", "a", "chat", true, nil); err != nil || len(meta.starts) != 2 {
		t.Fatalf("online agent counted again: %v %+v", err, meta)
	}
}

func TestLifecycleAPIKeyScope(t *testing.T) {
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{AuthType: "api_key", User: domain.User{Role: "admin"}, TenantID: "test", Scopes: []string{"invoke"}, AllowedAgents: []string{"A"}})
	meta := &lifecycleRecorder{}
	s := NewHubService(config.Config{}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(meta)
	for _, pair := range [][2]string{{"other", ""}, {"test", "b"}} {
		if _, err := s.Lifecycle(ctx, pair[0], pair[1], "all", "", 1, 0); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("unauthorized query: %v", err)
		}
	}
	_, err := s.Lifecycle(ctx, "test", "", "24h", "agent_start", 200, -1)
	if f := meta.filter; err != nil || len(f.AllowedTasks) != 1 || f.AllowedTasks[0] != "a" || f.Atespace != "test" || f.From == nil || f.Limit != 100 || f.Offset != 0 {
		t.Fatalf("wrong query scope: %+v, %v", f, err)
	}
}
