// Package worker runs the background side of the platform. It owns no HTTP
// handlers, so the API stays fast and an execution never runs inside a request.
//   - Dispatcher: claims outbox messages (SKIP LOCKED + lease) and hands them to the event bus.
//   - Heartbeat: proves liveness. /readyz and the dashboard show its age.
//   - Scheduler: periodic jobs, run only by the worker holding the leader lease.
package worker

import (
	"context"
	"log/slog"
	"math"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/events"
	"chabagan/internal/platform/obs"
)

// Queue is the outbox, as the dispatcher sees it (Postgres in production).
type Queue interface {
	Claim(ctx context.Context, worker string, n int, lease time.Duration) ([]domain.OutboxMessage, error)
	Complete(ctx context.Context, id int64, worker string) error
	Fail(ctx context.Context, id int64, worker string, cause error, backoff time.Duration, maxAttempts int) error
}

// Waiter blocks until new work may exist (LISTEN/NOTIFY) or the timeout passes.
type Waiter interface {
	Wait(ctx context.Context, timeout time.Duration) bool
}

// DispatcherConfig tunes the dispatch loop.
type DispatcherConfig struct {
	WorkerID     string
	BatchSize    int
	Lease        time.Duration
	MaxAttempts  int
	PollInterval time.Duration
}

// Dispatcher moves outbox messages to the event bus.
type Dispatcher struct {
	cfg     DispatcherConfig
	queue   Queue
	waiter  Waiter
	bus     *events.Bus
	log     *slog.Logger
	metrics *obs.Metrics
}

// NewDispatcher builds a dispatcher.
func NewDispatcher(cfg DispatcherConfig, q Queue, w Waiter, bus *events.Bus, log *slog.Logger, m *obs.Metrics) *Dispatcher {
	return &Dispatcher{cfg: cfg, queue: q, waiter: w, bus: bus, log: log.With("component", "dispatcher"), metrics: m}
}

// Run processes messages until ctx is cancelled.
func (d *Dispatcher) Run(ctx context.Context) {
	d.log.Info("dispatcher started", "worker", d.cfg.WorkerID, "batch", d.cfg.BatchSize)
	for ctx.Err() == nil {
		n := d.RunOnce(ctx)
		if n == d.cfg.BatchSize {
			continue // more work is probably waiting
		}
		d.waiter.Wait(ctx, d.cfg.PollInterval)
	}
	d.log.Info("dispatcher stopped")
}

// RunOnce claims and processes one batch. It returns how many messages it claimed.
func (d *Dispatcher) RunOnce(ctx context.Context) int {
	msgs, err := d.queue.Claim(ctx, d.cfg.WorkerID, d.cfg.BatchSize, d.cfg.Lease)
	if err != nil {
		if ctx.Err() == nil {
			d.log.Error("claim failed", "err", err)
			sleep(ctx, time.Second)
		}
		return 0
	}
	for _, m := range msgs {
		// Each message gets the lease as its own deadline, so a slow handler cannot
		// outlive its claim.
		hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), d.cfg.Lease)
		err := d.bus.Dispatch(hctx, m)
		cancel()
		if err == nil {
			if cerr := d.queue.Complete(ctx, m.ID, d.cfg.WorkerID); cerr != nil {
				d.log.Error("complete failed", "id", m.ID, "err", cerr)
			}
			d.metrics.OutboxProcessed.WithLabelValues(m.Topic, "ok").Inc()
			continue
		}
		backoff := Backoff(m.Attempts)
		d.log.Warn("handler failed; will retry", "id", m.ID, "topic", m.Topic, "attempt", m.Attempts, "retry_in", backoff, "err", err)
		if ferr := d.queue.Fail(ctx, m.ID, d.cfg.WorkerID, err, backoff, d.cfg.MaxAttempts); ferr != nil {
			d.log.Error("fail-mark failed", "id", m.ID, "err", ferr)
		}
		d.metrics.OutboxProcessed.WithLabelValues(m.Topic, "retry").Inc()
	}
	return len(msgs)
}

// Backoff is exponential (1s, 2s, 4s, ...) and capped at 5 minutes, so a broken
// handler cannot become a retry storm.
func Backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := time.Duration(math.Pow(2, float64(attempt-1))) * time.Second
	if d > 5*time.Minute {
		d = 5 * time.Minute
	}
	return d
}

// HeartbeatStore records worker liveness.
type HeartbeatStore interface {
	Heartbeat(ctx context.Context, workerID, instance, version string, startedAt time.Time) error
}

// RunHeartbeat beats every interval until ctx is cancelled.
func RunHeartbeat(ctx context.Context, s HeartbeatStore, workerID, instance, version string, every time.Duration, log *slog.Logger) {
	started := time.Now().UTC()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := s.Heartbeat(ctx, workerID, instance, version, started); err != nil && ctx.Err() == nil {
			log.Warn("heartbeat failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}
