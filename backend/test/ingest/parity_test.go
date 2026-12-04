// Package ingest_test proves the live input path against the seed oracle: every seed
// scenario and variant, pushed as real-shaped batches (split by signal, chunked in time,
// shuffled, partly as Prometheus samples, with a replayed batch), must give the same
// evaluation as the fixture file. Perturbation tests then pin how distorted real data is
// handled, so each outcome is predicted before it is seen.
package ingest_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"chabagan/internal/adapters/telemetry/ingest"
	"chabagan/internal/adapters/telemetry/otlpfixture"
	"chabagan/internal/core/advanced"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
)

const dir = "../../../fixtures/advanced"

type fixture struct {
	Window struct {
		Start       string `json:"start"`
		StepSeconds int    `json:"step_seconds"`
	} `json:"window"`
	Counters []struct {
		Name   string            `json:"name"`
		Labels map[string]string `json:"labels"`
		Type   string            `json:"type"`
		Values []*float64        `json:"values"`
	} `json:"counters"`
	OTLP struct {
		Traces struct {
			ResourceSpans []json.RawMessage `json:"resourceSpans"`
		} `json:"traces"`
		Logs struct {
			ResourceLogs []json.RawMessage `json:"resourceLogs"`
		} `json:"logs"`
	} `json:"otlp"`
	Changes []map[string]any `json:"change_events"`
}

func file(id string) string {
	if v, ok := strings.CutPrefix(id, "variant:"); ok {
		return filepath.Join(dir, "variants", v+".json")
	}
	return filepath.Join(dir, "scenario-"+id+".json")
}

