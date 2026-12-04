package lifecycle

import (
	"testing"

	"chabagan/internal/core/domain"
)

var (
	human = domain.Actor{ID: "sre-demo", Role: domain.RoleSRE}
	agent = domain.Actor{ID: "auto-agent", Role: domain.RoleAgent}
)

func TestEveryStatusHasAWayOut(t *testing.T) {
	m := New()
	for _, s := range domain.AllStatuses {
		if len(m.Next(s)) == 0 {
			t.Errorf("%s is a dead end: an incident there could never move again", s)
		}
	}
}

func TestResolvedIsReachableOnlyFromVerifyingThroughClosure(t *testing.T) {
	for _, r := range Rules() {
		if r.To != domain.StatusResolved {
			continue
		}
		if r.From != domain.StatusVerifying || r.Via != ViaClosure || !r.HumanOnly {
			t.Fatalf("RESOLVED must be reached only from VERIFYING, by a human, through closure; got %+v", r)
		}
	}
}

func TestCheck(t *testing.T) {
	m := New()
	cases := []struct {
		name     string
		from, to domain.Status
		via      string
		actor    domain.Actor
		reason   string
		wantCode domain.Code // "" = allowed
	}{
		{"forward path", domain.StatusDetected, domain.StatusAttributing, "", agent, "", ""},
		{"skip ahead is invalid", domain.StatusDetected, domain.StatusExecuting, "", human, "", domain.CodeInvalidTransition},
		{"backwards is invalid", domain.StatusPlanning, domain.StatusDetected, "", human, "", domain.CodeInvalidTransition},
		{"generic call cannot claim a cause", domain.StatusAttributing, domain.StatusAttributed, "", agent, "", domain.CodeInvalidTransition},
		{"attribution command can", domain.StatusAttributing, domain.StatusAttributed, ViaAttribution, agent, "", ""},
		{"generic call cannot resolve", domain.StatusVerifying, domain.StatusResolved, "", human, "", domain.CodeInvalidTransition},
		{"agent cannot close", domain.StatusVerifying, domain.StatusResolved, ViaClosure, agent, "", domain.CodeForbidden},
		{"human closes through closure", domain.StatusVerifying, domain.StatusResolved, ViaClosure, human, "", ""},
		{"approval cannot be skipped", domain.StatusAwaitingApproval, domain.StatusExecuting, "", human, "", domain.CodeInvalidTransition},
		{"escalation needs a reason", domain.StatusExecuting, domain.StatusEscalated, "", agent, "", domain.CodeValidation},
		{"escalation with reason", domain.StatusExecuting, domain.StatusEscalated, "", agent, "remediation failed", ""},
		{"only a human resumes", domain.StatusEscalated, domain.StatusPlanning, "", agent, "retry", domain.CodeForbidden},
		{"human resumes", domain.StatusEscalated, domain.StatusPlanning, "", human, "taking ownership", ""},
		{"failed verification goes back to planning", domain.StatusVerifying, domain.StatusPlanning, ViaVerification, agent, "SLI still 14%", ""},
		{"reopen needs the reopen command", domain.StatusResolved, domain.StatusAttributing, "", human, "recurred", domain.CodeInvalidTransition},
		{"reopen", domain.StatusResolved, domain.StatusAttributing, ViaReopen, human, "recurred", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := m.Check(tc.from, tc.to, tc.via, tc.actor, tc.reason)
			if tc.wantCode == "" {
				if err != nil {
					t.Fatalf("want allowed, got %v", err)
				}
				return
			}
			if !domain.HasCode(err, tc.wantCode) {
				t.Fatalf("want %s, got %v", tc.wantCode, err)
			}
		})
	}
}

func TestInvalidTransitionNamesCurrentStatusAndAllowedMoves(t *testing.T) {
	_, err := New().Check(domain.StatusDetected, domain.StatusResolved, "", human, "")
	de, ok := domain.AsError(err)
	if !ok {
		t.Fatalf("want *domain.Error, got %v", err)
	}
	if de.Context["current_status"] != "DETECTED" {
		t.Errorf("current_status = %v", de.Context["current_status"])
	}
	allowed, _ := de.Context["allowed"].([]string)
	if len(allowed) != 1 || allowed[0] != "ATTRIBUTING" {
		t.Errorf("allowed = %v, want [ATTRIBUTING]", allowed)
	}
}
