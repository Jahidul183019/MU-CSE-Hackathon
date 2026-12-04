package httpapi

// Owner: M1 (Backend & Platform). Incident lifecycle routes (statement Section 11).

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/lifecycle"
	"chabagan/internal/core/ports"
)

func (s *server) mountIncidents(api chi.Router) {
	api.Get("/incidents", s.listIncidents)
	api.Get("/incidents/{id}", s.getIncident)
	api.Get("/incidents/{id}/history", s.incidentHistory)
	api.Get("/history/{entity}", s.entityHistory)
	api.Get("/lifecycle", s.lifecycleRules)

	m := s.mutating(api)
	m.Post("/incidents", s.declareIncident)
	m.Patch("/incidents/{id}", s.patchIncident)
	m.Post("/incidents/{id}/transitions", s.transitionIncident)
	m.Post("/incidents/{id}/verification", s.recordVerification)
	m.Post("/incidents/{id}/closure", s.closeIncident)
	m.Post("/incidents/{id}/reopen", s.reopenIncident)

	// In the contract and being built (M1, checkpoint 2): plans, approvals, actions, takeover, revisions.
	m.Post("/incidents/{id}/plans", s.proposeFixturePlan)
	m.Post("/incidents/{id}/approvals", s.reviewFixturePlan)
	m.Post("/incidents/{id}/actions", s.applyFixtureRollback)
	m.Post("/incidents/{id}/takeover", s.ownership(false))
	m.Post("/incidents/{id}/release", s.ownership(true))
	api.Get("/revisions", s.revisions)
	api.Get("/incidents/{id}/plan", s.incidentPlan)
	api.Get("/incidents/{id}/actions", s.incidentActions)
	api.Get("/incidents/{id}/blast-radius", s.incidentBlast)
	api.Get("/evidence/{id}", s.evidenceRecord)
}

// ---- reads ----

func (s *server) listIncidents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := ports.IncidentFilter{
		Status:   domain.Status(strings.ToUpper(q.Get("status"))),
		Severity: domain.Severity(strings.ToUpper(q.Get("severity"))),
		Service:  q.Get("service"),
		// Concurrency-lab incidents are hidden unless asked for (?drill=<run> or ?include_drill=true).
		Drill:        q.Get("drill"),
		IncludeDrill: q.Get("include_drill") == "true",
	}
	var err error
	if f.Limit, err = intParam(q.Get("limit"), "limit"); err != nil {
		s.fail(w, r, err)
		return
	}
	cursor, err := intParam(q.Get("cursor"), "cursor")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f.Cursor = int64(cursor)
	page, err := s.Incidents.List(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeCached(w, r, page)
}

