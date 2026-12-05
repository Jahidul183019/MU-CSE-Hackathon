// Package gemini implements the reasoning port on the Gemini API (generateContent) with a
// pool of keys and a fallback chain of models (see pool.go). It asks the same question as the
// Claude adapter: the same versioned prompt, the same untrusted-data wrapping, and the same
// JSON Schema for the answer.
package gemini

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"chabagan/internal/adapters/reasoning/claude"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
)

const (
	APIBaseURL = "https://generativelanguage.googleapis.com"
	// DefaultModels is the fallback chain, fastest first. Measured 2026-12-04: 3.5 Flash-Lite
	// answered in ~2.5 s with the right failure mode; the others are backups for "high demand".
	DefaultModels    = "gemini-3.5-flash-lite,gemini-3.5-flash,gemini-flash-lite-latest"
	minOutputTokens  = 8192
	maxErrorBodySize = 4 << 10
)

// Config is read from the environment in cmd/api/wire_agent.go.
type Config struct {
	BaseURL    string
	Keys       []string      // GEMINI_API_KEYS (comma separated) plus GEMINI_API_KEY; never logged
	Models     []string      // GEMINI_MODELS, fallback order
	Hedge      time.Duration // GEMINI_HEDGE_MS: start the next model if the current one has not answered
	Timeout    time.Duration // per key/model call
	MinAttempt time.Duration // do not start a call with less time than this left
	CacheTTL   time.Duration
	CacheMax   int
}

func (c *Config) defaults() {
	if c.Timeout <= 0 {
		c.Timeout = 12 * time.Second
	}
	if c.Hedge <= 0 {
		c.Hedge = 4 * time.Second
	}
	if c.MinAttempt <= 0 {
		c.MinAttempt = 1500 * time.Millisecond
	}
	if c.CacheTTL <= 0 {
		c.CacheTTL = 30 * time.Minute
	}
	if c.CacheMax <= 0 {
		c.CacheMax = 512
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
}

// ParseList splits a comma- or whitespace-separated setting into unique, non-empty entries.
func ParseList(values ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range values {
		for _, item := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' || r == '\r' }) {
			if item != "" && !seen[item] && !strings.HasPrefix(item, "CHANGE_ME") {
				seen[item] = true
				out = append(out, item)
			}
		}
	}
	return out
}

// Client implements ports.Reasoning.
type Client struct {
	cfg    Config
	hc     *http.Client
	log    *slog.Logger
	system string
	schema json.RawMessage
	pool   *pool

	mu    sync.Mutex
	cache map[string]cacheEntry
	stats Stats
	wins  map[string]int64 // answers per model
}

type cacheEntry struct {
	output  json.RawMessage
	expires time.Time
}

// Stats is reported by /api/ai/status (never a key).
type Stats struct {
	Calls         int64     `json:"calls"`
	CacheHits     int64     `json:"cache_hits"`
	Failures      int64     `json:"failures"`
	KeyFailovers  int64     `json:"key_failovers"` // failed key/model tries that another key or model then covered
	LastLatencyMS int64     `json:"last_latency_ms"`
	LastModel     string    `json:"last_model,omitempty"`
	LastError     string    `json:"last_error,omitempty"`
	LastSuccessAt time.Time `json:"last_success_at,omitzero"`
	TokensUsed    int64     `json:"tokens_used"`
}

