package httpapi

// Part II (statement §18, §21): R8 Observe on 72 h counters, R9/R10 correlation and
// attribution on scenarios I-Q and the variants, and SLO export (OpenSLO, Prometheus
// rules). Handlers are thin: parse, call core/advanced, respond.

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/adapters/telemetry/ingest"
	"chabagan/internal/core/advanced"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// AdvancedSource gives the loaded Part II scenarios (otlpfixture adapter today).
type AdvancedSource interface {
	IDs() []string
	Get(id string) (*advanced.Scenario, bool)
}

// AdvancedDeps holds the Part II evaluator's inputs.
type AdvancedDeps struct {
	Scenarios AdvancedSource
	LoadErr   error
	// Live is the ingest source: pushed datasets analysed as "live:<id>" (routes_ingest.go).
	Live *ingest.Source
	// OTLPToken enables the R7 OTLP/HTTP receiver for a real Collector (routes_otlp.go); empty = off.
	OTLPToken string
	// Git is where R11 revert PRs are opened (simulated gitpr adapter).
	Git ports.GitHost
	// FailingGit returns a host that fails once at the named step (demo of compensation).
	FailingGit func(step string) ports.GitHost

	mu    sync.Mutex
	cache map[string]advanced.Analysis // scenario|slo version -> analysis (inputs are immutable)
}

func (s *server) mountAdvanced(api chi.Router) {
	api.Get("/advanced/scenarios", s.listAdvanced)
	api.Get("/advanced/scenarios/{id}", s.getAdvanced)
	api.Get("/advanced/scenarios/{id}/query", s.queryEvidence) // routes_query.go (R9, §19 ports)
	api.Get("/slo/{service}/export", s.exportSLO)
	api.Group(func(m chi.Router) {
		m = s.mutating(m)
		m.Post("/advanced/scenarios/{id}/inject", s.injectAdvanced)
		m.Post("/advanced/scenarios/{id}/revert-pr", s.revertPR) // routes_revert.go (R11)
	})
}

func (s *server) advancedReady(w http.ResponseWriter, r *http.Request) bool {
	if s.Advanced == nil || s.Advanced.Scenarios == nil {
		msg := "advanced fixtures are not loaded"
		if s.Advanced != nil && s.Advanced.LoadErr != nil {
			msg += ": " + s.Advanced.LoadErr.Error()
		}
		s.fail(w, r, &domain.Error{Code: domain.CodeStoreUnavailable, Message: msg, Detail: "set ADVANCED_FIXTURES_DIR to fixtures/advanced"})
		return false
	}
	return true
}

func (s *server) advancedSLO(r *http.Request, service string) detect.SloConfig {
	if s.Detect.SLO != nil {
		if cfg, ok, err := s.Detect.SLO.Get(r.Context(), service); err == nil && ok {
			return cfg
		}
	}
	return detect.DefaultConfig(service)
}

// scenario resolves a seed scenario, a variant or a live dataset ("live:<id>").
func (s *server) scenario(r *http.Request, id string) (*advanced.Scenario, int, error) {
	if strings.HasPrefix(id, ingest.Prefix) {
		if s.Advanced.Live == nil {
			return nil, 0, domain.ErrNotFound("advanced scenario", id)
		}
		sc, _, err := s.Advanced.Live.Load(r.Context(), strings.TrimPrefix(id, ingest.Prefix))
		if err != nil {
			if _, ok := domain.AsError(err); ok {
				return nil, 0, err
			}
			return nil, 0, &domain.Error{Code: domain.CodeValidation, Message: "dataset " + id + " cannot be assembled", Detail: err.Error()}
		}
		if sc.Points == 0 || len(sc.Series) == 0 {
			// Never report "healthy" from no data: without counters there is no SLI.
			return nil, 0, &domain.Error{Code: domain.CodeValidation, Message: "dataset " + id + " has no metric samples yet",
				Detail: "push metrics (POST .../metrics) before analysing; traces, logs and changes alone carry no SLI", Context: map[string]any{"field": "metrics"}}
		}
		return sc, s.Advanced.Live.Version(id), nil
	}
	sc, ok := s.Advanced.Scenarios.Get(id)
	if !ok {
		return nil, 0, domain.ErrNotFound("advanced scenario", id)
	}
	return sc, 0, nil
}

// sliService is the service whose SLO an evaluation measures: the dataset's own service for
// live:<id>, the statement's edge service for the seed scenarios.
func (s *server) sliService(r *http.Request, id string) string {
	if strings.HasPrefix(id, ingest.Prefix) && s.Advanced.Live != nil {
		d, ok, err := s.Advanced.Live.Store.Dataset(r.Context(), strings.TrimPrefix(id, ingest.Prefix))
		if err == nil && ok && d.Service != "" {
			return d.Service
		}
	}
	return DefaultService
}

