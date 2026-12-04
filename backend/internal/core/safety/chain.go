// Package safety is the Chain of Responsibility that gates every remediation action
// (statement R4/R5, plan FR-D5). Each guard answers PASS, HOLD (a human must approve)
// or REFUSE (escalate; never execute), names itself, and states its evidence. The model
// cannot override it: guards are code, and no model output can raise the autonomy level.
// Adding a guard means appending it to DefaultChain; no other guard changes.
package safety

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"chabagan/internal/core/domain"
)

// Guard names (shown in the UI and the audit trail).
const (
	GuardHumanRecency      = "human-recency"
	GuardEmergency         = "emergency-record"
	GuardSelfHeal          = "self-heal-owner"
	GuardRemediationFailed = "remediation-failed"
	GuardSyncWindow        = "sync-window"
	GuardIdempotency       = "idempotency"
	GuardBlastRadius       = "blast-radius"
	GuardAutonomy          = "autonomy-level"
	GuardApproval          = "approval"
	GuardKillSwitch        = "kill-switch"
)

// Action is what the chain judges.
type Action struct {
	Kind        domain.ActionKind
	Target      string // Kind/name
	Repository  string
	Path        string
	Class       domain.IdempotencyClass
	Reversible  bool
	BlastRadius string // single-object | single-route | service | platform
	Required    domain.AutonomyLevel
}

// Context is everything the guards may look at.
type Context struct {
	Action           Action
	Changes          []domain.ChangeEvent // the changes the action would undo
	Controllers      []domain.Controller
	Attempt          *domain.RemediationAttempt
	Now              time.Time // the decision clock (the observed window's end)
	HoldFor          time.Duration
	EmergencyPattern string
	Autonomy         domain.AutonomyLevel
	KillSwitch       bool
	Approved         bool
	ApprovedBy       string

	held bool // set by Evaluate: an earlier guard held the action
}

// Guard is one link in the chain.
type Guard interface {
	Name() string
	Check(Context) domain.GuardResult
}

// Decision is the chain's answer: the worst verdict and every guard result in order.
type Decision struct {
	Verdict domain.Verdict       `json:"verdict"`
	Results []domain.GuardResult `json:"results"`
	Blocker *domain.GuardResult  `json:"blocker,omitempty"` // the first HOLD or REFUSE
}

// DefaultChain is the statement's order: human recency, emergency record, self-heal
// ownership, earlier failed remediation, sync window, idempotency, blast radius,
// autonomy level, approval.
func DefaultChain() []Guard {
	return []Guard{killSwitch{}, humanRecency{}, emergency{}, selfHeal{}, remediationFailed{}, syncWindow{},
		idempotency{}, blastRadius{}, autonomy{}, approval{}}
}

// Evaluate runs every guard. A REFUSE stops the chain: later guards are not consulted.
func Evaluate(chain []Guard, c Context) Decision {
	d := Decision{Verdict: domain.VerdictPass}
	for _, g := range chain {
		c.held = d.Verdict == domain.VerdictHold
		r := g.Check(c)
		r.Guard = g.Name()
		d.Results = append(d.Results, r)
		switch r.Verdict {
		case domain.VerdictRefuse:
			d.Verdict = domain.VerdictRefuse
			if d.Blocker == nil || d.Blocker.Verdict != domain.VerdictRefuse {
				rr := r
				d.Blocker = &rr
			}
			return d
		case domain.VerdictHold:
			if d.Verdict == domain.VerdictPass {
				d.Verdict = domain.VerdictHold
				rr := r
				d.Blocker = &rr
			}
		}
	}
	if d.Verdict == domain.VerdictHold && c.Approved && !c.KillSwitch {
		d.Verdict, d.Blocker = domain.VerdictPass, nil // a named human approved exactly this action
	}
	return d
}

