package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestForwarding_RequestReachesStore(t *testing.T) {
	var got *http.Request
	api := startAPI(t, startStore(t, func(w http.ResponseWriter, r *http.Request) { got = r }))

	for _, uri := range []string{
		"/api/v1/filings",
		"/api/v1/filings?issuer_cik=0000320193&filed_from=2026-01-01&limit=10",
		"/api/v1/filings?limit=%zz&a;b", // malformed: the store decides
		"/api/v1/filings/0001234567-26-000123",
	} {
		got = nil
		send(t, http.MethodGet, api+uri, "Bearer "+testKey)
		if got == nil {
			t.Errorf("%s never reached the store", uri)
			continue
		}
		if got.Method != http.MethodGet || got.RequestURI != uri {
			t.Errorf("store got %s %s, want GET %s", got.Method, got.RequestURI, uri)
		}
		if _, sent := got.Header["Authorization"]; sent {
			t.Errorf("%s: Authorization was forwarded", uri)
		}
	}
}

func TestForwarding_ResponseUnchanged(t *testing.T) {
	for _, status := range []int{200, 302, 400, 404, 500, 503} {
		// Odd spacing and a gzip label on plain text would both change if
		// anything parsed or unpacked the body.
		const body = `{ "price_per_share": "10.50",  "x": null }`
		api := startAPI(t, startStore(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(status)
			w.Write([]byte(body))
		}))

		resp, gotBody := send(t, http.MethodGet, api+"/api/v1/filings", "Bearer "+testKey)
		if resp.StatusCode != status || gotBody != body {
			t.Errorf("got %d %q, want %d %q", resp.StatusCode, gotBody, status, body)
		}
		for name, want := range map[string]string{
			"Content-Type":     "application/json; charset=utf-8",
			"Content-Encoding": "gzip",
			"Location":         "/elsewhere",
		} {
			if got := resp.Header.Get(name); got != want {
				t.Errorf("status %d: %s = %q, want %q", status, name, got, want)
			}
		}
	}
}

func TestForwarding_StoreUnavailable(t *testing.T) {
	stopped := httptest.NewServer(nil)
	stopped.Close()
	slow := startStore(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})

	for name, store := range map[string]string{"down": stopped.URL, "slow": slow} {
		t.Run(name, func(t *testing.T) {
			resp, body := send(t, http.MethodGet, startAPI(t, store)+"/api/v1/filings", "Bearer "+testKey)
			if resp.StatusCode != http.StatusServiceUnavailable || body != `{"detail":"edgar-store is unavailable"}`+"\n" {
				t.Errorf("got %d %q", resp.StatusCode, body)
			}
		})
	}
}

func TestParseStoreURL_Invalid(t *testing.T) {
	for _, text := range []string{"", "edgar-store-svc:8000", "ftp://store", "http://", "http://bad host"} {
		if _, err := parseStoreURL(text); err == nil {
			t.Errorf("parseStoreURL(%q): want an error", text)
		}
	}
}
