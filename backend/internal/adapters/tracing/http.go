package tracing

import (
	"context"
	"encoding/hex"
	"net/http"
	"strings"

	"chabagan/internal/core/ports"
)

// Middleware opens a SERVER span per API request, continuing the caller's trace when
// the request carries a valid W3C traceparent header. Health, readiness and metrics
// probes are not traced (they would drown the stage spans). With a no-op tracer the
// handler is returned unchanged.
func Middleware(t ports.Tracer, next http.Handler) http.Handler {
	if ports.IsNoop(t) {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz", "/readyz", "/metrics", "/api/healthz", "/api/readyz", "/api/metrics":
			next.ServeHTTP(w, r)
			return
		}
		ctx := r.Context()
		if sc, ok := parseTraceparent(r.Header.Get("traceparent")); ok {
			ctx = context.WithValue(ctx, ctxKey{}, sc)
		}
		ctx, sp := t.Start(ctx, r.Method+" "+r.URL.Path,
			ports.Attr{Key: ports.SpanKindKey, Value: "server"},
			ports.Attr{Key: "http.request.method", Value: r.Method},
			ports.Attr{Key: "url.path", Value: r.URL.Path},
		)
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(ctx))
		sp.SetAttrs(ports.Attr{Key: "http.response.status_code", Value: rec.status})
		var err error
		if rec.status >= 500 {
			err = statusError(rec.status)
		}
		sp.End(err)
	})
}

type statusError int

func (s statusError) Error() string { return http.StatusText(int(s)) }

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.wrote {
		r.status, r.wrote = code, true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.ResponseWriter.Write(b)
}

// Flush keeps streaming handlers working through the recorder.
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// parseTraceparent reads "00-<32 hex trace>-<16 hex span>-<2 hex flags>". Invalid or
// all-zero IDs are ignored and a new trace is started.
func parseTraceparent(h string) (spanContext, bool) {
	var sc spanContext
	parts := strings.Split(strings.TrimSpace(h), "-")
	if len(parts) != 4 || len(parts[0]) != 2 || parts[0] == "ff" || len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 {
		return sc, false
	}
	if _, err := hex.Decode(sc.trace[:], []byte(parts[1])); err != nil {
		return sc, false
	}
	if _, err := hex.Decode(sc.span[:], []byte(parts[2])); err != nil {
		return sc, false
	}
	if sc.trace == ([16]byte{}) || sc.span == ([8]byte{}) {
		return sc, false
	}
	return sc, true
}
