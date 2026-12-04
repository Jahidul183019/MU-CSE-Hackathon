// Package lifecycle is the incident state machine (statement Section 9, State pattern).
//
// One table lists every legal move. A move that is not in the table cannot happen,
// whoever asks. Each rule also states:
//   - which history event the move writes;
//   - whether a reason is mandatory;
//   - whether only a human may make the move;
//   - whether the move is reserved for a specific command. For example, only the
//     closure command may reach RESOLVED, because it must first check that a
//     verification and a closure record exist.
package lifecycle

import (
	"fmt"
	"strings"

	"chabagan/internal/core/domain"
)

// Commands that own reserved moves.
const (
	ViaAttribution      = "attribution" // ATTRIBUTING -> ATTRIBUTED needs an attribution record
	ViaPlan             = "plan"        // PLANNING -> AWAITING_APPROVAL | EXECUTING needs a plan
	ViaApproval         = "approval"    // AWAITING_APPROVAL -> EXECUTING | NEEDS_REVIEW needs a decision
	ViaFixtureExecution = "fixture_execution"
	ViaVerification     = "verification" // VERIFYING -> PLANNING needs a failed verification
	ViaClosure          = "closure"      // VERIFYING -> RESOLVED needs verification + closure
	ViaReopen           = "reopen"       // RESOLVED -> ATTRIBUTING keeps the closure
)

// Rule is one legal move.
type Rule struct {
	From        domain.Status
	To          domain.Status
	Event       domain.EventType
	NeedsReason bool
	HumanOnly   bool
	Via         string // "" means any caller may use the generic transition
}

var rules = []Rule{
	{From: domain.StatusDetected, To: domain.StatusAttributing, Event: domain.EventStatusChanged},

	{From: domain.StatusAttributing, To: domain.StatusAttributed, Event: domain.EventCauseAttributed, Via: ViaAttribution},
	{From: domain.StatusAttributing, To: domain.StatusNeedsReview, Event: domain.EventReviewRequested, NeedsReason: true},

	{From: domain.StatusAttributed, To: domain.StatusPlanning, Event: domain.EventStatusChanged},
	// An operator rejects a generated attribution (FR-A8).
	{From: domain.StatusAttributed, To: domain.StatusNeedsReview, Event: domain.EventReviewRequested, NeedsReason: true, HumanOnly: true},

	{From: domain.StatusNeedsReview, To: domain.StatusAttributing, Event: domain.EventStatusChanged, NeedsReason: true, HumanOnly: true},
	{From: domain.StatusNeedsReview, To: domain.StatusEscalated, Event: domain.EventIncidentEscalated, NeedsReason: true, Via: ViaPlan},

	{From: domain.StatusPlanning, To: domain.StatusAwaitingApproval, Event: domain.EventApprovalRequested, Via: ViaPlan},
	{From: domain.StatusPlanning, To: domain.StatusExecuting, Event: domain.EventStatusChanged, Via: ViaPlan},
	{From: domain.StatusPlanning, To: domain.StatusEscalated, Event: domain.EventIncidentEscalated, NeedsReason: true},

	{From: domain.StatusAwaitingApproval, To: domain.StatusExecuting, Event: domain.EventStatusChanged, Via: ViaApproval},
	{From: domain.StatusAwaitingApproval, To: domain.StatusNeedsReview, Event: domain.EventReviewRequested, NeedsReason: true, Via: ViaApproval},
	{From: domain.StatusAwaitingApproval, To: domain.StatusEscalated, Event: domain.EventIncidentEscalated, NeedsReason: true}, // approval timeout: never auto-approve

	{From: domain.StatusExecuting, To: domain.StatusVerifying, Event: domain.EventStatusChanged},
	{From: domain.StatusExecuting, To: domain.StatusEscalated, Event: domain.EventIncidentEscalated, NeedsReason: true},

	{From: domain.StatusVerifying, To: domain.StatusResolved, Event: domain.EventIncidentResolved, HumanOnly: true, Via: ViaClosure},
	{From: domain.StatusVerifying, To: domain.StatusPlanning, Event: domain.EventVerificationFailed, NeedsReason: true, Via: ViaVerification},
	{From: domain.StatusVerifying, To: domain.StatusEscalated, Event: domain.EventIncidentEscalated, NeedsReason: true},

	{From: domain.StatusEscalated, To: domain.StatusPlanning, Event: domain.EventIncidentResumed, NeedsReason: true, HumanOnly: true},

	{From: domain.StatusResolved, To: domain.StatusAttributing, Event: domain.EventIncidentReopened, NeedsReason: true, HumanOnly: true, Via: ViaReopen},
}

