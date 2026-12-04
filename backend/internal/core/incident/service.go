// Package incident implements the IncidentCommand driving port: every change to an
// incident goes through here. Each command validates in the statement's order
// (fields, then identifiers, then authorization, then state preconditions; idempotency
// is enforced at the edge before authorization). In one transaction it then writes:
//   - the new state (with an optimistic version check);
//   - an append-only history event;
//   - an outbox message.
//
// Refusals (invalid transition, closure without verification) are recorded too, in
// their own transaction, so the history shows what was attempted and why it was refused.
package incident

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/lifecycle"
	"chabagan/internal/core/ports"
)

const (
	maxTitleLen  = 200
	maxReasonLen = 2000
	defaultLimit = 50
	maxLimit     = 200
)

// Service is the incident application service.
type Service struct {
	store   ports.AuditStore
	clock   ports.Clock
	machine *lifecycle.Machine
}

var _ ports.IncidentCommand = (*Service)(nil)

// NewService wires the service to its driven ports.
func NewService(store ports.AuditStore, clock ports.Clock) *Service {
	return &Service{store: store, clock: clock, machine: lifecycle.New()}
}

// Declare creates an incident in DETECTED and records incident_detected and severity_changed.
func (s *Service) Declare(ctx context.Context, cmd ports.DeclareIncident) (domain.Incident, error) {
	title := strings.TrimSpace(cmd.Title)
	switch {
	case title == "":
		return domain.Incident{}, domain.ErrValidation("title", "is required")
	case len(title) > maxTitleLen:
		return domain.Incident{}, domain.ErrValidation("title", fmt.Sprintf("must be at most %d characters", maxTitleLen))
	case strings.TrimSpace(cmd.Service) == "":
		return domain.Incident{}, domain.ErrValidation("service", "is required")
	}
	sev, ok := domain.ParseSeverity(string(cmd.Severity))
	if !ok {
		return domain.Incident{}, domain.ErrValidation("severity", "must be one of SEV-1, SEV-2, SEV-3, UNATTRIBUTED")
	}
	if err := requireReason(cmd.Reason, "why this severity"); err != nil {
		return domain.Incident{}, err
	}
	source := cmd.Source
	if source == "" {
		source = domain.SourceManual
	}
	if source != domain.SourceDetector && source != domain.SourceManual && source != domain.SourceSeed {
		return domain.Incident{}, domain.ErrValidation("source", "must be detector, manual or seed")
	}
	if err := domain.Authorize(cmd.Actor, domain.PermIncidentDeclare); err != nil {
		return domain.Incident{}, err
	}

	var inc domain.Incident
	err := s.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
		seq, err := tx.NextIncidentSeq(ctx)
		if err != nil {
			return err
		}
		now := s.clock.Now().UTC()
		inc = domain.Incident{
			ID: domain.FormatIncidentID(seq), Seq: seq,
			Title: title, Service: strings.TrimSpace(cmd.Service), Route: strings.TrimSpace(cmd.Route),
			Severity: sev, Status: domain.StatusDetected, Source: source,
			ScenarioID: cmd.ScenarioID, Summary: cmd.Summary, Labels: cmd.Labels,
			Version: 1, DetectedAt: now, UpdatedAt: now,
		}
		if err := tx.InsertIncident(ctx, inc); err != nil {
			return err
		}
		after := map[string]any{"status": string(inc.Status), "severity": string(sev), "service": inc.Service, "route": inc.Route, "source": string(source)}
		if err := s.append(ctx, tx, inc, domain.EventIncidentDetected, cmd.Actor, title, nil, after, nil); err != nil {
			return err
		}
		if err := s.append(ctx, tx, inc, domain.EventSeverityChanged, cmd.Actor, cmd.Reason, nil,
			map[string]any{"severity": string(sev)}, nil); err != nil {
			return err
		}
		return s.publish(ctx, tx, domain.TopicIncidentDetected, inc, domain.EventIncidentDetected, "", cmd.Reason, cmd.Actor)
	})
	return inc, err
}

