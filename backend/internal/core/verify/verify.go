// Package verify decides whether a remediation worked (R5/R6/R12). Recovery is
// observed, not assumed: the post-action window is recomputed from telemetry with the
// same detection engine, and two facts are recorded separately: the cause was removed
// (the configuration is back and its mechanism counter stopped) and the symptom
// resolved (the user-visible indicator is back inside the objective).
//
// The post-action telemetry here is simulated by the world model: the failures the
// attributed mechanism explains (the overflow counter) stop when the cause is removed;
// every other failure stays. Results carry the label "simulated" (statement §14D).
package verify

import (
	"fmt"

	"chabagan/internal/core/attribution"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/evidence"
)

// Result is one verification.
type Result struct {
	Label                  string  `json:"label"` // simulated
	CauseRemoved           bool    `json:"cause_removed"`
	SymptomResolved        bool    `json:"symptom_resolved"`
	Recovered              bool    `json:"recovered"`
	PreErrorRate           float64 `json:"pre_error_rate"`
	PostErrorRate          float64 `json:"post_error_rate"`
	PostSLI                float64 `json:"post_sli"`
	PostBurn               float64 `json:"post_burn"`
	Objective              float64 `json:"objective"`
	MechanismCounter       string  `json:"mechanism_counter,omitempty"`
	MechanismBefore        float64 `json:"mechanism_before"`
	MechanismAfter         float64 `json:"mechanism_after"`
	ResidualErrors         int     `json:"residual_errors"`
	BudgetConsumedFailures int64   `json:"budget_consumed_failures"`
	BudgetConsumedPercent  float64 `json:"budget_consumed_percent"`
	Reason                 string  `json:"reason"`
}

// Evaluate recomputes the indicator after the applied values. applied maps each field
// to the value now in place (from the executed action's after-values).
func Evaluate(pre detect.Indicator, b evidence.Bundle, cause *attribution.Cause, applied map[string]string) Result {
	r := Result{Label: "simulated", PreErrorRate: pre.VisibleErrorRate, Objective: pre.Objective,
		BudgetConsumedFailures: int64(pre.Requests.VisibleErrors)}
	if pre.Budget.Total > 0 {
		r.BudgetConsumedPercent = float64(pre.Requests.VisibleErrors) / pre.Budget.Total * 100
	}
	removed := cause != nil && len(cause.Changes) > 0
	if cause != nil {
		for _, c := range cause.Changes {
			if applied[c.Field] != c.PreviousValue {
				removed = false
			}
		}
	}
	if b.RemediationAttempt != nil {
		removed = false // the prior revision is itself broken (H)
	}
	mechanism := 0.0
	if cause != nil && cause.DistinguishingMetric != "" {
		r.MechanismCounter = cause.DistinguishingMetric
		mechanism, _ = b.Metric(cause.DistinguishingMetric, nil)
	}
	r.MechanismBefore = mechanism
	r.MechanismAfter = mechanism
	residual := float64(pre.Requests.VisibleErrors)
	if removed {
		r.MechanismAfter = 0
		residual = max(0, residual-mechanism)
	}
	r.CauseRemoved = removed && r.MechanismAfter == 0
	r.ResidualErrors = int(residual)
	if pre.Requests.Visible > 0 {
		r.PostErrorRate = residual / float64(pre.Requests.Visible)
	}
	r.PostSLI = 1 - r.PostErrorRate
	allowed := 1 - pre.Objective
	if allowed > 0 {
		r.PostBurn = r.PostErrorRate / allowed
	}
	r.SymptomResolved = r.PostSLI >= pre.Objective
	lowest := 0.0
	for i, t := range pre.Tiers {
		if i == 0 || t.Factor < lowest {
			lowest = t.Factor
		}
	}
	if lowest > 0 && r.PostBurn >= lowest {
		r.SymptomResolved = false
	}
	r.Recovered = r.SymptomResolved
	switch {
	case r.CauseRemoved && r.SymptomResolved:
		r.Reason = fmt.Sprintf("cause removed (%s %.0f -> 0) and symptom resolved: user-visible error rate %.2f%% -> %.2f%%, SLI %.3f%% >= objective %.3f%%",
			r.MechanismCounter, r.MechanismBefore, r.PreErrorRate*100, r.PostErrorRate*100, r.PostSLI*100, pre.Objective*100)
	case r.CauseRemoved:
		r.Reason = fmt.Sprintf("cause removed, symptom persists: %d failures not explained by %s remain (%.2f%%, %.1fx burn); back to planning",
			r.ResidualErrors, r.MechanismCounter, r.PostErrorRate*100, r.PostBurn)
	case b.RemediationAttempt != nil:
		r.Reason = "the earlier remediation did not restore service (" + b.RemediationAttempt.Note + "); the indicator is still burning"
	default:
		r.Reason = fmt.Sprintf("cause not removed: the attributed values are not in place; user-visible error rate stays %.2f%%", r.PostErrorRate*100)
	}
	return r
}
