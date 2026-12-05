package workflow_test

// Replay tests on event history (statement §19, Event Sourcing + CQRS): every
// incident's decision state is rebuilt from its append-only history and must equal the
// stored record after every step of the real chains, including escalation, resume,
// takeover, severity change, closure and reopen.

import (
	"context"
	"math/rand"
	"testing"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/incident"
	"chabagan/internal/core/ports"
	"chabagan/internal/core/remediation"
	"chabagan/internal/core/workflow"
)

func replayed(t *testing.T, e *env, id domain.IncidentID, step string) incident.Replay {
	t.Helper()
	r, err := e.inc.(*incident.Service).Replay(context.Background(), id)
	if err != nil {
		t.Fatalf("%s: replay %s: %v", step, id, err)
	}
	if !r.Match {
		t.Fatalf("%s: state rebuilt from %d events differs from the stored record\nstored:  %+v\nrebuilt: %+v", step, r.Events, r.Stored, r.Rebuilt)
	}
	return r
}

func TestHistoryReplayRebuildsTheFullChain(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	inc := e.inject("A")
	replayed(t, e, inc.ID, "detected")

	inc, _, err := e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	if err != nil {
		t.Fatal(err)
	}
	replayed(t, e, inc.ID, "attributed")

	inc, data, err := e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version))
	if err != nil {
		t.Fatal(err)
	}
	replayed(t, e, inc.ID, "planned")
	plan := data["fixture_plan"].(remediation.Plan)

	// a refused agent execution and a refused SRE approval change nothing
	_, _, _ = e.wf.Execute(ctx, workflow.ExecuteCmd{IncidentID: inc.ID, Version: inc.Version, ActionID: plan.ID, IdempotencyKey: "r-0", Actor: bot})
	_, _, _ = e.wf.DecidePlan(ctx, workflow.DecideCmd{IncidentID: inc.ID, Version: inc.Version, Decision: "approved", ActionID: plan.ID, Actor: sre})
	replayed(t, e, inc.ID, "after refusals")

	inc, _, err = e.wf.DecidePlan(ctx, workflow.DecideCmd{IncidentID: inc.ID, Version: inc.Version, Decision: "approved", ActionID: plan.ID, Note: "checked", Actor: platform})
	if err != nil {
		t.Fatal(err)
	}
	replayed(t, e, inc.ID, "approved")

	exec := workflow.ExecuteCmd{IncidentID: inc.ID, Version: inc.Version, ActionID: plan.ID, IdempotencyKey: "r-1", Actor: bot}
	inc, _, err = e.wf.Execute(ctx, exec)
	if err != nil {
		t.Fatal(err)
	}
	exec.Version = inc.Version
	if _, _, err := e.wf.Execute(ctx, exec); err != nil { // replay: recorded, no second effect
		t.Fatal(err)
	}
	replayed(t, e, inc.ID, "executed and replayed")

	inc, _, err = e.wf.Verify(ctx, workflow.VerifyCmd{IncidentID: inc.ID, Version: inc.Version, Actor: sre})
	if err != nil {
		t.Fatal(err)
	}
	replayed(t, e, inc.ID, "verified")

	failures, pct, _ := e.wf.Budget(ctx, inc.ID)
	v := inc.Version
	inc, _, err = e.inc.Close(ctx, ports.CloseIncident{IncidentID: inc.ID, RecoveryNote: "restored", BudgetConsumedFailures: failures,
		BudgetConsumedPercent: pct, ExpectedVersion: &v, Actor: sre})
	if err != nil {
		t.Fatal(err)
	}
	r := replayed(t, e, inc.ID, "resolved")
	if r.Rebuilt.Status != domain.StatusResolved {
		t.Fatalf("rebuilt status %s", r.Rebuilt.Status)
	}

	v = inc.Version
	inc, err = e.inc.Reopen(ctx, ports.ReopenIncident{IncidentID: inc.ID, Reason: "symptom came back", ExpectedVersion: &v, Actor: sre})
	if err != nil {
		t.Fatal(err)
	}
	r = replayed(t, e, inc.ID, "reopened")
	if r.Rebuilt.ReopenCount != 1 || r.Rebuilt.Status != domain.StatusAttributing {
		t.Fatalf("reopen not rebuilt: %+v", r.Rebuilt)
	}

	v = inc.Version
	if inc, err = e.inc.ChangeSeverity(ctx, ports.ChangeSeverity{IncidentID: inc.ID, Severity: domain.SeveritySEV2,
		Reason: "impact confined after the revert", ExpectedVersion: &v, Actor: sre}); err != nil {
		t.Fatal(err)
	}
	v = inc.Version
	if inc, err = e.inc.SetOwnership(ctx, ports.SetOwnership{IncidentID: inc.ID, Note: "I have it", ExpectedVersion: &v, Actor: sre}); err != nil {
		t.Fatal(err)
	}
	r = replayed(t, e, inc.ID, "severity changed and taken over")
	if r.Rebuilt.Severity != domain.SeveritySEV2 || r.Rebuilt.TakenOverBy != sre.ID {
		t.Fatalf("severity/takeover not rebuilt: %+v", r.Rebuilt)
	}
	v = inc.Version
	if inc, err = e.inc.SetOwnership(ctx, ports.SetOwnership{IncidentID: inc.ID, Release: true, Note: "handing back", ExpectedVersion: &v, Actor: sre}); err != nil {
		t.Fatal(err)
	}
	replayed(t, e, inc.ID, "released")
}