// New builds the client. It does not call the network; call Warm for that.
func New(cfg Config, log *slog.Logger) (*Client, error) {
	cfg.defaults()
	if len(cfg.Keys) == 0 || len(cfg.Models) == 0 {
		return nil, errors.New("gemini: at least one key and one model are required")
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || !allowedEndpoint(u) {
		return nil, errors.New("gemini: expected the Gemini API endpoint or a local test endpoint")
	}
	system, err := claude.SystemPrompt(domain.TaskLogFailureMode)
	if err != nil {
		return nil, fmt.Errorf("gemini: prompt: %w", err)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConns, tr.MaxIdleConnsPerHost = 32, 32
	tr.IdleConnTimeout = 5 * time.Minute
	tr.ForceAttemptHTTP2 = true
	tr.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = 5 * time.Second
	return &Client{
		cfg:    cfg,
		hc:     &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		log:    log,
		system: system,
		schema: agent.FailureModeSchema(),
		pool:   newPool(cfg.Keys),
		cache:  map[string]cacheEntry{},
		wins:   map[string]int64{},
	}, nil
}

// Name implements ports.Reasoning.
func (c *Client) Name() string { return "gemini" }

// Model is the first model of the chain.
func (c *Client) Model() string { return c.cfg.Models[0] }

// Keys is how many keys are in the pool.
func (c *Client) Keys() int { return len(c.cfg.Keys) }

// Warm opens the TLS connection and checks every key with a model lookup (no tokens). Keys
// that are rejected are rested, so the first real call does not waste time on them.
func (c *Client) Warm(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i, key := range c.cfg.Keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := c.lookup(ctx, key, c.cfg.Models[0])
			if err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
				return
			}
			if classifyFailure(err) == kindKey {
				c.pool.rest(fmt.Sprintf("key:%d", i), restFor(kindKey, err.Error()))
			}
			c.log.Warn("gemini key check failed", "key", i, "reason", shortReason(err))
		}()
	}
	wg.Wait()
	c.log.Info("gemini keys checked", "usable", ok, "of", len(c.cfg.Keys), "model", c.cfg.Models[0])
	if ok == 0 {
		return errors.New("gemini warm-up: no key could reach " + c.cfg.Models[0])
	}
	return nil
}

