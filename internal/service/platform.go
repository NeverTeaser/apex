package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NeverTeaser/apex/internal/bridge/runtime"
	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/domain"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/infra/minio"
	"github.com/NeverTeaser/apex/internal/service/sessionid"
	"github.com/NeverTeaser/apex/internal/service/turn"
	"github.com/NeverTeaser/apex/pkg/protocol"
)

const (
	customTemplatesKey = "_registry/templates.json"
	transcriptPrefix   = sessionid.TranscriptPrefix
	registryPrefix     = "_registry/"
	teamsPrefix        = "_teams/"
	teamsRegistryKey   = "_teams/teams.json"
)

var (
	templateIDRegexp   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)
	taskNameRegexp     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	builtinTemplateIDs = []string{"builtin-react", "omp", "pi", "acp", "cli-json"}
	errInv, errFbd     = domain.ErrInvalidArgument, domain.ErrForbidden
	errNF, errUna      = domain.ErrNotFound, domain.ErrUnavailable
)

type (
	AXClient interface {
		ListGateways(ctx context.Context, atespace string) (map[string]any, error)
		CreateGateway(ctx context.Context, gw map[string]any) (map[string]any, error)
		UpdateGateway(ctx context.Context, gw map[string]any) (map[string]any, error)
		DeleteGateway(ctx context.Context, atespace, name string) error
		ListWorkspaces(ctx context.Context, atespace string) (map[string]any, error)
		GetWorkspace(ctx context.Context, atespace, name string) (map[string]any, error)
		CreateWorkspace(ctx context.Context, ws map[string]any) (map[string]any, error)
		DeleteWorkspace(ctx context.Context, atespace, name string) error
		ListTasks(ctx context.Context, atespace string) (map[string]any, error)
		GetTask(ctx context.Context, atespace, name string) (map[string]any, error)
		CreateTask(ctx context.Context, task map[string]any) (map[string]any, error)
		SuspendTask(ctx context.Context, atespace, name string) (map[string]any, error)
		ResumeTask(ctx context.Context, atespace, name string) (map[string]any, error)
		DeleteTask(ctx context.Context, atespace, name string) error
	}
	SecretStore interface {
		UpsertCredentialSecret(ctx context.Context, namespace, name, key, value string) error
		GetCredentialSecret(ctx context.Context, namespace, name, key string) (string, error)
	}
	scopedSecretManager interface {
		UpsertScopedCredentialSecret(ctx context.Context, namespace, name, key, value, tenantScope string) error
		EnsureCredentialSecretLabel(ctx context.Context, namespace, name, tenantScope string) error
		EnsureTenantCredentialPolicy(ctx context.Context, atespace string, allowedNamespaces []string) error
	}
	coreDNSZoneEnsurer interface {
		EnsureCoreDNSEgressZone(ctx context.Context, aliasZone string) error
	}
	ObjectStore interface {
		Bucket() string
		Endpoint() string
		EnsureBucket(ctx context.Context) error
		PutObject(ctx context.Context, key, contentType string, data []byte) error
		GetObject(ctx context.Context, key string) ([]byte, string, error)
		ListObjects(ctx context.Context, prefix string) ([]minio.ObjectInfo, error)
		DeleteObject(ctx context.Context, key string) error
	}
	artifactMetaStore interface {
		UpsertArtifactMeta(ctx context.Context, art protocol.ArtifactInfo) error
		DeleteArtifactMeta(ctx context.Context, objectKey string) error
		DeleteTaskArtifactMeta(ctx context.Context, atespace, taskName string) error
		CountArtifactsByTask(ctx context.Context, atespace string) (map[string]int, error)
		ListArtifactMeta(ctx context.Context, atespace, taskName string) ([]protocol.ArtifactInfo, error)
	}
	clusterResourceReader interface {
		GetClusterSnapshot(ctx context.Context) (domain.ClusterResourceSnapshot, error)
	}
	HubService struct {
		cfg                  config.Config
		ax                   AXClient
		secrets              SecretStore
		store                ObjectStore
		meta                 MetadataStore
		hub                  *SessionHub
		log                  *slog.Logger
		specMD               string
		collabMu             sync.Mutex
		collabCalls          map[string]int
		collabWorkers        map[string]map[string]struct{}
		keyTouchCache        *ttlCache[string, struct{}]
		activeTurnCache      *ttlCache[string, *cachedRunTurn]
		runUserArtifacts     *ttlCache[string, []protocol.ArtifactInfo]
		quotaCache           *ttlCache[string, domain.TenantQuota]
		resourceCache        *ttlCache[string, domain.SystemResourceStatus]
		harnessAgentCache    *ttlCache[string, domain.HarnessAgent]
		harness              *harness.Engine
		redis                redisHotStore
		harnessMu            sync.Mutex
		harnessCancels       map[string]context.CancelFunc
		harnessApprovals     *runtime.ApprovalBroker
		sandboxExecMu        sync.Mutex
		sandboxExecs         map[string]*liveSandboxExec
		lazyAcquireLocks     runtime.SessionLockMap
		warmPoolMu           sync.Mutex
		warmReplenishMu      sync.Mutex
		warmPool             map[string][]string
		bridgeHashMu         sync.Mutex
		bridgeHashPath       string
		bridgeHashHex        string
		bridgeHashSize       int64
		bridgeHashModNano    int64
		startedAt            time.Time
		limiter              *slidingWindowLimiter
		metrics              *Metrics
		outboxWorkerRunning  atomic.Bool
		outboxWake           chan struct{}
		dreamWorkerRunning   atomic.Bool
		dreamWake            chan struct{}
		dreamLLM             dreamLLMFunc
		swarmLoopRunning     atomic.Bool
		swarmWake            chan string
		swarmMu              sync.Mutex
		swarmWaiters         map[string]map[int]chan struct{}
		swarmNextWaiter      int
		swarmRetryAfter      map[string]time.Time
		swarmEndedTurn       map[string]int
		swarmLocks           runtime.SessionLockMap
		swarmClock           func() time.Time
		swarmStallThreshold  time.Duration
		bgWG                 sync.WaitGroup
		draining             atomic.Bool
		shutdownCh           chan struct{}
		shutdownOnce         sync.Once
		httpClient, whClient *http.Client
		webhookBackoffs      []time.Duration
		idleTimeoutUnit      time.Duration
		ephemeralSignKey     string
	}
	TurnBuilder = turn.Builder
)

