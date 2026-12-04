package incident_test

// These tests satisfy statement Section 14D: "at least one meaningful automated test
// that exercises a state transition and asserts on the resulting history".

import (
	"context"
	"testing"
	"time"

	"chabagan/internal/adapters/clock"
	"chabagan/internal/adapters/store/memory"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/incident"
	"chabagan/internal/core/lifecycle"
	"chabagan/internal/core/ports"
)

var (
	sre      = domain.Actor{ID: "sre-demo", Name: "Rahim", Role: domain.RoleSRE}
	platform = domain.Actor{ID: "platform-demo", Name: "Farhana", Role: domain.RolePlatformEngineer}
	agent    = domain.Actor{ID: "auto-agent", Role: domain.RoleAgent}
	owner    = domain.Actor{ID: "owner-demo", Role: domain.RoleServiceOwner}
)

type fixture struct {
	t     *testing.T
	ctx   context.Context
	store *memory.Store
	clock *clock.Fixed
	svc   *incident.Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st := memory.New()
	clk := clock.NewFixed(time.Date(2026, 12, 3, 20, 5, 0, 0, time.UTC))
	return &fixture{t: t, ctx: context.Background(), store: st, clock: clk, svc: incident.NewService(st, clk)}
}

func (f *fixture) declare() domain.Incident {
	f.t.Helper()
	inc, err := f.svc.Declare(f.ctx, ports.DeclareIncident{
		Title: "payments-api user-visible errors burning budget", Service: "payments-api",
		Severity: domain.SeveritySEV1, Reason: "tier-1 burn on 1h and 5m windows", Source: domain.SourceDetector, Actor: agent,
	})
	if err != nil {
		f.t.Fatalf("declare: %v", err)
	}
	return inc
}

// force moves an incident through the store, standing in for commands that other
// members build (attribution, plan, approval). It is used only to reach a starting state.
func (f *fixture) force(id domain.IncidentID, to domain.Status) {
	f.t.Helper()
	err := f.store.WithinTx(f.ctx, func(ctx context.Context, tx ports.AuditTx) error {
		inc, err := tx.LockIncident(ctx, id)
		if err != nil {
			return err
		}
		v := inc.Version
		inc.Status, inc.Version = to, v+1
		return tx.UpdateIncident(ctx, inc, v)
	})
	if err != nil {
		f.t.Fatalf("force: %v", err)
	}
}

func (f *fixture) history(id domain.IncidentID) []domain.HistoryEvent {
	f.t.Helper()
	h, err := f.svc.History(f.ctx, ports.HistoryFilter{IncidentID: id})
	if err != nil {
		f.t.Fatalf("history: %v", err)
	}
	return h
}

func last(h []domain.HistoryEvent) domain.HistoryEvent { return h[len(h)-1] }

func TestDeclareWritesDetectionAndSeverityHistory(t *testing.T) {
	f := newFixture(t)
	inc := f.declare()

	if inc.ID != "INC-0001" || inc.Status != domain.StatusDetected || inc.Version != 1 {
		t.Fatalf("unexpected incident %+v", inc)
	}
	h := f.history(inc.ID)
	if len(h) != 2 || h[0].Type != domain.EventIncidentDetected || h[1].Type != domain.EventSeverityChanged {
		t.Fatalf("want [incident_detected severity_changed], got %v", types(h))
	}
	if h[1].Note != "tier-1 burn on 1h and 5m windows" || h[1].Actor.ID != "auto-agent" {
		t.Errorf("severity_changed must carry the reason and the actor: %+v", h[1])
	}
	if out := f.store.Outbox(); len(out) != 1 || out[0].Topic != domain.TopicIncidentDetected {
		t.Errorf("want one incident.detected outbox message, got %+v", out)
	}
}

func TestTransitionRecordsBeforeAndAfter(t *testing.T) {
	f := newFixture(t)
	inc := f.declare()

	got, err := f.svc.Transition(f.ctx, ports.TransitionIncident{IncidentID: inc.ID, To: domain.StatusAttributing, Actor: agent})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.StatusAttributing || got.Version != 2 {
		t.Fatalf("got %s v%d", got.Status, got.Version)
	}
	ev := last(f.history(inc.ID))
	if ev.Type != domain.EventStatusChanged || ev.Before["status"] != "DETECTED" || ev.After["status"] != "ATTRIBUTING" {
		t.Fatalf("history must record before/after: %+v", ev)
	}
}