func (c *Client) lookup(ctx context.Context, key, model string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/v1beta/models/"+url.PathEscape(model), nil)
	if err != nil {
		return err
	}
	req.Header.Set("x-goog-api-key", key)
	resp, err := c.hc.Do(req)
	if err != nil {
		return &callError{Message: "network error", Timeout: errors.Is(err, context.DeadlineExceeded)}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return errorFrom(resp)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// Reason implements ports.Reasoning.
func (c *Client) Reason(ctx context.Context, req domain.ReasoningRequest) (domain.ReasoningResult, error) {
	res := domain.ReasoningResult{Adapter: "gemini", Model: c.cfg.Models[0]}
	if req.Task != domain.TaskLogFailureMode {
		return res, unavailable("unsupported_task", "task "+string(req.Task)+" is not supported by this adapter", 0)
	}
	start := time.Now()
	key := c.cacheKey(req)
	if req.RepairHint == "" {
		if out, ok := c.cached(key); ok {
			res.Output, res.Cached, res.Latency = out, true, time.Since(start)
			return res, nil
		}
	}
	body, err := json.Marshal(map[string]any{
		"systemInstruction": map[string]any{"parts": []map[string]string{{"text": c.system}}},
		"contents":          []map[string]any{{"role": "user", "parts": []map[string]string{{"text": claude.UserText(req)}}}},
		"generationConfig": map[string]any{
			// Structured output: the answer is constrained to the failure-mode JSON Schema.
			"responseMimeType":   "application/json",
			"responseJsonSchema": c.schema,
			"maxOutputTokens":    max(req.MaxTokens, minOutputTokens),
		},
	})
	if err != nil {
		return res, unavailable("bad_request", "could not encode the request", 0)
	}
	out, err := c.pool.hedged(ctx, c.cfg.Models, c.cfg.Hedge, c.cfg.MinAttempt, c.cfg.Timeout,
		func(ctx context.Context, k, model string) (answer, error) { return c.generate(ctx, k, model, body) })
	res.Latency = time.Since(start)
	for _, a := range out.Attempts {
		c.log.Info("gemini try failed", "model", a.Model, "key", a.Key, "reason", firstWords(a.Error))
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return res, unavailable("canceled", "the call was cancelled because another adapter answered first", 0)
		}
		de := toDomain(err, ctx)
		c.failed(de)
		c.log.Warn("llm call failed", "adapter", "gemini", "task", req.Task, "ms", res.Latency.Milliseconds(),
			"reason", de.Context["reason"], "tries", len(out.Attempts))
		return res, de
	}
	res.Output, res.TokensUsed, res.Model = json.RawMessage(bytes.TrimSpace(out.Output)), out.Tokens, out.Model
	c.succeeded(key, res.Output, res.Latency, out, req.RepairHint == "")
	c.log.Info("llm call", "adapter", "gemini", "model", out.Model, "key", out.KeyIndex, "task", req.Task,
		"ms", res.Latency.Milliseconds(), "tokens", out.Tokens, "failovers", len(out.Attempts), "repair", req.RepairHint != "")
	return res, nil
}

type genResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text    string `json:"text"`
				Thought bool   `json:"thought"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	UsageMetadata struct {
		TotalTokenCount int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
}

func (c *Client) generate(ctx context.Context, key, model string, body []byte) (answer, error) {
	endpoint := c.cfg.BaseURL + "/v1beta/models/" + url.PathEscape(model) + ":generateContent"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return answer{}, &callError{Message: "bad request"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", key) // a header, so the key is never part of a logged URL
	resp, err := c.hc.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return answer{}, &callError{Message: "timed out", Timeout: true}
		}
		return answer{}, &callError{Status: http.StatusBadGateway, Message: "UNAVAILABLE: network error"}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return answer{}, errorFrom(resp)
	}
	var g genResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&g); err != nil {
		if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			return answer{}, &callError{Message: "timed out", Timeout: true}
		}
		return answer{}, &callError{Message: "the response was not JSON", BadOutput: true}
	}
	tokens := g.UsageMetadata.TotalTokenCount
	if g.PromptFeedback.BlockReason != "" || len(g.Candidates) == 0 {
		return answer{Tokens: tokens}, &callError{Message: "Gemini returned no candidate", BadOutput: true}
	}
	cand := g.Candidates[0]
	if cand.FinishReason == "MAX_TOKENS" {
		return answer{Tokens: tokens}, &callError{Message: "Gemini ran out of output tokens", BadOutput: true}
	}
	for _, p := range cand.Content.Parts {
		if !p.Thought && strings.TrimSpace(p.Text) != "" {
			return answer{Output: []byte(p.Text), Tokens: tokens}, nil
		}
	}
	return answer{Tokens: tokens}, &callError{Message: "Gemini returned no text (" + cand.FinishReason + ")", BadOutput: true}
}

// errorFrom keeps the provider's status, message and retry hints (which never contain the key).
func errorFrom(resp *http.Response) *callError {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodySize))
	var e struct {
		Error struct {
			Message string          `json:"message"`
			Status  string          `json:"status"`
			Details json.RawMessage `json:"details"`
		} `json:"error"`
	}
	msg := http.StatusText(resp.StatusCode)
	if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
		msg = strings.TrimSpace(e.Error.Status + ": " + e.Error.Message + " " + string(e.Error.Details))
	}
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		if n, err := strconv.Atoi(ra); err == nil {
			msg += fmt.Sprintf(" retry in %ds", n)
		}
	}
	return &callError{Status: resp.StatusCode, Message: msg}
}

func toDomain(err error, ctx context.Context) *domain.Error {
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		return unavailable("timeout", "Gemini did not answer within the time budget", 0)
	}
	var ex *errExhausted
	if errors.As(err, &ex) {
		e := unavailable("pool_exhausted", "every Gemini key and model failed or is resting", 0)
		e.Context["tries"] = len(ex.Attempts)
		if n := len(ex.Attempts); n > 0 {
			e.Context["last"] = firstWords(ex.Attempts[n-1].Error)
		}
		return e
	}
	var ce *callError
	if errors.As(err, &ce) {
		if ce.Status != 0 {
			return unavailable("http_"+strconv.Itoa(ce.Status), "Gemini rejected the request", ce.Status)
		}
		return unavailable("bad_output", ce.Message, 0)
	}
	return unavailable("error", "Gemini call failed", 0)
}

// firstWords keeps the status and the start of a provider message for logs.
func firstWords(s string) string {
	if len(s) > 120 {
		return s[:120] + "..."
	}
	return s
}

func shortReason(err error) string {
	var ce *callError
	if errors.As(err, &ce) {
		if ce.Status != 0 {
			return "HTTP " + strconv.Itoa(ce.Status)
		}
		return ce.Message
	}
	return "error"
}

func unavailable(reason, msg string, status int) *domain.Error {
	ctx := map[string]any{"reason": reason, "adapter": "gemini"}
	if status != 0 {
		ctx["status"] = status
	}
	return &domain.Error{Code: domain.CodeAIUnavailable, Message: msg,
		Detail: "the next fallback answers instead; the input is preserved", Context: ctx}
}

// ---- cache and stats ----

func (c *Client) cacheKey(req domain.ReasoningRequest) string {
	h := sha256.Sum256([]byte("gemini\x00" + strings.Join(c.cfg.Models, ",") + "\x00" + claude.PromptVersion + "\x00" + agent.RequestKey(req)))
	return hex.EncodeToString(h[:])
}

func (c *Client) cached(key string) (json.RawMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.cache[key]
	if !ok || time.Now().After(e.expires) {
		return nil, false
	}
	c.stats.CacheHits++
	return e.output, true
}

func (c *Client) failed(e *domain.Error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats.Calls++
	c.stats.Failures++
	c.stats.LastError, _ = e.Context["reason"].(string)
}

func (c *Client) succeeded(key string, out json.RawMessage, lat time.Duration, r result, store bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats.Calls++
	c.stats.KeyFailovers += int64(len(r.Attempts))
	c.stats.LastLatencyMS = lat.Milliseconds()
	c.stats.LastModel = r.Model
	c.stats.LastSuccessAt = time.Now().UTC()
	c.stats.LastError = ""
	c.stats.TokensUsed += int64(r.Tokens)
	c.wins[r.Model]++
	if !store {
		return
	}
	if len(c.cache) >= c.cfg.CacheMax {
		now := time.Now()
		for k, e := range c.cache {
			if now.After(e.expires) {
				delete(c.cache, k)
			}
		}
		for k := range c.cache {
			if len(c.cache) < c.cfg.CacheMax {
				break
			}
			delete(c.cache, k)
		}
	}
	c.cache[key] = cacheEntry{output: out, expires: time.Now().Add(c.cfg.CacheTTL)}
}

// Status is safe to show anywhere: key count and indexes of resting keys, never a key.
func (c *Client) Status() map[string]any {
	c.pool.mu.Lock()
	now := c.pool.now()
	resting := []string{}
	for id, until := range c.pool.resting {
		if until.After(now) {
			resting = append(resting, fmt.Sprintf("%s for %s", id, until.Sub(now).Round(time.Second)))
		}
	}
	c.pool.mu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	wins := map[string]int64{}
	for k, v := range c.wins {
		wins[k] = v
	}
	return map[string]any{
		"adapter": "gemini", "model": c.cfg.Models[0], "models": c.cfg.Models, "keys": len(c.cfg.Keys),
		"resting": resting, "hedge_ms": c.cfg.Hedge.Milliseconds(), "timeout_ms": c.cfg.Timeout.Milliseconds(),
		"prompt_version": claude.PromptVersion, "cache_entries": len(c.cache), "answers_by_model": wins, "stats": c.stats,
	}
}

// allowedEndpoint accepts the real API host over TLS, or a local test server.
func allowedEndpoint(u *url.URL) bool {
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	return (u.Scheme == "https" && u.Host == "generativelanguage.googleapis.com") || (u.Scheme == "http" && local)
}
