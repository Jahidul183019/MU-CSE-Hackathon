// Package swap lets an operator switch the Reasoning port to another adapter by
// configuration only (statement §19 "swap live"): the choice is stored in the shared
// settings table, so every API instance follows it within the cache TTL, and the same
// incident can be re-run on the new adapter.
package swap

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// SettingKey is where the active adapter is stored.
const SettingKey = "adapter.reasoning"

// KV is the shared settings store.
type KV interface {
	GetSetting(ctx context.Context, key string) ([]byte, bool, error)
	PutSetting(ctx context.Context, key string, value []byte, by string) error
}

// Switch is a ports.Reasoning that delegates to the selected adapter.
type Switch struct {
	kv       KV
	options  map[string]ports.Reasoning
	fallback string
	ttl      time.Duration

	mu      sync.Mutex
	current string
	readAt  time.Time
}

// New returns a switch. def is used until an operator picks another adapter.
func New(kv KV, options map[string]ports.Reasoning, def string) *Switch {
	return &Switch{kv: kv, options: options, fallback: def, current: def, ttl: 0} // read on every call: a swap reaches every instance at once
}

type choice struct {
	Adapter string `json:"adapter"`
}

// Active returns the selected adapter's name.
func (s *Switch) Active(ctx context.Context) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.readAt) < s.ttl {
		return s.current
	}
	s.readAt = time.Now()
	if raw, ok, err := s.kv.GetSetting(ctx, SettingKey); err == nil && ok {
		var c choice
		if json.Unmarshal(raw, &c) == nil && s.options[c.Adapter] != nil {
			s.current = c.Adapter
			return s.current
		}
	}
	s.current = s.fallback
	return s.current
}

// Options lists the adapters an operator may choose.
func (s *Switch) Options() []string {
	out := make([]string, 0, len(s.options))
	for k := range s.options {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Set selects an adapter.
func (s *Switch) Set(ctx context.Context, name, by string) error {
	if s.options[name] == nil {
		return domain.ErrValidation("adapter", "unknown adapter "+name)
	}
	raw, _ := json.Marshal(choice{Adapter: name})
	if err := s.kv.PutSetting(ctx, SettingKey, raw, by); err != nil {
		return err
	}
	s.mu.Lock()
	s.current, s.readAt = name, time.Now()
	s.mu.Unlock()
	return nil
}

// Name implements ports.Reasoning.
func (s *Switch) Name() string { return "swap" }

// Reason delegates to the active adapter.
func (s *Switch) Reason(ctx context.Context, req domain.ReasoningRequest) (domain.ReasoningResult, error) {
	r := s.options[s.Active(ctx)]
	if r == nil {
		return domain.ReasoningResult{}, errors.New("no reasoning adapter selected")
	}
	return r.Reason(ctx, req)
}
