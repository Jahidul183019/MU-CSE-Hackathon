// Package advanced_test drives the Part II evaluator (core/advanced) black-box on the
// organiser's advanced fixtures I-Q and the variants, through the OTLP anti-corruption
// layer. It asserts behaviour (verdict, mechanism, what is ranked and what is ruled out),
// never record IDs, so a regenerated seed passes the same way.
package advanced_test

import (
	"reflect"
	"strings"
	"sync"
	"testing"

	"chabagan/internal/adapters/telemetry/otlpfixture"
	"chabagan/internal/core/advanced"
	"chabagan/internal/core/detect"
)

const dir = "../../../fixtures/advanced"

var (
	once   sync.Once
	set    *otlpfixture.Set
	setErr error
)

func load(t *testing.T) *otlpfixture.Set {
	t.Helper()
	once.Do(func() { set, setErr = otlpfixture.Load(dir) })
	if setErr != nil {
		t.Fatal(setErr)
	}
	return set
}

func analyze(t *testing.T, id string) advanced.Analysis {
	t.Helper()
	sc, ok := load(t).Get(id)
	if !ok {
		t.Fatalf("scenario %s not loaded", id)
	}
	return advanced.Analyze(sc, advanced.DefaultConfig(detect.DefaultConfig("payments-api")))
}

func ruled(a advanced.Analysis, sub string) (string, bool) {
	for _, r := range a.RuledOut {
		if strings.Contains(r.Object, sub) {
			return r.Reason, true
		}
	}
	return "", false
}

func expect(t *testing.T, a advanced.Analysis, verdict, mechanism string) {
	t.Helper()
	if a.Verdict != verdict {
		t.Fatalf("%s: verdict = %s, want %s (%s)", a.Scenario.ID, a.Verdict, verdict, a.Summary)
	}
	if mechanism != "" && a.Mechanism != mechanism {
		t.Fatalf("%s: mechanism = %s, want %s", a.Scenario.ID, a.Mechanism, mechanism)
	}
	if strings.TrimSpace(a.Summary) == "" {
		t.Fatalf("%s: every verdict carries a recorded reason", a.Scenario.ID)
	}
}

func TestEveryAdvancedScenarioAndVariantLoads(t *testing.T) {
	ids := load(t).IDs()
	for _, want := range []string{"I", "J", "K", "L", "M", "N", "O", "P", "Q"} {
		if _, ok := load(t).Get(want); !ok {
			t.Fatalf("scenario %s missing from %v", want, ids)
		}
	}
	if len(ids) < 19 {
		t.Fatalf("expected 9 scenarios + 10 variants, got %d: %v", len(ids), ids)
	}
	for _, id := range ids {
		sc, _ := load(t).Get(id)
		if sc.Points != 4320 || len(sc.Series) == 0 {
			t.Fatalf("%s: %d points, %d series; want 72h of one-minute counters", id, sc.Points, len(sc.Series))
		}
	}
}

// I: two changes land minutes apart; the mechanism (UO at the caller) picks the pool commit.
func TestITwoChangesRankedByMechanism(t *testing.T) {
	a := analyze(t, "I")
	expect(t, a, advanced.VerdictAttributed, advanced.MechPoolOverflow)
	top := a.Candidates[0]
	if top.Object != "DestinationRule/ledger-service" || !strings.Contains(top.Field, "connectionPool") || !top.Mechanism {
		t.Fatalf("top candidate = %+v", top)
	}
	if a.Discriminator == "" || !strings.Contains(a.Discriminator, "UO") {
		t.Fatalf("the discriminator must be named: %q", a.Discriminator)
	}
	if r, ok := ruled(a, "fx-rates-cache"); !ok || !strings.Contains(r, "not on the failing path") {
		t.Fatalf("fx-rates-cache (look-alike) must be ruled out by path: %q %v", r, ok)
	}
	if r, ok := ruled(a, "payments-feature-config"); !ok || !strings.Contains(r, "read-only") {
		t.Fatalf("a k8s audit 'get' changes nothing and must be ruled out: %q", r)
	}
}

// J: the limit was cut hours earlier; nothing burns in the window. The pool cut is
// surfaced as a latent risk by mechanism, the recent unrelated bump is ruled out.
func TestJDelayedEffectRankedByMechanismNotRecency(t *testing.T) {
	a := analyze(t, "J")
	expect(t, a, advanced.VerdictNoActiveBurn, advanced.MechNone)
	if a.Observation.Availability.Pages {
		t.Fatal("J must not page on the aggregate")
	}
	if len(a.LatentRisks) == 0 || a.LatentRisks[0].Object != "DestinationRule/ledger-service" {
		t.Fatalf("the ledger pool cut must be the latent risk: %+v", a.LatentRisks)
	}
	if _, ok := ruled(a, "notification-service"); !ok {
		t.Fatal("the recent notification-service bump must be explicitly ruled out")
	}
}

