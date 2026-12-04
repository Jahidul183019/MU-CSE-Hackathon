package main

// Owner: M3 (AI Integration & Security). Builds the Reasoning adapters and the AI
// services, and returns them in httpapi.AgentDeps.
//
// Adapter chain for AI job 1 (log -> failure mode):
//   live  ->  recorded (real answers captured by the eval)  ->  rules (flag table)
// live is Claude (CLAUDE_API_KEY) raced against a Gemini key pool (GEMINI_API_KEYS): Claude
// starts at once, Gemini after AI_HEDGE_MS or as soon as Claude fails, first answer wins.
// With only one of the two keys set, that one is the live adapter.
// DEMO_MODE=true skips the network and starts at "recorded".
// Keys are read from the environment only, never from config or logs.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"chabagan/internal/adapters/reasoning/claude"
	"chabagan/internal/adapters/reasoning/gemini"
	"chabagan/internal/adapters/reasoning/hedge"
	"chabagan/internal/adapters/reasoning/recorded"
	"chabagan/internal/adapters/reasoning/rules"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/ports"
	httpapi "chabagan/internal/http"
	"chabagan/internal/platform/bootstrap"
)

func wireAgent(ctx context.Context, app *bootstrap.App) httpapi.AgentDeps {
	log := app.Log
	recFile := envOr("AI_RECORDINGS_FILE", filepath.Join(filepath.Dir(app.Cfg.SourceFile), "ai-recordings.json"))
	rec, err := recorded.Load(recFile)
	if err != nil {
		log.Warn("ai recordings not loaded; DEMO_MODE will use the rules only", "file", recFile, "err", err)
		rec, _ = recorded.Load("")
	}

	recordedAdapter = rec
	an := &agent.Analyzer{
		Fallbacks: []ports.Reasoning{rec, rules.New()},
		Budget:    time.Duration(envInt("LLM_BUDGET_S", 20)) * time.Second,
	}
	status := map[string]any{"recorded_answers": rec.Len(), "fallback_chain": []string{"recorded", "rules"}}
	deps := httpapi.AgentDeps{Logs: an, FixtureControl: app.Store}

	demo := envBool("DEMO_MODE")
	var live []liveAdapter
	if !demo {
		live = buildLive(log, status)
	}
	switch {
	case demo:
		an.PrimaryOff = "demo_mode"
		status["mode"] = "demo"
		log.Info("ai in DEMO_MODE: recorded answers, then rules; no network", "recorded_answers", rec.Len())
	case len(live) == 0:
		an.PrimaryOff = "not_configured"
		status["mode"] = "rules_only"
		log.Warn("neither CLAUDE_API_KEY nor GEMINI_API_KEYS is set: AI answers come from recordings and rules only")
	default:
		an.Primary = live[0].r
		if len(live) == 2 {
			// Claude starts at once; the Gemini key pool joins after AI_HEDGE_MS, or at once if
			// Claude fails. The first valid answer wins.
			hedgeDelay := time.Duration(envInt("AI_HEDGE_MS", 3000)) * time.Millisecond
			an.Primary = &hedge.Race{Primary: live[0].r, Secondary: live[1].r, Delay: hedgeDelay}
			status["hedge_ms"] = hedgeDelay.Milliseconds()
		}
		status["mode"] = "live"
		names := []string{}
		for _, l := range live {
			names = append(names, l.r.Name())
			go func() { // open the TLS connections now, so the first demo call does not pay for it
				if err := l.warm(ctx); err != nil && !errors.Is(err, context.Canceled) {
					log.Warn("llm warm-up failed; calls will retry and fall back", "adapter", l.r.Name(), "err", err)
				}
			}()
			deps.Readiness = append(deps.Readiness, httpapi.ReadinessCheck{
				Name: "llm-" + l.r.Name(), // reported, never critical: an LLM outage must not take the API down
				Check: func(context.Context) (map[string]any, error) {
					st := l.status()
					if st["breaker"] == "open" {
						return st, errors.New("llm circuit breaker is open; the other adapter or the rules serve")
					}
					if ml, ok := st["model_listed"].(*bool); ok && ml != nil && !*ml {
						return st, errors.New("the model API does not offer " + fmt.Sprint(st["model"]) + " to this key from this server")
					}
					return st, nil
				},
			})
		}
		status["live_adapters"] = names
		deps.AIStatus = func() map[string]any {
			out := map[string]any{}
			for k, v := range status {
				out[k] = v
			}
			out["live"] = live[0].status() // the primary, as before
			if len(live) == 2 {
				out["backup"] = live[1].status()
			}
			return out
		}
	}
	if deps.AIStatus == nil {
		deps.AIStatus = func() map[string]any { return status }
	}
	return deps
}

// recordedAdapter is shared with wire_workflow.go (the adapter switch offers it).
var recordedAdapter ports.Reasoning

type liveAdapter struct {
	r      ports.Reasoning
	warm   func(context.Context) error
	status func() map[string]any
}

// buildLive returns the configured live adapters, Claude first. Keys are read from the
// environment only, never from config or logs.
func buildLive(log *slog.Logger, status map[string]any) []liveAdapter {
	var out []liveAdapter
	timeout := time.Duration(envInt("LLM_TIMEOUT_S", 15)) * time.Second
	if key := secretEnv("CLAUDE_API_KEY"); key != "" {
		client, err := claude.New(claude.Config{
			BaseURL:    claude.APIBaseURL,
			Model:      envOr("CLAUDE_API_MODEL", claude.DefaultModel),
			Effort:     envOr("CLAUDE_API_EFFORT", claude.DefaultEffort),
			APIKey:     key,
			Timeout:    timeout,
			MaxRetries: 1,
		}, log)
		if err != nil {
			status["claude_config_error"] = err.Error()
			log.Error("claude adapter misconfigured", "err", err)
		} else {
			out = append(out, liveAdapter{client, client.Warm, client.Status})
		}
	}
	if keys := gemini.ParseList(os.Getenv("GEMINI_API_KEYS"), os.Getenv("GEMINI_API_KEY")); len(keys) > 0 {
		client, err := gemini.New(gemini.Config{
			BaseURL: gemini.APIBaseURL,
			Keys:    keys,
			Models:  gemini.ParseList(envOr("GEMINI_MODELS", gemini.DefaultModels)),
			Hedge:   time.Duration(envInt("GEMINI_HEDGE_MS", 4000)) * time.Millisecond,
			Timeout: min(timeout, 12*time.Second),
		}, log)
		if err != nil {
			status["gemini_config_error"] = err.Error()
			log.Error("gemini adapter misconfigured", "err", err)
		} else {
			out = append(out, liveAdapter{client, client.Warm, client.Status})
			log.Info("gemini key pool ready", "keys", client.Keys(), "first_model", client.Model())
		}
	}
	return out
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" && v != "CHANGE_ME" {
		return v
	}
	return def
}

// secretEnv treats the .env.example placeholder as unset.
func secretEnv(k string) string {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" || strings.HasPrefix(v, "CHANGE_ME") {
		return ""
	}
	return v
}

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(k))); err == nil && n > 0 {
		return n
	}
	return def
}

func envBool(k string) bool {
	b, _ := strconv.ParseBool(strings.TrimSpace(os.Getenv(k)))
	return b
}
