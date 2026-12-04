package ports

import (
	"context"
	"time"

	"chabagan/internal/core/domain"
)

// AuditStore is the platform's state store and audit trail (Postgres in production,
// in-memory in unit tests). Every state change, its history event and its outbox
// message are written in one transaction through WithinTx, so they can never diverge.
type AuditStore interface {
	// WithinTx runs fn in one transaction. If fn returns an error, nothing is written.
	WithinTx(ctx context.Context, fn func(ctx context.Context, tx AuditTx) error) error

	GetIncident(ctx context.Context, id domain.IncidentID) (domain.Incident, error)
	ListIncidents(ctx context.Context, f IncidentFilter) (IncidentPage, error)
	History(ctx context.Context, f HistoryFilter) ([]domain.HistoryEvent, error)
	Verifications(ctx context.Context, id domain.IncidentID) ([]domain.Verification, error)
	Closures(ctx context.Context, id domain.IncidentID) ([]domain.Closure, error)
}

// AuditTx is the write side, available only inside a transaction.
type AuditTx interface {
	FixtureActionsPaused(ctx context.Context) (bool, error)
	FixtureAutonomy(ctx context.Context) (int, error)
	ConsumeFixtureRefresh(ctx context.Context, now time.Time, limit int) (bool, error)
	NextIncidentSeq(ctx context.Context) (int64, error)
	InsertIncident(ctx context.Context, inc domain.Incident) error
	// LockIncident reads an incident and locks its row until the transaction ends
	// (SELECT ... FOR UPDATE), so concurrent decisions on one incident serialize.
	LockIncident(ctx context.Context, id domain.IncidentID) (domain.Incident, error)
	// UpdateIncident writes inc only if the stored version still equals
	// expectedVersion (optimistic locking). Otherwise it returns CONCURRENT_UPDATE.
	UpdateIncident(ctx context.Context, inc domain.Incident, expectedVersion int) error
	AppendHistory(ctx context.Context, ev domain.HistoryEvent) (int64, error)
	Enqueue(ctx context.Context, msg domain.OutboxMessage) error

	InsertVerification(ctx context.Context, v domain.Verification) (int64, error)
	LatestVerification(ctx context.Context, id domain.IncidentID) (*domain.Verification, error)
	InsertClosure(ctx context.Context, c domain.Closure) (int64, error)
	OpenClosure(ctx context.Context, id domain.IncidentID) (*domain.Closure, error)
	MarkClosureReopened(ctx context.Context, closureID int64, at time.Time, reason string) error
}

// IncidentFilter selects incidents for the list view (keyset pagination on Cursor).
type IncidentFilter struct {
	Status   domain.Status
	Severity domain.Severity
	Service  string
	Limit    int
	Cursor   int64 // return incidents with seq < Cursor; 0 = from the newest
	// Synthetic incidents from the concurrency lab carry labels.drill. They are left out
	// unless IncludeDrill is set, or Drill names one run.
	Drill        string
	IncludeDrill bool
}

// IncidentPage is one page of incidents.
type IncidentPage struct {
	Items      []domain.Incident `json:"items"`
	NextCursor int64             `json:"next_cursor,omitempty"`
}

// HistoryFilter selects history events by incident or by entity.
type HistoryFilter struct {
	IncidentID domain.IncidentID
	EntityID   string
	Limit      int
}
