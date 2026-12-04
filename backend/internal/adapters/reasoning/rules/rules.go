// Package rules is the deterministic Reasoning adapter: the Envoy flag table.
// It answers when the model is off, failing or rejected, so a decision never waits
// on the network. Owner M3.
package rules

import (
	"context"
	"encoding/json"
	"time"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
)

// Adapter implements ports.Reasoning.
type Adapter struct{}

// New returns the rules adapter.
func New() Adapter { return Adapter{} }

// Name implements ports.Reasoning.
func (Adapter) Name() string { return "rules" }

// Reason implements ports.Reasoning for the log failure-mode task.
func (Adapter) Reason(_ context.Context, req domain.ReasoningRequest) (domain.ReasoningResult, error) {
	start := time.Now()
	res := domain.ReasoningResult{Adapter: "rules", Model: "envoy-flag-table"}
	if req.Task != domain.TaskLogFailureMode {
		return res, &domain.Error{Code: domain.CodeAIUnavailable, Message: "the rules adapter does not support " + string(req.Task),
			Context: map[string]any{"reason": "unsupported_task", "adapter": "rules"}}
	}
	recs := make([]agent.LogRecord, 0, len(req.Inputs))
	for _, in := range req.Inputs {
		var r agent.LogRecord
		if err := json.Unmarshal([]byte(in.Text), &r); err != nil {
			r = agent.LogRecord{ID: in.SourceID, Message: in.Text}
		}
		r.ID = in.SourceID
		recs = append(recs, r)
	}
	out, err := json.Marshal(agent.ReadByFlags(recs))
	if err != nil {
		return res, err
	}
	res.Output, res.Latency = out, time.Since(start)
	return res, nil
}
