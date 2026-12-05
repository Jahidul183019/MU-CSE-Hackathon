package httpapi

import (
	"context"
	"sync"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
	"chabagan/internal/core/selfobs"
)

// indicatorCache bounds the store reads behind the indicator_burn alert (§14B alert 1):
// /metrics and /api/platform/slo may be read often, the signal is refreshed at most
// once per indicatorTTL.
type indicatorCache struct {
	mu  sync.Mutex
	at  time.Time
	sig *selfobs.IndicatorSignal
}

const (
	indicatorTTL      = 10 * time.Second
	indicatorScanCap  = 100 // newest incidents considered
	indicatorCheckCap = 25  // open incidents whose history is read
)

// indicatorSignal lists the open incidents whose monitored indicator is above the page
// burn threshold. It returns nil when no incident store is wired (the alert then says so),
// and a signal with Err when the store cannot be read (the alert keeps its state).
func (s *server) indicatorSignal(ctx context.Context) *selfobs.IndicatorSignal {
	if s.Incidents == nil || s.indicator == nil {
		return nil
	}
	c := s.indicator
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sig != nil && time.Since(c.at) < indicatorTTL {
		return c.sig
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	sig := &selfobs.IndicatorSignal{Burning: []string{}}
	page, err := s.Incidents.List(ctx, ports.IncidentFilter{Limit: indicatorScanCap})
	if err != nil {
		sig.Err = err.Error()
	} else {
		checked := 0
		for _, inc := range page.Items {
			if inc.Status == domain.StatusResolved || inc.Source != domain.SourceDetector || checked >= indicatorCheckCap {
				continue
			}
			checked++
			events, err := s.Incidents.History(ctx, ports.HistoryFilter{IncidentID: inc.ID, Limit: 1000})
			if err != nil {
				sig.Err = err.Error()
				break
			}
			if burning, detail := selfobs.IndicatorBurning(inc, events); burning {
				sig.Burning = append(sig.Burning, detail)
			}
		}
	}
	c.sig, c.at = sig, time.Now()
	return sig
}
