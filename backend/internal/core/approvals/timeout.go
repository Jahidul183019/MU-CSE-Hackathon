// Package approvals enforces the approval timeout (statement Section 20, R15: "An
// approval request that times out escalates; it never auto-approves").
//
// The worker's leader runs Escalator on a schedule. Every incident that has waited in
// AWAITING_APPROVAL longer than the timeout is moved to ESCALATED through the
// IncidentCommand port, with the reason recorded and the expected version checked, so
// a human approval that lands at the same moment wins or loses cleanly and nothing is
// ever approved or executed by the timeout.
package approvals

import (
	"context"
	"errors"
	"fmt"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// Guard names the policy in the recorded escalation.
const Guard = "policy.approval_timeout"

// Escalator escalates approval requests older than Timeout.
type Escalator struct {
	Incidents ports.IncidentCommand
	Timeout   time.Duration // <= 0 disables the escalator
	Now       func() time.Time
	PageSize  int // default 100
	MaxPages  int // bounds one run; default 20
}

// Escalation is one incident the run escalated.
type Escalation struct {
	IncidentID domain.IncidentID `json:"incident_id"`
	Waited     time.Duration     `json:"waited"`
}

// Run escalates every overdue approval request once. It is idempotent: an incident
// already escalated is no longer AWAITING_APPROVAL and is not touched again. A conflict
// with a concurrent human decision is skipped, not reported as an error.
func (e Escalator) Run(ctx context.Context) ([]Escalation, error) {
	if e.Timeout <= 0 || e.Incidents == nil {
		return nil, nil
	}
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	size, pages := e.PageSize, e.MaxPages
	if size <= 0 {
		size = 100
	}
	if pages <= 0 {
		pages = 20
	}
	var out []Escalation
	var errs []error
	var cursor int64
	for p := 0; p < pages; p++ {
		page, err := e.Incidents.List(ctx, ports.IncidentFilter{Status: domain.StatusAwaitingApproval, Limit: size, Cursor: cursor})
		if err != nil {
			return out, err
		}
		for _, inc := range page.Items {
			if inc.Status != domain.StatusAwaitingApproval {
				continue
			}
			since, err := e.requestedAt(ctx, inc)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			waited := now().Sub(since)
			if waited < e.Timeout {
				continue
			}
			v := inc.Version
			_, err = e.Incidents.Transition(ctx, ports.TransitionIncident{
				IncidentID: inc.ID, To: domain.StatusEscalated, Event: domain.EventIncidentEscalated,
				Reason: fmt.Sprintf("approval request timed out: no decision after %s (timeout %s); never auto-approved, a human owns the outcome",
					waited.Truncate(time.Second), e.Timeout),
				Data: map[string]any{"guard": Guard, "approval_timeout": e.Timeout.String(), "waited_seconds": int64(waited.Seconds()),
					"requested_at": since.UTC().Format(time.RFC3339), "auto_approved": false},
				ExpectedVersion: &v,
				Actor:           domain.SystemActor("approval-timeout"),
			})
			if err != nil {
				if lostRace(err) {
					continue // a human decided at the same moment; their decision stands
				}
				errs = append(errs, fmt.Errorf("escalate %s: %w", inc.ID, err))
				continue
			}
			out = append(out, Escalation{IncidentID: inc.ID, Waited: waited})
		}
		if page.NextCursor == 0 || len(page.Items) == 0 {
			break
		}
		cursor = page.NextCursor
	}
	return out, errors.Join(errs...)
}

// requestedAt is when the incident last entered AWAITING_APPROVAL: the newest
// approval_requested event, or the incident's last update when there is none.
func (e Escalator) requestedAt(ctx context.Context, inc domain.Incident) (time.Time, error) {
	events, err := e.Incidents.History(ctx, ports.HistoryFilter{IncidentID: inc.ID, Limit: 1000})
	if err != nil {
		return time.Time{}, fmt.Errorf("history of %s: %w", inc.ID, err)
	}
	var at time.Time
	for _, ev := range events {
		if ev.Type == domain.EventApprovalRequested && ev.At.After(at) {
			at = ev.At
		}
	}
	if at.IsZero() {
		at = inc.UpdatedAt
	}
	return at, nil
}

func lostRace(err error) bool {
	var de *domain.Error
	if !errors.As(err, &de) {
		return false
	}
	switch de.Code {
	case domain.CodeConcurrentUpdate, domain.CodeInvalidTransition:
		return true
	}
	return false
}
