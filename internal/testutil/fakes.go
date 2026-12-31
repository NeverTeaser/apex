package testutil

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

type (
	cx    = context.Context
	anyM  = map[string]any
	evRec = domain.RunEventRecord
	tMsg  = domain.TranscriptMessage
	tSess = domain.TaskSessionSummary
)

func gGet[V any](mu *sync.Mutex, m map[string]V, k string) (*V, error) {
	mu.Lock()
	defer mu.Unlock()
	if v, ok := m[k]; ok {
		return &v, nil
	}
	return nil, nil
}
func gGetMany[V any](mu *sync.Mutex, m map[string]V, ids []string) (map[string]V, error) {
	mu.Lock()
	defer mu.Unlock()
	out := make(map[string]V, len(ids))
	for _, id := range ids {
		if v, ok := m[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}
func gPut[V any](mu *sync.Mutex, m map[string]V, k string, v V) error {
	mu.Lock()
	m[k] = v
	mu.Unlock()
	return nil
}
func gDel[V any](mu *sync.Mutex, m map[string]V, k string) (bool, error) {
	mu.Lock()
	defer mu.Unlock()
	_, ok := m[k]
	delete(m, k)
	return ok, nil
}
func gDelV[V any](mu *sync.Mutex, m map[string]V, k string) error { _, _ = gDel(mu, m, k); return nil }
func gList[V any](mu *sync.Mutex, m map[string]V, keep func(V) bool) ([]V, error) {
	mu.Lock()
	defer mu.Unlock()
	out := make([]V, 0, len(m))
	for _, v := range m {
		if keep == nil || keep(v) {
			out = append(out, v)
		}
	}
	return out, nil
}
func gFind[V any](mu *sync.Mutex, m map[string]V, pred func(V) bool) (*V, error) {
	mu.Lock()
	defer mu.Unlock()
	for _, v := range m {
		if pred(v) {
			return &v, nil
		}
	}
	return nil, nil
}
func gListSort[V any](mu *sync.Mutex, m map[string]V, keep func(V) bool, id func(V) string) ([]V, error) {
	out, _ := gList(mu, m, keep)
	sort.Slice(out, func(i, j int) bool { return id(out[i]) < id(out[j]) })
	return out, nil
}
func gSliceGet[V any](mu *sync.Mutex, m map[string][]V, k string, tail int) ([]V, error) {
	mu.Lock()
	defer mu.Unlock()
	s := m[k]
	if tail > 0 && len(s) > tail {
		s = s[len(s)-tail:]
	}
	return append([]V(nil), s...), nil
}
func gSliceAdd[V any](mu *sync.Mutex, m map[string][]V, k string, vs ...V) error {
	mu.Lock()
	m[k] = append(m[k], vs...)
	mu.Unlock()
	return nil
}
func gRunList(mu *sync.Mutex, m map[string]*domain.AgentRun, pred func(*domain.AgentRun) bool) []domain.AgentRun {
	mu.Lock()
	defer mu.Unlock()
	var out []domain.AgentRun
	for _, r := range m {
		if pred(r) {
			out = append(out, *r)
		}
	}
	return out
}
func gFilter[V any](mu *sync.Mutex, sp *[]V, keep func(V) bool, limit int) []V {
	mu.Lock()
	defer mu.Unlock()
	var out []V
	for _, v := range *sp {
		if keep(v) {
			out = append(out, v)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// MemMeta is a full thread-safe in-memory MetadataStore for unit/integration/property tests.
type MemMeta struct {
	Mu                    sync.Mutex
	Templates             map[string]domain.AgentTemplate
	Workspaces            map[string]domain.UserWorkspaceRecord
	TaskOwners            map[string]domain.TaskOwnerRecord
	Teams                 map[string]domain.AgentTeam
	Board                 map[string][]domain.TeamBoardMessage
	Swarms                map[string]domain.Swarm
	SwarmMembers          map[string]map[string]domain.SwarmMember
	SwarmPosts            map[string][]domain.SwarmPost
	Sessions              map[string][]tSess
	Msgs                  map[string][]tMsg
	Runs                  map[string]*domain.AgentRun
	Events                map[string][]evRec
	Models                map[string]domain.ModelConfig
	Users                 map[string]domain.User
	UserSess              map[string]domain.UserSession
	Keys                  map[string]domain.APIKey
	Tenants               map[string]domain.Tenant
	Members               map[string]domain.TenantMember
	Webhooks              map[string]domain.Webhook
	Deliveries            []domain.WebhookDelivery
	Triggers              map[string]domain.AgentTrigger
	TriggerDeliveries     []domain.TriggerDelivery
	Skills                map[string]domain.Skill
	MCPs                  map[string]domain.MCPServer
	EnvProfiles           map[string]domain.EnvProfile
	Memories              map[string]domain.Memory
	MemoryVersions        map[string][]domain.MemoryVersion
	DreamJobs             map[string]domain.MemoryDreamJob
	SessionConfigs        map[string]domain.SessionConfig
	HarnessAgents         map[string]domain.HarnessAgent
	SessionSandboxes      map[string]domain.SessionSandboxLease
	SandboxTemplates      map[string]domain.SandboxTemplate
	SandboxPolicies       map[string]domain.SandboxPolicyRecord
	SandboxExecutions     map[string]domain.SandboxExecution
	StorageSpaces         map[string]domain.StorageSpace
	StorageVersions       map[string][]domain.StorageVersion
	StorageEntries        map[string][]domain.StorageEntry
	StorageUploadReceipts map[string]map[string]UploadReceiptEntry
	Artifacts             map[string]protocol.ArtifactInfo
	Quotas                map[string]domain.TenantQuota
	AuditLogs             []domain.AuditLog
	Outbox                map[string]domain.WebhookOutboxItem
	Approvals             map[string]domain.ToolApproval
	Starts                map[string]int64
	NextStartID           int64
	Stats                 domain.RunStats
	AutoTenant            bool
}

func NewMemMeta() *MemMeta {
	return &MemMeta{
		Templates: map[string]domain.AgentTemplate{}, Workspaces: map[string]domain.UserWorkspaceRecord{},
		TaskOwners: map[string]domain.TaskOwnerRecord{}, Teams: map[string]domain.AgentTeam{},
		Board:  map[string][]domain.TeamBoardMessage{},
		Swarms: map[string]domain.Swarm{}, SwarmMembers: map[string]map[string]domain.SwarmMember{}, SwarmPosts: map[string][]domain.SwarmPost{},
		Sessions: map[string][]tSess{},
		Msgs:     map[string][]tMsg{}, Runs: map[string]*domain.AgentRun{}, Events: map[string][]evRec{},
		Models: map[string]domain.ModelConfig{}, Users: map[string]domain.User{}, UserSess: map[string]domain.UserSession{},
		Keys: map[string]domain.APIKey{}, Tenants: map[string]domain.Tenant{"default": {ID: "default", Slug: "default", Name: "Default"}},
		Members: map[string]domain.TenantMember{}, Webhooks: map[string]domain.Webhook{}, Triggers: map[string]domain.AgentTrigger{}, Skills: map[string]domain.Skill{},
		MCPs: map[string]domain.MCPServer{}, EnvProfiles: map[string]domain.EnvProfile{}, Memories: map[string]domain.Memory{},
		MemoryVersions: map[string][]domain.MemoryVersion{}, DreamJobs: map[string]domain.MemoryDreamJob{}, SessionConfigs: map[string]domain.SessionConfig{},
		HarnessAgents:     map[string]domain.HarnessAgent{},
		SessionSandboxes:  map[string]domain.SessionSandboxLease{},
		SandboxTemplates:  map[string]domain.SandboxTemplate{},
		SandboxExecutions: map[string]domain.SandboxExecution{},
		StorageSpaces:     map[string]domain.StorageSpace{},
		StorageVersions:   map[string][]domain.StorageVersion{},
		StorageEntries:    map[string][]domain.StorageEntry{},
		Artifacts:         map[string]protocol.ArtifactInfo{}, Quotas: map[string]domain.TenantQuota{},
		Outbox: map[string]domain.WebhookOutboxItem{}, Approvals: map[string]domain.ToolApproval{},
		Starts: map[string]int64{},
	}
}

func (m *MemMeta) Ping(cx) error                             { return nil }
func (m *MemMeta) CurrentMigrationVersion(cx) (int64, error) { return 27, nil }
func (m *MemMeta) GetRunStats(cx, string, string, string, *time.Time) (domain.RunStats, error) {
	return m.Stats, nil
}
func (m *MemMeta) ListGlobalSessions(cx, string, string, string, string, int, int) ([]domain.GlobalSessionSummary, error) {
	return nil, nil
}
func (m *MemMeta) Lifecycle(_ cx, f domain.LifecycleFilter) (domain.LifecycleReport, error) {
	return domain.LifecycleReport{Events: []domain.LifecycleEvent{{ID: int64(f.Limit)}}}, nil
}
func (m *MemMeta) ListTemplates(cx) ([]domain.AgentTemplate, error) {
	return gList(&m.Mu, m.Templates, nil)
}
func (m *MemMeta) UpsertTemplate(_ cx, t domain.AgentTemplate) error {
	return gPut(&m.Mu, m.Templates, t.ID, t)
}
func (m *MemMeta) DeleteTemplate(_ cx, id string) (bool, error) { return gDel(&m.Mu, m.Templates, id) }
func (m *MemMeta) ListUserWorkspaces(_ cx, ns string) ([]domain.UserWorkspaceRecord, error) {
	return gList(&m.Mu, m.Workspaces, func(w domain.UserWorkspaceRecord) bool { return ns == "" || w.Atespace == ns })
}
func (m *MemMeta) UpsertUserWorkspace(_ cx, w domain.UserWorkspaceRecord) error {
	return gPut(&m.Mu, m.Workspaces, w.Atespace+"/"+w.Name, w)
}
func (m *MemMeta) DeleteUserWorkspace(_ cx, ns, n string) error {
	return gDelV(&m.Mu, m.Workspaces, ns+"/"+n)
}
func (m *MemMeta) ListTaskOwners(_ cx, ns string) (map[string]domain.TaskOwnerRecord, error) {
	list, _ := gList(&m.Mu, m.TaskOwners, func(r domain.TaskOwnerRecord) bool { return ns == "" || r.Atespace == ns })
	out := make(map[string]domain.TaskOwnerRecord, len(list))
	for _, r := range list {
		out[r.TaskName] = r
	}
	return out, nil
}
func (m *MemMeta) GetTaskOwner(_ cx, ns, t string) (*domain.TaskOwnerRecord, error) {
	return gGet(&m.Mu, m.TaskOwners, ns+"/"+t)
}
func (m *MemMeta) UpsertTaskOwner(_ cx, r domain.TaskOwnerRecord) error {
	return gPut(&m.Mu, m.TaskOwners, r.Atespace+"/"+r.TaskName, r)
}
func (m *MemMeta) DeleteTaskOwner(_ cx, ns, t string) error {
	return gDelV(&m.Mu, m.TaskOwners, ns+"/"+t)
}
func (m *MemMeta) ListModelConfigs(cx) ([]domain.ModelConfig, error) {
	return gList(&m.Mu, m.Models, nil)
}
func (m *MemMeta) GetModelConfig(_ cx, id string) (*domain.ModelConfig, error) {
	return gGet(&m.Mu, m.Models, id)
}
func (m *MemMeta) DeleteModelConfig(_ cx, id string) (bool, error) { return gDel(&m.Mu, m.Models, id) }
func (m *MemMeta) UpsertModelConfig(_ cx, mc domain.ModelConfig) error {
	m.Mu.Lock()
	if mc.IsDefault && !mc.IsShared {
		for k, cur := range m.Models {
			if cur.TenantID == mc.TenantID && !cur.IsShared {
				cur.IsDefault = false
				m.Models[k] = cur
			}
		}
	}
	m.Models[mc.ID] = mc
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) ListTaskSessions(_ cx, ns, task string) ([]tSess, error) {
	return gSliceGet(&m.Mu, m.Sessions, ns+"/"+task, 0)
}
func (m *MemMeta) UpsertTaskSession(_ cx, ns, task, sid, title string) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	k, now := ns+"/"+task, time.Now().UTC()
	for i := range m.Sessions[k] {
		if m.Sessions[k][i].SessionID == sid {
			m.Sessions[k][i].LastMessage, m.Sessions[k][i].LastUpdatedAt = title, now
			return nil
		}
	}
	m.Sessions[k] = append(m.Sessions[k], tSess{SessionID: sid, LastMessage: title, LastUpdatedAt: now})
	return nil
}
func (m *MemMeta) DeleteTaskSession(_ cx, ns, task, sid string) error {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	k, kept := ns+"/"+task, []tSess(nil)
	for _, s := range m.Sessions[k] {
		if s.SessionID != sid {
			kept = append(kept, s)
		}
	}
	m.Sessions[k] = kept
	delete(m.Msgs, k+"/"+sid)
	return nil
}
func (m *MemMeta) ListTranscript(_ cx, ns, task, sid string, _ int) ([]tMsg, error) {
	return gSliceGet(&m.Mu, m.Msgs, ns+"/"+task+"/"+sid, 0)
}
func (m *MemMeta) AppendTranscriptTurn(_ cx, ns, task, sid string, u, a tMsg) error {
	return gSliceAdd(&m.Mu, m.Msgs, ns+"/"+task+"/"+sid, u, a)
}
func (m *MemMeta) ClearTranscript(_ cx, ns, t, s string) error {
	return gDelV(&m.Mu, m.Msgs, ns+"/"+t+"/"+s)
}
func (m *MemMeta) CreateRun(_ cx, r domain.AgentRun) error {
	cp := r
	return gPut(&m.Mu, m.Runs, r.ID, &cp)
}
func (m *MemMeta) GetRun(_ cx, id string) (*domain.AgentRun, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if r, ok := m.Runs[id]; ok && r != nil {
		cp := *r
		return &cp, nil
	}
	return nil, nil
}
func (m *MemMeta) GetLatestRunningRun(_ cx, ns, task, sid string) (*domain.AgentRun, error) {
	if rs := gRunList(&m.Mu, m.Runs, func(r *domain.AgentRun) bool {
		return r.Atespace == ns && r.TaskName == task && r.SessionID == sid && r.Status == "running"
	}); len(rs) > 0 {
		return &rs[0], nil
	}
	return nil, nil
}
func (m *MemMeta) AppendRunEvent(_ cx, runID string, ev protocol.BridgeEvent) (int, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	nextSeq := 1
	if n := len(m.Events[runID]); n > 0 {
		nextSeq = m.Events[runID][n-1].Seq + 1
	}
	seq := max(nextSeq, ev.Seq)
	ev.Seq = seq
	m.Events[runID] = append(m.Events[runID], evRec{RunID: runID, Seq: seq, EventType: ev.Type, Event: ev, CreatedAt: time.Now().UTC()})
	return seq, nil
}
func (m *MemMeta) ListRunEvents(_ cx, runID string, afterSeq int) ([]evRec, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	var out []evRec
	for _, r := range m.Events[runID] {
		if r.Seq > afterSeq {
			out = append(out, r)
		}
	}
	return out, nil
}
func (m *MemMeta) FinishRun(_ cx, runID, status, runner, sid, content string, steps []domain.TranscriptStep, arts []protocol.ArtifactInfo, errMsg string) (bool, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	r, ok := m.Runs[runID]
	if !ok || r.Status != "running" {
		return false, nil
	}
	r.Status, r.Content, r.Steps, r.Artifacts, r.ErrorMessage = status, content, steps, arts, errMsg
	if runner != "" {
		r.Runner = runner
	}
	if sid != "" {
		r.SessionID = sid
	}
	now := time.Now().UTC()
	r.FinishedAt, r.DurationMs = &now, max(int64(0), now.Sub(r.CreatedAt).Milliseconds())
	return true, nil
}
func (m *MemMeta) SaveRunMessages(_ cx, runID string, messages []domain.TurnMessage) error {
	m.Mu.Lock()
	if r, ok := m.Runs[runID]; ok {
		r.Messages = append([]domain.TurnMessage(nil), messages...)
	}
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) UpdateRunMetrics(_ cx, runID string, mt domain.RunFinishMetrics) error {
	m.Mu.Lock()
	if r, ok := m.Runs[runID]; ok {
		r.Model, r.ModelConfigID, r.FirstTokenMs, r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens, r.EstimatedCost, r.CostCurrency, r.ToolCallCount = mt.Model, mt.ModelConfigID, mt.FirstTokenMs, mt.InputTokens, mt.OutputTokens, mt.CacheReadTokens, mt.CacheWriteTokens, mt.EstimatedCost, mt.CostCurrency, mt.ToolCallCount
	}
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) ListRuns(_ cx, f domain.RunFilter) (domain.RunListResult, error) {
	out := gRunList(&m.Mu, m.Runs, func(r *domain.AgentRun) bool {
		return (f.Atespace == "" || r.Atespace == f.Atespace) &&
			(f.TaskName == "" || r.TaskName == f.TaskName) &&
			(f.SessionID == "" || r.SessionID == f.SessionID) &&
			(f.Source == "" || r.Source == f.Source) &&
			(f.Status == "" || r.Status == f.Status) &&
			(f.EndUserID == "" || r.EndUserID == f.EndUserID) &&
			(!f.RootOnly || f.Source == domain.RunSourceCollab || (r.ParentRunID == "" && r.Source != domain.RunSourceCollab))
	})
	return domain.RunListResult{Runs: out, Total: len(out)}, nil
}
func (m *MemMeta) ListRunsByTrace(_ cx, traceID string) ([]domain.AgentRun, error) {
	return gRunList(&m.Mu, m.Runs, func(r *domain.AgentRun) bool { return r.TraceID == traceID || r.ID == traceID }), nil
}
func (m *MemMeta) BeginAgentStart(_ cx, ns, task, _, _ string) (int64, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	k := ns + "/" + task
	if m.Starts[k] != 0 {
		return 0, nil
	}
	m.NextStartID++
	m.Starts[k] = m.NextStartID
	return m.NextStartID, nil
}
func (m *MemMeta) FinishAgentStart(_ cx, ns, t string, _ int64, _, _ string) error {
	return gDelV(&m.Mu, m.Starts, ns+"/"+t)
}
func (m *MemMeta) UpsertArtifactMeta(_ cx, art protocol.ArtifactInfo) error {
	m.Mu.Lock()
	if m.Artifacts == nil {
		m.Artifacts = map[string]protocol.ArtifactInfo{}
	}
	m.Artifacts[art.Key] = art
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) DeleteArtifactMeta(_ cx, objectKey string) error {
	return gDelV(&m.Mu, m.Artifacts, objectKey)
}
func (m *MemMeta) DeleteTaskArtifactMeta(_ cx, atespace, taskName string) error {
	m.Mu.Lock()
	for k, a := range m.Artifacts {
		if a.Atespace == atespace && a.Task == taskName {
			delete(m.Artifacts, k)
		}
	}
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) CountArtifactsByTask(_ cx, atespace string) (map[string]int, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	out := map[string]int{}
	for _, a := range m.Artifacts {
		if atespace == "" || a.Atespace == atespace {
			out[a.Task]++
		}
	}
	return out, nil
}
func (m *MemMeta) ListArtifactMeta(_ cx, atespace, taskName string) ([]protocol.ArtifactInfo, error) {
	return gList(&m.Mu, m.Artifacts, func(a protocol.ArtifactInfo) bool {
		return (atespace == "" || a.Atespace == atespace) && (taskName == "" || a.Task == taskName)
	})
}
func (m *MemMeta) GetTenantQuota(_ cx, tenantID string) (*domain.TenantQuota, error) {
	return gGet(&m.Mu, m.Quotas, tenantID)
}
func (m *MemMeta) UpsertTenantQuota(_ cx, q domain.TenantQuota) error {
	m.Mu.Lock()
	if m.Quotas == nil {
		m.Quotas = map[string]domain.TenantQuota{}
	}
	q.UpdatedAt = time.Now().UTC()
	m.Quotas[q.TenantID] = q
	m.Mu.Unlock()
	return nil
}
func (m *MemMeta) GetTenantUsageSince(_ cx, tenantID string, since time.Time) (tokens int64, cost float64, err error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	for _, r := range m.Runs {
		if r.Atespace == tenantID && !r.CreatedAt.Before(since) {
			tokens += r.InputTokens + r.OutputTokens
			cost += r.EstimatedCost
		}
	}
	return tokens, cost, nil
}
func (m *MemMeta) PruneExpiredData(_ cx, cutoff time.Time, batchSize int) (domain.RetentionPruneResult, error) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if batchSize <= 0 {
		batchSize = 500
	}
	var res domain.RetentionPruneResult
	for id, r := range m.Runs {
		if int(res.RunsDeleted) >= batchSize {
			break
		}
		if r.Status != "running" && r.CreatedAt.Before(cutoff) {
			res.RunEventsDeleted += int64(len(m.Events[id]))
			delete(m.Events, id)
			delete(m.Runs, id)
			res.RunsDeleted++
		}
	}
	kept := m.Deliveries[:0]
	for _, d := range m.Deliveries {
		if d.CreatedAt.Before(cutoff) && int(res.WebhookDeliveriesDeleted) < batchSize {
			res.WebhookDeliveriesDeleted++
			continue
		}
		kept = append(kept, d)
	}
	m.Deliveries = kept
	return res, nil
}