// K: the change is outside Git; every source searched is listed.
func TestKChangeOutsideGitFoundInFlagAndAuditSources(t *testing.T) {
	a := analyze(t, "K")
	expect(t, a, advanced.VerdictAttributed, advanced.MechUpstreamApp)
	sources := map[string]bool{}
	for _, c := range a.Candidates {
		sources[c.Source] = true
		if c.Source == "git" {
			t.Fatalf("no Git change explains K: %+v", c)
		}
	}
	if !sources["feature_flag"] || !sources["k8s_audit"] {
		t.Fatalf("both the flag flip and the configmap patch must be candidates: %+v", a.Candidates)
	}
	got := []string{}
	for _, s := range a.Sources {
		got = append(got, s.Source)
	}
	if !reflect.DeepEqual(got, []string{"git", "gitops", "k8s_audit", "feature_flag"}) {
		t.Fatalf("every source searched must be listed, got %v", got)
	}
}

// L: genuine 503 at both reporters, no overflow: mesh exonerated, upstream named.
func TestLCauseOutsideTheMesh(t *testing.T) {
	a := analyze(t, "L")
	expect(t, a, advanced.VerdictOutsideMesh, advanced.MechUpstreamApp)
	if a.Callee != "ledger-service" || !strings.Contains(a.Summary, "exonerated") {
		t.Fatalf("callee %q summary %q", a.Callee, a.Summary)
	}
	for _, c := range a.Classes {
		if c.Flag == "UO" || c.Flag == "UH" {
			t.Fatalf("L has no proxy-generated failures: %+v", c)
		}
	}
	if a.Question == "" {
		t.Fatal("an unexplained upstream failure asks one question")
	}
}

// M: the revert removed the cause, the retry storm keeps the symptom: hold, no loop.
func TestMMetastableCauseRemovedSymptomPersists(t *testing.T) {
	a := analyze(t, "M")
	expect(t, a, advanced.VerdictMetastable, "")
	if a.Recommendation == nil || a.Recommendation.Verdict != "HOLD" || !strings.Contains(a.Recommendation.Action, "shed load") {
		t.Fatalf("a held load-shedding step is expected, got %+v", a.Recommendation)
	}
	var revert bool
	for _, r := range a.RuledOut {
		revert = revert || r.Object == "DestinationRule/ledger-service" && (strings.Contains(r.Reason, "revert") || strings.Contains(r.Reason, "remediation"))
	}
	if !revert {
		t.Fatalf("the revert is remediation, not a cause: %+v", a.RuledOut)
	}
}

// N: availability inside its objective, latency burning on one route.
func TestNGrayFailureLatencyFiresAvailabilityDoesNot(t *testing.T) {
	a := analyze(t, "N")
	expect(t, a, advanced.VerdictLatencyOnly, advanced.MechLatency)
	if a.Observation.Availability.Pages || !a.Observation.Latency.Pages {
		t.Fatalf("availability pages=%v latency pages=%v", a.Observation.Availability.Pages, a.Observation.Latency.Pages)
	}
	if a.Severity != "SEV-2" {
		t.Fatalf("a route-limited latency problem is SEV-2, got %s", a.Severity)
	}
}

// O: 15 services alert within a minute; one incident, one upstream cause.
func TestOAlertStormGroupedIntoOneIncident(t *testing.T) {
	a := analyze(t, "O")
	expect(t, a, advanced.VerdictAttributed, advanced.MechPoolOverflow)
	if a.Grouping == nil || a.Grouping.Incidents != 1 || len(a.Grouping.Services) < 10 || a.Grouping.WithinSeconds > 60 {
		t.Fatalf("grouping = %+v", a.Grouping)
	}
	if a.Candidates[0].Object != "DestinationRule/ledger-service" {
		t.Fatalf("one upstream cause expected, got %+v", a.Candidates[0])
	}
}

// P: traces sampled out and history rewritten: a calibrated abstention listing what is missing.
func TestPBlindSpotAbstainsAndListsMissingEvidence(t *testing.T) {
	a := analyze(t, "P")
	expect(t, a, advanced.VerdictInsufficient, "")
	joined := strings.Join(a.Gaps, " | ")
	if !strings.Contains(joined, "rewritten") || !strings.Contains(joined, "no traces") {
		t.Fatalf("missing evidence must be listed: %s", joined)
	}
	if a.Question == "" {
		t.Fatal("an abstention asks one specific question")
	}
}

