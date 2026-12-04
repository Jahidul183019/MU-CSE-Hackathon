// Package memory is an in-memory AuditStore for unit tests and offline experiments.
// Transactions are serialized by one mutex and rolled back by restoring a snapshot.
// Production uses the postgres adapter. Both pass the same service tests.
package memory

import (
	"context"
	"sort"
	"sync"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

type state struct {
	fixtureActionsPaused bool
	fixtureAutonomy      int
	fixtureBudgetHour    string
	fixtureBudgetUsed    int
	seq                  int64
	incidents            map[domain.IncidentID]domain.Incident
	history              []domain.HistoryEvent
	outbox               []domain.OutboxMessage
	verifications        []domain.Verification
	closures             []domain.Closure
}

func (s state) clone() state {
	c := s
	c.incidents = make(map[domain.IncidentID]domain.Incident, len(s.incidents))
	for k, v := range s.incidents {
		c.incidents[k] = v
	}
	c.history = append([]domain.HistoryEvent(nil), s.history...)
	c.outbox = append([]domain.OutboxMessage(nil), s.outbox...)
	c.verifications = append([]domain.Verification(nil), s.verifications...)
	c.closures = append([]domain.Closure(nil), s.closures...)
	return c
}

// Store is the in-memory AuditStore.
type Store struct {
	mu sync.Mutex
	st state
}

var _ ports.AuditStore = (*Store)(nil)

// New returns an empty store.
func New() *Store {
	return &Store{st: state{incidents: map[domain.IncidentID]domain.Incident{}, fixtureAutonomy: 2}}
}

// WithinTx runs fn atomically. On error, every write is discarded.
func (s *Store) WithinTx(ctx context.Context, fn func(ctx context.Context, tx ports.AuditTx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot := s.st.clone()
	if err := fn(ctx, &tx{st: &s.st}); err != nil {
		s.st = snapshot
		return err
	}
	return nil
}

// GetIncident returns one incident or NOT_FOUND.
func (s *Store) GetIncident(_ context.Context, id domain.IncidentID) (domain.Incident, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inc, ok := s.st.incidents[id]
	if !ok {
		return domain.Incident{}, domain.ErrNotFound("incident", string(id))
	}
	return inc, nil
}

// ListIncidents returns incidents newest first with keyset pagination.
func (s *Store) ListIncidents(_ context.Context, f ports.IncidentFilter) (ports.IncidentPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := make([]domain.Incident, 0, len(s.st.incidents))
	for _, inc := range s.st.incidents {
		if (f.Status == "" || inc.Status == f.Status) && (f.Severity == "" || inc.Severity == f.Severity) &&
			(f.Service == "" || inc.Service == f.Service) && (f.Cursor == 0 || inc.Seq < f.Cursor) {
			all = append(all, inc)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Seq > all[j].Seq })
	page := ports.IncidentPage{Items: all}
	if f.Limit > 0 && len(all) > f.Limit {
		page.Items = all[:f.Limit]
		page.NextCursor = page.Items[f.Limit-1].Seq
	}
	return page, nil
}

// History returns events in the order they were written.
func (s *Store) History(_ context.Context, f ports.HistoryFilter) ([]domain.HistoryEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.HistoryEvent{}
	for _, ev := range s.st.history {
		if (f.IncidentID != "" && ev.IncidentID == f.IncidentID) || (f.EntityID != "" && ev.EntityID == f.EntityID) {
			out = append(out, ev)
			if f.Limit > 0 && len(out) == f.Limit {
				break
			}
		}
	}
	return out, nil
}

// Verifications returns an incident's verifications, oldest first.
func (s *Store) Verifications(_ context.Context, id domain.IncidentID) ([]domain.Verification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.Verification{}
	for _, v := range s.st.verifications {
		if v.IncidentID == id {
			out = append(out, v)
		}
	}
	return out, nil
}

// Closures returns an incident's closures, oldest first.
func (s *Store) Closures(_ context.Context, id domain.IncidentID) ([]domain.Closure, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.Closure{}
	for _, c := range s.st.closures {
		if c.IncidentID == id {
			out = append(out, c)
		}
	}
	return out, nil
}

// Outbox returns a copy of every enqueued message (for tests).
func (s *Store) Outbox() []domain.OutboxMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]domain.OutboxMessage(nil), s.st.outbox...)
}

