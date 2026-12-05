// Package claude implements the reasoning port on the Anthropic Messages API, through the
// official Go SDK (github.com/anthropics/anthropic-sdk-go).
package claude

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"chabagan/internal/core/agent"
	"chabagan/internal/core/domain"
)

//go:embed prompts/*.md
var promptFS embed.FS

// PromptVersion is part of the cache key: a prompt change never serves stale answers.
const PromptVersion = "log_failure_mode.v2"

const (
	APIBaseURL   = "https://api.anthropic.com"
	DefaultModel = "claude-haiku-4-5-20251001"
	// DefaultEffort is empty: Claude Haiku 4.5 rejects the effort parameter (HTTP 400).
	// Set CLAUDE_API_EFFORT only with a model that accepts it (Opus/Sonnet 4.6 and later).
	DefaultEffort = ""
	// minOutputTokens leaves room for thinking on models where it is on, since thinking
	// counts toward max_tokens.
	minOutputTokens = 8192
)

// Config is read from the environment in cmd/api/wire_agent.go.
type Config struct {
	BaseURL          string        // https://api.anthropic.com (tests use a local server)
	Model            string        // CLAUDE_API_MODEL, default claude-haiku-4-5-20251001
	Effort           string        // CLAUDE_API_EFFORT: empty (not sent) | low | medium | high | xhigh | max
	APIKey           string        // CLAUDE_API_KEY, never logged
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
	api    anthropic.Client
	log    *slog.Logger
	prompt map[domain.ReasoningTask]taskSpec

	mu        sync.Mutex
	cache     map[string]cacheEntry
	failures  int
	openUntil time.Time
	stats     Stats
	// modelListed is what the warm-up saw: nil before it ran, false when this key's
	// model lookup returned 404.
	modelListed *bool
}

type taskSpec struct {
	system string
	schema map[string]any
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
		return nil, errors.New("claude: base URL, model and API key are required")
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || !allowedEndpoint(u) {
		return nil, errors.New("claude: expected the Anthropic API endpoint or a local test endpoint")
	}
	switch anthropic.OutputConfigEffort(cfg.Effort) {
	case "", anthropic.OutputConfigEffortLow, anthropic.OutputConfigEffortMedium, anthropic.OutputConfigEffortHigh,
		anthropic.OutputConfigEffortXhigh, anthropic.OutputConfigEffortMax:
	default:
		return nil, fmt.Errorf("claude: unknown effort %q", cfg.Effort)
	}
	system, err := promptFS.ReadFile("prompts/" + PromptVersion + ".md")
	if err != nil {
		return nil, fmt.Errorf("claude: prompt: %w", err)
	}
	var schema map[string]any
	if err := json.Unmarshal(agent.FailureModeSchema(), &schema); err != nil {
		return nil, fmt.Errorf("claude: schema: %w", err)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConns, tr.MaxIdleConnsPerHost = 16, 16
	tr.IdleConnTimeout = 5 * time.Minute
	tr.ForceAttemptHTTP2 = true
	tr.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = 5 * time.Second
	hc := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Client{
		cfg: cfg,
		// Retries, the breaker and per-attempt deadlines are ours (below), so the SDK's
		// own retries are off.
		api: anthropic.NewClient(option.WithAPIKey(cfg.APIKey), option.WithBaseURL(cfg.BaseURL+"/"),
			option.WithHTTPClient(hc), option.WithMaxRetries(0)),
		log: log,
		prompt: map[domain.ReasoningTask]taskSpec{
			domain.TaskLogFailureMode: {system: string(system), schema: schema},
		},
		cache: map[string]cacheEntry{},
	}, nil
}

// Name implements ports.Reasoning.
func (c *Client) Name() string { return "claude" }

// Model is the configured model ID.
func (c *Client) Model() string { return c.cfg.Model }

// Warm opens the pooled TLS connection ahead of the first real call and checks that the
// key can use the configured model (a model lookup costs no tokens). Run it at startup.
func (c *Client) Warm(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start := time.Now()
	_, err := c.api.Models.Get(ctx, c.cfg.Model, anthropic.ModelGetParams{})
	var apierr *anthropic.Error
	switch {
	case err == nil:
		listed := true
		c.setListed(&listed)
		c.log.Info("Claude model available", "model", c.cfg.Model, "ms", time.Since(start).Milliseconds())
		return nil
	case errors.As(err, &apierr):
		if apierr.StatusCode == http.StatusNotFound {
			listed := false
			c.setListed(&listed)
		}
		return fmt.Errorf("claude model check: HTTP %d", apierr.StatusCode)
	default:
		return errors.New("claude warm-up: could not reach the Anthropic API")
	}
}

func (c *Client) setListed(v *bool) {
	c.mu.Lock()
	c.modelListed = v
	c.mu.Unlock()
}

// withRemote records the address the request is sent to (which upstream answered).
func withRemote(ctx context.Context, remote *string) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		if info.Conn != nil {
			*remote = info.Conn.RemoteAddr().String()
		}
	}})
}

