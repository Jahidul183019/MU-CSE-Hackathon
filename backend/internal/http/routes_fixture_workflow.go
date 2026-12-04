package httpapi

// Thin handlers for the incident chain: parse the request, call core/workflow, respond.
// Every decision (attribution, ladder plan, safety chain, approval, execution,
// verification) is made in the core; nothing here decides anything.

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
	"chabagan/internal/core/remediation"
	"chabagan/internal/core/workflow"
)

// AdapterSwitch is the swap-by-configuration control for the Reasoning port.
type AdapterSwitch interface {
	Active(ctx context.Context) string
	Options() []string
	Set(ctx context.Context, name, by string) error
}

// WorkflowDeps are the core application service and the adapter switch.
type WorkflowDeps struct {
	Service  *workflow.Workflow
	Adapters AdapterSwitch
	// Remediation names the active remediation adapter (simcluster | gitpr).
	Remediation string
}

type workflowRequest struct {
	Decision string            `json:"decision,omitempty"`
	Note     string            `json:"note,omitempty"`
	ActionID string            `json:"action_id,omitempty"`
	Object   string            `json:"object,omitempty"`
	Field    string            `json:"field,omitempty"`
	Sets     []remediation.Set `json:"sets,omitempty"`
	Version  int               `json:"expected_version"`
}

const fixtureApproved = domain.EventActionApproved

func (s *server) workflowReady(w http.ResponseWriter, r *http.Request) bool {
	if s.Workflow.Service == nil {
		s.fail(w, r, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "the incident workflow is unavailable",
			Detail: "fixture telemetry is not loaded"})
		return false
	}
	return true
}

func (s *server) readWorkflow(w http.ResponseWriter, r *http.Request) (workflowRequest, bool) {
	var req workflowRequest
	if !s.workflowReady(w, r) {
		return req, false
	}
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return req, false
	}
	return req, true
}

func (s *server) respondDecision(w http.ResponseWriter, r *http.Request, inc domain.Incident, data map[string]any, err error) {
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incident": inc, "decision": data})
}

func (s *server) fixtureHistory(w http.ResponseWriter, r *http.Request, id domain.IncidentID) ([]domain.HistoryEvent, bool) {
	events, err := s.Incidents.History(r.Context(), ports.HistoryFilter{IncidentID: id, Limit: 1000})
	if err != nil {
		s.fail(w, r, err)
	}
	return events, err == nil
}

