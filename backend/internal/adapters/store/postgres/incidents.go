package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

const incidentCols = `id, seq, title, service, route, severity, status, source, scenario_id, summary,
	escalation_reason, review_reason, labels, reopen_count, version, detected_at, updated_at`

func scanIncident(row pgx.Row) (domain.Incident, error) {
	var inc domain.Incident
	var labels []byte
	err := row.Scan(&inc.ID, &inc.Seq, &inc.Title, &inc.Service, &inc.Route, &inc.Severity, &inc.Status, &inc.Source,
		&inc.ScenarioID, &inc.Summary, &inc.EscalationReason, &inc.ReviewReason, &labels, &inc.ReopenCount,
		&inc.Version, &inc.DetectedAt, &inc.UpdatedAt)
	if err != nil {
		return inc, err
	}
	if len(labels) > 2 {
		_ = json.Unmarshal(labels, &inc.Labels)
	}
	inc.DetectedAt, inc.UpdatedAt = inc.DetectedAt.UTC(), inc.UpdatedAt.UTC()
	return inc, nil
}

func labelsJSON(l map[string]string) string {
	if len(l) == 0 {
		return "{}"
	}
	b, _ := json.Marshal(l)
	return string(b)
}

// ---- reads (outside a transaction) ----

// GetIncident returns one incident or NOT_FOUND.
func (s *Store) GetIncident(ctx context.Context, id domain.IncidentID) (domain.Incident, error) {
	inc, err := scanIncident(s.pool.QueryRow(ctx, "SELECT "+incidentCols+" FROM incidents WHERE id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return inc, domain.ErrNotFound("incident", string(id))
	}
	return inc, classify(err)
}

// ListIncidents returns incidents newest first, with keyset pagination on seq.
func (s *Store) ListIncidents(ctx context.Context, f ports.IncidentFilter) (ports.IncidentPage, error) {
	where, args := []string{"TRUE"}, []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.Status != "" {
		add("status = $%d", string(f.Status))
	}
	if f.Severity != "" {
		add("severity = $%d", string(f.Severity))
	}
	if f.Service != "" {
		add("service = $%d", f.Service)
	}
	if f.Cursor > 0 {
		add("seq < $%d", f.Cursor)
	}
	switch {
	case f.Drill != "":
		add("labels->>'drill' = $%d", f.Drill)
	case !f.IncludeDrill:
		where = append(where, "NOT (labels ? 'drill')")
	}
	args = append(args, f.Limit+1)
	q := fmt.Sprintf("SELECT %s FROM incidents WHERE %s ORDER BY seq DESC LIMIT $%d", incidentCols, strings.Join(where, " AND "), len(args))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return ports.IncidentPage{}, classify(err)
	}
	defer rows.Close()
	page := ports.IncidentPage{Items: []domain.Incident{}}
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return page, err
		}
		page.Items = append(page.Items, inc)
	}
	if err := rows.Err(); err != nil {
		return page, classify(err)
	}
	if len(page.Items) > f.Limit {
		page.Items = page.Items[:f.Limit]
		page.NextCursor = page.Items[f.Limit-1].Seq
	}
	return page, nil
}

const historyCols = `id, event_type, entity_type, entity_id, COALESCE(incident_id, ''), actor_id, actor_name, actor_role,
	occurred_at, note, before, after, data, request_id, instance`

// History returns events in write order for an incident or an entity.
func (s *Store) History(ctx context.Context, f ports.HistoryFilter) ([]domain.HistoryEvent, error) {
	q, arg := "SELECT "+historyCols+" FROM history_events WHERE incident_id = $1 ORDER BY id LIMIT $2", any(string(f.IncidentID))
	if f.IncidentID == "" {
		q, arg = "SELECT "+historyCols+" FROM history_events WHERE entity_id = $1 ORDER BY id LIMIT $2", f.EntityID
	}
	rows, err := s.pool.Query(ctx, q, arg, f.Limit)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	out := []domain.HistoryEvent{}
	for rows.Next() {
		var ev domain.HistoryEvent
		var before, after, data []byte
		if err := rows.Scan(&ev.ID, &ev.Type, &ev.EntityType, &ev.EntityID, &ev.IncidentID, &ev.Actor.ID, &ev.Actor.Name,
			&ev.Actor.Role, &ev.At, &ev.Note, &before, &after, &data, &ev.RequestID, &ev.Instance); err != nil {
			return nil, err
		}
		ev.At = ev.At.UTC()
		ev.Before, ev.After, ev.Data = fromJSON(before), fromJSON(after), fromJSON(data)
		out = append(out, ev)
	}
	return out, classify(rows.Err())
}

