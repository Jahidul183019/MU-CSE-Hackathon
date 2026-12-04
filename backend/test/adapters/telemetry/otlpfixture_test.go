// Package telemetry_test is the contract test for the OTLP fixture adapter: vendor
// formats in, domain types out (statement §19 Anti-Corruption Layer).
package telemetry_test

import (
	"strings"
	"testing"

	"chabagan/internal/adapters/telemetry/otlpfixture"
	"chabagan/internal/core/domain"
)

const scenarioI = "../../../../fixtures/advanced/scenario-I.json"

func TestOTLPTranslatedToDomainTypes(t *testing.T) {
	sc, err := otlpfixture.LoadFile(scenarioI, "I")
	if err != nil {
		t.Fatal(err)
	}
	if sc.ID != "I" || sc.Points != 4320 || sc.Step.Minutes() != 1 {
		t.Fatalf("window: %s %d %v", sc.ID, sc.Points, sc.Step)
	}
	// Spans: kind names, and both status attribute spellings normalised to StatusCode.
	kinds := map[string]int{}
	for _, sp := range sc.Spans {
		kinds[sp.Kind]++
		if sp.StatusCode == 0 {
			t.Fatalf("span %s has no normalised status code: %v", sp.ID, sp.Attributes)
		}
		if sp.Service == "" || !strings.HasPrefix(sp.ID, "SPN-I-") {
			t.Fatalf("span service/id: %+v", sp)
		}
	}
	if kinds["SERVER"] == 0 || kinds["CLIENT"] == 0 {
		t.Fatalf("kinds = %v", kinds)
	}
	// Logs: the Service_Name attribute and service.name resource both become Service.
	for _, l := range sc.Logs {
		if l.Service == "" || l.Attributes["Service_Name"] != "" {
			t.Fatalf("log service not normalised: %+v", l)
		}
	}
	// Series: every series carries an evidence ID; a gap stays nil (no data), never zero.
	gaps := 0
	for _, s := range sc.Series {
		if !strings.HasPrefix(s.Labels["series_id"], "MET-I-") {
			t.Fatalf("series without evidence ID: %v", s.Labels)
		}
		for _, smp := range s.Samples {
			if smp.Value == nil {
				gaps++
			}
		}
	}
	if gaps == 0 {
		t.Fatal("the fixture's scrape gap must survive translation as nil samples")
	}
}

func TestChangeEventsFromFourSourcesKeepAuthorshipApart(t *testing.T) {
	sc, err := otlpfixture.LoadFile(scenarioI, "I")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[domain.ChangeSource]bool{}
	for _, c := range sc.Changes {
		seen[c.Source] = true
		if _, ok := c.LiveAt(); !ok {
			t.Fatalf("%s has no time", c.ID)
		}
		switch c.Source {
		case domain.ChangeSourceGit:
			if c.ObjectKind == "" || c.ObjectName == "" || c.CommitSHA == "" {
				t.Fatalf("git change not mapped to an object: %+v", c)
			}
		case domain.ChangeSourceK8sAudit:
			if c.Verb == "" {
				t.Fatalf("audit verb lost: %+v", c)
			}
		case domain.ChangeSourceFeatureFlag:
			if c.ObjectKind != "FeatureFlag" {
				t.Fatalf("flag kind: %+v", c)
			}
		}
	}
	for _, s := range []domain.ChangeSource{"git", "gitops", "k8s_audit", "feature_flag"} {
		if !seen[s] {
			t.Fatalf("source %s missing", s)
		}
	}
	for who, want := range map[string]string{
		"farhana.akter@kolapata.example":              "human",
		"ci-bot@kolapata.example":                     "bot",
		"system:serviceaccount:payments:payments-api": "service_account",
		"auto-sync":   "bot",
		"unknown":     "unknown",
		"ops-console": "tool",
	} {
		if got := otlpfixture.ActorKind(who); got != want {
			t.Fatalf("ActorKind(%q) = %s, want %s", who, got, want)
		}
	}
}
