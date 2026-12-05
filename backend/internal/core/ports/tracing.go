package ports

import "context"

// Tracer starts the platform's own trace spans (R13: a span per stage, tool call and
// LLM call). The core knows only this interface. The OTLP exporter is an adapter
// (internal/adapters/tracing) chosen in the composition root; with no exporter
// configured the core gets NoopTracer, which records nothing and changes nothing.
type Tracer interface {
	Start(ctx context.Context, name string, attrs ...Attr) (context.Context, Span)
}

// Span is one timed unit of work. End is called exactly once, with the error the
// work returned (nil on success). Attributes must never carry secrets or the raw
// untrusted text handed to a model.
type Span interface {
	SetAttrs(attrs ...Attr)
	End(err error)
}

// Attr is one span attribute. Value is a string, bool, integer or float.
type Attr struct {
	Key   string
	Value any
}

// SpanKindKey is a reserved attribute: "server", "client" or "internal" (the default).
// The exporter turns it into the OTLP span kind and does not export it as an attribute.
const SpanKindKey = "span.kind"

// NoopTracer is the default when no exporter is configured.
type NoopTracer struct{}

// Start returns the context unchanged and a span that does nothing.
func (NoopTracer) Start(ctx context.Context, _ string, _ ...Attr) (context.Context, Span) {
	return ctx, noopSpan{}
}

type noopSpan struct{}

func (noopSpan) SetAttrs(...Attr) {}
func (noopSpan) End(error)        {}

// IsNoop reports whether t records nothing (nil or NoopTracer), so callers can skip
// building attributes and decorators can return the wrapped port unchanged.
func IsNoop(t Tracer) bool {
	if t == nil {
		return true
	}
	_, ok := t.(NoopTracer)
	return ok
}