// POST /scenarios/{id}/inject
func (s *server) injectScenario(w http.ResponseWriter, r *http.Request) {
	if !s.detectReady(w, r) || !s.workflowReady(w, r) {
		return
	}
	out, inc, err := s.Workflow.Service.Inject(r.Context(), actorFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if inc == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	w.Header().Set("Location", "/api/incidents/"+string(inc.ID))
	writeJSON(w, http.StatusCreated, out)
}

// POST /incidents/{id}/attribution  {decision: preview|confirmed|rejected|corrected}
func (s *server) reviewFixtureAttribution(w http.ResponseWriter, r *http.Request) {
	req, ok := s.readWorkflow(w, r)
	if !ok {
		return
	}
	inc, data, err := s.Workflow.Service.Attribute(r.Context(), workflow.AttributeCmd{IncidentID: incidentID(r), Version: req.Version,
		Decision: req.Decision, Note: req.Note, Object: req.Object, Field: req.Field, Actor: actorFrom(r.Context())})
	s.respondDecision(w, r, inc, data, err)
}

// POST /incidents/{id}/plans
func (s *server) proposeFixturePlan(w http.ResponseWriter, r *http.Request) {
	req, ok := s.readWorkflow(w, r)
	if !ok {
		return
	}
	inc, data, err := s.Workflow.Service.ProposePlan(r.Context(), workflow.PlanCmd{IncidentID: incidentID(r), Version: req.Version,
		Actor: actorFrom(r.Context())})
	s.respondDecision(w, r, inc, data, err)
}

// POST /incidents/{id}/approvals  {decision: approved|rejected|edited, action_id, sets?}
func (s *server) reviewFixturePlan(w http.ResponseWriter, r *http.Request) {
	req, ok := s.readWorkflow(w, r)
	if !ok {
		return
	}
	inc, data, err := s.Workflow.Service.DecidePlan(r.Context(), workflow.DecideCmd{IncidentID: incidentID(r), Version: req.Version,
		Decision: req.Decision, ActionID: req.ActionID, Note: req.Note, Sets: req.Sets, Actor: actorFrom(r.Context())})
	s.respondDecision(w, r, inc, data, err)
}

// POST /incidents/{id}/actions  (Idempotency-Key required)
func (s *server) applyFixtureRollback(w http.ResponseWriter, r *http.Request) {
	req, ok := s.readWorkflow(w, r)
	if !ok {
		return
	}
	inc, data, err := s.Workflow.Service.Execute(r.Context(), workflow.ExecuteCmd{IncidentID: incidentID(r), Version: req.Version,
		ActionID: req.ActionID, IdempotencyKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")), Actor: actorFrom(r.Context())})
	if err == nil && data["replayed"] == true {
		writeJSON(w, http.StatusOK, map[string]any{"incident": inc, "replayed": true, "decision": data["original"]})
		return
	}
	s.respondDecision(w, r, inc, data, err)
}

// detectedIncident reports whether the incident carries source telemetry the workflow
// can measure (a detector incident with a scenario).
func (s *server) detectedIncident(r *http.Request) bool {
	if s.Workflow.Service == nil {
		return false
	}
	view, err := s.Incidents.Get(r.Context(), incidentID(r))
	return err == nil && view.Incident.Source == domain.SourceDetector && view.Incident.ScenarioID != ""
}

// verifyMeasured records a server-measured verification. A client value is a note only.
func (s *server) verifyMeasured(w http.ResponseWriter, r *http.Request, req verificationRequest) {
	version := 0
	if req.ExpectedVersion != nil {
		version = *req.ExpectedVersion
	}
	inc, res, err := s.Workflow.Service.Verify(r.Context(), workflow.VerifyCmd{IncidentID: incidentID(r), Version: version,
		Note: req.Reason, Actor: actorFrom(r.Context())})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"incident": inc, "verification": res, "measured_by": "server"})
}

// GET /incidents/{id}/plan
func (s *server) incidentPlan(w http.ResponseWriter, r *http.Request) {
	if !s.workflowReady(w, r) {
		return
	}
	out, err := s.Workflow.Service.PlanView(r.Context(), incidentID(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /incidents/{id}/actions
func (s *server) incidentActions(w http.ResponseWriter, r *http.Request) {
	if !s.workflowReady(w, r) {
		return
	}
	events, err := s.Workflow.Service.Actions(r.Context(), incidentID(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incident_id": incidentID(r), "actions": events})
}

// GET /incidents/{id}/blast-radius
func (s *server) incidentBlast(w http.ResponseWriter, r *http.Request) {
	if !s.workflowReady(w, r) {
		return
	}
	o, err := s.Workflow.Service.BlastRadius(r.Context(), incidentID(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

// GET /incidents/{id}/review[?format=md]
func (s *server) incidentReview(w http.ResponseWriter, r *http.Request) {
	if !s.workflowReady(w, r) {
		return
	}
	rv, err := s.Workflow.Service.Review(r.Context(), incidentID(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("format") == "md" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(rv.Markdown))
		return
	}
	writeJSON(w, http.StatusOK, rv)
}

// GET /calibration
func (s *server) calibration(w http.ResponseWriter, r *http.Request) {
	if !s.workflowReady(w, r) {
		return
	}
	c, err := s.Workflow.Service.Calibrate(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// GET /evidence/{id}
func (s *server) evidenceRecord(w http.ResponseWriter, r *http.Request) {
	if !s.workflowReady(w, r) {
		return
	}
	recs, err := s.Workflow.Service.EvidenceRecords(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": chi.URLParam(r, "id"), "records": recs})
}

// GET /revisions?repository=&path=&object=
func (s *server) revisions(w http.ResponseWriter, r *http.Request) {
	if !s.workflowReady(w, r) {
		return
	}
	q := r.URL.Query()
	out := s.Workflow.Service.Revisions(r.Context(), workflow.RevisionFilter{Repository: q.Get("repository"), Path: q.Get("path"), Object: q.Get("object")})
	writeJSON(w, http.StatusOK, map[string]any{"revisions": out, "count": len(out)})
}

// POST /twin/simulate {incident_id, action_id?}
func (s *server) twinSimulate(w http.ResponseWriter, r *http.Request) {
	if !s.workflowReady(w, r) {
		return
	}
	var req struct {
		IncidentID string `json:"incident_id"`
		ActionID   string `json:"action_id,omitempty"`
	}
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.IncidentID == "" {
		s.fail(w, r, domain.ErrValidation("incident_id", "is required"))
		return
	}
	preds, err := s.Workflow.Service.Twin(r.Context(), domain.IncidentID(req.IncidentID), req.ActionID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incident_id": req.IncidentID, "label": "simulated", "predictions": preds})
}

// POST /incidents/{id}/takeover and /release
func (s *server) ownership(release bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Note    string `json:"note"`
			Version *int   `json:"expected_version"`
		}
		if err := decode(r, &req); err != nil {
			s.fail(w, r, err)
			return
		}
		inc, err := s.Incidents.SetOwnership(r.Context(), ports.SetOwnership{IncidentID: incidentID(r), Release: release, Note: req.Note,
			ExpectedVersion: req.Version, Actor: actorFrom(r.Context())})
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"incident": inc})
	}
}

// GET /adapters
func (s *server) listAdapters(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"remediation": map[string]any{"active": s.Workflow.Remediation, "options": []string{"simcluster", "gitpr"}}}
	if s.Workflow.Adapters != nil {
		out["reasoning"] = map[string]any{"active": s.Workflow.Adapters.Active(r.Context()), "options": s.Workflow.Adapters.Options()}
	}
	writeJSON(w, http.StatusOK, out)
}

// PUT /adapters/{port} {adapter}
func (s *server) putAdapter(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Adapter string `json:"adapter"`
	}
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	actor := actorFrom(r.Context())
	if !actor.IsHuman() {
		s.fail(w, r, &domain.Error{Code: domain.CodeForbidden, Message: "only a human may swap an adapter"})
		return
	}
	if err := domain.Authorize(actor, domain.PermKillSwitch); err != nil {
		s.fail(w, r, err)
		return
	}
	if chi.URLParam(r, "port") != "reasoning" || s.Workflow.Adapters == nil {
		s.fail(w, r, domain.ErrNotFound("adapter port", chi.URLParam(r, "port")))
		return
	}
	before := s.Workflow.Adapters.Active(r.Context())
	if err := s.Workflow.Adapters.Set(r.Context(), req.Adapter, actor.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	_, _ = s.Incidents.RecordDecision(r.Context(), ports.RecordDecision{Event: domain.EventConfigChanged, Entity: domain.EntityConfig,
		EntityID: "adapter.reasoning", Actor: actor, Note: "reasoning adapter " + before + " -> " + req.Adapter,
		Before: map[string]any{"adapter": before}, After: map[string]any{"adapter": req.Adapter}})
	writeJSON(w, http.StatusOK, map[string]any{"port": "reasoning", "active": req.Adapter, "previous": before})
}
