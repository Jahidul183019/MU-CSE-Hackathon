// Package saga runs a multi-step change as a Saga (statement §19, Command + Saga): each
// step has a compensation, and when a step fails the steps already done are compensated
// in reverse order. Nothing is left half-applied without a record saying so.
package saga

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Step is one forward action and the action that undoes it. Compensate may be nil for
// a step that changes nothing (a read such as waiting for CI).
type Step struct {
	Name       string
	Do         func(ctx context.Context) (string, error)
	Compensate func(ctx context.Context) (string, error)
}

// Entry is one line of the saga log.
type Entry struct {
	Step   string    `json:"step"`
	Phase  string    `json:"phase"`  // do, compensate
	Status string    `json:"status"` // ok, failed, skipped
	Note   string    `json:"note"`
	At     time.Time `json:"at"`
}

// Outcome statuses.
const (
	Completed          = "completed"           // every step done
	Stopped            = "stopped"             // a step asked to stop early (e.g. awaiting review); nothing undone
	Compensated        = "compensated"         // a step failed; every done step was undone
	CompensationFailed = "compensation_failed" // a step failed and an undo failed too: escalate
)

// ErrStop lets a step end the saga cleanly without failure (the rest waits for a human).
type ErrStop struct{ Reason string }

func (e ErrStop) Error() string { return e.Reason }

// Result is the saga's outcome and full log.
type Result struct {
	Status     string  `json:"status"`
	FailedStep string  `json:"failed_step,omitempty"`
	Error      string  `json:"error,omitempty"`
	Log        []Entry `json:"log"`
}

// Run executes the steps in order and compensates in reverse on failure.
func Run(ctx context.Context, steps []Step, now func() time.Time) Result {
	if now == nil {
		now = time.Now
	}
	var r Result
	done := make([]Step, 0, len(steps))
	for i, s := range steps {
		note, err := s.Do(ctx)
		var stop ErrStop
		if errors.As(err, &stop) {
			r.Log = append(r.Log, Entry{Step: s.Name, Phase: "do", Status: "ok", Note: nonEmpty(note, stop.Reason), At: now().UTC()})
			for _, rest := range steps[i+1:] {
				r.Log = append(r.Log, Entry{Step: rest.Name, Phase: "do", Status: "skipped", Note: "waits: " + stop.Reason, At: now().UTC()})
			}
			r.Status = Stopped
			return r
		}
		if err == nil && ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			r.Log = append(r.Log, Entry{Step: s.Name, Phase: "do", Status: "failed", Note: err.Error(), At: now().UTC()})
			r.FailedStep, r.Error = s.Name, err.Error()
			r.Status = compensate(context.WithoutCancel(ctx), done, &r, now)
			return r
		}
		r.Log = append(r.Log, Entry{Step: s.Name, Phase: "do", Status: "ok", Note: note, At: now().UTC()})
		done = append(done, s)
	}
	r.Status = Completed
	return r
}

func compensate(ctx context.Context, done []Step, r *Result, now func() time.Time) string {
	status := Compensated
	for i := len(done) - 1; i >= 0; i-- {
		s := done[i]
		if s.Compensate == nil {
			r.Log = append(r.Log, Entry{Step: s.Name, Phase: "compensate", Status: "skipped", Note: "nothing to undo", At: now().UTC()})
			continue
		}
		note, err := s.Compensate(ctx)
		if err != nil {
			// keep undoing the rest: a partial undo is still better than none, and the log says what is left
			r.Log = append(r.Log, Entry{Step: s.Name, Phase: "compensate", Status: "failed", Note: fmt.Sprintf("undo failed: %v", err), At: now().UTC()})
			status = CompensationFailed
			continue
		}
		r.Log = append(r.Log, Entry{Step: s.Name, Phase: "compensate", Status: "ok", Note: note, At: now().UTC()})
	}
	return status
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
