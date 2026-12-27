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
	_ "time/tzdata"

	"github.com/ngahizie/bootcamp-be/internal/config"
	"github.com/ngahizie/bootcamp-be/internal/database"
	"github.com/ngahizie/bootcamp-be/internal/middleware"
	"github.com/ngahizie/bootcamp-be/internal/repository"
	"github.com/ngahizie/bootcamp-be/internal/router"
)

const (
	serverReadHeaderTimeout = 5 * time.Second
	serverReadTimeout       = 15 * time.Second
	serverWriteTimeout      = 15 * time.Second
	serverIdleTimeout       = 60 * time.Second
	serverMaxHeaderBytes    = 1 << 20
	shutdownTimeout         = 10 * time.Second
	// autoCancelSweepInterval adalah jeda worker auto-cancel booking
	// menunggu kedaluwarsa (issue #43); jalur baca/tulis juga lazy sweep.
	autoCancelSweepInterval = time.Minute
)

func main() {
	if err := run(); err != nil {
		slog.Error("application failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

// run memuat konfigurasi, menginisialisasi dependency, menjalankan HTTP server,
// dan menunggu sinyal shutdown untuk berhenti dengan rapi.
func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	logger := newLogger(cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPool(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := database.Ping(ctx, pool); err != nil {
		logger.Warn("database not reachable at startup", slog.String("error", err.Error()))
	}

	go runAutoCancelWorker(ctx, repository.NewBookingRepository(pool), logger)

	httpServer := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           router.New(router.Dependencies{DB: pool, Pool: pool, Config: cfg, Logger: logger}),
		ReadHeaderTimeout: serverReadHeaderTimeout,
		ReadTimeout:       serverReadTimeout,
		WriteTimeout:      serverWriteTimeout,
		IdleTimeout:       serverIdleTimeout,
		MaxHeaderBytes:    serverMaxHeaderBytes,
	}

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("http server starting",
			slog.String("addr", httpServer.Addr),
			slog.String("env", cfg.AppEnv),
		)
		serverErr <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	case <-ctx.Done():
		logger.Info("shutdown signal received")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown http server: %w", err)
		}
		if err := <-serverErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		logger.Info("http server stopped")
		return nil
	}
}

// runAutoCancelWorker membatalkan booking menunggu yang expires_at-nya
// lewat setiap menit sampai context shutdown dibatalkan (issue #43).
// Kegagalan satu sweep hanya di-log; sweep berikutnya mencoba lagi.
func runAutoCancelWorker(ctx context.Context, bookings *repository.BookingRepository, logger *slog.Logger) {
	ticker := time.NewTicker(autoCancelSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cancelled, err := bookings.ExpireOverdueBookings(ctx)
			if err != nil {
				if ctx.Err() == nil {
					logger.Warn("auto-cancel sweep failed", slog.String("error", err.Error()))
				}
				continue
			}
			if cancelled > 0 {
				logger.Info("auto-cancelled overdue bookings", slog.Int64("count", cancelled))
			}
		}
	}
}

// newLogger membuat slog JSON handler sesuai level konfigurasi.
func newLogger(level string) *slog.Logger {
	var slogLevel slog.Level
	switch level {
	case "debug":
		slogLevel = slog.LevelDebug
	case "warn":
		slogLevel = slog.LevelWarn
	case "error":
		slogLevel = slog.LevelError
	default:
		slogLevel = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level:       slogLevel,
		ReplaceAttr: middleware.RedactLogAttr,
	}))
}
