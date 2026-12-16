package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type benchSlowStore struct {
	MetadataStore
	latency time.Duration
	runs    map[string]*domain.AgentRun
	events  map[string][]domain.RunEventRecord
	skills  map[string]domain.Skill
	mcps    map[string]domain.MCPServer
	agents  map[string]domain.SmartAgent
	models  map[string]domain.ModelConfig
	teams   map[string]domain.AgentTeam
	tenants map[string]domain.Tenant
	members map[string]domain.TenantMember
}

func (s *benchSlowStore) delay() {
	if s.latency > 0 {
		time.Sleep(s.latency)
	}
}
func (s *benchSlowStore) GetRun(_ context.Context, id string) (*domain.AgentRun, error) {
	s.delay()
	if r, ok := s.runs[id]; ok {
		cp := *r
		return &cp, nil
	}
	return nil, nil
}
func (s *benchSlowStore) GetLatestRunningRun(_ context.Context, _, _, _ string) (*domain.AgentRun, error) {
	for _, r := range s.runs {
		if r.Status == "running" {
			cp := *r
			return &cp, nil
		}
	}
	return nil, nil
}
func (s *benchSlowStore) ListRunEvents(_ context.Context, runID string, afterSeq int) ([]domain.RunEventRecord, error) {
	s.delay()
	var out []domain.RunEventRecord
	for _, ev := range s.events[runID] {
		if ev.Seq > afterSeq {
			out = append(out, ev)
		}
	}
	return out, nil
}
func (s *benchSlowStore) GetSkill(_ context.Context, id string) (*domain.Skill, error) {
	s.delay()
	if v, ok := s.skills[id]; ok {
		return &v, nil
	}
	return nil, nil
}
func (s *benchSlowStore) GetMCPServer(_ context.Context, id string) (*domain.MCPServer, error) {
	s.delay()
	if v, ok := s.mcps[id]; ok {
		return &v, nil
	}
	return nil, nil
}
func (s *benchSlowStore) GetSmartAgent(_ context.Context, id string) (*domain.SmartAgent, error) {
	s.delay()
	if v, ok := s.agents[id]; ok {
		return &v, nil
	}
	return nil, nil
}
func (s *benchSlowStore) ListSmartAgents(_ context.Context, _ string) ([]domain.SmartAgent, error) {
	s.delay()
	out := make([]domain.SmartAgent, 0, len(s.agents))
	for _, a := range s.agents {
		out = append(out, a)
	}
	return out, nil
}
func (s *benchSlowStore) GetModelConfig(_ context.Context, id string) (*domain.ModelConfig, error) {
	s.delay()
	if v, ok := s.models[id]; ok {
		return &v, nil
	}
	return nil, nil
}
func (s *benchSlowStore) ListModelConfigs(_ context.Context) ([]domain.ModelConfig, error) {
	s.delay()
	out := make([]domain.ModelConfig, 0, len(s.models))
	for _, m := range s.models {
		out = append(out, m)
	}
	return out, nil
}
func (s *benchSlowStore) ListTeams(_ context.Context) ([]domain.AgentTeam, error) {
	s.delay()
	out := make([]domain.AgentTeam, 0, len(s.teams))
	for _, t := range s.teams {
		out = append(out, t)
	}
	return out, nil
}
func (s *benchSlowStore) GetTenant(_ context.Context, id string) (*domain.Tenant, error) {
	s.delay()
	if t, ok := s.tenants[id]; ok {
		return &t, nil
	}
	return nil, nil
}
func (s *benchSlowStore) GetTenantMember(_ context.Context, tid, uid string) (*domain.TenantMember, error) {
	s.delay()
	if m, ok := s.members[tid+":"+uid]; ok {
		return &m, nil
	}
	return nil, nil
}
func (s *benchSlowStore) GetTaskOwner(_ context.Context, _, _ string) (*domain.TaskOwnerRecord, error) {
	return nil, nil
}

func BenchmarkFoldTurnEvents_5000Events(b *testing.B) {
	now := time.Now().UTC()
	evs := make([]domain.RunEventRecord, 5000)
	for i := range evs {
		tp := protocol.EventDelta
		if i < 2500 {
			tp = protocol.EventThinking
		}
		evs[i] = domain.RunEventRecord{
			Seq:       i + 1,
			RunID:     "run-fold",
			EventType: tp,
			Event:     protocol.BridgeEvent{ReqID: "run-fold", Task: "a1", Atespace: "default", Type: tp, Content: "chunk of model token output "},
			CreatedAt: now,
		}
	}
	store := &benchSlowStore{
		runs:   map[string]*domain.AgentRun{"run-fold": {ID: "run-fold", Atespace: "default", TaskName: "a1", SessionID: "s1", Status: "running", CreatedAt: now}},
		events: map[string][]domain.RunEventRecord{"run-fold": evs},
	}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(store)
	_, cleanup := svc.hub.RegisterBridge("default", "a1", "builtin")
	defer cleanup()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ar := svc.GetActiveSessionRun(context.Background(), "default", "a1", "s1")
		if ar == nil || len(ar.Turn.Content) == 0 {
			b.Fatalf("GetActiveSessionRun failed: ar=%+v", ar)
		}
	}
}

