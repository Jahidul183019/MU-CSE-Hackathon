package httpapi

import (
	"compress/gzip"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/adapters/telemetry/ingest"
	"chabagan/internal/core/domain"
)

// R7: an OTLP/HTTP receiver for a real OpenTelemetry Collector. The Collector's otlphttp
// exporter (encoding: json) posts to <endpoint>/v1/traces, /v1/logs and /v1/metrics; with
//
//	endpoint: http://nginx:8080/api/ingest/otlp/<dataset>
//	headers:  { X-OTLP-Token: ${env:OTLP_INGEST_TOKEN} }
//
// every signal lands in the live dataset <dataset> (created on first use) and is analysed
// exactly like pushed data. Traces and logs are stored as sent (the same OTLP ACL as the
// seed fixtures); OTLP metrics (sum, gauge, histogram) become timestamped series.
//
// No double counting: a Collector retries a batch after an outage or a timeout, so each
// batch's idempotency key is the SHA-256 of its content; a retried batch is a replay.
// Degraded mode: GET /api/ingest/otlp/status labels a dataset "silent" once the Collector
// has sent nothing for otlpSilentAfter, and says the analysis covers data up to the last batch.

// 2.5 scrape intervals: a 1-minute feed is "silent" only after missing two scrapes.
const otlpSilentAfter = 150 * time.Second

type otlpSeen struct {
	mu   sync.Mutex
	last map[string]time.Time
	n    map[string]int
}

var otlpState = &otlpSeen{last: map[string]time.Time{}, n: map[string]int{}}

func (s *server) mountOTLP(api chi.Router) {
	api.Post("/ingest/otlp/{id}/v1/{signal}", s.receiveOTLP)
	api.Get("/ingest/otlp/status", s.otlpStatus)
}

// otlpFail answers in the shape an OTLP exporter understands: 4xx is permanent (dropped),
// 429/503 are retried by the Collector's sending queue.
func otlpFail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"code": status, "message": msg})
}

func (s *server) receiveOTLP(w http.ResponseWriter, r *http.Request) {
	if s.Advanced == nil || s.Advanced.Live == nil || s.Advanced.Live.Store == nil {
		otlpFail(w, http.StatusServiceUnavailable, "live ingest is not enabled")
		return
	}
	want := s.Advanced.OTLPToken
	got := r.Header.Get("X-OTLP-Token")
	if want == "" {
		otlpFail(w, http.StatusNotFound, "the OTLP receiver is off: set OTLP_INGEST_TOKEN on the API")
		return
	}
	if subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
		otlpFail(w, http.StatusUnauthorized, "missing or wrong X-OTLP-Token")
		return
	}
	id, signal := chi.URLParam(r, "id"), chi.URLParam(r, "signal")
	kind := map[string]string{"traces": "traces", "logs": "logs", "metrics": "metrics"}[signal]
	if kind == "" {
		otlpFail(w, http.StatusNotFound, "signal must be traces, logs or metrics")
		return
	}
	if !datasetID.MatchString(id) {
		otlpFail(w, http.StatusBadRequest, "dataset id: lowercase letters, digits and '-', 1-48 characters")
		return
	}
	if ct := r.Header.Get("Content-Type"); strings.Contains(ct, "protobuf") {
		otlpFail(w, http.StatusUnsupportedMediaType, "send OTLP/JSON: set encoding: json on the otlphttp exporter")
		return
	}
	var rd io.Reader = r.Body
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			otlpFail(w, http.StatusBadRequest, "bad gzip body")
			return
		}
		defer func() { _ = zr.Close() }()
		rd = io.LimitReader(zr, IngestMaxBodyBytes+1)
	}
	raw, err := io.ReadAll(rd)
	if err != nil || len(raw) > IngestMaxBodyBytes {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) || len(raw) > IngestMaxBodyBytes {
			otlpFail(w, http.StatusRequestEntityTooLarge, "batch exceeds 16 MiB: lower send_batch_max_size")
			return
		}
		otlpFail(w, http.StatusBadRequest, "could not read the body")
		return
	}
	body := raw
	if kind == "metrics" {
		if body, err = otlpMetricsToSeries(raw); err != nil {
			otlpFail(w, http.StatusBadRequest, "metrics: "+err.Error())
			return
		}
		if body == nil { // nothing usable (for example only summaries): accept, store nothing
			writeJSON(w, http.StatusOK, map[string]any{"partialSuccess": map[string]any{}})
			return
		}
	}
	ctx := r.Context()
	if _, ok, err := s.Advanced.Live.Store.Dataset(ctx, id); err != nil {
		otlpFail(w, http.StatusServiceUnavailable, "store unavailable")
		return
	} else if !ok {
		if _, err := s.Advanced.Live.Store.CreateDataset(ctx, domain.IngestDataset{ID: id, Title: "OpenTelemetry Collector feed",
			Service: DefaultService, StepSeconds: 60, CreatedBy: "otel-collector"}); err != nil {
			if _, ok, _ := s.Advanced.Live.Store.Dataset(ctx, id); !ok { // the other instance may have created it first
				otlpFail(w, http.StatusServiceUnavailable, "could not create dataset")
				return
			}
		}
	}
	counts, err := ingest.Validate(kind, body)
	if err != nil {
		otlpFail(w, http.StatusBadRequest, err.Error())
		return
	}
	sum := sha256.Sum256(append([]byte(kind+"\n"), body...))
	stored, err := s.Advanced.Live.Store.AppendBatch(ctx, domain.IngestBatch{Dataset: id, Kind: kind, Body: body, Counts: counts,
		Actor: "otel-collector", IdempotencyKey: "otlp-" + hex.EncodeToString(sum[:])})
	if err != nil {
		otlpFail(w, http.StatusServiceUnavailable, "store unavailable") // retryable: the Collector keeps the batch
		return
	}
	otlpState.mu.Lock()
	otlpState.last[id] = time.Now()
	if stored {
		otlpState.n[id]++
	}
	otlpState.mu.Unlock()
	w.Header().Set("X-Chabagan-Stored", strconv.FormatBool(stored))
	writeJSON(w, http.StatusOK, map[string]any{"partialSuccess": map[string]any{}})
}

