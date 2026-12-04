package httpapi

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

func (s *server) fixtureAutonomy(w http.ResponseWriter, r *http.Request) {
	if s.Agent.FixtureControl == nil {
		s.fail(w, r, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "Remediation control is unavailable"})
		return
	}
	level, err := s.Agent.FixtureControl.FixtureAutonomy(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"level": fmt.Sprintf("L%d", level)})
}

func (s *server) setFixtureAutonomy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Level string `json:"level"`
	}
	if err := decode(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	levels := map[string]int{"L0": 0, "L1": 1, "L2": 2, "L3": 3}
	level, valid := levels[body.Level]
	if !valid {
		s.fail(w, r, domain.ErrValidation("level", "must be L0, L1, L2 or L3"))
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
		if err := s.Workflow.Service.SetAutonomy(r.Context(), actor, level); err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"level": body.Level})
		return
	}
	if err := s.Agent.FixtureControl.SetFixtureAutonomy(r.Context(), level, actor.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"level": body.Level})
}

func (s *server) runFixtureAgent(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	var body struct {
		Command         string `json:"command"`
		Route           string `json:"route,omitempty"`
		Note            string `json:"note,omitempty"`
		ExpectedVersion int    `json:"expected_version"`
	}
	if err := decode(r, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	if body.ExpectedVersion < 1 || len(body.Note) > 1500 || len(body.Route) > 256 {
		s.fail(w, r, domain.ErrValidation("run", "a positive incident version and bounded note and route are required"))
		return
	}
	if body.Command != "run" && body.Command != "approve" && body.Command != "takeover" {
		s.fail(w, r, domain.ErrValidation("command", "must be run, approve, or takeover"))
		return
	}
	if strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
		s.fail(w, r, domain.ErrValidation("Idempotency-Key", "required for agent runs"))
		return
	}
	view, err := s.Incidents.Get(r.Context(), domain.IncidentID(chi.URLParam(r, "incident")))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cmd := ports.FixtureAgentRun{IncidentID: view.Incident.ID, ExpectedVersion: body.ExpectedVersion, Actor: actorFrom(r.Context()),
		Command: body.Command, Route: body.Route, Note: strings.TrimSpace(body.Note)}
	if body.Command != "takeover" {
		if !s.detectReady(w, r) {
			return
		}
		scenario, ok := s.Detect.Scenarios.Get(view.Incident.ScenarioID)
		if !ok {
			s.fail(w, r, domain.ErrNotFound("scenario", view.Incident.ScenarioID))
			return
		}
		cfg, err := s.sloFor(r, DefaultService)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		indicator := detect.Compute(scenario, cfg, s.now())
		requests := indicator.Requests
		if body.Route != "" {
			requests, ok = detect.RouteCounts(scenario, cfg)[body.Route]
			if !ok {
				s.fail(w, r, domain.ErrValidation("route", "route is not present in the incident fixture"))
				return
			}
		}
		cmd.PolicyVersion = cfg.Version
		cmd.Digest = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", scenario.ID, cfg.Version, body.Route))))
		cmd.Observation = map[string]any{"visible_requests": requests.Visible, "visible_failures": requests.VisibleErrors,
			"service_pages": indicator.Pages, "computed_at": indicator.ComputedAt}
	}
	cmd.DurationMS = time.Since(start).Milliseconds()
	event, err := s.Incidents.RunFixtureAgent(r.Context(), cmd)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"step": event})
}