func (s *server) analysis(r *http.Request, id string) (advanced.Analysis, error) {
	sc, version, err := s.scenario(r, id)
	if err != nil {
		return advanced.Analysis{}, err
	}
	svc := s.sliService(r, id)
	if strings.HasPrefix(id, ingest.Prefix) && !sc.HasSLI(svc) {
		return advanced.Analysis{}, &domain.Error{Code: domain.CodeValidation, Message: "dataset " + id + " has no SLI series for " + svc,
			Detail:  "push istio_requests_total reported by " + svc + "'s own sidecar (reporter=destination, destination_service=" + svc + "), or create the dataset with the service the data is about",
			Context: map[string]any{"field": "service"}}
	}
	slo := s.advancedSLO(r, svc)
	key := fmt.Sprintf("%s|%s|v%d|%d|%v", id, svc, version, slo.Version, slo.Objective)
	s.Advanced.mu.Lock()
	defer s.Advanced.mu.Unlock()
	if s.Advanced.cache == nil {
		s.Advanced.cache = map[string]advanced.Analysis{}
	}
	if a, ok := s.Advanced.cache[key]; ok {
		return a, nil
	}
	if len(s.Advanced.cache) >= maxCachedAnalyses {
		s.Advanced.cache = map[string]advanced.Analysis{} // bounded: a cheap refill beats unbounded growth
	}
	a := advanced.Analyze(sc, advanced.DefaultConfig(slo))
	s.Advanced.cache[key] = a
	return a, nil
}

type advancedItem struct {
	advanced.Summary
	Verdict   string `json:"verdict"`
	Mechanism string `json:"mechanism"`
	Severity  string `json:"severity"`
	Headline  string `json:"headline"`
}

const (
	maxListedLive     = 20  // newest live datasets in the scenario list
	maxCachedAnalyses = 256 // analyses kept per API instance
)

func (s *server) listAdvanced(w http.ResponseWriter, r *http.Request) {
	if !s.advancedReady(w, r) {
		return
	}
	items := []advancedItem{}
	ids := s.Advanced.Scenarios.IDs()
	liveTotal := 0
	if s.Advanced.Live != nil {
		// Only the newest live datasets: listing must not assemble every upload ever made
		// (each is megabytes of batches). All of them stay on GET /api/ingest/datasets.
		ds, _ := s.Advanced.Live.Store.Datasets(r.Context())
		liveTotal = len(ds)
		sort.SliceStable(ds, func(i, j int) bool { return ds[i].CreatedAt.After(ds[j].CreatedAt) })
		for i, d := range ds {
			if i == maxListedLive {
				break
			}
			ids = append(ids, ingest.Prefix+d.ID)
		}
	}
	for _, id := range ids {
		a, err := s.analysis(r, id)
		if err != nil {
			continue // a live dataset still being filled is listed only once it assembles
		}
		items = append(items, advancedItem{Summary: a.Scenario, Verdict: a.Verdict, Mechanism: a.Mechanism, Severity: a.Severity, Headline: a.Summary})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "label": "measured on fixtures/advanced; ground truth is withheld by the organisers",
		"live_datasets": liveTotal, "live_listed": min(liveTotal, maxListedLive)})
}

