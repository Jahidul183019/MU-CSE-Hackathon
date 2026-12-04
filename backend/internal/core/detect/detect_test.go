package detect_test

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"chabagan/internal/adapters/telemetry/fixture"
	"chabagan/internal/core/detect"
)

func fixtures(t *testing.T) *fixture.Set {
	t.Helper()
	dir := os.Getenv("FIXTURES_DIR")
	if dir == "" {
		dir = filepath.Join("..", "..", "..", "..", "fixtures", "corrected")
	}
	set, err := fixture.Load(dir)
	if err != nil {
		t.Skipf("fixtures not available: %v", err)
	}
	return set
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.05 }

// Targets from docs/qa/CP1-fixture-checks.md (corrected readings).
func TestR1Targets(t *testing.T) {
	set := fixtures(t)
	cfg := detect.DefaultConfig("payments-api")
	cases := []struct {
		id              string
		errors, visible int
		burn            float64
		pages           bool
	}{
		{"A", 4260, 30000, 142, true},
		{"B", 18, 25758, 0.7, false},
		{"C", 105, 21000, 5, true}, // 5x clears tiers 3 (3x) and 4 (1x) under assume_held
		{"D", 1200, 30000, 40, true},
	}
	for _, c := range cases {
		s, ok := set.Get(c.id)
		if !ok {
			t.Fatalf("scenario %s missing", c.id)
		}
		ind := detect.Compute(s, cfg, time.Now())
		if ind.Requests.VisibleErrors != c.errors || ind.Requests.Visible != c.visible {
			t.Errorf("%s: %d/%d, want %d/%d", c.id, ind.Requests.VisibleErrors, ind.Requests.Visible, c.errors, c.visible)
		}
		if !near(ind.SingleWindowBurn, c.burn) || ind.Pages != c.pages {
			t.Errorf("%s: burn %.2fx pages=%v, want %.1fx pages=%v", c.id, ind.SingleWindowBurn, ind.Pages, c.burn, c.pages)
		}
	}
}

func TestExclusionsReportWhatTheyRemoved(t *testing.T) {
	s, _ := fixtures(t).Get("B")
	ind := detect.Compute(s, detect.DefaultConfig("payments-api"), time.Now())
	if ind.Exclusions[0].RuleID != detect.RuleCanary || ind.Exclusions[0].Removed != 4242 {
		t.Fatalf("canary rule removed %d", ind.Exclusions[0].Removed)
	}
	if !near(ind.Exclusions[0].ErrorRateWithout*100, 14.2) || ind.CanaryHealth == nil {
		t.Fatalf("without the canary rule the rate is %.4f", ind.Exclusions[0].ErrorRateWithout)
	}
}

func TestObjectiveChangeRecomputes(t *testing.T) {
	s, _ := fixtures(t).Get("A")
	cfg := detect.DefaultConfig("payments-api")
	cfg.Objective = 0.99
	ind := detect.Compute(s, cfg, time.Now())
	if !near(ind.SingleWindowBurn, 14.2) || ind.AllowedErrorRate > 0.0100001 {
		t.Fatalf("99%%: burn %.2f", ind.SingleWindowBurn)
	}
}

func TestCleanPriorPolicyDoesNotPageOnFiveMinutes(t *testing.T) {
	s, _ := fixtures(t).Get("A")
	cfg := detect.DefaultConfig("payments-api")
	cfg.BurnPolicy = detect.PolicyCleanPrior
	ind := detect.Compute(s, cfg, time.Now())
	if !near(ind.Tiers[0].Long.Burn, 11.83) || ind.Tiers[0].Fires {
		t.Fatalf("clean_prior tier 1 long burn %.2f fires=%v", ind.Tiers[0].Long.Burn, ind.Tiers[0].Fires)
	}
}

func TestValidateNamesTheField(t *testing.T) {
	cfg := detect.DefaultConfig("payments-api")
	cfg.Objective = 1.2
	var fe *detect.FieldError
	if err := cfg.Validate(); !errors.As(err, &fe) || fe.Field != "objective" {
		t.Fatalf("got %v", cfg.Validate())
	}
}