func (s *server) otlpStatus(w http.ResponseWriter, r *http.Request) {
	otlpState.mu.Lock()
	defer otlpState.mu.Unlock()
	items := []map[string]any{}
	ids := make([]string, 0, len(otlpState.last))
	for id := range otlpState.last {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		last := otlpState.last[id]
		age := time.Since(last)
		state, label := "receiving", "live: the Collector is delivering"
		if age > otlpSilentAfter {
			state = "silent"
			label = fmt.Sprintf("degraded: no batch from the Collector for %s; analysis covers data up to %s. Retried batches are deduplicated when it returns",
				age.Truncate(time.Second), last.UTC().Format(time.RFC3339))
		}
		items = append(items, map[string]any{"dataset": id, "scenario_id": ingest.Prefix + id, "state": state, "label": label,
			"last_batch_at": last.UTC(), "silent_seconds": age.Seconds(), "batches_stored": otlpState.n[id]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"instance": s.Instance, "receiver_enabled": s.Advanced != nil && s.Advanced.OTLPToken != "",
		"silent_after_seconds": otlpSilentAfter.Seconds(), "items": items,
		"note": "per API instance: the Collector's batches are spread over both instances by nginx"})
}

// ---- OTLP/JSON metrics -> timestamped series ---------------------------------------

type otlpAttr struct {
	Key   string `json:"key"`
	Value struct {
		S *string  `json:"stringValue"`
		I *string  `json:"intValue"`
		D *float64 `json:"doubleValue"`
		B *bool    `json:"boolValue"`
	} `json:"value"`
}

type otlpPoint struct {
	Attributes     []otlpAttr `json:"attributes"`
	TimeUnixNano   string     `json:"timeUnixNano"`
	AsDouble       *float64   `json:"asDouble"`
	AsInt          *string    `json:"asInt"`
	Count          *string    `json:"count"`
	BucketCounts   []string   `json:"bucketCounts"`
	ExplicitBounds []float64  `json:"explicitBounds"`
}

type otlpMetricsBody struct {
	ResourceMetrics []struct {
		ScopeMetrics []struct {
			Metrics []struct {
				Name string `json:"name"`
				Sum  *struct {
					DataPoints []otlpPoint `json:"dataPoints"`
				} `json:"sum"`
				Gauge *struct {
					DataPoints []otlpPoint `json:"dataPoints"`
				} `json:"gauge"`
				Histogram *struct {
					DataPoints []otlpPoint `json:"dataPoints"`
				} `json:"histogram"`
			} `json:"metrics"`
		} `json:"scopeMetrics"`
	} `json:"resourceMetrics"`
}

type seriesOut struct {
	Name    string            `json:"name"`
	Labels  map[string]string `json:"labels"`
	Type    string            `json:"type,omitempty"`
	Samples []map[string]any  `json:"samples"`
}

func attrString(a otlpAttr) string {
	v := a.Value
	switch {
	case v.S != nil:
		return *v.S
	case v.I != nil:
		return *v.I
	case v.D != nil:
		return strconv.FormatFloat(*v.D, 'f', -1, 64)
	case v.B != nil:
		return strconv.FormatBool(*v.B)
	}
	return ""
}

// otlpMetricsToSeries converts OTLP/JSON metrics into the ingest "series with samples" body.
// Sums are counters, gauges are gauges, histograms become <name>_bucket{le} and <name>_count
// (the Prometheus shape the latency SLI reads). Resource attributes are not copied onto the
// series: the series identity is the metric name and its point attributes, as in Prometheus.
func otlpMetricsToSeries(raw []byte) ([]byte, error) {
	var b otlpMetricsBody
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, fmt.Errorf("not OTLP/JSON metrics: %v", err)
	}
	byKey := map[string]*seriesOut{}
	var order []string
	add := func(name, typ string, labels map[string]string, tns string, v float64) error {
		ns, err := strconv.ParseInt(tns, 10, 64)
		if err != nil || ns <= 0 {
			return fmt.Errorf("%s: timeUnixNano must be a decimal string of unix nanoseconds", name)
		}
		keys := make([]string, 0, len(labels))
		for k := range labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		key := name
		for _, k := range keys {
			key += "\x00" + k + "=" + labels[k]
		}
		so := byKey[key]
		if so == nil {
			so = &seriesOut{Name: name, Labels: labels, Type: typ}
			byKey[key] = so
			order = append(order, key)
		}
		so.Samples = append(so.Samples, map[string]any{"t": time.Unix(0, ns).UTC().Format(time.RFC3339Nano), "v": v})
		return nil
	}
	labelsOf := func(p otlpPoint) map[string]string {
		l := map[string]string{}
		for _, a := range p.Attributes {
			l[a.Key] = attrString(a)
		}
		return l
	}
	num := func(p otlpPoint) (float64, bool) {
		if p.AsDouble != nil {
			return *p.AsDouble, true
		}
		if p.AsInt != nil {
			f, err := strconv.ParseFloat(*p.AsInt, 64)
			return f, err == nil
		}
		return 0, false
	}
	for _, rm := range b.ResourceMetrics {
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				switch {
				case m.Sum != nil || m.Gauge != nil:
					typ, pts := "", []otlpPoint(nil)
					if m.Sum != nil {
						pts = m.Sum.DataPoints
					} else {
						typ, pts = "gauge", m.Gauge.DataPoints
					}
					for _, p := range pts {
						if v, ok := num(p); ok {
							if err := add(m.Name, typ, labelsOf(p), p.TimeUnixNano, v); err != nil {
								return nil, err
							}
						}
					}
				case m.Histogram != nil:
					for _, p := range m.Histogram.DataPoints {
						var cum float64
						for i, c := range p.BucketCounts {
							n, err := strconv.ParseFloat(c, 64)
							if err != nil {
								return nil, fmt.Errorf("%s: bucketCounts must be decimal strings", m.Name)
							}
							cum += n
							le := "+Inf"
							if i < len(p.ExplicitBounds) {
								le = strconv.FormatFloat(p.ExplicitBounds[i], 'f', -1, 64)
							}
							l := labelsOf(p)
							l["le"] = le
							if err := add(m.Name+"_bucket", "", l, p.TimeUnixNano, cum); err != nil {
								return nil, err
							}
						}
						if p.Count != nil {
							n, _ := strconv.ParseFloat(*p.Count, 64)
							if err := add(m.Name+"_count", "", labelsOf(p), p.TimeUnixNano, n); err != nil {
								return nil, err
							}
						}
					}
				}
			}
		}
	}
	if len(order) == 0 {
		return nil, nil
	}
	out := struct {
		Series []*seriesOut `json:"series"`
	}{}
	for _, k := range order {
		out.Series = append(out.Series, byKey[k])
	}
	return json.Marshal(out)
}