// Machine answers "may this incident move from A to B, by this actor, through this command?".
type Machine struct {
	byFrom map[domain.Status][]Rule
}

// New builds the machine from the rule table.
func New() *Machine {
	m := &Machine{byFrom: make(map[domain.Status][]Rule)}
	for _, r := range rules {
		m.byFrom[r.From] = append(m.byFrom[r.From], r)
	}
	return m
}

// Rules returns a copy of the full table (for docs and the UI).
func Rules() []Rule { return append([]Rule(nil), rules...) }

// Next lists every status reachable from s, through any command.
func (m *Machine) Next(s domain.Status) []domain.Status {
	out := make([]domain.Status, 0, len(m.byFrom[s]))
	for _, r := range m.byFrom[s] {
		out = append(out, r.To)
	}
	return out
}

// GenericNext lists statuses reachable from s through the generic transition
// (no reserved command). The UI uses this list to offer buttons.
func (m *Machine) GenericNext(s domain.Status) []domain.Status {
	out := []domain.Status{}
	for _, r := range m.byFrom[s] {
		if r.Via == "" {
			out = append(out, r.To)
		}
	}
	return out
}

// Check validates a move and returns its rule. Errors:
//   - INVALID_TRANSITION: the move is not in the table, or it is reserved for
//     another command. The error names the current status and the allowed moves.
//   - FORBIDDEN: the move is human-only and the actor is not a human.
//   - VALIDATION: the move needs a reason and none was given.
func (m *Machine) Check(from, to domain.Status, via string, actor domain.Actor, reason string) (Rule, error) {
	var rule *Rule
	for i := range m.byFrom[from] {
		if m.byFrom[from][i].To == to {
			rule = &m.byFrom[from][i]
			break
		}
	}
	if rule == nil {
		return Rule{}, invalid(from, to, m.Next(from), fmt.Sprintf("%s cannot move to %s", from, to))
	}
	if rule.Via != via {
		if rule.Via != "" {
			return Rule{}, invalid(from, to, m.Next(from),
				fmt.Sprintf("%s -> %s is only made by the %s command, which checks its preconditions", from, to, rule.Via))
		}
		// A command may also perform a generic move (e.g. attribution declining to NEEDS_REVIEW).
	}
	if rule.HumanOnly && !actor.IsHuman() {
		return Rule{}, &domain.Error{
			Code:    domain.CodeForbidden,
			Message: fmt.Sprintf("%s -> %s must be made by a human", from, to),
			Detail:  "the agent and the system may propose this move; a person must make it",
			Context: map[string]any{"current_status": string(from), "requested": string(to), "your_role": string(actor.Role)},
		}
	}
	if rule.NeedsReason && strings.TrimSpace(reason) == "" {
		return Rule{}, domain.ErrValidation("reason", fmt.Sprintf("is required to move %s -> %s", from, to))
	}
	return *rule, nil
}

func invalid(from, to domain.Status, allowed []domain.Status, msg string) *domain.Error {
	names := make([]string, len(allowed))
	for i, s := range allowed {
		names[i] = string(s)
	}
	return &domain.Error{
		Code:    domain.CodeInvalidTransition,
		Message: msg,
		Detail:  fmt.Sprintf("the incident stays %s; allowed from here: %s", from, strings.Join(names, ", ")),
		Context: map[string]any{"current_status": string(from), "requested": string(to), "allowed": names},
	}
}
