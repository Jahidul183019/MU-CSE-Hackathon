// Package domain holds the platform's core types: incidents, lifecycle statuses,
// actors and permissions, decision history, errors, and the shared contracts that
// every pipeline stage uses.
//
// Contract file (owner M1, frozen at H2). The domain package imports only the
// standard library. Changes need a small PR approved by every affected owner.
package domain

// Status is an incident's lifecycle status (statement Section 9).
type Status string

const (
	StatusDetected         Status = "DETECTED"
	StatusAttributing      Status = "ATTRIBUTING"
	StatusAttributed       Status = "ATTRIBUTED"
	StatusNeedsReview      Status = "NEEDS_REVIEW"
	StatusPlanning         Status = "PLANNING"
	StatusAwaitingApproval Status = "AWAITING_APPROVAL"
	StatusExecuting        Status = "EXECUTING"
	StatusVerifying        Status = "VERIFYING"
	StatusResolved         Status = "RESOLVED"
	StatusEscalated        Status = "ESCALATED"
)

// AllStatuses lists every status in lifecycle order.
var AllStatuses = []Status{
	StatusDetected, StatusAttributing, StatusAttributed, StatusNeedsReview, StatusPlanning,
	StatusAwaitingApproval, StatusExecuting, StatusVerifying, StatusResolved, StatusEscalated,
}

// ParseStatus converts a string to a Status. It reports false for unknown values.
func ParseStatus(s string) (Status, bool) {
	for _, st := range AllStatuses {
		if string(st) == s {
			return st, true
		}
	}
	return "", false
}

// Terminal reports whether no automatic work remains for the status.
func (s Status) Terminal() bool { return s == StatusResolved }

// Severity is measured impact, never the number of errors logged (statement Section 8).
type Severity string

const (
	SeveritySEV1         Severity = "SEV-1"        // a burn tier fires on the user-visible SLI
	SeveritySEV2         Severity = "SEV-2"        // impact confined to a named subset
	SeveritySEV3         Severity = "SEV-3"        // anomaly with no user impact
	SeverityUnattributed Severity = "UNATTRIBUTED" // the cause was declined
)

// AllSeverities lists every severity value.
var AllSeverities = []Severity{SeveritySEV1, SeveritySEV2, SeveritySEV3, SeverityUnattributed}

// ParseSeverity converts a string to a Severity. It reports false for unknown values.
func ParseSeverity(s string) (Severity, bool) {
	for _, sv := range AllSeverities {
		if string(sv) == s {
			return sv, true
		}
	}
	return "", false
}
