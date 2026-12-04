package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/time/rate"

	"chabagan/internal/core/domain"
)

func (s *server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			w.Header().Add("Vary", "Origin")
		}
		if s.AllowedOrigin == "" || origin != s.AllowedOrigin {
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key")
		w.Header().Set("Access-Control-Expose-Headers", "X-Instance, X-Request-Id")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requestMeta propagates X-Request-Id (set by nginx, or generated here) and stamps
// X-Instance on every response, so the UI footer and the history show which API
// instance served each request.
func (s *server) requestMeta(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" || len(id) > 128 {
			id = newID()
		}
		w.Header().Set("X-Request-Id", id)
		w.Header().Set("X-Instance", s.Instance)
		ctx := domain.WithRequestMeta(r.Context(), domain.RequestMeta{RequestID: id, Instance: s.Instance})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}
				s.Log.Error("panic", "value", v, "stack", string(debug.Stack()), "request_id", domain.RequestMetaFrom(r.Context()).RequestID)
				s.fail(w, r, &domain.Error{Code: domain.CodeInternal, Message: "unexpected server error",
					Detail: "the request_id identifies this failure in the server logs"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (sw *statusWriter) WriteHeader(code int) {
	if sw.status == 0 {
		sw.status = code
	}
	sw.ResponseWriter.WriteHeader(code)
}

func (sw *statusWriter) Write(b []byte) (int, error) {
	if sw.status == 0 {
		sw.status = http.StatusOK
	}
	n, err := sw.ResponseWriter.Write(b)
	sw.bytes += n
	return n, err
}

// observe writes one structured access-log line and records metrics per route pattern.
func (s *server) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		route := chi.RouteContext(r.Context()).RoutePattern()
		if route == "" {
			route = "unmatched"
		}
		dur := time.Since(start)
		code := strconv.Itoa(sw.status)
		s.Metrics.HTTPRequests.WithLabelValues(route, r.Method, code).Inc()
		s.Metrics.HTTPDuration.WithLabelValues(route, r.Method).Observe(dur.Seconds())
		if route == "/healthz" || route == "/metrics" || route == "/readyz" {
			return
		}
		lvl := s.Log.Info
		if sw.status >= 500 {
			lvl = s.Log.Error
		}
		lvl("http", "method", r.Method, "path", r.URL.Path, "route", route, "status", sw.status,
			"duration_ms", dur.Milliseconds(), "bytes", sw.bytes, "actor", actorFrom(r.Context()).ID,
			"request_id", domain.RequestMetaFrom(r.Context()).RequestID)
	})
}

// timeout bounds every API handler. Store calls see the deadline through the context.
func (s *server) timeout(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Limits.HandlerTimeout <= 0 {
			next.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.Limits.HandlerTimeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *server) limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && s.Limits.MaxBodyBytes > 0 {
			r.Body = http.MaxBytesReader(w, r.Body, s.Limits.MaxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

// rateLimit applies a per-user token bucket to mutating routes (429 + Retry-After).
// nginx limits per IP in front of this; this layer stops one user or a runaway UI loop.
func (s *server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, wait := s.limiter.allow(actorFrom(r.Context()).ID)
		if !ok {
			s.Metrics.RateLimited.Inc()
			secs := int(math.Ceil(wait.Seconds()))
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			s.fail(w, r, &domain.Error{Code: domain.CodeRateLimited, Message: "too many changes in a short time",
				Detail: "retry after " + strconv.Itoa(secs) + "s", Context: map[string]any{"retry_after_seconds": secs}})
			return
		}
		next.ServeHTTP(w, r)
	})
}

type limiter struct {
	mu    sync.Mutex
	limit rate.Limit
	burst int
	users map[string]*bucket
	calls int
}

type bucket struct {
	lim  *rate.Limiter
	seen time.Time
}

func newLimiter(perSecond float64, burst int) *limiter {
	return &limiter{limit: rate.Limit(perSecond), burst: burst, users: map[string]*bucket{}}
}

func (l *limiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.calls++
	if l.calls%1000 == 0 { // drop idle buckets so memory stays bounded
		for k, b := range l.users {
			if now.Sub(b.seen) > 10*time.Minute {
				delete(l.users, k)
			}
		}
	}
	b, ok := l.users[key]
	if !ok {
		b = &bucket{lim: rate.NewLimiter(l.limit, l.burst)}
		l.users[key] = b
	}
	b.seen = now
	res := b.lim.ReserveN(now, 1)
	if d := res.DelayFrom(now); d > 0 {
		res.CancelAt(now)
		return false, d
	}
	return true, 0
}

func newID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
