// Package events is the Observer for domain events (mandatory pattern). The worker
// reads outbox messages and dispatches them here. Subscribers (notifier, UI
// projections, the agent trigger, the verifier) react without any stage calling
// another directly.
//
// Delivery is at least once. A handler that fails makes the whole message retry,
// so every handler must be idempotent (effectively once).
package events

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"chabagan/internal/core/domain"
)

// Handler reacts to one message.
type Handler func(ctx context.Context, msg domain.OutboxMessage) error

type subscription struct {
	pattern string // exact topic, prefix ending in ".*", or "*"
	name    string
	handle  Handler
}

// Bus routes messages to subscribers by topic.
type Bus struct {
	mu   sync.RWMutex
	subs []subscription
}

// NewBus returns an empty bus.
func NewBus() *Bus { return &Bus{} }

// Subscribe registers a named handler for a topic pattern, e.g. "incident.escalated",
// "incident.*" or "*". Names appear in logs and errors.
func (b *Bus) Subscribe(pattern, name string, h Handler) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subs = append(b.subs, subscription{pattern: pattern, name: name, handle: h})
}

// Dispatch delivers msg to every matching subscriber and returns their joined errors.
func (b *Bus) Dispatch(ctx context.Context, msg domain.OutboxMessage) error {
	b.mu.RLock()
	subs := append([]subscription(nil), b.subs...)
	b.mu.RUnlock()
	var errs []error
	for _, s := range subs {
		if !matches(s.pattern, msg.Topic) {
			continue
		}
		if err := s.handle(ctx, msg); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.name, err))
		}
	}
	return errors.Join(errs...)
}

// Subscribers lists "pattern -> name" pairs (for startup logs).
func (b *Bus) Subscribers() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]string, len(b.subs))
	for i, s := range b.subs {
		out[i] = s.pattern + " -> " + s.name
	}
	return out
}

func matches(pattern, topic string) bool {
	switch {
	case pattern == "*":
		return true
	case strings.HasSuffix(pattern, ".*"):
		return strings.HasPrefix(topic, strings.TrimSuffix(pattern, "*"))
	default:
		return pattern == topic
	}
}
