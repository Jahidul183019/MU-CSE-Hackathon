package hedge

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"chabagan/internal/core/domain"
)

type fake struct {
	name     string
	delay    time.Duration
	err      error
	calls    atomic.Int32
	canceled atomic.Bool
}

func (f *fake) Name() string { return f.name }

func (f *fake) Reason(ctx context.Context, _ domain.ReasoningRequest) (domain.ReasoningResult, error) {
	f.calls.Add(1)
	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
		f.canceled.Store(true)
		return domain.ReasoningResult{Adapter: f.name}, ctx.Err()
	}
	return domain.ReasoningResult{Adapter: f.name, Output: []byte(`{}`)}, f.err
}

func TestFastPrimaryNeverStartsSecondary(t *testing.T) {
	p, s := &fake{name: "claude", delay: 10 * time.Millisecond}, &fake{name: "gemini"}
	res, err := (&Race{Primary: p, Secondary: s, Delay: 200 * time.Millisecond}).Reason(context.Background(), domain.ReasoningRequest{})
	if err != nil || res.Adapter != "claude" || s.calls.Load() != 0 {
		t.Fatalf("res=%+v err=%v secondary calls=%d", res, err, s.calls.Load())
	}
}

func TestSlowPrimaryLosesToSecondary(t *testing.T) {
	p, s := &fake{name: "claude", delay: 2 * time.Second}, &fake{name: "gemini", delay: 10 * time.Millisecond}
	start := time.Now()
	res, err := (&Race{Primary: p, Secondary: s, Delay: 50 * time.Millisecond}).Reason(context.Background(), domain.ReasoningRequest{})
	if err != nil || res.Adapter != "gemini" || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("res=%+v err=%v took=%s", res, err, time.Since(start))
	}
	time.Sleep(20 * time.Millisecond)
	if !p.canceled.Load() {
		t.Fatal("the losing call was not cancelled")
	}
}

func TestFailedPrimaryStartsSecondaryAtOnce(t *testing.T) {
	p := &fake{name: "claude", err: errors.New("auth")}
	s := &fake{name: "gemini", delay: 10 * time.Millisecond}
	start := time.Now()
	res, err := (&Race{Primary: p, Secondary: s, Delay: time.Hour}).Reason(context.Background(), domain.ReasoningRequest{})
	if err != nil || res.Adapter != "gemini" || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("res=%+v err=%v took=%s", res, err, time.Since(start))
	}
}

func TestBothFailReportsPrimaryError(t *testing.T) {
	pe := errors.New("claude down")
	p, s := &fake{name: "claude", err: pe}, &fake{name: "gemini", err: errors.New("gemini down")}
	r := &Race{Primary: p, Secondary: s, Delay: time.Hour}
	if _, err := r.Reason(context.Background(), domain.ReasoningRequest{}); !errors.Is(err, pe) {
		t.Fatalf("err=%v", err)
	}
	if r.Name() != "claude+gemini" {
		t.Fatal(r.Name())
	}
}
