package httpapi

// R11: the field-level revert PR, run as a Saga with compensations. The handler only
// gathers inputs; core/saga builds the PR and runs the steps against the GitHost port.

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"chabagan/internal/core/advanced"
	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
	"chabagan/internal/core/saga"
)

type revertRequest struct {
	// Merge asks the saga to merge after CI. Only a role with approval rights may; for
	// anyone else the saga stops at an open, green PR awaiting human review.
	Merge *bool `json:"merge,omitempty"`
	// FailAt fails one step once, to show the compensations (simulation only).
	FailAt string `json:"fail_at,omitempty"`
	// IncidentID records the saga in that incident's history when given.
	IncidentID string `json:"incident_id,omitempty"`
}

var revertFailSteps = map[string]bool{"": true, "create_branch": true, "commit": true, "open_pr": true, "ci": true,
	"merge": true, "sync": true, "close_pr": true, "delete_branch": true, "revert_merge": true}

func (s *server) revertPR(w http.ResponseWriter, r *http.Request) {
	if !s.advancedReady(w, r) {
		return
	}
	actor := actorFrom(r.Context())
	if err := domain.Authorize(actor, domain.PermPlanPropose); err != nil {
		s.fail(w, r, err)
		return
	}
	var req revertRequest
	if r.ContentLength != 0 {
		if err := decode(r, &req); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if !revertFailSteps[req.FailAt] {
		s.fail(w, r, domain.ErrValidation("fail_at", "one of create_branch, commit, open_pr, ci, merge, sync, close_pr, delete_branch, revert_merge"))
		return
	}
	if s.Advanced.Git == nil {
		s.fail(w, r, &domain.Error{Code: domain.CodeStoreUnavailable, Message: "no Git host is wired", Detail: "the gitpr adapter is set in cmd/api/wire_advanced.go"})
		return
	}
	id := chi.URLParam(r, "id")
	a, err := s.analysis(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// A revert undoes a cause. Without an attributed cause there is nothing to revert,
	// and in a metastable state the cause is already gone: say why instead.
	if a.Verdict != advanced.VerdictAttributed || len(a.Candidates) == 0 {
		detail := "attribute the cause first"
		if a.Recommendation != nil {
			detail = a.Recommendation.Verdict + ": " + a.Recommendation.Action
		}
		s.fail(w, r, &domain.Error{Code: domain.CodeNotRevertible, Message: "verdict is " + a.Verdict + ": no attributed change to revert",
			Detail: detail, Context: map[string]any{"verdict": a.Verdict, "summary": a.Summary}})
		return
	}
	top := a.Candidates[0]
	sc, _, _ := s.scenario(r, id)
	var change domain.ChangeEvent
	for _, c := range sc.Changes {
		if c.ID == top.ChangeID {
			change = c
		}
	}
	ref := strings.TrimPrefix(id, "variant:")
	if req.IncidentID != "" {
		ref = req.IncidentID
	}
	pr, err := saga.BuildRevertPR(change, ref)
	if err != nil {
		s.fail(w, r, &domain.Error{Code: domain.CodeNotRevertible, Message: err.Error(),
			Detail: "revert " + top.Object + " at its own source (" + top.Source + ")", Context: map[string]any{"change_id": top.ChangeID, "source": top.Source}})
		return
	}
	merge := actor.Can(domain.PermApprove)
	if req.Merge != nil {
		merge = *req.Merge && actor.Can(domain.PermApprove)
	}
	host := s.Advanced.Git
	if req.FailAt != "" && s.Advanced.FailingGit != nil {
		host = s.Advanced.FailingGit(req.FailAt)
	}
	steps, state := saga.RevertSteps(host, pr, saga.Options{Merge: merge, SyncTimeout: 30 * time.Second})
	res := saga.Run(r.Context(), steps, nil)
	if res.Status == saga.Compensated || res.Status == saga.CompensationFailed {
		// A platform action was reverted by compensation: the R13 self-heal revert alert's source.
		if s.alerts != nil {
			s.alerts.RecordRevert(time.Now())
		}
		if s.Metrics != nil && s.Metrics.SelfHealReverts != nil {
			s.Metrics.SelfHealReverts.Inc()
		}
	}
	out := map[string]any{"scenario": id, "pull_request": pr, "state": state, "saga": res, "merge_allowed": merge,
		"label": "simulated Git host: nothing is pushed to a real repository"}

	if req.IncidentID != "" && s.Incidents != nil {
		ev := domain.EventActionExecuted
		if res.Status == saga.Compensated || res.Status == saga.CompensationFailed {
			ev = domain.EventActionRefused
		}
		if _, err := s.Incidents.RecordDecision(r.Context(), ports.RecordDecision{IncidentID: domain.IncidentID(req.IncidentID), Event: ev,
			Entity: domain.EntityAction, EntityID: "revert-pr:" + pr.Branch, Actor: actor,
			Note:   "R11 field-level revert saga " + res.Status + ": " + pr.Title,
			Before: map[string]any{pr.Field: pr.BadValue}, After: map[string]any{pr.Field: pr.GoodValue},
			Data: map[string]any{"pull_request": pr, "state": state, "saga": res}}); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	status := http.StatusCreated
	switch res.Status {
	case saga.Compensated:
		status = http.StatusConflict
	case saga.CompensationFailed:
		status = http.StatusBadGateway
	}
	writeJSON(w, status, out)
}
