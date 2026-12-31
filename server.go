package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// newHandler builds the whole HTTP surface of edgar-api (ADR-0012).
// storeProxy receives only authenticated GET requests for listed paths.
// checkStore reports whether edgar-store is reachable.
func newHandler(keys *APIKeys, storeProxy http.Handler, checkStore func(context.Context) error) http.Handler {
	// The only paths forwarded to edgar-store. A new endpoint must be added
	// here before clients can reach it.
	api := http.NewServeMux()
	api.Handle("/api/v1/filings", getOnly(storeProxy))
	api.Handle("/api/v1/filings/{accession_number}", getOnly(singleSegment("accession_number", storeProxy)))
	api.HandleFunc("/", notFound)

	authenticatedAPI := requireAPIKey(keys, api)

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	root.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := checkStore(r.Context()); err != nil {
			slog.Warn("not ready", "error", err)
			writeError(w, http.StatusServiceUnavailable, "edgar-store is unavailable")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	root.Handle("/api/v1", authenticatedAPI)
	root.Handle("/api/v1/", authenticatedAPI)
	root.HandleFunc("/", notFound)
	return root
}

// requireAPIKey passes on requests that carry a valid API key and answers the
// rest with 401. It logs every request with the client's name, and never logs
// headers or the query string.
func requireAPIKey(keys *APIKeys, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}
		clientName, authenticated := keys.ClientName(bearerToken(r))

		// Deferred because ReverseProxy panics to abort a response that
		// edgar-store cuts off partway.
		defer func() {
			slog.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", recorder.status,
				"duration_ms", time.Since(start).Milliseconds(),
				"client", clientName,
			)
		}()

		if !authenticated {
			// The same answer for a missing and an unknown key (ADR-0013).
			recorder.Header().Set("WWW-Authenticate", "Bearer")
			writeError(recorder, http.StatusUnauthorized, "missing or invalid API key")
			return
		}
		next.ServeHTTP(recorder, r)
	})
}

// bearerToken returns the token from "Authorization: Bearer <token>", or ""
// if there isn't one.
func bearerToken(r *http.Request) string {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

// getOnly answers any method but GET with 405. A "GET /path" route pattern
// isn't enough, because ServeMux also matches HEAD to it.
func getOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// singleSegment answers 404 if the named path value could be read as more
// than one path segment. Without it, an encoded "..%2F" would match the route
// here but might reach an unlisted path in edgar-store.
func singleSegment(pathValue string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := r.PathValue(pathValue)
		if value == "." || value == ".." || strings.ContainsAny(value, `/\`) {
			notFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func notFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "not found")
}

func writeError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}

func writeJSON(w http.ResponseWriter, status int, body map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// A failure here means the client is gone, so there's no one to tell.
	_ = json.NewEncoder(w).Encode(body)
}

// statusRecorder remembers the response status so it can be logged.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	// 1xx responses are followed by the real one.
	if s.status == 0 && status >= 200 {
		s.status = status
	}
	s.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController, which ReverseProxy uses, reach the
// original writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}