// Transition moves an incident along the lifecycle through the generic path, or
// through a named command (cmd.Via) for reserved moves.
func (s *Service) Transition(ctx context.Context, cmd ports.TransitionIncident) (domain.Incident, error) {
	if cmd.IncidentID == "" {
		return domain.Incident{}, domain.ErrValidation("incident_id", "is required")
	}
	if _, ok := domain.ParseStatus(string(cmd.To)); !ok {
		return domain.Incident{}, domain.ErrValidation("to", "must be a lifecycle status, e.g. ATTRIBUTING")
	}
	if len(cmd.Reason) > maxReasonLen {
		return domain.Incident{}, domain.ErrValidation("reason", fmt.Sprintf("must be at most %d characters", maxReasonLen))
	}

	var out domain.Incident
	var refusal *domain.Error
	err := s.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
		inc, err := tx.LockIncident(ctx, cmd.IncidentID)
		if err != nil {
			return err
		}
		if err := domain.Authorize(cmd.Actor, domain.PermIncidentTransition); err != nil {
			return err
		}
		if err := checkVersion(inc, cmd.ExpectedVersion); err != nil {
			return err
		}
		if inc.Source == domain.SourceDetector && inc.ScenarioID != "" && inc.Status == domain.StatusExecuting &&
			cmd.To == domain.StatusVerifying && cmd.Via != lifecycle.ViaFixtureExecution {
			return &domain.Error{Code: domain.CodeInvalidTransition, Message: "Run the approved fixture action to enter verification"}
		}
		if cmd.Via == lifecycle.ViaFixtureExecution {
			paused, err := tx.FixtureActionsPaused(ctx)
			if err != nil {
				return err
			}
			if paused {
				return &domain.Error{Code: domain.CodeForbidden, Message: "Remediation is paused by the kill switch"}
			}
		}
		from := inc.Status
		if cmd.Intermediate != "" {
			initial, err := s.machine.Check(from, cmd.Intermediate, "", cmd.Actor, cmd.Reason)
			if err != nil {
				return err
			}
			inc, err = s.apply(ctx, tx, inc, initial, "", cmd.Reason, nil, cmd.Actor)
			if err != nil {
				return err
			}
			from = inc.Status
		}
		rule, err := s.machine.Check(from, cmd.To, cmd.Via, cmd.Actor, cmd.Reason)
		if err != nil {
			if de, ok := domain.AsError(err); ok && de.Code == domain.CodeInvalidTransition {
				refusal = de
			}
			return err
		}
		out, err = s.apply(ctx, tx, inc, rule, cmd.Event, cmd.Reason, cmd.Data, cmd.Actor)
		return err
	})
	if refusal != nil {
		s.recordRefusal(ctx, cmd.IncidentID, domain.EventTransitionRefused, cmd.Actor, refusal)
	}
	return out, err
}

// ChangeSeverity sets a new severity with a reason. Setting the same severity is a no-op.
func (s *Service) ChangeSeverity(ctx context.Context, cmd ports.ChangeSeverity) (domain.Incident, error) {
	if cmd.IncidentID == "" {
		return domain.Incident{}, domain.ErrValidation("incident_id", "is required")
	}
	sev, ok := domain.ParseSeverity(string(cmd.Severity))
	if !ok {
		return domain.Incident{}, domain.ErrValidation("severity", "must be one of SEV-1, SEV-2, SEV-3, UNATTRIBUTED")
	}
	if err := requireReason(cmd.Reason, "why the severity changes"); err != nil {
		return domain.Incident{}, err
	}

	var out domain.Incident
	err := s.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
		inc, err := tx.LockIncident(ctx, cmd.IncidentID)
		if err != nil {
			return err
		}
		if err := domain.Authorize(cmd.Actor, domain.PermSeverityChange); err != nil {
			return err
		}
		if err := checkVersion(inc, cmd.ExpectedVersion); err != nil {
			return err
		}
		if inc.Status == domain.StatusResolved {
			return wrongStatus(inc, "a severity change", "reopen the incident first")
		}
		if inc.Severity == sev {
			out = inc
			return nil
		}
		before := map[string]any{"severity": string(inc.Severity)}
		prevVersion := inc.Version
		inc.Severity = sev
		inc.Version++
		inc.UpdatedAt = s.clock.Now().UTC()
		if err := tx.UpdateIncident(ctx, inc, prevVersion); err != nil {
			return err
		}
		if err := s.append(ctx, tx, inc, domain.EventSeverityChanged, cmd.Actor, cmd.Reason, before,
			map[string]any{"severity": string(sev)}, nil); err != nil {
			return err
		}
		out = inc
		return s.publish(ctx, tx, domain.TopicIncidentSeverityChanged, inc, domain.EventSeverityChanged, inc.Status, cmd.Reason, cmd.Actor)
	})
	return out, err
}

