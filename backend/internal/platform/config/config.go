// Package config loads config/platform.yaml and overlays environment variables.
// Every threshold lives in config, not in code. Secrets (DATABASE_URL, AUTH_TOKEN_SECRET,
// LLM keys) come only from the environment. The file is validated at startup, and a
// bad value stops the process with a clear message.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"chabagan/internal/core/domain"
)

// Config is the platform configuration shared by api and worker.
type Config struct {
	ServiceName string         `yaml:"service_name"`
	HTTP        HTTPConfig     `yaml:"http"`
	Database    DatabaseConfig `yaml:"database"`
	RateLimit   RateLimit      `yaml:"rate_limit"`
	Idempotency IdemConfig     `yaml:"idempotency"`
	Worker      WorkerConfig   `yaml:"worker"`
	Auth        AuthConfig     `yaml:"auth"`

	// From the environment only.
	Instance    string `yaml:"-"`
	Version     string `yaml:"-"`
	DatabaseURL string `yaml:"-"`
	TokenSecret string `yaml:"-"`
	LogLevel    string `yaml:"-"`
	SourceFile  string `yaml:"-"`
	// InsecureDefaultSecret is true when the dev token secret is in use (logged loudly).
	InsecureDefaultSecret bool `yaml:"-"`
}

// HTTPConfig configures the API server.
type HTTPConfig struct {
	Addr              string        `yaml:"addr"`
	ReadHeaderTimeout time.Duration `yaml:"read_header_timeout"`
	WriteTimeout      time.Duration `yaml:"write_timeout"`
	HandlerTimeout    time.Duration `yaml:"handler_timeout"`
	ShutdownGrace     time.Duration `yaml:"shutdown_grace"`
	MaxBodyBytes      int64         `yaml:"max_body_bytes"`
}

// DatabaseConfig sizes pools and timeouts.
type DatabaseConfig struct {
	MaxConnsAPI      int32         `yaml:"max_conns_api"`
	MaxConnsWorker   int32         `yaml:"max_conns_worker"`
	StatementTimeout time.Duration `yaml:"statement_timeout"`
	ConnectTimeout   time.Duration `yaml:"connect_timeout"`
}

// RateLimit bounds mutating requests per user (nginx limits per IP in front).
type RateLimit struct {
	MutatingPerSecond float64 `yaml:"mutating_per_second"`
	Burst             int     `yaml:"burst"`
}

// IdemConfig tunes the idempotency-key edge.
type IdemConfig struct {
	InProgressWait time.Duration `yaml:"in_progress_wait"`
	StaleAfter     time.Duration `yaml:"stale_after"`
	Keep           time.Duration `yaml:"keep"`
}

// WorkerConfig tunes the outbox worker and scheduler.
type WorkerConfig struct {
	MetricsAddr    string        `yaml:"metrics_addr"`
	BatchSize      int           `yaml:"batch_size"`
	Lease          time.Duration `yaml:"lease"`
	MaxAttempts    int           `yaml:"max_attempts"`
	PollInterval   time.Duration `yaml:"poll_interval"`
	HeartbeatEvery time.Duration `yaml:"heartbeat_every"`
	LeaderLease    time.Duration `yaml:"leader_lease"`
	OutboxKeep     time.Duration `yaml:"outbox_keep"`
	// ApprovalTimeout escalates an incident whose approval request waited longer (R15:
	// "an approval request that times out escalates; it never auto-approves"). 0 disables.
	ApprovalTimeout time.Duration `yaml:"approval_timeout"`
}

// AuthConfig lists seeded demo users. There is no production identity system (statement Section 5).
type AuthConfig struct {
	TokenTTL time.Duration `yaml:"token_ttl"`
	Users    []DemoUser    `yaml:"users"`
}

// DemoUser is one seeded account for the role switcher.
type DemoUser struct {
	ID   string      `yaml:"id" json:"id"`
	Name string      `yaml:"name" json:"name"`
	Role domain.Role `yaml:"role" json:"role"`
}

// DevTokenSecret is used only when AUTH_TOKEN_SECRET is unset. Startup logs a warning.
const DevTokenSecret = "dev-only-insecure-secret-change-me" //nolint:gosec // G101: public dev fallback by design; startup warns

// Load reads the config file and the environment. File resolution order: $CONFIG_FILE, then
// config/platform.yaml, then config/platform.example.yaml (the committed placeholder).
func Load() (Config, error) {
	cfg := defaults()
	path, err := resolveFile()
	if err != nil {
		return cfg, err
	}
	raw, err := os.ReadFile(filepath.Clean(path)) //nolint:gosec // G304: the operator chooses the config path
	if err != nil {
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true) // a typo in a key is an error, not a silent default
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.SourceFile = path

	cfg.Instance = env("INSTANCE_ID", hostname())
	cfg.Version = env("APP_VERSION", "dev")
	cfg.DatabaseURL = os.Getenv("DATABASE_URL")
	cfg.LogLevel = env("LOG_LEVEL", "info")
	if v := os.Getenv("HTTP_ADDR"); v != "" {
		cfg.HTTP.Addr = v
	}
	if v := os.Getenv("WORKER_METRICS_ADDR"); v != "" {
		cfg.Worker.MetricsAddr = v
	}
	if v := os.Getenv("APPROVAL_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return cfg, fmt.Errorf("APPROVAL_TIMEOUT must be a duration such as 10m: %w", err)
		}
		cfg.Worker.ApprovalTimeout = d
	}
	// Connection budgets per process. Hosted poolers cap clients (Supabase's free
	// session pooler allows 15 in total), so each host can shrink the pool by env.
	if err := envInt32("DB_MAX_CONNS_API", &cfg.Database.MaxConnsAPI); err != nil {
		return cfg, err
	}
	if err := envInt32("DB_MAX_CONNS_WORKER", &cfg.Database.MaxConnsWorker); err != nil {
		return cfg, err
	}
	cfg.TokenSecret = os.Getenv("AUTH_TOKEN_SECRET")
	if cfg.TokenSecret == "" {
		cfg.TokenSecret, cfg.InsecureDefaultSecret = DevTokenSecret, true
	}
	return cfg, cfg.validate()
}

