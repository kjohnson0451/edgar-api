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
)

const (
	storeResponseHeaderTimeout = 10 * time.Second

	// shutdownTimeout is shorter than Kubernetes' default 30s grace period,
	// so the process exits by itself before it's killed.
	shutdownTimeout = 20 * time.Second
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	if err := run(); err != nil {
		slog.Error("edgar-api failed", "error", err)
		os.Exit(1)
	}
}

// run serves until the process gets SIGTERM or SIGINT, then lets requests in
// progress finish.
func run() error {
	keys, err := ParseAPIKeys(os.Getenv("API_KEY_HASHES"))
	if err != nil {
		return fmt.Errorf("API_KEY_HASHES: %w", err)
	}
	storeURL, err := parseStoreURL(getEnv("EDGAR_STORE_URL", "http://edgar-store-svc:8000"))
	if err != nil {
		return fmt.Errorf("EDGAR_STORE_URL: %w", err)
	}

	transport := newStoreTransport(storeResponseHeaderTimeout)
	server := &http.Server{
		Addr:              getEnv("LISTEN_ADDRESS", ":8000"),
		Handler:           newHandler(keys, newStoreProxy(storeURL, transport), newStoreCheck(storeURL, transport)),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	serveError := make(chan error, 1)
	go func() { serveError <- server.ListenAndServe() }()
	slog.Info("edgar-api starting", "listen_address", server.Addr, "store_url", storeURL.Redacted())

	select {
	case err := <-serveError:
		return fmt.Errorf("serving: %w", err)
	case <-ctx.Done():
	}

	slog.Info("edgar-api shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutting down: %w", err)
	}
	if err := <-serveError; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serving: %w", err)
	}
	return nil
}

// getEnv reads key, or returns fallback if it's unset or empty.
func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