func NewHubService(cfg config.Config, ax AXClient, secrets SecretStore, store ObjectStore, hub *SessionHub, logger *slog.Logger, specMD string) *HubService {
	ephKey, _ := randomHexBytes(16)
	svc := &HubService{
		cfg: cfg, ax: ax, secrets: secrets, store: store, hub: hub, log: cmp.Or(logger, slog.Default()), specMD: specMD,
		collabCalls: map[string]int{}, collabWorkers: map[string]map[string]struct{}{},
		keyTouchCache: newTTLCache[string, struct{}](4096), activeTurnCache: newTTLCache[string, *cachedRunTurn](512),
		runUserArtifacts: newTTLCache[string, []protocol.ArtifactInfo](1024),
		quotaCache:       newTTLCache[string, domain.TenantQuota](1024), resourceCache: newTTLCache[string, domain.SystemResourceStatus](8),
		harnessAgentCache: newTTLCache[string, domain.HarnessAgent](2048),
		harnessCancels:    map[string]context.CancelFunc{},
		harnessApprovals:  runtime.NewApprovalBroker(),
		sandboxExecs:      map[string]*liveSandboxExec{},
		warmPool:          map[string][]string{},
		startedAt:         time.Now(),
		limiter:           newSlidingWindowLimiter(), metrics: NewMetrics(),
		outboxWake:       make(chan struct{}, 1),
		dreamWake:        make(chan struct{}, 1),
		swarmWake:        make(chan string, 64),
		swarmWaiters:     map[string]map[int]chan struct{}{},
		swarmRetryAfter:  map[string]time.Time{},
		swarmEndedTurn:   map[string]int{},
		shutdownCh:       make(chan struct{}),
		httpClient:       &http.Client{Timeout: 20 * time.Second},
		whClient:         &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		ephemeralSignKey: ephKey,
	}
	if hub != nil {
		hub.SetSandboxCancelHandler(svc.cancelLocalSandboxExec)
	}
	return svc
}

