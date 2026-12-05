package workflow

import (
	"context"
	"errors"
	"maps"

	"chabagan/internal/core/domain"
)

// reviewOnAIOutage puts the record in manual review when no reasoning adapter produced
// a usable answer (statement Section 13: "a controlled AI failure leaves the original
// observations available and the record in manual review"; Section 7: preserve the
// input and mark the record for manual review).
//
// The observations and the existing history are untouched: the move is one recorded
// transition to NEEDS_REVIEW with the reason. The caller still gets the AI_UNAVAILABLE
// error with the input preserved, now carrying the status the incident was left in. Any
// other error, or an incident already in review, is returned unchanged. If the
// transition itself fails (for example a concurrent update), the original error is
// returned and the incident stays as it was.
func (w *Workflow) reviewOnAIOutage(ctx context.Context, l loaded, intermediate domain.Status, actor domain.Actor, aiErr error) error {
	var de *domain.Error
	if !errors.As(aiErr, &de) || de.Code != domain.CodeAIUnavailable || l.inc.Status == domain.StatusNeedsReview {
		return aiErr
	}
	inc, err := w.transition(ctx, l, intermediate, domain.StatusNeedsReview, "", domain.EventCauseDeclined,
		"AI processing unavailable ("+de.Message+"); the observations are preserved and the incident needs manual review",
		map[string]any{"declined_by": "ai_unavailable", "input_preserved": true, "ai_error": de.Message}, actor)
	if err != nil {
		return aiErr
	}
	out := *de
	out.Context = maps.Clone(de.Context)
	if out.Context == nil {
		out.Context = map[string]any{}
	}
	out.Context["input_preserved"] = true
	out.Context["current_status"] = string(inc.Status)
	out.Context["incident_version"] = inc.Version
	return &out
}
