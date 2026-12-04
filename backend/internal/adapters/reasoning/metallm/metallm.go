// Package metallm is the Reasoning adapter for the Meta Model API (dev.meta.ai), an
// OpenAI-compatible chat-completions endpoint. Owner M3.
//
// Latency is the design constraint (measured, see docs/AI_EVAL.md):
//   - default model muse-ember-1.0 with reasoning_effort=minimal (about 3x faster than
//     muse-spark-1.3 at default effort, same answers on the eval set);
//   - one pooled keep-alive HTTP/2 connection, warmed at startup (no TLS handshake per call);
//   - compact JSON inputs and a short versioned prompt;
//   - an in-process response cache keyed by model + prompt version + inputs;
//   - fast failure: a circuit breaker, and retries only for 429/5xx with a short back-off.
//
// The API key is read from the environment by the composition root, sent only as a
// bearer header, and never logged.
package metallm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
)

//go:embed prompts/*.md
var promptFS embed.FS

// PromptVersion is part of the cache key: a prompt change never serves stale answers.
const PromptVersion = "log_failure_mode.v2"

// Config is read from the environment in cmd/api/wire_agent.go.
type Config struct {
	BaseURL          string        // https://api.meta.ai/v1
	Model            string        // muse-ember-1.0
	APIKey           string        // LLM_API_KEY, never logged
	ReasoningEffort  string        // minimal | low | medium | high ("" = provider default)
	Timeout          time.Duration // per attempt
	MaxRetries       int           // extra attempts for 429/5xx/network errors
	CacheTTL         time.Duration
	CacheMax         int
	BreakerThreshold int           // consecutive failed calls that open the breaker
	BreakerCooldown  time.Duration // how long it stays open before one probe
}

func (c *Config) defaults() {
	if c.Timeout <= 0 {
		c.Timeout = 15 * time.Second
	}
	if c.MaxRetries < 0 {
		c.MaxRetries = 0
	}
	if c.CacheTTL <= 0 {
		c.CacheTTL = 30 * time.Minute
	}
	if c.CacheMax <= 0 {
		c.CacheMax = 512
	}
	if c.BreakerThreshold <= 0 {
		c.BreakerThreshold = 3
	}
	if c.BreakerCooldown <= 0 {
		c.BreakerCooldown = 30 * time.Second
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
}

// Client implements ports.Reasoning.
type Client struct {
	cfg    Config
	http   *http.Client
	log    *slog.Logger
	prompt map[domain.ReasoningTask]taskSpec

	mu        sync.Mutex
	cache     map[string]cacheEntry
	failures  int
	openUntil time.Time
	stats     Stats
	// modelListed is what the warm-up saw: nil before it ran, false when this key's
	// model list (from this server's address) does not include the configured model.
	modelListed *bool
}

type taskSpec struct {
	system string
	schema json.RawMessage
}

type cacheEntry struct {
	output  json.RawMessage
	expires time.Time
}

// Stats is reported by /api/ai/status and /readyz (never the key).
type Stats struct {
	Calls             int64     `json:"calls"`
	CacheHits         int64     `json:"cache_hits"`
	Failures          int64     `json:"failures"`
	LastLatencyMS     int64     `json:"last_latency_ms"`
	LastError         string    `json:"last_error,omitempty"`
	LastSuccessAt     time.Time `json:"last_success_at,omitzero"`
	TokensUsed        int64     `json:"tokens_used"`
	ConsecutiveErrors int       `json:"consecutive_errors"`
}

// New builds the client. It does not call the network; call Warm for that.
func New(cfg Config, log *slog.Logger) (*Client, error) {
	cfg.defaults()
	if cfg.BaseURL == "" || cfg.Model == "" || cfg.APIKey == "" {
		return nil, errors.New("metallm: base URL, model and API key are required")
	}
	if u, err := url.Parse(cfg.BaseURL); err != nil || u.Scheme != "https" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" {
		return nil, fmt.Errorf("metallm: LLM_BASE_URL must be an https URL, got %q", cfg.BaseURL)
	}
	system, err := promptFS.ReadFile("prompts/" + PromptVersion + ".md")
	if err != nil {
		return nil, fmt.Errorf("metallm: prompt: %w", err)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConns, tr.MaxIdleConnsPerHost = 16, 16
	tr.IdleConnTimeout = 5 * time.Minute
	tr.ForceAttemptHTTP2 = true
	tr.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = 5 * time.Second
	return &Client{
		cfg:  cfg,
		http: &http.Client{Transport: tr}, // per-attempt deadlines come from the context
		log:  log,
		prompt: map[domain.ReasoningTask]taskSpec{
			domain.TaskLogFailureMode: {system: string(system), schema: agent.FailureModeSchema()},
		},
		cache: map[string]cacheEntry{},
	}, nil
}

// Name implements ports.Reasoning.
func (c *Client) Name() string { return "metallm" }

// Model is the configured model ID.
func (c *Client) Model() string { return c.cfg.Model }

// Warm opens the pooled TLS connection ahead of the first real call (GET /models
// costs no tokens). Run it at startup in the background.
func (c *Client) Warm(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// G704: the base URL is operator config (env), validated as https in New; it never comes from a request.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/models", nil) //nolint:gosec // see above
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	var remote string
	req = withRemote(req, &remote)
	start := time.Now()
	res, err := c.http.Do(req) //nolint:gosec // G704: fixed, validated base URL (see above)
	if err != nil {
		return fmt.Errorf("metallm warm-up: %w", errors.Unwrap(err))
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("metallm warm-up: HTTP %d (check LLM_API_KEY)", res.StatusCode)
	}
	// The model list says whether this key can use the configured model from here.
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &list)
	listed := false
	for _, m := range list.Data {
		listed = listed || m.ID == c.cfg.Model
	}
	c.log.Info("llm connection warmed", "adapter", "metallm", "model", c.cfg.Model, "ms", time.Since(start).Milliseconds(),
		"model_listed", listed, "models", len(list.Data), "remote", remote)
	c.mu.Lock()
	c.modelListed = &listed
	c.mu.Unlock()
	if !listed {
		c.log.Warn("configured model is not in this key's model list from this address; recorded answers and rules will serve",
			"adapter", "metallm", "model", c.cfg.Model, "models", len(list.Data))
	}
	return nil
}