// getAdvanced returns the full evaluation. ?view=observation|attribution trims it.
func (s *server) getAdvanced(w http.ResponseWriter, r *http.Request) {
	if !s.advancedReady(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	a, err := s.analysis(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("ai") == "true" {
		sc, _, _ := s.scenario(r, id)
		writeJSON(w, http.StatusOK, map[string]any{"analysis": a, "ai": s.aiReading(r, sc, a)})
		return
	}
	switch r.URL.Query().Get("view") {
	case "observation":
		writeJSON(w, http.StatusOK, a.Observation)
	case "attribution":
		writeJSON(w, http.StatusOK, map[string]any{"verdict": a.Verdict, "summary": a.Summary, "mechanism": a.Mechanism,
			"classes": a.Classes, "candidates": a.Candidates, "ruled_out": a.RuledOut, "sources_searched": a.Sources,
			"gaps": a.Gaps, "discriminator": a.Discriminator, "question": a.Question, "evidence_ids": a.Evidence})
	case "", "full":
		writeJSON(w, http.StatusOK, a)
	default:
		s.fail(w, r, domain.ErrValidation("view", "full, observation or attribution"))
	}
}

// openIncidentFor finds a not-yet-resolved incident declared from this scenario and version.
func (s *server) openIncidentFor(r *http.Request, id, version string) (domain.Incident, bool) {
	page, err := s.Incidents.List(r.Context(), ports.IncidentFilter{Limit: 200})
	if err != nil {
		return domain.Incident{}, false
	}
	for _, inc := range page.Items {
		if inc.ScenarioID == id && !inc.Status.Terminal() && inc.Labels["dataset_version"] == version {
			return inc, true
		}
	}
	return domain.Incident{}, false
}

// injectAdvanced declares an incident when the evaluation finds a measured problem and
// records the evaluation in the append-only history. Loading is not detecting: a
// scenario with nothing burning declares nothing.
func (s *server) injectAdvanced(w http.ResponseWriter, r *http.Request) {
	if !s.advancedReady(w, r) {
		return
	}
	actor := actorFrom(r.Context())
	if err := domain.Authorize(actor, domain.PermScenarioInject); err != nil {
		s.fail(w, r, err)
		return
	}
	id := chi.URLParam(r, "id")
	a, err := s.analysis(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := map[string]any{"scenario": id, "verdict": a.Verdict, "summary": a.Summary, "severity": a.Severity}
	if a.Verdict == advanced.VerdictNoActiveBurn && a.Severity == "SEV-3" {
		out["incident"] = nil
		out["reason"] = "nothing user-visible is burning; no incident declared"
		writeJSON(w, http.StatusOK, out)
		return
	}
	if s.Incidents == nil {
		s.fail(w, r, errors.New("incident store unavailable"))
		return
	}
	sev := domain.Severity(a.Severity)
	if a.Verdict == advanced.VerdictInsufficient {
		sev = domain.SeverityUnattributed
	}
	labels := map[string]string{"scenario": id, "verdict": a.Verdict, "mechanism": a.Mechanism, "part": "II"}
	if strings.HasPrefix(id, ingest.Prefix) && s.Advanced.Live != nil {
		// One incident per live dataset version: a second inject (new key) of the same data
		// answers the open incident instead of declaring a duplicate.
		labels["dataset_version"] = fmt.Sprint(s.Advanced.Live.Version(id))
		if open, ok := s.openIncidentFor(r, id, labels["dataset_version"]); ok {
			out["incident"] = open
			out["reason"] = "an open incident already covers this dataset version; push new data to re-evaluate"
			writeJSON(w, http.StatusOK, out)
			return
		}
	}
	service := a.Observation.Service
	if service == "" {
		service = DefaultService
	}
	title := fmt.Sprintf("%s: %s", strings.TrimPrefix(id, "variant:"), a.Scenario.Title)
	inc, err := s.Incidents.Declare(r.Context(), ports.DeclareIncident{Title: title, Service: service, Severity: sev,
		Reason: a.SeverityReason, Source: domain.SourceDetector, ScenarioID: id, Summary: a.Summary,
		Labels: labels, Actor: actor})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.Incidents.RecordDecision(r.Context(), ports.RecordDecision{IncidentID: inc.ID, Event: domain.EventIndicatorComputed,
		Entity: domain.EntityIncident, EntityID: string(inc.ID), Actor: actor,
		Note: fmt.Sprintf("R8 on 72h counters: availability pages=%v, latency pages=%v; %d no-data gap(s), %d counter reset(s) handled",
			a.Observation.Availability.Pages, a.Observation.Latency.Pages, len(a.Observation.NoData), len(a.Observation.Resets)),
		Data: map[string]any{"availability": a.Observation.Availability, "latency": a.Observation.Latency, "merchants": a.Observation.Merchants,
			"no_data": a.Observation.NoData, "methods": a.Observation.Methods}})
	sc, _, _ := s.scenario(r, id)
	ai := s.aiReading(r, sc, a)
	out["ai"] = ai
	ev := domain.EventCauseDeclined
	if a.Verdict == advanced.VerdictAttributed || a.Verdict == advanced.VerdictMetastable {
		ev = domain.EventCauseAttributed
	}
	_, _ = s.Incidents.RecordDecision(r.Context(), ports.RecordDecision{IncidentID: inc.ID, Event: ev, Entity: domain.EntityAttribution,
		EntityID: "advanced:" + id, Actor: domain.SystemActor("attribution"), Note: "Proposed for human review: " + a.Summary,
		Data: map[string]any{"verdict": a.Verdict, "mechanism": a.Mechanism, "candidates": a.Candidates, "ruled_out": a.RuledOut,
			"sources_searched": a.Sources, "gaps": a.Gaps, "evidence_ids": a.Evidence, "recommendation": a.Recommendation, "grouping": a.Grouping,
			"ai_agreement": ai.Agreement, "ai_reason": ai.Reason}})
	out["incident"] = inc
	writeJSON(w, http.StatusCreated, out)
}

// exportSLO writes the saved SLO as OpenSLO (default) or Prometheus recording and
// alerting rules (?format=prometheus), so the objective lives outside this platform too.
func (s *server) exportSLO(w http.ResponseWriter, r *http.Request) {
	svc := chi.URLParam(r, "service")
	if !serviceName.MatchString(svc) {
		// The name is written into the YAML: accept only a DNS-style service name.
		s.fail(w, r, domain.ErrValidation("service", "lowercase letters, digits, '.' and '-', up to 63 characters"))
		return
	}
	cfg := s.advancedSLO(r, svc)
	switch r.URL.Query().Get("format") {
	case "", "openslo":
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write([]byte(advanced.OpenSLO(cfg))) //nolint:gosec // G705: service validated above; YAML served with nosniff
	case "prometheus":
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write([]byte(advanced.PrometheusRules(cfg))) //nolint:gosec // G705: service validated above; YAML served with nosniff
	default:
		s.fail(w, r, domain.ErrValidation("format", "openslo or prometheus"))
	}
}
