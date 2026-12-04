// Package conclab_test runs the concurrency lab against an in-memory store that behaves
// like the Postgres adapter (row lock + optimistic version), so the runner's own
// concurrency control is tested without a database. Run with -race where cgo is available.
package conclab_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"chabagan/internal/core/conclab"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

type store struct {
	ports.IncidentCommand // unused methods panic if called
	mu                    sync.Mutex
	seq                   int64
	incs                  map[domain.IncidentID]domain.Incident
	events                map[domain.IncidentID][]domain.EventType
	declares              int
}

func newStore() *store {
	return &store{incs: map[domain.IncidentID]domain.Incident{}, events: map[domain.IncidentID][]domain.EventType{}}
}

func (s *store) Declare(ctx context.Context, c ports.DeclareIncident) (domain.Incident, error) {
	if err := ctx.Err(); err != nil {
		return domain.Incident{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	s.declares++
	inc := domain.Incident{ID: domain.FormatIncidentID(s.seq), Seq: s.seq, Title: c.Title, Service: c.Service,
		Severity: c.Severity, Status: domain.StatusDetected, Labels: c.Labels, Version: 1}
	s.incs[inc.ID] = inc
	s.events[inc.ID] = []domain.EventType{domain.EventIncidentDetected, domain.EventSeverityChanged}
	return inc, nil
}

func (s *store) ChangeSeverity(_ context.Context, c ports.ChangeSeverity) (domain.Incident, error) {
	s.mu.Lock() // the row lock
	defer s.mu.Unlock()
	inc := s.incs[c.IncidentID]
	if c.ExpectedVersion != nil && *c.ExpectedVersion != inc.Version {
		return domain.Incident{}, domain.ErrConcurrentUpdate(string(inc.ID), inc.Status, inc.Version)
	}
	if inc.Severity == c.Severity {
		return inc, nil
	}
	inc.Severity = c.Severity
	inc.Version++
	s.incs[c.IncidentID] = inc
	s.events[inc.ID] = append(s.events[inc.ID], domain.EventSeverityChanged)
	return inc, nil
}

func (s *store) Get(_ context.Context, id domain.IncidentID) (ports.IncidentView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inc, ok := s.incs[id]
	if !ok {
		return ports.IncidentView{}, domain.ErrNotFound("incident", string(id))
	}
	return ports.IncidentView{Incident: inc}, nil
}

func (s *store) History(_ context.Context, f ports.HistoryFilter) ([]domain.HistoryEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.HistoryEvent
	for _, t := range s.events[f.IncidentID] {
		out = append(out, domain.HistoryEvent{Type: t, IncidentID: f.IncidentID})
	}
	return out, nil
}

type claims struct {
	mu   sync.Mutex
	vals map[string]string
	own  map[string]bool
}

func (c *claims) Claim(_ context.Context, key string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.own[key] {
		return false, nil
	}
	c.own[key] = true
	return true, nil
}

func (c *claims) Finish(_ context.Context, key, v string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.vals[key] = v
	return nil
}

func (c *claims) Await(ctx context.Context, key string) (string, error) {
	for {
		c.mu.Lock()
		v, ok := c.vals[key]
		c.mu.Unlock()
		if ok {
			return v, nil
		}
		select {
		case <-time.After(time.Millisecond):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

func run(t *testing.T, cfg conclab.Config) (*store, *conclab.Result, []conclab.Event) {
	t.Helper()
	st := newStore()
	out := make(chan conclab.Event, 16)
	deps := conclab.Deps{Incidents: st, Claims: &claims{vals: map[string]string{}, own: map[string]bool{}}}
	go conclab.Run(context.Background(), deps, cfg, domain.Actor{ID: "sre-demo", Role: domain.RoleSRE}, out)
	var evs []conclab.Event
	var res *conclab.Result
	for ev := range out {
		evs = append(evs, ev)
		if ev.Result != nil {
			res = ev.Result
		}
	}
	if res == nil {
		t.Fatal("no result event")
	}
	return st, res, evs
}

func TestFanOutDeclaresEachJobOnceWithDuplicates(t *testing.T) {
	st, res, evs := run(t, conclab.Config{Incidents: 200, Workers: 16, DuplicatePct: 30, HotIncidents: 4, WritersPerHot: 12, Seed: 7})
	for _, c := range res.Checks {
		if !c.OK {
			t.Errorf("check failed: %s: %s", c.Name, c.Observed)
		}
	}
	if st.declares != 200 || res.Committed != 200 || res.Duplicates == 0 {
		t.Fatalf("declares %d committed %d duplicates %d", st.declares, res.Committed, res.Duplicates)
	}
	if res.PeakInFlight < 2 {
		t.Fatalf("expected parallel workers, peak in flight %d", res.PeakInFlight)
	}
	if evs[0].Type != "start" || evs[len(evs)-1].Type != "result" {
		t.Fatalf("stream must start with start and end with result: %s .. %s", evs[0].Type, evs[len(evs)-1].Type)
	}
}

func TestContentionLosesNoUpdate(t *testing.T) {
	st, res, _ := run(t, conclab.Config{Incidents: 3, Workers: 3, HotIncidents: 3, WritersPerHot: 24, Seed: 11})
	if len(res.Hot) != 3 {
		t.Fatalf("hot incidents %d", len(res.Hot))
	}
	for _, h := range res.Hot {
		if !h.Serial || h.Final != 25 || st.incs[domain.IncidentID(h.ID)].Version != 25 {
			t.Fatalf("lost update on %s: %+v", h.ID, h)
		}
	}
}

func TestCancelAfterStopsCleanly(t *testing.T) {
	st, res, _ := run(t, conclab.Config{Incidents: 500, Workers: 2, ThinkMS: 20, CancelAfterMS: 120, Seed: 3})
	if !res.Cancelled || res.Committed >= 500 || res.Committed != st.declares {
		t.Fatalf("cancelled %v committed %d declares %d", res.Cancelled, res.Committed, st.declares)
	}
	for _, c := range res.Checks {
		if !c.OK {
			t.Errorf("check failed: %s: %s", c.Name, c.Observed)
		}
	}
}

func TestNormalizeClampsUnsafeInput(t *testing.T) {
	c := conclab.Config{Incidents: 100000, Workers: 9999, ThinkMS: 99999, HotIncidents: 99, WritersPerHot: 999, DuplicatePct: 100}.Normalize()
	if c.Incidents != conclab.MaxIncidents || c.Workers != conclab.MaxWorkers || c.HotIncidents != conclab.MaxHot ||
		c.WritersPerHot != conclab.MaxWriters || c.DuplicatePct != 50 || c.ThinkMS != 50 {
		t.Fatalf("not clamped: %+v", c)
	}
}
