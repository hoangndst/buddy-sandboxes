package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
	"go.opentelemetry.io/otel"
)

type config struct {
	listenAddr         string
	databaseURL        string
	credentialKeysPath string
	activeKeyVersion   int
	rateLimitRPS       int
}

func loadConfig(getenv func(string) string) (config, error) {
	listenAddr := strings.TrimSpace(getenv("LISTEN_ADDR"))
	if listenAddr == "" {
		listenAddr = ":8080"
	}
	databaseURL := strings.TrimSpace(getenv("DATABASE_URL"))
	if databaseURL == "" {
		databaseURL = strings.TrimSpace(getenv("PGDSN"))
	}
	if databaseURL == "" {
		return config{}, fmt.Errorf("DATABASE_URL or PGDSN must be configured")
	}
	keysPath := strings.TrimSpace(getenv("CREDENTIAL_KEYS_PATH"))
	if keysPath == "" {
		return config{}, fmt.Errorf("CREDENTIAL_KEYS_PATH must be configured")
	}
	activeVersionRaw := strings.TrimSpace(getenv("CREDENTIAL_ACTIVE_KEY_VERSION"))
	activeVersion, err := strconv.Atoi(activeVersionRaw)
	if err != nil || activeVersion < 1 {
		return config{}, fmt.Errorf("CREDENTIAL_ACTIVE_KEY_VERSION must be a positive integer")
	}
	rateLimitRPS := 0
	if rawRate := strings.TrimSpace(getenv("RATE_LIMIT_RPS")); rawRate != "" {
		parsed, err := strconv.Atoi(rawRate)
		if err != nil || parsed <= 0 {
			return config{}, fmt.Errorf("RATE_LIMIT_RPS must be a positive integer")
		}
		rateLimitRPS = parsed
	}
	return config{
		listenAddr:         listenAddr,
		databaseURL:        databaseURL,
		credentialKeysPath: keysPath,
		activeKeyVersion:   activeVersion,
		rateLimitRPS:       rateLimitRPS,
	}, nil
}

func newHandler(broker http.Handler, ready func(context.Context) error, metrics *telemetry.Metrics) http.Handler {
	// Dispatch without http.ServeMux so raw path cleaning does not mask invalid connector paths.
	base := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok\n"))
		case "/readyz":
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if ready != nil {
				if err := ready(ctx); err != nil {
					http.Error(w, "not ready", http.StatusServiceUnavailable)
					return
				}
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok\n"))
		case "/metrics":
			if metrics != nil {
				metrics.Handler().ServeHTTP(w, r)
				return
			}
			http.NotFound(w, r)
		default:
			broker.ServeHTTP(w, r)
		}
	})
	routePattern := func(r *http.Request) string {
		if strings.HasPrefix(r.URL.Path, "/mcp/") {
			return "/mcp/{slug}"
		}
		return "/other"
	}
	traceMW := telemetry.TracingMiddleware(
		otel.Tracer("buddy-connector-gateway"),
		otel.GetTextMapPropagator(),
		routePattern,
	)
	h := traceMW(base)
	if metrics != nil {
		h = metrics.HTTPMiddleware(routePattern)(h)
	}
	return h
}

func main() {
	telCfg := telemetry.LoadConfigFromEnv("buddy-connector-gateway")
	logger := telemetry.NewLogger(os.Stdout, telCfg)
	slog.SetDefault(logger)
	metrics := telemetry.NewMetrics()
	telemetry.SetDefaultMetrics(metrics)
	shutdownTelemetry, err := telemetry.Init(context.Background(), telCfg)
	if err != nil {
		logger.Error("failed to initialize OpenTelemetry exporter; continuing without export", "error", err)
		shutdownTelemetry = func(context.Context) error { return nil }
	}

	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := store.Connect(ctx, cfg.databaseURL)
	if err != nil {
		logger.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer database.Close()

	if err := database.RequireCurrentSchema(ctx); err != nil {
		logger.Error("database schema check failed", "error", err)
		os.Exit(1)
	}

	keySet, err := credentials.LoadKeySet(cfg.credentialKeysPath, cfg.activeKeyVersion)
	if err != nil {
		logger.Error("failed to load credential encryption keys", "error", err)
		os.Exit(1)
	}

	connStore := connectors.NewStore(database.Pool, keySet)
	if expired, expErr := connStore.ExpireStaleToolApprovals(ctx); expErr != nil {
		logger.Warn("failed to expire stale tool approvals on startup", "error", expErr)
	} else if expired > 0 {
		logger.Info("expired stale tool approvals on startup", "count", expired)
	}
	approvalNotifier := connectors.NewApprovalNotifier(logger)
	if listenURL := store.ResolveListenDatabaseURL(cfg.databaseURL); listenURL != "" {
		go approvalNotifier.RunListenLoop(ctx, listenURL)
	}

	// AllowsSandbox is intentionally unset: this data-plane pod runs with
	// automountServiceAccountToken=false and zero Kubernetes RBAC. Capability
	// revocation is driven by buddy-api's sandbox watcher revoking active rows
	// in Postgres on sandbox invalidation, delete, or execution completion.
	broker := connectors.NewBroker(connectors.BrokerConfig{
		Authenticator:    connStore,
		Resolver:         connStore,
		Secrets:          connStore,
		Audit:            connStore,
		MCPSessions:      connStore,
		Approvals:        connStore,
		ApprovalNotifier: approvalNotifier,
		DefaultRateLimit: cfg.rateLimitRPS,
		Logger:           logger,
	})

	httpServer := &http.Server{
		Addr:              cfg.listenAddr,
		Handler:           newHandler(broker, database.Ready, metrics),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting buddy-connector-gateway", "addr", cfg.listenAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			logger.Error("connector gateway listen error", "error", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		logger.Info("shutting down buddy-connector-gateway")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("connector gateway graceful shutdown error", "error", err)
		}
		logger.Info("buddy-connector-gateway stopped")
	}
	telCtx, telCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer telCancel()
	if err := shutdownTelemetry(telCtx); err != nil {
		logger.Error("error shutting down telemetry exporter", "error", err)
	}
}