func TestInvalidTransitionKeepsStateAndRecordsRefusal(t *testing.T) {
	f := newFixture(t)
	inc := f.declare()

	_, err := f.svc.Transition(f.ctx, ports.TransitionIncident{IncidentID: inc.ID, To: domain.StatusExecuting, Actor: sre})
	if !domain.HasCode(err, domain.CodeInvalidTransition) {
		t.Fatalf("want INVALID_TRANSITION, got %v", err)
	}
	view, _ := f.svc.Get(f.ctx, inc.ID)
	if view.Incident.Status != domain.StatusDetected || view.Incident.Version != 1 {
		t.Fatalf("prior state must be retained, got %s v%d", view.Incident.Status, view.Incident.Version)
	}
	if ev := last(f.history(inc.ID)); ev.Type != domain.EventTransitionRefused {
		t.Fatalf("refusal must be recorded, last event is %s", ev.Type)
	}
}

func TestStaleVersionIsRefused(t *testing.T) {
	f := newFixture(t)
	inc := f.declare()
	stale := 1
	if _, err := f.svc.Transition(f.ctx, ports.TransitionIncident{IncidentID: inc.ID, To: domain.StatusAttributing, ExpectedVersion: &stale, Actor: sre}); err != nil {
		t.Fatal(err)
	}
	// A second operator still looking at version 1 tries to act.
	_, err := f.svc.ChangeSeverity(f.ctx, ports.ChangeSeverity{IncidentID: inc.ID, Severity: domain.SeveritySEV2, Reason: "canary only", ExpectedVersion: &stale, Actor: platform})
	if !domain.HasCode(err, domain.CodeConcurrentUpdate) {
		t.Fatalf("want CONCURRENT_UPDATE, got %v", err)
	}
}

func TestClosureWithoutVerificationIsRefusedAndRecorded(t *testing.T) {
	f := newFixture(t)
	inc := f.declare()
	f.force(inc.ID, domain.StatusVerifying)

	_, _, err := f.svc.Close(f.ctx, ports.CloseIncident{IncidentID: inc.ID, RecoveryNote: "looks fine", Actor: sre})
	if !domain.HasCode(err, domain.CodeVerificationMissing) {
		t.Fatalf("want VERIFICATION_MISSING, got %v", err)
	}
	view, _ := f.svc.Get(f.ctx, inc.ID)
	if view.Incident.Status != domain.StatusVerifying || len(view.Closures) != 0 {
		t.Fatalf("incident must stay VERIFYING with no closure, got %s, %d closures", view.Incident.Status, len(view.Closures))
	}
	if ev := last(f.history(inc.ID)); ev.Type != domain.EventClosureRefused {
		t.Fatalf("refusal must be recorded, last event is %s", ev.Type)
	}
}

