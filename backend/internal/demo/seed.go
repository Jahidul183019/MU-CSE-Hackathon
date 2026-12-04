// Package demo seeds labelled demo incidents so a checkpoint demo can start from
// useful states. Every seeded incident has source "seed". Any state the pipeline did
// not produce is recorded as an incident_seeded history event that says so.
package demo

import (
	"context"
	"fmt"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

var seedActor = domain.SystemActor("demo-seed")

type seed struct {
	title, service, route, reason string
	severity                      domain.Severity
	// steps run after Declare, in order
	steps []func(ctx context.Context, d *seeder, id domain.IncidentID) error
}

type seeder struct {
	svc   ports.IncidentCommand
	store ports.AuditStore
	clock ports.Clock
}

// Seed creates the demo incidents and returns them in creation order.
func Seed(ctx context.Context, svc ports.IncidentCommand, store ports.AuditStore, clock ports.Clock) ([]domain.Incident, error) {
	d := &seeder{svc: svc, store: store, clock: clock}
	seeds := []seed{
		{
			title: "payments-api: user-visible 5xx burning the error budget", service: "payments-api", route: "/v1/payments",
			severity: domain.SeveritySEV1, reason: "seeded: burn tier 1 firing on both the 1h and 5m windows",
		},
		{
			title: "ledger-service: one pod crash-looping, no budget burn", service: "ledger-service",
			severity: domain.SeveritySEV2, reason: "seeded: impact confined to one named pod",
			steps: []func(context.Context, *seeder, domain.IncidentID) error{d.moveTo(domain.StatusAttributing, "")},
		},
		{
			title: "payments-api: fix applied, waiting for the indicator to recover", service: "payments-api", route: "/v1/payments",
			severity: domain.SeveritySEV1, reason: "seeded: user-visible SLI below objective",
			steps: []func(context.Context, *seeder, domain.IncidentID) error{d.placeAt(domain.StatusVerifying)},
		},
		{
			title: "gateway-edge: remediation failed, a human owns the outcome", service: "gateway-edge",
			severity: domain.SeveritySEV1, reason: "seeded: user-visible SLI below objective",
			steps: []func(context.Context, *seeder, domain.IncidentID) error{
				d.placeAt(domain.StatusExecuting),
				d.moveTo(domain.StatusEscalated, "seeded: the prior revision is also failing; automatic handling stopped"),
			},
		},
	}
	out := make([]domain.Incident, 0, len(seeds))
	for _, s := range seeds {
		inc, err := svc.Declare(ctx, ports.DeclareIncident{
			Title: s.title, Service: s.service, Route: s.route, Severity: s.severity, Reason: s.reason,
			Source: domain.SourceSeed, Actor: seedActor,
		})
		if err != nil {
			return out, fmt.Errorf("declare %q: %w", s.title, err)
		}
		for _, step := range s.steps {
			if err := step(ctx, d, inc.ID); err != nil {
				return out, fmt.Errorf("seed %s: %w", inc.ID, err)
			}
		}
		view, err := svc.Get(ctx, inc.ID)
		if err != nil {
			return out, err
		}
		out = append(out, view.Incident)
	}
	return out, nil
}

// moveTo uses the real lifecycle (checked, with history).
func (d *seeder) moveTo(to domain.Status, reason string) func(context.Context, *seeder, domain.IncidentID) error {
	return func(ctx context.Context, _ *seeder, id domain.IncidentID) error {
		_, err := d.svc.Transition(ctx, ports.TransitionIncident{IncidentID: id, To: to, Reason: reason, Actor: seedActor})
		return err
	}
}

// placeAt puts an incident directly into a status that needs commands other members
// are still building (attribution, plan, approval). The history says so plainly.
func (d *seeder) placeAt(to domain.Status) func(context.Context, *seeder, domain.IncidentID) error {
	return func(ctx context.Context, _ *seeder, id domain.IncidentID) error {
		return d.store.WithinTx(ctx, func(ctx context.Context, tx ports.AuditTx) error {
			inc, err := tx.LockIncident(ctx, id)
			if err != nil {
				return err
			}
			prev := inc
			inc.Status, inc.Version, inc.UpdatedAt = to, inc.Version+1, d.clock.Now().UTC()
			if err := tx.UpdateIncident(ctx, inc, prev.Version); err != nil {
				return err
			}
			_, err = tx.AppendHistory(ctx, domain.HistoryEvent{
				Type: domain.EventIncidentSeeded, EntityType: domain.EntityIncident, EntityID: string(id), IncidentID: id,
				Actor: seedActor, At: d.clock.Now().UTC(),
				Note:   fmt.Sprintf("demo seed placed this incident at %s so the demo can start there; this move did not come from the pipeline", to),
				Before: map[string]any{"status": string(prev.Status), "version": prev.Version},
				After:  map[string]any{"status": string(to), "version": inc.Version},
			})
			return err
		})
	}
}
