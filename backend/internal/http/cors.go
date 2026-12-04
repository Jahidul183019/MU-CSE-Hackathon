package httpapi

import (
	"net/http"
	"strings"
)

// CORS lets a frontend served from another origin (the Vercel build) call this API
// from the browser. Only origins in the allowlist get CORS headers; every other
// origin gets none, so the browser blocks it. Same-origin requests (nginx serving the
// UI and /api together) carry no Origin match and are unaffected.
//
// The allowlist comes from CORS_ALLOWED_ORIGINS (comma separated, exact match,
// e.g. "https://cha-bagan-ops-ai-teal.vercel.app"). Empty means CORS is off.

const (
	corsAllowMethods = "GET, POST, PUT, PATCH, DELETE, OPTIONS"
	corsAllowHeaders = "Authorization, Content-Type, Idempotency-Key, If-None-Match, X-Request-Id"
	// Headers the UI reads from responses (instance footer, rate-limit back-off, replays).
	corsExposeHeaders = "X-Instance, X-Request-Id, Retry-After, ETag, Location, Idempotent-Replayed, Idempotent-Original-Status"
	corsMaxAgeSeconds = "600"
)

// ParseOrigins turns "a, b,,c/" into a clean allowlist (trimmed, no trailing slash).
func ParseOrigins(raw string) []string {
	var out []string
	for _, o := range strings.Split(raw, ",") {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		if o != "" {
			out = append(out, o)
		}
	}
	return out
}

func (s *server) cors(next http.Handler) http.Handler {
	allowed := make(map[string]bool, len(s.CORSOrigins))
	for _, o := range s.CORSOrigins {
		allowed[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" || !allowed[origin] {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Add("Vary", "Origin")
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Expose-Headers", corsExposeHeaders)
		// Preflight: answer it here, before auth, rate limiting or routing.
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			h.Add("Vary", "Access-Control-Request-Method")
			h.Add("Vary", "Access-Control-Request-Headers")
			h.Set("Access-Control-Allow-Methods", corsAllowMethods)
			h.Set("Access-Control-Allow-Headers", corsAllowHeaders)
			h.Set("Access-Control-Max-Age", corsMaxAgeSeconds)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
