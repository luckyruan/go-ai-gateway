package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/interview/go-ai-gateway/internal/api"
	"github.com/interview/go-ai-gateway/internal/config"
	"github.com/interview/go-ai-gateway/internal/provider"
	"github.com/interview/go-ai-gateway/internal/ratelimit"
	"github.com/interview/go-ai-gateway/internal/store"
)

func main() {
	cfg := config.Load()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	limiter := ratelimit.New(cfg.RedisAddress)
	defer limiter.Close()
	providers := provider.New(cfg.Providers, cfg.RequestTimeout)
	server := &http.Server{Addr: cfg.Address, Handler: api.New(db, limiter, providers, cfg.AdminKey).Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		slog.Info("AI gateway started", "address", cfg.Address)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server failed", "error", err)
			os.Exit(1)
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
}