func TestFailedVerificationReturnsToPlanningWithReason(t *testing.T) {
	f := newFixture(t)
	inc := f.declare()
	f.force(inc.ID, domain.StatusVerifying)

	got, _, err := f.svc.RecordVerification(f.ctx, ports.RecordVerification{
		IncidentID: inc.ID, Recovered: false, CauseRemoved: true, SymptomResolved: false,
		Reason: "cause removed but retry storm keeps the SLI at 9%", Actor: agent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.StatusPlanning {
		t.Fatalf("want PLANNING, got %s", got.Status)
	}
	ev := last(f.history(inc.ID))
	if ev.Type != domain.EventVerificationFailed || ev.Data["cause_removed"] != true || ev.Data["symptom_resolved"] != false {
		t.Fatalf("history must keep cause-removed and symptom-resolved apart: %+v", ev)
	}
}

func TestVerifiedCloseThenReopenPreservesClosure(t *testing.T) {
	f := newFixture(t)
	inc := f.declare()
	f.force(inc.ID, domain.StatusVerifying)
	sli := 0.9995

	if _, _, err := f.svc.RecordVerification(f.ctx, ports.RecordVerification{
		IncidentID: inc.ID, Recovered: true, CauseRemoved: true, SymptomResolved: true, SLIAfter: &sli, Actor: agent,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Close(f.ctx, ports.CloseIncident{IncidentID: inc.ID, RecoveryNote: "pool restored via Git PR", Actor: agent}); !domain.HasCode(err, domain.CodeForbidden) {
		t.Fatalf("closure is a human act; want FORBIDDEN for the agent, got %v", err)
	}
	closed, closure, err := f.svc.Close(f.ctx, ports.CloseIncident{
		IncidentID: inc.ID, RecoveryNote: "pool restored via Git PR", BudgetConsumedFailures: 4260, BudgetConsumedPercent: 1.64, Actor: platform,
	})
	if err != nil {
		t.Fatal(err)
	}
	if closed.Status != domain.StatusResolved || closure.BudgetConsumedFailures != 4260 {
		t.Fatalf("got %s, closure %+v", closed.Status, closure)
	}
	if ev := last(f.history(inc.ID)); ev.Type != domain.EventIncidentResolved || ev.Data["budget_consumed_failures"] != int64(4260) {
		t.Fatalf("incident_resolved must record the budget consumed: %+v", ev)
	}

	f.clock.Advance(time.Hour)
	reopened, err := f.svc.Reopen(f.ctx, ports.ReopenIncident{IncidentID: inc.ID, Reason: "errors recurred", Actor: owner})
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Status != domain.StatusAttributing || reopened.ReopenCount != 1 {
		t.Fatalf("got %s reopen_count=%d", reopened.Status, reopened.ReopenCount)
	}
	view, _ := f.svc.Get(f.ctx, inc.ID)
	if len(view.Closures) != 1 || view.Closures[0].ReopenedAt == nil || view.Closures[0].RecoveryNote != "pool restored via Git PR" {
		t.Fatalf("original closure must be preserved and marked reopened: %+v", view.Closures)
	}
	if ev := last(f.history(inc.ID)); ev.Type != domain.EventIncidentReopened {
		t.Fatalf("want incident_reopened, got %s", ev.Type)
	}
}

func TestEscalationReasonIsPreservedOnResume(t *testing.T) {
	f := newFixture(t)
	inc := f.declare()
	f.force(inc.ID, domain.StatusExecuting)

	if _, err := f.svc.Transition(f.ctx, ports.TransitionIncident{IncidentID: inc.ID, To: domain.StatusEscalated, Reason: "prior revision also broken", Actor: agent}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Transition(f.ctx, ports.TransitionIncident{IncidentID: inc.ID, To: domain.StatusPlanning, Reason: "I own this now", Actor: agent}); !domain.HasCode(err, domain.CodeForbidden) {
		t.Fatalf("only a human resumes; want FORBIDDEN, got %v", err)
	}
	got, err := f.svc.Transition(f.ctx, ports.TransitionIncident{IncidentID: inc.ID, To: domain.StatusPlanning, Reason: "I own this now", Actor: sre})
	if err != nil {
		t.Fatal(err)
	}
	ev := last(f.history(inc.ID))
	if got.Status != domain.StatusPlanning || ev.Type != domain.EventIncidentResumed || ev.Data["escalation_reason"] != "prior revision also broken" {
		t.Fatalf("resume must preserve the escalating reason: %+v", ev)
	}
}

func TestReservedMoveNeedsItsCommand(t *testing.T) {
	f := newFixture(t)
	inc := f.declare()
	f.force(inc.ID, domain.StatusAttributing)

	_, err := f.svc.Transition(f.ctx, ports.TransitionIncident{IncidentID: inc.ID, To: domain.StatusAttributed, Actor: agent})
	if !domain.HasCode(err, domain.CodeInvalidTransition) {
		t.Fatalf("claiming a cause without an attribution must be refused, got %v", err)
	}
	got, err := f.svc.Transition(f.ctx, ports.TransitionIncident{
		IncidentID: inc.ID, To: domain.StatusAttributed, Via: lifecycle.ViaAttribution, Actor: agent,
		Data: map[string]any{"object": "DestinationRule/ledger-service"},
	})
	if err != nil || got.Status != domain.StatusAttributed {
		t.Fatalf("attribution command must succeed, got %v %v", got.Status, err)
	}
	if ev := last(f.history(inc.ID)); ev.Type != domain.EventCauseAttributed {
		t.Fatalf("want cause_attributed, got %s", ev.Type)
	}
}

func TestUnknownIncidentIsNotFound(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.Transition(f.ctx, ports.TransitionIncident{IncidentID: "INC-9999", To: domain.StatusAttributing, Actor: sre})
	if !domain.HasCode(err, domain.CodeNotFound) {
		t.Fatalf("want NOT_FOUND, got %v", err)
	}
}

func TestReplayIsRecordedWithoutStateChange(t *testing.T) {
	f := newFixture(t)
	inc := f.declare()
	if err := f.svc.RecordReplay(f.ctx, ports.RecordReplay{IncidentID: inc.ID, IdempotencyKey: "revert-ledger-maxconn", Operation: "POST /incidents/{id}/actions", IsAction: true, Actor: sre}); err != nil {
		t.Fatal(err)
	}
	view, _ := f.svc.Get(f.ctx, inc.ID)
	if view.Incident.Version != 1 {
		t.Fatalf("a replay must not change state, version is %d", view.Incident.Version)
	}
	if ev := last(f.history(inc.ID)); ev.Type != domain.EventActionReplayed || ev.Data["idempotency_key"] != "revert-ledger-maxconn" {
		t.Fatalf("want action_replayed with the key, got %+v", ev)
	}
}

func types(h []domain.HistoryEvent) []domain.EventType {
	out := make([]domain.EventType, len(h))
	for i, e := range h {
		out[i] = e.Type
	}
	return out
}
