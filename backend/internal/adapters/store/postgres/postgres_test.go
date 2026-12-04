package postgres_test

// Integration tests against a real Postgres. They run only when TEST_DATABASE_URL is
// set (CI starts a postgres service; locally: make test-integration). They prove the
// concurrency guarantees the plan promises (section 7.1):
//   - one decision wins a race and the loser gets CONCURRENT_UPDATE;
//   - an idempotency key is reserved exactly once;
//   - SKIP LOCKED never hands one outbox row to two workers;
//   - only one scheduler leader exists;
//   - history is append-only.

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"chabagan/internal/adapters/clock"
	"chabagan/internal/adapters/store/postgres"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/incident"
	"chabagan/internal/core/ports"
	"chabagan/migrations"
)

func setup(t *testing.T) (*pgxpool.Pool, *postgres.Store) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping Postgres integration tests")
	}
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	pool, err := postgres.Open(ctx, postgres.PoolConfig{URL: url, MaxConns: 20, ConnectTimeout: 30 * time.Second}, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := postgres.ResetSchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
	// Three processes migrating at once: the advisory lock makes it safe.
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- postgres.Migrate(ctx, pool, migrations.FS, log) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent migrate: %v", err)
		}
	}
	return pool, postgres.New(pool)
}

var agent = domain.Actor{ID: "auto-agent", Role: domain.RoleAgent}

func declare(t *testing.T, svc *incident.Service) domain.Incident {
	t.Helper()
	inc, err := svc.Declare(context.Background(), ports.DeclareIncident{Title: "t", Service: "payments-api",
		Severity: domain.SeveritySEV1, Reason: "r", Source: domain.SourceDetector, Actor: agent})
	if err != nil {
		t.Fatal(err)
	}
	return inc
}

func TestConcurrentDecisionsOneWins(t *testing.T) {
	_, store := setup(t)
	svc := incident.NewService(store, clock.System{})
	inc := declare(t, svc)

	const n = 8
	var ok, conflict atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v := 1
			_, err := svc.Transition(context.Background(), ports.TransitionIncident{IncidentID: inc.ID, To: domain.StatusAttributing, ExpectedVersion: &v, Actor: agent})
			switch {
			case err == nil:
				ok.Add(1)
			case domain.HasCode(err, domain.CodeConcurrentUpdate):
				conflict.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 || conflict.Load() != n-1 {
		t.Fatalf("want 1 winner and %d CONCURRENT_UPDATE, got %d and %d", n-1, ok.Load(), conflict.Load())
	}
}

func TestFullLifecycleRoundTrip(t *testing.T) {
	_, store := setup(t)
	ctx := context.Background()
	svc := incident.NewService(store, clock.System{})
	inc := declare(t, svc)
	if _, err := svc.Transition(ctx, ports.TransitionIncident{IncidentID: inc.ID, To: domain.StatusAttributing, Actor: agent}); err != nil {
		t.Fatal(err)
	}
	view, err := svc.Get(ctx, inc.ID)
	if err != nil || view.Incident.Status != domain.StatusAttributing || view.Incident.Version != 2 {
		t.Fatalf("got %+v %v", view.Incident, err)
	}
	h, err := svc.History(ctx, ports.HistoryFilter{IncidentID: inc.ID})
	if err != nil || len(h) != 3 || h[2].Before["status"] != "DETECTED" || h[2].After["status"] != "ATTRIBUTING" {
		t.Fatalf("history: %+v %v", h, err)
	}
}

func TestHistoryIsAppendOnly(t *testing.T) {
	pool, store := setup(t)
	declare(t, incident.NewService(store, clock.System{}))
	if _, err := pool.Exec(context.Background(), "UPDATE history_events SET note = 'tampered'"); err == nil {
		t.Fatal("UPDATE on history_events must be rejected")
	}
	if _, err := pool.Exec(context.Background(), "DELETE FROM history_events"); err == nil {
		t.Fatal("DELETE on history_events must be rejected")
	}
}

func TestIdempotencyKeyReservedOnce(t *testing.T) {
	_, store := setup(t)
	idem := store.Idempotency()
	var reserved atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := idem.Reserve(context.Background(), "revert-ledger-maxconn", "POST /x", "h1", "a", time.Minute)
			if err != nil {
				t.Error(err)
			}
			if ok {
				reserved.Add(1)
			}
		}()
	}
	wg.Wait()
	if reserved.Load() != 1 {
		t.Fatalf("key reserved %d times, want exactly 1", reserved.Load())
	}
}

func TestOutboxClaimedOnceAcrossWorkers(t *testing.T) {
	_, store := setup(t)
	svc := incident.NewService(store, clock.System{})
	for i := 0; i < 20; i++ {
		declare(t, svc) // each writes one outbox message
	}
	var mu sync.Mutex
	seen := map[int64]string{}
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(worker string) {
			defer wg.Done()
			for {
				msgs, err := store.Claim(context.Background(), worker, 3, time.Minute)
				if err != nil {
					t.Error(err)
					return
				}
				if len(msgs) == 0 {
					return
				}
				mu.Lock()
				for _, m := range msgs {
					if prev, dup := seen[m.ID]; dup {
						t.Errorf("message %d claimed by %s and %s", m.ID, prev, worker)
					}
					seen[m.ID] = worker
				}
				mu.Unlock()
			}
		}(string(rune('a' + w)))
	}
	wg.Wait()
	if len(seen) != 20 {
		t.Fatalf("claimed %d messages, want 20", len(seen))
	}
}

func TestSingleSchedulerLeader(t *testing.T) {
	_, store := setup(t)
	ctx := context.Background()
	a, _ := store.AcquireLease(ctx, "scheduler", "worker-a", time.Minute)
	b, _ := store.AcquireLease(ctx, "scheduler", "worker-b", time.Minute)
	if !a || b {
		t.Fatalf("want a leader and b standby, got a=%v b=%v", a, b)
	}
	if err := store.ReleaseLease(ctx, "scheduler", "worker-a"); err != nil {
		t.Fatal(err)
	}
	if b, _ = store.AcquireLease(ctx, "scheduler", "worker-b", time.Minute); !b {
		t.Fatal("b must take over after a releases")
	}
}
