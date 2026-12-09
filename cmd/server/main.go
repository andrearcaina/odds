package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/andrearcaina/draftkings-odds/internal/config"
	"github.com/andrearcaina/draftkings-odds/internal/draftkings"
	"github.com/andrearcaina/draftkings-odds/internal/logger"
	"github.com/andrearcaina/draftkings-odds/internal/web"
)

func main() {
	logger := logger.New()
	cfg, err := config.Load()
	if err != nil {
		logger.Error(context.Background(), "invalid configuration", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	snapshotURL := cfg.DraftKingsURL
	streamURL := os.Getenv("DRAFTKINGS_STREAM_URL")
	if os.Getenv("ODDS_START_SIDECAR") == "1" {
		go func() {
			sidecar := exec.CommandContext(ctx, "node", "--experimental-strip-types", "sidecar/server.mts")
			sidecar.Env = append(os.Environ(), "SIDECAR_HOST=127.0.0.1", "SIDECAR_PORT=8081")
			sidecar.Stdout, sidecar.Stderr = os.Stdout, os.Stderr
			if err := sidecar.Run(); ctx.Err() == nil {
				logger.Error(ctx, "odds sidecar stopped", "error", err)
				stop()
			}
		}()
		snapshotURL = "http://127.0.0.1:8081/snapshot"
		streamURL = "http://127.0.0.1:8081/stream"
	}
	client := draftkings.NewClient(snapshotURL, streamURL, cfg.RefreshInterval, cfg.HTTPTimeout, logger)

	go client.Run(ctx)

	server := &http.Server{
		Addr:              cfg.Addr,
		Handler:           web.NewHandler(client, logger, cfg.RefreshInterval).Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_ = server.Shutdown(shutdownCtx)
	}()

	logger.Info(context.Background(), "server listening", "addr", cfg.Addr, "refresh_interval_seconds", int64(cfg.RefreshInterval/time.Second))

	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error(context.Background(), "server stopped", "error", err)
		os.Exit(1)
	}
}
