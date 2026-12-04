// Package idempotency defines the edge's idempotency-key store (plan section 7.1 C1).
// A key is reserved before the handler runs and completed with the response it
// produced. The reservation is atomic (a UNIQUE key in Postgres), so it holds even
// when the two submissions land on different API instances.
package idempotency

import (
	"context"
	"sync"
	"time"
)

// State of a key.
const (
	StateInProgress = "in_progress"
	StateCompleted  = "completed"
)

// Record is a stored key and, once completed, the response it produced.
type Record struct {
	Key         string
	Scope       string
	RequestHash string
	State       string
	StatusCode  int
	ContentType string
	Body        []byte
	CreatedAt   time.Time
}

// Store persists idempotency keys.
type Store interface {
	// Reserve claims key for a new request. It returns reserved=true when this caller
	// now owns the key. Otherwise it returns the existing record. A reservation older
	// than staleAfter (its instance died mid-request) is taken over.
	Reserve(ctx context.Context, key, scope, requestHash, actorID string, staleAfter time.Duration) (rec Record, reserved bool, err error)
	// Complete stores the final response for replay.
	Complete(ctx context.Context, key string, status int, contentType string, body []byte) error
	// Release drops a reservation whose request did not succeed, so the same key may
	// be retried later. A refused action can be resubmitted after approval.
	Release(ctx context.Context, key string) error
	// Get returns the current record, if any.
	Get(ctx context.Context, key string) (Record, bool, error)
}

// Memory is an in-process Store for tests.
type Memory struct {
	mu   sync.Mutex
	recs map[string]Record
	now  func() time.Time
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory { return &Memory{recs: map[string]Record{}, now: time.Now} }

// Reserve implements Store.
func (m *Memory) Reserve(_ context.Context, key, scope, hash, _ string, staleAfter time.Duration) (Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.recs[key]; ok {
		stale := r.State == StateInProgress && m.now().Sub(r.CreatedAt) > staleAfter
		if !stale {
			return r, false, nil
		}
	}
	r := Record{Key: key, Scope: scope, RequestHash: hash, State: StateInProgress, CreatedAt: m.now()}
	m.recs[key] = r
	return r, true, nil
}

// Complete implements Store.
func (m *Memory) Complete(_ context.Context, key string, status int, ct string, body []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.recs[key]
	r.State, r.StatusCode, r.ContentType, r.Body = StateCompleted, status, ct, append([]byte(nil), body...)
	m.recs[key] = r
	return nil
}

// Release implements Store.
func (m *Memory) Release(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.recs, key)
	return nil
}

// Get implements Store.
func (m *Memory) Get(_ context.Context, key string) (Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recs[key]
	return r, ok, nil
}