// withRemote records the address the request is sent to (which Meta front end answered).
func withRemote(req *http.Request, remote *string) *http.Request {
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		if info.Conn != nil {
			*remote = info.Conn.RemoteAddr().String()
		}
	}}
	return req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
}

// Reason implements ports.Reasoning.
func (c *Client) Reason(ctx context.Context, req domain.ReasoningRequest) (domain.ReasoningResult, error) {
	res := domain.ReasoningResult{Adapter: "metallm", Model: c.cfg.Model}
	spec, ok := c.prompt[req.Task]
	if !ok {
		return res, unavailable("unsupported_task", "task "+string(req.Task)+" is not supported by this adapter", 0)
	}
	body := c.body(spec, req)
	key := c.cacheKey(req)
	start := time.Now()

	if req.RepairHint == "" {
		if out, ok := c.cached(key); ok {
			res.Output, res.Cached, res.Latency = out, true, time.Since(start)
			return res, nil
		}
	}
	if err := c.allow(); err != nil {
		return res, err
	}

	var lastErr error
	for attempt := 0; attempt <= c.cfg.MaxRetries; attempt++ {
		if attempt > 0 {
			if reasonOf(lastErr) == "model_not_found" {
				c.http.CloseIdleConnections() // the retry opens a new connection
			}
			if !sleep(ctx, backoff(attempt, lastErr)) {
				break
			}
		}
		out, tokens, err := c.post(ctx, body)
		res.TokensUsed += tokens
		if err == nil {
			res.Output, res.Latency = out, time.Since(start)
			c.succeeded(key, out, res.Latency, tokens, req.RepairHint == "")
			c.log.Info("llm call", "adapter", "metallm", "model", c.cfg.Model, "task", req.Task, "ms", res.Latency.Milliseconds(),
				"tokens", tokens, "attempt", attempt+1, "repair", req.RepairHint != "")
			return res, nil
		}
		lastErr = err
		if !retryable(err) || ctx.Err() != nil {
			break
		}
	}
	res.Latency = time.Since(start)
	c.failed(lastErr)
	c.log.Warn("llm call failed", "adapter", "metallm", "model", c.cfg.Model, "task", req.Task,
		"ms", res.Latency.Milliseconds(), "reason", reasonOf(lastErr), "upstream_detail", detailOf(lastErr), "remote", ctxString(lastErr, "remote"))
	return res, lastErr
}

