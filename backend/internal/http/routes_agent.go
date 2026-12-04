package httpapi

// Owner: M3 (AI Integration & Security). M1 created this file at H2 so M3 never has
// to edit router.go. Replace each notYet handler with the real one, and add the
// services you need to AgentDeps (wire them in cmd/api/wire_agent.go).
// Use s.mutating(api) for every POST/PUT/PATCH so auth, rate limit and idempotency apply.

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
)

// AgentDeps holds M3's services (agent runner, reasoning adapters, calibration).
type AgentDeps struct {
	Logs      *agent.Analyzer       // AI job 1: log -> failure mode (nil = not wired)
	AIStatus  func() map[string]any // adapter mode, model, breaker; never the key
	Readiness []ReadinessCheck      // reported in /readyz, never critical
}

func (s *server) mountAgent(api chi.Router) {
	api.Get("/ai/status", s.aiStatus)
	api.Get("/agent/runs/{incident}", s.notYet("GET /agent/runs/{incident}", "M3", "checkpoint 2"))
	api.Get("/calibration", s.notYet("GET /calibration", "M3", "P1"))
	api.Get("/incidents/{id}/review", s.notYet("GET /incidents/{id}/review", "M3", "P1"))

	m := s.mutating(api)
	m.Post("/ai/log-reading", s.aiLogReading)
	m.Post("/agent/kill-switch", s.notYet("POST /agent/kill-switch", "M3", "checkpoint 2"))
	m.Put("/adapters/{port}", s.notYet("PUT /adapters/{port}", "M3", "checkpoint 2"))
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
