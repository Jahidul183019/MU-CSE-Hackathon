# Rules of evidence (statement §14D)
Every claim we make is labelled **implemented**, **simulated**, **measured** or **proposed**. Keep raw results here, with timestamps.

| Claim | Label | Environment | Workload / seed | Steps | Expected | Observed | Logs / metrics | Commit | Limitations |
|---|---|---|---|---|---|---|---|---|---|
| _example:_ SLI recompute after SLO edit | measured | laptop, docker compose | scenario D, seed 20261203 | edit 99.9→99% in Config | tiers recompute | __ ms | link | `____` | single run |

- **Environment:** OS ____, CPU ____, RAM ____, Docker ____, Go ____, Node ____, Postgres 16, nginx 1.27, LLM `____` via Anthropic API.
- **Dependencies:** pinned in `go.mod` / `package-lock.json` / compose image tags.
