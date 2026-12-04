package main

// Owner: M1. Core event subscribers and scheduled jobs.

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"chabagan/internal/adapters/notify"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/events"
	"chabagan/internal/platform/bootstrap"
	"chabagan/internal/worker"
)

func registerCore(app *bootstrap.App, bus *events.Bus, sched *worker.Scheduler) {
	pager := notify.NewLog(app.Log)
	log := app.Log.With("component", "events")

	// Every event is logged once delivered: the outbox flow is visible in the demo.
	bus.Subscribe("*", "event-log", func(_ context.Context, m domain.OutboxMessage) error {
		log.Info("event delivered", "topic", m.Topic, "key", m.Key, "outbox_id", m.ID, "attempt", m.Attempts)
		return nil
	})

	// Page humans on a new SEV-1 and on every escalation. Notify is idempotent for a
	// given incident event (a re-delivery repeats the same page, never a new action).
	page := func(audience domain.Role, onlySev1 bool) events.Handler {
		return func(ctx context.Context, m domain.OutboxMessage) error {
			var ev domain.IncidentEvent
			if err := json.Unmarshal(m.Payload, &ev); err != nil {
				return fmt.Errorf("decode %s: %w", m.Topic, err)
			}
			if onlySev1 && ev.Severity != domain.SeveritySEV1 {
				return nil
			}
			return pager.Notify(ctx, domain.Notification{
				IncidentID: ev.IncidentID, Severity: ev.Severity, Audience: audience,
				Title: fmt.Sprintf("%s %s on %s", ev.Severity, ev.Event, ev.Service), Body: ev.Reason,
			})
		}
	}
	bus.Subscribe(domain.TopicIncidentDetected, "page-sev1", page(domain.RoleSRE, true))
	bus.Subscribe(domain.TopicIncidentEscalated, "page-escalation", page(domain.RolePlatformEngineer, false))

	// Leader-only housekeeping.
	sched.Register(worker.Job{Name: "outbox-gauges", Every: 10 * time.Second, Run: func(ctx context.Context) error {
		st, err := app.Store.Stats(ctx)
		if err != nil {
			return err
		}
		app.Metrics.OutboxPending.Set(float64(st.Pending))
		app.Metrics.OutboxOldest.Set(st.OldestSeconds)
		return nil
	}})
	sched.Register(worker.Job{Name: "purge", Every: 5 * time.Minute, Run: func(ctx context.Context) error {
		done, err := app.Store.PurgeDone(ctx, app.Cfg.Worker.OutboxKeep)
		if err != nil {
			return err
		}
		keys, err := app.Store.PurgeIdempotency(ctx, app.Cfg.Idempotency.Keep)
		if err != nil {
			return err
		}
		if done+keys > 0 {
			app.Log.Info("purged", "outbox_done", done, "idempotency_keys", keys)
		}
		return nil
	}})
}
