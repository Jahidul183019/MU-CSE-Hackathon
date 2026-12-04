// Package recorded replays real model answers captured by scripts/ai_eval.py --record.
// With DEMO_MODE=true (venue Wi-Fi down) the demo still shows genuine AI output for the
// demo inputs, labelled adapter=recorded. Unknown inputs fall through to the rules.
// Owner M3.
package recorded

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
)

// File is the on-disk format (config/ai-recordings.json).
type File struct {
	Version    int                  `json:"version"`
	Note       string               `json:"note,omitempty"`
	Recordings map[string]Recording `json:"recordings"` // key: input_digest
}

// Recording is one captured, guard-validated model answer.
type Recording struct {
	Case       string          `json:"case,omitempty"`
	Model      string          `json:"model"`
	RecordedAt time.Time       `json:"recorded_at"`
	LatencyMS  int64           `json:"latency_ms"`
	Output     json.RawMessage `json:"output"`
}

// Adapter implements ports.Reasoning.
type Adapter struct{ recs map[string]Recording }

// Load reads the recordings file. A missing file is an empty set, not an error.
func Load(path string) (*Adapter, error) {
	a := &Adapter{recs: map[string]Recording{}}
	raw, err := os.ReadFile(filepath.Clean(path)) //nolint:gosec // G304: operator-chosen path
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return nil, fmt.Errorf("recorded: %w", err)
	}
	var f File
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("recorded: parse %s: %w", path, err)
	}
	if f.Recordings != nil {
		a.recs = f.Recordings
	}
	return a, nil
}

// Len is the number of recorded answers.
func (a *Adapter) Len() int { return len(a.recs) }

// Name implements ports.Reasoning.
func (a *Adapter) Name() string { return "recorded" }

// Reason implements ports.Reasoning.
func (a *Adapter) Reason(_ context.Context, req domain.ReasoningRequest) (domain.ReasoningResult, error) {
	res := domain.ReasoningResult{Adapter: "recorded"}
	rec, ok := a.recs[agent.RequestKey(req)]
	if !ok {
		return res, agent.ErrNoRecording
	}
	res.Output, res.Model, res.Cached = rec.Output, rec.Model+" (recorded "+rec.RecordedAt.Format(time.RFC3339)+")", true
	return res, nil
}