func BenchmarkProbeCollabRun_2000Events(b *testing.B) {
	now := time.Now().UTC()
	evs := make([]domain.RunEventRecord, 2000)
	for i := range evs {
		evs[i] = domain.RunEventRecord{
			Seq:       i + 1,
			RunID:     "run-probe",
			EventType: protocol.EventDelta,
			Event:     protocol.BridgeEvent{ReqID: "run-probe", Task: "w1", Atespace: "default", Type: protocol.EventDelta, Content: "tok"},
			CreatedAt: now,
		}
	}
	store := &benchSlowStore{
		runs:   map[string]*domain.AgentRun{"run-probe": {ID: "run-probe", Atespace: "default", TaskName: "w1", Status: "running", CreatedAt: now}},
		events: map[string][]domain.RunEventRecord{"run-probe": evs},
	}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(store)
	for _, rec := range evs {
		svc.hub.PublishEvent(rec.Event)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := svc.ProbeCollabRun(context.Background(), "run-probe")
		if err != nil || res.Status != "running" {
			b.Fatalf("ProbeCollabRun failed: err=%v res=%+v", err, res)
		}
	}
}

func BenchmarkSessionHubPublishEventParallel(b *testing.B) {
	hub := NewSessionHub()
	_, cleanup := hub.RegisterBridge("default", "agent-1", "builtin")
	defer cleanup()
	ev := protocol.BridgeEvent{ReqID: "req-missing", Atespace: "default", Task: "agent-1", Type: protocol.EventDelta, Content: "x"}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			hub.PublishEvent(ev)
		}
	})
}

func BenchmarkCompileBridgeProfile_10Skills_5MCPs(b *testing.B) {
	store := &benchSlowStore{
		latency: 500 * time.Microsecond,
		skills:  map[string]domain.Skill{},
		mcps:    map[string]domain.MCPServer{},
		agents:  map[string]domain.SmartAgent{},
		models:  map[string]domain.ModelConfig{"m1": {ID: "m1", ModelID: "gpt-5", APIProtocol: "openai-completions"}},
		teams:   map[string]domain.AgentTeam{},
	}
	var skillIDs []string
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("sk-%d", i)
		skillIDs = append(skillIDs, id)
		store.skills[id] = domain.Skill{ID: id, TenantID: "default", Slug: id, Name: id, Content: "instructions"}
	}
	var bindings []domain.SmartAgentMCPBinding
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("mcp-%d", i)
		bindings = append(bindings, domain.SmartAgentMCPBinding{MCPID: id})
		store.mcps[id] = domain.MCPServer{ID: id, TenantID: "default", Slug: id, Name: id, Transport: "http", Endpoint: "https://mcp.example.com", Enabled: true}
	}
	store.agents["sa-1"] = domain.SmartAgent{
		ID: "sa-1", Atespace: "default", Name: "Agent 1", TargetTask: "host-1",
		ModelConfigID: "m1", SkillIDs: skillIDs, MCPBindings: bindings, ConfigVersion: 1,
	}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(store)
	if _, err := svc.CompileBridgeProfile(context.Background(), "sa-1", ""); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := svc.CompileBridgeProfile(context.Background(), "sa-1", "")
		if err != nil || len(p.Skills) != 10 {
			b.Fatalf("CompileBridgeProfile failed: err=%v", err)
		}
	}
}

func BenchmarkListSmartAgents_NonAdmin_50Agents(b *testing.B) {
	store := &benchSlowStore{
		latency: 500 * time.Microsecond,
		agents:  map[string]domain.SmartAgent{},
		models:  map[string]domain.ModelConfig{},
		tenants: map[string]domain.Tenant{"t1": {ID: "t1", Name: "T1"}},
		members: map[string]domain.TenantMember{"t1:u1": {TenantID: "t1", UserID: "u1", Role: "developer"}},
	}
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("m-%d", i)
		store.models[id] = domain.ModelConfig{ID: id, TenantID: "t1", ModelID: id}
	}
	for i := 0; i < 50; i++ {
		id := fmt.Sprintf("sa-%02d", i)
		store.agents[id] = domain.SmartAgent{ID: id, Atespace: "t1", Name: id, OwnerID: "u1", Visibility: "tenant", ModelConfigID: fmt.Sprintf("m-%d", i%20)}
	}
	svc := NewHubService(config.Config{DefaultAtespace: "default"}, nil, nil, nil, NewSessionHub(), nil, "").WithMetadataStore(store)
	ctx := domain.WithAuthPrincipal(context.Background(), domain.AuthPrincipal{
		User:          domain.User{ID: "u1", Username: "dev", Role: "member"},
		AuthType:      "session",
		Scopes:        []string{"*"},
		AllowedAgents: []string{"*"},
	})
	ctx = domain.WithActiveTenant(ctx, "t1")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := svc.ListSmartAgents(ctx, "t1")
		if err != nil || len(list) != 50 {
			b.Fatalf("ListSmartAgents failed: err=%v len=%d", err, len(list))
		}
	}
}
