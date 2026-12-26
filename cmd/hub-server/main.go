package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/NeverTeaser/apex/docs"
	"github.com/NeverTeaser/apex/internal/config"
	"github.com/NeverTeaser/apex/internal/engine/harness"
	"github.com/NeverTeaser/apex/internal/infra/ax"
	"github.com/NeverTeaser/apex/internal/infra/k8s"
	"github.com/NeverTeaser/apex/internal/infra/minio"
	"github.com/NeverTeaser/apex/internal/infra/postgres"
	"github.com/NeverTeaser/apex/internal/infra/redis"
	"github.com/NeverTeaser/apex/internal/service"
	"github.com/NeverTeaser/apex/internal/transport/httpapi"
)

func fatal(logger *slog.Logger, msg string, kv ...any) {
	logger.Error(msg, kv...)
	os.Exit(1)
}

func main() {
	cfg, err := config.LoadFromEnv()
	if err != nil {
		fatal(slog.Default(), "load config failed", "error", err)
	}
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	var h slog.Handler = slog.NewTextHandler(os.Stdout, opts)
	if cfg.LogFormat == "json" {
		h = slog.NewJSONHandler(os.Stdout, opts)
	}
	logger := slog.New(h)
	slog.SetDefault(logger)

	axClient, err := ax.New(cfg.AXServerAddr)
	if err != nil {
		fatal(logger, "init AX gRPC client failed", "target", cfg.AXServerAddr, "error", err)
	}
	defer axClient.Close()

	secretClient, err := k8s.NewInCluster()
	if err != nil {
		logger.Warn("init K8s secret client failed", "error", err)
	}
	var minioClient *minio.Client
	if cfg.MinIOEndpoint != "" {
		if minioClient, err = minio.New(cfg.MinIOEndpoint, cfg.MinIOBucket, cfg.MinIOAccessKey, cfg.MinIOSecretKey); err != nil {
			logger.Warn("init MinIO client failed", "error", err)
		} else {
			c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if berr := minioClient.EnsureBucket(c); berr != nil {
				logger.Warn("MinIO bucket check deferred", "bucket", cfg.MinIOBucket, "error", berr)
			} else {
				logger.Info("MinIO artifact store ready", "endpoint", cfg.MinIOEndpoint, "bucket", cfg.MinIOBucket)
			}
			cancel()
		}
	}
	var pgStore *postgres.Store
	if cfg.PostgresDSN != "" {
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if pgStore, err = postgres.OpenWithMaxConns(c, cfg.PostgresDSN, cfg.DatabaseMaxOpenConns); err != nil {
			cancel()
			fatal(logger, "init PostgreSQL + goose migrations failed", "error", err)
		}
		ver, _ := pgStore.CurrentMigrationVersion(c)
		logger.Info("PostgreSQL metadata store ready", "goose_version", ver, "max_open_conns", cfg.DatabaseMaxOpenConns)
		cancel()
		defer pgStore.Close()
	}
	var redisClient *redis.Client
	if cfg.RedisURL != "" {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if redisClient, err = redis.Open(c, cfg.RedisURL); err != nil {
			cancel()
			if strings.EqualFold(cfg.HAMode, "redis") {
				fatal(logger, "init Redis client failed under HA_MODE=redis", "error", err)
			}
			logger.Warn("init Redis client failed; falling back to local hot state", "error", err)
		} else {
			logger.Info("Redis hot-state store ready")
			cancel()
			defer redisClient.Close()
		}
	}

	hubSvc := service.NewHubService(cfg, axClient, secretClient, minioClient, service.NewSessionHub(), logger, docs.AgentSpecMD)
	if redisClient != nil {
		hubSvc.WithRedisStore(redisClient)
	}
	if pgStore != nil {
		var locker harness.SessionLocker
		if redisClient != nil {
			locker = redisClient
		}
		hubSvc.WithHarnessEngine(harness.NewEngine(cfg.DirectMaxConcurrentRuns, locker))
	}
	{
		imgCtx, cancelImg := context.WithTimeout(context.Background(), 10*time.Second)
		hubSvc.ResolveConfiguredImages(imgCtx)
		hubSvc.EnsureCoreDNSEgressZone(imgCtx)
		cancelImg()
	}
	if pgStore != nil {
		hubSvc.WithMetadataStore(pgStore)
		c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		hubSvc.SyncLegacyFromMinIO(c)
		hubSvc.EnsureDefaultTenant(c)
		hubSvc.EnsureDefaultModelConfig(c)
		hubSvc.EnsureDefaultAdmin(c)
		hubSvc.SyncTenantCredentialPolicies(c)
		hubSvc.SyncDefaultGateways(c)
		hubSvc.MigrateLegacyBuiltinTasks(c)
		cancel()
	}
	ctx, cancelBg := context.WithCancel(context.Background())
	defer cancelBg()
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go hubSvc.StartAutoSuspender(ctx)
	go hubSvc.StartLazySandboxReaper(ctx)
	go hubSvc.StartRetentionPruner(ctx)
	go hubSvc.StartWebhookWorker(ctx)
	go hubSvc.StartDreamWorker(ctx)
	go hubSvc.StartTriggerScheduler(ctx)
	go hubSvc.StartSwarmLoop(ctx)
	if strings.EqualFold(cfg.HAMode, "postgres") {
		if pgStore == nil {
			fatal(logger, "HA_MODE=postgres requires PostgreSQL (DATABASE_URL); refusing to degrade to local mode")
		}
		pgBus, berr := postgres.NewClusterBus(pgStore, "apex_ha_bus", logger)
		if berr != nil {
			fatal(logger, "init postgres HA bus failed; refusing to degrade to local mode", "error", berr)
		}
		verifyCtx, cancelVerify := context.WithTimeout(ctx, 10*time.Second)
		berr = hubSvc.EnableClusterBus(verifyCtx, ctx, pgBus)
		cancelVerify()
		if berr != nil {
			fatal(logger, "verify postgres HA bus LISTEN/NOTIFY failed; refusing to degrade to local mode", "error", berr)
		}
		logger.Info("multi-replica HA bus enabled", "mode", "postgres", "instance_id", pgBus.InstanceID())
	} else if strings.EqualFold(cfg.HAMode, "redis") {
		if redisClient == nil {
			fatal(logger, "HA_MODE=redis requires REDIS_URL; refusing to degrade to local mode")
		}
		redisBus, berr := redis.NewClusterBus(redisClient, "apex:ha:bus", logger)
		if berr != nil {
			fatal(logger, "init redis HA bus failed; refusing to degrade to local mode", "error", berr)
		}
		verifyCtx, cancelVerify := context.WithTimeout(ctx, 10*time.Second)
		berr = hubSvc.EnableClusterBus(verifyCtx, ctx, redisBus)
		cancelVerify()
		if berr != nil {
			fatal(logger, "verify redis HA bus failed; refusing to degrade to local mode", "error", berr)
		}
		logger.Info("multi-replica HA bus enabled", "mode", "redis", "instance_id", redisBus.InstanceID())
	}
	if redisClient != nil {
		go redisClient.SubscribeInvalidations(ctx, hubSvc.HandleCacheInvalidation)
		go redisClient.SubscribeCancels(ctx, hubSvc.HandleRemoteCancel)
	}

	httpSrv := &http.Server{Addr: cfg.ListenAddr, Handler: httpapi.NewServer(hubSvc, webDistFS(), logger).Handler(), ReadHeaderTimeout: 15 * time.Second}
	go func() {
		logger.Info("AX Agent Hub server listening", "addr", cfg.ListenAddr, "ax_server", cfg.AXServerAddr, "minio", cfg.MinIOEndpoint+"/"+cfg.MinIOBucket)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fatal(logger, "http server error", "error", err)
		}
	}()
	go hubSvc.StartWarmSandboxPool(ctx)
	sig := <-sigCh
	hubSvc.BeginDrain()
	if sig == syscall.SIGTERM {
		drainSec := 5
		if raw := strings.TrimSpace(os.Getenv("SHUTDOWN_DRAIN_SECONDS")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n >= 0 && n <= 30 {
				drainSec = n
			}
		}
		if drainSec > 0 {
			logger.Info("draining traffic before HTTP shutdown", "signal", sig.String(), "drain_seconds", drainSec)
			time.Sleep(time.Duration(drainSec) * time.Second)
		}
	}
	logger.Info("shutting down gracefully...")
	cancelBg()
	hubSvc.Hub().CloseAllLocalBridges()
	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
	if err := hubSvc.Shutdown(shutCtx); err != nil {
		logger.Warn("background drain timed out", "error", err)
	}
}
