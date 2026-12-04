package httpapi

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
)

type fakeScenarios []detect.Scenario

func (f fakeScenarios) All() []detect.Scenario { return f }
func (f fakeScenarios) Get(id string) (detect.Scenario, bool) {
	for _, s := range f {
		if s.ID == id {
			return s, true
		}
	}
	return detect.Scenario{}, false
}

type memSLO struct {
	mu  sync.Mutex
	cfg map[string]detect.SloConfig
}

func (m *memSLO) Get(_ context.Context, svc string) (detect.SloConfig, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cfg[svc]
	return c, ok, nil
}

func (m *memSLO) Put(_ context.Context, c detect.SloConfig, expected int) (detect.SloConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.cfg[c.Service]
	if (ok && cur.Version != expected) || (!ok && expected != 1) {
		return c, &domain.Error{Code: domain.CodeConcurrentUpdate, Message: "changed"}
	}
	c.Version = expected + 1
	m.cfg[c.Service] = c
	return c, nil
}

// synthetic builds a 5-minute window: n requests, f of them failed, plus canary failures.
func synthetic(t *testing.T, id string, n, failed, canaryFailed int) detect.Scenario {
	t.Helper()
	var rows []detect.Row
	for i := 0; i < n; i++ {
		out := "success"
		if i < failed {
			out = "error"
		}
		rows = append(rows, detect.Row{Timestamp: float64(i % 300), Route: "/v1/payments/charge", Outcome: out, Attempt: 1, LatencyMS: 40})
	}
	for i := 0; i < canaryFailed; i++ {
		rows = append(rows, detect.Row{Timestamp: float64(i % 300), Route: "/v1/payments/charge", Outcome: "error", Attempt: 1, Canary: true})
	}
	s, err := detect.Aggregate(id, "synthetic "+id, "test", nil,
		detect.Window{Start: "2026-12-03T02:00:00+06:00", End: "2026-12-03T02:05:00+06:00", RequestsPerSecond: 100},
		[]detect.ServiceRef{{ID: "payments-api", Owner: "TEAM-PAYMENTS", EdgePath: true}}, rows)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func detectHarness(t *testing.T) *harness {
	return newHarness(t, func(d *Deps) {
		d.Detect = DetectDeps{
			Scenarios: fakeScenarios{synthetic(t, "BURN", 1000, 142, 0), synthetic(t, "CANARY", 1000, 0, 500)},
			SLO:       &memSLO{cfg: map[string]detect.SloConfig{}},
		}
	})
}

func TestR1EndpointsComputeAndRecompute(t *testing.T) {
	h := detectHarness(t)
	r := h.do("GET", "/api/observations?scenario=BURN", "", "", "")
	ind, _ := r.body["indicator"].(map[string]any)
	if r.status != http.StatusOK || ind["singleWindowBurn"].(float64) < 141.9 || ind["pages"] != true {
		t.Fatalf("BURN at 99.9%%: %d %v", r.status, ind["singleWindowBurn"])
	}
	r = h.do("GET", "/api/slo", "", "", "")
	if r.status != http.StatusOK || r.body["version"].(float64) != 1 {
		t.Fatalf("default slo: %d %v", r.status, r.body)
	}
	body := `{"service":"payments-api","objective":0.99,"windowDays":30,"exclusions":[{"id":"canary-route","label":"Canary route","match":"is_canary = true","enabled":true}],` +
		`"ladder":[{"tier":1,"long":"1h","short":"5m","longSeconds":3600,"shortSeconds":300,"factor":14.4}],"burnPolicy":"assume_held","humanChangeHoldMinutes":30,"emergencyPattern":"^EMERGENCY-","version":1,"updatedAt":"","updatedBy":""}`
	r = h.do("PUT", "/api/slo/payments-api", "platform-demo", "slo-1", body)
	if r.status != http.StatusOK || r.body["version"].(float64) != 2 {
		t.Fatalf("put: %d %v", r.status, r.body)
	}
	r = h.do("GET", "/api/observations?scenario=BURN", "", "", "")
	ind, _ = r.body["indicator"].(map[string]any)
	if v := ind["singleWindowBurn"].(float64); v < 14.1 || v > 14.3 || ind["pages"] != false {
		t.Fatalf("after 99%%: burn %v pages %v", v, ind["pages"])
	}
	r = h.do("PUT", "/api/slo/payments-api", "platform-demo", "slo-2", body) // still says version 1
	if r.status != http.StatusConflict || r.body["error"] != "CONCURRENT_UPDATE" {
		t.Fatalf("stale put: %d %v", r.status, r.body)
	}
}

func TestR1InjectPagesOnlyWhenATierFires(t *testing.T) {
	h := detectHarness(t)
	r := h.do("POST", "/api/scenarios/CANARY/inject", "sre-demo", "inj-1", "{}")
	// Statement B: a canary-only failure is a scoped SEV-2 incident that does not page.
	canary, _ := r.body["incident"].(map[string]any)
	decision, _ := r.body["decision"].(map[string]any)
	if r.status != http.StatusCreated || canary["severity"] != "SEV-2" || decision["pages"] != false {
		t.Fatalf("canary-only failures must be SEV-2 without a page: %d %v", r.status, r.body["decision"])
	}
	routes, _ := r.body["routes"].(map[string]any)
	charge, _ := routes["/v1/payments/charge"].(map[string]any)
	if charge["rawErrors"] != float64(500) || charge["visibleErrors"] != float64(0) || charge["visible"] != float64(1000) {
		t.Fatalf("expected route impact to separate canary failures from user-visible failures, got %v", charge)
	}
	r = h.do("POST", "/api/scenarios/BURN/inject", "sre-demo", "inj-2", "{}")
	inc, _ := r.body["incident"].(map[string]any)
	if r.status != http.StatusCreated || inc["severity"] != "SEV-1" {
		t.Fatalf("burn must page: %d %v", r.status, r.body)
	}
	r = h.do("POST", "/api/scenarios/NOPE/inject", "sre-demo", "inj-3", "{}")
	if r.status != http.StatusNotFound {
		t.Fatalf("unknown scenario: %d", r.status)
	}
}

func TestR1ValidationNamesTheField(t *testing.T) {
	h := detectHarness(t)
	r := h.do("PUT", "/api/slo/payments-api", "platform-demo", "v-1", `{"service":"payments-api","objective":1.5,"windowDays":30,"ladder":[{"tier":1,"long":"1h","short":"5m","longSeconds":3600,"shortSeconds":300,"factor":14.4}],"burnPolicy":"assume_held","version":1}`)
	if r.status != http.StatusUnprocessableEntity {
		t.Fatalf("got %d %v", r.status, r.body)
	}
	if r := h.do("GET", "/api/slo/unknown-svc", "", "", ""); r.status != http.StatusNotFound {
		t.Fatalf("unknown service: %d", r.status)
	}
	if r := detectHarnessUnloaded(t).do("GET", "/api/scenarios", "", "", ""); r.status != http.StatusServiceUnavailable {
		t.Fatalf("unloaded: %d", r.status)
	}
}

func detectHarnessUnloaded(t *testing.T) *harness { return newHarness(t) }

func TestR1AgentCannotEditPolicyOrInject(t *testing.T) {
	h := detectHarness(t)
	edit := h.do("PUT", "/api/slo/payments-api", "auto-agent", "agent-edit", "{}")
	inject := h.do("POST", "/api/scenarios/BURN/inject", "auto-agent", "agent-inject", "{}")
	for _, result := range []resp{edit, inject} {
		if result.status != http.StatusForbidden || result.body["error"] != "FORBIDDEN" {
			t.Fatalf("agent mutation must be forbidden: %d %v", result.status, result.body)
		}
	}
}
