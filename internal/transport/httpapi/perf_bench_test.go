package httpapi

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type streamBenchStore struct {
	service.MetadataStore
	mu          sync.Mutex
	run         domain.AgentRun
	events      []domain.RunEventRecord
	onFirstPoll func()
}

func (s *streamBenchStore) GetRun(_ context.Context, id string) (*domain.AgentRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run.ID != id {
		return nil, nil
	}
	cp := s.run
	return &cp, nil
}
func (s *streamBenchStore) ListRunEvents(_ context.Context, runID string, afterSeq int) ([]domain.RunEventRecord, error) {
	s.mu.Lock()
	var out []domain.RunEventRecord
	for _, ev := range s.events {
		if ev.RunID == runID && ev.Seq > afterSeq {
			out = append(out, ev)
		}
	}
	cb := s.onFirstPoll
	if cb != nil && len(out) == 0 {
		s.onFirstPoll = nil
	}
	s.mu.Unlock()
	if cb != nil && len(out) == 0 {
		go cb()
	}
	return out, nil
}
func (s *streamBenchStore) AppendRunEvent(_ context.Context, runID string, ev protocol.BridgeEvent) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seq := len(s.events) + 1
	s.events = append(s.events, domain.RunEventRecord{Seq: seq, RunID: runID, EventType: ev.Type, Event: ev, CreatedAt: time.Now().UTC()})
	return seq, nil
}
func (s *streamBenchStore) FinishRun(_ context.Context, runID, status, runner, model, content string, steps []domain.TranscriptStep, arts []protocol.ArtifactInfo, errMsg string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run.ID == runID && s.run.Status == "running" {
		s.run.Status = status
		s.run.Runner = runner
		s.run.Model = model
		s.run.Content = content
		s.run.Steps = steps
		s.run.Artifacts = arts
		s.run.ErrorMessage = errMsg
		return true, nil
	}
	return false, nil
}
func (s *streamBenchStore) ListModelConfigs(_ context.Context) ([]domain.ModelConfig, error) {
	return nil, nil
}
func (s *streamBenchStore) ListWebhooks(_ context.Context, _ string) ([]domain.Webhook, error) {
	return nil, nil
}
func (s *streamBenchStore) ListTeams(_ context.Context) ([]domain.AgentTeam, error) { return nil, nil }
func (s *streamBenchStore) AppendTranscriptTurn(_ context.Context, _, _, _ string, _, _ domain.TranscriptMessage) error {
	return nil
}
func (s *streamBenchStore) UpdateRunMetrics(_ context.Context, _ string, _ domain.RunFinishMetrics) error {
	return nil
}
func (s *streamBenchStore) GetTaskOwner(_ context.Context, _, _ string) (*domain.TaskOwnerRecord, error) {
	return nil, nil
}
func (s *streamBenchStore) GetSession(_ context.Context, _ string) (*domain.UserSession, error) {
	return &domain.UserSession{UserID: "u1", ExpiresAt: time.Now().Add(time.Hour)}, nil
}
func (s *streamBenchStore) GetUserByID(_ context.Context, _ string) (*domain.User, error) {
	return &domain.User{ID: "u1", Username: "admin", Role: "admin"}, nil
}

func BenchmarkStreamRunEventDeliveryLatency(b *testing.B) {
	store := &streamBenchStore{}
	svc := service.NewHubService(config.Config{DefaultAtespace: "default", BridgeToken: "tok"}, nil, nil, nil, service.NewSessionHub(), nil, "").WithMetadataStore(store)
	_, cleanup := svc.Hub().RegisterBridge("default", "agent-1", "builtin")
	defer cleanup()
	srv := NewServer(svc, nil, nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		store.mu.Lock()
		store.run = domain.AgentRun{ID: "run-sse", Atespace: "default", TaskName: "agent-1", SessionID: "s1", Status: "running", CreatedAt: time.Now().UTC()}
		store.events = nil
		store.onFirstPoll = func() {
			time.Sleep(100 * time.Microsecond)
			svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
				ReqID: "run-sse", Atespace: "default", Task: "agent-1", Type: protocol.EventDelta, Content: "hello",
			})
			svc.RecordBridgeEvent(context.Background(), protocol.BridgeEvent{
				ReqID: "run-sse", Atespace: "default", Task: "agent-1", Type: protocol.EventDone,
			})
		}
		store.mu.Unlock()
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/rpc/v1/run.stream", strings.NewReader(`{"id":"run-sse","after_seq":0}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Cookie", "ka_session=bench-tok")
		resp, err := ts.Client().Do(req)
		if err != nil {
			b.Fatal(err)
		}
		sc := bufio.NewScanner(resp.Body)
		gotDone := false
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "event: done") {
				gotDone = true
				break
			}
		}
		_ = resp.Body.Close()
		if !gotDone {
			b.Fatal("did not receive done event")
		}
	}
}
