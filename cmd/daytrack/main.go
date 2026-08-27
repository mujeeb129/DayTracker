// Command daytrack is a self-hosted daily timetable tracker: it serves the API,
// the PWA, and the reminder scheduler from a single binary.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/darkraken007/daytrack/internal/auth"
	"github.com/darkraken007/daytrack/internal/config"
	"github.com/darkraken007/daytrack/internal/httpapi"
	"github.com/darkraken007/daytrack/internal/notify"
	"github.com/darkraken007/daytrack/internal/scheduler"
	"github.com/darkraken007/daytrack/internal/store"
	"github.com/darkraken007/daytrack/web"
)

// version is stamped at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	if err := run(log); err != nil {
		log.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return err
	}
	defer st.Close()

	if err := st.Migrate(ctx); err != nil {
		return err
	}

	user, err := st.EnsureUser(ctx, cfg.AdminUser, cfg.AdminPassword, cfg.TimezoneName)
	if err != nil {
		return err
	}
	if err := st.SeedDefaultCategories(ctx, user.ID); err != nil {
		return err
	}

	issuer, err := auth.NewIssuer(cfg.JWTSecret, cfg.TokenTTL)
	if err != nil {
		return err
	}

	notifier := notify.New(cfg)
	if !notifier.Enabled() {
		log.Warn("no notification channel configured — reminders will be recorded but not delivered")
	}

	webFS, err := web.FS()
	if err != nil {
		return err
	}

	api := httpapi.New(cfg, st, issuer, notifier, webFS, log)
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	if cfg.SchedulerEnabled {
		sch := scheduler.New(cfg, st, notifier, log)
		go sch.Run(ctx)
	} else {
		log.Info("scheduler disabled")
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("daytrack listening",
			"addr", cfg.Addr, "version", version,
			"timezone", cfg.TimezoneName, "user", user.Username)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
