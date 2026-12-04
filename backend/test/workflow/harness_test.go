// Package workflow_test drives the core incident chain (core/workflow) black-box on the
// organiser's corrected fixtures: in-memory store, rules reader, simulated cluster.
package workflow_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"chabagan/internal/adapters/clock"
	"chabagan/internal/adapters/reasoning/rules"
	"chabagan/internal/adapters/remediation/simcluster"
	"chabagan/internal/adapters/store/memory"
	"chabagan/internal/adapters/telemetry/fixture"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/incident"
	"chabagan/internal/core/ports"
	"chabagan/internal/core/workflow"
)

const fixtures = "../../../fixtures/corrected"

var (
	sre      = domain.Actor{ID: "sre-demo", Name: "Rahim", Role: domain.RoleSRE}
	platform = domain.Actor{ID: "platform-demo", Name: "Farhana", Role: domain.RolePlatformEngineer}
	bot      = domain.Actor{ID: "auto-agent", Name: "Sardar", Role: domain.RoleAgent}
)

type memSLO struct{ cfg map[string]detect.SloConfig }

func (m *memSLO) Get(_ context.Context, s string) (detect.SloConfig, bool, error) {
	c, ok := m.cfg[s]
	return c, ok, nil
}

func (m *memSLO) Put(_ context.Context, c detect.SloConfig, _ int) (detect.SloConfig, error) {
	c.Version++
	m.cfg[c.Service] = c
	return c, nil
}

type env struct {
	t   *testing.T
	wf  *workflow.Workflow
	inc ports.IncidentCommand
	kv  *simcluster.MemoryKV
}

func newEnv(t *testing.T) *env {
	t.Helper()
	set, err := fixture.Load(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	st := memory.New()
	svc := incident.NewService(st, clock.NewFixed(time.Date(2026, 12, 3, 20, 5, 0, 0, time.UTC)))
	reader := &agent.Analyzer{PrimaryOff: "not_configured", Fallbacks: []ports.Reasoning{rules.New()}}
	kv := simcluster.NewMemoryKV()
	wf := &workflow.Workflow{Incidents: svc, Evidence: set, Scenarios: set, SLO: &memSLO{cfg: map[string]detect.SloConfig{}},
		Logs: reader, Calibrator: reader, Remediation: simcluster.New(kv, "simcluster"), Control: st, Seed: set.Seed,
		Now: func() time.Time { return time.Date(2026, 12, 3, 20, 5, 0, 0, time.UTC) }}
	return &env{t: t, wf: wf, inc: svc, kv: kv}
}

func (e *env) inject(scenario string) domain.Incident {
	e.t.Helper()
	_, inc, err := e.wf.Inject(context.Background(), sre, scenario)
	if err != nil || inc == nil {
		e.t.Fatalf("inject %s: incident=%v err=%v", scenario, inc, err)
	}
	return *inc
}

func code(err error) domain.Code {
	var de *domain.Error
	if errors.As(err, &de) {
		return de.Code
	}
	return ""
}
