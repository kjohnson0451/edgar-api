package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

const (
	storeDialTimeout = 5 * time.Second

	// readinessTimeout is shorter than the 1s default timeout of a
	// Kubernetes probe, so /readyz can answer 503 before the probe gives up.
	readinessTimeout = 500 * time.Millisecond
)

// newStoreTransport returns the transport used for all calls to edgar-store.
func newStoreTransport(responseHeaderTimeout time.Duration) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: storeDialTimeout}).DialContext
	transport.ResponseHeaderTimeout = responseHeaderTimeout
	// Otherwise the transport asks for gzip and unpacks it, which changes
	// the response the client gets.
	transport.DisableCompression = true
	return transport
}

// parseStoreURL checks edgar-store's base URL at startup, so a typo isn't
// first noticed as a 503.
func parseStoreURL(text string) (*url.URL, error) {
	storeURL, err := url.Parse(text)
	if err != nil {
		return nil, err
	}
	if (storeURL.Scheme != "http" && storeURL.Scheme != "https") || storeURL.Host == "" {
		return nil, errors.New("want an http or https URL with a host")
	}
	return storeURL, nil
}

// newStoreProxy forwards requests to edgar-store and returns its responses
// unchanged (ADR-0011). It forwards whatever it's given, so callers must
// check the API key, method, and path first.
func newStoreProxy(storeURL *url.URL, transport http.RoundTripper) http.Handler {
	return &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(storeURL)
			r.Out.Header.Del("Authorization")
			// ReverseProxy drops query parameters it can't parse. Restore
			// them so edgar-store can reject them, instead of returning
			// results with a filter silently missing.
			r.Out.URL.RawQuery = r.In.URL.RawQuery
		},
		// Called only when edgar-store gives no usable response. An error
		// status from edgar-store is a response, and passes through.
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				slog.Info("client disconnected before edgar-store responded")
			} else {
				slog.Error("forwarding to edgar-store failed", "error", err)
			}
			writeError(w, http.StatusServiceUnavailable, "edgar-store is unavailable")
		},
	}
}

// newStoreCheck returns a function that reports whether edgar-store is
// reachable, by calling its /healthz.
func newStoreCheck(storeURL *url.URL, transport http.RoundTripper) func(context.Context) error {
	client := &http.Client{Transport: transport, Timeout: readinessTimeout}
	healthURL := storeURL.JoinPath("healthz").String()

	return func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if err != nil {
			return fmt.Errorf("building health request: %w", err)
		}
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("calling edgar-store: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("edgar-store health check returned status %d", resp.StatusCode)
		}
		return nil
	}
}
