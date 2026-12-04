package httpapi

// Concurrency lab: POST /lab/concurrency streams one run of core/conclab as NDJSON.
// No Idempotency-Key middleware here: the response is a live stream, not a stored body,
// and each job inside the run uses the Idempotency-Key table itself (labClaims).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"chabagan/internal/core/conclab"
	"chabagan/internal/core/domain"
	"chabagan/internal/platform/idempotency"
)

// LabDeps feeds the concurrency lab (wired in cmd/api/wire_core.go).
type LabDeps struct {
	Pool func() conclab.PoolStat
}

// labBusy allows one run per API instance at a time (a second one gets 503 BUSY with Retry-After).
var labBusy atomic.Bool

func (s *server) runConcurrencyLab(w http.ResponseWriter, r *http.Request) {
	var cfg conclab.Config
	if r.ContentLength != 0 {
		if err := decode(r, &cfg); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	actor := actorFrom(r.Context())
	for _, p := range []domain.Permission{domain.PermIncidentDeclare, domain.PermSeverityChange} {
		if err := domain.Authorize(actor, p); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if !labBusy.CompareAndSwap(false, true) {
		w.Header().Set("Retry-After", "5")
		s.fail(w, r, &domain.Error{Code: domain.CodeBusy, Message: "a concurrency lab run is already in progress on " + s.Instance,
			Detail: "one run per instance at a time; try again in a few seconds"})
		return
	}
	defer labBusy.Store(false)

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no") // nginx: pass each line through as it is written
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	events := make(chan conclab.Event, 64)
	deps := conclab.Deps{Incidents: s.Incidents, Pool: s.Lab.Pool, Instance: s.Instance}
	if s.Idempotency != nil {
		deps.Claims = labClaims{store: s.Idempotency, actor: actor.ID}
	}
	go conclab.Run(r.Context(), deps, cfg, actor, events)

	enc := json.NewEncoder(w)
	broken := false
	for ev := range events { // keep draining even if the client left, so the run can finish and close the channel
		if broken {
			continue
		}
		if err := enc.Encode(ev); err != nil {
			broken = true
			continue
		}
		_ = rc.Flush()
	}
}

// labClaims adapts the Idempotency-Key store (UNIQUE key in Postgres, shared by every
// instance) to the lab's "first submission wins" port.
type labClaims struct {
	store idempotency.Store
	actor string
}

func (c labClaims) Claim(ctx context.Context, key string) (bool, error) {
	_, reserved, err := c.store.Reserve(ctx, key, "lab", "lab", c.actor, time.Minute)
	return reserved, err
}

func (c labClaims) Finish(ctx context.Context, key, value string) error {
	return c.store.Complete(ctx, key, http.StatusCreated, "text/plain", []byte(value))
}

func (c labClaims) Await(ctx context.Context, key string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for wait := time.Millisecond; ; wait = min(wait*2, 20*time.Millisecond) {
		rec, ok, err := c.store.Get(ctx, key)
		if err != nil {
			return "", err
		}
		if ok && rec.State == "completed" {
			return string(rec.Body), nil
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return "", errors.New("the first submission did not finish: " + ctx.Err().Error())
		}
	}
}