// Verifications returns an incident's verifications, oldest first.
func (s *Store) Verifications(ctx context.Context, id domain.IncidentID) ([]domain.Verification, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, incident_id, recovered, cause_removed, symptom_resolved, reason, sli_after,
		recorded_by, recorded_name, recorded_role, recorded_at FROM verifications WHERE incident_id = $1 ORDER BY id`, id)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	out := []domain.Verification{}
	for rows.Next() {
		v, err := scanVerification(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, classify(rows.Err())
}

// Closures returns an incident's closures, oldest first (reopened ones included).
func (s *Store) Closures(ctx context.Context, id domain.IncidentID) ([]domain.Closure, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+closureCols+` FROM closures WHERE incident_id = $1 ORDER BY id`, id)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	out := []domain.Closure{}
	for rows.Next() {
		c, err := scanClosure(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, classify(rows.Err())
}

func scanVerification(row pgx.Row) (domain.Verification, error) {
	var v domain.Verification
	err := row.Scan(&v.ID, &v.IncidentID, &v.Recovered, &v.CauseRemoved, &v.SymptomResolved, &v.Reason, &v.SLIAfter,
		&v.RecordedBy.ID, &v.RecordedBy.Name, &v.RecordedBy.Role, &v.RecordedAt)
	v.RecordedAt = v.RecordedAt.UTC()
	return v, err
}

const closureCols = `id, incident_id, closed_by, closed_name, closed_role, recovery_note, budget_consumed_failures,
	budget_consumed_percent, closed_at, reopened_at, reopen_reason`

func scanClosure(row pgx.Row) (domain.Closure, error) {
	var c domain.Closure
	err := row.Scan(&c.ID, &c.IncidentID, &c.ClosedBy.ID, &c.ClosedBy.Name, &c.ClosedBy.Role, &c.RecoveryNote,
		&c.BudgetConsumedFailures, &c.BudgetConsumedPercent, &c.ClosedAt, &c.ReopenedAt, &c.ReopenReason)
	c.ClosedAt = c.ClosedAt.UTC()
	return c, err
}

// ---- writes (inside WithinTx) ----

func (t *txn) NextIncidentSeq(ctx context.Context) (int64, error) {
	var seq int64
	err := t.tx.QueryRow(ctx, "SELECT nextval('incident_seq')").Scan(&seq)
	return seq, err
}

func (t *txn) InsertIncident(ctx context.Context, inc domain.Incident) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO incidents (`+incidentCols+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		inc.ID, inc.Seq, inc.Title, inc.Service, inc.Route, inc.Severity, inc.Status, inc.Source, inc.ScenarioID,
		inc.Summary, inc.EscalationReason, inc.ReviewReason, labelsJSON(inc.Labels), inc.ReopenCount, inc.Version,
		inc.DetectedAt, inc.UpdatedAt)
	return err
}

