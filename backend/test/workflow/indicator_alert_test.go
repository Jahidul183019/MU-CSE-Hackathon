package workflow_test

import (
	"context"
	"strings"
	"testing"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
	"chabagan/internal/core/remediation"
	"chabagan/internal/core/selfobs"
	"chabagan/internal/core/workflow"
)

func burning(t *testing.T, e *env, id domain.IncidentID) (bool, string) {
	t.Helper()
	ctx := context.Background()
	view, err := e.inc.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	events, err := e.inc.History(ctx, ports.HistoryFilter{IncidentID: id, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	return selfobs.IndicatorBurning(view.Incident, events)
}

// §14B alert 1 on the real chain: scenario A's indicator burns above the page threshold
// from detection until the recovery is verified; scenario B (a failing canary, users
// unaffected) never crosses it.
func TestIndicatorBurnFollowsTheIncident(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	inc := e.inject("A")
	if ok, detail := burning(t, e, inc.ID); !ok || !strings.Contains(detail, "tier 1") || !strings.Contains(detail, string(inc.ID)) {
		t.Fatalf("A must burn above the page threshold: %v %q", ok, detail)
	}

	inc, _, err := e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	if err != nil {
		t.Fatal(err)
	}
	inc, data, err := e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version))
	if err != nil {
		t.Fatal(err)
	}
	plan := data["fixture_plan"].(remediation.Plan)
	inc, _, err = e.wf.DecidePlan(ctx, workflow.DecideCmd{IncidentID: inc.ID, Version: inc.Version, Decision: "approved", ActionID: plan.ID, Note: "ok", Actor: platform})
	if err != nil {
		t.Fatal(err)
	}
	inc, _, err = e.wf.Execute(ctx, workflow.ExecuteCmd{IncidentID: inc.ID, Version: inc.Version, ActionID: plan.ID, IdempotencyKey: "ind-1", Actor: bot})
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := burning(t, e, inc.ID); !ok {
		t.Fatal("an executed action is not a recovery: the indicator still burns until verified")
	}
	if _, _, err = e.wf.Verify(ctx, workflow.VerifyCmd{IncidentID: inc.ID, Version: inc.Version, Actor: sre}); err != nil {
		t.Fatal(err)
	}
	if ok, detail := burning(t, e, inc.ID); ok {
		t.Fatalf("after a verified recovery the alert must clear: %q", detail)
	}

	e = newEnv(t)
	b := e.inject("B")
	if ok, detail := burning(t, e, b.ID); ok {
		t.Fatalf("B (canary only) must not cross the page threshold: %q", detail)
	}
}
