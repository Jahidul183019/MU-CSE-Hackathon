package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/events"
	"chabagan/internal/platform/obs"
)

type fakeQueue struct {
	mu        sync.Mutex
	pending   []domain.OutboxMessage
	completed []int64
	failed    []int64
}

func (q *fakeQueue) Claim(_ context.Context, _ string, n int, _ time.Duration) ([]domain.OutboxMessage, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if n > len(q.pending) {
		n = len(q.pending)
	}
	out := q.pending[:n]
	q.pending = q.pending[n:]
	for i := range out {
		out[i].Attempts++
	}
	return out, nil
}

func (q *fakeQueue) Complete(_ context.Context, id int64, _ string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.completed = append(q.completed, id)
	return nil
}

func (q *fakeQueue) Fail(_ context.Context, id int64, _ string, _ error, _ time.Duration, _ int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.failed = append(q.failed, id)
	return nil
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestDispatcherCompletesSuccessAndRetriesFailure(t *testing.T) {
	q := &fakeQueue{pending: []domain.OutboxMessage{{ID: 1, Topic: "incident.detected"}, {ID: 2, Topic: "incident.escalated"}}}
	bus := events.NewBus()
	bus.Subscribe("incident.escalated", "pager", func(context.Context, domain.OutboxMessage) error { return errors.New("pager down") })
	d := NewDispatcher(DispatcherConfig{WorkerID: "w1", BatchSize: 10, Lease: time.Second, MaxAttempts: 3}, q, nil, bus, quietLog(), obs.NewMetrics("test"))

	if n := d.RunOnce(context.Background()); n != 2 {
		t.Fatalf("claimed %d, want 2", n)
	}
	if len(q.completed) != 1 || q.completed[0] != 1 || len(q.failed) != 1 || q.failed[0] != 2 {
		t.Fatalf("completed=%v failed=%v", q.completed, q.failed)
	}
}

func TestBackoffIsExponentialAndCapped(t *testing.T) {
	if Backoff(1) != time.Second || Backoff(3) != 4*time.Second || Backoff(30) != 5*time.Minute {
		t.Fatalf("unexpected backoff: %v %v %v", Backoff(1), Backoff(3), Backoff(30))
	}
}

type fakeLeases struct {
	mu     sync.Mutex
	holder string
}

func (l *fakeLeases) AcquireLease(_ context.Context, _, holder string, _ time.Duration) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.holder == "" || l.holder == holder {
		l.holder = holder
		return true, nil
	}
	return false, nil
}

func (l *fakeLeases) ReleaseLease(_ context.Context, _, holder string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.holder == holder {
		l.holder = ""
	}
	return nil
}

func TestOnlyTheLeaderRunsJobs(t *testing.T) {
	leases := &fakeLeases{}
	var runs sync.Map
	mk := func(id string) *Scheduler {
		s := NewScheduler(leases, id, 30*time.Millisecond, quietLog(), obs.NewMetrics(id))
		s.Register(Job{Name: "purge", Every: time.Millisecond, Run: func(context.Context) error {
			runs.Store(id, true)
			return nil
		}})
		return s
	}
	a, b := mk("worker-a"), mk("worker-b")
	a.tick(context.Background())
	b.tick(context.Background())
	if !a.IsLeader() || b.IsLeader() {
		t.Fatalf("exactly one leader expected: a=%v b=%v", a.IsLeader(), b.IsLeader())
	}
	if _, ran := runs.Load("worker-b"); ran {
		t.Fatal("standby worker must not run jobs")
	}
	// Leader leaves: the standby takes over on its next tick.
	_ = leases.ReleaseLease(context.Background(), leaseName, "worker-a")
	b.tick(context.Background())
	if !b.IsLeader() {
		t.Fatal("standby must take over after the leader releases the lease")
	}
}
