package main

// Owner: M3 (AI Integration & Security). Builds the Reasoning adapters and the AI
// services, and returns them in httpapi.AgentDeps.
//
// Adapter chain for AI job 1 (log -> failure mode):
//   metallm (live Meta Model API)  ->  recorded (real answers captured by the eval)  ->  rules (flag table)
// DEMO_MODE=true skips the network and starts at "recorded".
// The key is read from the environment only (LLM_API_KEY), never from config or logs.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"chabagan/internal/adapters/reasoning/metallm"
	"chabagan/internal/adapters/reasoning/recorded"
	"chabagan/internal/adapters/reasoning/rules"
	"chabagan/internal/core/agent"
	"chabagan/internal/core/ports"
	httpapi "chabagan/internal/http"
	"chabagan/internal/platform/bootstrap"
)

// Defaults chosen by measurement (docs/AI_EVAL.md): the fastest model and effort that
// still answer every eval case correctly.
const (
	defaultLLMBaseURL = "https://api.meta.ai/v1"
	defaultLLMModel   = "muse-ember-1.0"
	defaultLLMEffort  = "minimal"
)

func wireAgent(ctx context.Context, app *bootstrap.App) httpapi.AgentDeps {
	log := app.Log
	recFile := envOr("AI_RECORDINGS_FILE", filepath.Join(filepath.Dir(app.Cfg.SourceFile), "ai-recordings.json"))
	rec, err := recorded.Load(recFile)
	if err != nil {
		log.Warn("ai recordings not loaded; DEMO_MODE will use the rules only", "file", recFile, "err", err)
		rec, _ = recorded.Load("")
	}

	an := &agent.Analyzer{
		Fallbacks: []ports.Reasoning{rec, rules.New()},
		Budget:    time.Duration(envInt("LLM_BUDGET_S", 20)) * time.Second,
	}
	status := map[string]any{"recorded_answers": rec.Len(), "fallback_chain": []string{"recorded", "rules"}}
	deps := httpapi.AgentDeps{Logs: an}

	demo := envBool("DEMO_MODE")
	key := secretEnv("LLM_API_KEY")
	switch {
	case demo:
		an.PrimaryOff = "demo_mode"
		status["mode"] = "demo"
		log.Info("ai in DEMO_MODE: recorded answers, then rules; no network", "recorded_answers", rec.Len())
	case key == "":
		an.PrimaryOff = "not_configured"
		status["mode"] = "rules_only"
		log.Warn("LLM_API_KEY is not set: AI answers come from recordings and rules only")
	default:
		client, err := metallm.New(metallm.Config{
			BaseURL:         envOr("LLM_BASE_URL", defaultLLMBaseURL),
			Model:           envOr("LLM_MODEL", defaultLLMModel),
			APIKey:          key,
			ReasoningEffort: envOr("LLM_REASONING_EFFORT", defaultLLMEffort),
			Timeout:         time.Duration(envInt("LLM_TIMEOUT_S", 15)) * time.Second,
			MaxRetries:      1,
		}, log)
		if err != nil {
			an.PrimaryOff = "not_configured"
			status["mode"] = "rules_only"
			status["config_error"] = err.Error()
			log.Error("ai adapter misconfigured; using recordings and rules", "err", err)
			break
		}
		an.Primary = client
		status["mode"] = "live"
		go func() { // open the TLS connection now, so the first demo call does not pay for it
			if err := client.Warm(ctx); err != nil && !errors.Is(err, context.Canceled) {
				log.Warn("llm warm-up failed; calls will retry and fall back", "err", err)
			}
		}()
		deps.Readiness = append(deps.Readiness, httpapi.ReadinessCheck{
			Name: "llm", // reported, never critical: an LLM outage must not take the API down
			Check: func(context.Context) (map[string]any, error) {
				st := client.Status()
				if st["breaker"] == "open" {
					return st, errors.New("llm circuit breaker is open; rules fallback in use")
				}
				if l, ok := st["model_listed"].(*bool); ok && l != nil && !*l {
					return st, errors.New("the model API does not offer " + fmt.Sprint(st["model"]) + " to this key from this server; recorded answers and rules serve")
				}
				return st, nil
			},
		})
		deps.AIStatus = func() map[string]any {
			out := map[string]any{}
			for k, v := range status {
				out[k] = v
			}
			out["live"] = client.Status()
			return out
		}
	}
	if deps.AIStatus == nil {
		deps.AIStatus = func() map[string]any { return status }
	}
	return deps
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