// controlPlaneSigningKey derives an HMAC key using control-plane-only secrets that never enter sandbox pods.
func (s *HubService) controlPlaneSigningKey(purpose string) string {
	material := strings.Join([]string{s.cfg.MinIOSecretKey, s.cfg.PostgresDSN, s.cfg.RedisURL, s.cfg.AdminPassword}, "|")
	if strings.Trim(material, "|") == "" {
		material = s.ephemeralSignKey
	}
	return hmacHex32(material+"|"+s.cfg.BridgeToken, "cp-sign|"+purpose)
}

func (s *HubService) requireMeta(msg string) error {
	return rejectf(s.meta == nil, errUna, "%s", defaultStr(msg, "PostgreSQL 未启用"))
}
func (s *HubService) Config() config.Config { return s.cfg }
func (s *HubService) Hub() *SessionHub      { return s.hub }
func (s *HubService) Metrics() *Metrics     { return s.metrics }
func (s *HubService) SpecMarkdown() string {
	brand := s.BrandName()
	if brand == "" || brand == "Apex" {
		return s.specMD
	}
	return strings.ReplaceAll(s.specMD, "Apex", brand)
}
func (s *HubService) BrandName() string { return defaultStr(s.cfg.BrandName, "Apex") }
func (s *HubService) DefaultGatewayName() string {
	return defaultStr(s.cfg.DefaultGatewayName, "platform-ai-gw")
}
func (s *HubService) EgressAliasDomain() string                     { return normalizeAliasDomain(s.cfg.EgressAliasDomain) }
func (s *HubService) WithMetadataStore(m MetadataStore) *HubService { s.meta = m; return s }
func (s *HubService) WithHarnessEngine(e *harness.Engine) *HubService {
	s.harness = e
	return s
}
func (s *HubService) WithRedisStore(r redisHotStore) *HubService {
	s.redis = r
	return s
}
func (s *HubService) HasMetadataStore() bool { return s.meta != nil }
func (s *HubService) normalizeAtespace(ns string) string {
	return defaultStr(ns, s.cfg.DefaultAtespace)
}
func (s *HubService) defaultTaskCPU() string    { return defaultStr(s.cfg.DefaultTaskCPU, "2") }
func (s *HubService) defaultTaskMemory() string { return defaultStr(s.cfg.DefaultTaskMemory, "2Gi") }

func (s *HubService) bridgeBinarySHA256() string {
	p := strings.TrimSpace(s.cfg.BridgeBinaryPath)
	if p == "" {
		return ""
	}
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		return ""
	}
	sz, mod := info.Size(), info.ModTime().UnixNano()
	s.bridgeHashMu.Lock()
	if s.bridgeHashPath == p && s.bridgeHashSize == sz && s.bridgeHashModNano == mod && s.bridgeHashHex != "" {
		h := s.bridgeHashHex
		s.bridgeHashMu.Unlock()
		return h
	}
	s.bridgeHashMu.Unlock()

	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	sum := hex.EncodeToString(h.Sum(nil))
	s.bridgeHashMu.Lock()
	s.bridgeHashPath, s.bridgeHashSize, s.bridgeHashModNano, s.bridgeHashHex = p, sz, mod, sum
	s.bridgeHashMu.Unlock()
	return sum
}

