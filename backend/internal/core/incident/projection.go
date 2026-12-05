package incident

import (
	"context"
	"fmt"
	"sort"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// Projection is an incident's decision state as the append-only history describes it
// (statement §19, Event Sourcing + CQRS). It holds the fields every state change
// records in its history event; descriptive fields (title, summary, labels other than
// the takeover owner) and timestamps are not part of the comparison.
type Projection struct {
	ID               domain.IncidentID `json:"id"`
	Status           domain.Status     `json:"status"`
	Severity         domain.Severity   `json:"severity"`
	Service          string            `json:"service"`
	Route            string            `json:"route,omitempty"`
	Version          int               `json:"version"`
	ReopenCount      int               `json:"reopen_count"`
	EscalationReason string            `json:"escalation_reason,omitempty"`
	ReviewReason     string            `json:"review_reason,omitempty"`
	TakenOverBy      string            `json:"taken_over_by,omitempty"`
}

// ProjectionOf reads the same fields from a stored incident.
func ProjectionOf(inc domain.Incident) Projection {
	return Projection{ID: inc.ID, Status: inc.Status, Severity: inc.Severity, Service: inc.Service, Route: inc.Route,
		Version: inc.Version, ReopenCount: inc.ReopenCount, EscalationReason: inc.EscalationReason,
		ReviewReason: inc.ReviewReason, TakenOverBy: inc.Labels[LabelTakenOverBy]}
}

// Project rebuilds the decision state by folding the history in order. It is pure:
// the same events always give the same projection. Events that change no state
// (refusals, replays, indicator and attribution records) are read and skipped.
func Project(events []domain.HistoryEvent) (Projection, error) {
	evs := append([]domain.HistoryEvent(nil), events...)
	sort.SliceStable(evs, func(i, j int) bool {
		if evs[i].ID != evs[j].ID && evs[i].ID != 0 && evs[j].ID != 0 {
			return evs[i].ID < evs[j].ID
		}
		return evs[i].At.Before(evs[j].At)
	})
	var p Projection
	seen := false
	for _, e := range evs {
		if e.Type == domain.EventIncidentDetected {
			if seen {
				return p, fmt.Errorf("history has a second %s at event %d", e.Type, e.ID)
			}
			seen = true
			p = Projection{ID: e.IncidentID, Status: domain.Status(str(e.After, "status")),
				Severity: domain.Severity(str(e.After, "severity")), Service: str(e.After, "service"),
				Route: str(e.After, "route"), Version: 1}
			continue
		}
		if !seen {
			return p, fmt.Errorf("history starts with %s, not %s", e.Type, domain.EventIncidentDetected)
		}
		switch {
		case e.Type == domain.EventSeverityChanged:
			p.Severity = domain.Severity(str(e.After, "severity"))
			if e.Before != nil { // the severity set at declaration does not bump the version
				p.Version++
			}
		case e.Type == domain.EventAgentTakeover || e.Type == domain.EventAgentReleased:
			p.TakenOverBy = str(e.After, "owner")
			if v, ok := num(e.After, "version"); ok {
				p.Version = v
			}
		case e.Type == fixtureAgentEvent, e.Type == domain.EventRecoveryVerified && str(e.After, "status") == "":
			p.Version++
		case str(e.After, "status") != "":
			p.Status = domain.Status(str(e.After, "status"))
			if v, ok := num(e.After, "version"); ok {
				p.Version = v
			}
			switch p.Status {
			case domain.StatusEscalated:
				p.EscalationReason = e.Note
			case domain.StatusNeedsReview:
				p.ReviewReason = e.Note
			}
			if e.Type == domain.EventIncidentReopened {
				p.ReopenCount++
			}
		}
	}
	if !seen {
		return p, fmt.Errorf("no %s event in the history", domain.EventIncidentDetected)
	}
	return p, nil
}

// Replay rebuilds one incident from its stored history and compares it with the stored
// record. A mismatch means a state change was written without its history event.
type Replay struct {
	Stored  Projection `json:"stored"`
	Rebuilt Projection `json:"rebuilt"`
	Events  int        `json:"events"`
	Match   bool       `json:"match"`
}

// Replay loads the incident and its full history and folds it.
func (s *Service) Replay(ctx context.Context, id domain.IncidentID) (Replay, error) {
	inc, err := s.store.GetIncident(ctx, id)
	if err != nil {
		return Replay{}, err
	}
	evs, err := s.store.History(ctx, ports.HistoryFilter{IncidentID: id, Limit: 1000})
	if err != nil {
		return Replay{}, err
	}
	rebuilt, err := Project(evs)
	if err != nil {
		return Replay{}, err
	}
	stored := ProjectionOf(inc)
	return Replay{Stored: stored, Rebuilt: rebuilt, Events: len(evs), Match: stored == rebuilt}, nil
}

func str(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

// num reads an integer that may have come back from JSON as a float64.
func num(m map[string]any, k string) (int, bool) {
	switch v := m[k].(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	}
	return 0, false
}
