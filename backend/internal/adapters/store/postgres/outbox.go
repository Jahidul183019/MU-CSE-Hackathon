package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"chabagan/internal/core/domain"
)

// OutboxChannel is the LISTEN/NOTIFY channel that wakes workers when work is committed.
const OutboxChannel = "chabagan_outbox"

// Claim leases up to n ready messages to worker. FOR UPDATE SKIP LOCKED means
// concurrent workers never claim the same row. A message whose lease expired
// (its worker died) becomes claimable again.
func (s *Store) Claim(ctx context.Context, worker string, n int, lease time.Duration) ([]domain.OutboxMessage, error) {
	rows, err := s.pool.Query(ctx, `
		UPDATE outbox SET claimed_by = $1, lease_until = now() + make_interval(secs => $2), attempts = attempts + 1
		WHERE id IN (
			SELECT id FROM outbox
			WHERE status = 'pending' AND available_at <= now() AND (lease_until IS NULL OR lease_until < now())
			ORDER BY id
			LIMIT $3
			FOR UPDATE SKIP LOCKED)
		RETURNING id, topic, msg_key, payload, attempts, created_at`, worker, lease.Seconds(), n)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	var out []domain.OutboxMessage
	for rows.Next() {
		var m domain.OutboxMessage
		var payload []byte
		if err := rows.Scan(&m.ID, &m.Topic, &m.Key, &payload, &m.Attempts, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Payload = payload
		out = append(out, m)
	}
	return out, classify(rows.Err())
}

// Complete marks a claimed message done. It only succeeds for the current lease holder.
func (s *Store) Complete(ctx context.Context, id int64, worker string) error {
	_, err := s.pool.Exec(ctx, `UPDATE outbox SET status = 'done', processed_at = now(), lease_until = NULL
		WHERE id = $1 AND claimed_by = $2`, id, worker)
	return classify(err)
}

// Fail schedules a retry after backoff. After maxAttempts the message is parked as
// "dead" for a human to inspect; it is never silently dropped.
func (s *Store) Fail(ctx context.Context, id int64, worker string, cause error, backoff time.Duration, maxAttempts int) error {
	_, err := s.pool.Exec(ctx, `UPDATE outbox SET
		status = CASE WHEN attempts >= $3 THEN 'dead' ELSE 'pending' END,
		available_at = now() + make_interval(secs => $4), last_error = $5, lease_until = NULL, claimed_by = NULL
		WHERE id = $1 AND claimed_by = $2`, id, worker, maxAttempts, backoff.Seconds(), cause.Error())
	return classify(err)
}

// OutboxStats reports queue depth, the age of the oldest pending message and dead letters.
type OutboxStats struct {
	Pending       int64   `json:"pending"`
	Dead          int64   `json:"dead"`
	OldestSeconds float64 `json:"oldest_pending_seconds"`
}

// Stats returns the current outbox stats (dashboard backpressure signal, /readyz details).
func (s *Store) Stats(ctx context.Context) (OutboxStats, error) {
	var st OutboxStats
	err := s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE status = 'pending'),
		count(*) FILTER (WHERE status = 'dead'),
		COALESCE(EXTRACT(EPOCH FROM now() - min(created_at) FILTER (WHERE status = 'pending')), 0)::float8
		FROM outbox`).Scan(&st.Pending, &st.Dead, &st.OldestSeconds)
	return st, classify(err)
}

// PurgeDone deletes delivered messages older than keep (the history table keeps the facts).
func (s *Store) PurgeDone(ctx context.Context, keep time.Duration) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM outbox WHERE status = 'done' AND processed_at < now() - make_interval(secs => $1)`, keep.Seconds())
	return tag.RowsAffected(), classify(err)
}

// Listener waits on LISTEN/NOTIFY so workers wake as soon as work commits, instead
// of polling tightly. Polling every timeout remains the safety net.
type Listener struct {
	pool    *pgxpool.Pool
	channel string
	conn    *pgxpool.Conn
}

// NewListener creates a listener on channel.
func NewListener(pool *pgxpool.Pool, channel string) *Listener {
	return &Listener{pool: pool, channel: channel}
}

// Wait blocks until a notification arrives or timeout passes. It returns true on a
// notification. On connection errors it reconnects on the next call.
func (l *Listener) Wait(ctx context.Context, timeout time.Duration) bool {
	if l.conn == nil {
		c, err := l.pool.Acquire(ctx)
		if err != nil {
			sleep(ctx, timeout)
			return false
		}
		if _, err := c.Exec(ctx, "LISTEN "+l.channel); err != nil {
			c.Release()
			sleep(ctx, timeout)
			return false
		}
		l.conn = c
	}
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, err := l.conn.Conn().WaitForNotification(wctx)
	if err == nil {
		return true
	}
	if wctx.Err() == nil { // a real connection error, not our timeout
		l.Close()
	}
	return false
}

// Close releases the listening connection.
func (l *Listener) Close() {
	if l.conn != nil {
		_ = l.conn.Conn().Close(context.Background())
		l.conn.Release()
		l.conn = nil
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}
