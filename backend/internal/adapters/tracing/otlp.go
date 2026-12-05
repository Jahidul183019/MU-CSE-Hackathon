// Package tracing is the adapter behind ports.Tracer (R13): it exports the platform's
// own spans to an OpenTelemetry Collector over OTLP/HTTP with the JSON encoding
// (POST <endpoint>/v1/traces), using only the standard library, so the build gains no
// dependency. It also holds the decorators that put a span around every LLM call and
// tool call, and the HTTP middleware that opens the request span.
//
// Export never blocks the request path: spans go to a bounded queue that a single
// goroutine flushes in batches. A full queue or an unreachable Collector drops spans,
// counts them and logs the outage once; the platform itself keeps working.
package tracing

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"chabagan/internal/core/ports"
)

// Config configures the exporter.
type Config struct {
	Endpoint   string // Collector base URL, e.g. http://localhost:4318 (or the full .../v1/traces URL)
	Service    string // service.name, e.g. chabagan-api
	Instance   string // service.instance.id, e.g. api-1
	Version    string // service.version
	Log        *slog.Logger
	FlushEvery time.Duration // default 2s
	MaxBatch   int           // default 256
	QueueSize  int           // default 4096
	Client     *http.Client  // default: 5 s timeout
}

// Exporter implements ports.Tracer and ships finished spans to the Collector.
type Exporter struct {
	cfg      Config
	url      string
	queue    chan *span
	stop     chan struct{}
	stopped  chan struct{}
	once     sync.Once
	exported atomic.Int64
	dropped  atomic.Int64
	failing  atomic.Bool
}

// FromEnv returns an exporter when OTEL_EXPORTER_OTLP_TRACES_ENDPOINT or
// OTEL_EXPORTER_OTLP_ENDPOINT is set, and ports.NoopTracer otherwise, so tracing is
// strictly opt-in. The close func flushes and stops the exporter (a no-op for Noop).
func FromEnv(service, instance, version string, log *slog.Logger) (ports.Tracer, func(context.Context)) {
	endpoint := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"))
	if endpoint == "" {
		endpoint = strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	}
	if endpoint == "" || strings.EqualFold(os.Getenv("OTEL_TRACES_EXPORTER"), "none") {
		return ports.NoopTracer{}, func(context.Context) {}
	}
	if s := strings.TrimSpace(os.Getenv("OTEL_SERVICE_NAME")); s != "" {
		service = s
	}
	e := New(Config{Endpoint: endpoint, Service: service, Instance: instance, Version: version, Log: log})
	if log != nil {
		log.Info("own traces enabled (R13)", "endpoint", e.url, "service", service)
	}
	return e, e.Close
}

// New starts an exporter. Call Close to flush the remaining spans.
func New(cfg Config) *Exporter {
	if cfg.FlushEvery <= 0 {
		cfg.FlushEvery = 2 * time.Second
	}
	if cfg.MaxBatch <= 0 {
		cfg.MaxBatch = 256
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 4096
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 5 * time.Second}
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	url := strings.TrimRight(cfg.Endpoint, "/")
	if !strings.HasSuffix(url, "/v1/traces") {
		url += "/v1/traces"
	}
	e := &Exporter{cfg: cfg, url: url, queue: make(chan *span, cfg.QueueSize), stop: make(chan struct{}), stopped: make(chan struct{})}
	go e.loop()
	return e
}

// Stats reports how many spans were exported and dropped.
func (e *Exporter) Stats() (exported, dropped int64) { return e.exported.Load(), e.dropped.Load() }

// Close flushes queued spans (bounded by ctx) and stops the exporter. Safe to call twice.
func (e *Exporter) Close(ctx context.Context) {
	e.once.Do(func() { close(e.stop) })
	select {
	case <-e.stopped:
	case <-ctx.Done():
	}
}

// ---- spans ----

type spanContext struct {
	trace [16]byte
	span  [8]byte
}

type ctxKey struct{}

func fromContext(ctx context.Context) (spanContext, bool) {
	sc, ok := ctx.Value(ctxKey{}).(spanContext)
	return sc, ok
}

type span struct {
	e      *Exporter
	sc     spanContext
	parent [8]byte
	name   string
	kind   int
	start  time.Time

	mu    sync.Mutex
	attrs []ports.Attr
	end   time.Time
	err   string
	ended bool
}

// OTLP span kinds.
const (
	kindInternal = 1
	kindServer   = 2
	kindClient   = 3
)

// Start opens a span, a child of the span in ctx when there is one.
func (e *Exporter) Start(ctx context.Context, name string, attrs ...ports.Attr) (context.Context, ports.Span) {
	s := &span{e: e, name: name, kind: kindInternal, start: time.Now()}
	if parent, ok := fromContext(ctx); ok {
		s.sc.trace, s.parent = parent.trace, parent.span
	} else {
		_, _ = rand.Read(s.sc.trace[:])
	}
	_, _ = rand.Read(s.sc.span[:])
	s.setAttrs(attrs)
	return context.WithValue(ctx, ctxKey{}, s.sc), s
}

