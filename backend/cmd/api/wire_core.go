package main

// Owner: M1. Wires the incident core, auth, idempotency and readiness checks.

import (
	"context"
	"fmt"
	"os"
	"time"

	"chabagan/internal/core/conclab"
	httpapi "chabagan/internal/http"
	"chabagan/internal/platform/bootstrap"
)

func wireCore(app *bootstrap.App) httpapi.Deps {
	cfg := app.Cfg
	return httpapi.Deps{
		Incidents:   app.Incidents,
		Idempotency: app.Store.Idempotency(),
		Auth:        httpapi.NewAuth(cfg.TokenSecret, cfg.Auth.TokenTTL, cfg.Auth.Users),
		Metrics:     app.Metrics,
		// R13: the dead-man's switch reads the same heartbeat the readiness check does.
		Platform: httpapi.PlatformDeps{Heartbeat: app.Store.LastHeartbeat},
		// Concurrency lab: the driver's own pool counters.
		Lab: httpapi.LabDeps{Pool: func() conclab.PoolStat {
			st := app.Pool.Stat()
			return conclab.PoolStat{Acquired: st.AcquiredConns(), Max: st.MaxConns(), Waits: st.EmptyAcquireCount()}
		}},
		Log:      app.Log,
		Instance: cfg.Instance,
		Version:  cfg.Version,
		// Browser origins allowed cross-origin, e.g. the Vercel frontend. Empty = off.
		// FRONTEND_ORIGIN (one origin) is still read so existing deployments keep working.
		CORSOrigins: httpapi.ParseOrigins(os.Getenv("CORS_ALLOWED_ORIGINS") + "," + os.Getenv("FRONTEND_ORIGIN")),
		Limits: httpapi.Limits{
			MaxBodyBytes: cfg.HTTP.MaxBodyBytes, HandlerTimeout: cfg.HTTP.HandlerTimeout,
			MutatingPerSecond: cfg.RateLimit.MutatingPerSecond, Burst: cfg.RateLimit.Burst,
			IdemWait: cfg.Idempotency.InProgressWait, IdemStale: cfg.Idempotency.StaleAfter,
		},
		Readiness: []httpapi.ReadinessCheck{
			{
				// Critical: without its state store an instance must leave the nginx pool,
				// and remediation fails closed.
				Name: "store", Critical: true,
				Check: func(ctx context.Context) (map[string]any, error) {
					start := time.Now()
					err := app.Store.Ping(ctx)
					return map[string]any{"latency_ms": time.Since(start).Milliseconds()}, err
				},
			},
			{
				Name: "worker",
				Check: func(ctx context.Context) (map[string]any, error) {
					age, ok, err := app.Store.LastHeartbeat(ctx)
					if err != nil {
						return nil, err
					}
					if !ok {
						return map[string]any{"state": "no heartbeat yet"}, fmt.Errorf("worker has not reported")
					}
					d := map[string]any{"heartbeat_age_seconds": int(age.Seconds())}
					if age > 30*time.Second {
						return d, fmt.Errorf("worker heartbeat is %s old", age.Truncate(time.Second))
					}
					return d, nil
				},
			},
			{
				Name: "outbox",
				Check: func(ctx context.Context) (map[string]any, error) {
					st, err := app.Store.Stats(ctx)
					return map[string]any{"pending": st.Pending, "dead": st.Dead, "oldest_pending_seconds": int(st.OldestSeconds)}, err
				},
			},
		},
	}
}
