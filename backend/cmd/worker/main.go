// Command worker runs the background side: the outbox dispatcher, the heartbeat
// and the leader-elected scheduler. Run one or more (`docker compose up --scale worker=2`):
// SKIP LOCKED and leases keep them from doing the same work twice.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"chabagan/internal/adapters/store/postgres"
	"chabagan/internal/core/events"
	"chabagan/internal/platform/bootstrap"
	"chabagan/internal/platform/config"
	"chabagan/internal/worker"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "worker:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	app, err := bootstrap.Start(ctx, "worker", bootstrap.Options{MaxConns: func(c config.Config) int32 { return c.Database.MaxConnsWorker }})
	if err != nil {
		return err
	}
	defer app.Close()
	cfg := app.Cfg
	host, _ := os.Hostname()
	workerID := cfg.Instance + "@" + host // unique even when scaled with the same INSTANCE_ID

	bus := events.NewBus()
	sched := worker.NewScheduler(app.Store, workerID, cfg.Worker.LeaderLease, app.Log, app.Metrics)
	registerCore(app, bus, sched)   // wire_core.go   (M1)
	registerDetect(app, bus, sched) // wire_detect.go (M2)
	registerAgent(app, bus, sched)  // wire_agent.go  (M3)
	app.Log.Info("event subscriptions", "subscribers", bus.Subscribers(), "worker_id", workerID)

	listener := postgres.NewListener(app.Pool, postgres.OutboxChannel)
	defer listener.Close()
	dispatcher := worker.NewDispatcher(worker.DispatcherConfig{
		WorkerID: workerID, BatchSize: cfg.Worker.BatchSize, Lease: cfg.Worker.Lease,
		MaxAttempts: cfg.Worker.MaxAttempts, PollInterval: cfg.Worker.PollInterval,
	}, app.Store, listener, bus, app.Log, app.Metrics)

	// Liveness and metrics endpoint for the container health check and Prometheus.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"status":"ok","worker_id":%q,"leader":%t}`+"\n", workerID, sched.IsLeader())
	})
	mux.Handle("GET /metrics", promhttp.HandlerFor(app.Metrics.Registry, promhttp.HandlerOpts{}))
	ops := &http.Server{Addr: cfg.Worker.MetricsAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}

	var wg sync.WaitGroup
	start := func(name string, fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
			app.Log.Info("stopped", "loop", name)
		}()
	}
	start("dispatcher", func() { dispatcher.Run(ctx) })
	start("heartbeat", func() {
		worker.RunHeartbeat(ctx, app.Store, workerID, cfg.Instance, cfg.Version, cfg.Worker.HeartbeatEvery, app.Log)
	})
	start("scheduler", func() { sched.Run(ctx) })
	start("ops-http", func() {
		if err := ops.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			app.Log.Error("ops server failed", "err", err)
		}
	})

	<-ctx.Done()
	app.Log.Info("shutting down: finishing current batch, releasing leases")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownGrace)
	defer cancel()
	_ = ops.Shutdown(shutdownCtx)
	wg.Wait()
	return nil
}
