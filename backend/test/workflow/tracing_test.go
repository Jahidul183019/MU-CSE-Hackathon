package workflow_test

import (
	"context"
	"sync"
	"testing"

	"chabagan/internal/adapters/reasoning/rules"
	"chabagan/internal/adapters/tracing"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
	"chabagan/internal/core/remediation"
	"chabagan/internal/core/workflow"
)

// recTracer records spans in memory with their parent, so the test can check the
// shape of the platform's own trace (R13) without a Collector.
type recTracer struct {
	mu    sync.Mutex
	spans []*recSpan
}

type recSpan struct {
	id, parent int
	name       string
	attrs      map[string]any
	err        error
	ended      int
}

type recKey struct{}

func (r *recTracer) Start(ctx context.Context, name string, attrs ...ports.Attr) (context.Context, ports.Span) {
	r.mu.Lock()
	defer r.mu.Unlock()
	parent, _ := ctx.Value(recKey{}).(int)
	s := &recSpan{id: len(r.spans) + 1, parent: parent, name: name, attrs: map[string]any{}}
	for _, a := range attrs {
		s.attrs[a.Key] = a.Value
	}
	r.spans = append(r.spans, s)
	return context.WithValue(ctx, recKey{}, s.id), s
}

func (s *recSpan) SetAttrs(attrs ...ports.Attr) {
	for _, a := range attrs {
		s.attrs[a.Key] = a.Value
	}
}

func (s *recSpan) End(err error) { s.err, s.ended = err, s.ended+1 }

func (r *recTracer) named(name string) []*recSpan {
	var out []*recSpan
	for _, s := range r.spans {
		if s.name == name {
			out = append(out, s)
		}
	}
	return out
}

func (r *recTracer) byID(id int) *recSpan {
	if id < 1 || id > len(r.spans) {
		return nil
	}
	return r.spans[id-1]
}

// R13: running scenario A through the chain emits one span per stage, the tool and
// model calls nest under the stage that made them, every span ends exactly once, and a
// refused action is a failed stage span naming the refusal.
func TestChainEmitsASpanPerStageToolAndModelCall(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	rec := &recTracer{}
	reader := &agent.Analyzer{PrimaryOff: "not_configured", Fallbacks: []ports.Reasoning{tracing.Reasoning(rec, rules.New())}}
	e.wf.Tracer = rec
	e.wf.Logs = tracing.Logs(rec, reader)
	e.wf.Remediation = tracing.Remediation(rec, e.wf.Remediation)

	inc := e.inject("A")
	inc, _, err := e.wf.Attribute(ctx, workflowAttr(inc.ID, inc.Version))
	if err != nil {
		t.Fatal(err)
	}
	inc, data, err := e.wf.ProposePlan(ctx, planCmd(inc.ID, inc.Version))
	if err != nil {
		t.Fatal(err)
	}
	plan := data["fixture_plan"].(remediation.Plan)
	exec := workflow.ExecuteCmd{IncidentID: inc.ID, Version: inc.Version, ActionID: plan.ID, IdempotencyKey: "trace-1", Actor: bot}
	if _, _, err := e.wf.Execute(ctx, exec); code(err) != domain.CodeRecentHumanChange {
		t.Fatalf("agent execution before approval must be refused: %v", err)
	}
	inc, _, err = e.wf.DecidePlan(ctx, workflow.DecideCmd{IncidentID: inc.ID, Version: inc.Version, Decision: "approved", ActionID: plan.ID, Note: "ok", Actor: platform})
	if err != nil {
		t.Fatal(err)
	}
	exec.Version = inc.Version
	if inc, _, err = e.wf.Execute(ctx, exec); err != nil {
		t.Fatal(err)
	}
	if _, _, err = e.wf.Verify(ctx, workflow.VerifyCmd{IncidentID: inc.ID, Version: inc.Version, Actor: sre}); err != nil {
		t.Fatal(err)
	}
	if _, err = e.wf.Review(ctx, inc.ID); err != nil {
		t.Fatal(err)
	}

	for _, stage := range []string{"collect", "observe", "attribute", "decide", "approval", "remediate", "verify", "learn"} {
		spans := rec.named("stage." + stage)
		if len(spans) == 0 {
			t.Fatalf("no span for stage %s", stage)
		}
		if spans[0].attrs["chabagan.stage"] != stage {
			t.Fatalf("stage %s attribute: %v", stage, spans[0].attrs)
		}
	}
	for _, s := range rec.spans {
		if s.ended != 1 {
			t.Fatalf("span %s ended %d times", s.name, s.ended)
		}
	}
	// observe runs inside collect (Inject observes the scenario).
	if obs := rec.named("stage.observe")[0]; rec.byID(obs.parent) == nil || rec.byID(obs.parent).name != "stage.collect" {
		t.Fatal("observe must be a child of collect")
	}
	// The refused execution is a failed remediate span carrying the refusal.
	rem := rec.named("stage.remediate")
	if len(rem) != 2 || code(rem[0].err) != domain.CodeRecentHumanChange || rem[1].err != nil {
		t.Fatalf("remediate spans: first must fail with RECENT_HUMAN_CHANGE, second succeed: %v / %v", rem[0].err, rem[1].err)
	}
	// Tool calls nest under the stage that made them: one apply per field the revert sets
	// (the corrected reading of A reverts two connection-pool fields), none for the refusal.
	recommended, _ := plan.Find(plan.Recommended)
	apply := rec.named("tool.remediation.apply")
	if len(apply) == 0 || len(apply) != len(recommended.Sets) {
		t.Fatalf("apply spans %d, want one per field set (%d)", len(apply), len(recommended.Sets))
	}
	for _, a := range apply {
		if rec.byID(a.parent) != rem[1] || a.attrs["chabagan.applied"] != true {
			t.Fatalf("every apply must sit under the approved execution and report applied: %v", a.attrs)
		}
	}
	logs := rec.named("tool.read_logs")
	if len(logs) == 0 {
		t.Fatal("no read_logs tool span")
	}
	llm := rec.named("llm.call")
	if len(llm) == 0 || rec.byID(llm[0].parent) == nil || rec.byID(llm[0].parent).name != "tool.read_logs" {
		t.Fatal("the model call must be a child of the read_logs tool span")
	}
	if llm[0].attrs["chabagan.reasoning.adapter"] != "rules" {
		t.Fatalf("llm span must name the adapter that answered: %v", llm[0].attrs)
	}
}
