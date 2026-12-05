package tracing

import (
	"context"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// Spans never carry prompt text, model output, log lines or commit messages: those are
// untrusted inputs (R16) and may hold sensitive data. They carry names, counts, IDs and
// outcomes only.

// Reasoning puts a CLIENT span around every LLM (or fallback) call (R13).
func Reasoning(t ports.Tracer, next ports.Reasoning) ports.Reasoning {
	if ports.IsNoop(t) || next == nil {
		return next
	}
	return &reasoning{t: t, next: next}
}

type reasoning struct {
	t    ports.Tracer
	next ports.Reasoning
}

func (r *reasoning) Name() string { return r.next.Name() }

func (r *reasoning) Reason(ctx context.Context, req domain.ReasoningRequest) (domain.ReasoningResult, error) {
	ctx, sp := r.t.Start(ctx, "llm.call",
		ports.Attr{Key: ports.SpanKindKey, Value: "client"},
		ports.Attr{Key: "gen_ai.operation.name", Value: string(req.Task)},
		ports.Attr{Key: "gen_ai.request.max_tokens", Value: req.MaxTokens},
		ports.Attr{Key: "chabagan.incident_id", Value: string(req.IncidentID)},
		ports.Attr{Key: "chabagan.reasoning.via", Value: r.next.Name()},
		ports.Attr{Key: "chabagan.reasoning.inputs", Value: len(req.Inputs)},
		ports.Attr{Key: "chabagan.reasoning.repair_attempt", Value: req.RepairHint != ""},
	)
	res, err := r.next.Reason(ctx, req)
	sp.SetAttrs(
		ports.Attr{Key: "chabagan.reasoning.adapter", Value: res.Adapter},
		ports.Attr{Key: "gen_ai.response.model", Value: res.Model},
		ports.Attr{Key: "gen_ai.usage.total_tokens", Value: res.TokensUsed},
		ports.Attr{Key: "chabagan.reasoning.cached", Value: res.Cached},
		ports.Attr{Key: "chabagan.reasoning.latency_ms", Value: res.Latency.Milliseconds()},
	)
	sp.End(err)
	return res, err
}

// Remediation puts a span around the remediation tool (dry run and apply).
func Remediation(t ports.Tracer, next ports.Remediation) ports.Remediation {
	if ports.IsNoop(t) || next == nil {
		return next
	}
	return &remediation{t: t, next: next}
}

type remediation struct {
	t    ports.Tracer
	next ports.Remediation
}

func (r *remediation) DryRun(ctx context.Context, cmd domain.ActionCommand) (domain.ActionOutcome, error) {
	return r.call(ctx, "tool.remediation.dry_run", cmd, r.next.DryRun)
}

func (r *remediation) Apply(ctx context.Context, cmd domain.ActionCommand) (domain.ActionOutcome, error) {
	return r.call(ctx, "tool.remediation.apply", cmd, r.next.Apply)
}

func (r *remediation) call(ctx context.Context, name string, cmd domain.ActionCommand,
	fn func(context.Context, domain.ActionCommand) (domain.ActionOutcome, error)) (domain.ActionOutcome, error) {
	ctx, sp := r.t.Start(ctx, name,
		ports.Attr{Key: "chabagan.tool", Value: name},
		ports.Attr{Key: "chabagan.incident_id", Value: string(cmd.IncidentID)},
		ports.Attr{Key: "chabagan.action_id", Value: cmd.ActionID},
		ports.Attr{Key: "chabagan.action_kind", Value: string(cmd.Kind)},
		ports.Attr{Key: "chabagan.target", Value: cmd.Target},
		ports.Attr{Key: "chabagan.actor", Value: cmd.Actor.ID},
	)
	out, err := fn(ctx, cmd)
	sp.SetAttrs(ports.Attr{Key: "chabagan.applied", Value: out.Applied})
	sp.End(err)
	return out, err
}

// LogReader is the workflow's AI log-reading tool (core/workflow.LogReader).
type LogReader interface {
	ReadLogs(ctx context.Context, incidentID string, recs []agent.LogRecord) (*agent.LogReading, error)
}

// Logs puts a span around the read_logs tool call; the LLM call inside it is a child.
func Logs(t ports.Tracer, next LogReader) LogReader {
	if ports.IsNoop(t) || next == nil {
		return next
	}
	return &logs{t: t, next: next}
}

type logs struct {
	t    ports.Tracer
	next LogReader
}

func (l *logs) ReadLogs(ctx context.Context, incidentID string, recs []agent.LogRecord) (*agent.LogReading, error) {
	ctx, sp := l.t.Start(ctx, "tool.read_logs",
		ports.Attr{Key: "chabagan.tool", Value: "read_logs"},
		ports.Attr{Key: "chabagan.incident_id", Value: incidentID},
		ports.Attr{Key: "chabagan.records", Value: len(recs)},
	)
	out, err := l.next.ReadLogs(ctx, incidentID, recs)
	if out != nil {
		sp.SetAttrs(
			ports.Attr{Key: "chabagan.decided_by", Value: out.DecidedBy},
			ports.Attr{Key: "chabagan.reasoning.adapter", Value: out.Adapter},
			ports.Attr{Key: "chabagan.failure_mode", Value: out.Reading.FailureMode},
			ports.Attr{Key: "chabagan.needs_review", Value: out.NeedsReview},
			ports.Attr{Key: "chabagan.model_attempts", Value: out.Attempts},
		)
	}
	sp.End(err)
	return out, err
}
