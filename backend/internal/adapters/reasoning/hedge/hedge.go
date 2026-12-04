// Package hedge races two live reasoning adapters to cut tail latency: the primary starts at
// once, the secondary after Delay (or as soon as the primary fails), and the first answer wins.
// The other call is cancelled. A slow primary therefore costs at most Delay plus the
// secondary's own time, and an outage of one provider costs nothing extra.
package hedge

import (
	"context"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// Race implements ports.Reasoning over two adapters.
type Race struct {
	Primary, Secondary ports.Reasoning
	Delay              time.Duration
}

// Name implements ports.Reasoning. The answer's Adapter field names the one that answered.
func (r *Race) Name() string { return r.Primary.Name() + "+" + r.Secondary.Name() }

type outcome struct {
	res domain.ReasoningResult
	err error
	who int
}

// Reason implements ports.Reasoning.
func (r *Race) Reason(ctx context.Context, req domain.ReasoningRequest) (domain.ReasoningResult, error) {
	start := time.Now()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // stops the call that lost

	results := make(chan outcome, 2)
	launch := func(who int, a ports.Reasoning) {
		go func() {
			res, err := a.Reason(ctx, req)
			results <- outcome{res, err, who}
		}()
	}
	launch(0, r.Primary)
	secondaryStarted := false
	timer := time.NewTimer(r.Delay)
	defer timer.Stop()

	var first outcome
	pending := 1
	for pending > 0 {
		select {
		case <-timer.C:
			if !secondaryStarted {
				secondaryStarted = true
				pending++
				launch(1, r.Secondary)
			}
		case o := <-results:
			pending--
			if o.err == nil {
				o.res.Latency = time.Since(start)
				return o.res, nil
			}
			if o.who == 0 || first.err == nil {
				first = o // report the primary's failure when both fail
			}
			if !secondaryStarted {
				secondaryStarted = true
				pending++
				launch(1, r.Secondary)
			}
		}
	}
	first.res.Latency = time.Since(start)
	return first.res, first.err
}
