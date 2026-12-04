package reasoning_test

import (
	"context"
	"testing"

	"chabagan/internal/adapters/reasoning/fault"
	"chabagan/internal/adapters/reasoning/rules"
	"chabagan/internal/adapters/reasoning/swap"
	"chabagan/internal/adapters/remediation/simcluster"
	"chabagan/internal/adapters/telemetry/fixture"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/ports"
)

const fixtures = "../../../../fixtures/corrected"

// Scenario R: every faulty model output is rejected by a guardrail and the analyzer
// falls back to the rules, so a bad model never decides.
func TestFaultAdapterNeverDecides(t *testing.T) {
	logs, _, faults, err := fixture.CheckpointInputs(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	f := fault.New(faults)
	if f.Len() == 0 {
		t.Fatal("no faulty outputs loaded")
	}
	an := &agent.Analyzer{Primary: f, Fallbacks: []ports.Reasoning{rules.New()}}
	for i := 0; i < f.Len(); i++ {
		reading, err := an.ReadLogs(context.Background(), "R", logs)
		if err != nil {
			t.Fatal(err)
		}
		if reading.Adapter == "fault" || reading.DecidedBy == "ai" {
			t.Fatalf("output %d: a faulty output decided: %+v", i, reading)
		}
	}
}

// Swap by configuration: the selection is stored and survives a new switch instance
// (another API instance reading the same store).
func TestSwapByConfiguration(t *testing.T) {
	kv := simcluster.NewMemoryKV()
	opts := map[string]ports.Reasoning{"rules": rules.New(), "fault": fault.New(nil)}
	a := swap.New(kv, opts, "rules")
	if err := a.Set(context.Background(), "fault", "platform-demo"); err != nil {
		t.Fatal(err)
	}
	if got := swap.New(kv, opts, "rules").Active(context.Background()); got != "fault" {
		t.Fatalf("the other instance sees %q", got)
	}
	if err := a.Set(context.Background(), "nope", "platform-demo"); err == nil {
		t.Fatal("an unknown adapter must be refused")
	}
}