// HoldGuards returns the guards that held the action (the reasons a human must approve).
func (d Decision) HoldGuards() []domain.GuardResult {
	var out []domain.GuardResult
	for _, r := range d.Results {
		if r.Verdict == domain.VerdictHold && r.Guard != GuardApproval {
			out = append(out, r)
		}
	}
	return out
}

func pass(reason string) domain.GuardResult {
	return domain.GuardResult{Verdict: domain.VerdictPass, Reason: reason}
}

type killSwitch struct{}

func (killSwitch) Name() string { return GuardKillSwitch }
func (killSwitch) Check(c Context) domain.GuardResult {
	if c.KillSwitch {
		return domain.GuardResult{Verdict: domain.VerdictHold, Reason: "kill switch is on: every incident is at L0, nothing executes"}
	}
	return pass("kill switch off")
}

type humanRecency struct{}

func (humanRecency) Name() string { return GuardHumanRecency }
func (humanRecency) Check(c Context) domain.GuardResult {
	for _, ch := range c.Changes {
		live, ok := ch.LiveAt()
		if !ok || !IsHuman(ch) {
			continue
		}
		age := c.Now.Sub(live)
		if age >= 0 && age < c.HoldFor {
			return domain.GuardResult{Verdict: domain.VerdictHold,
				Reason: fmt.Sprintf("%s changed %s %s ago (live %s); a change by an identified human within %s is never auto-reverted",
					ch.Author, ch.Field, age.Round(time.Minute), live.UTC().Format(time.RFC3339), c.HoldFor),
				Evidence: map[string]any{"principal": ch.Author, "change": ch.ID, "commit": ch.CommitSHA,
					"live_at": live.UTC().Format(time.RFC3339), "age_minutes": int(age.Minutes()), "code": string(domain.CodeRecentHumanChange)}}
		}
	}
	return pass("no change by a human principal inside the hold window")
}

type emergency struct{}

func (emergency) Name() string { return GuardEmergency }
func (emergency) Check(c Context) domain.GuardResult {
	var re *regexp.Regexp
	if c.EmergencyPattern != "" {
		re, _ = regexp.Compile(c.EmergencyPattern)
	}
	for _, ch := range c.Changes {
		matched := re != nil && re.MatchString(ch.Message)
		if ch.IsEmergency || matched || ch.ChangeRecord != "" {
			live, _ := ch.LiveAt()
			return domain.GuardResult{Verdict: domain.VerdictHold,
				Reason: fmt.Sprintf("declared emergency change by %s (%s); the platform proposes and waits for its owner",
					ch.Author, firstLine(ch.Message)),
				Evidence: map[string]any{"principal": ch.Author, "change": ch.ID, "commit": ch.CommitSHA, "pattern": c.EmergencyPattern,
					"age_minutes": int(c.Now.Sub(live).Minutes()), "synced_at": live.UTC().Format(time.RFC3339)}}
		}
	}
	return pass("no declared emergency change on the target")
}

type selfHeal struct{}

func (selfHeal) Name() string { return GuardSelfHeal }
func (selfHeal) Check(c Context) domain.GuardResult {
	for _, ctl := range c.Controllers {
		if !ctl.SelfHeal {
			continue
		}
		if ctl.Path == "" || c.Action.Repository == "" || strings.HasPrefix(c.Action.Repository, ctl.Path) ||
			strings.HasPrefix(ctl.Path, c.Action.Repository) {
			return domain.GuardResult{Verdict: domain.VerdictRefuse,
				Reason: fmt.Sprintf("%s has self-heal on %s: an out-of-band change to %s would be reverted within %ds and flap; refused and escalated",
					ctl.Name, ctl.Path, c.Action.Target, ctl.RevertWithinSeconds),
				Evidence: map[string]any{"controller": ctl.Name, "path": ctl.Path, "revert_within_seconds": ctl.RevertWithinSeconds,
					"code": string(domain.CodeControllerConflict)}}
		}
	}
	return pass("no self-healing controller owns the target")
}

type remediationFailed struct{}

