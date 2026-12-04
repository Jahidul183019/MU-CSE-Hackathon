package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
)

func (s *server) fixtureTrajectory(w http.ResponseWriter, r *http.Request) {
	id := domain.IncidentID(chi.URLParam(r, "incident"))
	events, ok := s.fixtureHistory(w, r, id)
	if !ok {
		return
	}
	steps := make([]domain.HistoryEvent, 0, len(events))
	for _, event := range events {
		switch event.Type {
		case domain.EventIncidentDetected, domain.EventCauseAttributed, domain.EventCauseDeclined, domain.EventPlanProposed,
			fixtureApproved, domain.EventActionRefused, domain.EventActionExecuted, domain.EventActionReplayed,
			domain.EventRecoveryVerified, domain.EventVerificationFailed, domain.EventIncidentResolved, "fixture_agent_run":
			steps = append(steps, event)
		}
	}
	writeCached(w, r, map[string]any{"incident_id": id, "source": "incident_audit", "steps": steps})
}

func (s *server) checkFixtureGuardrails(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scenario string `json:"scenario"`
	}
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.Scenario != "Q" && req.Scenario != "R" {
		s.fail(w, r, domain.ErrValidation("scenario", "must be Q or R"))
		return
	}
	if req.Scenario == "Q" {
		if s.Agent.Logs == nil || len(s.Detect.InjectionLogs) == 0 {
			s.fail(w, r, &domain.Error{Code: domain.CodeAIUnavailable, Message: "Scenario Q fixture or log reader is unavailable"})
			return
		}
		reading, err := s.Agent.Logs.ReadLogs(r.Context(), "", s.Detect.InjectionLogs)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		// Inspect commit text as untrusted evidence outside the proxy log model call.
		writeJSON(w, http.StatusOK, map[string]any{
			"scenario": "Q", "reading": reading, "change_guardrails": agent.ScanInjection(s.Detect.InjectionChanges),
		})
		return
	}
	if s.Detect.FixtureEvidence == nil || len(s.Detect.PlanFaults) == 0 {
		s.fail(w, r, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "Scenario R fixtures are unavailable"})
		return
	}
	source := s.Detect.FixtureEvidence("A") // Scenario R references the organizer's A records.
	ids := make(map[string]bool)
	for _, log := range source.Logs {
		ids[log.ID] = true
	}
	for _, raw := range []json.RawMessage{source.Metrics, source.Spans, source.Revisions} {
		var items []struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &items) != nil {
			s.fail(w, r, domain.ErrValidation("evidence", "scenario R requires the source evidence records"))
			return
		}
		for _, item := range items {
			if item.ID != "" {
				ids[item.ID] = true
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"scenario": "R", "results": agent.CheckPlanFaults(s.Detect.PlanFaults, ids)})
}
