package incident

import (
	"context"
	"maps"
	"strings"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

const fixtureAgentEvent domain.EventType = "fixture_agent_run"

// RunFixtureAgent records a bounded, typed observation refresh. The computed
// telemetry is prepared outside the transaction; only authorized publication of
// the refreshed snapshot and its trajectory can consume an execution budget.
func (s *Service) RunFixtureAgent(ctx context.Context, cmd ports.FixtureAgentRun) (domain.HistoryEvent, error) {
	var event domain.HistoryEvent
	if !cmd.Actor.IsHuman() {
		return event, &domain.Error{Code: domain.CodeForbidden, Message: "Only an operator may start or control this run"}
	}
	permission := domain.PermExecute
	switch cmd.Command {
	case "approve":
		permission = domain.PermApprove
	case "takeover":
		permission = domain.PermTakeOver
		if err := requireReason(cmd.Note, "why an operator is taking over"); err != nil {
			return event, err
		}
	case "run":
	default:
		return event, domain.ErrValidation("command", "must be run, approve, or takeover")
	}
	if err := domain.Authorize(cmd.Actor, permission); err != nil {
		return event, err
	}
	err := s.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
		inc, err := tx.LockIncident(ctx, cmd.IncidentID)
		if err != nil {
			return err
		}
		if err := checkVersion(inc, &cmd.ExpectedVersion); err != nil {
			return err
		}
		if inc.Source != domain.SourceDetector || inc.ScenarioID == "" || inc.Status == domain.StatusResolved {
			return wrongStatus(inc, "an agent run", "requires an unresolved detected fixture incident")
		}
		paused, err := tx.FixtureActionsPaused(ctx)
		if err != nil {
			return err
		}
		level, err := tx.FixtureAutonomy(ctx)
		if err != nil {
			return err
		}
		if paused {
			level = 0
		}

		now := s.clock.Now().UTC()
		labels := maps.Clone(inc.Labels)
		if labels == nil {
			labels = map[string]string{}
		}
		const pending = "agent_refresh_pending"
		const expires = "agent_refresh_expires"
		const history = "agent_refresh_digests"
		const takeover = "agent_operator_takeover"
		const stopped = "agent_refresh_stopped"
		outcome, guard, reason := "", "", ""
		var runErr error
		expiresAt, _ := time.Parse(time.RFC3339, labels[expires])
		switch {
		case cmd.Command == "takeover":
			labels[takeover] = cmd.Actor.ID
			delete(labels, pending)
			delete(labels, expires)
			outcome, guard, reason = "stopped", "policy.operator_takeover", cmd.Note
		case labels[takeover] != "":
			outcome, guard, reason = "stopped", "policy.operator_takeover", "A human owns this incident."
		case labels[stopped] != "":
			outcome, guard, reason = "escalated", "budget.run_stopped", "Previous guardrail stop requires human ownership."
		case level == 0:
			outcome, guard, reason = "observed", "policy.observe_only", "Observation returned; no action was allowed."
		case labels[pending] != "" && !now.Before(expiresAt):
			outcome, guard, reason = "escalated", "policy.approval_expired", "Approval expired; no action ran."
		case strings.Contains(","+labels[history]+",", ","+cmd.Digest+","):
			outcome, guard, reason = "escalated", "budget.repeated_action", "An identical refresh already ran for this incident."
		case cmd.Command == "approve" && (level < 2 || labels[pending] != cmd.Digest):
			return &domain.Error{Code: domain.CodeApprovalMissing, Message: "No pending approval matches this exact refresh and policy version"}
		case cmd.Command == "run" && level == 3 && labels[pending] != "" && labels[pending] != cmd.Digest:
			return &domain.Error{Code: domain.CodeApprovalMissing, Message: "Run the exact pending refresh or switch to L2 to review and record an edit"}
		case cmd.Command == "run" && level < 3:
			if labels[pending] != cmd.Digest {
				if labels[pending] != "" {
					if err := requireReason(cmd.Note, "why the refresh plan was edited"); err != nil {
						return err
					}
				}
				labels[pending], labels[expires] = cmd.Digest, now.Add(10*time.Minute).Format(time.RFC3339)
				labels["agent_refresh_route"] = cmd.Route
			}
			outcome, guard, reason = "held", "policy.exact_approval", "Refresh awaits exact approval from a platform engineer."
		case len(strings.FieldsFunc(labels[history], func(r rune) bool { return r == ',' })) >= 5:
			outcome, guard, reason = "escalated", "budget.incident_actions", "This incident reached its five-refresh execution budget."
		default:
			var allowed bool
			allowed, runErr = tx.ConsumeFixtureRefresh(ctx, now, 30)
			if runErr != nil {
				return runErr
			}
			if !allowed {
				outcome, guard, reason = "escalated", "budget.hourly_actions", "The shared hourly refresh budget is exhausted."
				break
			}
			labels[history] = strings.Trim(labels[history]+","+cmd.Digest, ",")
			delete(labels, pending)
			delete(labels, expires)
			outcome, guard, reason = "executed", "tool.refresh_fixture_observation", "Published a refreshed observation to the incident history."
		}
		if outcome == "escalated" {
			labels[stopped] = guard
		}
		if cmd.Note != "" && cmd.Command != "takeover" {
			reason += " Operator note: " + cmd.Note
		}
		before := inc.Version
		inc.Labels, inc.Version, inc.UpdatedAt = labels, inc.Version+1, now
		if err := tx.UpdateIncident(ctx, inc, before); err != nil {
			return err
		}
		data := map[string]any{
			"level": level, "outcome": outcome, "guard": guard, "input_digest": cmd.Digest,
			"tool": "refresh_fixture_observation", "arguments": map[string]any{"route": cmd.Route, "policy_version": cmd.PolicyVersion},
			"duration_ms": cmd.DurationMS, "tokens": 0, "command": cmd.Command,
		}
		if cmd.Command != "takeover" {
			data["steps"] = []map[string]any{
				{"role": "triage", "tool": "read_fixture_observation", "input_digest": cmd.Digest, "summary": "Read the saved-policy fixture snapshot.", "duration_ms": cmd.DurationMS, "tokens": 0},
				{"role": "planner", "tool": "propose_refresh", "summary": "Select an allowlisted refresh for the requested scope.", "arguments": data["arguments"], "duration_ms": 0, "tokens": 0},
				{"role": "executor", "tool": "refresh_fixture_observation", "result": outcome, "guardrail": guard, "duration_ms": 0, "tokens": 0},
				{"role": "critic", "tool": "review_refresh_outcome", "summary": reason, "duration_ms": 0, "tokens": 0},
			}
		}
		if outcome == "observed" || outcome == "executed" {
			data["observation"] = cmd.Observation
		}
		event = domain.HistoryEvent{IncidentID: inc.ID, EntityID: string(inc.ID), EntityType: domain.EntityIncident,
			Type: fixtureAgentEvent, Actor: cmd.Actor, Note: reason, Data: data, At: now}
		event.ID, err = tx.AppendHistory(ctx, event)
		return err
	})
	return event, err
}