func (s *HubService) EnableClusterBus(verifyCtx, runCtx context.Context, bus ClusterBus) error {
	if bus == nil || s.hub == nil {
		return errInvalid("cluster bus and session hub are required")
	}
	if verifier, ok := bus.(ClusterBusVerifier); ok {
		if err := verifier.Verify(verifyCtx); err != nil {
			return fmt.Errorf("cluster bus verification failed: %w", err)
		}
	}
	var loader runEventLoader
	var saver runEventSaver
	if s.meta != nil {
		loader = func(lctx context.Context, runID string, seq int) (*domain.RunEventRecord, error) {
			events, err := s.meta.ListRunEvents(lctx, runID, max(0, seq-1))
			if err != nil {
				return nil, err
			}
			for i := range events {
				if events[i].Seq == seq {
					return &events[i], nil
				}
			}
			return nil, nil
		}
		saver = func(sctx context.Context, runID string, ev protocol.BridgeEvent) (int, error) {
			return s.meta.AppendRunEvent(sctx, runID, ev)
		}
	}
	s.hub.WithClusterBus(bus, loader)
	s.hub.WithClusterHooks(saver, func(approvalID string, approved bool, reason string) {
		if s.harnessApprovals != nil {
			s.harnessApprovals.Resolve(approvalID, runtime.ApprovalDecision{Approved: approved, Reason: reason})
		}
	})
	go s.hub.StartClusterSync(runCtx)
	return nil
}

func (s *HubService) BeginDrain()      { s.draining.Store(true) }
func (s *HubService) IsDraining() bool { return s.draining.Load() }

func (s *HubService) ReadyCheck(ctx context.Context) (bool, map[string]any) {
	if s.draining.Load() {
		return false, map[string]any{
			"status": "draining",
			"time":   time.Now().UTC().Format(time.RFC3339),
		}
	}
	pgReady := true
	if s.meta != nil {
		pgReady = false
		withTimeout(ctx, 2*time.Second, func(c context.Context) {
			pgReady = s.meta.Ping(c) == nil
		})
	}
	redisReady := true
	if s.redis != nil {
		redisReady = false
		withTimeout(ctx, 2*time.Second, func(c context.Context) {
			redisReady = s.redis.Ping(c) == nil
		})
	}
	haMode := defaultStr(s.cfg.HAMode, "local")
	haStatus := s.hub.ClusterBusStatus(haMode)
	haReady := haMode == "local" || (haStatus.Enabled && haStatus.Ready)
	ok := pgReady && redisReady && haReady
	return ok, map[string]any{
		"status":   pick(ok, "ready", "not_ready"),
		"time":     time.Now().UTC().Format(time.RFC3339),
		"postgres": map[string]any{"enabled": s.meta != nil, "ready": pgReady},
		"redis":    map[string]any{"enabled": s.redis != nil, "ready": redisReady},
		"ha_bus":   haStatus,
	}
}

func (s *HubService) loadJSON(ctx context.Context, key string, dst any) bool {
	if s.store == nil {
		return false
	}
	data, _, err := s.store.GetObject(ctx, key)
	return err == nil && json.Unmarshal(data, dst) == nil
}

func (s *HubService) saveJSON(ctx context.Context, key string, val any) error {
	if s.store == nil {
		return errUnavail("MinIO is not configured")
	} else if raw, err := json.MarshalIndent(val, "", "  "); err != nil {
		return errUp(err)
	} else if err := s.store.EnsureBucket(ctx); err != nil {
		return errUp(err)
	} else {
		return errUp(s.store.PutObject(ctx, key, "application/json", raw))
	}
}

func (s *HubService) SyncLegacyFromMinIO(ctx context.Context) {
	if s.meta == nil || s.store == nil {
		return
	}
	var legacyTpls []domain.AgentTemplate
	if tpls, err := s.meta.ListTemplates(ctx); err == nil && len(tpls) == 0 && s.loadJSON(ctx, customTemplatesKey, &legacyTpls) {
		for _, t := range legacyTpls {
			_ = s.meta.UpsertTemplate(ctx, t)
		}
	}
	var legacyTeams []domain.AgentTeam
	if teams, err := s.meta.ListTeams(ctx); err == nil && len(teams) == 0 && s.loadJSON(ctx, teamsRegistryKey, &legacyTeams) {
		for _, tm := range legacyTeams {
			_ = s.meta.UpsertTeam(ctx, tm)
			var msgs []domain.TeamBoardMessage
			if s.loadJSON(ctx, teamBoardKey(tm.ID), &msgs) {
				for _, m := range msgs {
					_ = s.meta.AppendBoardMessage(ctx, m)
				}
			}
		}
	}
	if am, ok := s.meta.(artifactMetaStore); ok {
		if counts, err := am.CountArtifactsByTask(ctx, ""); err == nil && len(counts) == 0 {
			if objs, lerr := s.store.ListObjects(ctx, ""); lerr == nil {
				for _, o := range objs {
					if isInternalObjectKey(o.Key) {
						continue
					}
					if parts := strings.SplitN(o.Key, "/", 3); len(parts) == 3 && parts[0] != "" && parts[1] != "" && parts[2] != "" {
						_ = am.UpsertArtifactMeta(ctx, protocol.ArtifactInfo{
							Key: o.Key, Atespace: parts[0], Task: parts[1], Filename: parts[2], Size: o.Size, LastModified: o.LastModified,
						})
					}
				}
			}
		}
	}
}

