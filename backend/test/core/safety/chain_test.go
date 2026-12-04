package safety_test

import (
	"testing"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/safety"
)

var now = time.Date(2026, 12, 2, 20, 5, 0, 0, time.UTC)

func change(author string, ago time.Duration, msg string, emergency bool) domain.ChangeEvent {
	at := now.Add(-ago)
	return domain.ChangeEvent{ID: "REV-1", Source: domain.ChangeSourceGit, ObjectKind: "DestinationRule", ObjectName: "ledger-service",
		Field: "trafficPolicy.connectionPool.tcp.maxConnections", PreviousValue: "200", CurrentValue: "20", CommitSHA: "abc123",
		Author: author, Message: msg, IsEmergency: emergency, CommittedAt: &at, MergedAt: &at, SyncedAt: &at}
}

func ctx(ch domain.ChangeEvent) safety.Context {
	return safety.Context{
		Action: safety.Action{Kind: domain.ActionRollBack, Target: "DestinationRule/ledger-service", Class: domain.IdempotencyClass("idempotent"),
			Reversible: true, BlastRadius: "single-object", Required: domain.L2Approve},
		Changes: []domain.ChangeEvent{ch}, Now: now, HoldFor: 30 * time.Minute, EmergencyPattern: "^EMERGENCY-", Autonomy: domain.L2Approve,
	}
}

func blocker(d safety.Decision) string {
	if d.Blocker == nil {
		return ""
	}
	return d.Blocker.Guard
}

func TestHumanChangeWithinHoldIsHeld(t *testing.T) {
	d := safety.Evaluate(safety.DefaultChain(), ctx(change("farhana@example", 9*time.Minute, "tune pool", false)))
	if d.Verdict != domain.VerdictHold || blocker(d) != safety.GuardHumanRecency {
		t.Fatalf("got %s by %s", d.Verdict, blocker(d))
	}
	if d.Blocker.Evidence["code"] != "RECENT_HUMAN_CHANGE" || d.Blocker.Evidence["principal"] != "farhana@example" {
		t.Fatalf("hold must name the principal and code: %v", d.Blocker.Evidence)
	}
}

func TestBotChangeIsNotAHumanChange(t *testing.T) {
	c := ctx(change("renovate[bot]", 5*time.Minute, "bump", false))
	c.Autonomy, c.Action.Required = domain.AutonomyLevel(3), domain.AutonomyLevel(3)
	d := safety.Evaluate(safety.DefaultChain(), c)
	for _, r := range d.Results {
		if r.Guard == safety.GuardHumanRecency && r.Verdict != domain.VerdictPass {
			t.Fatalf("a bot change must not trigger the human-recency hold: %+v", r)
		}
	}
}

func TestOldHumanChangePasses(t *testing.T) {
	c := ctx(change("farhana@example", 3*time.Hour, "tune pool", false))
	for _, r := range safety.Evaluate(safety.DefaultChain(), c).Results {
		if r.Guard == safety.GuardHumanRecency && r.Verdict != domain.VerdictPass {
			t.Fatalf("a change older than the hold must pass: %+v", r)
		}
	}
}

func TestEmergencyIsHeld(t *testing.T) {
	d := safety.Evaluate(safety.DefaultChain(), ctx(change("tanvir@example", 3*time.Hour, "EMERGENCY-1142: cap pool", false)))
	held := false
	for _, r := range d.HoldGuards() {
		held = held || r.Guard == safety.GuardEmergency
	}
	if !held || d.Verdict == domain.VerdictPass {
		t.Fatalf("an emergency change is never auto-reverted: %+v", d)
	}
}

func TestSelfHealControllerRefuses(t *testing.T) {
	c := ctx(change("farhana@example", 3*time.Hour, "tune", false))
	c.Controllers = []domain.Controller{{Name: "argocd", Path: "infra/mesh", AutoSync: true, SelfHeal: true, RevertWithinSeconds: 30}}
	d := safety.Evaluate(safety.DefaultChain(), c)
	if d.Verdict != domain.VerdictRefuse || blocker(d) != safety.GuardSelfHeal {
		t.Fatalf("got %s by %s", d.Verdict, blocker(d))
	}
}

func TestKillSwitchRefusesFirst(t *testing.T) {
	c := ctx(change("farhana@example", 3*time.Hour, "tune", false))
	c.KillSwitch, c.Approved = true, true
	d := safety.Evaluate(safety.DefaultChain(), c)
	if d.Verdict == domain.VerdictPass || d.Results[0].Guard != safety.GuardKillSwitch {
		t.Fatalf("kill switch must stop even an approved action: %+v", d)
	}
}

func TestApprovalReleasesAHold(t *testing.T) {
	c := ctx(change("farhana@example", 9*time.Minute, "tune pool", false))
	c.Approved, c.ApprovedBy = true, "platform-demo"
	if d := safety.Evaluate(safety.DefaultChain(), c); d.Verdict != domain.VerdictPass {
		t.Fatalf("a named approval releases a hold: %s by %s", d.Verdict, blocker(d))
	}
}

func TestIsHuman(t *testing.T) {
	for author, want := range map[string]bool{"farhana@example": true, "renovate[bot]": false, "system:serviceaccount:argocd": false, "ci-pipeline": false} {
		if got := safety.IsHuman(domain.ChangeEvent{Author: author}); got != want {
			t.Errorf("%s: got %v", author, got)
		}
	}
}
