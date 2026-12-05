package workflow_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"chabagan/internal/core/approvals"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/remediation"
	"chabagan/internal/core/workflow"
)

// incidentClock is the fixed clock newEnv gives the incident service: the time the
// approval request is recorded at.
var incidentClock = time.Date(2026, 12, 3, 20, 5, 0, 0, time.UTC)

// awaitingApproval drives scenario A to AWAITING_APPROVAL (the plan is held for a human).
func awaitingApproval(t *testing.T, e *env) (domain.Incident, remediation.Plan) {
	t.Helper()
	ctx := context.Background()
	inc := e.inject("A")
	inc, _, err := e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	if err != nil {
		t.Fatal(err)
	}
	inc, data, err := e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version))
	if err != nil || inc.Status != domain.StatusAwaitingApproval {
		t.Fatalf("plan: %s %v", inc.Status, err)
	}
	return inc, data["fixture_plan"].(remediation.Plan)
}

// R15 (statement Section 20): "An approval request that times out escalates; it never
// auto-approves."
func TestApprovalTimeoutEscalatesAndNeverApproves(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	inc, plan := awaitingApproval(t, e)
	at := func(d time.Duration) func() time.Time { return func() time.Time { return incidentClock.Add(d) } }
	esc := approvals.Escalator{Incidents: e.inc, Timeout: 10 * time.Minute}

	// Inside the timeout nothing happens.
	esc.Now = at(9*time.Minute + 59*time.Second)
	if done, err := esc.Run(ctx); err != nil || len(done) != 0 {
		t.Fatalf("before the timeout: escalated %v, err %v", done, err)
	}
	if v, _ := e.inc.Get(ctx, inc.ID); v.Incident.Status != domain.StatusAwaitingApproval {
		t.Fatalf("before the timeout the request must keep waiting: %s", v.Incident.Status)
	}

	// At the timeout the incident is escalated, with the reason and the policy recorded.
	esc.Now = at(10 * time.Minute)
	done, err := esc.Run(ctx)
	if err != nil || len(done) != 1 || done[0].IncidentID != inc.ID {
		t.Fatalf("at the timeout: escalated %v, err %v", done, err)
	}
	view, _ := e.inc.Get(ctx, inc.ID)
	if view.Incident.Status != domain.StatusEscalated {
		t.Fatalf("status %s, want ESCALATED", view.Incident.Status)
	}
	evs := historyOf(t, e, inc.ID, domain.EventIncidentEscalated)
	if len(evs) != 1 || !strings.Contains(evs[0].Note, "never auto-approved") || evs[0].Actor.ID != "approval-timeout" {
		t.Fatalf("the escalation must be recorded with its reason and the system actor: %+v", evs)
	}

	// Never auto-approves: nothing executed, and a late approval is refused, not applied.
	if n := len(historyOf(t, e, inc.ID, domain.EventActionExecuted)); n != 0 {
		t.Fatalf("the timeout executed %d actions", n)
	}
	_, _, err = e.wf.DecidePlan(ctx, workflow.DecideCmd{IncidentID: inc.ID, Version: view.Incident.Version, Decision: "approved",
		ActionID: plan.ID, Note: "late", Actor: platform})
	if err == nil {
		t.Fatal("an approval after the timeout must be refused")
	}
	if v, _ := e.inc.Get(ctx, inc.ID); v.Incident.Status != domain.StatusEscalated {
		t.Fatalf("a late approval must leave the incident escalated: %s", v.Incident.Status)
	}

	// Idempotent: the next scan finds nothing to do and records nothing.
	if done, err := esc.Run(ctx); err != nil || len(done) != 0 {
		t.Fatalf("second run: %v %v", done, err)
	}
	if n := len(historyOf(t, e, inc.ID, domain.EventIncidentEscalated)); n != 1 {
		t.Fatalf("escalated %d times, want once", n)
	}
}

func TestApprovalTimeoutLeavesDecidedAndDisabledAlone(t *testing.T) {
	ctx := context.Background()

	// A request a human already approved is not touched, however old.
	e := newEnv(t)
	inc, plan := awaitingApproval(t, e)
	inc, _, err := e.wf.DecidePlan(ctx, workflow.DecideCmd{IncidentID: inc.ID, Version: inc.Version, Decision: "approved",
		ActionID: plan.ID, Note: "checked", Actor: platform})
	if err != nil || inc.Status != domain.StatusExecuting {
		t.Fatalf("approve: %s %v", inc.Status, err)
	}
	esc := approvals.Escalator{Incidents: e.inc, Timeout: 10 * time.Minute, Now: func() time.Time { return incidentClock.Add(24 * time.Hour) }}
	if done, err := esc.Run(ctx); err != nil || len(done) != 0 {
		t.Fatalf("an approved incident must not be escalated: %v %v", done, err)
	}

	// A zero timeout disables the escalator.
	e = newEnv(t)
	inc, _ = awaitingApproval(t, e)
	esc = approvals.Escalator{Incidents: e.inc, Timeout: 0, Now: func() time.Time { return incidentClock.Add(24 * time.Hour) }}
	if done, err := esc.Run(ctx); err != nil || len(done) != 0 {
		t.Fatalf("disabled escalator acted: %v %v", done, err)
	}
	if v, _ := e.inc.Get(ctx, inc.ID); v.Incident.Status != domain.StatusAwaitingApproval {
		t.Fatalf("disabled escalator moved the incident: %s", v.Incident.Status)
	}
}