// RecordVerification records a verification while the incident is VERIFYING.
// If the indicator recovered, the incident waits for a human to close it.
// If it did not recover, the incident returns to PLANNING with the reason.
func (s *Service) RecordVerification(ctx context.Context, cmd ports.RecordVerification) (domain.Incident, domain.Verification, error) {
	if cmd.IncidentID == "" {
		return domain.Incident{}, domain.Verification{}, domain.ErrValidation("incident_id", "is required")
	}
	if cmd.Recovered && !cmd.SymptomResolved {
		return domain.Incident{}, domain.Verification{}, domain.ErrValidation("symptom_resolved", "must be true when recovered is true")
	}
	if !cmd.Recovered && strings.TrimSpace(cmd.Reason) == "" {
		return domain.Incident{}, domain.Verification{}, domain.ErrValidation("reason", "is required when the indicator did not recover")
	}
	if len(cmd.Reason) > maxReasonLen {
		return domain.Incident{}, domain.Verification{}, domain.ErrValidation("reason", fmt.Sprintf("must be at most %d characters", maxReasonLen))
	}
	if cmd.SLIAfter != nil && (*cmd.SLIAfter < 0 || *cmd.SLIAfter > 1) {
		return domain.Incident{}, domain.Verification{}, domain.ErrValidation("sli_after", "must be a fraction between 0 and 1")
	}

	var out domain.Incident
	var ver domain.Verification
	err := s.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
		inc, err := tx.LockIncident(ctx, cmd.IncidentID)
		if err != nil {
			return err
		}
		if err := domain.Authorize(cmd.Actor, domain.PermVerify); err != nil {
			return err
		}
		if err := checkVersion(inc, cmd.ExpectedVersion); err != nil {
			return err
		}
		if inc.Status != domain.StatusVerifying {
			return wrongStatus(inc, "a verification", "verifications are recorded only while VERIFYING")
		}
		ver = domain.Verification{
			IncidentID: inc.ID, Recovered: cmd.Recovered, CauseRemoved: cmd.CauseRemoved,
			SymptomResolved: cmd.SymptomResolved, Reason: cmd.Reason, SLIAfter: cmd.SLIAfter,
			RecordedBy: cmd.Actor, RecordedAt: s.clock.Now().UTC(),
		}
		if ver.ID, err = tx.InsertVerification(ctx, ver); err != nil {
			return err
		}
		facts := map[string]any{
			"verification_id": ver.ID, "recovered": ver.Recovered,
			"cause_removed": ver.CauseRemoved, "symptom_resolved": ver.SymptomResolved,
		}
		if ver.SLIAfter != nil {
			facts["sli_after"] = *ver.SLIAfter
		}
		if !ver.Recovered {
			rule, err := s.machine.Check(inc.Status, domain.StatusPlanning, lifecycle.ViaVerification, cmd.Actor, cmd.Reason)
			if err != nil {
				return err
			}
			out, err = s.apply(ctx, tx, inc, rule, "", cmd.Reason, facts, cmd.Actor)
			return err
		}
		prevVersion := inc.Version
		inc.Version++
		inc.UpdatedAt = s.clock.Now().UTC()
		if err := tx.UpdateIncident(ctx, inc, prevVersion); err != nil {
			return err
		}
		if err := s.appendFor(ctx, tx, inc, domain.EntityVerification, fmt.Sprintf("VER-%d", ver.ID),
			domain.EventRecoveryVerified, cmd.Actor, cmd.Reason, nil, nil, facts); err != nil {
			return err
		}
		out = inc
		return s.publish(ctx, tx, domain.TopicIncidentVerified, inc, domain.EventRecoveryVerified, inc.Status, cmd.Reason, cmd.Actor)
	})
	return out, ver, err
}

