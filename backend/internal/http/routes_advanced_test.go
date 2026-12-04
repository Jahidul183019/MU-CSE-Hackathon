package httpapi

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"chabagan/internal/adapters/telemetry/otlpfixture"
)

func withAdvanced(t *testing.T) func(*Deps) {
	t.Helper()
	set, err := otlpfixture.Load("../../../fixtures/advanced")
	if err != nil {
		t.Fatal(err)
	}
	return func(d *Deps) { d.Advanced = &AdvancedDeps{Scenarios: set} }
}

func TestAdvancedListAndDetail(t *testing.T) {
	h := newHarness(t, withAdvanced(t))
	r := h.do(http.MethodGet, "/api/advanced/scenarios", "sre-demo", "", "")
	if r.status != http.StatusOK {
		t.Fatalf("list: %d %v", r.status, r.body)
	}
	items, _ := r.body["items"].([]any)
	if len(items) < 19 {
		t.Fatalf("want I-Q and the variants, got %d", len(items))
	}
	r = h.do(http.MethodGet, "/api/advanced/scenarios/L?view=attribution", "sre-demo", "", "")
	if r.status != http.StatusOK || r.body["verdict"] != "cause_outside_mesh" {
		t.Fatalf("L attribution view: %d %v", r.status, r.body["verdict"])
	}
	r = h.do(http.MethodGet, "/api/advanced/scenarios/I?view=observation", "sre-demo", "", "")
	if r.status != http.StatusOK || r.body["availability"] == nil || r.body["no_data"] == nil {
		t.Fatalf("I observation view: %d", r.status)
	}
	r = h.do(http.MethodGet, "/api/advanced/scenarios/Z", "sre-demo", "", "")
	if r.status != http.StatusNotFound {
		t.Fatalf("unknown scenario: %d", r.status)
	}
}

func TestAdvancedInjectDeclaresAndRecordsHistory(t *testing.T) {
	h := newHarness(t, withAdvanced(t))
	r := h.do(http.MethodPost, "/api/advanced/scenarios/M/inject", "sre-demo", "k-adv-m", "")
	if r.status != http.StatusCreated {
		t.Fatalf("inject M: %d %v", r.status, r.body)
	}
	inc, _ := r.body["incident"].(map[string]any)
	id, _ := inc["id"].(string)
	if id == "" || r.body["verdict"] != "cause_removed_symptom_persists" {
		t.Fatalf("incident %v verdict %v", inc, r.body["verdict"])
	}
	hist := h.do(http.MethodGet, "/api/incidents/"+id+"/history", "sre-demo", "", "")
	if hist.status != http.StatusOK {
		t.Fatalf("history: %d", hist.status)
	}
	raw := strings.ToLower(strings.Join(eventTypes(hist.body), ","))
	if !strings.Contains(raw, "indicator_computed") || !strings.Contains(raw, "cause_attributed") {
		t.Fatalf("history must record the evaluation: %s", raw)
	}
	// The agent role cannot inject scenarios.
	if r := h.do(http.MethodPost, "/api/advanced/scenarios/I/inject", "auto-agent", "k-adv-agent", ""); r.status != http.StatusForbidden {
		t.Fatalf("agent inject: %d", r.status)
	}
	// Same key, same request: replayed, not a second incident.
	again := h.do(http.MethodPost, "/api/advanced/scenarios/M/inject", "sre-demo", "k-adv-m", "")
	if again.body["replayed"] != true {
		t.Fatalf("replay expected: %v", again.body)
	}
}

func eventTypes(body map[string]any) []string {
	var out []string
	items, _ := body["items"].([]any)
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			if s, ok := m["event_type"].(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func TestSLOExport(t *testing.T) {
	h := newHarness(t)
	for format, want := range map[string]string{"": "apiVersion: openslo/v1", "prometheus": "slo:error_ratio:rate1h"} {
		req, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/api/slo/payments-api/export?format="+format, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK || !strings.Contains(string(b), want) {
			t.Fatalf("export %q: %d %s", format, res.StatusCode, b)
		}
	}
	if r := h.do(http.MethodGet, "/api/slo/payments-api/export?format=xml", "", "", ""); r.status != http.StatusBadRequest && r.status != http.StatusUnprocessableEntity {
		t.Fatalf("bad format: %d", r.status)
	}
}
