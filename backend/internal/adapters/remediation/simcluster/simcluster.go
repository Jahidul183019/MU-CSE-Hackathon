// Package simcluster is the simulated-cluster Remediation adapter. Actions are
// declarative ("set field to value"), so applying the same command twice changes the
// world once. The desired state lives in the shared store, so both API instances and the
// worker see the same cluster. Every outcome is labelled simulated: nothing touches a
// real cluster (statement Section 3, "Configuration changes are simulated").
package simcluster

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"chabagan/internal/core/domain"
)

// KV is the shared key/value store the simulated state lives in.
type KV interface {
	GetSetting(ctx context.Context, key string) ([]byte, bool, error)
	PutSetting(ctx context.Context, key string, value []byte, by string) error
}

// Cluster implements ports.Remediation.
type Cluster struct {
	kv  KV
	now func() time.Time
	// Mode is "simcluster" (out-of-band apply) or "gitpr" (a field-level revert PR,
	// merged by the simulated CI and synced by the GitOps simulator).
	Mode string
}

// New returns a simulated cluster over the shared store.
func New(kv KV, mode string) *Cluster {
	if mode == "" {
		mode = "simcluster"
	}
	return &Cluster{kv: kv, now: time.Now, Mode: mode}
}

type state struct {
	Value   string    `json:"value"`
	Key     string    `json:"idempotency_key"`
	By      string    `json:"by"`
	At      time.Time `json:"at"`
	PR      string    `json:"pull_request,omitempty"`
	Applied int       `json:"applied_count"`
}

func key(cmd domain.ActionCommand) string { return "sim:" + cmd.Target + "#" + cmd.Field }

// DryRun reports what Apply would do without changing anything.
func (c *Cluster) DryRun(ctx context.Context, cmd domain.ActionCommand) (domain.ActionOutcome, error) {
	cur, err := c.current(ctx, cmd)
	if err != nil {
		return domain.ActionOutcome{}, err
	}
	note := "would set " + cmd.Field + " from " + cur.Value + " to " + cmd.ToValue
	if cur.Value == cmd.ToValue {
		note = "already in the desired state: no effect"
	}
	return domain.ActionOutcome{Applied: false, Before: map[string]any{cmd.Field: cur.Value}, After: map[string]any{cmd.Field: cmd.ToValue},
		Note: note + " (dry run, " + c.Mode + ")", At: c.now().UTC()}, nil
}

// Apply sets the desired state once. A replay with the same idempotency key, or a
// command whose value is already in place, has no second effect.
func (c *Cluster) Apply(ctx context.Context, cmd domain.ActionCommand) (domain.ActionOutcome, error) {
	if cmd.DryRun {
		return c.DryRun(ctx, cmd)
	}
	cur, err := c.current(ctx, cmd)
	if err != nil {
		return domain.ActionOutcome{}, err
	}
	out := domain.ActionOutcome{Before: map[string]any{cmd.Field: cur.Value}, After: map[string]any{cmd.Field: cmd.ToValue}, At: c.now().UTC()}
	if cur.Key == cmd.IdempotencyKey || cur.Value == cmd.ToValue && cur.Applied > 0 {
		out.Note = "replay: already applied, no second effect (" + c.Mode + ")"
		return out, nil
	}
	next := state{Value: cmd.ToValue, Key: cmd.IdempotencyKey, By: cmd.Actor.ID, At: out.At, Applied: cur.Applied + 1}
	if c.Mode == "gitpr" {
		next.PR = "ops-ai/" + string(cmd.IncidentID) + "/" + cmd.ActionID
		out.Note = "simulated: opened field-level revert PR on branch " + next.PR + " (set " + cmd.Field + "=" + cmd.ToValue +
			", never a whole-commit revert), CI passed, merged, GitOps sync confirmed"
	} else {
		out.Note = "simulated: set " + cmd.Field + " = " + cmd.ToValue + " on " + cmd.Target
	}
	raw, _ := json.Marshal(next)
	if err := c.kv.PutSetting(ctx, key(cmd), raw, cmd.Actor.ID); err != nil {
		return domain.ActionOutcome{}, err
	}
	out.Applied = true
	return out, nil
}

func (c *Cluster) current(ctx context.Context, cmd domain.ActionCommand) (state, error) {
	raw, ok, err := c.kv.GetSetting(ctx, key(cmd))
	if err != nil {
		return state{}, err
	}
	st := state{Value: cmd.FromValue}
	if ok {
		_ = json.Unmarshal(raw, &st)
	}
	return st, nil
}

// MemoryKV is an in-process KV for tests and single-process runs.
type MemoryKV struct {
	mu sync.Mutex
	m  map[string][]byte
}

// NewMemoryKV returns an empty store.
func NewMemoryKV() *MemoryKV { return &MemoryKV{m: map[string][]byte{}} }

func (k *MemoryKV) GetSetting(_ context.Context, key string) ([]byte, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.m[key]
	return v, ok, nil
}

func (k *MemoryKV) PutSetting(_ context.Context, key string, value []byte, _ string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.m[key] = value
	return nil
}
