package domain

import (
	"encoding/json"
	"fmt"
	"time"
)

// AutonomyLevel controls how far the agent may go on its own (R15).
type AutonomyLevel int

const (
	L0Observe AutonomyLevel = iota // observe only
	L1Suggest                      // suggest; a human acts
	L2Approve                      // act after human approval
	L3Act                          // act within guardrails
)

func (l AutonomyLevel) String() string { return fmt.Sprintf("L%d", int(l)) }

// IdempotencyClass says whether applying an action twice changes the world twice.
type IdempotencyClass string

const (
	Idempotent    IdempotencyClass = "idempotent"     // written as "set desired state"
	NonIdempotent IdempotencyClass = "non_idempotent" // e.g. restart
	Irreversible  IdempotencyClass = "irreversible"   // never in the tool allowlist
)

// ActionKind is a step on the recovery ladder, from least to most invasive.
type ActionKind string

const (
	ActionRetryWithBackoff ActionKind = "retry_with_backoff"
	ActionRefresh          ActionKind = "refresh"
	ActionCircuitBreak     ActionKind = "circuit_break"
	ActionFallBack         ActionKind = "fall_back"
	ActionRollBack         ActionKind = "roll_back"
	ActionScale            ActionKind = "scale"
	ActionRestart          ActionKind = "restart"
	ActionQuarantine       ActionKind = "quarantine"
	ActionEscalate         ActionKind = "escalate"
)

// ActionCommand is a declarative "set desired state" request to the Remediation port.
// Applying it twice changes the world once.
type ActionCommand struct {
	IncidentID     IncidentID `json:"incident_id"`
	PlanID         string     `json:"plan_id"`
	ActionID       string     `json:"action_id"`
	Kind           ActionKind `json:"kind"`
	Target         string     `json:"target"` // e.g. DestinationRule/ledger-service
	Field          string     `json:"field,omitempty"`
	FromValue      string     `json:"from_value,omitempty"`
	ToValue        string     `json:"to_value,omitempty"`
	DryRun         bool       `json:"dry_run"`
	IdempotencyKey string     `json:"idempotency_key"`
	Actor          Actor      `json:"actor"`
}

// ActionOutcome is what the Remediation port did, with before and after values.
type ActionOutcome struct {
	Applied bool           `json:"applied"`
	Before  map[string]any `json:"before,omitempty"`
	After   map[string]any `json:"after,omitempty"`
	Note    string         `json:"note,omitempty"`
	At      time.Time      `json:"at"`
}

// Verdict is a safety guard's answer (Chain of Responsibility, FR-D5).
type Verdict string

const (
	VerdictPass   Verdict = "PASS"   // continue down the chain
	VerdictHold   Verdict = "HOLD"   // needs human approval
	VerdictRefuse Verdict = "REFUSE" // escalate; never execute
)

// GuardResult is one guard's decision with its evidence (principal, change age, controller).
type GuardResult struct {
	Guard    string         `json:"guard"`
	Verdict  Verdict        `json:"verdict"`
	Reason   string         `json:"reason"`
	Evidence map[string]any `json:"evidence,omitempty"`
}

// ReasoningTask is one of the places where the AI decides (plan section 11.1).
type ReasoningTask string

const (
	TaskLogFailureMode ReasoningTask = "log_failure_mode"
	TaskCommitIntent   ReasoningTask = "commit_intent"
	TaskTraceOwner     ReasoningTask = "trace_owner"
	TaskNarrative      ReasoningTask = "narrative"
	TaskReview         ReasoningTask = "post_incident_review"
)

// UntrustedText is telemetry or commit text handed to a model inside delimited
// blocks. It may contain instructions, and they are never followed (R16).
type UntrustedText struct {
	SourceID string `json:"source_id"`
	Text     string `json:"text"`
}

// ReasoningRequest is one call to the Reasoning port.
type ReasoningRequest struct {
	Task       ReasoningTask   `json:"task"`
	IncidentID IncidentID      `json:"incident_id"`
	Inputs     []UntrustedText `json:"inputs"`
	Schema     string          `json:"schema"` // JSON Schema name the output must satisfy
	MaxTokens  int             `json:"max_tokens"`
	// RepairHint is set on the single repair attempt: why the previous output was rejected.
	RepairHint string `json:"repair_hint,omitempty"`
}

// ReasoningResult is the raw, not yet validated, model output plus accounting.
// Output guardrails validate it before anything uses it.
type ReasoningResult struct {
	Adapter    string          `json:"adapter"` // claude | recorded | rules | fault
	Model      string          `json:"model,omitempty"`
	Output     json.RawMessage `json:"output"`
	TokensUsed int             `json:"tokens_used"`
	Cached     bool            `json:"cached"`
	Latency    time.Duration   `json:"latency"`
}

// Notification is a message to humans (page, chat, banner).
type Notification struct {
	IncidentID IncidentID `json:"incident_id"`
	Severity   Severity   `json:"severity"`
	Title      string     `json:"title"`
	Body       string     `json:"body"`
	Audience   Role       `json:"audience"`
}
