package workflow_test

import (
	"context"
	"strings"
	"testing"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/remediation"
	"chabagan/internal/core/workflow"
)

var all = []string{"A", "B", "C", "D", "E", "F", "G", "H"}

// R1 / Appendix A.3: both indicator paths agree on every scenario.
func TestMetricPathAgreesWithRequestPath(t *testing.T) {
	e := newEnv(t)
	for _, sc := range all {
		o, _, _, _, err := e.wf.Observe(context.Background(), sc)
		if err != nil {
			t.Fatal(err)
		}
		if !o.MetricPath.Available || !o.MetricPath.Agrees {
			t.Errorf("%s: metric path %v/%v disagrees with request path %d/%d (%s)", sc, o.MetricPath.VisibleErrors, o.MetricPath.VisibleTotal,
				o.Indicator.Requests.VisibleErrors, o.Indicator.Requests.Visible, o.MetricPath.Mismatch)
		}
	}
}

// R3: severity and blast radius follow the statement.
func TestSeverityAndBlastRadius(t *testing.T) {
	want := map[string]struct {
		sev   domain.Severity
		scope string
		pages bool
	}{
		"A": {domain.SeveritySEV1, "edge-path", true},
		"B": {domain.SeveritySEV2, "canary", false},
		"E": {domain.SeveritySEV2, "pod", false},
		"H": {domain.SeveritySEV1, "edge-path", true},
	}
	e := newEnv(t)
	for sc, w := range want {
		o, _, _, _, err := e.wf.Observe(context.Background(), sc)
		if err != nil {
			t.Fatal(err)
		}
		if o.Blast.Severity.Severity != w.sev || o.Blast.Scope != w.scope || o.Indicator.Pages != w.pages || o.Blast.Severity.Reason == "" {
			t.Errorf("%s: got %s/%s pages=%v (%s), want %s/%s pages=%v", sc, o.Blast.Severity.Severity, o.Blast.Scope, o.Indicator.Pages,
				o.Blast.Severity.Reason, w.sev, w.scope, w.pages)
		}
	}
}

// R2-R6 end to end on A: attribution, held plan, distinct 409, named approval,
// idempotent execution, server-measured verification, computed budget.
func TestScenarioAFullChain(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	inc := e.inject("A")
	inc, data, err := e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	if err != nil || inc.Status != domain.StatusAttributed || data["cause"] == nil {
		t.Fatalf("attribute: %s %v %v", inc.Status, data, err)
	}
	inc, data, err = e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version))
	if err != nil || inc.Status != domain.StatusAwaitingApproval {
		t.Fatalf("plan: %s %v", inc.Status, err)
	}
	plan := data["fixture_plan"].(remediation.Plan)
	rec, _ := plan.Find(plan.Recommended)
	if rec.Kind != domain.ActionRollBack || len(rec.Sets) == 0 || plan.Actions[0].Kind == domain.ActionRestart {
		t.Fatalf("recommended rung %s, first %s", rec.Kind, plan.Actions[0].Kind)
	}
	if len(plan.RuledOut) == 0 {
		t.Fatal("restart/scale of the caller must be ruled out with a reason")
	}
	exec := workflow.ExecuteCmd{IncidentID: inc.ID, Version: inc.Version, ActionID: plan.ID, IdempotencyKey: "a-1", Actor: bot}
	if _, _, err := e.wf.Execute(ctx, exec); code(err) != domain.CodeRecentHumanChange {
		t.Fatalf("agent execution before approval: want RECENT_HUMAN_CHANGE, got %v", err)
	}
	if _, _, err := e.wf.Execute(ctx, workflow.ExecuteCmd{IncidentID: inc.ID, Version: inc.Version, ActionID: plan.ID, Actor: bot}); code(err) != domain.CodeValidation {
		t.Fatalf("missing Idempotency-Key: want VALIDATION first, got %v", err)
	}
	if _, _, err := e.wf.DecidePlan(ctx, workflow.DecideCmd{IncidentID: inc.ID, Version: inc.Version, Decision: "approved", ActionID: plan.ID, Actor: sre}); code(err) != domain.CodeForbidden {
		t.Fatalf("SRE approval: want FORBIDDEN, got %v", err)
	}
	inc, _, err = e.wf.DecidePlan(ctx, workflow.DecideCmd{IncidentID: inc.ID, Version: inc.Version, Decision: "approved", ActionID: plan.ID, Note: "checked", Actor: platform})
	if err != nil || inc.Status != domain.StatusExecuting {
		t.Fatalf("approve: %s %v", inc.Status, err)
	}
	exec.Version = inc.Version
	inc, data, err = e.wf.Execute(ctx, exec)
	if err != nil || inc.Status != domain.StatusVerifying {
		t.Fatalf("execute: %s %v", inc.Status, err)
	}
	after := data["simulated_after"].(map[string]string)
	for _, s := range rec.Sets {
		if after[s.Field] != s.To {
			t.Fatalf("applied %v, want %s=%s", after, s.Field, s.To)
		}
	}
	exec.Version = inc.Version
	if _, replay, err := e.wf.Execute(ctx, exec); err != nil || replay["replayed"] != true {
		t.Fatalf("replay must return the original outcome once: %v %v", replay, err)
	}
	inc, res, err := e.wf.Verify(ctx, workflow.VerifyCmd{IncidentID: inc.ID, Version: inc.Version, Actor: sre})
	if err != nil || !res.CauseRemoved || !res.SymptomResolved || res.Label != "simulated" {
		t.Fatalf("verify: %+v %v", res, err)
	}
	failures, pct, ok := e.wf.Budget(ctx, inc.ID)
	if !ok || failures != 4260 || pct <= 0 {
		t.Fatalf("budget: %d %.2f %v", failures, pct, ok)
	}
	actions, _ := e.wf.Actions(ctx, inc.ID)
	executed := 0
	for _, a := range actions {
		if a.Type == domain.EventActionExecuted {
			executed++
		}
	}
	if executed != 1 {
		t.Fatalf("executed %d times, want exactly once", executed)
	}
	rv, err := e.wf.Review(ctx, inc.ID)
	if err != nil || !strings.Contains(rv.Markdown, "Timeline") || len(rv.Decisions) == 0 {
		t.Fatalf("review: %v", err)
	}
}

