package recorded

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"chabagan/internal/core/agent"
)

func TestReplaysARecordingAndMissesTheRest(t *testing.T) {
	recs := []agent.LogRecord{{ID: "LOG-A1", Service: "payments-api", ResponseFlags: "UO", Message: "reset reason: overflow"}}
	key := agent.RequestKey(agent.BuildLogRequest("", recs))
	f := File{Version: 1, Recordings: map[string]Recording{key: {Model: "claude-haiku-4-5-20251001", RecordedAt: time.Now(),
		Output: json.RawMessage(`{"failure_mode":"pool_overflow"}`)}}}
	path := filepath.Join(t.TempDir(), "rec.json")
	raw, _ := json.Marshal(f)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Load(path)
	if err != nil || a.Len() != 1 {
		t.Fatalf("load: %v len=%d", err, a.Len())
	}
	res, err := a.Reason(context.Background(), agent.BuildLogRequest("INC-0001", recs))
	if err != nil || !res.Cached || res.Adapter != "recorded" || string(res.Output) != `{"failure_mode":"pool_overflow"}` {
		t.Fatalf("hit: %+v %v", res, err)
	}
	recs[0].Message = "something else"
	if _, err := a.Reason(context.Background(), agent.BuildLogRequest("", recs)); !errors.Is(err, agent.ErrNoRecording) {
		t.Fatalf("miss: %v", err)
	}
	empty, err := Load(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil || empty.Len() != 0 {
		t.Fatalf("a missing file is an empty set: %v", err)
	}
}