func (remediationFailed) Name() string { return GuardRemediationFailed }
func (remediationFailed) Check(c Context) domain.GuardResult {
	if a := c.Attempt; a != nil {
		return domain.GuardResult{Verdict: domain.VerdictRefuse,
			Reason:   fmt.Sprintf("the %s of %s at %s did not restore service (%s); no automatic retry", a.Action, a.Target, a.At, a.Note),
			Evidence: map[string]any{"attempt": a, "automatic_retries": 0}}
	}
	return pass("no earlier remediation failed on this incident")
}

type syncWindow struct{}

func (syncWindow) Name() string { return GuardSyncWindow }
func (syncWindow) Check(c Context) domain.GuardResult {
	for _, ctl := range c.Controllers {
		if ctl.SyncWindowDeny {
			return domain.GuardResult{Verdict: domain.VerdictHold, Reason: ctl.Name + " has a deny sync window: the change would not sync until it opens",
				Evidence: map[string]any{"controller": ctl.Name}}
		}
	}
	return pass("no deny sync window")
}

type idempotency struct{}

func (idempotency) Name() string { return GuardIdempotency }
func (idempotency) Check(c Context) domain.GuardResult {
	switch c.Action.Class {
	case domain.Irreversible:
		return domain.GuardResult{Verdict: domain.VerdictRefuse, Reason: string(c.Action.Kind) + " is irreversible and not in the tool allowlist"}
	case domain.NonIdempotent:
		return domain.GuardResult{Verdict: domain.VerdictHold, Reason: string(c.Action.Kind) + " is non-idempotent: a human approves the exact action"}
	}
	if !c.Action.Reversible {
		return domain.GuardResult{Verdict: domain.VerdictHold, Reason: string(c.Action.Kind) + " has no reversal path"}
	}
	return pass("idempotent (written as \"set desired state\") and reversible")
}

type blastRadius struct{}

func (blastRadius) Name() string { return GuardBlastRadius }
func (blastRadius) Check(c Context) domain.GuardResult {
	switch c.Action.BlastRadius {
	case "single-object", "single-route", "":
		return pass("blast radius " + orDefault(c.Action.BlastRadius, "single-object"))
	}
	return domain.GuardResult{Verdict: domain.VerdictHold, Reason: "blast radius " + c.Action.BlastRadius + " is wider than one object or route"}
}

type autonomy struct{}

func (autonomy) Name() string { return GuardAutonomy }
func (autonomy) Check(c Context) domain.GuardResult {
	level := c.Autonomy
	if c.KillSwitch {
		level = domain.L0Observe
	}
	if level < c.Action.Required || level < domain.L3Act {
		return domain.GuardResult{Verdict: domain.VerdictHold,
			Reason:   fmt.Sprintf("autonomy is %s; executing without a human needs L3 and this action needs %s", level, c.Action.Required),
			Evidence: map[string]any{"level": level.String(), "required": c.Action.Required.String()}}
	}
	return pass("autonomy " + level.String() + " allows this action within guardrails")
}

type approval struct{}

func (approval) Name() string { return GuardApproval }
func (approval) Check(c Context) domain.GuardResult {
	if c.Approved {
		return pass("approved by " + c.ApprovedBy)
	}
	if !c.held {
		return pass("not required: every guard passed, the action may run within guardrails (L3)")
	}
	return domain.GuardResult{Verdict: domain.VerdictHold, Reason: "no approval recorded",
		Evidence: map[string]any{"approver_role": string(domain.RolePlatformEngineer), "code": string(domain.CodeApprovalMissing)}}
}

// IsHuman reports whether a change was made by an identified human principal, not a bot
// or service account.
func IsHuman(ch domain.ChangeEvent) bool {
	a := strings.ToLower(ch.Author)
	if ch.IsBot || a == "" {
		return false
	}
	for _, marker := range []string{"bot", "system:", "serviceaccount", "ci-", "automation"} {
		if strings.Contains(a, marker) {
			return false
		}
	}
	return true
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
