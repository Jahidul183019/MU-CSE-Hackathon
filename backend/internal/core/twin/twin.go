// Package twin is the Pre-Flight Twin: before anything runs, it predicts what an action
// would do to the indicator and whether a self-healing controller would revert it and
// make the system flap. Every prediction is labelled "simulated".
package twin

import (
	"fmt"

	"chabagan/internal/core/attribution"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/evidence"
	"chabagan/internal/core/remediation"
	"chabagan/internal/core/verify"
)

// Prediction is the twin's answer for one action.
type Prediction struct {
	Label              string  `json:"label"`
	ActionID           string  `json:"action_id"`
	Kind               string  `json:"ladder_level"`
	Target             string  `json:"target"`
	PreErrorRate       float64 `json:"pre_error_rate"`
	PredictedErrorRate float64 `json:"predicted_error_rate"`
	PredictedSLI       float64 `json:"predicted_sli"`
	Recovers           bool    `json:"recovers"`
	RevertedBy         string  `json:"reverted_by,omitempty"`
	RevertWithinSec    int     `json:"revert_within_seconds,omitempty"`
	FlapExpected       bool    `json:"flap_expected"`
	Note               string  `json:"note"`
}

// Predict simulates one action against the observed window.
func Predict(pre detect.Indicator, b evidence.Bundle, cause *attribution.Cause, a remediation.Action) Prediction {
	p := Prediction{Label: "simulated", ActionID: a.ID, Kind: string(a.Kind), Target: a.Target, PreErrorRate: pre.VisibleErrorRate,
		PredictedErrorRate: pre.VisibleErrorRate, PredictedSLI: 1 - pre.VisibleErrorRate}
	for _, c := range b.Controllers {
		if c.SelfHeal && a.Kind != domain.ActionEscalate {
			p.RevertedBy, p.RevertWithinSec, p.FlapExpected = c.Name, c.RevertWithinSeconds, len(a.Sets) > 0
		}
	}
	if a.Kind != domain.ActionRollBack || len(a.Sets) == 0 {
		p.Note = "no change to the indicator expected: " + a.Expected
		return p
	}
	applied := map[string]string{}
	for _, s := range a.Sets {
		applied[s.Field] = s.To
	}
	v := verify.Evaluate(pre, b, cause, applied)
	p.PredictedErrorRate, p.PredictedSLI, p.Recovers = v.PostErrorRate, v.PostSLI, v.Recovered
	p.Note = v.Reason
	if p.FlapExpected {
		p.Recovers = false
		p.Note = fmt.Sprintf("%s would revert the out-of-band change within %ds (Git still holds the bad value): the indicator would alternate between %.2f%% and %.2f%%",
			p.RevertedBy, p.RevertWithinSec, v.PostErrorRate*100, pre.VisibleErrorRate*100)
	}
	return p
}