func (s *HubService) SystemInfo(ctx context.Context) map[string]any {
	var minioReady, pgReady bool
	var pgVer int64
	var wg sync.WaitGroup
	_, binErr := os.Stat(s.cfg.BridgeBinaryPath)
	if s.store != nil {
		wg.Go(func() {
			withTimeout(ctx, 2*time.Second, func(c context.Context) {
				if checker, ok := s.store.(interface{ CheckBucket(context.Context) error }); ok {
					minioReady = checker.CheckBucket(c) == nil
				} else {
					minioReady = s.store.EnsureBucket(c) == nil
				}
			})
		})
	}
	if s.meta != nil {
		wg.Go(func() {
			withTimeout(ctx, 2*time.Second, func(c context.Context) {
				if pgReady = s.meta.Ping(c) == nil; pgReady {
					pgVer, _ = s.meta.CurrentMigrationVersion(c)
				}
			})
		})
	}
	templates, models := s.ListTemplates(ctx), s.ListModelConfigs(ctx)
	wg.Wait()
	return map[string]any{
		"brand_name": s.BrandName(), "ax_server": s.cfg.AXServerAddr, "platform_bridge_url": s.cfg.BridgeBaseURL(), "bridge_binary_ready": binErr == nil, "default_atespace": s.cfg.DefaultAtespace, "default_gateway_name": s.DefaultGatewayName(), "egress_alias_domain": s.EgressAliasDomain(), "extra_default_egress_hosts": s.cfg.ExtraDefaultEgressHosts, "default_image": s.cfg.DefaultImage, "default_task_cpu": s.defaultTaskCPU(), "default_task_memory": s.defaultTaskMemory(), "default_secret": s.cfg.DefaultSecret, "default_ai_base_url": s.cfg.DefaultAIBaseURL, "default_model": s.cfg.DefaultModel, "auto_suspend_seconds": int(s.cfg.AutoSuspendIdle.Seconds()), "ha_mode": defaultStr(s.cfg.HAMode, "local"), "ha_bus": s.hub.ClusterBusStatus(defaultStr(s.cfg.HAMode, "local")),
		"postgres": map[string]any{"enabled": s.meta != nil, "ready": pgReady, "migration_version": pgVer}, "minio": map[string]any{"enabled": s.store != nil, "ready": minioReady, "endpoint": s.cfg.MinIOEndpoint, "bucket": s.cfg.MinIOBucket},
		"templates": templates, "models": models,
	}
}

func NewTurnBuilder(runner string) *TurnBuilder { return turn.NewBuilder(runner) }
func FoldEventsToTurn(events []domain.RunEventRecord, runner, sessionID string) (domain.TranscriptMessage, string, int) {
	return turn.FoldEvents(events, runner, sessionID)
}
func ApplyEventToTurn(msg *domain.TranscriptMessage, ev protocol.BridgeEvent) {
	turn.ApplyEvent(msg, ev)
}
func NormalizeSessionID(raw string) (string, error) { return sessionid.Normalize(raw) }
func EndUserSessionPrefix(endUserID string) string  { return sessionid.EndUserPrefix(endUserID) }
func MapEndUserSessionID(ctx context.Context, rawSessionID string) (string, string, error) {
	return sessionid.MapEndUser(ctx, rawSessionID)
}
func transcriptKey(ns, task, sid string) string { return sessionid.TranscriptKey(ns, task, sid) }
