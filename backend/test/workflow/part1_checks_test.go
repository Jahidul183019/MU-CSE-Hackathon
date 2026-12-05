package workflow_test

// Statement Section 13, the extra acceptance checks beyond scenarios A-H:
//   - exclusion rules are configurable and auditable;
//   - every cause claim links to a metric series and a trace span;
//   - rephrasing a fault's description changes the analysis (no keying on an identifier);
//   - a controlled AI failure leaves the observations available and the record in review.
// "A change with no evidence is shown as unknown" is TestNoAttributionWithoutEvidence, and
// "error budget consumption persists across a restart" is test/persistence (needs Postgres).
// These tests only drive the existing workflow; they change no production code.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"chabagan/internal/adapters/reasoning/rules"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/attribution"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/evidence"
	"chabagan/internal/core/ports"
)

// editedSource serves the fixture bundles, with an edit applied to one scenario's copy.
type editedSource struct {
	evidence.Source
	scenario string
	edit     func(*evidence.Bundle)
}

func (s editedSource) Bundle(ctx context.Context, scenario string) (evidence.Bundle, bool) {
	b, ok := s.Source.Bundle(ctx, scenario)
	if !ok || scenario != s.scenario {
		return b, ok
	}
	// Copy every slice the edit may touch, so the shared fixture set stays unchanged.
	b.Logs = append([]agent.LogRecord(nil), b.Logs...)
	b.Metrics = append([]domain.MetricPoint(nil), b.Metrics...)
	b.Spans = append([]domain.Span(nil), b.Spans...)
	s.edit(&b)
	return b, true
}

