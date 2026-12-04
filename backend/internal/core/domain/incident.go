package domain

import (
	"encoding/json"
	"fmt"
	"time"
)

// IncidentID is derived from a database sequence ("INC-0001"). IDs are never hard-coded.
type IncidentID string

// FormatIncidentID builds an incident ID from its sequence number.
func FormatIncidentID(seq int64) IncidentID { return IncidentID(fmt.Sprintf("INC-%04d", seq)) }

// IncidentSource records how an incident came to exist.
type IncidentSource string

const (
	SourceDetector IncidentSource = "detector" // the OBSERVE stage (burn ladder fired)
	SourceManual   IncidentSource = "manual"   // declared by a human
	SourceSeed     IncidentSource = "seed"     // demo seed, labelled as such everywhere
)

// Incident is the current-state projection of an incident. Its history is the
// source of truth for every decision.
//
// Status is processing and lifecycle state. Decision state (what a human decided)
// lives on attributions, approvals, verifications and closures. A generated
// attribution is not a confirmed cause (statement Section 9).
type Incident struct {
	ID               IncidentID        `json:"id"`
	Seq              int64             `json:"-"`
	Title            string            `json:"title"`
	Service          string            `json:"service"`
	Route            string            `json:"route,omitempty"`
	Severity         Severity          `json:"severity"`
	Status           Status            `json:"status"`
	Source           IncidentSource    `json:"source"`
	ScenarioID       string            `json:"scenario_id,omitempty"`
	Summary          string            `json:"summary,omitempty"`
	EscalationReason string            `json:"escalation_reason,omitempty"`
	ReviewReason     string            `json:"review_reason,omitempty"`
	Labels           map[string]string `json:"labels,omitempty"`
	ReopenCount      int               `json:"reopen_count"`
	Version          int               `json:"version"`
	DetectedAt       time.Time         `json:"detected_at"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

// Verification records whether recovery happened. Cause removed and symptom
// resolved are separate facts (R12: scenario M removes the cause while the symptom persists).
type Verification struct {
	ID              int64      `json:"id"`
	IncidentID      IncidentID `json:"incident_id"`
	Recovered       bool       `json:"recovered"`
	CauseRemoved    bool       `json:"cause_removed"`
	SymptomResolved bool       `json:"symptom_resolved"`
	Reason          string     `json:"reason,omitempty"`
	SLIAfter        *float64   `json:"sli_after,omitempty"`
	RecordedBy      Actor      `json:"recorded_by"`
	RecordedAt      time.Time  `json:"recorded_at"`
}

// Closure is a human's decision to close an incident. A reopen keeps the closure
// and marks it reopened. It is never deleted.
type Closure struct {
	ID                     int64      `json:"id"`
	IncidentID             IncidentID `json:"incident_id"`
	ClosedBy               Actor      `json:"closed_by"`
	RecoveryNote           string     `json:"recovery_note"`
	BudgetConsumedFailures int64      `json:"budget_consumed_failures"`
	BudgetConsumedPercent  float64    `json:"budget_consumed_percent"`
	ClosedAt               time.Time  `json:"closed_at"`
	ReopenedAt             *time.Time `json:"reopened_at,omitempty"`
	ReopenReason           string     `json:"reopen_reason,omitempty"`
}

// OutboxMessage is a domain event written in the same transaction as the state change
// that caused it (Transactional Outbox). The worker delivers it at least once, and
// consumers are idempotent.
type OutboxMessage struct {
	ID        int64           `json:"id"`
	Topic     string          `json:"topic"`
	Key       string          `json:"key"`
	Payload   json.RawMessage `json:"payload"`
	Attempts  int             `json:"attempts"`
	CreatedAt time.Time       `json:"created_at"`
}

// Outbox topics published by the incident core.
const (
	TopicIncidentDetected        = "incident.detected"
	TopicIncidentStatusChanged   = "incident.status_changed"
	TopicIncidentSeverityChanged = "incident.severity_changed"
	TopicIncidentVerified        = "incident.verified"
	TopicIncidentResolved        = "incident.resolved"
	TopicIncidentEscalated       = "incident.escalated"
	TopicIncidentReopened        = "incident.reopened"
)

// IncidentEvent is the payload of every incident.* outbox message.
type IncidentEvent struct {
	IncidentID IncidentID `json:"incident_id"`
	Event      EventType  `json:"event"`
	From       Status     `json:"from,omitempty"`
	To         Status     `json:"to"`
	Severity   Severity   `json:"severity"`
	Service    string     `json:"service"`
	Reason     string     `json:"reason,omitempty"`
	Actor      Actor      `json:"actor"`
	At         time.Time  `json:"at"`
}
