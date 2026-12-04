package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"chabagan/internal/platform/idempotency"
)

// ---- idempotency keys (shared by both API instances) ----

// Idempotency is the Postgres idempotency.Store.
type Idempotency struct{ s *Store }

var _ idempotency.Store = Idempotency{}

// Idempotency returns the idempotency-key store backed by this database.
func (s *Store) Idempotency() Idempotency { return Idempotency{s: s} }

// Reserve claims a key atomically with INSERT ... ON CONFLICT DO NOTHING.
func (i Idempotency) Reserve(ctx context.Context, key, scope, hash, actorID string, staleAfter time.Duration) (idempotency.Record, bool, error) {
	tag, err := i.s.pool.Exec(ctx, `INSERT INTO idempotency_keys (key, scope, request_hash, state, actor_id)
		VALUES ($1, $2, $3, 'in_progress', $4) ON CONFLICT (key) DO NOTHING`, key, scope, hash, actorID)
	if err != nil {
		return idempotency.Record{}, false, classify(err)
	}
	if tag.RowsAffected() == 1 {
		return idempotency.Record{Key: key, Scope: scope, RequestHash: hash, State: idempotency.StateInProgress}, true, nil
	}
	// Take over a reservation abandoned by a crashed instance.
	tag, err = i.s.pool.Exec(ctx, `UPDATE idempotency_keys SET scope = $2, request_hash = $3, actor_id = $4, created_at = now()
		WHERE key = $1 AND state = 'in_progress' AND created_at < now() - make_interval(secs => $5)`,
		key, scope, hash, actorID, staleAfter.Seconds())
	if err != nil {
		return idempotency.Record{}, false, classify(err)
	}
	if tag.RowsAffected() == 1 {
		return idempotency.Record{Key: key, Scope: scope, RequestHash: hash, State: idempotency.StateInProgress}, true, nil
	}
	rec, ok, err := i.Get(ctx, key)
	if err != nil {
		return rec, false, err
	}
	if !ok { // released between our INSERT and SELECT: try once more
		return i.Reserve(ctx, key, scope, hash, actorID, staleAfter)
	}
	return rec, false, nil
}

// Complete stores the final response for replay.
func (i Idempotency) Complete(ctx context.Context, key string, status int, contentType string, body []byte) error {
	_, err := i.s.pool.Exec(ctx, `UPDATE idempotency_keys SET state = 'completed', status_code = $2, content_type = $3,
		body = $4, completed_at = now() WHERE key = $1`, key, status, contentType, body)
	return classify(err)
}

// Release drops an unfinished reservation so the key can be used again.
func (i Idempotency) Release(ctx context.Context, key string) error {
	_, err := i.s.pool.Exec(ctx, "DELETE FROM idempotency_keys WHERE key = $1 AND state = 'in_progress'", key)
	return classify(err)
}

// Get returns a key's record.
func (i Idempotency) Get(ctx context.Context, key string) (idempotency.Record, bool, error) {
	var r idempotency.Record
	var status *int
	err := i.s.pool.QueryRow(ctx, `SELECT key, scope, request_hash, state, status_code, content_type, COALESCE(body, ''::bytea), created_at
		FROM idempotency_keys WHERE key = $1`, key).Scan(&r.Key, &r.Scope, &r.RequestHash, &r.State, &status, &r.ContentType, &r.Body, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, nil
	}
	if status != nil {
		r.StatusCode = *status
	}
	return r, err == nil, classify(err)
}

// PurgeIdempotency removes abandoned reservations and completed keys older than keep.
func (s *Store) PurgeIdempotency(ctx context.Context, keep time.Duration) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM idempotency_keys WHERE created_at < now() - make_interval(secs => $1)`, keep.Seconds())
	return tag.RowsAffected(), classify(err)
}

// ---- worker liveness and leader leases ----

// Heartbeat records that a worker is alive.
func (s *Store) Heartbeat(ctx context.Context, workerID, instance, version string, startedAt time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO worker_heartbeats (worker_id, instance, version, started_at, beat_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (worker_id) DO UPDATE SET instance = EXCLUDED.instance, version = EXCLUDED.version, beat_at = now()`,
		workerID, instance, version, startedAt)
	return classify(err)
}

// LastHeartbeat returns the age of the freshest worker heartbeat. It reports false if none exists.
func (s *Store) LastHeartbeat(ctx context.Context) (time.Duration, bool, error) {
	var age *float64
	err := s.pool.QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM now() - max(beat_at))::float8 FROM worker_heartbeats`).Scan(&age)
	if err != nil || age == nil {
		return 0, false, classify(err)
	}
	return time.Duration(*age * float64(time.Second)), true, nil
}

// AcquireLease takes or renews a named lease. It returns true if holder now holds it.
// Only the leader runs scheduled jobs, so N workers never fire the same timer twice.
func (s *Store) AcquireLease(ctx context.Context, name, holder string, ttl time.Duration) (bool, error) {
	var got string
	err := s.pool.QueryRow(ctx, `INSERT INTO leases (name, holder, lease_until, acquired_at)
		VALUES ($1, $2, now() + make_interval(secs => $3), now())
		ON CONFLICT (name) DO UPDATE SET holder = EXCLUDED.holder, lease_until = EXCLUDED.lease_until,
			acquired_at = CASE WHEN leases.holder = EXCLUDED.holder THEN leases.acquired_at ELSE now() END
		WHERE leases.holder = EXCLUDED.holder OR leases.lease_until < now()
		RETURNING holder`, name, holder, ttl.Seconds()).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, classify(err)
	}
	return got == holder, nil
}

// ReleaseLease gives up a lease on shutdown so another worker takes over at once.
func (s *Store) ReleaseLease(ctx context.Context, name, holder string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM leases WHERE name = $1 AND holder = $2", name, holder)
	return classify(err)
}

// LeaseHolder reports who holds a lease right now ("" if nobody).
func (s *Store) LeaseHolder(ctx context.Context, name string) (string, error) {
	var holder string
	err := s.pool.QueryRow(ctx, "SELECT holder FROM leases WHERE name = $1 AND lease_until > now()", name).Scan(&holder)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return holder, classify(err)
}