// F: a declared emergency by a human is proposed and held, never executed.
func TestScenarioFHoldsForTheEmergencyOwner(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	inc := e.inject("F")
	inc, _, _ = e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	inc, data, err := e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version))
	if err != nil || inc.Status != domain.StatusAwaitingApproval || data["guard"] != "emergency-record" {
		t.Fatalf("F: %s guard=%v %v", inc.Status, data["guard"], err)
	}
	plan := data["fixture_plan"].(remediation.Plan)
	_, _, err = e.wf.Execute(ctx, workflow.ExecuteCmd{IncidentID: inc.ID, Version: inc.Version, ActionID: plan.ID, IdempotencyKey: "f-1", Actor: bot})
	if code(err) != domain.CodeRecentHumanChange {
		t.Fatalf("F agent execution: want RECENT_HUMAN_CHANGE, got %v", err)
	}
}

// G: a self-healing controller owns the object: refused and escalated, twin predicts flap.
func TestScenarioGRefusesUnderSelfHeal(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	inc := e.inject("G")
	inc, _, _ = e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	preds, err := e.wf.Twin(ctx, inc.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	flap := false
	for _, p := range preds {
		flap = flap || p.FlapExpected
	}
	if !flap {
		t.Fatalf("twin must predict the controller revert: %+v", preds)
	}
	inc, data, err := e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version))
	if err != nil || inc.Status != domain.StatusEscalated || data["guard"] != "self-heal-owner" {
		t.Fatalf("G: %s guard=%v %v", inc.Status, data["guard"], err)
	}
	if rows, _ := data["contention_evidence"].([]map[string]any); len(rows) < 2 {
		t.Fatalf("G must carry the controller contention evidence: %v", data["contention_evidence"])
	}
}

// H: the earlier rollback did not restore service: no automatic retry, escalate.
func TestScenarioHEscalatesWithoutRetry(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	inc := e.inject("H")
	inc, _, _ = e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	inc, data, err := e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version))
	if err != nil || inc.Status != domain.StatusEscalated || data["guard"] != "remediation-failed" || data["automatic_retries"] != 0 {
		t.Fatalf("H: %s guard=%v retries=%v %v", inc.Status, data["guard"], data["automatic_retries"], err)
	}
}

