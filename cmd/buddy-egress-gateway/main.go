package main

import (
	"context"
	"flag"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
)

func main() {
	addr := flag.String("addr", ":8080", "Address and port for the egress gateway to listen on")
	metricsAddr := flag.String("metrics-addr", ":9090", "Address for Prometheus /metrics (empty to disable)")
	flag.Parse()

	telCfg := telemetry.LoadConfigFromEnv("buddy-egress-gateway")
	logger := telemetry.NewLogger(os.Stdout, telCfg)
	slog.SetDefault(logger)
	metrics := telemetry.NewMetrics()
	telemetry.SetDefaultMetrics(metrics)

	hmacSecretStr := os.Getenv("EGRESS_GATEWAY_HMAC_SECRET")
	if strings.TrimSpace(hmacSecretStr) == "" || strings.Contains(hmacSecretStr, "REPLACE_WITH_HMAC_SECRET") {
		log.Fatal("EGRESS_GATEWAY_HMAC_SECRET environment variable is required")
	}

	var previousSecrets [][]byte
	for _, candidate := range strings.Split(os.Getenv("EGRESS_GATEWAY_HMAC_PREVIOUS_SECRETS"), ",") {
		if candidate = strings.TrimSpace(candidate); candidate != "" {
			previousSecrets = append(previousSecrets, []byte(candidate))
		}
	}
	server := egressgateway.NewServer([]byte(hmacSecretStr), previousSecrets...)
	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           server,
		ReadHeaderTimeout: 5 * time.Second,
	}

	var metricsServer *http.Server
	if mAddr := strings.TrimSpace(*metricsAddr); mAddr != "" {
		mux := http.NewServeMux()
		mux.Handle("/metrics", metrics.Handler())
		metricsServer = &http.Server{
			Addr:              mAddr,
			Handler:           mux,
			ReadHeaderTimeout: 5 * time.Second,
		}
		go func() {
			logger.Info("starting egress gateway metrics server", "addr", mAddr)
			if err := metricsServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				logger.Error("egress gateway metrics listen error", "error", err)
			}
		}()
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	go func() {
		log.Printf("Starting buddy-egress-gateway on %s", *addr)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Egress gateway listen error: %v", err)
		}
	}()

	<-stop
	log.Println("Shutting down buddy-egress-gateway...")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf("Egress gateway graceful shutdown error: %v", err)
	}
	if metricsServer != nil {
		if err := metricsServer.Shutdown(ctx); err != nil {
			logger.Error("egress gateway metrics shutdown error", "error", err)
		}
	}
	log.Println("buddy-egress-gateway stopped")
}
