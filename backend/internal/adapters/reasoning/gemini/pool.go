package gemini

// Key pool and model fallback, ported from CivicTrust's provider-pool.ts.
//
//   - A key that is rate limited, out of quota or rejected ("key" failure) is rested and the
//     next key is tried with the same model. Quota is per Google Cloud project, so extra keys
//     help only when they come from different projects.
//   - A model that is overloaded, missing or too slow ("model" failure) is rested and the next
//     model is tried. More keys do not help there: every key reaches the same busy model.
//   - Anything else (bad request) is returned at once.
//
// Keys are used round-robin so each project's per-minute quota is spread evenly. Resting keys
// and models are not skipped for good: they move to the end of the order as a last resort.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type failureKind int

const (
	kindFatal failureKind = iota
	kindKey
	kindModel
)

// callError is one failed HTTP call. Message is the provider's error text, which never
// contains the key.
type callError struct {
	Status    int
	Message   string
	Timeout   bool
	BadOutput bool // truncated, empty or not JSON: another model may do better
}

func (e *callError) Error() string {
	switch {
	case e.Timeout:
		return "timed out"
	case e.Status != 0:
		return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message)
	default:
		return e.Message
	}
}

var (
	reQuota      = regexp.MustCompile(`(?i)RESOURCE_EXHAUSTED|quota|rate.?limit`)
	reBadKey     = regexp.MustCompile(`(?i)API key not valid|API_KEY_INVALID|PERMISSION_DENIED`)
	reNoModel    = regexp.MustCompile(`(?i)model .*not (found|supported)`)
	reBusy       = regexp.MustCompile(`(?i)UNAVAILABLE|high demand|overloaded`)
	reProject    = regexp.MustCompile(`(?i)free tier is not available|set up billing|API key not valid|API_KEY_INVALID|PERMISSION_DENIED`)
	reRetryIn    = regexp.MustCompile(`(?i)retry (?:in|after)\s+((?:\d+(?:\.\d+)?\s*[hms]\s*)+)`)
	reRetryDelay = regexp.MustCompile(`(?i)retryDelay"?\s*:\s*"?((?:\d+(?:\.\d+)?[hms])+)`)
	reDuration   = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*([hms])`)
	reDaily      = regexp.MustCompile(`(?i)per.?day|daily`)
)

func classifyFailure(err error) failureKind {
	var ce *callError
	if !errors.As(err, &ce) {
		return kindFatal
	}
	msg := ce.Message
	switch {
	case ce.Status == http.StatusTooManyRequests || reQuota.MatchString(msg):
		return kindKey
	case ce.Status == http.StatusUnauthorized || ce.Status == http.StatusForbidden || reBadKey.MatchString(msg):
		return kindKey
	case ce.Status == http.StatusNotFound || reNoModel.MatchString(msg):
		return kindModel
	case ce.Status >= 500 || reBusy.MatchString(msg):
		return kindModel
	case ce.Timeout || ce.BadOutput: // a model that does not answer in its share of the time is treated as overloaded
		return kindModel
	}
	return kindFatal
}

// retryAfter reads the provider's own wait, e.g. "Please retry in 16h19m39s" or
// `"retryDelay": "41s"`, capped at a day.
func retryAfter(msg string) time.Duration {
	m := reRetryIn.FindStringSubmatch(msg)
	if m == nil {
		m = reRetryDelay.FindStringSubmatch(msg)
	}
	if m == nil {
		return 0
	}
	var d time.Duration
	for _, p := range reDuration.FindAllStringSubmatch(m[1], -1) {
		n, _ := strconv.ParseFloat(p[1], 64)
		unit := map[string]time.Duration{"h": time.Hour, "m": time.Minute, "s": time.Second}[strings.ToLower(p[2])]
		d += time.Duration(n * float64(unit))
	}
	return min(d, 24*time.Hour)
}

// restFor is how long a key or model is skipped after a failure.
func restFor(kind failureKind, msg string) time.Duration {
	if kind == kindModel {
		return 2 * time.Minute
	}
	if reProject.MatchString(msg) { // billing or an invalid key will not fix itself within minutes
		return 6 * time.Hour
	}
	if d := retryAfter(msg); d > 0 {
		return d
	}
	if reDaily.MatchString(msg) {
		return 30 * time.Minute
	}
	return time.Minute
}

// attempt records one key/model try for the status page (the key index, never the key).
type attempt struct {
	Model string `json:"model"`
	Key   int    `json:"key"`
	Error string `json:"error"`
}

// callFunc makes one request with one key and model.
type callFunc func(ctx context.Context, key, model string) (answer, error)

type answer struct {
	Output []byte
	Tokens int
}

type result struct {
	answer
	Model    string
	KeyIndex int
	Attempts []attempt
}

type pool struct {
	keys []string
	now  func() time.Time

	mu      sync.Mutex
	cursor  int
	resting map[string]time.Time
}

func newPool(keys []string) *pool {
	return &pool{keys: keys, now: time.Now, resting: map[string]time.Time{}}
}

func (p *pool) isResting(ids ...string) bool {
	t := p.now()
	for _, id := range ids {
		if p.resting[id].After(t) {
			return true
		}
	}
	return false
}

func (p *pool) rest(id string, d time.Duration) {
	p.mu.Lock()
	p.resting[id] = p.now().Add(d)
	p.mu.Unlock()
}

// readyModels puts resting models last, keeping the order otherwise.
func (p *pool) readyModels(models []string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var ready, resting []string
	for _, m := range models {
		if p.isResting("model:" + m) {
			resting = append(resting, m)
		} else {
			ready = append(ready, m)
		}
	}
	return append(ready, resting...)
}

// keyOrder is the round-robin rotation for one call, resting keys last (or left out when
// skipResting is set and another model can serve instead).
func (p *pool) keyOrder(model string, skipResting bool) []int {
	p.mu.Lock()
	defer p.mu.Unlock()
	start := p.cursor % len(p.keys)
	p.cursor++
	var ready, resting []int
	for i := range p.keys {
		k := (start + i) % len(p.keys)
		if p.isResting(fmt.Sprintf("key:%d", k), fmt.Sprintf("key:%d:%s", k, model)) {
			resting = append(resting, k)
		} else {
			ready = append(ready, k)
		}
	}
	if skipResting {
		return ready
	}
	return append(ready, resting...)
}

// errExhausted is returned when every key and model failed.
type errExhausted struct{ Attempts []attempt }

func (e *errExhausted) Error() string {
	if len(e.Attempts) == 0 {
		return "no Gemini key or model was available"
	}
	last := e.Attempts[len(e.Attempts)-1]
	return fmt.Sprintf("%s (tried %d key/model combinations)", last.Error, len(e.Attempts))
}

// runModel tries one model with each key in turn until one answers, a model failure
// stops it, or less than minAttempt is left.
func (p *pool) runModel(ctx context.Context, model string, skipResting bool, minAttempt, perCall time.Duration,
	call callFunc) (result, error) {
	var tried []attempt
	for _, k := range p.keyOrder(model, skipResting) {
		if dl, ok := ctx.Deadline(); ok && time.Until(dl) < minAttempt {
			break
		}
		if ctx.Err() != nil {
			return result{Attempts: tried}, ctx.Err()
		}
		cctx, cancel := context.WithTimeout(ctx, perCall)
		ans, err := call(cctx, p.keys[k], model)
		cancel()
		if err == nil {
			return result{answer: ans, Model: model, KeyIndex: k, Attempts: tried}, nil
		}
		if ctx.Err() != nil { // the caller gave up; nothing is rested
			return result{Attempts: tried}, ctx.Err()
		}
		tried = append(tried, attempt{Model: model, Key: k, Error: err.Error()})
		kind := classifyFailure(err)
		if kind == kindFatal {
			return result{Attempts: tried}, err
		}
		msg := err.Error()
		switch {
		case kind == kindModel:
			p.rest("model:"+model, restFor(kind, msg))
			return result{Attempts: tried}, &errExhausted{tried}
		case reProject.MatchString(msg):
			p.rest(fmt.Sprintf("key:%d", k), restFor(kind, msg))
		default: // quota is per model
			p.rest(fmt.Sprintf("key:%d:%s", k, model), restFor(kind, msg))
		}
	}
	return result{Attempts: tried}, &errExhausted{tried}
}

// hedged starts the first model at once and the next one after hedge (or as soon as every
// running model has failed). The first answer wins and the others are cancelled; models that
// started earlier than the winner and were still running are rested like overloaded ones.
func (p *pool) hedged(ctx context.Context, models []string, hedge, minAttempt, perCall time.Duration,
	call callFunc) (result, error) {
	order := p.readyModels(models)
	if len(order) == 0 {
		return result{}, &errExhausted{}
	}
	ctx, cancelAll := context.WithCancel(ctx)
	defer cancelAll()

	type outcome struct {
		idx int
		res result
		err error
	}
	results := make(chan outcome, len(order))
	started := make([]time.Time, len(order))
	running := 0
	next := 0
	start := func() {
		i := next
		next++
		started[i] = p.now()
		running++
		go func() {
			r, err := p.runModel(ctx, order[i], len(order) > 1, minAttempt, perCall, call)
			results <- outcome{i, r, err}
		}()
	}
	start()
	var attempts []attempt
	timer := time.NewTimer(hedge)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return result{Attempts: attempts}, ctx.Err()
		case <-timer.C:
			if next < len(order) {
				start()
				timer.Reset(hedge)
			}
		case o := <-results:
			running--
			attempts = append(attempts, o.res.Attempts...)
			if o.err == nil {
				for i := 0; i < next; i++ { // still running and started before the winner: too slow
					if i != o.idx && started[i].Before(started[o.idx]) {
						p.rest("model:"+order[i], restFor(kindModel, "slow"))
					}
				}
				o.res.Attempts = attempts
				return o.res, nil
			}
			if classifyFailure(o.err) == kindFatal && !errors.As(o.err, new(*errExhausted)) {
				// a bad request fails the same way on every model
				return result{Attempts: attempts}, o.err
			}
			if next < len(order) {
				start()
				timer.Reset(hedge)
			} else if running == 0 {
				return result{Attempts: attempts}, &errExhausted{attempts}
			}
		}
	}
}
