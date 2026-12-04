package httpapi

// Owner: M2 (Anomaly Detection & Data). R1: the user-visible SLI with the three
// exclusions, the error budget and the burn ladder, recomputed from stored fixture
// aggregates whenever the SLO configuration changes.
// Use s.mutating(api) for every POST/PUT/PATCH so auth, rate limit and idempotency apply.

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/adapters/telemetry/fixture"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// ScenarioSource gives the loaded fixture scenarios (fixture adapter today).
type ScenarioSource interface {
	All() []detect.Scenario
	Get(id string) (detect.Scenario, bool)
}

// DetectDeps holds M2's services (detection engine, SLO config, fixture ingest, twin).
type DetectDeps struct {
	Scenarios       ScenarioSource
	FixtureEvidence func(string) fixture.Evidence
	InjectionLogs   []agent.LogRecord
	PlanFaults      []agent.PlanFault
	SLO             detect.ConfigStore
	LoadErr         error // why the scenarios are unavailable, if they are
	Now             func() time.Time
}

// DefaultService is the edge-path service the SLO is defined on (statement §4).
const DefaultService = "payments-api"

func (s *server) mountDetect(api chi.Router) {
	api.Get("/services", s.listServices)
	api.Get("/slo", s.getSLO)
	api.Get("/slo/{service}", s.getSLO)
	api.Get("/observations", s.getObservations)
	api.Get("/scenarios", s.listScenarios)

	m := s.mutating(api)
	m.Put("/slo/{service}", s.putSLO)
	m.Post("/scenarios/{id}/inject", s.injectScenario)
	m.Post("/incidents/{id}/attribution", s.reviewFixtureAttribution)
	m.Post("/twin/simulate", s.notYet("POST /twin/simulate", "M2", "P1"))
}

func (s *server) detectReady(w http.ResponseWriter, r *http.Request) bool {
	d := s.Detect
	if d.Scenarios == nil || d.SLO == nil {
		detail := "the fixture scenarios are not loaded"
		if d.LoadErr != nil {
			detail = d.LoadErr.Error()
		}
		s.fail(w, r, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "detection data is unavailable", Detail: detail})
		return false
	}
	return true
}

func (s *server) now() time.Time {
	if s.Detect.Now != nil {
		return s.Detect.Now()
	}
	return time.Now()
}

// services is the service directory from the loaded scenarios.
func (s *server) services() map[string]detect.ServiceRef {
	out := map[string]detect.ServiceRef{}
	for _, sc := range s.Detect.Scenarios.All() {
		for _, svc := range sc.Services {
			out[svc.ID] = svc
		}
	}
	return out
}