func (s *span) setAttrs(attrs []ports.Attr) {
	for _, a := range attrs {
		if a.Key == ports.SpanKindKey {
			switch a.Value {
			case "server":
				s.kind = kindServer
			case "client":
				s.kind = kindClient
			default:
				s.kind = kindInternal
			}
			continue
		}
		s.attrs = append(s.attrs, a)
	}
}

func (s *span) SetAttrs(attrs ...ports.Attr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ended {
		s.setAttrs(attrs)
	}
}

func (s *span) End(err error) {
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.ended, s.end = true, time.Now()
	if err != nil {
		s.err = err.Error()
	}
	s.mu.Unlock()
	select {
	case s.e.queue <- s:
	default:
		s.e.dropped.Add(1) // never block the caller
	}
}

// ---- export loop ----

func (e *Exporter) loop() {
	defer close(e.stopped)
	t := time.NewTicker(e.cfg.FlushEvery)
	defer t.Stop()
	batch := make([]*span, 0, e.cfg.MaxBatch)
	flush := func() {
		if len(batch) > 0 {
			e.send(batch)
			batch = batch[:0]
		}
	}
	for {
		select {
		case s := <-e.queue:
			batch = append(batch, s)
			if len(batch) >= e.cfg.MaxBatch {
				flush()
			}
		case <-t.C:
			flush()
		case <-e.stop:
			for {
				select {
				case s := <-e.queue:
					batch = append(batch, s)
					if len(batch) >= e.cfg.MaxBatch {
						flush()
					}
				default:
					flush()
					return
				}
			}
		}
	}
}

func (e *Exporter) send(batch []*span) {
	body, err := json.Marshal(e.payload(batch))
	if err != nil {
		e.dropped.Add(int64(len(batch)))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), e.cfg.Client.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(body))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		var resp *http.Response
		if resp, err = e.cfg.Client.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode/100 != 2 {
				err = fmt.Errorf("collector answered %s", resp.Status)
			}
		}
	}
	if err != nil {
		e.dropped.Add(int64(len(batch)))
		if !e.failing.Swap(true) { // log the outage once, not per batch
			e.cfg.Log.Warn("trace export failing: spans are dropped, the platform keeps running", "endpoint", e.url, "err", err)
		}
		return
	}
	e.exported.Add(int64(len(batch)))
	if e.failing.Swap(false) {
		e.cfg.Log.Info("trace export recovered", "endpoint", e.url)
	}
}

// ---- OTLP/JSON encoding (opentelemetry-proto, JSON mapping: hex IDs, int64 as strings) ----

type kv struct {
	Key   string `json:"key"`
	Value anyVal `json:"value"`
}

type anyVal struct {
	S *string  `json:"stringValue,omitempty"`
	B *bool    `json:"boolValue,omitempty"`
	I *string  `json:"intValue,omitempty"`
	D *float64 `json:"doubleValue,omitempty"`
}

func value(v any) anyVal {
	str := func(s string) anyVal { return anyVal{S: &s} }
	integer := func(i int64) anyVal { s := strconv.FormatInt(i, 10); return anyVal{I: &s} }
	switch x := v.(type) {
	case string:
		return str(x)
	case bool:
		return anyVal{B: &x}
	case int:
		return integer(int64(x))
	case int32:
		return integer(int64(x))
	case int64:
		return integer(x)
	case float64:
		return anyVal{D: &x}
	case time.Duration:
		return integer(x.Milliseconds())
	case fmt.Stringer:
		return str(x.String())
	default:
		return str(fmt.Sprint(x))
	}
}

func attrs(in []ports.Attr) []kv {
	out := make([]kv, 0, len(in))
	for _, a := range in {
		out = append(out, kv{Key: a.Key, Value: value(a.Value)})
	}
	return out
}

func (e *Exporter) payload(batch []*span) map[string]any {
	res := []ports.Attr{{Key: "service.name", Value: e.cfg.Service}, {Key: "telemetry.sdk.language", Value: "go"},
		{Key: "telemetry.sdk.name", Value: "chabagan-otlp-json"}}
	if e.cfg.Instance != "" {
		res = append(res, ports.Attr{Key: "service.instance.id", Value: e.cfg.Instance})
	}
	if e.cfg.Version != "" {
		res = append(res, ports.Attr{Key: "service.version", Value: e.cfg.Version})
	}
	spans := make([]map[string]any, 0, len(batch))
	for _, s := range batch {
		s.mu.Lock()
		m := map[string]any{
			"traceId":           hex.EncodeToString(s.sc.trace[:]),
			"spanId":            hex.EncodeToString(s.sc.span[:]),
			"name":              s.name,
			"kind":              s.kind,
			"startTimeUnixNano": strconv.FormatInt(s.start.UnixNano(), 10),
			"endTimeUnixNano":   strconv.FormatInt(s.end.UnixNano(), 10),
			"attributes":        attrs(s.attrs),
		}
		if s.parent != ([8]byte{}) {
			m["parentSpanId"] = hex.EncodeToString(s.parent[:])
		}
		if s.err != "" {
			m["status"] = map[string]any{"code": 2, "message": s.err} // ERROR
		}
		s.mu.Unlock()
		spans = append(spans, m)
	}
	return map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": attrs(res)},
		"scopeSpans": []any{map[string]any{"scope": map[string]any{"name": "chabagan"}, "spans": spans}},
	}}}
}
