package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"chuongpl/calo-tracking/internal/config"
	"chuongpl/calo-tracking/internal/logger"
	"chuongpl/calo-tracking/internal/platform/cache"
	"chuongpl/calo-tracking/internal/platform/db"
	"chuongpl/calo-tracking/internal/server"
)

// runHealthcheck probes the local /health endpoint for compose/docker
// HEALTHCHECK in the distroless runtime (no shell/curl/wget available).
// Usage in compose: test: ["CMD", "/usr/local/bin/server", "-healthcheck"]
func runHealthcheck() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://localhost:%s/health", port))
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck failed:", err)
		os.Exit(1)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "healthcheck unhealthy:", resp.Status)
		os.Exit(1)
	}
	os.Exit(0)
}

func main() {
	for _, arg := range os.Args[1:] {
		if arg == "-healthcheck" || arg == "--healthcheck" {
			runHealthcheck()
		}
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		slog.Error("fail to load config", slog.Any("error", err))
		os.Exit(1)
	}

	log := logger.NewLogger(cfg.Environment)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	gormDB, err := db.NewGormConfig(cfg.PostgresHost, cfg.PostgresUser, cfg.PostgresPassword, cfg.PostgresName, cfg.PostgresPort)
	if err != nil {
		slog.Error("fail to create gorm config", slog.Any("error", err))
		os.Exit(1)
	}

	rdb, err := cache.NewRedisClient(ctx, cfg.RedisHost, cfg.RedisPort)
	if err != nil {
		slog.Error("fail to create redis client", slog.Any("error", err))
		os.Exit(1)
	}

	srv := server.NewServer(cfg, log, gormDB, rdb)

	// Register the Telegram webhook (no-op unless enabled with a public URL).
	// A failure here must not take the API down, so it is logged only.
	if err := srv.SetupTelegramWebhook(ctx); err != nil {
		log.Error("telegram webhook setup failed", slog.Any("error", err))
	}

	log.Info("shutting down server", slog.String("port", cfg.Port))
	if err := srv.Start(ctx); err != nil {
		log.Error("fail to start server", slog.Any("error", err))
		os.Exit(1)
	}
}