func (s *server) getIncident(w http.ResponseWriter, r *http.Request) {
	view, err := s.Incidents.Get(r.Context(), incidentID(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeCached(w, r, view)
}

func (s *server) incidentHistory(w http.ResponseWriter, r *http.Request) {
	items, err := s.Incidents.History(r.Context(), ports.HistoryFilter{IncidentID: incidentID(r)})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeCached(w, r, map[string]any{"items": items})
}

func (s *server) entityHistory(w http.ResponseWriter, r *http.Request) {
	entity := chi.URLParam(r, "entity")
	f := ports.HistoryFilter{EntityID: entity}
	if strings.HasPrefix(entity, "INC-") {
		f = ports.HistoryFilter{IncidentID: domain.IncidentID(entity)}
	}
	items, err := s.Incidents.History(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeCached(w, r, map[string]any{"items": items})
}

// lifecycleRules publishes the state machine so the UI and the docs never drift from the code.
func (s *server) lifecycleRules(w http.ResponseWriter, r *http.Request) {
	type rule struct {
		From        domain.Status    `json:"from"`
		To          domain.Status    `json:"to"`
		Event       domain.EventType `json:"event"`
		NeedsReason bool             `json:"needs_reason"`
		HumanOnly   bool             `json:"human_only"`
		Via         string           `json:"via,omitempty"`
	}
	out := []rule{}
	for _, ru := range lifecycle.Rules() {
		out = append(out, rule{ru.From, ru.To, ru.Event, ru.NeedsReason, ru.HumanOnly, ru.Via})
	}
	writeCached(w, r, map[string]any{"statuses": domain.AllStatuses, "rules": out})
}

// ---- writes ----

type declareRequest struct {
	Title      string            `json:"title"`
	Service    string            `json:"service"`
	Route      string            `json:"route"`
	Severity   string            `json:"severity"`
	Reason     string            `json:"reason"`
	Source     string            `json:"source"`
	ScenarioID string            `json:"scenario_id"`
	Summary    string            `json:"summary"`
	Labels     map[string]string `json:"labels"`
}

func (s *server) declareIncident(w http.ResponseWriter, r *http.Request) {
	var req declareRequest
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	source := domain.IncidentSource(req.Source)
	if source == domain.SourceSeed {
		s.fail(w, r, domain.ErrValidation("source", "seed is reserved for the demo seed tool"))
		return
	}
	inc, err := s.Incidents.Declare(r.Context(), ports.DeclareIncident{
		Title: req.Title, Service: req.Service, Route: req.Route, Severity: domain.Severity(strings.ToUpper(req.Severity)),
		Reason: req.Reason, Source: source, ScenarioID: req.ScenarioID, Summary: req.Summary, Labels: req.Labels,
		Actor: actorFrom(r.Context()),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/incidents/"+string(inc.ID))
	writeJSON(w, http.StatusCreated, map[string]any{"incident": inc})
}

type patchRequest struct {
	Severity        string `json:"severity"`
	Status          string `json:"status"`
	Reason          string `json:"reason"`
	ExpectedVersion *int   `json:"expected_version"`
}

// patchIncident changes severity with a reason, or moves an incident back to review
// (statement Section 11). Exactly one of severity or status is allowed.
func (s *server) patchIncident(w http.ResponseWriter, r *http.Request) {
	var req patchRequest
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	version, err := expectedVersion(r, req.ExpectedVersion)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	actor := actorFrom(r.Context())
	var inc domain.Incident
	switch {
	case req.Severity != "" && req.Status != "":
		err = domain.ErrValidation("severity", "send either severity or status, not both")
	case req.Severity != "":
		inc, err = s.Incidents.ChangeSeverity(r.Context(), ports.ChangeSeverity{IncidentID: incidentID(r),
			Severity: domain.Severity(strings.ToUpper(req.Severity)), Reason: req.Reason, ExpectedVersion: version, Actor: actor})
	case strings.EqualFold(req.Status, string(domain.StatusNeedsReview)):
		inc, err = s.Incidents.Transition(r.Context(), ports.TransitionIncident{IncidentID: incidentID(r),
			To: domain.StatusNeedsReview, Reason: req.Reason, ExpectedVersion: version, Actor: actor})
	case req.Status != "":
		err = domain.ErrValidation("status", "PATCH can only move an incident back to NEEDS_REVIEW; use POST /transitions for other moves")
	default:
		err = domain.ErrValidation("severity", "send severity (with reason) or status NEEDS_REVIEW (with reason)")
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incident": inc})
}

type transitionRequest struct {
	To              string `json:"to"`
	Reason          string `json:"reason"`
	ExpectedVersion *int   `json:"expected_version"`
}

func (s *server) transitionIncident(w http.ResponseWriter, r *http.Request) {
	var req transitionRequest
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if strings.TrimSpace(req.To) == "" {
		s.fail(w, r, domain.ErrValidation("to", "is required"))
		return
	}
	version, err := expectedVersion(r, req.ExpectedVersion)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	inc, err := s.Incidents.Transition(r.Context(), ports.TransitionIncident{
		IncidentID: incidentID(r), To: domain.Status(strings.ToUpper(req.To)), Reason: req.Reason,
		ExpectedVersion: version, Actor: actorFrom(r.Context()),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incident": inc})
}

type verificationRequest struct {
	Recovered       *bool    `json:"recovered"`
	CauseRemoved    bool     `json:"cause_removed"`
	SymptomResolved bool     `json:"symptom_resolved"`
	Reason          string   `json:"reason"`
	SLIAfter        *float64 `json:"sli_after"`
	ExpectedVersion *int     `json:"expected_version"`
}

func (s *server) recordVerification(w http.ResponseWriter, r *http.Request) {
	var req verificationRequest
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if s.detectedIncident(r) {
		s.verifyMeasured(w, r, req) // measured by the server; a client value is never trusted
		return
	}
	if req.Recovered == nil {
		s.fail(w, r, domain.ErrValidation("recovered", "is required (true or false)"))
		return
	}
	version, err := expectedVersion(r, req.ExpectedVersion)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	inc, ver, err := s.Incidents.RecordVerification(r.Context(), ports.RecordVerification{
		IncidentID: incidentID(r), Recovered: *req.Recovered, CauseRemoved: req.CauseRemoved,
		SymptomResolved: req.SymptomResolved, Reason: req.Reason, SLIAfter: req.SLIAfter,
		ExpectedVersion: version, Actor: actorFrom(r.Context()),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"incident": inc, "verification": ver})
}

type closureRequest struct {
	RecoveryNote           string  `json:"recovery_note"`
	BudgetConsumedFailures int64   `json:"budget_consumed_failures"`
	BudgetConsumedPercent  float64 `json:"budget_consumed_percent"`
	ExpectedVersion        *int    `json:"expected_version"`
}

func (s *server) closeIncident(w http.ResponseWriter, r *http.Request) {
	var req closureRequest
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	version, err := expectedVersion(r, req.ExpectedVersion)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if req.BudgetConsumedFailures == 0 && req.BudgetConsumedPercent == 0 && s.Workflow.Service != nil {
		if f, pct, ok := s.Workflow.Service.Budget(r.Context(), incidentID(r)); ok {
			req.BudgetConsumedFailures, req.BudgetConsumedPercent = f, pct // computed from the indicator
		}
	}
	inc, closure, err := s.Incidents.Close(r.Context(), ports.CloseIncident{
		IncidentID: incidentID(r), RecoveryNote: req.RecoveryNote, BudgetConsumedFailures: req.BudgetConsumedFailures,
		BudgetConsumedPercent: req.BudgetConsumedPercent, ExpectedVersion: version, Actor: actorFrom(r.Context()),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"incident": inc, "closure": closure})
}

type reopenRequest struct {
	Reason          string `json:"reason"`
	ExpectedVersion *int   `json:"expected_version"`
}

func (s *server) reopenIncident(w http.ResponseWriter, r *http.Request) {
	var req reopenRequest
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	version, err := expectedVersion(r, req.ExpectedVersion)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	inc, err := s.Incidents.Reopen(r.Context(), ports.ReopenIncident{
		IncidentID: incidentID(r), Reason: req.Reason, ExpectedVersion: version, Actor: actorFrom(r.Context()),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incident": inc})
}

// ---- helpers ----

func incidentID(r *http.Request) domain.IncidentID { return domain.IncidentID(chi.URLParam(r, "id")) }

// expectedVersion reads optimistic-lock input from the body or an If-Match header.
func expectedVersion(r *http.Request, fromBody *int) (*int, error) {
	if fromBody != nil {
		return fromBody, nil
	}
	h := strings.Trim(strings.TrimPrefix(strings.TrimSpace(r.Header.Get("If-Match")), "W/"), `"`)
	if h == "" {
		return nil, nil
	}
	v, err := strconv.Atoi(h)
	if err != nil || v < 1 {
		return nil, domain.ErrValidation("If-Match", "must be the incident version number, e.g. \"3\"")
	}
	return &v, nil
}

func intParam(v, name string) (int, error) {
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, domain.ErrValidation(name, "must be a non-negative integer")
	}
	return n, nil
}
