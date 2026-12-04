// Package persistence_test checks statement Section 13: "error budget consumption
// persists across a restart". It runs scenario A to closure on a real Postgres, drops
// every connection and in-memory object (the "restart"), then rebuilds the services
// from the database alone and reads the budget back. It runs only when
// TEST_DATABASE_URL is set (CI's postgres service; locally: make test-integration).
package persistence_test

import (
	"context"
	"io"
	"log/slog"
	neturl "net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"chabagan/internal/adapters/clock"
	"chabagan/internal/adapters/reasoning/rules"
	"chabagan/internal/adapters/remediation/simcluster"
	"chabagan/internal/adapters/store/postgres"
	"chabagan/internal/adapters/telemetry/fixture"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/incident"
	"chabagan/internal/core/ports"
	"chabagan/internal/core/remediation"
	"chabagan/internal/core/workflow"
	"chabagan/migrations"
)

var (
	now      = time.Date(2026, 12, 3, 20, 5, 0, 0, time.UTC)
	sre      = domain.Actor{ID: "sre-demo", Name: "Rahim", Role: domain.RoleSRE}
	platform = domain.Actor{ID: "platform-demo", Name: "Farhana", Role: domain.RolePlatformEngineer}
)

func fixturesDir() string {
	if d := os.Getenv("FIXTURES_DIR"); d != "" {
		return d
	}
	return "../../../fixtures/corrected"
}

func open(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := postgres.Open(context.Background(), postgres.PoolConfig{URL: url, MaxConns: 5, ConnectTimeout: 30 * time.Second},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return pool
}

// ownDatabase returns a URL for a separate database on the same server, so this test's
// schema reset never races the store tests that `go test ./...` runs in parallel.
func ownDatabase(t *testing.T, base string) string {
	t.Helper()
	u, err := neturl.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(u.Path, "/") + "_restart"
	pool := open(t, base)
	defer pool.Close()
	if _, err := pool.Exec(context.Background(), "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil &&
		!strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// process is everything one API process holds; only the pool is shared with Postgres.
type process struct {
	pool *pgxpool.Pool
	inc  ports.IncidentCommand
	slo  *postgres.SLOStore
	wf   *workflow.Workflow
}

func start(t *testing.T, url string, set *fixture.Set) process {
	t.Helper()
	pool := open(t, url)
	store := postgres.New(pool)
	svc := incident.NewService(store, clock.NewFixed(now))
	slo := postgres.NewSLOStore(pool)
	reader := &agent.Analyzer{PrimaryOff: "not_configured", Fallbacks: []ports.Reasoning{rules.New()}}
	wf := &workflow.Workflow{Incidents: svc, Evidence: set, Scenarios: set, SLO: slo, Logs: reader, Calibrator: reader,
		Remediation: simcluster.New(simcluster.NewMemoryKV(), "simcluster"), Control: store, Seed: set.Seed,
		Now: func() time.Time { return now }}
	return process{pool: pool, inc: svc, slo: slo, wf: wf}
}

func TestErrorBudgetConsumptionSurvivesARestart(t *testing.T) {
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping the Postgres restart test")
	}
	ctx := context.Background()
	url := ownDatabase(t, base)
	set, err := fixture.Load(fixturesDir())
	if err != nil {
		t.Fatal(err)
	}
	setupPool := open(t, url)
	if err := postgres.ResetSchema(ctx, setupPool); err != nil {
		t.Fatal(err)
	}
	if err := postgres.Migrate(ctx, setupPool, migrations.FS, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	setupPool.Close()

	// ---- first process: edit the SLO, run A to closure with the computed budget ----
	p := start(t, url, set)
	cfg := detect.DefaultConfig(workflow.DefaultService)
	cfg.Objective, cfg.UpdatedBy = 0.995, sre.ID
	savedCfg, err := p.slo.Put(ctx, cfg, cfg.Version)
	if err != nil {
		t.Fatal(err)
	}

	_, incp, err := p.wf.Inject(ctx, sre, "A")
	if err != nil || incp == nil {
		t.Fatalf("inject A: %v", err)
	}
	inc := *incp
	inc, _, err = p.wf.Attribute(ctx, workflow.AttributeCmd{IncidentID: inc.ID, Version: inc.Version, Decision: "confirmed", Note: "evidence reviewed", Actor: sre})
	if err != nil {
		t.Fatalf("attribute: %v", err)
	}
	inc, data, err := p.wf.ProposePlan(ctx, workflow.PlanCmd{IncidentID: inc.ID, Version: inc.Version, Actor: sre})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	plan := data["fixture_plan"].(remediation.Plan)
	inc, _, err = p.wf.DecidePlan(ctx, workflow.DecideCmd{IncidentID: inc.ID, Version: inc.Version, Decision: "approved", ActionID: plan.ID, Note: "checked", Actor: platform})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	inc, _, err = p.wf.Execute(ctx, workflow.ExecuteCmd{IncidentID: inc.ID, Version: inc.Version, ActionID: plan.ID, IdempotencyKey: "restart-1", Actor: platform})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	inc, res, err := p.wf.Verify(ctx, workflow.VerifyCmd{IncidentID: inc.ID, Version: inc.Version, Actor: sre})
	if err != nil || !res.Recovered {
		t.Fatalf("verify: %+v %v", res, err)
	}
	failures, pct, ok := p.wf.Budget(ctx, inc.ID)
	if !ok || failures <= 0 || pct <= 0 {
		t.Fatalf("budget before restart: %d %.3f %v", failures, pct, ok)
	}
	v := inc.Version
	if _, _, err := p.inc.Close(ctx, ports.CloseIncident{IncidentID: inc.ID, RecoveryNote: "pool limits restored",
		BudgetConsumedFailures: failures, BudgetConsumedPercent: pct, ExpectedVersion: &v, Actor: sre}); err != nil {
		t.Fatalf("close: %v", err)
	}

	// ---- restart: drop the process entirely ----
	p.pool.Close()
	p = process{}

	// ---- second process: nothing but the database ----
	q := start(t, url, set)
	defer q.pool.Close()
	view, err := q.inc.Get(ctx, inc.ID)
	if err != nil || view.Incident.Status != domain.StatusResolved || len(view.Closures) != 1 {
		t.Fatalf("after restart: %+v %v", view, err)
	}
	c := view.Closures[0]
	if c.BudgetConsumedFailures != failures || c.BudgetConsumedPercent != pct {
		t.Fatalf("closure budget after restart: %d / %.4f%%, recorded %d / %.4f%%", c.BudgetConsumedFailures, c.BudgetConsumedPercent, failures, pct)
	}
	stored, ok, err := q.slo.Get(ctx, workflow.DefaultService)
	if err != nil || !ok || stored.Version != savedCfg.Version || stored.Objective != 0.995 || stored.UpdatedBy != sre.ID {
		t.Fatalf("SLO after restart: %+v ok=%v %v", stored, ok, err)
	}
	f2, pct2, ok := q.wf.Budget(ctx, inc.ID)
	if !ok || f2 != failures || pct2 != pct {
		t.Fatalf("recomputed budget after restart: %d / %.4f%%, before %d / %.4f%%", f2, pct2, failures, pct)
	}
	h, err := q.inc.History(ctx, ports.HistoryFilter{IncidentID: inc.ID, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	for _, ev := range h {
		if ev.Type == domain.EventIncidentResolved && ev.Data["budget_consumed_failures"] != nil {
			closed = true
		}
	}
	if !closed {
		t.Fatal("the closure event with the budget must be in the history after restart")
	}
}
