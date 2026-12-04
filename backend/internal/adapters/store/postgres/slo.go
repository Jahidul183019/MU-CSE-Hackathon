package postgres

// SLO configuration store (owner M2): implements detect.ConfigStore.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"chabagan/internal/core/detect"
	"chabagan/internal/core/domain"
)

// SLOStore persists versioned SLO configurations.
type SLOStore struct{ pool *pgxpool.Pool }

// NewSLOStore returns a store on the shared pool.
func NewSLOStore(pool *pgxpool.Pool) *SLOStore { return &SLOStore{pool: pool} }

// Get implements detect.ConfigStore.
func (s *SLOStore) Get(ctx context.Context, service string) (detect.SloConfig, bool, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, "SELECT config FROM slo_configs WHERE service = $1", service).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return detect.SloConfig{}, false, nil
	}
	if err != nil {
		return detect.SloConfig{}, false, fmt.Errorf("slo get: %w", err)
	}
	var cfg detect.SloConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return detect.SloConfig{}, false, fmt.Errorf("slo decode: %w", err)
	}
	return cfg, true, nil
}

// Put implements detect.ConfigStore with an optimistic version check. A service that
// has no stored row yet is on the default (version 1), so expected must be 1 for it.
func (s *SLOStore) Put(ctx context.Context, cfg detect.SloConfig, expected int) (detect.SloConfig, error) {
	cfg.Version = expected + 1
	cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return cfg, err
	}
	ct, err := s.pool.Exec(ctx, `UPDATE slo_configs SET config = $2, version = $3, updated_by = $4, updated_at = now()
		WHERE service = $1 AND version = $5`, cfg.Service, raw, cfg.Version, cfg.UpdatedBy, expected)
	if err != nil {
		return cfg, fmt.Errorf("slo update: %w", err)
	}
	if ct.RowsAffected() == 1 {
		return cfg, nil
	}
	if expected == 1 { // first edit of the default
		ct, err = s.pool.Exec(ctx, `INSERT INTO slo_configs (service, config, version, updated_by)
			VALUES ($1, $2, $3, $4) ON CONFLICT (service) DO NOTHING`, cfg.Service, raw, cfg.Version, cfg.UpdatedBy)
		if err != nil {
			return cfg, fmt.Errorf("slo insert: %w", err)
		}
		if ct.RowsAffected() == 1 {
			return cfg, nil
		}
	}
	current, _, _ := s.Get(ctx, cfg.Service)
	return cfg, &domain.Error{Code: domain.CodeConcurrentUpdate,
		Message: fmt.Sprintf("the SLO for %s changed since you loaded it", cfg.Service),
		Detail:  "reload and apply your edit again",
		Context: map[string]any{"expected_version": expected, "current_version": current.Version}}
}
