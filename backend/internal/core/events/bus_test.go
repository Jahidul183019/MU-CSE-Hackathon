package events

import (
	"context"
	"errors"
	"testing"

	"chabagan/internal/core/domain"
)

func TestDispatchMatchesExactPrefixAndWildcard(t *testing.T) {
	b := NewBus()
	var got []string
	record := func(name string) Handler {
		return func(context.Context, domain.OutboxMessage) error { got = append(got, name); return nil }
	}
	b.Subscribe("incident.escalated", "exact", record("exact"))
	b.Subscribe("incident.*", "prefix", record("prefix"))
	b.Subscribe("*", "all", record("all"))
	b.Subscribe("plan.*", "other", record("other"))

	if err := b.Dispatch(context.Background(), domain.OutboxMessage{Topic: "incident.escalated"}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != "exact" || got[1] != "prefix" || got[2] != "all" {
		t.Fatalf("got %v", got)
	}
}

func TestDispatchReportsFailingHandlerByName(t *testing.T) {
	b := NewBus()
	b.Subscribe("*", "notifier", func(context.Context, domain.OutboxMessage) error { return errors.New("smtp down") })
	err := b.Dispatch(context.Background(), domain.OutboxMessage{Topic: "incident.detected"})
	if err == nil || err.Error() != "notifier: smtp down" {
		t.Fatalf("got %v", err)
	}
}
