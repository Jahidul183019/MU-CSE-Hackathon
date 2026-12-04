package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"chabagan/internal/adapters/clock"
	"chabagan/internal/adapters/reasoning/rules"
	"chabagan/internal/adapters/remediation/simcluster"
	"chabagan/internal/adapters/store/memory"
	"chabagan/internal/adapters/telemetry/fixture"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/evidence"
	"chabagan/internal/core/incident"
	"chabagan/internal/core/ports"
	"chabagan/internal/core/workflow"
	"chabagan/internal/platform/config"
	"chabagan/internal/platform/idempotency"
	"chabagan/internal/platform/obs"
)

type harness struct {
	t      *testing.T
	srv    *httptest.Server
	tokens map[string]string
}

func newHarness(t *testing.T, opts ...func(*Deps)) *harness {
	t.Helper()
	st := memory.New()
	svc := incident.NewService(st, clock.NewFixed(time.Date(2026, 12, 3, 20, 5, 0, 0, time.UTC)))
	auth := NewAuth("test-secret-0123456789", time.Hour, []config.DemoUser{
		{ID: "sre-demo", Name: "Rahim", Role: domain.RoleSRE},
		{ID: "platform-demo", Name: "Farhana", Role: domain.RolePlatformEngineer},
		{ID: "auto-agent", Name: "Sardar", Role: domain.RoleAgent},
	})
	deps := Deps{
		Incidents: svc, Idempotency: idempotency.NewMemory(), Auth: auth, Metrics: obs.NewMetrics("test"),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Instance: "api-test", Version: "test",
		Limits: Limits{MaxBodyBytes: 1 << 20, HandlerTimeout: 5 * time.Second, MutatingPerSecond: 1000, Burst: 1000,
			IdemWait: 200 * time.Millisecond, IdemStale: time.Minute},
	}
	for _, o := range opts {
		o(&deps)
	}
	if deps.Agent.FixtureControl == nil {
		deps.Agent.FixtureControl = st
	}
	if deps.Detect.Scenarios != nil && deps.Workflow.Service == nil {
		var source evidence.Source = noEvidence{}
		var seed int64
		if set, ok := deps.Detect.Scenarios.(*fixture.Set); ok {
			source, seed = set, set.Seed
		}
		wf := &workflow.Workflow{Incidents: svc, Evidence: source, Scenarios: deps.Detect.Scenarios, SLO: deps.Detect.SLO, Control: st,
			Remediation: simcluster.New(simcluster.NewMemoryKV(), "simcluster"), Seed: seed,
			Calibrator: &agent.Analyzer{Fallbacks: []ports.Reasoning{rules.New()}}}
		if deps.Agent.Logs != nil {
			wf.Logs = deps.Agent.Logs
		}
		deps.Workflow = WorkflowDeps{Service: wf, Remediation: "simcluster"}
	}
	h := NewRouter(deps)
	hs := &harness{t: t, srv: httptest.NewServer(h), tokens: map[string]string{}}
	t.Cleanup(hs.srv.Close)
	for _, u := range []string{"sre-demo", "platform-demo", "auto-agent"} {
		tok, _, _, err := auth.Issue(u)
		if err != nil {
			t.Fatal(err)
		}
		hs.tokens[u] = tok
	}
	return hs
}

type resp struct {
	status int
	header http.Header
	body   map[string]any
}

func (h *harness) do(method, path, user, key, body string) resp {
	h.t.Helper()
	req, _ := http.NewRequest(method, h.srv.URL+path, strings.NewReader(body))
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+h.tokens[user])
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	out := resp{status: res.StatusCode, header: res.Header}
	raw, _ := io.ReadAll(res.Body)
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func (h *harness) declare() string {
	h.t.Helper()
	r := h.do("POST", "/api/incidents", "auto-agent", "", `{"title":"payments-api 5xx burn","service":"payments-api","severity":"SEV-1","reason":"tier 1 burn","source":"detector"}`)
	if r.status != http.StatusCreated {
		h.t.Fatalf("declare: %d %v", r.status, r.body)
	}
	return r.body["incident"].(map[string]any)["id"].(string)
}