// Declines: B-E must not be attributed to a configuration change.
func TestNoAttributionWithoutEvidence(t *testing.T) {
	ctx := context.Background()
	for _, sc := range []string{"B", "C", "D", "E"} {
		e := newEnv(t)
		inc := e.inject(sc)
		inc, data, err := e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
		if err != nil || inc.Status != domain.StatusNeedsReview || data["decline"] == nil {
			t.Errorf("%s: %s %v %v", sc, inc.Status, data, err)
		}
	}
}

// The kill switch stops an approved action; releasing it lets it run once.
func TestKillSwitchStopsApprovedAction(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	inc := e.inject("A")
	inc, _, _ = e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	inc, data, _ := e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version))
	plan := data["fixture_plan"].(remediation.Plan)
	inc, _, _ = e.wf.DecidePlan(ctx, workflow.DecideCmd{IncidentID: inc.ID, Version: inc.Version, Decision: "approved", ActionID: plan.ID, Actor: platform})
	if err := e.wf.SetKillSwitch(ctx, platform, true); err != nil {
		t.Fatal(err)
	}
	exec := workflow.ExecuteCmd{IncidentID: inc.ID, Version: inc.Version, ActionID: plan.ID, IdempotencyKey: "k-1", Actor: sre}
	if _, _, err := e.wf.Execute(ctx, exec); code(err) != domain.CodeForbidden {
		t.Fatalf("kill switch on: want FORBIDDEN, got %v", err)
	}
	if err := e.wf.SetKillSwitch(ctx, platform, false); err != nil {
		t.Fatal(err)
	}
	if inc, _, err := e.wf.Execute(ctx, exec); err != nil || inc.Status != domain.StatusVerifying {
		t.Fatalf("after release: %v", err)
	}
	if err := e.wf.SetAutonomy(ctx, bot, 3); code(err) != domain.CodeForbidden {
		t.Fatalf("an agent must not raise its own autonomy: %v", err)
	}
}

// An edited approval executes the edited value, and the edit is recorded.
func TestEditedApprovalExecutesTheEdit(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	inc := e.inject("A")
	inc, _, _ = e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	inc, data, _ := e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version))
	plan := data["fixture_plan"].(remediation.Plan)
	rec, _ := plan.Find(plan.Recommended)
	field := rec.Sets[0].Field
	inc, _, err := e.wf.DecidePlan(ctx, workflow.DecideCmd{IncidentID: inc.ID, Version: inc.Version, Decision: "edited", ActionID: rec.ID,
		Note: "restore a little higher", Sets: []remediation.Set{{Field: field, To: "250"}}, Actor: platform})
	if err != nil || inc.Status != domain.StatusExecuting {
		t.Fatalf("edit: %v", err)
	}
	_, out, err := e.wf.Execute(ctx, workflow.ExecuteCmd{IncidentID: inc.ID, Version: inc.Version, ActionID: rec.ID, IdempotencyKey: "e-1", Actor: sre})
	if err != nil || out["simulated_after"].(map[string]string)[field] != "250" {
		t.Fatalf("edited execution: %v %v", out["simulated_after"], err)
	}
}

// R14: calibration is measured on every scenario.
func TestCalibration(t *testing.T) {
	c, err := newEnv(t).wf.Calibrate(context.Background())
	if err != nil || c.Label != "measured" || c.Scenarios != 8 || c.AttributionPrecision != 1 || c.CorrectAbstentionRate != 1 || c.EvidencePathValidity != 1 {
		t.Fatalf("%+v %v", c, err)
	}
}

// GET /revisions and /evidence resolve every cited ID.
func TestRevisionsAndEvidence(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	revs := e.wf.Revisions(ctx, workflow.RevisionFilter{Object: "DestinationRule/ledger-service"})
	if len(revs) == 0 || revs[0].Author == "" || revs[0].Message == "" {
		t.Fatalf("revisions: %+v", revs)
	}
	for _, id := range []string{"LOG-A1", "MET-A4", "SPN-A3"} {
		if recs, err := e.wf.EvidenceRecords(ctx, id); err != nil || len(recs) == 0 {
			t.Fatalf("evidence %s: %v", id, err)
		}
	}
	if _, err := e.wf.EvidenceRecords(ctx, "NOPE-1"); code(err) != domain.CodeNotFound {
		t.Fatalf("unknown evidence: %v", err)
	}
}
