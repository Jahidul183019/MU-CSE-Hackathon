package gemini

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"chabagan/internal/core/domain"
)

const answerJSON = `{"failure_mode":"stale_snapshot","evidence_ids":["l1"],"evidence_strength":"strong","rationale":"r"}`

// fakeGemini answers per key and model; calls records "key|model" in order.
type fakeGemini struct {
	mu    sync.Mutex
	calls []string
	reply func(key, model string) (int, string, time.Duration)
}

func (f *fakeGemini) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("x-goog-api-key")
		if r.URL.Query().Get("key") != "" {
			t.Errorf("the key must travel in a header, not the URL")
		}
		model := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1beta/models/"), ":generateContent")
		if r.Method == http.MethodPost {
			var body map[string]any
			b, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(b, &body); err != nil {
				t.Errorf("request is not JSON: %v", err)
			}
			gc, _ := body["generationConfig"].(map[string]any)
			if gc["responseMimeType"] != "application/json" || gc["responseJsonSchema"] == nil {
				t.Errorf("structured output not requested: %v", gc)
			}
			if !strings.Contains(string(b), "untrusted_data") {
				t.Errorf("inputs are not wrapped as untrusted data")
			}
		}
		f.mu.Lock()
		f.calls = append(f.calls, key+"|"+model)
		f.mu.Unlock()
		status, body, delay := f.reply(key, model)
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func ok(text string) string {
	b, _ := json.Marshal(map[string]any{
		"candidates":    []any{map[string]any{"content": map[string]any{"parts": []any{map[string]any{"text": text}}}, "finishReason": "STOP"}},
		"usageMetadata": map[string]any{"totalTokenCount": 42},
	})
	return string(b)
}

func apiErr(code int, status, msg string) string {
	b, _ := json.Marshal(map[string]any{"error": map[string]any{"code": code, "status": status, "message": msg}})
	return string(b)
}

func newClient(t *testing.T, f *fakeGemini, keys, models []string, hedge time.Duration) *Client {
	t.Helper()
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL, Keys: keys, Models: models, Hedge: hedge, Timeout: 2 * time.Second,
		MinAttempt: 50 * time.Millisecond}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func req() domain.ReasoningRequest {
	return domain.ReasoningRequest{Task: domain.TaskLogFailureMode, Inputs: []domain.UntrustedText{{SourceID: "l1", Text: "x"}}}
}

func TestKeyFailureMovesToNextKeySameModel(t *testing.T) {
	f := &fakeGemini{reply: func(key, model string) (int, string, time.Duration) {
		if key == "k1" {
			return 429, apiErr(429, "RESOURCE_EXHAUSTED", "Quota exceeded. Please retry in 41s."), 0
		}
		return 200, ok(answerJSON), 0
	}}
	c := newClient(t, f, []string{"k1", "k2"}, []string{"m1", "m2"}, time.Second)
	res, err := c.Reason(context.Background(), req())
	if err != nil || res.Adapter != "gemini" || res.Model != "m1" || string(res.Output) != answerJSON || res.TokensUsed != 42 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if strings.Join(f.calls, ",") != "k1|m1,k2|m1" {
		t.Fatalf("calls %v", f.calls)
	}
	// k1 rests for m1 for the provider's 41 s, so the next call starts with k2.
	f.calls = nil
	r2 := req()
	r2.RepairHint = "skip the cache"
	if _, err := c.Reason(context.Background(), r2); err != nil {
		t.Fatal(err)
	}
	if f.calls[0] != "k2|m1" {
		t.Fatalf("rested key tried first: %v", f.calls)
	}
}

func TestModelFailureMovesToNextModel(t *testing.T) {
	f := &fakeGemini{reply: func(key, model string) (int, string, time.Duration) {
		if model == "m1" {
			return 503, apiErr(503, "UNAVAILABLE", "This model is currently experiencing high demand."), 0
		}
		return 200, ok(answerJSON), 0
	}}
	c := newClient(t, f, []string{"k1", "k2", "k3"}, []string{"m1", "m2"}, 5*time.Second)
	res, err := c.Reason(context.Background(), req())
	if err != nil || res.Model != "m2" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	// A busy model is not retried with every key: one try, then the next model at once.
	if len(f.calls) != 2 || !strings.HasSuffix(f.calls[0], "|m1") || !strings.HasSuffix(f.calls[1], "|m2") {
		t.Fatalf("calls %v", f.calls)
	}
	if st := c.Status(); len(st["resting"].([]string)) != 1 {
		t.Fatalf("m1 should be resting: %v", st["resting"])
	}
}

