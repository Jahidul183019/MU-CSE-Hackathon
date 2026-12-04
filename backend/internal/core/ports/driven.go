// Package ports defines the hexagon's boundary (statement Section 19). Driven ports
// are what the core needs from the outside world. The driving port is how the
// outside world (HTTP API, worker, agent) drives the core.
//
// Contract file (owner M1, frozen at H2). Adapters live in internal/adapters/**
// and are chosen in the composition root (cmd/api, cmd/worker) from config.
package ports

import (
	"context"
	"time"

	"chabagan/internal/core/domain"
)

// MetricsQuery reads metric series (fixture adapter, or Prometheus via PromQL). Owner M2.
type MetricsQuery interface {
	QueryRange(ctx context.Context, q domain.MetricQuery) ([]domain.Series, error)
}

// LogQuery reads log lines (fixture adapter, or Loki via LogQL). Owner M2.
type LogQuery interface {
	QueryLogs(ctx context.Context, q domain.LogQueryRequest) ([]domain.LogLine, error)
}

// TraceQuery reads spans (fixture adapter, or Tempo via TraceQL). Owner M2.
type TraceQuery interface {
	GetTrace(ctx context.Context, traceID string) ([]domain.Span, error)
	SearchSpans(ctx context.Context, q domain.SpanQuery) ([]domain.Span, error)
}

// ChangeEvents reads configuration history from the four change sources. Owner M1.
type ChangeEvents interface {
	ListChanges(ctx context.Context, f domain.ChangeFilter) ([]domain.ChangeEvent, error)
	GetRevision(ctx context.Context, id string) (domain.ChangeEvent, error)
}

// Remediation applies declarative actions (sim cluster, or a Git PR). Owner M1.
// Apply must be idempotent on ActionCommand.IdempotencyKey.
type Remediation interface {
	DryRun(ctx context.Context, cmd domain.ActionCommand) (domain.ActionOutcome, error)
	Apply(ctx context.Context, cmd domain.ActionCommand) (domain.ActionOutcome, error)
}

// GitHost is where a field-level revert PR is proposed (R11; simulated gitpr adapter
// today, a GitHub/GitLab client later). Every step has an undo for the saga.
type GitHost interface {
	CreateBranch(ctx context.Context, repo, branch, base string) error
	DeleteBranch(ctx context.Context, repo, branch string) error
	CommitPatch(ctx context.Context, pr domain.RevertPR) (sha string, err error)
	OpenPR(ctx context.Context, pr domain.RevertPR) (domain.PRState, error)
	ClosePR(ctx context.Context, repo string, number int) error
	CIStatus(ctx context.Context, repo string, number int) (string, error)
	Merge(ctx context.Context, repo string, number int) (mergeSHA string, err error)
	RevertMerge(ctx context.Context, repo, mergeSHA string) (revertSHA string, err error)
	WaitSynced(ctx context.Context, repo, mergeSHA string, timeout time.Duration) (time.Time, error)
}

// TelemetryIngest stores telemetry and change events pushed by real clients (Postman,
// an exporter, tools/send_live.py), append-only and per named dataset. The live ingest
// adapter assembles a dataset into the same domain types the fixture adapter produces.
type TelemetryIngest interface {
	CreateDataset(ctx context.Context, d domain.IngestDataset) (domain.IngestDataset, error)
	Dataset(ctx context.Context, id string) (domain.IngestDataset, bool, error)
	Datasets(ctx context.Context) ([]domain.IngestDataset, error)
	// AppendBatch stores one batch and bumps the dataset version. It reports false when
	// a batch with the same idempotency key is already stored (a replay: no second effect).
	AppendBatch(ctx context.Context, b domain.IngestBatch) (bool, error)
	Batches(ctx context.Context, dataset string) ([]domain.IngestBatch, error)
}

// Reasoning is the AI (Claude, rules fallback, or fault replay). Owner M3.
// It returns raw output; output guardrails validate it before use.
type Reasoning interface {
	Name() string
	Reason(ctx context.Context, req domain.ReasoningRequest) (domain.ReasoningResult, error)
}

// Notification informs humans. Owner M1.
type Notification interface {
	Notify(ctx context.Context, n domain.Notification) error
}

// Clock is injected so every decision is testable and uses one time source.
type Clock interface {
	Now() time.Time
}
