// Package remediation builds the recovery plan from the ordered ladder (R4) and turns
// approved actions into idempotent commands (R5). Every action carries an idempotency
// class, a reversibility assessment, a blast radius, a ladder level and the autonomy it
// needs; the safety chain then decides whether it may run.
package remediation

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"chabagan/internal/core/attribution"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/safety"
)

// Rung describes one ladder level (plan PDF §6.5 table).
type Rung struct {
	Rank       int                     `json:"rank"`
	Kind       domain.ActionKind       `json:"kind"`
	Class      domain.IdempotencyClass `json:"idempotency_class"`
	Reversible bool                    `json:"reversible"`
	Autonomy   domain.AutonomyLevel    `json:"-"`
	Reversal   string                  `json:"reversibility"`
}

// Ladder is the ordered recovery ladder, least to most invasive.
var Ladder = []Rung{
	{1, domain.ActionRetryWithBackoff, domain.Idempotent, true, domain.L3Act, "stop retrying; capped attempts with jitter"},
	{2, domain.ActionRefresh, domain.Idempotent, true, domain.L3Act, "re-sync is a no-op when the desired state is unchanged"},
	{3, domain.ActionCircuitBreak, domain.Idempotent, true, domain.L3Act, "set the breaker state back"},
	{4, domain.ActionFallBack, domain.Idempotent, true, domain.L3Act, "route back to the primary"},
	{5, domain.ActionRollBack, domain.Idempotent, true, domain.L3Act, "set the field back to the current value (field-level, through Git)"},
	{6, domain.ActionScale, domain.NonIdempotent, true, domain.L2Approve, "set replicas back"},
	{7, domain.ActionRestart, domain.NonIdempotent, true, domain.L1Suggest, "none needed, but every restart leaves a different world"},
	{8, domain.ActionQuarantine, domain.NonIdempotent, false, domain.L2Approve, "partly: the pod is replaced"},
	{9, domain.ActionEscalate, domain.Idempotent, true, domain.L0Observe, "hand-over only"},
}

// RungOf returns the ladder rung for a kind.
func RungOf(k domain.ActionKind) (Rung, bool) {
	for _, r := range Ladder {
		if r.Kind == k {
			return r, true
		}
	}
	return Rung{}, false
}