func TestCORSAllowsConfiguredFrontendOrigin(t *testing.T) {
	const origin = "https://cha-bagan-ops-ai-teal.vercel.app"
	h := newHarness(t, func(d *Deps) { d.CORSOrigins = []string{origin} })
	req, err := http.NewRequest(http.MethodOptions, h.srv.URL+"/api/incidents", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	req.Header.Set("Access-Control-Request-Headers", "authorization,content-type,idempotency-key")

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent ||
		res.Header.Get("Access-Control-Allow-Origin") != origin ||
		!strings.Contains(res.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("unexpected CORS preflight: status=%d headers=%v", res.StatusCode, res.Header)
	}
}

func TestCORSDoesNotAllowOtherOrigins(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.CORSOrigins = []string{"https://cha-bagan-ops-ai-teal.vercel.app"} })
	req, err := http.NewRequest(http.MethodOptions, h.srv.URL+"/api/incidents", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "https://attacker.example")

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("unexpectedly allowed origin: %q", res.Header.Get("Access-Control-Allow-Origin"))
	}
}

func historyTypes(h *harness, id string) []string {
	r := h.do("GET", "/api/incidents/"+id+"/history", "", "", "")
	var out []string
	for _, it := range r.body["items"].([]any) {
		out = append(out, it.(map[string]any)["event_type"].(string))
	}
	return out
}

func TestErrorBodyShapeAndInvalidTransition(t *testing.T) {
	h := newHarness(t)
	id := h.declare()
	r := h.do("POST", "/api/incidents/"+id+"/transitions", "sre-demo", "", `{"to":"EXECUTING"}`)
	if r.status != http.StatusConflict || r.body["error"] != "INVALID_TRANSITION" {
		t.Fatalf("want 409 INVALID_TRANSITION, got %d %v", r.status, r.body)
	}
	for _, f := range []string{"error", "message", "detail"} {
		if s, _ := r.body[f].(string); s == "" {
			t.Errorf("error body missing %q: %v", f, r.body)
		}
	}
	if r.body["context"].(map[string]any)["current_status"] != "DETECTED" {
		t.Errorf("409 must name the current status: %v", r.body)
	}
	if r.header.Get("X-Instance") != "api-test" {
		t.Errorf("X-Instance header missing")
	}
}

func TestSameKeyTwiceOneEffectTwoRecords(t *testing.T) {
	h := newHarness(t)
	id := h.declare()
	body := `{"to":"ATTRIBUTING"}`
	first := h.do("POST", "/api/incidents/"+id+"/transitions", "sre-demo", "k-attr-1", body)
	second := h.do("POST", "/api/incidents/"+id+"/transitions", "sre-demo", "k-attr-1", body)
	if first.status != 200 || second.status != 200 {
		t.Fatalf("statuses %d %d", first.status, second.status)
	}
	if second.body["replayed"] != true || second.header.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("second submission must be a replay: %v", second.body)
	}
	v := h.do("GET", "/api/incidents/"+id, "", "", "")
	if got := v.body["incident"].(map[string]any)["version"].(float64); got != 2 {
		t.Fatalf("one effect expected: version %v, want 2", got)
	}
	types := historyTypes(h, id)
	if types[len(types)-2] != "status_changed" || types[len(types)-1] != "request_replayed" {
		t.Fatalf("two records expected (change + replay), got %v", types)
	}
}

func TestSameKeyDifferentBodyIsRefused(t *testing.T) {
	h := newHarness(t)
	id := h.declare()
	h.do("POST", "/api/incidents/"+id+"/transitions", "sre-demo", "k-1", `{"to":"ATTRIBUTING"}`)
	r := h.do("POST", "/api/incidents/"+id+"/transitions", "sre-demo", "k-1", `{"to":"NEEDS_REVIEW","reason":"x"}`)
	if r.status != http.StatusUnprocessableEntity || r.body["error"] != "IDEMPOTENCY_KEY_REUSED" {
		t.Fatalf("got %d %v", r.status, r.body)
	}
}