func readFixture(t *testing.T, id string) fixture {
	t.Helper()
	raw, err := os.ReadFile(file(id))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

type batch struct {
	kind string
	body []byte
	key  string
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// split turns one fixture into the batches a real client would send.
func split(f fixture, rng *rand.Rand) []batch {
	start, _ := time.Parse(time.RFC3339, f.Window.Start)
	var out []batch
	n := 0
	key := func() string { n++; return fmt.Sprintf("k-%d", n) }
	// Metrics: every series in three time chunks; every fifth series as Prometheus samples.
	const chunks = 3
	var series []ingest.Series
	for i, c := range f.Counters {
		per := (len(c.Values) + chunks - 1) / chunks
		for k := 0; k < chunks; k++ {
			lo, hi := k*per, min((k+1)*per, len(c.Values))
			if lo >= hi {
				continue
			}
			s := ingest.Series{Name: c.Name, Labels: c.Labels, Type: c.Type}
			if i%5 == 0 {
				for j := lo; j < hi; j++ {
					if c.Values[j] == nil {
						continue // a real exporter sends nothing for a missed scrape
					}
					ts := start.Add(time.Duration(j) * time.Minute).Unix()
					s.Samples = append(s.Samples, ingest.Sample{T: json.RawMessage(fmt.Sprint(ts)), V: c.Values[j]})
				}
				if len(s.Samples) == 0 {
					continue
				}
			} else {
				s.Start = start.Add(time.Duration(lo) * time.Minute).Format(time.RFC3339)
				s.StepSeconds = 60
				s.Values = c.Values[lo:hi]
			}
			series = append(series, s)
		}
	}
	rng.Shuffle(len(series), func(i, j int) { series[i], series[j] = series[j], series[i] })
	for lo := 0; lo < len(series); lo += 7 {
		out = append(out, batch{domain.IngestMetrics, mustJSON(map[string]any{"series": series[lo:min(lo+7, len(series))]}), key()})
	}
	for _, rs := range f.OTLP.Traces.ResourceSpans {
		out = append(out, batch{domain.IngestTraces, mustJSON(map[string]any{"resourceSpans": []json.RawMessage{rs}}), key()})
	}
	for _, rl := range f.OTLP.Logs.ResourceLogs {
		out = append(out, batch{domain.IngestLogs, mustJSON(map[string]any{"resourceLogs": []json.RawMessage{rl}}), key()})
	}
	half := len(f.Changes) / 2
	for _, part := range [][]map[string]any{f.Changes[:half], f.Changes[half:]} {
		if len(part) > 0 {
			out = append(out, batch{domain.IngestChanges, mustJSON(map[string]any{"changes": part}), key()})
		}
	}
	rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

// push stores the batches (validating each, as the API does) and assembles the dataset.
func push(t *testing.T, id string, batches []batch, replay bool) (*advanced.Scenario, ingest.Report) {
	t.Helper()
	ctx := context.Background()
	store := ingest.NewMemoryStore()
	if _, err := store.CreateDataset(ctx, domain.IngestDataset{ID: id, Service: "payments-api", StepSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	for _, b := range batches {
		counts, err := ingest.Validate(b.kind, b.body)
		if err != nil {
			t.Fatalf("%s batch rejected: %v", b.kind, err)
		}
		if _, err := store.AppendBatch(ctx, domain.IngestBatch{Dataset: id, Kind: b.kind, Body: b.body, Counts: counts, IdempotencyKey: b.key}); err != nil {
			t.Fatal(err)
		}
	}
	if replay && len(batches) > 0 {
		b := batches[0]
		stored, _ := store.AppendBatch(ctx, domain.IngestBatch{Dataset: id, Kind: b.kind, Body: b.body, IdempotencyKey: b.key})
		if stored {
			t.Fatal("a replayed batch must not be stored twice")
		}
	}
	src := &ingest.Source{Store: store}
	sc, rep, err := src.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return sc, rep
}

func analyze(sc *advanced.Scenario) advanced.Analysis {
	return advanced.Analyze(sc, advanced.DefaultConfig(detect.DefaultConfig("payments-api")))
}

// signature is what must be identical between the seed prediction and the live result.
func signature(a advanced.Analysis) map[string]string {
	sig := map[string]string{
		"verdict": a.Verdict, "mechanism": a.Mechanism, "severity": a.Severity, "callee": a.Callee,
		"gaps":         fmt.Sprint(len(a.Gaps)),
		"avail_pages":  fmt.Sprint(a.Observation.Availability.Pages),
		"lat_pages":    fmt.Sprint(a.Observation.Latency.Pages),
		"firing_tier":  fmt.Sprint(a.Observation.Availability.FiringTier),
		"no_data":      fmt.Sprint(len(a.Observation.NoData)),
		"resets":       fmt.Sprint(len(a.Observation.Resets)),
		"latent_risks": fmt.Sprint(len(a.LatentRisks)),
	}
	if len(a.Candidates) > 0 {
		c := a.Candidates[0]
		sig["top"] = c.Object + " " + c.Field + " " + c.From + "->" + c.To + " (" + c.Source + ")"
	}
	var ruled, merchants []string
	for _, r := range a.RuledOut {
		ruled = append(ruled, r.Object)
	}
	for _, m := range a.Observation.Merchants {
		if m.Alert {
			merchants = append(merchants, m.Merchant)
		}
	}
	sort.Strings(ruled)
	sig["ruled_out"] = strings.Join(ruled, ",")
	sig["merchants"] = strings.Join(merchants, ",")
	if a.Recommendation != nil {
		sig["recommendation"] = a.Recommendation.Verdict
	}
	if a.Grouping != nil {
		sig["grouped_services"] = fmt.Sprint(len(a.Grouping.Services))
	}
	return sig
}

func diff(want, got map[string]string) []string {
	var out []string
	for k, v := range want {
		if got[k] != v {
			out = append(out, fmt.Sprintf("%s: seed=%q live=%q", k, v, got[k]))
		}
	}
	for k, v := range got {
		if _, ok := want[k]; !ok {
			out = append(out, fmt.Sprintf("%s: seed=<none> live=%q", k, v))
		}
	}
	sort.Strings(out)
	return out
}

func seedIDs(t *testing.T) []string {
	set, err := otlpfixture.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return set.IDs()
}

// TestLiveInputReproducesEverySeedPrediction is the oracle test: 9 scenarios + 10 variants.
func TestLiveInputReproducesEverySeedPrediction(t *testing.T) {
	for i, id := range seedIDs(t) {
		t.Run(id, func(t *testing.T) {
			seed, err := otlpfixture.LoadFile(file(id), id)
			if err != nil {
				t.Fatal(err)
			}
			want := signature(analyze(seed))
			batches := split(readFixture(t, id), rand.New(rand.NewSource(int64(1000+i))))
			live, rep := push(t, "parity-"+fmt.Sprint(i), batches, true)
			if live.Points != seed.Points || len(live.Series) != len(seed.Series) || len(live.Spans) != len(seed.Spans) ||
				len(live.Logs) != len(seed.Logs) || len(live.Changes) != len(seed.Changes) {
				t.Fatalf("assembly lost data: points %d/%d series %d/%d spans %d/%d logs %d/%d changes %d/%d (%+v)",
					live.Points, seed.Points, len(live.Series), len(seed.Series), len(live.Spans), len(seed.Spans),
					len(live.Logs), len(seed.Logs), len(live.Changes), len(seed.Changes), rep)
			}
			if d := diff(want, signature(analyze(live))); len(d) > 0 {
				t.Fatalf("live result differs from the seed prediction:\n  %s", strings.Join(d, "\n  "))
			}
		})
	}
}

func TestWholeFileBundleReproducesPrediction(t *testing.T) {
	raw, err := os.ReadFile(file("K"))
	if err != nil {
		t.Fatal(err)
	}
	seed, _ := otlpfixture.LoadFile(file("K"), "K")
	live, _ := push(t, "bundle-k", []batch{{domain.IngestBundle, raw, "b1"}}, false)
	if d := diff(signature(analyze(seed)), signature(analyze(live))); len(d) > 0 {
		t.Fatalf("bundle differs: %v", d)
	}
}
