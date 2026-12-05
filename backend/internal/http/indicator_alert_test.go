package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// indicatorAlert reads /api/platform/slo and returns the indicator_burn alert. It also
// checks that a monitored service's burn is never a finding against the platform's
// own health.
func indicatorAlert(t *testing.T, h *harness) map[string]any {
	t.Helper()
	r := h.do(http.MethodGet, "/api/platform/slo", "", "", "")
	rep, _ := r.body["report"].(map[string]any)
	if r.status != http.StatusOK || rep == nil {
		t.Fatalf("platform slo: %d %v", r.status, r.body)
	}
	for _, f := range rep["findings"].([]any) {
		if strings.Contains(f.(string), "indicator_burn") {
			t.Fatalf("a monitored service's burn must not count against the platform's health: %v", f)
		}
	}
	for _, a := range rep["alerts"].([]any) {
		if m := a.(map[string]any); m["name"] == "indicator_burn" {
			return m
		}
	}
	t.Fatal("indicator_burn alert missing")
	return nil
}

// §14B alert 1 through the API: with nothing burning the alert is quiet; after a
// burning scenario is injected it fires and names the incident.
func TestIndicatorBurnAlertInPlatformReport(t *testing.T) {
	if a := indicatorAlert(t, detectHarness(t)); a["firing"] != false {
		t.Fatalf("nothing injected: %v", a)
	}

	h := detectHarness(t)
	res := h.do(http.MethodPost, "/api/scenarios/BURN/inject", "sre-demo", "inject-burn", "{}")
	if res.status != http.StatusCreated {
		t.Fatalf("inject: %d %v", res.status, res.body)
	}
	id := res.body["incident"].(map[string]any)["id"].(string)
	a := indicatorAlert(t, h)
	if a["firing"] != true || !strings.Contains(a["reason"].(string), id) {
		t.Fatalf("a burning incident must fire indicator_burn naming it: %v", a)
	}
}
