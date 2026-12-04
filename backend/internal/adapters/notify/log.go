// Package notify implements the Notification port. The log notifier writes a
// structured "page" line. A chat or e-mail adapter can replace it without
// touching the core.
package notify

import (
	"context"
	"log/slog"

	"chabagan/internal/core/domain"
	"chabagan/internal/core/ports"
)

// Log is a Notification adapter that writes to the structured log.
type Log struct{ log *slog.Logger }

var _ ports.Notification = Log{}

// NewLog returns a log notifier.
func NewLog(l *slog.Logger) Log { return Log{log: l.With("component", "notifier")} }

// Notify logs the notification as a page.
func (n Log) Notify(_ context.Context, msg domain.Notification) error {
	n.log.Warn("PAGE", "incident", msg.IncidentID, "severity", msg.Severity, "audience", msg.Audience,
		"title", msg.Title, "body", msg.Body)
	return nil
}
