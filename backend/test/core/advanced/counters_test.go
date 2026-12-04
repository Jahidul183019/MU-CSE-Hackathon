// Package advanced_test unit-tests the counter maths and SLO export of core/advanced
// on small synthetic series, so each rule is checked in isolation.
package advanced_test

import (
	"strings"
	"testing"
	"time"

	"chabagan/internal/core/advanced"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
)

func series(vals ...any) domain.Series {
	s := domain.Series{Name: "x", Labels: domain.Labels{}}
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i, v := range vals {
		smp := domain.Sample{At: t0.Add(time.Duration(i) * time.Minute)}
		if f, ok := v.(int); ok {
			x := float64(f)
			smp.Value = &x
		}
		s.Samples = append(s.Samples, smp)
	}
	return s
}

func TestIncreaseHandlesResetAsRestartFromZero(t *testing.T) {
	in := advanced.Increase(series(100, 110, 125, 5, 20), false)
	sum, missing := in.Sum(0, 5)
	if sum != 10+15+5+15 || missing != 0 {
		t.Fatalf("sum=%v missing=%d; a reset must count the new value, never a negative rate", sum, missing)
	}
	if len(in.Resets) != 1 || in.Resets[0] != 3 {
		t.Fatalf("resets = %v", in.Resets)
	}
}

func TestIncreaseTreatsGapAsNoDataNotZero(t *testing.T) {
	in := advanced.Increase(series(0, 10, nil, nil, 40), false)
	sum, missing := in.Sum(0, 5)
	if missing != 2 || len(in.Gaps) != 2 {
		t.Fatalf("missing=%d gaps=%v", missing, in.Gaps)
	}
	if sum != 40 {
		t.Fatalf("the increase across the gap is kept once the series resumes: %v", sum)
	}
	if _, ok := in.At(2); ok {
		t.Fatal("a gap step has no value (it is not zero)")
	}
}

func TestGaugeKeepsItsValue(t *testing.T) {
	in := advanced.Increase(series(3, 1, 4), true)
	if v, _ := in.At(1); v != 1 || len(in.Resets) != 0 {
		t.Fatalf("a gauge going down is not a reset: %v %v", v, in.Resets)
	}
}

func TestMatchesLabelRules(t *testing.T) {
	l := domain.Labels{"reporter": "source", "response_code": "503"}
	cases := []struct {
		want map[string]string
		ok   bool
	}{
		{map[string]string{"reporter": "source"}, true},
		{map[string]string{"response_code": "5xx"}, true},
		{map[string]string{"response_code": "2xx"}, false},
		{map[string]string{"pod": "!"}, true},
		{map[string]string{"reporter": "*"}, true},
		{map[string]string{"pod": "*"}, false},
	}
	for _, c := range cases {
		if got := advanced.Matches(l, c.want); got != c.ok {
			t.Fatalf("Matches(%v) = %v, want %v", c.want, got, c.ok)
		}
	}
}

func TestOpenSLOExportCarriesObjectiveAndEveryTier(t *testing.T) {
	cfg := detect.DefaultConfig("payments-api")
	doc := advanced.OpenSLO(cfg)
	for _, want := range []string{"apiVersion: openslo/v1", "kind: SLO", "target: 0.999", "budgetingMethod: Occurrences",
		"payments-api-burn-tier-1", "payments-api-burn-tier-4", "severity: page", "severity: ticket"} {
		if !strings.Contains(doc, want) {
			t.Fatalf("OpenSLO export lacks %q:\n%s", want, doc)
		}
	}
	rules := advanced.PrometheusRules(cfg)
	for _, want := range []string{"slo:error_ratio:rate5m", "PaymentsApiErrorBudgetBurnTier1", "absent_over_time", "severity: ticket"} {
		if !strings.Contains(rules, want) {
			t.Fatalf("Prometheus rules lack %q:\n%s", want, rules)
		}
	}
}
