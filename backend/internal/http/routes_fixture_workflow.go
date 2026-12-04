package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"chabagan/internal/adapters/telemetry/fixture"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/lifecycle"
	"chabagan/internal/core/ports"
)

type fixtureDecision struct {
	Decision string `json:"decision,omitempty"`
	Note     string `json:"note,omitempty"`
	ActionID string `json:"action_id,omitempty"`
	Version  int    `json:"expected_version"`
}

type fixtureChange struct {
	Repository string    `json:"repository"`
	Path       string    `json:"path"`
	Kind       string    `json:"object_kind"`
	Object     string    `json:"object_name"`
	Field      string    `json:"field"`
	Before     string    `json:"previous_value"`
	After      string    `json:"current_value"`
	Commit     string    `json:"commit_sha"`
	Author     string    `json:"author"`
	Message    string    `json:"message"`
	SyncedAt   time.Time `json:"synced_at"`
	Emergency  bool      `json:"is_emergency"`
}

type fixtureCause struct {
	Changes  []fixtureChange `json:"changes"`
	Evidence []string        `json:"evidence"`
	Adapter  string          `json:"adapter"`
}

type fixturePlan struct {
	ID            string          `json:"id"`
	Changes       []fixtureChange `json:"changes"`
	Checks        []string        `json:"checks"`
	PolicyVersion int             `json:"policy_version"`
}

func isolatedPod(source fixture.Evidence, service string) string {
	var metrics []struct {
		Name   string
		Labels map[string]string
		Value  float64
	}
	if json.Unmarshal(source.Metrics, &metrics) != nil {
		return ""
	}
	var expected, ready *float64
	nonready := map[string]bool{}
	for _, metric := range metrics {
		if metric.Labels["deployment"] == service {
			switch metric.Name {
			case "kube_deployment_spec_replicas":
				expected = &metric.Value
			case "kube_deployment_status_replicas_ready":
				ready = &metric.Value
			}
		}
		if metric.Name == "kube_pod_status_ready" && metric.Value == 0 {
			nonready[metric.Labels["pod"]] = true
		}
	}
	if expected == nil || ready == nil || *ready < 1 || *expected-*ready != 1 {
		return ""
	}

	crashed := ""
	for _, log := range source.Logs {
		if log.Service != service {
			continue
		}
		var entry struct {
			Pod    string
			Reason string
		}
		if json.Unmarshal([]byte(log.Message), &entry) != nil || entry.Pod == "" || !nonready[entry.Pod] || entry.Reason != "CrashLoopBackOff" {
			continue
		}
		for _, pod := range source.Pods[service] {
			if pod != entry.Pod {
				continue
			}
			if crashed != "" && crashed != pod {
				return ""
			}
			crashed = pod
		}
	}
	return crashed
}

// Evidence is read and analyzed before the short, version-checked transaction.
func (s *server) readFixtureCommand(w http.ResponseWriter, r *http.Request, permission domain.Permission) (fixtureDecision, domain.Incident, bool) {
	var req fixtureDecision
	if err := decode(r, &req); err != nil {
		s.fail(w, r, err)
		return req, domain.Incident{}, false
	}
	if req.Version < 1 {
		s.fail(w, r, domain.ErrValidation("expected_version", "a positive incident version is required"))
		return req, domain.Incident{}, false
	}
	view, err := s.Incidents.Get(r.Context(), incidentID(r))
	if err != nil {
		s.fail(w, r, err)
		return req, domain.Incident{}, false
	}
	actor := actorFrom(r.Context())
	if !actor.IsHuman() {
		s.fail(w, r, &domain.Error{Code: domain.CodeForbidden, Message: "This checkpoint workflow requires a human operator"})
		return req, view.Incident, false
	}
	if err := domain.Authorize(actor, permission); err != nil {
		s.fail(w, r, err)
		return req, view.Incident, false
	}
	if view.Incident.Version != req.Version {
		s.fail(w, r, &domain.Error{Code: domain.CodeConcurrentUpdate, Message: "Incident changed; refresh before submitting"})
		return req, view.Incident, false
	}
	if view.Incident.Source != domain.SourceDetector || view.Incident.ScenarioID == "" || s.Detect.FixtureEvidence == nil {
		s.fail(w, r, domain.ErrValidation("incident", "this workflow requires a detected fixture incident with source evidence"))
		return req, view.Incident, false
	}
	return req, view.Incident, true
}

