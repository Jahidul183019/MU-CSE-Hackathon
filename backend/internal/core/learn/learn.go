// Package learn closes the loop (R14): the post-incident review is generated from the
// event stream, and calibration measures how often the attribution was right, how often
// it correctly abstained, and whether every evidence path it cited exists.
package learn

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"chabagan/internal/core/domain"
)

// Review is a post-incident review drafted from the history (never from memory).
type Review struct {
	IncidentID    domain.IncidentID `json:"incident_id"`
	Title         string            `json:"title"`
	Severity      domain.Severity   `json:"severity"`
	Status        domain.Status     `json:"status"`
	DetectedAt    time.Time         `json:"detected_at"`
	Timeline      []TimelineEntry   `json:"timeline"`
	Cause         string            `json:"cause"`
	Decisions     []string          `json:"decisions"`
	Refusals      []string          `json:"refusals"`
	Recovery      string            `json:"recovery"`
	Budget        string            `json:"budget"`
	OpenQuestions []string          `json:"open_questions"`
	Markdown      string            `json:"markdown"`
	GeneratedBy   string            `json:"generated_by"` // code (from the event stream)
}

// TimelineEntry is one event in BST.
type TimelineEntry struct {
	At    string `json:"at_bst"`
	Event string `json:"event"`
	Actor string `json:"actor"`
	Note  string `json:"note"`
}

var bst = time.FixedZone("BST", 6*3600)

// BuildReview drafts the review from the incident and its history.
func BuildReview(inc domain.Incident, events []domain.HistoryEvent) Review {
	r := Review{IncidentID: inc.ID, Title: inc.Title, Severity: inc.Severity, Status: inc.Status, DetectedAt: inc.DetectedAt,
		GeneratedBy: "code (event stream)", Cause: "not attributed", Recovery: "not verified", Budget: "not recorded"}
	sort.SliceStable(events, func(i, j int) bool { return events[i].At.Before(events[j].At) })
	for _, ev := range events {
		actor := ev.Actor.Name
		if actor == "" {
			actor = ev.Actor.ID
		}
		actor += " (" + string(ev.Actor.Role) + ")"
		r.Timeline = append(r.Timeline, TimelineEntry{At: ev.At.In(bst).Format("2006-01-02 15:04:05"), Event: string(ev.Type), Actor: actor, Note: ev.Note})
		switch ev.Type {
		case domain.EventCauseAttributed:
			r.Cause = ev.Note
		case domain.EventCauseDeclined:
			r.OpenQuestions = append(r.OpenQuestions, ev.Note)
		case domain.EventActionRefused, domain.EventIncidentEscalated:
			r.Refusals = append(r.Refusals, ev.Note)
		case domain.EventActionApproved, domain.EventPlanProposed, domain.EventActionExecuted, domain.EventAttributionCorrected, domain.EventPlanEdited:
			r.Decisions = append(r.Decisions, fmt.Sprintf("%s by %s: %s", ev.Type, actor, ev.Note))
		case domain.EventRecoveryVerified:
			r.Recovery = ev.Note
		case domain.EventIncidentResolved:
			if b, ok := ev.Data["budget"].(map[string]any); ok {
				r.Budget = fmt.Sprintf("%v failed requests (%v%% of the 30-day budget)", b["failures"], b["percent"])
			}
		}
	}
	r.Markdown = r.markdown()
	return r
}

func (r Review) markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Post-incident review: %s\n\n", r.IncidentID)
	fmt.Fprintf(&b, "**%s** · %s · status %s · detected %s BST\n\n", r.Title, r.Severity, r.Status, r.DetectedAt.In(bst).Format("2006-01-02 15:04"))
	fmt.Fprintf(&b, "## Cause\n%s\n\n## Recovery\n%s\n\n## Error budget consumed\n%s\n\n", r.Cause, r.Recovery, r.Budget)
	section := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(&b, "## %s\n", title)
		for _, it := range items {
			fmt.Fprintf(&b, "- %s\n", it)
		}
		b.WriteString("\n")
	}
	section("Decisions", r.Decisions)
	section("What the platform refused to do on its own", r.Refusals)
	section("Open questions", r.OpenQuestions)
	b.WriteString("## Timeline (BST)\n| Time | Event | Actor | Note |\n|---|---|---|---|\n")
	for _, t := range r.Timeline {
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", t.At, t.Event, t.Actor, strings.ReplaceAll(t.Note, "|", "/"))
	}
	b.WriteString("\n_Generated from the append-only event stream. Nothing here is written from memory._\n")
	return b.String()
}

// Expectation is the known answer for one scenario (the statement gives A-H).
type Expectation struct {
	Scenario        string `json:"scenario"`
	ShouldAttribute bool   `json:"should_attribute"`
	Object          string `json:"object,omitempty"`
	Field           string `json:"field,omitempty"`
}

// Outcome is what the platform did on one scenario.
type Outcome struct {
	Scenario      string   `json:"scenario"`
	Attributed    bool     `json:"attributed"`
	Object        string   `json:"object,omitempty"`
	Fields        []string `json:"fields,omitempty"`
	EvidenceIDs   []string `json:"evidence_ids,omitempty"`
	EvidenceValid bool     `json:"evidence_valid"`
	Adapter       string   `json:"adapter"`
	Correct       bool     `json:"correct"`
	Note          string   `json:"note,omitempty"`
}

// Calibration is the measured summary.
type Calibration struct {
	Label                 string    `json:"label"` // measured
	Scenarios             int       `json:"scenarios"`
	AttributionPrecision  float64   `json:"attribution_precision"`
	CorrectAbstentionRate float64   `json:"correct_abstention_rate"`
	EvidencePathValidity  float64   `json:"evidence_path_validity"`
	Outcomes              []Outcome `json:"outcomes"`
	ConfigVersion         int       `json:"config_version"`
	Seed                  int64     `json:"seed"`
	MeasuredAt            time.Time `json:"measured_at"`
	Method                string    `json:"method"`
}

// Score compares outcomes with expectations.
func Score(outcomes []Outcome, expect map[string]Expectation) Calibration {
	c := Calibration{Label: "measured", Scenarios: len(outcomes)}
	attributed, correctAttr, shouldAbstain, abstained, cited, valid := 0, 0, 0, 0, 0, 0
	for i, o := range outcomes {
		e, known := expect[o.Scenario]
		if o.Attributed {
			attributed++
			if known && e.ShouldAttribute && o.Object == e.Object && contains(o.Fields, e.Field) {
				correctAttr++
				outcomes[i].Correct = true
			}
		}
		if known && !e.ShouldAttribute {
			shouldAbstain++
			if !o.Attributed {
				abstained++
				outcomes[i].Correct = true
			}
		}
		if len(o.EvidenceIDs) > 0 {
			cited++
			if o.EvidenceValid {
				valid++
			}
		}
	}
	c.AttributionPrecision = frac(correctAttr, attributed)
	c.CorrectAbstentionRate = frac(abstained, shouldAbstain)
	c.EvidencePathValidity = frac(valid, cited)
	c.Outcomes = outcomes
	return c
}

func frac(a, b int) float64 {
	if b == 0 {
		return 1
	}
	return float64(a) / float64(b)
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
