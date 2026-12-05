package workflow

import (
	"context"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// stage opens the span for one stage of the chain (R13). The returned func ends it
// with the stage's error; callers defer it with a pointer to their named error result:
//
//	ctx, done := w.stage(ctx, "attribute", ...)
//	defer done(&err)
//
// With no tracer configured this is a no-op and the stage runs exactly as before.
func (w *Workflow) stage(ctx context.Context, name string, attrs ...ports.Attr) (context.Context, func(*error)) {
	if ports.IsNoop(w.Tracer) {
		return ctx, func(*error) {}
	}
	attrs = append(attrs, ports.Attr{Key: "chabagan.stage", Value: name})
	ctx, sp := w.Tracer.Start(ctx, "stage."+name, attrs...)
	return ctx, func(errp *error) {
		var err error
		if errp != nil {
			err = *errp
		}
		sp.End(err)
	}
}

func incidentAttr(id domain.IncidentID) ports.Attr {
	return ports.Attr{Key: "chabagan.incident_id", Value: string(id)}
}
