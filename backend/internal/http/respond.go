package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"chabagan/internal/core/domain"
)

var statusByCode = map[domain.Code]int{
	domain.CodeBadRequest:            http.StatusBadRequest,
	domain.CodeValidation:            http.StatusUnprocessableEntity,
	domain.CodeUnauthenticated:       http.StatusUnauthorized,
	domain.CodeForbidden:             http.StatusForbidden,
	domain.CodeNotFound:              http.StatusNotFound,
	domain.CodeApprovalMissing:       http.StatusConflict,
	domain.CodeInvalidTransition:     http.StatusConflict,
	domain.CodeRecentHumanChange:     http.StatusConflict,
	domain.CodeControllerConflict:    http.StatusConflict,
	domain.CodeVerificationMissing:   http.StatusConflict,
	domain.CodeConcurrentUpdate:      http.StatusConflict,
	domain.CodeIdempotencyInProgress: http.StatusConflict,
	domain.CodeIdempotencyKeyReused:  http.StatusUnprocessableEntity,
	domain.CodeRateLimited:           http.StatusTooManyRequests,
	domain.CodeNotRevertible:         http.StatusConflict,
	domain.CodeConflict:              http.StatusConflict,
	domain.CodeNotImplemented:        http.StatusNotImplemented,
	domain.CodeAIUnavailable:         http.StatusServiceUnavailable,
	domain.CodeStoreUnavailable:      http.StatusServiceUnavailable,
	domain.CodeBusy:                  http.StatusServiceUnavailable,
	domain.CodeInternal:              http.StatusInternalServerError,
}

// errorBody is the statement's error shape (Section 12), plus optional structured
// context and the request ID for log lookup.
type errorBody struct {
	Error     string         `json:"error"`
	Message   string         `json:"message"`
	Detail    string         `json:"detail"`
	Context   map[string]any `json:"context,omitempty"`
	RequestID string         `json:"request_id,omitempty"`
}

// fail renders any error. Unknown errors become INTERNAL. Their text is logged, never sent.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	meta := domain.RequestMetaFrom(r.Context())
	de, ok := domain.AsError(err)
	if !ok {
		s.Log.Error("unhandled error", "err", err, "request_id", meta.RequestID, "path", r.URL.Path)
		de = &domain.Error{Code: domain.CodeInternal, Message: "unexpected server error",
			Detail: "the request_id identifies this failure in the server logs"}
	}
	status, ok := statusByCode[de.Code]
	if !ok {
		status = http.StatusInternalServerError
	}
	if status >= 500 && de.Cause != nil {
		s.Log.Error("request failed", "code", de.Code, "err", de.Cause, "request_id", meta.RequestID)
	}
	ctx := de.Context
	if de.Code == domain.CodeForbidden && s.Auth != nil {
		ctx = s.Auth.withHolders(ctx) // "the permission required and who holds it"
	}
	if de.Code == domain.CodeStoreUnavailable || de.Code == domain.CodeBusy || de.Code == domain.CodeIdempotencyInProgress {
		if w.Header().Get("Retry-After") == "" {
			w.Header().Set("Retry-After", "2")
		}
	}
	writeJSON(w, status, errorBody{Error: string(de.Code), Message: de.Message, Detail: de.Detail, Context: ctx, RequestID: meta.RequestID})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

// writeCached writes a GET response with a strong ETag. A client polling with
// If-None-Match gets a body-less 304 when nothing changed, so polling stays cheap.
func writeCached(w http.ResponseWriter, r *http.Request, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: string(domain.CodeInternal), Message: "encode response"})
		return
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(body, '\n'))
}

// decode reads one strict JSON object. Unknown fields and wrong types are
// VALIDATION errors that name the field.
func decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	var syntaxErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	var tooBig *http.MaxBytesError
	switch {
	case err == nil:
	case errors.Is(err, io.EOF):
		return &domain.Error{Code: domain.CodeValidation, Message: "request body is empty", Detail: "send a JSON object"}
	case errors.As(err, &typeErr):
		if typeErr.Field == "" {
			return domain.ErrValidation("body", "must be a JSON object")
		}
		return domain.ErrValidation(typeErr.Field, "must be "+typeErr.Type.String())
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		field := strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
		return domain.ErrValidation(field, "is not a field of this request")
	case errors.As(err, &tooBig):
		return &domain.Error{Code: domain.CodeBadRequest, Message: fmt.Sprintf("request body exceeds %d bytes", tooBig.Limit), Detail: "send a smaller body"}
	case errors.As(err, &syntaxErr), errors.Is(err, io.ErrUnexpectedEOF):
		return &domain.Error{Code: domain.CodeBadRequest, Message: "request body is not valid JSON", Detail: err.Error()}
	default:
		return &domain.Error{Code: domain.CodeBadRequest, Message: "request body could not be read", Detail: err.Error()}
	}
	if dec.More() {
		return &domain.Error{Code: domain.CodeBadRequest, Message: "request body must be a single JSON object", Detail: "remove trailing data"}
	}
	return nil
}
