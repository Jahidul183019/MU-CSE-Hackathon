// Package fault is the Reasoning fault adapter (statement §19): it replays the faulty
// model outputs in fixtures/agentic/llm-faults.json, in order, so a judge can watch every
// output guardrail reject them and the analyzer fall back to rules.
package fault

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"time"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
)

// Adapter replays faulty outputs round-robin.
type Adapter struct {
	outputs []agent.PlanFault
	next    atomic.Int64
}

// New returns a fault adapter over the scenario R outputs.
func New(outputs []agent.PlanFault) *Adapter { return &Adapter{outputs: outputs} }

// Name implements ports.Reasoning.
func (a *Adapter) Name() string { return "fault" }

// Len is how many faulty outputs are loaded.
func (a *Adapter) Len() int { return len(a.outputs) }

// Reason returns the next faulty output as if a model had produced it.
func (a *Adapter) Reason(_ context.Context, req domain.ReasoningRequest) (domain.ReasoningResult, error) {
	out := json.RawMessage(`not json at all`)
	if len(a.outputs) > 0 {
		f := a.outputs[int(a.next.Add(1)-1)%len(a.outputs)]
		out = json.RawMessage(f.Raw)
	}
	return domain.ReasoningResult{Adapter: "fault", Model: "llm-faults.json", Output: out, Latency: time.Millisecond}, nil
}