func TestRefusedRequestReleasesKeyForLaterRetry(t *testing.T) {
	h := newHarness(t)
	id := h.declare()
	// The agent may not close; the key is released, not stored.
	r := h.do("POST", "/api/incidents/"+id+"/closure", "auto-agent", "close-1", `{"recovery_note":"ok"}`)
	if r.status != http.StatusForbidden {
		t.Fatalf("want 403, got %d %v", r.status, r.body)
	}
	held, _ := r.body["context"].(map[string]any)["held_by"].([]any)
	if len(held) == 0 {
		t.Fatalf("403 must say who holds the permission: %v", r.body)
	}
	// The same key and body from a permitted user is evaluated afresh (409, not a replayed 403).
	r = h.do("POST", "/api/incidents/"+id+"/closure", "platform-demo", "close-1", `{"recovery_note":"ok"}`)
	if r.status != http.StatusConflict || r.body["error"] != "INVALID_TRANSITION" {
		t.Fatalf("want fresh evaluation, got %d %v", r.status, r.body)
	}
}

func TestMutationNeedsSignIn(t *testing.T) {
	h := newHarness(t)
	r := h.do("POST", "/api/incidents", "", "", `{}`)
	if r.status != http.StatusUnauthorized || r.body["error"] != "UNAUTHENTICATED" {
		t.Fatalf("got %d %v", r.status, r.body)
	}
}

func TestValidationNamesTheField(t *testing.T) {
	h := newHarness(t)
	r := h.do("POST", "/api/incidents", "sre-demo", "", `{"title":"x","service":"payments-api","severity":"SEV-9","reason":"r"}`)
	if r.status != http.StatusUnprocessableEntity || r.body["context"].(map[string]any)["field"] != "severity" {
		t.Fatalf("got %d %v", r.status, r.body)
	}
	r = h.do("POST", "/api/incidents", "sre-demo", "", `{"title":"x","bogus":1}`)
	if r.status != http.StatusUnprocessableEntity || r.body["context"].(map[string]any)["field"] != "bogus" {
		t.Fatalf("unknown fields must be named, got %d %v", r.status, r.body)
	}
}

func TestUnknownIncidentIs404(t *testing.T) {
	h := newHarness(t)
	r := h.do("GET", "/api/incidents/INC-9999", "", "", "")
	if r.status != http.StatusNotFound || r.body["error"] != "NOT_FOUND" {
		t.Fatalf("got %d %v", r.status, r.body)
	}
}

func TestETagGivesNotModified(t *testing.T) {
	h := newHarness(t)
	id := h.declare()
	first, _ := http.Get(h.srv.URL + "/api/incidents/" + id)
	first.Body.Close()
	etag := first.Header.Get("ETag")
	req, _ := http.NewRequest("GET", h.srv.URL+"/api/incidents/"+id, nil)
	req.Header.Set("If-None-Match", etag)
	second, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	second.Body.Close()
	if etag == "" || second.StatusCode != http.StatusNotModified {
		t.Fatalf("etag=%q status=%d", etag, second.StatusCode)
	}
}

// noEvidence is an evidence source with no records (synthetic scenarios).
type noEvidence struct{}

func (noEvidence) Bundle(context.Context, string) (evidence.Bundle, bool) {
	return evidence.Bundle{}, false
}
func (noEvidence) AllChanges(context.Context) []domain.ChangeEvent { return nil }

func TestWorkflowEndpointsNeedTelemetry(t *testing.T) {
	h := newHarness(t)
	r := h.do("POST", "/api/twin/simulate", "sre-demo", "twin-1", `{"incident_id":"INC-1"}`)
	if r.status != http.StatusServiceUnavailable || r.body["error"] != "STORE_UNAVAILABLE" {
		t.Fatalf("got %d %v", r.status, r.body)
	}
}
