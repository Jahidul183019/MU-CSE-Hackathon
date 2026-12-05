package safety_test

// Unit test for the remediation-failed guard, the last guard without a direct test
// (statement Section 19: "unit tests per guard"). Scenario H covers it end to end; this
// pins the rule itself: after a failed remediation there is no automatic retry, and no
// approval or autonomy level turns the refusal into an action.

import (
	"strings"
	"testing"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/safety"
)

func failedAttempt() *domain.RemediationAttempt {
	return &domain.RemediationAttempt{At: "2026-12-03T02:09:00+06:00", Action: "roll_back", Target: "DestinationRule/ledger-service",
		AppliedValue: "maxConnections=150", Note: "prior revision also broken"}
}

func TestRemediationFailedGuard(t *testing.T) {
	c := clean()
	if r := check(t, safety.GuardRemediationFailed, c); r.Verdict != domain.VerdictPass {
		t.Fatalf("no earlier attempt: want PASS, got %+v", r)
	}

	c.Attempt = failedAttempt()
	r := check(t, safety.GuardRemediationFailed, c)
	if r.Verdict != domain.VerdictRefuse {
		t.Fatalf("failed attempt: want REFUSE, got %+v", r)
	}
	for _, want := range []string{"roll_back", "DestinationRule/ledger-service", "no automatic retry"} {
		if !strings.Contains(r.Reason, want) {
			t.Fatalf("the refusal must name %q: %q", want, r.Reason)
		}
	}
	if r.Evidence["automatic_retries"] != 0 || r.Evidence["attempt"] == nil {
		t.Fatalf("the refusal must carry the attempt and zero retries as evidence: %+v", r.Evidence)
	}
}

func TestRemediationFailedRefusesTheChainEvenWhenApprovedAtL3(t *testing.T) {
	c := clean()
	c.Attempt = failedAttempt()
	c.Approved, c.ApprovedBy = true, "platform-demo"
	d := safety.Evaluate(safety.DefaultChain(), c)
	if d.Verdict != domain.VerdictRefuse || blocker(d) != safety.GuardRemediationFailed {
		t.Fatalf("want REFUSE by %s, got %s by %s", safety.GuardRemediationFailed, d.Verdict, blocker(d))
	}
	// A REFUSE stops the chain: the guards after it are never consulted.
	if last := d.Results[len(d.Results)-1]; last.Guard != safety.GuardRemediationFailed {
		t.Fatalf("the chain must stop at the refusal, last result was %s", last.Guard)
	}
	if _, ok := resultOf(d, safety.GuardApproval); ok {
		t.Fatal("approval must not be consulted after a refusal")
	}
}
