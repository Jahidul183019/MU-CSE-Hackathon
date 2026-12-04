package domain

import (
	"context"
	"time"
)

// EventType names a decision written to the append-only history (statement Section 9).
type EventType string

// Required event types (statement Section 9, "Minimum history fields").
const (
	EventIncidentDetected  EventType = "incident_detected"
	EventIndicatorComputed EventType = "indicator_computed"
	EventCauseAttributed   EventType = "cause_attributed"
	EventCauseDeclined     EventType = "cause_declined"
	EventSeverityChanged   EventType = "severity_changed"
	EventPlanProposed      EventType = "plan_proposed"
	EventApprovalRequested EventType = "approval_requested"
	EventActionExecuted    EventType = "action_executed"
	EventActionReplayed    EventType = "action_replayed"
	EventActionRefused     EventType = "action_refused"
	EventRecoveryVerified  EventType = "recovery_verified"
	EventIncidentResolved  EventType = "incident_resolved"
	EventIncidentEscalated EventType = "incident_escalated"
)

// Additional event types the platform writes for its own transitions and refusals.
const (
	EventStatusChanged      EventType = "status_changed"
	EventReviewRequested    EventType = "review_requested"
	EventVerificationFailed EventType = "verification_failed"
	EventIncidentResumed    EventType = "incident_resumed"
	EventIncidentReopened   EventType = "incident_reopened"
	EventTransitionRefused  EventType = "transition_refused"
	EventClosureRefused     EventType = "closure_refused"
	EventRequestReplayed    EventType = "request_replayed"
	EventIncidentSeeded     EventType = "incident_seeded"
)

// EntityType is the kind of record a history event is about.
type EntityType string

const (
	EntityIncident     EntityType = "incident"
	EntityAttribution  EntityType = "attribution"
	EntityPlan         EntityType = "plan"
	EntityAction       EntityType = "action"
	EntityApproval     EntityType = "approval"
	EntityVerification EntityType = "verification"
	EntityClosure      EntityType = "closure"
	EntityConfig       EntityType = "config"
)

// HistoryEvent is one meaningful decision: event type, timestamp, actor or role,
// affected record ID, and a note or before/after values. Events are never updated
// or deleted. The database enforces this with a trigger.
type HistoryEvent struct {
	ID         int64          `json:"id"`
	Type       EventType      `json:"event_type"`
	EntityType EntityType     `json:"entity_type"`
	EntityID   string         `json:"entity_id"`
	IncidentID IncidentID     `json:"incident_id,omitempty"`
	Actor      Actor          `json:"actor"`
	At         time.Time      `json:"at"`
	Note       string         `json:"note,omitempty"`
	Before     map[string]any `json:"before,omitempty"`
	After      map[string]any `json:"after,omitempty"`
	Data       map[string]any `json:"data,omitempty"`
	RequestID  string         `json:"request_id,omitempty"`
	Instance   string         `json:"instance,omitempty"`
}

// RequestMeta ties a decision to the request and the API instance that made it, so
// the audit trail shows the failover between instances.
type RequestMeta struct {
	RequestID string
	Instance  string
}

type requestMetaKey struct{}

// WithRequestMeta stores request metadata in the context.
func WithRequestMeta(ctx context.Context, m RequestMeta) context.Context {
	return context.WithValue(ctx, requestMetaKey{}, m)
}

// RequestMetaFrom reads request metadata from the context. It returns zero values when absent.
func RequestMetaFrom(ctx context.Context) RequestMeta {
	m, _ := ctx.Value(requestMetaKey{}).(RequestMeta)
	return m
}
