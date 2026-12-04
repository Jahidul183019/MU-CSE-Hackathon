package incident

import (
	"context"
	"maps"
	"strings"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// Labels that record who owns an incident's automation (R15 "take over").
const (
	LabelTakenOverBy = "taken_over_by"
	LabelTakeover    = "agent_operator_takeover" // read by the fixture agent: it stops on this incident
)

// SetOwnership records that a human took over the agent on an incident, or released it.
// Take over stops the agent at its next step; release hands the incident back.
func (s *Service) SetOwnership(ctx context.Context, cmd ports.SetOwnership) (domain.Incident, error) {
	if !cmd.Actor.IsHuman() {
		return domain.Incident{}, &domain.Error{Code: domain.CodeForbidden, Message: "only a human operator may take over or release an incident",
			Detail: "the agent cannot change who owns its own work"}
	}
	if err := requireReason(cmd.Note, "why the operator is taking over or releasing"); err != nil {
		return domain.Incident{}, err
	}
	if err := domain.Authorize(cmd.Actor, domain.PermTakeOver); err != nil {
		return domain.Incident{}, err
	}
	var out domain.Incident
	err := s.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
		inc, err := tx.LockIncident(ctx, cmd.IncidentID)
		if err != nil {
			return err
		}
		if err := checkVersion(inc, cmd.ExpectedVersion); err != nil {
			return err
		}
		if inc.Status == domain.StatusResolved {
			return wrongStatus(inc, "taking over", "reopen the incident first")
		}
		prev := inc
		labels := maps.Clone(inc.Labels)
		if labels == nil {
			labels = map[string]string{}
		}
		event := domain.EventAgentTakeover
		before := map[string]any{"owner": labels[LabelTakenOverBy]}
		if cmd.Release {
			if labels[LabelTakenOverBy] == "" {
				return wrongStatus(inc, "release", "no operator has taken it over")
			}
			delete(labels, LabelTakenOverBy)
			delete(labels, LabelTakeover)
			delete(labels, "agent_refresh_stopped")
			event = domain.EventAgentReleased
		} else {
			if owner := labels[LabelTakenOverBy]; owner != "" {
				return &domain.Error{Code: domain.CodeInvalidTransition, Message: "the incident is already taken over by " + owner,
					Detail: "release it first", Context: map[string]any{"owner": owner}}
			}
			labels[LabelTakenOverBy] = cmd.Actor.ID
			labels[LabelTakeover] = "true"
		}
		inc.Labels = labels
		inc.Version++
		inc.UpdatedAt = s.clock.Now().UTC()
		if err := tx.UpdateIncident(ctx, inc, prev.Version); err != nil {
			return err
		}
		out = inc
		return s.append(ctx, tx, inc, event, cmd.Actor, strings.TrimSpace(cmd.Note), before,
			map[string]any{"owner": labels[LabelTakenOverBy], "version": inc.Version}, nil)
	})
	return out, err
}

// RecordDecision appends a decision that does not move the lifecycle (an operator
// correction, an edited plan, a configuration change). IncidentID may be empty for a
// platform-wide decision such as the kill switch.
func (s *Service) RecordDecision(ctx context.Context, cmd ports.RecordDecision) (domain.HistoryEvent, error) {
	if cmd.Event == "" || cmd.EntityID == "" {
		return domain.HistoryEvent{}, domain.ErrValidation("event", "an event type and an entity are required")
	}
	ev := domain.HistoryEvent{}
	err := s.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
		var inc domain.Incident
		if cmd.IncidentID != "" {
			locked, err := tx.LockIncident(ctx, cmd.IncidentID)
			if err != nil {
				return err
			}
			inc = locked
		}
		meta := domain.RequestMetaFrom(ctx)
		ev = domain.HistoryEvent{Type: cmd.Event, EntityType: cmd.Entity, EntityID: cmd.EntityID, IncidentID: inc.ID,
			Actor: cmd.Actor, At: s.clock.Now().UTC(), Note: cmd.Note, Before: cmd.Before, After: cmd.After, Data: cmd.Data,
			RequestID: meta.RequestID, Instance: meta.Instance}
		id, err := tx.AppendHistory(ctx, ev)
		ev.ID = id
		return err
	})
	return ev, err
}
