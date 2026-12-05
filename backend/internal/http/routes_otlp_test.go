package httpapi

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// R7: what a real Collector's otlphttp exporter (encoding: json) sends reaches the
// evaluator and reproduces the seed's verdict; retried batches are not double-counted.

type otlpFixture struct {
	Window struct {
		Start string `json:"start"`
	} `json:"window"`
	Counters []struct {
		Name   string            `json:"name"`
		Labels map[string]string `json:"labels"`
		Type   string            `json:"type"`
		Values []*float64        `json:"values"`
	} `json:"counters"`
	OTLP struct {
		Traces json.RawMessage `json:"traces"`
		Logs   json.RawMessage `json:"logs"`
	} `json:"otlp"`
	Changes json.RawMessage `json:"change_events"`
}

// otlpMetrics renders fixture counters as OTLP/JSON metrics (sums, or gauges), one export
// per group of series, as a Collector batch processor would.
func otlpMetrics(t *testing.T, f otlpFixture) [][]byte {
	t.Helper()
	start, err := time.Parse(time.RFC3339, f.Window.Start)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]byte
	var metrics []map[string]any
	flush := func() {
		if len(metrics) == 0 {
			return
		}
		b, _ := json.Marshal(map[string]any{"resourceMetrics": []any{map[string]any{
			"resource":     map[string]any{"attributes": []any{map[string]any{"key": "service.name", "value": map[string]any{"stringValue": "payments-api"}}}},
			"scopeMetrics": []any{map[string]any{"scope": map[string]any{"name": "prometheus"}, "metrics": metrics}}}}})
		out, metrics = append(out, b), nil
	}
	for _, c := range f.Counters {
		var attrs []any
		for k, v := range c.Labels {
			attrs = append(attrs, map[string]any{"key": k, "value": map[string]any{"stringValue": v}})
		}
		var pts []any
		for i, v := range c.Values {
			if v == nil {
				continue // a missed scrape: the Collector sends nothing
			}
			ts := start.Add(time.Duration(i) * time.Minute).UnixNano()
			pts = append(pts, map[string]any{"attributes": attrs, "timeUnixNano": fmt.Sprint(ts), "asDouble": *v})
		}
		m := map[string]any{"name": c.Name}
		if c.Type == "gauge" {
			m["gauge"] = map[string]any{"dataPoints": pts}
		} else {
			m["sum"] = map[string]any{"dataPoints": pts, "aggregationTemporality": 2, "isMonotonic": true}
		}
		metrics = append(metrics, m)
		if len(metrics) == 4 {
			flush()
		}
	}
	flush()
	return out
}

func TestOTLPReceiverFromACollector(t *testing.T) {
	h := newHarness(t, withIngest(t), func(d *Deps) { d.Advanced.OTLPToken = "collector-secret" })
	post := func(path, token string, body []byte, gz bool) (int, http.Header) {
		t.Helper()
		var rd io.Reader = bytes.NewReader(body)
		req, _ := http.NewRequest(http.MethodPost, h.srv.URL+path, nil)
		if gz {
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			_, _ = zw.Write(body)
			_ = zw.Close()
			rd = &buf
			req.Header.Set("Content-Encoding", "gzip")
		}
		req.Body = io.NopCloser(rd)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("X-OTLP-Token", token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		return res.StatusCode, res.Header
	}
	raw, err := os.ReadFile("../../../fixtures/advanced/scenario-I.json")
	if err != nil {
		t.Fatal(err)
	}
	var f otlpFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	const base = "/api/ingest/otlp/collector-i/v1/"

	// Refused without the shared token, and protobuf is refused with how to fix it.
	if st, _ := post(base+"traces", "", f.OTLP.Traces, false); st != http.StatusUnauthorized {
		t.Fatalf("no token: %d", st)
	}
	if st, _ := post(base+"spans", "collector-secret", f.OTLP.Traces, false); st != http.StatusNotFound {
		t.Fatalf("bad signal: %d", st)
	}

	// The Collector's feed: metrics (some gzip-compressed), traces, logs.
	batches := otlpMetrics(t, f)
	for i, b := range batches {
		if st, hd := post(base+"metrics", "collector-secret", b, i%2 == 0); st != http.StatusOK || hd.Get("X-Chabagan-Stored") != "true" {
			t.Fatalf("metrics batch %d: %d %v", i, st, hd.Get("X-Chabagan-Stored"))
		}
	}
	if st, _ := post(base+"traces", "collector-secret", f.OTLP.Traces, true); st != http.StatusOK {
		t.Fatalf("traces: %d", st)
	}
	if st, _ := post(base+"logs", "collector-secret", f.OTLP.Logs, false); st != http.StatusOK {
		t.Fatalf("logs: %d", st)
	}
	// After an outage the Collector's queue resends what it already delivered: no double count.
	if st, hd := post(base+"metrics", "collector-secret", batches[0], false); st != http.StatusOK || hd.Get("X-Chabagan-Stored") != "false" {
		t.Fatalf("retried batch must be a replay: %d stored=%s", st, hd.Get("X-Chabagan-Stored"))
	}
	// Change events are not an OTel signal: they arrive through the change-feed endpoint.
	r := h.do(http.MethodPost, "/api/ingest/datasets/collector-i/changes", "sre-demo", "otlp-chg", `{"changes":`+string(f.Changes)+`}`)
	if r.status != http.StatusAccepted {
		t.Fatalf("changes: %d %v", r.status, r.body)
	}

	r = h.do(http.MethodGet, "/api/ingest/datasets/collector-i/compare?expect=I", "sre-demo", "", "")
	if r.body["result"] != "MATCH" {
		t.Fatalf("data through the Collector path must reproduce seed I: %v %v", r.body["result"], r.body["differences"])
	}
	r = h.do(http.MethodGet, "/api/ingest/otlp/status", "sre-demo", "", "")
	items, _ := r.body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["state"] != "receiving" || !strings.Contains(fmt.Sprint(items[0]), "collector-i") {
		t.Fatalf("status: %v", r.body)
	}
}

func TestOTLPReceiverOffWithoutToken(t *testing.T) {
	h := newHarness(t, withIngest(t))
	r := h.do(http.MethodPost, "/api/ingest/otlp/x/v1/traces", "", "", `{"resourceSpans":[]}`)
	if r.status != http.StatusNotFound {
		t.Fatalf("receiver must be off without OTLP_INGEST_TOKEN: %d", r.status)
	}
}
