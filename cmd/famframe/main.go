package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"famframe/internal/auth"
	"famframe/internal/calendar"
	"famframe/internal/chores"
	"famframe/internal/config"
	"famframe/internal/db"
	"famframe/internal/lists"
	"famframe/internal/location"
	"famframe/internal/meals"
	"famframe/internal/members"
	"famframe/internal/notes"
	"famframe/internal/photos"
	"famframe/internal/sse"
	"famframe/internal/version"
	"famframe/internal/weather"
	"famframe/internal/web/handlers"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe local /healthz endpoint and exit")
	flag.Parse()
	if *healthcheck {
		port := strings.TrimSpace(os.Getenv("PORT"))
		if port == "" {
			port = "8080"
		}
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		os.Exit(0)
	}

	loadDotEnv(".env")

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config failed", "err", err)
		os.Exit(1)
	}
	if cfg.EphemeralKey {
		slog.Warn("APP_ENCRYPTION_KEY is not set; using an ephemeral key (OAuth/OIDC secrets will not survive restart)")
	}
	if strings.HasPrefix(strings.ToLower(cfg.BaseURL), "https://") && !cfg.CookieSecure {
		slog.Warn("BASE_URL uses https:// but COOKIE_SECURE is false; set COOKIE_SECURE=true in production")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("database connect failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		slog.Error("database migration failed", "err", err)
		os.Exit(1)
	}
	slog.Info("database ready and migrations applied")

	broker := sse.NewBroker()
	authSvc := auth.NewService(pool, cfg.CookieSecure, cfg.BaseURL, cfg.EncryptionKey)
	authSvc.StartCleanupWorker(ctx)
	calSvc := calendar.NewService(pool, cfg, broker)
	calSvc.StartSyncWorker(ctx, 5*time.Minute)
	photoSvc := photos.NewService(pool, cfg.PhotosDir, cfg.PhotosWatchDir, cfg.EncryptionKey, broker)
	go photoSvc.BackfillContentHashes(ctx)
	photoSvc.StartSyncWorker(ctx, 15*time.Minute)

	srv := &handlers.Server{
		Cfg:      cfg,
		Auth:     authSvc,
		Members:  members.NewService(pool),
		Calendar: calSvc,
		Chores:   chores.NewService(pool, broker),
		Meals:    meals.NewService(pool, broker),
		Lists:    lists.NewService(pool, broker),
		Location: location.NewService(pool, broker),
		Notes:    notes.NewService(pool, broker),
		Photos:   photoSvc,
		Weather:  weather.NewClient(),
		Updates:  version.NewChecker(),
		Broker:   broker,
	}

	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	go func() {
		slog.Info("FamFrame listening", "version", version.Version, "addr", "http://localhost:"+cfg.Port, "base_url", cfg.BaseURL)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server error", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down FamFrame...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutCtx)
}

// loadDotEnv reads simple KEY=VALUE lines from .env if present (without overriding existing env vars).
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}
