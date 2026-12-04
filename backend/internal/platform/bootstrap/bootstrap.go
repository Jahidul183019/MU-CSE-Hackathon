// Package bootstrap is the shared part of every composition root (api, worker, seed):
// load and validate config, build the logger and metrics, connect to Postgres, run
// migrations under the advisory lock, and construct the core services.
package bootstrap

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"chabagan/internal/adapters/clock"
	"chabagan/internal/adapters/store/postgres"
	"chabagan/internal/core/incident"
	"chabagan/internal/core/ports"
	"chabagan/internal/platform/config"
	"chabagan/internal/platform/obs"
	"chabagan/migrations"
)

// App holds the process-wide dependencies.
type App struct {
	Role      string // api | worker | seed
	Cfg       config.Config
	Log       *slog.Logger
	Metrics   *obs.Metrics
	Pool      *pgxpool.Pool
	Store     *postgres.Store
	Clock     ports.Clock
	Incidents *incident.Service
}

// Options adjust startup.
type Options struct {
	MaxConns    func(config.Config) int32
	ResetSchema bool // demo reset: drop everything before migrating
}

// Start builds the App. The caller must call Close.
func Start(ctx context.Context, role string, opt Options) (*App, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	log := obs.NewLogger(cfg.LogLevel, cfg.ServiceName, cfg.Instance).With("role", role)
	if cfg.InsecureDefaultSecret {
		log.Warn("AUTH_TOKEN_SECRET is not set: using the insecure development secret; set it in .env for anything shared")
	}
	maxConns := cfg.Database.MaxConnsAPI
	if opt.MaxConns != nil {
		maxConns = opt.MaxConns(cfg)
	}
	pool, err := postgres.Open(ctx, postgres.PoolConfig{
		URL: cfg.DatabaseURL, MaxConns: maxConns,
		StatementTimeout: cfg.Database.StatementTimeout, ConnectTimeout: cfg.Database.ConnectTimeout,
	}, log)
	if err != nil {
		return nil, err
	}
	if opt.ResetSchema {
		log.Warn("demo reset: dropping every table")
		if err := postgres.ResetSchema(ctx, pool); err != nil {
			pool.Close()
			return nil, fmt.Errorf("reset schema: %w", err)
		}
	}
	if err := postgres.Migrate(ctx, pool, migrations.FS, log); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	store := postgres.New(pool)
	clk := clock.System{}
	log.Info("started", "config", cfg.SourceFile, "version", cfg.Version, "max_conns", maxConns)
	return &App{
		Role: role, Cfg: cfg, Log: log, Metrics: obs.NewMetrics(cfg.Instance), Pool: pool, Store: store,
		Clock: clk, Incidents: incident.NewService(store, clk),
	}, nil
}

// Close releases the database pool.
func (a *App) Close() { a.Pool.Close() }
