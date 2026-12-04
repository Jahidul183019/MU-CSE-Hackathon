// Package postgres is the production AuditStore. Postgres is the one coordination
// point shared by both API instances and every worker. It provides:
//   - UNIQUE idempotency keys;
//   - optimistic versions plus row locks;
//   - an append-only history (trigger-enforced);
//   - a transactional outbox claimed with SKIP LOCKED;
//   - advisory-lock migrations and lease-based leader election.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// PoolConfig sizes the connection pool (plan section 7.2 connection budgets).
type PoolConfig struct {
	URL              string
	MaxConns         int32
	StatementTimeout time.Duration
	ConnectTimeout   time.Duration // how long to wait for the database at startup
}

// Open connects, retrying with back-off until the database is ready or ConnectTimeout passes.
func Open(ctx context.Context, cfg PoolConfig, log *slog.Logger) (*pgxpool.Pool, error) {
	pc, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	if cfg.MaxConns > 0 {
		pc.MaxConns = cfg.MaxConns
	}
	if cfg.StatementTimeout > 0 {
		pc.ConnConfig.RuntimeParams["statement_timeout"] = fmt.Sprintf("%d", cfg.StatementTimeout.Milliseconds())
	}
	pc.ConnConfig.RuntimeParams["application_name"] = "chabagan"
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(cfg.ConnectTimeout)
	backoff := 250 * time.Millisecond
	for {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err = pool.Ping(pingCtx)
		cancel()
		if err == nil {
			return pool, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			pool.Close()
			return nil, fmt.Errorf("database not reachable after %s: %w", cfg.ConnectTimeout, err)
		}
		log.Warn("waiting for database", "err", err, "retry_in", backoff)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		}
		if backoff < 4*time.Second {
			backoff *= 2
		}
	}
}

// Store implements ports.AuditStore on Postgres.
type Store struct {
	pool *pgxpool.Pool
}

var _ ports.AuditStore = (*Store)(nil)

// New wraps a pool.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Pool exposes the pool to sibling adapters in the composition root.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// WithinTx runs fn in one READ COMMITTED transaction. Row locks (FOR UPDATE) and
// optimistic versions handle the concurrency.
func (s *Store) WithinTx(ctx context.Context, fn func(ctx context.Context, tx ports.AuditTx) error) error {
	pgtx, err := s.pool.Begin(ctx)
	if err != nil {
		return classify(err)
	}
	defer func() { _ = pgtx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(ctx, &txn{tx: pgtx}); err != nil {
		return classify(err)
	}
	return classify(pgtx.Commit(ctx))
}

// Ping reports whether the store is reachable (used by /readyz).
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

type txn struct{ tx pgx.Tx }

// classify turns driver errors into domain errors. Connectivity problems become
// STORE_UNAVAILABLE, so remediation fails closed and the API answers 503, not 500.
func classify(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := domain.AsError(err); ok {
		return err
	}
	var ce *pgconn.ConnectError
	var ne net.Error
	if errors.As(err, &ce) || errors.As(err, &ne) || pgconn.Timeout(err) || errors.Is(err, pgx.ErrTxClosed) ||
		errors.Is(err, context.DeadlineExceeded) {
		return domain.ErrStoreUnavailable(err)
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && (pe.Code == "57P01" || pe.Code == "57P03" || pe.Code == "08006" || pe.Code == "08001") {
		return domain.ErrStoreUnavailable(err) // admin shutdown, cannot connect now, connection failure
	}
	return err
}

func toJSON(m map[string]any) any {
	if m == nil {
		return nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return string(b)
}

func fromJSON(b []byte) map[string]any {
	if len(b) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]any{"_raw": string(b)}
	}
	return m
}
