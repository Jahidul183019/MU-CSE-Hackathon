package domain

import (
	"encoding/json"
	"time"
)

// IngestDataset is a named window of real telemetry pushed through /api/ingest. It is
// analysed as scenario "live:<ID>" by the same evaluator as the seed fixtures.
type IngestDataset struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Service     string     `json:"service"`
	Start       *time.Time `json:"start,omitempty"` // nil: inferred from the earliest metric sample
	StepSeconds int        `json:"step_seconds"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	Version     int        `json:"version"` // bumped by every stored batch
}

// Ingest batch kinds.
const (
	IngestMetrics = "metrics"
	IngestTraces  = "traces"
	IngestLogs    = "logs"
	IngestChanges = "changes"
	IngestBundle  = "bundle"
)

// IngestBatch is one pushed payload, stored verbatim (append-only).
type IngestBatch struct {
	Seq            int64           `json:"seq"`
	Dataset        string          `json:"dataset"`
	Kind           string          `json:"kind"`
	Body           json.RawMessage `json:"-"`
	Counts         map[string]int  `json:"counts"`
	Actor          string          `json:"actor"`
	IdempotencyKey string          `json:"idempotency_key,omitempty"`
	ReceivedAt     time.Time       `json:"received_at"`
}