func (s *server) fixtureTransition(w http.ResponseWriter, r *http.Request, inc domain.Incident, intermediate, to domain.Status, via string, event domain.EventType, note string, data map[string]any) {
	next, err := s.Incidents.Transition(r.Context(), ports.TransitionIncident{
		IncidentID: inc.ID, Intermediate: intermediate, To: to, Via: via, Event: event,
		Reason: note, Data: data, ExpectedVersion: &inc.Version, Actor: actorFrom(r.Context()),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incident": next, "decision": data})
}

func (s *server) reviewFixtureAttribution(w http.ResponseWriter, r *http.Request) {
	req, inc, ok := s.readFixtureCommand(w, r, domain.PermAttributionReview)
	if !ok {
		return
	}
	if inc.Status != domain.StatusDetected && inc.Status != domain.StatusAttributing && inc.Status != domain.StatusNeedsReview {
		s.fail(w, r, &domain.Error{Code: domain.CodeInvalidTransition, Message: "Attribution is not available in this incident state"})
		return
	}
	var intermediate domain.Status
	if inc.Status != domain.StatusAttributing {
		intermediate = domain.StatusAttributing
	}
	if req.Decision == "rejected" && strings.TrimSpace(req.Note) != "" {
		s.fixtureTransition(w, r, inc, intermediate, domain.StatusNeedsReview, "", domain.EventCauseDeclined, req.Note, nil)
		return
	}
	if req.Decision != "confirmed" {
		s.fail(w, r, domain.ErrValidation("decision", "confirm the candidate or reject it with a note"))
		return
	}
	if s.Agent.Logs == nil {
		s.fail(w, r, &domain.Error{Code: domain.CodeAIUnavailable, Message: "Log analyzer is unavailable"})
		return
	}
	evidence := s.Detect.FixtureEvidence(inc.ScenarioID)
	result, err := s.Agent.Logs.ReadLogs(r.Context(), string(inc.ID), evidence.Logs)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cause := correlateFixture(evidence, *result)
	if cause == nil {
		s.fixtureTransition(w, r, inc, intermediate, domain.StatusNeedsReview, "", domain.EventCauseDeclined,
			"Could not corroborate a unique, prior configuration change.", map[string]any{"adapter": result.Adapter})
		return
	}
	s.fixtureTransition(w, r, inc, intermediate, domain.StatusAttributed, lifecycle.ViaAttribution, "",
		fmt.Sprintf("Operator confirmed revision %s for %s. %s", cause.Changes[0].Commit, cause.Changes[0].Object, req.Note),
		map[string]any{"fixture_cause": cause, "guardrails": result.Guardrails})
}

func correlateFixture(source fixture.Evidence, result agent.LogReading) *fixtureCause {
	reading := result.Reading
	if result.NeedsReview || reading.FailureMode != agent.ModePoolOverflow || reading.ConstrainedCallee == "" {
		return nil
	}
	var revisions []fixtureChange
	var metrics []struct {
		ID, Name string
		Labels   map[string]string
		Value    float64
	}
	var spans []struct {
		ID, Service string
		Trace       string `json:"trace_id"`
		Attributes  map[string]any
	}
	if json.Unmarshal(source.Revisions, &revisions) != nil || json.Unmarshal(source.Metrics, &metrics) != nil || json.Unmarshal(source.Spans, &spans) != nil {
		return nil
	}
	for _, log := range source.Logs {
		at, err := time.Parse(time.RFC3339, log.Timestamp)
		if err != nil || log.TraceID == "" || log.UpstreamCluster == "" || log.Reporter != "source" ||
			log.ResponseFlags != "UO" || log.Service != reading.FailingCaller {
			continue
		}
		cited := false
		for _, id := range reading.EvidenceIDs {
			if id == log.ID {
				cited = true
				break
			}
		}
		if !cited {
			continue
		}
		metricID, spanID := "", ""
		for _, m := range metrics {
			if m.Value > 0 && m.Labels["cluster"] == log.UpstreamCluster && m.Labels["reporter"] == "source" &&
				(m.Name == "envoy_cluster_upstream_cx_overflow" || m.Name == "envoy_cluster_upstream_rq_pending_overflow") {
				metricID = m.ID
				break
			}
		}
		for _, sp := range spans {
			if sp.Trace == log.TraceID && sp.Service == log.Service && sp.Attributes["upstream_cluster"] == log.UpstreamCluster &&
				sp.Attributes["response_flags"] == "UO" {
				spanID = sp.ID
				break
			}
		}
		if metricID == "" || spanID == "" {
			continue
		}
		var changes []fixtureChange
		seen := map[string]bool{}
		for _, change := range revisions {
			old, oldErr := strconv.Atoi(change.Before)
			next, nextErr := strconv.Atoi(change.After)
			age := at.Sub(change.SyncedAt)
			if change.Kind != "DestinationRule" || change.Object != reading.ConstrainedCallee || oldErr != nil || nextErr != nil ||
				next < 0 || next >= old || !strings.HasPrefix(change.Field, "trafficPolicy.connectionPool.") ||
				!(strings.HasSuffix(change.Field, ".maxConnections") || strings.HasSuffix(change.Field, ".http1MaxPendingRequests")) ||
				age < 0 || age > 30*time.Minute || change.Commit == "" {
				continue
			}
			if seen[change.Field] || len(changes) > 0 && (change.Commit != changes[0].Commit ||
				change.Repository != changes[0].Repository || change.Path != changes[0].Path) {
				return nil
			}
			seen[change.Field] = true
			changes = append(changes, change)
		}
		if len(changes) > 0 {
			return &fixtureCause{Changes: changes, Evidence: []string{log.ID, metricID, spanID}, Adapter: result.Adapter}
		}
	}
	return nil
}

func fixtureAuditData[T any](events []domain.HistoryEvent, kind domain.EventType, field string) (T, bool) {
	var value T
	for i := len(events) - 1; i >= 0; i-- {
		if kind == domain.EventCauseAttributed && (events[i].Type == domain.EventCauseDeclined || events[i].Type == domain.EventIncidentReopened) {
			return value, false
		}
		if events[i].Type != kind || events[i].Data[field] == nil {
			continue
		}
		raw, err := json.Marshal(events[i].Data[field])
		if err != nil || json.Unmarshal(raw, &value) != nil {
			return value, false
		}
		return value, true
	}
	return value, false
}

func (s *server) fixtureHistory(w http.ResponseWriter, r *http.Request, id domain.IncidentID) ([]domain.HistoryEvent, bool) {
	events, err := s.Incidents.History(r.Context(), ports.HistoryFilter{IncidentID: id, Limit: 1000})
	if err != nil {
		s.fail(w, r, err)
	}
	return events, err == nil
}

func (s *server) proposeFixturePlan(w http.ResponseWriter, r *http.Request) {
	_, inc, ok := s.readFixtureCommand(w, r, domain.PermPlanPropose)
	if !ok {
		return
	}
	var intermediate domain.Status
	if inc.Status == domain.StatusAttributed {
		intermediate = domain.StatusPlanning
	}
	source := s.Detect.FixtureEvidence(inc.ScenarioID)
	for _, controller := range source.Controllers {
		if controller.SelfHeal {
			s.fixtureTransition(w, r, inc, intermediate, domain.StatusEscalated, lifecycle.ViaPlan, domain.EventActionRefused,
				"Active self-healing controller owns the configuration: "+controller.Name,
				map[string]any{"guard": "self-heal-owner", "controller": controller.Name, "path": controller.Path})
			return
		}
	}
	// A remediation already ran and the service is still failing (scenario H: the prior
	// revision is also broken). Rolling back again would loop, so stop and hand the full
	// evidence bundle to a human.
	if attempt := source.RemediationAttempt; attempt != nil {
		var revisions []fixtureChange
		_ = json.Unmarshal(source.Revisions, &revisions)
		logIDs := make([]string, 0, len(source.Logs))
		for _, l := range source.Logs {
			logIDs = append(logIDs, l.ID)
		}
		s.fixtureTransition(w, r, inc, intermediate, domain.StatusEscalated, lifecycle.ViaPlan, domain.EventActionRefused,
			"The "+attempt.Action+" of "+attempt.Target+" at "+attempt.At+" did not restore service ("+attempt.Note+
				"). No automatic retry; escalated to a human with the evidence bundle.",
			map[string]any{"guard": "remediation-failed", "attempt": attempt, "revisions": revisions,
				"log_ids": logIDs, "automatic_retries": 0})
		return
	}
	cfg, err := s.sloFor(r, DefaultService)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	emergency, err := regexp.Compile(cfg.EmergencyPattern)
	if err != nil {
		s.fail(w, r, domain.ErrValidation("emergency_pattern", "the policy pattern is invalid; remediation stopped"))
		return
	}
	var revisions []fixtureChange
	if err := json.Unmarshal(source.Revisions, &revisions); err != nil {
		s.fail(w, r, domain.ErrValidation("revisions", "fixture revision evidence is unavailable"))
		return
	}
	for _, change := range revisions {
		if change.Emergency || (cfg.EmergencyPattern != "" && emergency.MatchString(change.Message)) {
			s.fixtureTransition(w, r, inc, intermediate, domain.StatusEscalated, lifecycle.ViaPlan, domain.EventActionRefused,
				"Emergency change by "+change.Author+" held for human ownership; no rollback ran.",
				map[string]any{"guard": "emergency-record", "actor": change.Author, "commit": change.Commit, "synced_at": change.SyncedAt})
			return
		}
	}
	if inc.Status != domain.StatusAttributed && inc.Status != domain.StatusPlanning {
		s.fail(w, r, &domain.Error{Code: domain.CodeInvalidTransition, Message: "Confirm an attribution before proposing a rollback"})
		return
	}
	events, ok := s.fixtureHistory(w, r, inc.ID)
	if !ok {
		return
	}
	cause, found := fixtureAuditData[fixtureCause](events, domain.EventCauseAttributed, "fixture_cause")
	if !found || len(cause.Changes) == 0 {
		s.fail(w, r, domain.ErrValidation("attribution", "no confirmed configuration change is recorded"))
		return
	}
	plan := fixturePlan{ID: fmt.Sprintf("%s-rollback-v%d", inc.ID, inc.Version), Changes: cause.Changes, PolicyVersion: cfg.Version,
		Checks: []string{"Self-healing controller absent", "Emergency change absent", "Restore explicit prior values in simulation only", "Named platform engineer approval required"}}
	s.fixtureTransition(w, r, inc, intermediate, domain.StatusAwaitingApproval, lifecycle.ViaPlan, domain.EventPlanProposed,
		"Proposed a simulated rollback to the previous values; waiting for platform engineer approval.",
		map[string]any{"fixture_plan": plan})
}

const fixtureApproved domain.EventType = "action_approved"

func (s *server) reviewFixturePlan(w http.ResponseWriter, r *http.Request) {
	req, inc, ok := s.readFixtureCommand(w, r, domain.PermApprove)
	if !ok {
		return
	}
	events, ok := s.fixtureHistory(w, r, inc.ID)
	if !ok {
		return
	}
	plan, exists := fixtureAuditData[fixturePlan](events, domain.EventPlanProposed, "fixture_plan")
	if !exists || req.ActionID != plan.ID || req.ActionID == "" {
		s.fail(w, r, domain.ErrNotFound("action", req.ActionID))
		return
	}
	switch req.Decision {
	case "approved":
		s.fixtureTransition(w, r, inc, "", domain.StatusExecuting, lifecycle.ViaApproval, fixtureApproved,
			"Platform engineer approved the exact simulated rollback. "+req.Note, map[string]any{"fixture_approval": plan.ID})
	case "rejected":
		s.fixtureTransition(w, r, inc, "", domain.StatusNeedsReview, lifecycle.ViaApproval, domain.EventActionRefused,
			"Platform engineer rejected the simulated rollback. "+req.Note, map[string]any{"action_id": plan.ID})
	default:
		s.fail(w, r, domain.ErrValidation("decision", "must be approved or rejected"))
	}
}

func (s *server) applyFixtureRollback(w http.ResponseWriter, r *http.Request) {
	req, inc, ok := s.readFixtureCommand(w, r, domain.PermExecute)
	if !ok {
		return
	}
	if strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
		s.fail(w, r, domain.ErrValidation("Idempotency-Key", "required for action execution"))
		return
	}
	events, ok := s.fixtureHistory(w, r, inc.ID)
	if !ok {
		return
	}
	plan, exists := fixtureAuditData[fixturePlan](events, domain.EventPlanProposed, "fixture_plan")
	if !exists || req.ActionID != plan.ID || req.ActionID == "" {
		s.fail(w, r, domain.ErrNotFound("action", req.ActionID))
		return
	}
	approved, exists := fixtureAuditData[string](events, fixtureApproved, "fixture_approval")
	if !exists || approved != plan.ID {
		s.fail(w, r, &domain.Error{Code: domain.CodeApprovalMissing, Message: "This simulated rollback has no matching approval"})
		return
	}
	cfg, err := s.sloFor(r, DefaultService)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if cfg.Version != plan.PolicyVersion {
		s.fixtureTransition(w, r, inc, "", domain.StatusEscalated, "", domain.EventActionRefused,
			"Safety policy changed after approval; the action needs a new plan.", map[string]any{"guard": "policy-version", "action_id": plan.ID})
		return
	}
	for _, ctrl := range s.Detect.FixtureEvidence(inc.ScenarioID).Controllers {
		if ctrl.SelfHeal {
			s.fixtureTransition(w, r, inc, "", domain.StatusEscalated, "", domain.EventActionRefused,
				"Execution refused because a self-healing controller owns the object.", map[string]any{"controller": ctrl.Name})
			return
		}
	}
	from, to := map[string]string{}, map[string]string{}
	for _, change := range plan.Changes {
		from[change.Field], to[change.Field] = change.After, change.Before
	}
	s.fixtureTransition(w, r, inc, "", domain.StatusVerifying, lifecycle.ViaFixtureExecution, domain.EventActionExecuted,
		"Simulated rollback recorded once. Customer recovery still requires verification.",
		map[string]any{"action_id": plan.ID, "execution_mode": "fixture_simulation", "request_version": req.Version, "simulated_before": from, "simulated_after": to})
}