// ---- request / response ----

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model           string         `json:"model"`
	Messages        []chatMessage  `json:"messages"`
	ResponseFormat  map[string]any `json:"response_format"`
	ReasoningEffort string         `json:"reasoning_effort,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		TotalTokens int `json:"total_tokens"`
	} `json:"usage"`
}

func (c *Client) body(spec taskSpec, req domain.ReasoningRequest) []byte {
	var u strings.Builder
	u.WriteString("Classify the failure mode shown by these log records.\n")
	for _, in := range req.Inputs {
		// The closing tag is escaped so untrusted text cannot end its own block.
		text := strings.ReplaceAll(in.Text, "</untrusted_data", `<\/untrusted_data`)
		fmt.Fprintf(&u, "<untrusted_data id=%q>\n%s\n</untrusted_data>\n", in.SourceID, text)
	}
	msgs := []chatMessage{{Role: "developer", Content: spec.system}, {Role: "user", Content: u.String()}}
	if req.RepairHint != "" {
		msgs = append(msgs, chatMessage{Role: "user", Content: req.RepairHint})
	}
	raw, _ := json.Marshal(chatRequest{
		Model:    c.cfg.Model,
		Messages: msgs,
		ResponseFormat: map[string]any{"type": "json_schema",
			"json_schema": map[string]any{"name": req.Schema, "schema": spec.schema}},
		ReasoningEffort: c.cfg.ReasoningEffort,
	})
	return raw
}

func (c *Client) post(ctx context.Context, body []byte) (json.RawMessage, int, error) {
	actx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(actx, http.MethodPost, c.cfg.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, 0, unavailable("bad_request", err.Error(), 0)
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	var remote string
	req = withRemote(req, &remote)
	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, 0, unavailable("timeout", "the model did not answer within "+c.cfg.Timeout.String(), 0)
		}
		return nil, 0, unavailable("network", "could not reach the model API", 0)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, 0, unavailable("network", "the model response was cut off", res.StatusCode)
	}
	if res.StatusCode != http.StatusOK {
		e := classifyStatus(res, raw)
		e.Context["remote"] = remote
		return nil, 0, e
	}
	var cr chatResponse
	if err := json.Unmarshal(raw, &cr); err != nil || len(cr.Choices) == 0 {
		return nil, 0, unavailable("bad_response", "the model API answered with an unexpected shape", res.StatusCode)
	}
	ch := cr.Choices[0]
	if ch.FinishReason == "length" {
		return nil, cr.Usage.TotalTokens, unavailable("truncated", "the model ran out of output tokens", res.StatusCode)
	}
	content := strings.TrimSpace(ch.Message.Content)
	if content == "" {
		return nil, cr.Usage.TotalTokens, unavailable("empty", "the model returned no content", res.StatusCode)
	}
	// Returned raw: the output guardrail, not this adapter, decides whether it is valid.
	return json.RawMessage(content), cr.Usage.TotalTokens, nil
}

// classifyStatus turns a non-200 answer into a typed error. It keeps a short, redacted
// piece of the body (the provider's own error message) so an operator can see why.
func classifyStatus(res *http.Response, raw []byte) *domain.Error {
	var e *domain.Error
	switch {
	case res.StatusCode == http.StatusTooManyRequests:
		e = unavailable("rate_limited", "the model API is rate limiting us", res.StatusCode)
		e.Context["retry_after"] = res.Header.Get("Retry-After")
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		e = unavailable("auth", "the model API refused the key (check LLM_API_KEY)", res.StatusCode)
	case res.StatusCode >= 500:
		e = unavailable("upstream_5xx", "the model API failed", res.StatusCode)
	case res.StatusCode == http.StatusNotFound && bytes.Contains(raw, []byte("model_not_found")):
		// Seen on Railway: one pooled connection kept answering model_not_found while the
		// same key and model worked on a fresh connection. Retried once on a new connection.
		e = unavailable("model_not_found", "the model API did not find the model on this connection", res.StatusCode)
	default:
		e = unavailable("http_"+strconv.Itoa(res.StatusCode), "the model API rejected the request", res.StatusCode)
	}
	if d := upstreamDetail(raw); d != "" {
		e.Context["upstream_detail"] = d
	}
	return e
}

var keyShaped = regexp.MustCompile(`LLM_[A-Za-z0-9_\-]{8,}`)

// upstreamDetail is the first 240 characters of an error body, single-line, with
// anything shaped like an API key removed.
func upstreamDetail(raw []byte) string {
	s := strings.Join(strings.Fields(string(raw)), " ")
	s = keyShaped.ReplaceAllString(s, "[redacted]")
	if len(s) > 240 {
		s = s[:240] + "..."
	}
	return s
}

func detailOf(err error) string { return ctxString(err, "upstream_detail") }

func ctxString(err error, key string) string {
	var de *domain.Error
	if errors.As(err, &de) {
		if d, ok := de.Context[key].(string); ok {
			return d
		}
	}
	return ""
}

// ---- errors, retries, breaker, cache ----

func unavailable(reason, msg string, status int) *domain.Error {
	ctx := map[string]any{"reason": reason, "adapter": "metallm"}
	if status != 0 {
		ctx["status"] = status
	}
	return &domain.Error{Code: domain.CodeAIUnavailable, Message: msg,
		Detail: "the rules fallback answers instead; the input is preserved", Context: ctx}
}

func reasonOf(err error) string {
	if de, ok := domain.AsError(err); ok {
		if r, ok := de.Context["reason"].(string); ok {
			return r
		}
	}
	if err == nil {
		return ""
	}
	return "error"
}

func retryable(err error) bool {
	switch reasonOf(err) {
	case "rate_limited", "upstream_5xx", "network", "model_not_found":
		return true
	}
	return false // timeouts are not retried: the budget is better spent on the fallback
}

func backoff(attempt int, err error) time.Duration {
	if de, ok := domain.AsError(err); ok {
		if s, ok := de.Context["retry_after"].(string); ok {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				return min(time.Duration(n)*time.Second, 3*time.Second)
			}
		}
	}
	base := 300 * time.Millisecond << (attempt - 1)
	return base + time.Duration(rand.Int64N(int64(200*time.Millisecond))) //nolint:gosec // jitter, not security
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (c *Client) allow() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.openUntil) {
		return unavailable("breaker_open",
			fmt.Sprintf("the model API failed %d times in a row; calls resume after %s", c.failures, time.Until(c.openUntil).Round(time.Second)), 0)
	}
	return nil
}

func (c *Client) failed(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures++
	c.stats.Failures++
	c.stats.Calls++
	c.stats.LastError = reasonOf(err)
	c.stats.ConsecutiveErrors = c.failures
	if c.failures >= c.cfg.BreakerThreshold {
		c.openUntil = time.Now().Add(c.cfg.BreakerCooldown)
	}
}

func (c *Client) succeeded(key string, out json.RawMessage, lat time.Duration, tokens int, store bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures, c.openUntil = 0, time.Time{}
	c.stats.Calls++
	c.stats.LastLatencyMS = lat.Milliseconds()
	c.stats.LastSuccessAt = time.Now().UTC()
	c.stats.LastError = ""
	c.stats.TokensUsed += int64(tokens)
	c.stats.ConsecutiveErrors = 0
	if !store {
		return
	}
	if len(c.cache) >= c.cfg.CacheMax {
		now := time.Now()
		for k, e := range c.cache { // drop expired entries, then one arbitrary entry if still full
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

func (c *Client) cacheKey(req domain.ReasoningRequest) string {
	h := sha256.Sum256([]byte(c.cfg.Model + "\x00" + c.cfg.ReasoningEffort + "\x00" + PromptVersion + "\x00" + agent.RequestKey(req)))
	return hex.EncodeToString(h[:])
}

// Status is safe to show anywhere: no key, no prompt, no data.
func (c *Client) Status() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	breaker := "closed"
	if time.Now().Before(c.openUntil) {
		breaker = "open"
	}
	host := c.cfg.BaseURL
	if u, err := url.Parse(c.cfg.BaseURL); err == nil {
		host = u.Host
	}
	return map[string]any{
		"adapter": "metallm", "model": c.cfg.Model, "endpoint_host": host, "reasoning_effort": c.cfg.ReasoningEffort,
		"prompt_version": PromptVersion, "timeout_ms": c.cfg.Timeout.Milliseconds(), "breaker": breaker,
		"cache_entries": len(c.cache), "stats": c.stats, "model_listed": c.modelListed,
	}
}
