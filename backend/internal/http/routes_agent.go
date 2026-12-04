package httpapi

// Owner: M3 (AI Integration & Security). M1 created this file at H2 so M3 never has
// to edit router.go. Replace each notYet handler with the real one, and add the
// services you need to AgentDeps (wire them in cmd/api/wire_agent.go).
// Use s.mutating(api) for every POST/PUT/PATCH so auth, rate limit and idempotency apply.

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
)

// AgentDeps holds M3's services (agent runner, reasoning adapters, calibration).
type AgentDeps struct {
	Logs           *agent.Analyzer       // AI job 1: log -> failure mode (nil = not wired)
	AIStatus       func() map[string]any // adapter mode, model, breaker; never the key
	Readiness      []ReadinessCheck      // reported in /readyz, never critical
	FixtureControl interface {
		FixtureActionsPaused(context.Context) (bool, error)
		SetFixtureActionsPaused(context.Context, bool, string) error
		FixtureAutonomy(context.Context) (int, error)
		SetFixtureAutonomy(context.Context, int, string) error
	}
}

func (s *server) mountAgent(api chi.Router) {
	api.Get("/ai/status", s.aiStatus)
	api.Get("/agent/kill-switch", s.fixtureKillSwitch)
	api.Get("/agent/autonomy", s.fixtureAutonomy)
	api.Get("/agent/runs/{incident}", s.fixtureTrajectory)
	api.Get("/calibration", s.calibration)
	api.Get("/adapters", s.listAdapters)
	api.Get("/incidents/{id}/review", s.incidentReview)

	m := s.mutating(api)
	m.Post("/ai/log-reading", s.aiLogReading)
	m.Post("/ai/guardrail-checks", s.checkFixtureGuardrails)
	m.Post("/agent/kill-switch", s.setFixtureKillSwitch)
	m.Put("/agent/autonomy", s.setFixtureAutonomy)
	m.Post("/agent/runs/{incident}", s.runFixtureAgent)
	m.Put("/adapters/{port}", s.putAdapter)
}

func (s *server) fixtureKillSwitch(w http.ResponseWriter, r *http.Request) {
	if s.Agent.FixtureControl == nil {
		s.fail(w, r, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "Remediation control is unavailable"})
		return
	}
	on, err := s.Agent.FixtureControl.FixtureActionsPaused(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"on": on})
}

func (s *server) setFixtureKillSwitch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On *bool `json:"on"`
	}
	if err := decode(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	if body.On == nil {
		s.fail(w, r, domain.ErrValidation("on", "is required"))
		return
	}
	actor := actorFrom(r.Context())
	if err := domain.Authorize(actor, domain.PermKillSwitch); err != nil {
		s.fail(w, r, err)
		return
	}
	if s.Agent.FixtureControl == nil {
		s.fail(w, r, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "Remediation control is unavailable"})
		return
	}
	if s.Workflow.Service != nil && s.Workflow.Service.Control != nil {
		if err := s.Workflow.Service.SetKillSwitch(r.Context(), actor, *body.On); err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"on": *body.On})
		return
	}
	if err := s.Agent.FixtureControl.SetFixtureActionsPaused(r.Context(), *body.On, actor.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"on": *body.On})
}

func (s *server) aiStatus(w http.ResponseWriter, _ *http.Request) {
	st := map[string]any{"mode": "off"}
	if s.Agent.AIStatus != nil {
		st = s.Agent.AIStatus()
	}
	writeJSON(w, http.StatusOK, st)
}

type logReadingRequest struct {
	IncidentID string            `json:"incident_id,omitempty"`
	Logs       []agent.LogRecord `json:"logs"`
}

// aiLogReading: the model reads proxy logs and names the mesh failure mode.
// Validation order (statement Section 12): fields -> identifiers -> (idempotency at
// the edge) -> authorization -> state. The answer is advisory: it changes no state.
func (s *server) aiLogReading(w http.ResponseWriter, r *http.Request) {
	if s.Agent.Logs == nil {
		s.fail(w, r, &domain.Error{Code: domain.CodeAIUnavailable, Message: "the AI log reader is not configured",
			Detail: "wire it in cmd/api/wire_agent.go", Context: map[string]any{"reason": "not_wired"}})
		return
	}
	var body logReadingRequest
	if err := decode(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := agent.ValidateRecords(body.Logs); err != nil {
		s.fail(w, r, err)
		return
	}
	if body.IncidentID != "" {
		if _, err := s.Incidents.Get(r.Context(), domain.IncidentID(body.IncidentID)); err != nil {
			s.fail(w, r, err) // an unknown incident is a 404, never substituted
			return
		}
	}
	out, err := s.Agent.Logs.ReadLogs(r.Context(), body.IncidentID, body.Logs)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Log.Info("ai log reading", "decided_by", out.DecidedBy, "adapter", out.Adapter, "mode", out.Reading.FailureMode,
		"needs_review", out.NeedsReview, "total_ms", out.Timing.TotalMS, "model_ms", out.Timing.ModelMS,
		"cached", out.Cached, "tokens", out.TokensUsed, "request_id", domain.RequestMetaFrom(r.Context()).RequestID)
	writeJSON(w, http.StatusOK, out)
}