// Set is one field set to a value (declarative, so applying it twice changes nothing).
type Set struct {
	Field string `json:"field"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// Action is one proposed step of a plan.
type Action struct {
	ID               string                  `json:"id"`
	Rank             int                     `json:"ladder_rank"`
	Kind             domain.ActionKind       `json:"ladder_level"`
	Target           string                  `json:"target"`
	Repository       string                  `json:"repository,omitempty"`
	Path             string                  `json:"path,omitempty"`
	Sets             []Set                   `json:"sets,omitempty"`
	Class            domain.IdempotencyClass `json:"idempotency_class"`
	Reversible       bool                    `json:"reversible"`
	Reversibility    string                  `json:"reversibility"`
	BlastRadius      string                  `json:"blast_radius"`
	RequiredAutonomy string                  `json:"required_autonomy"`
	Expected         string                  `json:"expected_effect"`
	Recommended      bool                    `json:"recommended"`
	Reason           string                  `json:"reason"`
	Safety           safety.Decision         `json:"safety"`
	Key              string                  `json:"idempotency_key,omitempty"`
}

// Plan is the proposed ladder plan. ID, Changes and Checks keep the console's shape.
type Plan struct {
	ID            string               `json:"id"`
	IncidentID    domain.IncidentID    `json:"incident_id"`
	PolicyVersion int                  `json:"policy_version"`
	Actions       []Action             `json:"actions"`
	Recommended   string               `json:"recommended_action"`
	Outcome       string               `json:"outcome"` // awaiting_approval | executable | refused
	Blocker       *domain.GuardResult  `json:"blocker,omitempty"`
	RuledOut      []string             `json:"ruled_out"`
	Changes       []domain.ChangeEvent `json:"changes"`
	Checks        []string             `json:"checks"`
	Edited        bool                 `json:"edited,omitempty"`
	EditNote      string               `json:"edit_note,omitempty"`
}

// Input is what the planner needs.
type Input struct {
	IncidentID       domain.IncidentID
	IncidentVersion  int
	Cause            *attribution.Cause
	Changes          []domain.ChangeEvent // when no cause was confirmed: the target changes, if any
	Controllers      []domain.Controller
	Attempt          *domain.RemediationAttempt
	Now              time.Time
	HoldFor          time.Duration
	EmergencyPattern string
	Autonomy         domain.AutonomyLevel
	KillSwitch       bool
	PolicyVersion    int
	Caller           string
}

// Build creates the ladder plan and runs the safety chain on every action. The
// recommended action is the least invasive one expected to restore the indicator.
func Build(in Input) Plan {
	p := Plan{ID: fmt.Sprintf("%s-rollback-v%d", in.IncidentID, in.IncidentVersion), IncidentID: in.IncidentID,
		PolicyVersion: in.PolicyVersion, RuledOut: []string{}}
	changes := in.Changes
	target, repo, path, route := "", "", "", ""
	if in.Cause != nil {
		changes = in.Cause.Changes
	}
	if len(changes) > 0 {
		target = changes[0].ObjectKind + "/" + changes[0].ObjectName
		repo, path = changes[0].Repository, changes[0].Path
	}
	if in.Caller != "" {
		route = in.Caller + " -> " + strings.TrimPrefix(target, "DestinationRule/")
	}
	var sets []Set
	for _, c := range changes {
		sets = append(sets, Set{Field: c.Field, From: c.CurrentValue, To: c.PreviousValue})
	}
	p.Changes = changes

	mk := func(kind domain.ActionKind, tgt, blast, expected, reason string, s []Set) Action {
		r, _ := RungOf(kind)
		a := Action{ID: fmt.Sprintf("ACT-%d-%s", r.Rank, kind), Rank: r.Rank, Kind: kind, Target: tgt, Repository: repo, Path: path,
			Sets: s, Class: r.Class, Reversible: r.Reversible, Reversibility: r.Reversal, BlastRadius: blast,
			RequiredAutonomy: r.Autonomy.String(), Expected: expected, Reason: reason}
		a.Key = Key(in.IncidentID, a)
		return a
	}
	if target != "" && len(sets) > 0 {
		p.Actions = append(p.Actions,
			mk(domain.ActionRetryWithBackoff, "route "+route, "single-route",
				"no recovery: the pool limit rejects retries too, and retries add load", "least invasive, but does not touch the cause", nil),
			mk(domain.ActionRefresh, "GitOps sync "+repo, "single-object",
				"no recovery: re-syncing re-applies the same limit from Git", "safe, but the bad value is in Git", nil),
			mk(domain.ActionCircuitBreak, "route "+route, "single-route",
				"contains the failure; user requests still fail fast", "limits the damage while a human decides", nil),
			mk(domain.ActionRollBack, target, "single-object",
				"restores the previous limits; the overflow counter should stop and the indicator recover",
				"field-level revert of exactly the attributed change, written as set-value", sets),
		)
	}
	p.Actions = append(p.Actions, mk(domain.ActionEscalate, "on-call human", "single-object",
		"a human owns the outcome", "always available", nil))
	if in.Caller != "" {
		p.RuledOut = append(p.RuledOut,
			fmt.Sprintf("restart %s: it is the reporting caller, not the broken thing; restarting adds load to a pool that is already short", in.Caller),
			fmt.Sprintf("scale %s: the limit is enforced per caller sidecar; scaling does not change the field that was cut", in.Caller))
	}

	ctx := safety.Context{Changes: changes, Controllers: in.Controllers, Attempt: in.Attempt, Now: in.Now, HoldFor: in.HoldFor,
		EmergencyPattern: in.EmergencyPattern, Autonomy: in.Autonomy, KillSwitch: in.KillSwitch}
	for i := range p.Actions {
		a := &p.Actions[i]
		r, _ := RungOf(a.Kind)
		ctx.Action = safety.Action{Kind: a.Kind, Target: a.Target, Repository: repo, Path: path, Class: a.Class,
			Reversible: a.Reversible, BlastRadius: a.BlastRadius, Required: r.Autonomy}
		a.Safety = safety.Evaluate(safety.DefaultChain(), ctx)
	}
	recommended := -1
	for i, a := range p.Actions {
		if a.Kind == domain.ActionRollBack {
			recommended = i
		}
	}
	if recommended < 0 {
		recommended = len(p.Actions) - 1
	}
	p.Actions[recommended].Recommended = true
	rec := p.Actions[recommended]
	p.Recommended = rec.ID
	switch rec.Safety.Verdict {
	case domain.VerdictRefuse:
		p.Outcome = "refused"
	case domain.VerdictHold:
		p.Outcome = "awaiting_approval"
	default:
		p.Outcome = "executable"
	}
	p.Blocker = rec.Safety.Blocker
	for _, r := range rec.Safety.Results {
		p.Checks = append(p.Checks, fmt.Sprintf("%s: %s - %s", r.Guard, r.Verdict, r.Reason))
	}
	return p
}

// Find returns the action with the ID.
func (p Plan) Find(id string) (Action, bool) {
	for _, a := range p.Actions {
		if a.ID == id {
			return a, true
		}
	}
	return Action{}, false
}

// Key is the action's idempotency key: sha256(incident|action|target|field=to...).
// Two submissions of the same action produce one effect.
func Key(incident domain.IncidentID, a Action) string {
	parts := []string{string(incident), string(a.Kind), a.Target}
	sets := append([]Set(nil), a.Sets...)
	sort.Slice(sets, func(i, j int) bool { return sets[i].Field < sets[j].Field })
	for _, s := range sets {
		parts = append(parts, s.Field+"="+s.To)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:16])
}

// Commands turns an action into declarative Remediation commands, one per field.
func Commands(incident domain.IncidentID, planID string, a Action, actor domain.Actor, dryRun bool) []domain.ActionCommand {
	var out []domain.ActionCommand
	for _, s := range a.Sets {
		out = append(out, domain.ActionCommand{IncidentID: incident, PlanID: planID, ActionID: a.ID, Kind: a.Kind, Target: a.Target,
			Field: s.Field, FromValue: s.From, ToValue: s.To, DryRun: dryRun, IdempotencyKey: a.Key + ":" + s.Field, Actor: actor})
	}
	if len(out) == 0 {
		out = append(out, domain.ActionCommand{IncidentID: incident, PlanID: planID, ActionID: a.ID, Kind: a.Kind, Target: a.Target,
			DryRun: dryRun, IdempotencyKey: a.Key, Actor: actor})
	}
	return out
}