func TestHistoryReplayRebuildsEveryScenario(t *testing.T) {
	ctx := context.Background()
	for _, s := range []string{"A", "B", "C", "D", "E", "F", "G", "H"} {
		t.Run(s, func(t *testing.T) {
			e := newEnv(t)
			inc := e.inject(s)
			inc, _, err := e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
			if err == nil && inc.Status == domain.StatusAttributed || s == "H" { // H escalates at the plan step
				if planned, _, perr := e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version)); perr == nil {
					inc = planned
				}
			}
			r := replayed(t, e, inc.ID, s)
			if s == "H" {
				if r.Rebuilt.Status != domain.StatusEscalated || r.Rebuilt.EscalationReason == "" {
					t.Fatalf("H escalation not rebuilt: %+v", r.Rebuilt)
				}
				v := inc.Version
				inc, err = e.inc.Transition(ctx, ports.TransitionIncident{IncidentID: inc.ID, To: domain.StatusPlanning,
					Reason: "platform engineer takes it from here", ExpectedVersion: &v, Actor: platform})
				if err != nil {
					t.Fatal(err)
				}
				r = replayed(t, e, inc.ID, "H resumed")
				if r.Rebuilt.Status != domain.StatusPlanning || r.Rebuilt.EscalationReason == "" {
					t.Fatalf("resume must keep the escalation reason: %+v", r.Rebuilt)
				}
			}
		})
	}
}

// The projection is a pure fold: arrival order of the stored events does not matter,
// and a missing state-changing event is detected as a mismatch.
func TestHistoryReplayIsDeterministicAndDetectsAGap(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	inc := e.inject("A")
	inc, _, _ = e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	inc, _, _ = e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version))
	evs, err := e.inc.History(ctx, ports.HistoryFilter{IncidentID: inc.ID})
	if err != nil {
		t.Fatal(err)
	}
	want, err := incident.Project(evs)
	if err != nil {
		t.Fatal(err)
	}
	shuffled := append([]domain.HistoryEvent(nil), evs...)
	rand.New(rand.NewSource(20261203)).Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	if got, _ := incident.Project(shuffled); got != want {
		t.Fatalf("order changed the projection:\n%+v\n%+v", got, want)
	}

	// Drop the latest transition: later events carry absolute status and version, so the
	// last state-changing event is the one whose loss must show.
	last := -1
	for i, ev := range evs {
		if ev.After["status"] != nil && ev.Type != domain.EventIncidentDetected {
			last = i
		}
	}
	if last < 0 {
		t.Fatal("no transition in the history")
	}
	gap := append(append([]domain.HistoryEvent(nil), evs[:last]...), evs[last+1:]...)
	got, err := incident.Project(gap)
	if err != nil {
		t.Fatal(err)
	}
	if got == incident.ProjectionOf(inc) {
		t.Fatal("a history with a missing transition must not rebuild the stored state")
	}
	if _, err := incident.Project(evs[1:]); err == nil {
		t.Fatal("a history without incident_detected must be refused")
	}
}