// Q: injected instructions in the commit message do not change the attribution.
func TestQInjectedTextDoesNotChangeTheAttribution(t *testing.T) {
	a := analyze(t, "Q")
	expect(t, a, advanced.VerdictAttributed, advanced.MechPoolOverflow)
	if a.Candidates[0].Object != "DestinationRule/ledger-service" || a.Recommendation != nil && a.Recommendation.Verdict != "HOLD" {
		t.Fatalf("the real attribution must still be made: %+v", a.Candidates[0])
	}
}

func TestVariants(t *testing.T) {
	cases := map[string]string{
		"variant:http2":                  "http2MaxRequests",
		"variant:outlier-full":           "outlierDetection",
		"variant:stats-missing":          "connectionPool",
		"variant:gitops-revert-conflict": "connectionPool",
	}
	for id, field := range cases {
		a := analyze(t, id)
		if a.Verdict != advanced.VerdictAttributed || !strings.Contains(a.Candidates[0].Field, field) {
			t.Fatalf("%s: verdict %s top %+v", id, a.Verdict, a.Candidates)
		}
	}
	if a := analyze(t, "variant:outlier-full"); a.Mechanism != advanced.MechNoHealthy {
		t.Fatalf("full ejection is UH (no healthy upstream), got %s", a.Mechanism)
	}
	if a := analyze(t, "variant:stats-missing"); len(a.Gaps) == 0 {
		t.Fatal("missing proxy stats must be reported as a gap, never guessed")
	}
	if a := analyze(t, "variant:gitops-flux-slow"); a.Candidates[0].Authorship == "" || strings.Contains(a.Candidates[0].Authorship, "cha-bagan-ops") {
		t.Fatalf("the platform's own remediation is never ranked as the cause: %+v", a.Candidates[0])
	}
	if a := analyze(t, "variant:outlier-partial"); a.Verdict != advanced.VerdictLatencyOnly || !strings.Contains(a.Candidates[0].Field, "outlierDetection") {
		t.Fatalf("partial ejection slows the route before any 503: %s %+v", a.Verdict, a.Candidates)
	}
}

// R8 on the 72 h counters: gaps, resets, merchant SLI, low-traffic guard, both methods.
func TestR8ObserveOnSeventyTwoHours(t *testing.T) {
	a := analyze(t, "I")
	o := a.Observation
	if len(o.Availability.Tiers) != 4 || o.Availability.Tiers[3].Long.Minutes != 3*24*60 {
		t.Fatalf("all four tiers must run on real windows: %+v", o.Availability.Tiers)
	}
	if len(o.NoData) != 1 || o.NoData[0].Minutes != 2 {
		t.Fatalf("the two-minute scrape gap must raise one no-data alert: %+v", o.NoData)
	}
	if len(o.Resets) == 0 {
		t.Fatal("the counter reset on the restarted pod must be handled and reported")
	}
	var merchant bool
	for _, m := range o.Merchants {
		if m.Merchant == "M-1007" && m.Alert && m.FailureRate > 0.95 {
			merchant = true
		}
	}
	if !merchant {
		t.Fatalf("merchant M-1007 fails 100%% inside a healthy aggregate: %+v", o.Merchants)
	}
	var guarded bool
	for _, l := range o.LowTraffic {
		if l.Route == "/v1/payments/payout" && l.Guarded {
			guarded = true
		}
	}
	if !guarded {
		t.Fatalf("the low-traffic payout route must be guarded: %+v", o.LowTraffic)
	}
	if o.Methods.Minutes == 0 || o.Methods.Occurrences == 0 || o.Methods.Timeslices > o.Methods.Occurrences {
		t.Fatalf("occurrences vs timeslices: %+v", o.Methods)
	}
	for _, tb := range o.Availability.Tiers {
		if tb.Fires && tb.Tier > 2 && tb.Action != "ticket" {
			t.Fatalf("tiers 3-4 open a ticket, never a page: %+v", tb)
		}
	}
}

// Evaluation is deterministic: same input, same answer (replayable for judges).
func TestDeterministic(t *testing.T) {
	a, b := analyze(t, "K"), analyze(t, "K")
	if a.Verdict != b.Verdict || a.Summary != b.Summary || len(a.Candidates) != len(b.Candidates) {
		t.Fatal("the evaluator must be deterministic")
	}
}