// normalize round-trips a history value through JSON, the way every store returns it.
func normalize(t *testing.T, v any, into any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

func historyOf(t *testing.T, e *env, id domain.IncidentID, kind domain.EventType) []domain.HistoryEvent {
	t.Helper()
	all, err := e.inc.History(context.Background(), ports.HistoryFilter{IncidentID: id, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.HistoryEvent
	for _, ev := range all {
		if ev.Type == kind {
			out = append(out, ev)
		}
	}
	return out
}

func exclusion(rs []detect.ExclusionResult, id string) (detect.ExclusionResult, bool) {
	for _, r := range rs {
		if r.RuleID == id {
			return r, true
		}
	}
	return detect.ExclusionResult{}, false
}

// Section 13: exclusion rules are configurable (an edit changes the indicator) and
// auditable (the edit is versioned with its author, and every incident records which
// rules were applied, what each removed and which configuration version it used).
func TestExclusionRulesAreConfigurableAndAuditable(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)

	before, _, _, _, err := e.wf.Observe(ctx, "B")
	if err != nil {
		t.Fatal(err)
	}
	canary, ok := exclusion(before.Indicator.Exclusions, detect.RuleCanary)
	if !ok || !canary.Enabled || canary.Removed == 0 || before.Indicator.Pages {
		t.Fatalf("default config on B: canary rule %+v, pages=%v; want enabled, removing requests, no page", canary, before.Indicator.Pages)
	}

	cfg := detect.DefaultConfig("payments-api")
	for i := range cfg.Exclusions {
		if cfg.Exclusions[i].ID == detect.RuleCanary {
			cfg.Exclusions[i].Enabled = false
		}
	}
	cfg.UpdatedBy = sre.ID // the HTTP handler stamps the signed-in actor the same way
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	saved, err := e.wf.SLO.Put(ctx, cfg, cfg.Version)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := e.wf.Config(ctx, "payments-api")
	if err != nil || stored.Version != saved.Version || stored.Version != 2 || stored.UpdatedBy != sre.ID {
		t.Fatalf("stored config: version %d by %q (%v); want version 2 by %s", stored.Version, stored.UpdatedBy, err, sre.ID)
	}

	after, _, _, _, err := e.wf.Observe(ctx, "B")
	if err != nil {
		t.Fatal(err)
	}
	// A disabled rule is still reported with the requests it matches, so the effect of
	// turning it off stays visible; it just no longer removes them from the indicator.
	matched := canary.Removed
	canary, _ = exclusion(after.Indicator.Exclusions, detect.RuleCanary)
	if canary.Enabled || canary.Removed != matched || after.Indicator.ConfigVersion != 2 {
		t.Fatalf("after disabling: canary rule %+v, config version %d", canary, after.Indicator.ConfigVersion)
	}
	if after.Indicator.VisibleErrorRate <= before.Indicator.VisibleErrorRate {
		t.Fatalf("counting canary failures must raise the user-visible rate: %.5f -> %.5f",
			before.Indicator.VisibleErrorRate, after.Indicator.VisibleErrorRate)
	}

	// The incident's own history says which rules were in force when it was detected.
	inc := e.inject("A")
	evs := historyOf(t, e, inc.ID, domain.EventIndicatorComputed)
	if len(evs) != 1 {
		t.Fatalf("want one indicator_computed event, got %d", len(evs))
	}
	var recorded struct {
		Exclusions    []detect.ExclusionResult `json:"exclusions"`
		ConfigVersion int                      `json:"config_version"`
	}
	normalize(t, evs[0].Data, &recorded)
	if recorded.ConfigVersion != 2 || len(recorded.Exclusions) != len(cfg.Exclusions) {
		t.Fatalf("history: config_version %d, %d exclusion results", recorded.ConfigVersion, len(recorded.Exclusions))
	}
	for _, r := range recorded.Exclusions {
		if r.RuleID == "" || r.Match == "" {
			t.Fatalf("each recorded rule names its id and match: %+v", r)
		}
		if r.RuleID == detect.RuleCanary && r.Enabled {
			t.Fatal("history must show the canary rule disabled at detection time")
		}
	}
}

// Section 13: every cause claim links to a metric series and a trace span, and each
// link opens a real record of that kind.
func TestEveryCauseLinksAMetricSeriesAndATraceSpan(t *testing.T) {
	ctx := context.Background()
	causes := 0
	for _, sc := range all {
		e := newEnv(t)
		_, inc, err := e.wf.Inject(ctx, sre, sc)
		if err != nil {
			t.Fatal(err)
		}
		if inc == nil {
			continue // no incident: nothing to attribute
		}
		_, data, err := e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
		if err != nil {
			t.Fatalf("%s: %v", sc, err)
		}
		cause, ok := data["cause"].(*attribution.Cause)
		if !ok {
			continue // declined: covered by TestNoAttributionWithoutEvidence
		}
		causes++
		kinds := map[string]string{}
		for _, ref := range cause.EvidenceRefs {
			kinds[ref.Kind] = ref.ID
			recs, err := e.wf.EvidenceRecords(ctx, ref.ID)
			if err != nil || len(recs) == 0 {
				t.Errorf("%s: cited %s %s does not open a record: %v", sc, ref.Kind, ref.ID, err)
				continue
			}
			if ref.Kind != "revision" && recs[0].Kind != ref.Kind {
				t.Errorf("%s: %s is cited as %s but is a %s", sc, ref.ID, ref.Kind, recs[0].Kind)
			}
		}
		if kinds["metric"] == "" || kinds["span"] == "" {
			t.Errorf("%s: cause %s cites metric %q and span %q; want both", sc, cause.Object, kinds["metric"], kinds["span"])
		}
	}
	if causes == 0 {
		t.Fatal("no scenario produced a cause; the check did not run")
	}

	// Without the span (or the metric) the same scenario must decline, naming what is missing.
	for name, tc := range map[string]struct {
		edit    func(*evidence.Bundle)
		missing string
	}{
		"no spans":   {func(b *evidence.Bundle) { b.Spans = nil }, "span"},
		"no metrics": {func(b *evidence.Bundle) { b.Metrics = nil }, "overflow counter"},
	} {
		e := newEnv(t)
		e.wf.Evidence = editedSource{Source: e.wf.Evidence, scenario: "A", edit: tc.edit}
		inc := e.inject("A")
		inc, data, err := e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
		decline, _ := data["decline"].(*attribution.Decline)
		if err != nil || inc.Status != domain.StatusNeedsReview || decline == nil || !strings.Contains(strings.Join(decline.Missing, "; "), tc.missing) {
			t.Errorf("%s: status %s, decline %+v, err %v; want NEEDS_REVIEW naming the missing %s", name, inc.Status, decline, err, tc.missing)
		}
	}
}

// Section 13: rephrasing a fault's description changes the analysis, which proves the
// platform does not key on an identifier. Same scenario ID, same log IDs, different
// words: the reading follows the words. Same words, different IDs: the same cause.
func TestRephrasedFaultChangesTheAnalysis(t *testing.T) {
	ctx := context.Background()
	timeout := func(b *evidence.Bundle) {
		for i, l := range b.Logs {
			if l.ResponseFlags == "UO" {
				l.ResponseFlags = "UT"
				l.Message = `{"lib":"envoy-proxy","msg":"upstream request timeout after 15000ms","upstream":"ledger-service","code":504}`
				b.Logs[i] = l
			}
		}
	}
	renamed := func(b *evidence.Bundle) {
		for i, l := range b.Logs {
			l.ID = "REPHRASED-" + l.ID
			l.RequestID = "r-" + l.RequestID
			b.Logs[i] = l
		}
	}

	base := newEnv(t)
	inc := base.inject("A")
	_, data, err := base.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	original, ok := data["cause"].(*attribution.Cause)
	if err != nil || !ok {
		t.Fatalf("baseline A must attribute: %v %v", data, err)
	}

	// 1. Different description, same identifiers: a different reading, and no pool cause.
	e := newEnv(t)
	e.wf.Evidence = editedSource{Source: e.wf.Evidence, scenario: "A", edit: timeout}
	inc = e.inject("A")
	inc, data, err = e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	if err != nil || data["cause"] != nil || inc.Status != domain.StatusNeedsReview {
		t.Fatalf("rephrased as a timeout: status %s, data %v, err %v; want a decline", inc.Status, data, err)
	}
	b, _ := e.wf.Evidence.Bundle(ctx, "A")
	reading, err := e.wf.Logs.ReadLogs(ctx, string(inc.ID), b.Logs)
	if err != nil || reading.Reading.FailureMode != agent.ModeUpstreamTimeout {
		t.Fatalf("reading of the rephrased logs: %+v %v; want upstream_timeout", reading, err)
	}

	// The model request (and so any cache or recorded answer) is keyed on the content,
	// not on the scenario or the log IDs: the rephrased input gets a different key.
	orig, _ := base.wf.Evidence.Bundle(ctx, "A")
	if agent.RequestKey(agent.BuildLogRequest("INC-1", orig.Logs)) == agent.RequestKey(agent.BuildLogRequest("INC-1", b.Logs)) {
		t.Fatal("a rephrased description must not reuse the original request key")
	}

	// 2. Same description, new identifiers: the same object and field are found.
	e = newEnv(t)
	e.wf.Evidence = editedSource{Source: e.wf.Evidence, scenario: "A", edit: renamed}
	inc = e.inject("A")
	_, data, err = e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	again, ok := data["cause"].(*attribution.Cause)
	if err != nil || !ok || again.Object != original.Object || again.Changes[0].Field != original.Changes[0].Field {
		t.Fatalf("renamed log IDs: cause %+v err %v; want %s %s", again, err, original.Object, original.Changes[0].Field)
	}
	if !strings.HasPrefix(again.Evidence[0], "REPHRASED-") {
		t.Fatalf("the cause must cite the renamed log, got %v", again.Evidence)
	}
}

// stubModel is a controlled AI failure: it either errors or returns a well-formed but
// wrong answer.
type stubModel struct {
	err    error
	output string
}

func (s stubModel) Name() string { return "stub" }

func (s stubModel) Reason(context.Context, domain.ReasoningRequest) (domain.ReasoningResult, error) {
	if s.err != nil {
		return domain.ReasoningResult{Adapter: "stub"}, s.err
	}
	return domain.ReasoningResult{Adapter: "stub", Model: "stub", Output: json.RawMessage(s.output)}, nil
}

// observationsIntact checks that the observations behind the incident are still served.
func observationsIntact(t *testing.T, e *env, id domain.IncidentID) {
	t.Helper()
	ctx := context.Background()
	if recs, err := e.wf.EvidenceRecords(ctx, "LOG-A1"); err != nil || len(recs) == 0 {
		t.Errorf("raw log LOG-A1 must stay readable: %v", err)
	}
	if o, _, _, _, err := e.wf.Observe(ctx, "A"); err != nil || o.Indicator.Requests.VisibleErrors == 0 {
		t.Errorf("the indicator must stay computable: %v", err)
	}
	if len(historyOf(t, e, id, domain.EventIndicatorComputed)) != 1 {
		t.Error("the detection record must stay in the history")
	}
}

// Section 13: a controlled AI failure leaves the original observations available and the
// record in manual review.
func TestControlledAIFailureKeepsObservationsAndGoesToReview(t *testing.T) {
	ctx := context.Background()

	// 1. The model answers, passes the output guard, but is wrong: it disagrees with the
	// deterministic flag table, so the platform does not attribute and asks a human.
	wrong := `{"failure_mode":"upstream_timeout","call_outcome":"timed_out","failing_caller":"payments-api",` +
		`"constrained_callee":"ledger-service","evidence_ids":["LOG-A1"],"counter_evidence_ids":[],` +
		`"evidence_strength":"partial","rationale":"LOG-A1 shows the call to ledger-service failing.",` +
		`"unknowns":[],"injection_suspected_ids":[]}`
	e := newEnv(t)
	e.wf.Logs = &agent.Analyzer{Primary: stubModel{output: wrong}, Fallbacks: []ports.Reasoning{rules.New()}}
	inc := e.inject("A")
	inc, data, err := e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	decline, _ := data["decline"].(*attribution.Decline)
	if err != nil || inc.Status != domain.StatusNeedsReview || decline == nil || !strings.Contains(decline.Reason, "human review") {
		t.Fatalf("wrong model answer: status %s, decline %+v, err %v; want NEEDS_REVIEW for human review", inc.Status, decline, err)
	}
	if inc.Severity != domain.SeverityUnattributed {
		t.Errorf("severity %s, want %s while no cause is established", inc.Severity, domain.SeverityUnattributed)
	}
	observationsIntact(t, e, inc.ID)

	// 2. Every adapter is down: a preview fails with AI_UNAVAILABLE and changes nothing.
	e = newEnv(t)
	e.wf.Logs = &agent.Analyzer{Primary: stubModel{err: errors.New("connection refused")}}
	inc = e.inject("A")
	preview := workflowAttr(inc.ID, inc.Version)
	preview.Decision = "preview"
	_, _, err = e.wf.Attribute(ctx, preview)
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != domain.CodeAIUnavailable {
		t.Fatalf("preview with all adapters down: got %v; want AI_UNAVAILABLE", err)
	}
	view, err := e.inc.Get(ctx, inc.ID)
	if err != nil || view.Incident.Status != domain.StatusDetected || view.Incident.Version != inc.Version {
		t.Fatalf("a preview must never change the incident: %s v%d (was v%d) %v", view.Incident.Status, view.Incident.Version, inc.Version, err)
	}

	// 3. The operator asks for the attribution while every adapter is down: the answer is
	// still AI_UNAVAILABLE with the input preserved, and the record is put in manual review
	// (NEEDS_REVIEW) with the reason recorded. Nothing is lost.
	_, _, err = e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	if !errors.As(err, &de) || de.Code != domain.CodeAIUnavailable || de.Context["input_preserved"] != true ||
		de.Context["current_status"] != string(domain.StatusNeedsReview) {
		t.Fatalf("all adapters down: got %v (context %v); want AI_UNAVAILABLE, input preserved, left in NEEDS_REVIEW", err, de.Context)
	}
	view, err = e.inc.Get(ctx, inc.ID)
	if err != nil || view.Incident.Status != domain.StatusNeedsReview {
		t.Fatalf("after the AI outage the incident must be in manual review: %s %v", view.Incident.Status, err)
	}
	declined := historyOf(t, e, inc.ID, domain.EventCauseDeclined)
	if len(declined) != 1 || !strings.Contains(declined[0].Note, "AI processing unavailable") {
		t.Fatalf("the move to review must be recorded with its reason: %+v", declined)
	}
	observationsIntact(t, e, inc.ID)

	// 4. A second failed attempt while already in review records nothing new.
	if _, _, err = e.wf.Attribute(ctx, workflowAttr(inc.ID, view.Incident.Version)); code(err) != domain.CodeAIUnavailable {
		t.Fatalf("second attempt during the outage: %v", err)
	}
	if again := historyOf(t, e, inc.ID, domain.EventCauseDeclined); len(again) != 1 {
		t.Fatalf("an incident already in review must not be declined again: %d events", len(again))
	}

	// 5. The AI comes back: the operator attributes from manual review as usual.
	e.wf.Logs = &agent.Analyzer{PrimaryOff: "not_configured", Fallbacks: []ports.Reasoning{rules.New()}}
	inc2, _, err := e.wf.Attribute(ctx, workflowAttr(inc.ID, view.Incident.Version))
	if err != nil || inc2.Status != domain.StatusAttributed {
		t.Fatalf("after the outage the review must lead to attribution: %s %v", inc2.Status, err)
	}
}
