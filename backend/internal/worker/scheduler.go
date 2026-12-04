package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"chabagan/internal/platform/obs"
)

// LeaseStore grants a named, expiring lease to one holder at a time.
type LeaseStore interface {
	AcquireLease(ctx context.Context, name, holder string, ttl time.Duration) (bool, error)
	ReleaseLease(ctx context.Context, name, holder string) error
}

// Job is a periodic task. It must be idempotent: after a failover, the new leader
// may run a job again for the same period.
type Job struct {
	Name  string
	Every time.Duration
	Run   func(ctx context.Context) error
}

// Scheduler runs jobs only while this worker holds the leader lease. If the leader
// dies, its lease expires and another worker takes over within one lease TTL.
// N workers never run the same job concurrently.
type Scheduler struct {
	leases  LeaseStore
	holder  string
	ttl     time.Duration
	log     *slog.Logger
	metrics *obs.Metrics

	mu      sync.Mutex
	jobs    []Job
	lastRun map[string]time.Time
	leader  bool
}

const leaseName = "scheduler"

// NewScheduler builds a scheduler for holder (the worker ID).
func NewScheduler(leases LeaseStore, holder string, ttl time.Duration, log *slog.Logger, m *obs.Metrics) *Scheduler {
	return &Scheduler{leases: leases, holder: holder, ttl: ttl, log: log.With("component", "scheduler"), metrics: m, lastRun: map[string]time.Time{}}
}

// Register adds a job. Call before Run. Each member registers their own jobs in their wire file.
func (s *Scheduler) Register(j Job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobs = append(s.jobs, j)
}

// IsLeader reports whether this worker currently holds the lease.
func (s *Scheduler) IsLeader() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leader
}

// Run renews the lease every ttl/3 and runs due jobs while leader.
func (s *Scheduler) Run(ctx context.Context) {
	tick := time.NewTicker(s.ttl / 3)
	defer tick.Stop()
	for {
		s.tick(ctx)
		select {
		case <-ctx.Done():
			if s.IsLeader() {
				_ = s.leases.ReleaseLease(context.WithoutCancel(ctx), leaseName, s.holder)
				s.log.Info("released scheduler lease")
			}
			return
		case <-tick.C:
		}
	}
}

func (s *Scheduler) tick(ctx context.Context) {
	ok, err := s.leases.AcquireLease(ctx, leaseName, s.holder, s.ttl)
	if err != nil {
		ok = false
		if ctx.Err() == nil {
			s.log.Warn("lease renewal failed; standing by", "err", err)
		}
	}
	s.mu.Lock()
	changed := ok != s.leader
	s.leader = ok
	jobs := append([]Job(nil), s.jobs...)
	s.mu.Unlock()
	if changed {
		s.log.Info("scheduler leadership changed", "leader", ok)
	}
	if ok {
		s.metrics.IsLeader.Set(1)
	} else {
		s.metrics.IsLeader.Set(0)
		return
	}
	now := time.Now()
	for _, j := range jobs {
		s.mu.Lock()
		due := now.Sub(s.lastRun[j.Name]) >= j.Every
		if due {
			s.lastRun[j.Name] = now
		}
		s.mu.Unlock()
		if !due {
			continue
		}
		jctx, cancel := context.WithTimeout(ctx, j.Every)
		if err := j.Run(jctx); err != nil && ctx.Err() == nil {
			s.log.Warn("job failed", "job", j.Name, "err", err)
		}
		cancel()
	}
}