// Close is a human closing a VERIFYING incident that has a recorded, recovered
// verification. It records the recovery and the error budget consumed.
// Without a verification it is refused with VERIFICATION_MISSING, and the refusal is recorded.
func (s *Service) Close(ctx context.Context, cmd ports.CloseIncident) (domain.Incident, domain.Closure, error) {
	if cmd.IncidentID == "" {
		return domain.Incident{}, domain.Closure{}, domain.ErrValidation("incident_id", "is required")
	}
	if note := strings.TrimSpace(cmd.RecoveryNote); note == "" || len(note) > maxReasonLen {
		return domain.Incident{}, domain.Closure{}, domain.ErrValidation("recovery_note",
			fmt.Sprintf("is required (1-%d characters): describe the recovery", maxReasonLen))
	}
	if cmd.BudgetConsumedFailures < 0 {
		return domain.Incident{}, domain.Closure{}, domain.ErrValidation("budget_consumed_failures", "must be zero or more")
	}
	if cmd.BudgetConsumedPercent < 0 {
		return domain.Incident{}, domain.Closure{}, domain.ErrValidation("budget_consumed_percent", "must be zero or more")
	}

	var out domain.Incident
	var closure domain.Closure
	var refusal *domain.Error
	err := s.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
		inc, err := tx.LockIncident(ctx, cmd.IncidentID)
		if err != nil {
			return err
		}
		if err := domain.Authorize(cmd.Actor, domain.PermClose); err != nil {
			return err
		}
		if err := checkVersion(inc, cmd.ExpectedVersion); err != nil {
			return err
		}
		if inc.Status != domain.StatusVerifying {
			refusal = wrongStatus(inc, "closure", "an incident is closed only from VERIFYING, after a verification")
			return refusal
		}
		ver, err := tx.LatestVerification(ctx, inc.ID)
		if err != nil {
			return err
		}
		if ver == nil || !ver.Recovered {
			refusal = &domain.Error{
				Code:    domain.CodeVerificationMissing,
				Message: fmt.Sprintf("%s has no recorded verification that the indicator recovered", inc.ID),
				Detail:  "record a verification first (POST /incidents/{id}/verification); the incident stays VERIFYING",
				Context: map[string]any{"current_status": string(inc.Status)},
			}
			return refusal
		}
		rule, err := s.machine.Check(inc.Status, domain.StatusResolved, lifecycle.ViaClosure, cmd.Actor, "")
		if err != nil {
			return err
		}
		closure = domain.Closure{
			IncidentID: inc.ID, ClosedBy: cmd.Actor, RecoveryNote: strings.TrimSpace(cmd.RecoveryNote),
			BudgetConsumedFailures: cmd.BudgetConsumedFailures, BudgetConsumedPercent: cmd.BudgetConsumedPercent,
			ClosedAt: s.clock.Now().UTC(),
		}
		if closure.ID, err = tx.InsertClosure(ctx, closure); err != nil {
			return err
		}
		out, err = s.apply(ctx, tx, inc, rule, "", closure.RecoveryNote, map[string]any{
			"closure_id": closure.ID, "verification_id": ver.ID,
			"budget_consumed_failures": closure.BudgetConsumedFailures,
			"budget_consumed_percent":  closure.BudgetConsumedPercent,
		}, cmd.Actor)
		return err
	})
	if refusal != nil {
		s.recordRefusal(ctx, cmd.IncidentID, domain.EventClosureRefused, cmd.Actor, refusal)
	}
	return out, closure, err
}

// Reopen returns a RESOLVED incident to ATTRIBUTING. The original closure is kept
// and marked reopened; nothing is reset or removed.
func (s *Service) Reopen(ctx context.Context, cmd ports.ReopenIncident) (domain.Incident, error) {
	if cmd.IncidentID == "" {
		return domain.Incident{}, domain.ErrValidation("incident_id", "is required")
	}
	if err := requireReason(cmd.Reason, "why the incident is reopened"); err != nil {
		return domain.Incident{}, err
	}
	var out domain.Incident
	err := s.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
		inc, err := tx.LockIncident(ctx, cmd.IncidentID)
		if err != nil {
			return err
		}
		if err := domain.Authorize(cmd.Actor, domain.PermReopen); err != nil {
			return err
		}
		if err := checkVersion(inc, cmd.ExpectedVersion); err != nil {
			return err
		}
		if inc.Status != domain.StatusResolved {
			return wrongStatus(inc, "a reopen", "only RESOLVED incidents can be reopened")
		}
		rule, err := s.machine.Check(inc.Status, domain.StatusAttributing, lifecycle.ViaReopen, cmd.Actor, cmd.Reason)
		if err != nil {
			return err
		}
		data := map[string]any{}
		closure, err := tx.OpenClosure(ctx, inc.ID)
		if err != nil {
			return err
		}
		if closure != nil {
			if err := tx.MarkClosureReopened(ctx, closure.ID, s.clock.Now().UTC(), cmd.Reason); err != nil {
				return err
			}
			data["closure_id"] = closure.ID
			data["original_closed_at"] = closure.ClosedAt
			data["original_closed_by"] = closure.ClosedBy.ID
		}
		inc.ReopenCount++
		out, err = s.apply(ctx, tx, inc, rule, "", cmd.Reason, data, cmd.Actor)
		return err
	})
	return out, err
}

