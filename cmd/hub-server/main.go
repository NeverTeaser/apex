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
	"github.com/NeverTeaser/apex/internal/infra/ax"
	"github.com/NeverTeaser/apex/internal/infra/k8s"
	"github.com/NeverTeaser/apex/internal/infra/minio"
	"github.com/NeverTeaser/apex/internal/infra/postgres"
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
		if pgStore, err = postgres.Open(c, cfg.PostgresDSN); err != nil {
			cancel()
			fatal(logger, "init PostgreSQL + goose migrations failed", "error", err)
		}
		ver, _ := pgStore.CurrentMigrationVersion(c)
		logger.Info("PostgreSQL metadata store ready", "goose_version", ver)
		cancel()
		defer pgStore.Close()
	}

	hubSvc := service.NewHubService(cfg, axClient, secretClient, minioClient, service.NewSessionHub(), logger, docs.AgentSpecMD)
	{
		imgCtx, cancelImg := context.WithTimeout(context.Background(), 10*time.Second)
		hubSvc.ResolveConfiguredImages(imgCtx)
		cancelImg()
	}
	if pgStore != nil {
		hubSvc.WithMetadataStore(pgStore)
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		hubSvc.SyncLegacyFromMinIO(c)
		hubSvc.EnsureDefaultTenant(c)
		hubSvc.EnsureDefaultModelConfig(c)
		hubSvc.EnsureDefaultAdmin(c)
		cancel()
	}
	ctx, cancelBg := context.WithCancel(context.Background())
	defer cancelBg()
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go hubSvc.StartAutoSuspender(ctx)
	go hubSvc.StartRetentionPruner(ctx)
	go hubSvc.StartWebhookWorker(ctx)
	go hubSvc.StartDreamWorker(ctx)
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
	}

	httpSrv := &http.Server{Addr: cfg.ListenAddr, Handler: httpapi.NewServer(hubSvc, webDistFS(), logger).Handler(), ReadHeaderTimeout: 15 * time.Second}
	go func() {
		logger.Info("AX Agent Hub server listening", "addr", cfg.ListenAddr, "ax_server", cfg.AXServerAddr, "minio", cfg.MinIOEndpoint+"/"+cfg.MinIOBucket)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fatal(logger, "http server error", "error", err)
		}
	}()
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
	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
	if err := hubSvc.Shutdown(shutCtx); err != nil {
		logger.Warn("background drain timed out", "error", err)
	}
}