// Reason implements ports.Reasoning.
func (c *Client) Reason(ctx context.Context, req domain.ReasoningRequest) (domain.ReasoningResult, error) {
	res := domain.ReasoningResult{Adapter: "claude", Model: c.cfg.Model}
	spec, ok := c.prompt[req.Task]
	if !ok {
		return res, unavailable("unsupported_task", "task "+string(req.Task)+" is not supported by this adapter", 0)
	}
	params := c.params(spec, req)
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
			if !sleep(ctx, backoff(attempt, lastErr)) {
				break
			}
		}
		out, tokens, err := c.call(ctx, params)
		res.TokensUsed += tokens
		if err == nil {
			res.Output, res.Latency = out, time.Since(start)
			c.succeeded(key, out, res.Latency, tokens, req.RepairHint == "")
			c.log.Info("llm call", "adapter", "claude", "model", c.cfg.Model, "task", req.Task, "ms", res.Latency.Milliseconds(),
				"tokens", tokens, "attempt", attempt+1, "repair", req.RepairHint != "")
			return res, nil
		}
		lastErr = err
		if !retryable(err) || ctx.Err() != nil {
			break
		}
	}
	res.Latency = time.Since(start)
	if errors.Is(ctx.Err(), context.Canceled) {
		// The caller stopped waiting (another adapter answered first): not a model failure,
		// so it does not count toward the breaker.
		return res, unavailable("canceled", "the call was cancelled because another adapter answered first", 0)
	}
	c.failed(lastErr)
	c.log.Warn("llm call failed", "adapter", "claude", "model", c.cfg.Model, "task", req.Task,
		"ms", res.Latency.Milliseconds(), "reason", reasonOf(lastErr), "remote", ctxString(lastErr, "remote"))
	return res, lastErr
}

// ---- request / response ----

// SystemPrompt is the versioned system prompt for a task, shared with the other live
// adapters so every model is asked the same question.
func SystemPrompt(task domain.ReasoningTask) (string, error) {
	if task != domain.TaskLogFailureMode {
		return "", fmt.Errorf("no prompt for task %s", task)
	}
	b, err := promptFS.ReadFile("prompts/" + PromptVersion + ".md")
	return string(b), err
}

// UserText wraps every untrusted record in its own block.
func UserText(req domain.ReasoningRequest) string { return userText(req) }

func userText(req domain.ReasoningRequest) string {
	var u strings.Builder
	u.WriteString("Classify the failure mode shown by these log records.\n")
	for _, in := range req.Inputs {
		// The closing tag is escaped so untrusted text cannot end its own block.
		text := strings.ReplaceAll(in.Text, "</untrusted_data", `<\/untrusted_data`)
		fmt.Fprintf(&u, "<untrusted_data id=%q>\n%s\n</untrusted_data>\n", in.SourceID, text)
	}
	if req.RepairHint != "" {
		fmt.Fprintf(&u, "\nCorrect the previous output using this validator feedback: %s", req.RepairHint)
	}
	return u.String()
}