// RecordReplay writes action_replayed (or request_replayed) when the edge suppressed
// a duplicate submission. It never changes state.
func (s *Service) RecordReplay(ctx context.Context, cmd ports.RecordReplay) error {
	return s.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
		inc, err := tx.LockIncident(ctx, cmd.IncidentID)
		if err != nil {
			return err
		}
		ev := domain.EventRequestReplayed
		if cmd.IsAction {
			ev = domain.EventActionReplayed
		}
		return s.append(ctx, tx, inc, ev, cmd.Actor, "duplicate submission suppressed; original outcome returned", nil, nil,
			map[string]any{"idempotency_key": cmd.IdempotencyKey, "operation": cmd.Operation})
	})
}

// Get returns the incident with its verifications, closures and the generic moves available now.
func (s *Service) Get(ctx context.Context, id domain.IncidentID) (ports.IncidentView, error) {
	inc, err := s.store.GetIncident(ctx, id)
	if err != nil {
		return ports.IncidentView{}, err
	}
	vers, err := s.store.Verifications(ctx, id)
	if err != nil {
		return ports.IncidentView{}, err
	}
	closures, err := s.store.Closures(ctx, id)
	if err != nil {
		return ports.IncidentView{}, err
	}
	return ports.IncidentView{Incident: inc, Verifications: vers, Closures: closures, AllowedNext: s.machine.GenericNext(inc.Status)}, nil
}

// List returns one page of incidents, newest first.
func (s *Service) List(ctx context.Context, f ports.IncidentFilter) (ports.IncidentPage, error) {
	if f.Limit <= 0 {
		f.Limit = defaultLimit
	}
	if f.Limit > maxLimit {
		f.Limit = maxLimit
	}
	if f.Status != "" {
		if _, ok := domain.ParseStatus(string(f.Status)); !ok {
			return ports.IncidentPage{}, domain.ErrValidation("status", "is not a lifecycle status")
		}
	}
	if f.Severity != "" {
		if _, ok := domain.ParseSeverity(string(f.Severity)); !ok {
			return ports.IncidentPage{}, domain.ErrValidation("severity", "is not a severity")
		}
	}
	return s.store.ListIncidents(ctx, f)
}

// History returns decision history for an incident or for any entity (plan, action, ...).
func (s *Service) History(ctx context.Context, f ports.HistoryFilter) ([]domain.HistoryEvent, error) {
	if f.IncidentID == "" && f.EntityID == "" {
		return nil, domain.ErrValidation("entity_id", "is required")
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 1000
	}
	if f.IncidentID != "" {
		if _, err := s.store.GetIncident(ctx, f.IncidentID); err != nil {
			return nil, err
		}
	}
	return s.store.History(ctx, f)
}

