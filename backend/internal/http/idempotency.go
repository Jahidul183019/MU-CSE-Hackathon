package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
	"chabagan/internal/platform/idempotency"
)

const maxKeyLen = 200

// idempotent enforces the Idempotency-Key header on a mutating route (plan section 7.1 C1).
//
//   - First submission: the key is reserved atomically (UNIQUE in Postgres, valid
//     across both API instances) and the handler runs. A 2xx response is stored. Any
//     other response releases the key, so a refused action can be resubmitted after approval.
//   - Same key, same body: the stored outcome is returned as 200 with "replayed": true.
//     The replay is recorded in the incident history. The side effect is not applied twice.
//   - Same key, different body: 422 IDEMPOTENCY_KEY_REUSED.
//   - Same key while the first is still running: wait briefly, then 409 IDEMPOTENCY_IN_PROGRESS.
//
// The check runs before authorization and state preconditions (statement Section 12),
// so a legitimate retry is never turned into a 409 after the incident has moved on.
// Requests without the header pass through unchanged.
func (s *server) idempotent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if key == "" {
			next.ServeHTTP(w, r)
			return
		}
		if len(key) > maxKeyLen {
			s.fail(w, r, domain.ErrValidation("Idempotency-Key", "must be at most "+strconv.Itoa(maxKeyLen)+" characters"))
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				s.fail(w, r, &domain.Error{Code: domain.CodeBadRequest, Message: "request body exceeds " + strconv.FormatInt(tooBig.Limit, 10) + " bytes", Detail: "send a smaller body"})
				return
			}
			s.fail(w, r, &domain.Error{Code: domain.CodeBadRequest, Message: "request body could not be read", Detail: err.Error()})
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		scope := r.Method + " " + r.URL.Path
		sum := sha256.Sum256(append([]byte(scope+"\n"), body...))
		hash := hex.EncodeToString(sum[:])
		actor := actorFrom(r.Context())

		deadline := time.Now().Add(s.Limits.IdemWait)
		for {
			rec, reserved, err := s.Idempotency.Reserve(r.Context(), key, scope, hash, actor.ID, s.Limits.IdemStale)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if reserved {
				break
			}
			if rec.RequestHash != hash {
				s.fail(w, r, &domain.Error{
					Code:    domain.CodeIdempotencyKeyReused,
					Message: "this Idempotency-Key was already used for a different request",
					Detail:  "use a new key for a new intent; reuse a key only to retry the identical request",
					Context: map[string]any{"original_request": rec.Scope},
				})
				return
			}
			if rec.State == idempotency.StateCompleted {
				s.replay(w, r, key, rec)
				return
			}
			if time.Now().After(deadline) {
				w.Header().Set("Retry-After", "1")
				s.fail(w, r, &domain.Error{Code: domain.CodeIdempotencyInProgress,
					Message: "an identical request with this Idempotency-Key is still being processed",
					Detail:  "retry shortly; you will receive its outcome"})
				return
			}
			select {
			case <-time.After(100 * time.Millisecond):
			case <-r.Context().Done():
				s.fail(w, r, &domain.Error{Code: domain.CodeIdempotencyInProgress, Message: "request cancelled while waiting", Detail: "retry"})
				return
			}
		}

		cw := &captureWriter{ResponseWriter: w}
		next.ServeHTTP(cw, r)
		ctx := context.WithoutCancel(r.Context())
		if cw.status >= 200 && cw.status < 300 {
			if err := s.Idempotency.Complete(ctx, key, cw.status, cw.Header().Get("Content-Type"), cw.buf.Bytes()); err != nil {
				s.Log.Error("idempotency complete failed", "err", err, "key", key)
			}
			return
		}
		if err := s.Idempotency.Release(ctx, key); err != nil {
			s.Log.Error("idempotency release failed", "err", err, "key", key)
		}
	})
}

// replay answers a duplicate with the original outcome and records the suppression.
func (s *server) replay(w http.ResponseWriter, r *http.Request, key string, rec idempotency.Record) {
	s.Metrics.Replays.Inc()
	body := rec.Body
	var obj map[string]any
	if json.Unmarshal(body, &obj) == nil && obj != nil {
		obj["replayed"] = true
		if _, ok := obj["replay"]; ok {
			obj["replay"] = true // an ingest push answered from the key store is a replay too
		}
		if b, err := json.Marshal(obj); err == nil {
			body = append(b, '\n')
		}
	}
	if id := chi.URLParam(r, "id"); id != "" {
		route := chi.RouteContext(r.Context()).RoutePattern()
		err := s.Incidents.RecordReplay(r.Context(), ports.RecordReplay{
			IncidentID: domain.IncidentID(id), IdempotencyKey: key, Operation: r.Method + " " + route,
			IsAction: strings.HasSuffix(route, "/actions"), Actor: actorFrom(r.Context()),
		})
		if err != nil {
			s.Log.Warn("could not record replay", "err", err, "incident", id)
		}
	}
	ct := rec.ContentType
	if ct == "" {
		ct = "application/json; charset=utf-8"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Idempotent-Replayed", "true")
	w.Header().Set("Idempotent-Original-Status", strconv.Itoa(rec.StatusCode))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

type captureWriter struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
}

func (c *captureWriter) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureWriter) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	c.buf.Write(b)
	return c.ResponseWriter.Write(b)
}