func (c Config) validate() error {
	var errs []error
	check := func(ok bool, msg string) {
		if !ok {
			errs = append(errs, errors.New(msg))
		}
	}
	check(c.DatabaseURL != "", "DATABASE_URL is required (see .env.example)")
	check(strings.HasPrefix(c.DatabaseURL, "postgres://") || strings.HasPrefix(c.DatabaseURL, "postgresql://") || c.DatabaseURL == "",
		"DATABASE_URL must be a postgres:// URL")
	check(len(c.TokenSecret) >= 16, "AUTH_TOKEN_SECRET must be at least 16 characters")
	check(c.HTTP.Addr != "", "http.addr is required")
	check(c.HTTP.MaxBodyBytes > 0, "http.max_body_bytes must be > 0")
	check(c.RateLimit.MutatingPerSecond > 0 && c.RateLimit.Burst > 0, "rate_limit values must be > 0")
	check(c.Worker.BatchSize > 0 && c.Worker.MaxAttempts > 0, "worker.batch_size and worker.max_attempts must be > 0")
	check(c.Worker.Lease > 0 && c.Worker.LeaderLease > 0, "worker leases must be > 0")
	check(c.Worker.ApprovalTimeout >= 0, "worker.approval_timeout must be >= 0 (0 disables the timeout)")
	check(c.Auth.TokenTTL > 0, "auth.token_ttl must be > 0")
	check(len(c.Auth.Users) > 0, "auth.users must list at least one demo user")
	seen := map[string]bool{}
	for _, u := range c.Auth.Users {
		check(u.ID != "" && !seen[u.ID], fmt.Sprintf("auth.users: id %q is empty or duplicated", u.ID))
		seen[u.ID] = true
		switch u.Role {
		case domain.RoleSRE, domain.RolePlatformEngineer, domain.RoleServiceOwner, domain.RoleEngManager, domain.RoleAgent:
		default:
			errs = append(errs, fmt.Errorf("auth.users: %s has unknown role %q", u.ID, u.Role))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return nil
}

func defaults() Config {
	return Config{
		ServiceName: "cha-bagan-ops-ai",
		HTTP: HTTPConfig{Addr: ":8001", ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 35 * time.Second,
			HandlerTimeout: 30 * time.Second, ShutdownGrace: 10 * time.Second, MaxBodyBytes: 2 << 20},
		Database:    DatabaseConfig{MaxConnsAPI: 10, MaxConnsWorker: 8, StatementTimeout: 5 * time.Second, ConnectTimeout: 60 * time.Second},
		RateLimit:   RateLimit{MutatingPerSecond: 5, Burst: 10},
		Idempotency: IdemConfig{InProgressWait: 3 * time.Second, StaleAfter: time.Minute, Keep: 24 * time.Hour},
		Worker: WorkerConfig{MetricsAddr: ":9101", BatchSize: 10, Lease: 30 * time.Second, MaxAttempts: 8,
			PollInterval: 2 * time.Second, HeartbeatEvery: 5 * time.Second, LeaderLease: 15 * time.Second, OutboxKeep: time.Hour, ApprovalTimeout: 10 * time.Minute},
		Auth: AuthConfig{TokenTTL: 12 * time.Hour},
	}
}

func resolveFile() (string, error) {
	if p := filepath.Clean(os.Getenv("CONFIG_FILE")); p != "." {
		if _, err := os.Stat(p); err == nil { //nolint:gosec // G703: operator-supplied path, read-only
			return p, nil
		}
		example := strings.TrimSuffix(p, filepath.Ext(p)) + ".example" + filepath.Ext(p)
		if _, err := os.Stat(example); err == nil { //nolint:gosec // G703: derived from the operator-supplied path
			return example, nil
		}
		return "", fmt.Errorf("CONFIG_FILE %s not found (nor %s)", p, example)
	}
	for _, p := range []string{"config/platform.yaml", "config/platform.example.yaml", "../config/platform.yaml", "../config/platform.example.yaml"} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no config file: set CONFIG_FILE or create config/platform.yaml from config/platform.example.yaml")
}

// envInt32 overrides *dst with a positive integer from the environment, if set.
func envInt32(k string, dst *int32) error {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return nil
	}
	n, err := strconv.ParseInt(v, 10, 32)
	if err != nil || n < 1 {
		return fmt.Errorf("%s must be a positive integer, got %q", k, v)
	}
	*dst = int32(n)
	return nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "unknown"
	}
	return h
}
