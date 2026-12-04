package domain

import (
	"errors"
	"fmt"
)

// Code is a stable, machine-readable error code (statement Section 12). The three
// 409 cases (approval missing, invalid transition, recent human change) are separate
// codes so a caller at 2 a.m. knows which remedy applies.
type Code string

const (
	CodeBadRequest            Code = "BAD_REQUEST"             // 400 malformed JSON
	CodeValidation            Code = "VALIDATION"              // 422 field missing or invalid
	CodeUnauthenticated       Code = "UNAUTHENTICATED"         // 401 no or bad token
	CodeForbidden             Code = "FORBIDDEN"               // 403 names the role required
	CodeNotFound              Code = "NOT_FOUND"               // 404 never substitutes an ID
	CodeApprovalMissing       Code = "APPROVAL_MISSING"        // 409
	CodeInvalidTransition     Code = "INVALID_TRANSITION"      // 409
	CodeRecentHumanChange     Code = "RECENT_HUMAN_CHANGE"     // 409
	CodeControllerConflict    Code = "CONTROLLER_CONFLICT"     // 409 self-heal would fight us
	CodeVerificationMissing   Code = "VERIFICATION_MISSING"    // 409 closure without verification
	CodeNotRevertible         Code = "NOT_REVERTIBLE"          // 409 no field-level Git revert can undo this
	CodeConflict              Code = "CONFLICT"                // 409 the resource exists with different settings
	CodeConcurrentUpdate      Code = "CONCURRENT_UPDATE"       // 409 optimistic version mismatch
	CodeIdempotencyInProgress Code = "IDEMPOTENCY_IN_PROGRESS" // 409 same key is still running
	CodeIdempotencyKeyReused  Code = "IDEMPOTENCY_KEY_REUSED"  // 422 same key, different body
	CodeRateLimited           Code = "RATE_LIMITED"            // 429 with Retry-After
	CodeNotImplemented        Code = "NOT_IMPLEMENTED"         // 501 contract exists, feature pending
	CodeAIUnavailable         Code = "AI_UNAVAILABLE"          // 503 input preserved
	CodeStoreUnavailable      Code = "STORE_UNAVAILABLE"       // 503 fail-closed
	CodeBusy                  Code = "BUSY"                    // 503 backpressure, with Retry-After
	CodeInternal              Code = "INTERNAL"                // 500
)

// Error is the platform's error type. HTTP adapters render it as
// {"error": Code, "message": Message, "detail": Detail} (+ optional context).
type Error struct {
	Code    Code
	Message string         // human readable
	Detail  string         // what the caller can act on
	Context map[string]any // structured facts, e.g. current_status, allowed
	Cause   error          // wrapped cause, never rendered to clients
}

func (e *Error) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Cause)
	}
	return string(e.Code) + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.Cause }

// AsError extracts a *Error from an error chain.
func AsError(err error) (*Error, bool) {
	var de *Error
	if errors.As(err, &de) {
		return de, true
	}
	return nil, false
}

// HasCode reports whether err carries the given code.
func HasCode(err error, c Code) bool {
	de, ok := AsError(err)
	return ok && de.Code == c
}

// ErrValidation reports which field needs correction.
func ErrValidation(field, problem string) *Error {
	return &Error{
		Code:    CodeValidation,
		Message: fmt.Sprintf("field %q %s", field, problem),
		Detail:  "correct the field and resend",
		Context: map[string]any{"field": field},
	}
}

// ErrNotFound states that a referenced record does not exist.
func ErrNotFound(kind, id string) *Error {
	return &Error{
		Code:    CodeNotFound,
		Message: fmt.Sprintf("%s %q was not found", kind, id),
		Detail:  "check the identifier; the platform never substitutes another record",
		Context: map[string]any{"kind": kind, "id": id},
	}
}

// ErrConcurrentUpdate reports that someone changed the record first.
func ErrConcurrentUpdate(id string, current Status, currentVersion int) *Error {
	return &Error{
		Code:    CodeConcurrentUpdate,
		Message: fmt.Sprintf("%s was changed by someone else (now %s, version %d)", id, current, currentVersion),
		Detail:  "reload the incident and decide again on its current state",
		Context: map[string]any{"current_status": string(current), "current_version": currentVersion},
	}
}

// ErrStoreUnavailable is returned when the state store or audit trail cannot be reached.
// Remediation fails closed on it.
func ErrStoreUnavailable(cause error) *Error {
	return &Error{
		Code:    CodeStoreUnavailable,
		Message: "the platform's state store is unreachable",
		Detail:  "actions are refused until the store is back; analysis is read-only",
		Cause:   cause,
	}
}
