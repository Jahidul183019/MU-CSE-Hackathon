package ports

import (
	"context"

	"chabagan/internal/core/domain"
)

// IncidentCommand is the driving port. The HTTP API, the worker and the agent all
// change incidents only through it. Every method validates in the order the
// statement requires (Section 12): fields, then identifiers, then authorization,
// then state preconditions. Idempotency is handled before authorization, at the edge.
type IncidentCommand interface {
	Declare(ctx context.Context, cmd DeclareIncident) (domain.Incident, error)
	Transition(ctx context.Context, cmd TransitionIncident) (domain.Incident, error)
	ChangeSeverity(ctx context.Context, cmd ChangeSeverity) (domain.Incident, error)
	RecordVerification(ctx context.Context, cmd RecordVerification) (domain.Incident, domain.Verification, error)
	Close(ctx context.Context, cmd CloseIncident) (domain.Incident, domain.Closure, error)
	Reopen(ctx context.Context, cmd ReopenIncident) (domain.Incident, error)
	RecordReplay(ctx context.Context, cmd RecordReplay) error
	RunFixtureAgent(ctx context.Context, cmd FixtureAgentRun) (domain.HistoryEvent, error)
	SetOwnership(ctx context.Context, cmd SetOwnership) (domain.Incident, error)
	RecordDecision(ctx context.Context, cmd RecordDecision) (domain.HistoryEvent, error)

	Get(ctx context.Context, id domain.IncidentID) (IncidentView, error)
	List(ctx context.Context, f IncidentFilter) (IncidentPage, error)
	History(ctx context.Context, f HistoryFilter) ([]domain.HistoryEvent, error)
}

type FixtureAgentRun struct {
	IncidentID      domain.IncidentID
	Actor           domain.Actor
	ExpectedVersion int
	Command         string
	Route           string
	Digest          string
	PolicyVersion   int
	Observation     map[string]any
	DurationMS      int64
	Note            string
}

// DeclareIncident creates an incident in DETECTED (detector or human).
type DeclareIncident struct {
	Title      string
	Service    string
	Route      string
	Severity   domain.Severity
	Reason     string // why this severity; written to severity_changed
	Source     domain.IncidentSource
	ScenarioID string
	Summary    string
	Labels     map[string]string
	Actor      domain.Actor
}

// TransitionIncident moves an incident along the lifecycle.
// Via names the command performing the move ("" means a generic transition).
// Some moves are reserved for a specific command, for example closure.
type TransitionIncident struct {
	IncidentID      domain.IncidentID
	Intermediate    domain.Status // optional checked first move in the same transaction
	To              domain.Status
	Reason          string
	Via             string
	Event           domain.EventType // optional override, e.g. cause_declined
	Data            map[string]any
	ExpectedVersion *int
	Actor           domain.Actor
}

// ChangeSeverity sets severity, with a mandatory reason.
type ChangeSeverity struct {
	IncidentID      domain.IncidentID
	Severity        domain.Severity
	Reason          string
	ExpectedVersion *int
	Actor           domain.Actor
}

// RecordVerification records whether the indicator recovered (only in VERIFYING).
// A verification that did not recover returns the incident to PLANNING.
type RecordVerification struct {
	IncidentID      domain.IncidentID
	Recovered       bool
	CauseRemoved    bool
	SymptomResolved bool
	Reason          string
	SLIAfter        *float64
	ExpectedVersion *int
	Actor           domain.Actor
}

// CloseIncident is a human closing a verified incident, with the budget consumed.
type CloseIncident struct {
	IncidentID             domain.IncidentID
	RecoveryNote           string
	BudgetConsumedFailures int64
	BudgetConsumedPercent  float64
	ExpectedVersion        *int
	Actor                  domain.Actor
}

// ReopenIncident sends a resolved incident back to ATTRIBUTING, keeping its closure.
type ReopenIncident struct {
	IncidentID      domain.IncidentID
	Reason          string
	ExpectedVersion *int
	Actor           domain.Actor
}

// RecordReplay records that a duplicate submission was suppressed (action_replayed).
type RecordReplay struct {
	IncidentID     domain.IncidentID
	IdempotencyKey string
	Operation      string // e.g. "POST /incidents/{id}/actions"
	IsAction       bool
	Actor          domain.Actor
}

// IncidentView is the incident detail: current state plus its recorded decisions.
type IncidentView struct {
	Incident      domain.Incident       `json:"incident"`
	Verifications []domain.Verification `json:"verifications"`
	Closures      []domain.Closure      `json:"closures"`
	AllowedNext   []domain.Status       `json:"allowed_next"`
}

// SetOwnership takes over (or releases) an incident's automation (R15).
type SetOwnership struct {
	IncidentID      domain.IncidentID
	Release         bool
	Note            string
	ExpectedVersion *int
	Actor           domain.Actor
}

// RecordDecision appends a history event that does not move the lifecycle.
type RecordDecision struct {
	IncidentID domain.IncidentID
	Event      domain.EventType
	Entity     domain.EntityType
	EntityID   string
	Note       string
	Before     map[string]any
	After      map[string]any
	Data       map[string]any
	Actor      domain.Actor
}