// apply performs a checked lifecycle move: it updates the state (optimistic
// version), writes the history event and enqueues the outbox message.
func (s *Service) apply(ctx context.Context, tx ports.AuditTx, inc domain.Incident, rule lifecycle.Rule,
	override domain.EventType, reason string, data map[string]any, actor domain.Actor) (domain.Incident, error) {
	prev := inc
	inc.Status = rule.To
	switch rule.To {
	case domain.StatusEscalated:
		inc.EscalationReason = reason
	case domain.StatusNeedsReview:
		inc.ReviewReason = reason
	}
	if data == nil {
		data = map[string]any{}
	}
	if prev.Status == domain.StatusEscalated {
		data["escalation_reason"] = prev.EscalationReason // preserved on resume
	}
	inc.Version++
	inc.UpdatedAt = s.clock.Now().UTC()
	if err := tx.UpdateIncident(ctx, inc, prev.Version); err != nil {
		return domain.Incident{}, err
	}
	ev := rule.Event
	if override != "" {
		ev = override
	}
	before := map[string]any{"status": string(prev.Status), "version": prev.Version}
	after := map[string]any{"status": string(inc.Status), "version": inc.Version}
	if len(data) == 0 {
		data = nil
	}
	if err := s.append(ctx, tx, inc, ev, actor, reason, before, after, data); err != nil {
		return domain.Incident{}, err
	}
	topic := domain.TopicIncidentStatusChanged
	switch {
	case rule.To == domain.StatusEscalated:
		topic = domain.TopicIncidentEscalated
	case rule.To == domain.StatusResolved:
		topic = domain.TopicIncidentResolved
	case rule.Via == lifecycle.ViaReopen:
		topic = domain.TopicIncidentReopened
	}
	return inc, s.publish(ctx, tx, topic, inc, ev, prev.Status, reason, actor)
}

// recordRefusal writes a refusal in its own transaction, because the refused
// command's transaction was rolled back. It is best effort: the caller still gets
// the refusal error.
func (s *Service) recordRefusal(ctx context.Context, id domain.IncidentID, ev domain.EventType, actor domain.Actor, refusal *domain.Error) {
	_ = s.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
		inc, err := tx.LockIncident(ctx, id)
		if err != nil {
			return err
		}
		return s.append(ctx, tx, inc, ev, actor, refusal.Message, nil, nil, map[string]any{
			"code": string(refusal.Code), "detail": refusal.Detail, "context": refusal.Context,
		})
	})
}

func (s *Service) append(ctx context.Context, tx ports.AuditTx, inc domain.Incident, t domain.EventType, actor domain.Actor,
	note string, before, after, data map[string]any) error {
	return s.appendFor(ctx, tx, inc, domain.EntityIncident, string(inc.ID), t, actor, note, before, after, data)
}

func (s *Service) appendFor(ctx context.Context, tx ports.AuditTx, inc domain.Incident, et domain.EntityType, entityID string,
	t domain.EventType, actor domain.Actor, note string, before, after, data map[string]any) error {
	meta := domain.RequestMetaFrom(ctx)
	_, err := tx.AppendHistory(ctx, domain.HistoryEvent{
		Type: t, EntityType: et, EntityID: entityID, IncidentID: inc.ID, Actor: actor,
		At: s.clock.Now().UTC(), Note: note, Before: before, After: after, Data: data,
		RequestID: meta.RequestID, Instance: meta.Instance,
	})
	return err
}

func (s *Service) publish(ctx context.Context, tx ports.AuditTx, topic string, inc domain.Incident, ev domain.EventType,
	from domain.Status, reason string, actor domain.Actor) error {
	payload, err := json.Marshal(domain.IncidentEvent{
		IncidentID: inc.ID, Event: ev, From: from, To: inc.Status, Severity: inc.Severity,
		Service: inc.Service, Reason: reason, Actor: actor, At: s.clock.Now().UTC(),
	})
	if err != nil {
		return err
	}
	return tx.Enqueue(ctx, domain.OutboxMessage{Topic: topic, Key: string(inc.ID), Payload: payload})
}

func checkVersion(inc domain.Incident, expected *int) error {
	if expected != nil && *expected != inc.Version {
		return domain.ErrConcurrentUpdate(string(inc.ID), inc.Status, inc.Version)
	}
	return nil
}

func requireReason(reason, what string) error {
	switch r := strings.TrimSpace(reason); {
	case r == "":
		return domain.ErrValidation("reason", "is required: "+what)
	case len(r) > maxReasonLen:
		return domain.ErrValidation("reason", fmt.Sprintf("must be at most %d characters", maxReasonLen))
	}
	return nil
}

func wrongStatus(inc domain.Incident, what, hint string) *domain.Error {
	return &domain.Error{
		Code:    domain.CodeInvalidTransition,
		Message: fmt.Sprintf("%s is not possible while %s is %s", what, inc.ID, inc.Status),
		Detail:  fmt.Sprintf("the incident stays %s; %s", inc.Status, hint),
		Context: map[string]any{"current_status": string(inc.Status)},
	}
}