func TestSlowModelIsHedged(t *testing.T) {
	f := &fakeGemini{reply: func(key, model string) (int, string, time.Duration) {
		if model == "m1" {
			return 200, ok(answerJSON), 3 * time.Second
		}
		return 200, ok(answerJSON), 0
	}}
	c := newClient(t, f, []string{"k1"}, []string{"m1", "m2"}, 100*time.Millisecond)
	start := time.Now()
	res, err := c.Reason(context.Background(), req())
	if err != nil || res.Model != "m2" || time.Since(start) > time.Second {
		t.Fatalf("res=%+v err=%v took=%s", res, err, time.Since(start))
	}
}

func TestBadRequestIsNotRetried(t *testing.T) {
	f := &fakeGemini{reply: func(string, string) (int, string, time.Duration) {
		return 400, apiErr(400, "INVALID_ARGUMENT", "Invalid JSON payload"), 0
	}}
	c := newClient(t, f, []string{"k1", "k2"}, []string{"m1", "m2"}, time.Second)
	_, err := c.Reason(context.Background(), req())
	de, _ := domain.AsError(err)
	if de == nil || de.Context["reason"] != "http_400" || len(f.calls) != 1 {
		t.Fatalf("err=%v calls=%v", err, f.calls)
	}
}

func TestEverythingDownIsExhausted(t *testing.T) {
	f := &fakeGemini{reply: func(string, string) (int, string, time.Duration) {
		return 429, apiErr(429, "RESOURCE_EXHAUSTED", "quota exceeded per day"), 0
	}}
	c := newClient(t, f, []string{"k1", "k2"}, []string{"m1"}, time.Second)
	_, err := c.Reason(context.Background(), req())
	de, _ := domain.AsError(err)
	if de == nil || de.Context["reason"] != "pool_exhausted" || len(f.calls) != 2 {
		t.Fatalf("err=%v calls=%v", err, f.calls)
	}
	st, _ := json.Marshal(c.Status())
	if strings.Contains(string(st), "k1") || strings.Contains(string(st), "k2") {
		t.Fatalf("status leaks a key: %s", st)
	}
}

func TestCacheAndCancel(t *testing.T) {
	f := &fakeGemini{reply: func(string, string) (int, string, time.Duration) { return 200, ok(answerJSON), 0 }}
	c := newClient(t, f, []string{"k1"}, []string{"m1"}, time.Second)
	if _, err := c.Reason(context.Background(), req()); err != nil {
		t.Fatal(err)
	}
	res, err := c.Reason(context.Background(), req())
	if err != nil || !res.Cached || len(f.calls) != 1 {
		t.Fatalf("cache miss: %+v %v", res, err)
	}

	slow := &fakeGemini{reply: func(string, string) (int, string, time.Duration) { return 200, ok(answerJSON), 3 * time.Second }}
	c2 := newClient(t, slow, []string{"k1"}, []string{"m1"}, time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	_, err = c2.Reason(ctx, req())
	de, _ := domain.AsError(err)
	if de == nil || de.Context["reason"] != "canceled" || c2.Status()["stats"].(Stats).Failures != 0 {
		t.Fatalf("a cancelled call is not a failure: %v", err)
	}
	if len(c2.Status()["resting"].([]string)) != 0 {
		t.Fatalf("a cancelled call must not rest anything")
	}
}

func TestRetryAfterAndRest(t *testing.T) {
	cases := map[string]time.Duration{
		"Please retry in 16h19m39s": 16*time.Hour + 19*time.Minute + 39*time.Second,
		`"retryDelay": "41s"`:       41 * time.Second,
		"Please retry in 1.5s":      1500 * time.Millisecond,
		"nothing here":              0,
		"Please retry in 99h":       24 * time.Hour,
	}
	for in, want := range cases {
		if got := retryAfter(in); got != want {
			t.Errorf("retryAfter(%q)=%s want %s", in, got, want)
		}
	}
	if restFor(kindKey, "API key not valid") != 6*time.Hour || restFor(kindKey, "limit per day") != 30*time.Minute ||
		restFor(kindKey, "quota") != time.Minute || restFor(kindModel, "x") != 2*time.Minute {
		t.Error("rest times differ from the CivicTrust pool")
	}
	if ParseList("a, b,,a", " c\nb", "CHANGE_ME") == nil || strings.Join(ParseList("a, b,,a", " c\nb", "CHANGE_ME"), ",") != "a,b,c" {
		t.Errorf("ParseList: %v", ParseList("a, b,,a", " c\nb"))
	}
}