func (t *txn) LockIncident(ctx context.Context, id domain.IncidentID) (domain.Incident, error) {
	inc, err := scanIncident(t.tx.QueryRow(ctx, "SELECT "+incidentCols+" FROM incidents WHERE id = $1 FOR UPDATE", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return inc, domain.ErrNotFound("incident", string(id))
	}
	return inc, err
}

func (t *txn) UpdateIncident(ctx context.Context, inc domain.Incident, expectedVersion int) error {
	tag, err := t.tx.Exec(ctx, `UPDATE incidents SET title=$2, service=$3, route=$4, severity=$5, status=$6,
		summary=$7, escalation_reason=$8, review_reason=$9, labels=$10, reopen_count=$11, version=$12, updated_at=$13
		WHERE id=$1 AND version=$14`,
		inc.ID, inc.Title, inc.Service, inc.Route, inc.Severity, inc.Status, inc.Summary, inc.EscalationReason,
		inc.ReviewReason, labelsJSON(inc.Labels), inc.ReopenCount, inc.Version, inc.UpdatedAt, expectedVersion)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	cur, err := t.LockIncident(ctx, inc.ID)
	if err != nil {
		return err
	}
	return domain.ErrConcurrentUpdate(string(inc.ID), cur.Status, cur.Version)
}

func (t *txn) AppendHistory(ctx context.Context, ev domain.HistoryEvent) (int64, error) {
	var incident any
	if ev.IncidentID != "" {
		incident = string(ev.IncidentID)
	}
	var id int64
	err := t.tx.QueryRow(ctx, `INSERT INTO history_events (event_type, entity_type, entity_id, incident_id, actor_id,
		actor_name, actor_role, occurred_at, note, before, after, data, request_id, instance)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING id`,
		ev.Type, ev.EntityType, ev.EntityID, incident, ev.Actor.ID, ev.Actor.Name, ev.Actor.Role, ev.At, ev.Note,
		toJSON(ev.Before), toJSON(ev.After), toJSON(ev.Data), ev.RequestID, ev.Instance).Scan(&id)
	return id, err
}

func (t *txn) InsertVerification(ctx context.Context, v domain.Verification) (int64, error) {
	var id int64
	err := t.tx.QueryRow(ctx, `INSERT INTO verifications (incident_id, recovered, cause_removed, symptom_resolved,
		reason, sli_after, recorded_by, recorded_name, recorded_role, recorded_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
		v.IncidentID, v.Recovered, v.CauseRemoved, v.SymptomResolved, v.Reason, v.SLIAfter,
		v.RecordedBy.ID, v.RecordedBy.Name, v.RecordedBy.Role, v.RecordedAt).Scan(&id)
	return id, err
}

func (t *txn) LatestVerification(ctx context.Context, id domain.IncidentID) (*domain.Verification, error) {
	v, err := scanVerification(t.tx.QueryRow(ctx, `SELECT id, incident_id, recovered, cause_removed, symptom_resolved,
		reason, sli_after, recorded_by, recorded_name, recorded_role, recorded_at
		FROM verifications WHERE incident_id = $1 ORDER BY id DESC LIMIT 1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (t *txn) InsertClosure(ctx context.Context, c domain.Closure) (int64, error) {
	var id int64
	err := t.tx.QueryRow(ctx, `INSERT INTO closures (incident_id, closed_by, closed_name, closed_role, recovery_note,
		budget_consumed_failures, budget_consumed_percent, closed_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`,
		c.IncidentID, c.ClosedBy.ID, c.ClosedBy.Name, c.ClosedBy.Role, c.RecoveryNote,
		c.BudgetConsumedFailures, c.BudgetConsumedPercent, c.ClosedAt).Scan(&id)
	return id, err
}

func (t *txn) OpenClosure(ctx context.Context, id domain.IncidentID) (*domain.Closure, error) {
	c, err := scanClosure(t.tx.QueryRow(ctx, `SELECT `+closureCols+` FROM closures
		WHERE incident_id = $1 AND reopened_at IS NULL ORDER BY id DESC LIMIT 1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (t *txn) MarkClosureReopened(ctx context.Context, closureID int64, at time.Time, reason string) error {
	_, err := t.tx.Exec(ctx, "UPDATE closures SET reopened_at = $2, reopen_reason = $3 WHERE id = $1", closureID, at, reason)
	return err
}

// Enqueue writes an outbox row and notifies listening workers. The NOTIFY is
// delivered only when the transaction commits, so workers never see uncommitted work.
func (t *txn) Enqueue(ctx context.Context, msg domain.OutboxMessage) error {
	if _, err := t.tx.Exec(ctx, "INSERT INTO outbox (topic, msg_key, payload) VALUES ($1, $2, $3)",
		msg.Topic, msg.Key, string(msg.Payload)); err != nil {
		return err
	}
	_, err := t.tx.Exec(ctx, "SELECT pg_notify($1, $2)", OutboxChannel, msg.Topic)
	return err
}
