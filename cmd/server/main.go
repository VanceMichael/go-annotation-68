// Command patrol-server launches the Hualong Protection Station patrol
// scheduling and emergency equipment dispatch HTTP service.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hualong/patrol-server/internal/config"
	"github.com/hualong/patrol-server/internal/domain"
	"github.com/hualong/patrol-server/internal/httpapi"
	"github.com/hualong/patrol-server/internal/job"
	"github.com/hualong/patrol-server/internal/service"
	"github.com/hualong/patrol-server/internal/store"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg := config.FromEnv()
	if err := cfg.Validate(); err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	st := store.NewMemoryStore()
	clock := domain.WallClock{}

	patrolSvc := service.NewPatrolService(st, clock)
	equipmentSvc := service.NewEquipmentService(st, clock)
	trackingSvc := service.NewTrackingService(st, clock)
	alertSvc := service.NewAlertService(st, clock)

	sched := job.New(cfg, clock, st, alertSvc, trackingSvc, equipmentSvc)
	sched.Start()
	defer sched.Stop()

	srv := httpapi.NewServer(patrolSvc, equipmentSvc, trackingSvc, alertSvc, st)
	router := srv.NewRouter()

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("patrol-server starting", "addr", cfg.HTTPAddr, "port", cfg.Port())
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("shutdown signal received")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
	}
	logger.Info("patrol-server stopped", "port", cfg.Port())

	// Ensure stdout is flushed on exit.
	_ = fmt.Sprintf("")
}
