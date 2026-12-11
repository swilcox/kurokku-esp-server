package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/swilcox/kurokku-esp-server/internal/alert"
	"github.com/swilcox/kurokku-esp-server/internal/api"
	"github.com/swilcox/kurokku-esp-server/internal/config"
	"github.com/swilcox/kurokku-esp-server/internal/playlist"
	"github.com/swilcox/kurokku-esp-server/internal/store"
)

func main() { os.Exit(realMain()) }

// shutdownTimeout bounds the HTTP drain. It must stay below the container's
// stop_grace_period (10s in the compose files).
const shutdownTimeout = 5 * time.Second

func realMain() int {
	// Create the signal context before any I/O so SIGTERM can interrupt startup.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// Once a signal arrives, restore default handling so a second one kills a
	// shutdown that has hung.
	context.AfterFunc(ctx, stop)

	cfg := config.Load()

	var logLevel slog.Level
	switch cfg.LogLevel {
	case "debug":
		logLevel = slog.LevelDebug
	case "warn":
		logLevel = slog.LevelWarn
	case "error":
		logLevel = slog.LevelError
	default:
		logLevel = slog.LevelInfo
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel}))

	if err := run(ctx, cfg, logger); err != nil {
		logger.Error("server error", "error", err)
		return 1
	}
	logger.Info("server stopped")
	return 0
}

func run(ctx context.Context, cfg *config.Config, logger *slog.Logger) error {
	rdb := redis.NewClient(&redis.Options{
		Addr: cfg.RedisAddr,
	})
	defer func() { _ = rdb.Close() }() // runs last, after every user of rdb has stopped

	if err := rdb.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("redis not reachable at %s: %w", cfg.RedisAddr, err)
	}

	redisStore := store.NewRedisStore(rdb)
	resolver := playlist.NewResolver(rdb, logger, playlist.Options{
		LowPriorityCron:        cfg.LowPriorityAlertCron,
		LowPriorityThreshold:   cfg.LowPriorityThreshold,
		TM1637AlertScrollSpeed: cfg.TM1637AlertScrollSpeed,
		TM1637AlertRepeats:     cfg.TM1637AlertRepeats,
	})

	apiHandler := api.NewHandler(redisStore, resolver, logger)

	webHandler, err := api.NewWebHandler(redisStore, logger, cfg.TemplateDir)
	if err != nil {
		return fmt.Errorf("loading templates: %w", err)
	}

	mux := http.NewServeMux()
	mux.Handle("/api/", apiHandler)
	mux.Handle("/admin", webHandler)
	mux.Handle("/admin/", webHandler)
	mux.Handle("/", http.RedirectHandler("/admin", http.StatusFound))

	onAlert := func(ctx context.Context) error {
		devices, err := redisStore.ListDevices(ctx)
		if err != nil {
			return err
		}
		for _, d := range devices {
			if d.PlaylistID == "" {
				continue
			}
			pl, err := redisStore.GetPlaylist(ctx, d.PlaylistID)
			if err != nil {
				logger.Error("fetching playlist for alert reset", "device", d.ID, "error", err)
				continue
			}
			if err := resolver.ResetToAlert(ctx, d.ID, pl); err != nil {
				logger.Error("resetting playlist for alert", "device", d.ID, "error", err)
			}
		}
		return nil
	}

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Defers run in reverse: cancel the goroutines, wait for them, then (above)
	// close Redis.
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	alertListener := alert.NewListener(rdb, onAlert, logger)
	wg.Go(func() {
		if err := alertListener.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("alert listener stopped", "error", err)
		}
	})

	serveErr := make(chan error, 1)
	wg.Go(func() {
		logger.Info("server starting", "addr", cfg.ListenAddr, "redis", cfg.RedisAddr)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	})

	select {
	case <-ctx.Done():
		logger.Info("shutting down")
	case err := <-serveErr:
		// Listener failed (e.g. port in use): stop the alert listener too.
		return fmt.Errorf("listening on %s: %w", cfg.ListenAddr, err)
	}

	// Stop accepting requests and drain in-flight ones. The drain deliberately
	// outlives the cancelled ctx, bounded by shutdownTimeout.
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("http shutdown incomplete", "error", err)
	}
	return nil
}
