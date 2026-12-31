package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testKey = "test-key"

// startAPI runs edgar-api in front of storeURL and returns its base URL.
func startAPI(t *testing.T, storeURL string) string {
	t.Helper()
	keys, err := ParseAPIKeys("alice=" + hashHex(testKey))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseStoreURL(storeURL)
	if err != nil {
		t.Fatal(err)
	}
	transport := newStoreTransport(200 * time.Millisecond)
	t.Cleanup(transport.CloseIdleConnections)
	api := httptest.NewServer(newHandler(keys, newStoreProxy(parsed, transport), newStoreCheck(parsed, transport)))
	t.Cleanup(api.Close)
	return api.URL
}

// startStore runs a stand-in for edgar-store.
func startStore(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	store := httptest.NewServer(handler)
	t.Cleanup(store.Close)
	return store.URL
}

// startUnusedStore fails the test if any request reaches the store.
func startUnusedStore(t *testing.T) string {
	return startStore(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("request reached the store: %s %s", r.Method, r.URL)
	})
}

// send makes a request with the given Authorization header, if any, and
// returns the response and its body.
func send(t *testing.T, method, url, authorization string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	// Doesn't follow redirects or unpack gzip, so tests see the raw response.
	resp, err := (&http.Transport{DisableCompression: true, DisableKeepAlives: true}).RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

func TestAuthentication_Rejected(t *testing.T) {
	api := startAPI(t, startUnusedStore(t))

	const wantBody = `{"detail":"missing or invalid API key"}` + "\n"
	for _, path := range []string{"/api/v1", "/api/v1/filings", "/api/v1/filings/1", "/api/v1/unlisted"} {
		for _, authorization := range []string{"", "Bearer", "Bearer ", "Bearer wrong", "Basic " + testKey, testKey} {
			resp, body := send(t, http.MethodGet, api+path, authorization)
			if resp.StatusCode != http.StatusUnauthorized || body != wantBody {
				t.Errorf("%s with %q: got %d %q", path, authorization, resp.StatusCode, body)
			}
			if got := resp.Header.Get("WWW-Authenticate"); got != "Bearer" {
				t.Errorf("%s with %q: WWW-Authenticate = %q", path, authorization, got)
			}
		}
	}
}

func TestRouting_NotForwarded(t *testing.T) {
	api := startAPI(t, startUnusedStore(t))

	tests := []struct {
		method, path string
		want         int
	}{
		{http.MethodPost, "/api/v1/filings", 405},
		{http.MethodPut, "/api/v1/filings/1", 405},
		{http.MethodDelete, "/api/v1/filings/1", 405},
		{http.MethodHead, "/api/v1/filings", 405},
		{http.MethodHead, "/api/v1/filings/1", 405},
		{http.MethodGet, "/api/v1/unlisted", 404},
		{http.MethodGet, "/api/v1/filings/", 404},
		{http.MethodGet, "/api/v1/filings/1/raw", 404},
		{http.MethodGet, "/api/v1/filings/..%2Fpending", 404},
		{http.MethodGet, "/api/v1/filings/..%5Cpending", 404},
		{http.MethodGet, "/api/v1/filings/%2E%2E", 404},
		{http.MethodGet, "/", 404},
	}
	for _, tt := range tests {
		resp, _ := send(t, tt.method, api+tt.path, "Bearer "+testKey)
		if resp.StatusCode != tt.want {
			t.Errorf("%s %s = %d, want %d", tt.method, tt.path, resp.StatusCode, tt.want)
		}
		if tt.want == 405 && resp.Header.Get("Allow") != "GET" {
			t.Errorf("%s %s: Allow = %q", tt.method, tt.path, resp.Header.Get("Allow"))
		}
	}
}

func TestHealth(t *testing.T) {
	healthy := startStore(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Errorf("store got %s, want /healthz", r.URL.Path)
		}
	})
	failing := startStore(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	stopped := httptest.NewServer(nil)
	stopped.Close()

	tests := []struct {
		name, store, path string
		want              int
	}{
		{"live, store up", healthy, "/healthz", 200},
		{"live, store down", stopped.URL, "/healthz", 200},
		{"ready, store up", healthy, "/readyz", 200},
		{"ready, store failing", failing, "/readyz", 503},
		{"ready, store down", stopped.URL, "/readyz", 503},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, _ := send(t, http.MethodGet, startAPI(t, tt.store)+tt.path, "")
			if resp.StatusCode != tt.want {
				t.Errorf("got %d, want %d", resp.StatusCode, tt.want)
			}
		})
	}
}

func TestHealthz_DoesNotCallStore(t *testing.T) {
	send(t, http.MethodGet, startAPI(t, startUnusedStore(t))+"/healthz", "")
}

func TestLogging_NamesClientWithoutSecrets(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	keys, err := ParseAPIKeys("alice=" + hashHex(testKey))
	if err != nil {
		t.Fatal(err)
	}
	store := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	handler := newHandler(keys, store, nil)

	for _, key := range []string{testKey, "wrong-key"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/filings/1?token=in-query", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}

	got := logs.String()
	for _, want := range []string{`"client":"alice"`, `"status":404`, `"status":401`, `"path":"/api/v1/filings/1"`} {
		if !strings.Contains(got, want) {
			t.Errorf("logs are missing %s:\n%s", want, got)
		}
	}
	for _, secret := range []string{testKey, hashHex(testKey), "wrong-key", hashHex("wrong-key"), "in-query"} {
		if strings.Contains(got, secret) {
			t.Errorf("logs contain %q:\n%s", secret, got)
		}
	}
}