func (c *Client) params(spec taskSpec, req domain.ReasoningRequest) anthropic.MessageNewParams {
	return anthropic.MessageNewParams{
		Model:     anthropic.Model(c.cfg.Model),
		MaxTokens: int64(max(req.MaxTokens, minOutputTokens)),
		System:    []anthropic.TextBlockParam{{Text: spec.system}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(userText(req)))},
		// Structured output: the answer is constrained to the failure-mode JSON Schema.
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffort(c.cfg.Effort),
			Format: anthropic.JSONOutputFormatParam{Schema: spec.schema},
		},
	}
}

func (c *Client) call(ctx context.Context, params anthropic.MessageNewParams) (json.RawMessage, int, error) {
	actx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	var remote string
	msg, err := c.api.Messages.New(withRemote(actx, &remote), params)
	if err != nil {
		e := classify(err, c.cfg.Timeout)
		e.Context["remote"] = remote
		return nil, 0, e
	}
	tokens := int(msg.Usage.InputTokens + msg.Usage.OutputTokens)
	switch msg.StopReason {
	case anthropic.StopReasonMaxTokens:
		return nil, tokens, unavailable("truncated", "Claude ran out of output tokens", http.StatusOK)
	case anthropic.StopReasonRefusal:
		return nil, tokens, unavailable("refusal", "Claude declined the request", http.StatusOK)
	}
	for _, block := range msg.Content {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			return json.RawMessage(strings.TrimSpace(block.Text)), tokens, nil
		}
	}
	return nil, tokens, unavailable("empty", "Claude returned no text content", http.StatusOK)
}

// classify maps an SDK error to a reason. Provider error bodies are discarded so
// credentials and input are never logged.
func classify(err error, timeout time.Duration) *domain.Error {
	var apierr *anthropic.Error
	if !errors.As(err, &apierr) {
		if errors.Is(err, context.DeadlineExceeded) {
			return unavailable("timeout", "the model did not answer within "+timeout.String(), 0)
		}
		return unavailable("network", "could not reach the model API", 0)
	}
	status := apierr.StatusCode
	switch {
	case status == http.StatusTooManyRequests:
		e := unavailable("rate_limited", "Anthropic rate limited the request", status)
		if apierr.Response != nil {
			e.Context["retry_after"] = apierr.Response.Header.Get("Retry-After")
		}
		return e
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return unavailable("auth", "Anthropic refused the credential; verify CLAUDE_API_KEY in the deployment", status)
	case status == http.StatusNotFound:
		return unavailable("model_not_found", "The configured Claude model was not found", status)
	case status >= 500:
		return unavailable("upstream_5xx", "The Anthropic API failed", status)
	default:
		return unavailable("http_"+strconv.Itoa(status), "Anthropic rejected the request", status)
	}
}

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
	ctx := map[string]any{"reason": reason, "adapter": "claude"}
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
	case "rate_limited", "upstream_5xx", "network":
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
	h := sha256.Sum256([]byte(c.cfg.Model + "\x00" + PromptVersion + "\x00" + agent.RequestKey(req)))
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
		"adapter": "claude", "model": c.cfg.Model, "effort": c.cfg.Effort, "endpoint_host": host,
		"prompt_version": PromptVersion, "timeout_ms": c.cfg.Timeout.Milliseconds(), "breaker": breaker,
		"cache_entries": len(c.cache), "stats": c.stats, "model_listed": c.modelListed,
	}
}

// allowedEndpoint accepts the real API host over TLS, or a local test server.
func allowedEndpoint(u *url.URL) bool {
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	return (u.Scheme == "https" && u.Host == "api.anthropic.com") || (u.Scheme == "http" && local)
}
