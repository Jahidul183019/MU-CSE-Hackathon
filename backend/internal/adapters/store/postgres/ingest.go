package postgres

// Live telemetry ingest store (owner M2): implements ports.TelemetryIngest.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"chabagan/internal/core/domain"
)

// IngestStore keeps pushed datasets and batches in the shared store, so either API
// instance can analyse what the other received.
type IngestStore struct{ pool *pgxpool.Pool }

// NewIngestStore returns a store on the shared pool.
func NewIngestStore(pool *pgxpool.Pool) *IngestStore { return &IngestStore{pool: pool} }

const datasetCols = `id, title, service, start_at, step_seconds, created_by, created_at, version`

func scanDataset(row pgx.Row) (domain.IngestDataset, error) {
	var d domain.IngestDataset
	err := row.Scan(&d.ID, &d.Title, &d.Service, &d.Start, &d.StepSeconds, &d.CreatedBy, &d.CreatedAt, &d.Version)
	return d, err
}

func (s *IngestStore) CreateDataset(ctx context.Context, d domain.IngestDataset) (domain.IngestDataset, error) {
	row := s.pool.QueryRow(ctx, `INSERT INTO ingest_datasets (id, title, service, start_at, step_seconds, created_by)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (id) DO UPDATE SET id = EXCLUDED.id
		RETURNING `+datasetCols, d.ID, d.Title, d.Service, d.Start, d.StepSeconds, d.CreatedBy)
	out, err := scanDataset(row)
	if err != nil {
		return out, fmt.Errorf("ingest dataset: %w", err)
	}
	return out, nil
}

func (s *IngestStore) Dataset(ctx context.Context, id string) (domain.IngestDataset, bool, error) {
	d, err := scanDataset(s.pool.QueryRow(ctx, `SELECT `+datasetCols+` FROM ingest_datasets WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return d, false, nil
	}
	if err != nil {
		return d, false, fmt.Errorf("ingest dataset: %w", err)
	}
	return d, true, nil
}

func (s *IngestStore) Datasets(ctx context.Context) ([]domain.IngestDataset, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+datasetCols+` FROM ingest_datasets ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("ingest datasets: %w", err)
	}
	defer rows.Close()
	var out []domain.IngestDataset
	for rows.Next() {
		d, err := scanDataset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *IngestStore) AppendBatch(ctx context.Context, b domain.IngestBatch) (bool, error) {
	counts, _ := json.Marshal(b.Counts)
	var key any
	if b.IdempotencyKey != "" {
		key = b.IdempotencyKey
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	ct, err := tx.Exec(ctx, `INSERT INTO ingest_batches (dataset_id, kind, body, counts, actor, idempotency_key)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, b.Dataset, b.Kind, []byte(b.Body), counts, b.Actor, key)
	if err != nil {
		return false, fmt.Errorf("ingest batch: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE ingest_datasets SET version = version + 1 WHERE id = $1`, b.Dataset); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (s *IngestStore) Batches(ctx context.Context, dataset string) ([]domain.IngestBatch, error) {
	rows, err := s.pool.Query(ctx, `SELECT seq, kind, body, counts, actor, COALESCE(idempotency_key,''), received_at
		FROM ingest_batches WHERE dataset_id = $1 ORDER BY seq`, dataset)
	if err != nil {
		return nil, fmt.Errorf("ingest batches: %w", err)
	}
	defer rows.Close()
	var out []domain.IngestBatch
	for rows.Next() {
		b := domain.IngestBatch{Dataset: dataset}
		var body, counts []byte
		if err := rows.Scan(&b.Seq, &b.Kind, &body, &counts, &b.Actor, &b.IdempotencyKey, &b.ReceivedAt); err != nil {
			return nil, err
		}
		b.Body = body
		_ = json.Unmarshal(counts, &b.Counts)
		out = append(out, b)
	}
	return out, rows.Err()
}