func (s *server) listServices(w http.ResponseWriter, r *http.Request) {
	if !s.detectReady(w, r) {
		return
	}
	svcs := s.services()
	items := make([]detect.ServiceRef, 0, len(svcs))
	for _, v := range svcs {
		items = append(items, v)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// sloFor returns the stored config, or the default for a known service.
func (s *server) sloFor(r *http.Request, service string) (detect.SloConfig, error) {
	if _, ok := s.services()[service]; !ok {
		return detect.SloConfig{}, domain.ErrNotFound("service", service)
	}
	cfg, ok, err := s.Detect.SLO.Get(r.Context(), service)
	if err != nil {
		return cfg, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "could not read the SLO", Detail: err.Error()}
	}
	if !ok {
		cfg = detect.DefaultConfig(service)
	}
	return cfg, nil
}

func (s *server) getSLO(w http.ResponseWriter, r *http.Request) {
	if !s.detectReady(w, r) {
		return
	}
	service := chi.URLParam(r, "service")
	if service == "" {
		service = DefaultService
	}
	cfg, err := s.sloFor(r, service)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *server) putSLO(w http.ResponseWriter, r *http.Request) {
	actor := actorFrom(r.Context())
	if err := domain.Authorize(actor, domain.PermConfigEdit); err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.detectReady(w, r) {
		return
	}
	service := chi.URLParam(r, "service")
	current, err := s.sloFor(r, service)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var cfg detect.SloConfig
	if err := decode(r, &cfg); err != nil {
		s.fail(w, r, err)
		return
	}
	if cfg.Service == "" {
		cfg.Service = service
	}
	if cfg.Service != service {
		s.fail(w, r, domain.ErrValidation("service", "must match the URL ("+service+")"))
		return
	}
	if err := cfg.Validate(); err != nil {
		var fe *detect.FieldError
		if errors.As(err, &fe) {
			s.fail(w, r, domain.ErrValidation(fe.Field, fe.Reason))
			return
		}
		s.fail(w, r, err)
		return
	}
	expected := cfg.Version
	if expected == 0 {
		expected = current.Version
	}
	if expected != current.Version {
		s.fail(w, r, &domain.Error{Code: domain.CodeConcurrentUpdate,
			Message: fmt.Sprintf("the SLO for %s is at version %d, not %d", service, current.Version, expected),
			Detail:  "reload and apply your edit again", Context: map[string]any{"current_version": current.Version}})
		return
	}
	cfg.UpdatedBy = actor.ID
	saved, err := s.Detect.SLO.Put(r.Context(), cfg, expected)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Log.Info("slo updated", "service", service, "objective", saved.Objective, "version", saved.Version, "actor", actor.ID)
	writeJSON(w, http.StatusOK, saved)
}

type scenarioInfo struct {
	ID          string        `json:"id"`
	Title       string        `json:"title"`
	Reading     string        `json:"reading"`
	Corrections []string      `json:"corrections"`
	Window      detect.Window `json:"window"`
	RowCount    int           `json:"rowCount"`
}

func (s *server) listScenarios(w http.ResponseWriter, r *http.Request) {
	if !s.detectReady(w, r) {
		return
	}
	var items []scenarioInfo
	for _, sc := range s.Detect.Scenarios.All() {
		items = append(items, scenarioInfo{ID: sc.ID, Title: sc.Title, Reading: sc.Reading, Corrections: sc.Corrections,
			Window: sc.Window, RowCount: sc.RowCount})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type observationSummary struct {
	Scenario         string  `json:"scenario"`
	Title            string  `json:"title"`
	VisibleErrors    int     `json:"visibleErrors"`
	Visible          int     `json:"visible"`
	VisibleErrorRate float64 `json:"visibleErrorRate"`
	RawErrorRate     float64 `json:"rawErrorRate"`
	SingleWindowBurn float64 `json:"singleWindowBurn"`
	Pages            bool    `json:"pages"`
}

// getObservations: ?scenario=A gives the full indicator; without it, a summary per scenario.
func (s *server) getObservations(w http.ResponseWriter, r *http.Request) {
	if !s.detectReady(w, r) {
		return
	}
	service := r.URL.Query().Get("service")
	if service == "" {
		service = DefaultService
	}
	cfg, err := s.sloFor(r, service)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if id := strings.TrimSpace(r.URL.Query().Get("scenario")); id != "" {
		sc, ok := s.Detect.Scenarios.Get(id)
		if !ok {
			s.fail(w, r, domain.ErrNotFound("scenario", id))
			return
		}
		out := map[string]any{"indicator": detect.Compute(sc, cfg, s.now()),
			"routes": detect.RouteCounts(sc, cfg), "config": cfg}
		if s.Detect.FixtureEvidence != nil {
			evidence := s.Detect.FixtureEvidence(sc.ID)
			out["fixture_logs"] = evidence.Logs
			out["fixture_evidence"] = evidence
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	var items []observationSummary
	for _, sc := range s.Detect.Scenarios.All() {
		ind := detect.Compute(sc, cfg, s.now())
		items = append(items, observationSummary{Scenario: sc.ID, Title: sc.Title, VisibleErrors: ind.Requests.VisibleErrors,
			Visible: ind.Requests.Visible, VisibleErrorRate: ind.VisibleErrorRate, RawErrorRate: ind.RawErrorRate,
			SingleWindowBurn: ind.SingleWindowBurn, Pages: ind.Pages})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "config": cfg})
}

// injectScenario replays a scenario as an injected fault and runs detection on it.
// Loading is not detecting: a replay can declare a page or an evidenced scoped fault.
func (s *server) injectScenario(w http.ResponseWriter, r *http.Request) {
	actor := actorFrom(r.Context())
	if err := domain.Authorize(actor, domain.PermScenarioInject); err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.detectReady(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	sc, ok := s.Detect.Scenarios.Get(id)
	if !ok {
		s.fail(w, r, domain.ErrNotFound("scenario", id))
		return
	}
	cfg, err := s.sloFor(r, DefaultService)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ind := detect.Compute(sc, cfg, s.now())
	reason := fmt.Sprintf("user-visible error rate %.2f%% (%d/%d) = %.1fx burn; no tier fired on both windows",
		ind.VisibleErrorRate*100, ind.Requests.VisibleErrors, ind.Requests.Visible, ind.SingleWindowBurn)
	for _, t := range ind.Tiers {
		if t.Fires {
			reason = fmt.Sprintf("tier %d fired: %.1fx over %s and %.1fx over %s, threshold %.1fx (%d/%d user-visible failures)",
				t.Tier, t.Long.Burn, t.Long.Label, t.Short.Burn, t.Short.Label, t.Factor, ind.Requests.VisibleErrors, ind.Requests.Visible)
			break
		}
	}
	severity := domain.SeveritySEV1
	title := fmt.Sprintf("%s: %s error budget burning (%s)", sc.ID, cfg.Service, sc.Title)
	pod := ""
	if !ind.Pages && s.Detect.FixtureEvidence != nil && ind.Requests.VisibleErrors > 0 {
		pod = isolatedPod(s.Detect.FixtureEvidence(sc.ID), cfg.Service)
		if pod != "" {
			severity = domain.SeveritySEV2
			title = fmt.Sprintf("%s: one pod degraded (%s)", sc.ID, pod)
			reason = fmt.Sprintf("No page. Crash-loop evidence is confined to pod %s; %d of %d visible requests failed.", pod, ind.Requests.VisibleErrors, ind.Requests.Visible)
		}
	}
	out := map[string]any{"scenario": sc.ID, "indicator": ind, "routes": detect.RouteCounts(sc, cfg),
		"decision": map[string]any{"pages": ind.Pages, "reason": reason}}
	if !ind.Pages && pod == "" {
		writeJSON(w, http.StatusOK, out)
		return
	}
	inc, err := s.Incidents.Declare(r.Context(), ports.DeclareIncident{
		Title:   title,
		Service: cfg.Service, Severity: severity, Reason: reason, Source: domain.SourceDetector,
		ScenarioID: sc.ID, Summary: reason, Labels: map[string]string{"scenario": sc.ID, "slo_version": fmt.Sprint(cfg.Version)},
		Actor: actorFrom(r.Context()),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out["incident"] = inc
	w.Header().Set("Location", "/api/incidents/"+string(inc.ID))
	writeJSON(w, http.StatusCreated, out)
}
