package main

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"apex-portal-demo/internal/apexclient"
	"apex-portal-demo/internal/config"
	"apex-portal-demo/internal/server"
)

//go:embed all:webdist
var embeddedWebFS embed.FS

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	cfg, err := config.LoadFromEnv()
	if err != nil {
		log.Error("load portal config failed", "error", err)
		os.Exit(1)
	}
	webFS, _ := fs.Sub(embeddedWebFS, "webdist")
	srv := &http.Server{Addr: cfg.ListenAddr, Handler: server.New(cfg, apexclient.New(cfg.ApexBaseURL, cfg.ApexAPIKey, cfg.DefaultTenant), webFS, log).Handler(), ReadHeaderTimeout: 15 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		log.Info("Apex Portal Demo listening", "addr", cfg.ListenAddr, "apex_base_url", cfg.ApexBaseURL, "guest_mode", cfg.GuestMode(), "brand", cfg.BrandName)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("portal server failed", "error", err)
			os.Exit(1)
		}
	}()
	<-ctx.Done()
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shut)
}