type tx struct{ st *state }

func (t *tx) FixtureAutonomy(_ context.Context) (int, error) { return t.st.fixtureAutonomy, nil }
func (t *tx) ConsumeFixtureRefresh(_ context.Context, now time.Time, limit int) (bool, error) {
	hour := now.UTC().Format("2006-01-02T15")
	if hour != t.st.fixtureBudgetHour {
		t.st.fixtureBudgetHour, t.st.fixtureBudgetUsed = hour, 0
	}
	if t.st.fixtureBudgetUsed >= limit {
		return false, nil
	}
	t.st.fixtureBudgetUsed++
	return true, nil
}
func (s *Store) FixtureAutonomy(_ context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.fixtureAutonomy, nil
}
func (s *Store) SetFixtureAutonomy(_ context.Context, level int, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.fixtureAutonomy = level
	return nil
}

func (t *tx) FixtureActionsPaused(_ context.Context) (bool, error) {
	return t.st.fixtureActionsPaused, nil
}

func (s *Store) FixtureActionsPaused(_ context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.fixtureActionsPaused, nil
}

func (s *Store) SetFixtureActionsPaused(_ context.Context, paused bool, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.fixtureActionsPaused = paused
	return nil
}

func (t *tx) NextIncidentSeq(context.Context) (int64, error) {
	t.st.seq++
	return t.st.seq, nil
}

func (t *tx) InsertIncident(_ context.Context, inc domain.Incident) error {
	t.st.incidents[inc.ID] = inc
	return nil
}

func (t *tx) LockIncident(_ context.Context, id domain.IncidentID) (domain.Incident, error) {
	inc, ok := t.st.incidents[id]
	if !ok {
		return domain.Incident{}, domain.ErrNotFound("incident", string(id))
	}
	return inc, nil
}

func (t *tx) UpdateIncident(_ context.Context, inc domain.Incident, expectedVersion int) error {
	cur, ok := t.st.incidents[inc.ID]
	if !ok {
		return domain.ErrNotFound("incident", string(inc.ID))
	}
	if cur.Version != expectedVersion {
		return domain.ErrConcurrentUpdate(string(inc.ID), cur.Status, cur.Version)
	}
	t.st.incidents[inc.ID] = inc
	return nil
}

func (t *tx) AppendHistory(_ context.Context, ev domain.HistoryEvent) (int64, error) {
	ev.ID = int64(len(t.st.history) + 1)
	t.st.history = append(t.st.history, ev)
	return ev.ID, nil
}

func (t *tx) Enqueue(_ context.Context, msg domain.OutboxMessage) error {
	msg.ID = int64(len(t.st.outbox) + 1)
	t.st.outbox = append(t.st.outbox, msg)
	return nil
}

func (t *tx) InsertVerification(_ context.Context, v domain.Verification) (int64, error) {
	v.ID = int64(len(t.st.verifications) + 1)
	t.st.verifications = append(t.st.verifications, v)
	return v.ID, nil
}

func (t *tx) LatestVerification(_ context.Context, id domain.IncidentID) (*domain.Verification, error) {
	for i := len(t.st.verifications) - 1; i >= 0; i-- {
		if t.st.verifications[i].IncidentID == id {
			v := t.st.verifications[i]
			return &v, nil
		}
	}
	return nil, nil
}

func (t *tx) InsertClosure(_ context.Context, c domain.Closure) (int64, error) {
	c.ID = int64(len(t.st.closures) + 1)
	t.st.closures = append(t.st.closures, c)
	return c.ID, nil
}

func (t *tx) OpenClosure(_ context.Context, id domain.IncidentID) (*domain.Closure, error) {
	for i := len(t.st.closures) - 1; i >= 0; i-- {
		if c := t.st.closures[i]; c.IncidentID == id && c.ReopenedAt == nil {
			return &c, nil
		}
	}
	return nil, nil
}

func (t *tx) MarkClosureReopened(_ context.Context, closureID int64, at time.Time, reason string) error {
	for i := range t.st.closures {
		if t.st.closures[i].ID == closureID {
			t.st.closures[i].ReopenedAt = &at
			t.st.closures[i].ReopenReason = reason
			return nil
		}
	}
	return domain.ErrNotFound("closure", "")
}
