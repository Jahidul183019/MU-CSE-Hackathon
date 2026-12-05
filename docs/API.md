# API reference and access

## What is (and is not) provided

- **No organiser-hosted API.** There is no mesh, GitOps, telemetry or model API to call. Everything runs on your own machines (statement Sections 1 and 11).
- **Telemetry** comes from `fixtures/` (Part I) and, for Part II, through the free local stack in `stack/` (Collector, Prometheus, Loki, Tempo, Grafana). See `stack/README.md`.
- **The suggested API below is for your own application.** Equivalent server actions, internal functions or another architecture are acceptable. Exact HTTP codes and routes are not separately scored; the observable workflow and the handling of invalid actions are.

## Model access (AI)

Teams arrange their own model access; the rulebook does not promise credits (statement Section 7).

| Option | Setup |
|---|---|
| Local open-weight model | e.g. Ollama on `http://localhost:11434`; set `reasoning.llm` in `starter/config/agent.example.yaml` |
| Hosted provider | Put the key in an environment variable (see `.env.example`), never in code or in git |
| No model | `reasoning.adapter: rules` keeps the workflow usable; it does not replace demonstrating the AI component |

Part II (Section 19) also asks for a `fault` Reasoning adapter that replays `fixtures/agentic/llm-faults.json` (scenario R).

If the model is unavailable, preserve the input, show the processing failure and route the record to manual review.

## Suggested endpoints (statement Section 11)

| Method | Path | Purpose |
|---|---|---|
| GET | `/services` | Service directory, owning team and edge-path membership |
| GET | `/slo` | Each service's objective, window, exclusion rules and page threshold |
| GET | `/observations` | Request observations, metric series, log lines and spans for a window |
| GET | `/incidents` | List incidents; filters may include severity, status, service |
| GET | `/incidents/{id}` | Indicator, attribution, evidence, blast radius, plan and history |
| POST | `/incidents/{id}/attribution` | Confirm an attributed cause, or decline and request review |
| PATCH | `/incidents/{id}` | Change severity with a reason, or move an incident back to review |
| POST | `/incidents/{id}/plans` | Create a remediation plan from the recovery ladder |
| POST | `/incidents/{id}/approvals` | Approve, reject or escalate a plan or a single action |
| POST | `/incidents/{id}/actions` | Execute an approved action; must be idempotent on replay |
| POST | `/incidents/{id}/verification` | Record a verified recovery, or return the incident to planning |
| POST | `/incidents/{id}/closure` | Close the incident with the recovery and budget consumed; refuses without a verification |
| GET | `/revisions` | Configuration revisions for a repository path, with author and message |
| GET | `/history/{entity_id}` | Decision history for an incident, plan or action |

AI processing may be synchronous or asynchronous. If asynchronous, keep the stored observation visible while processing; polling is sufficient.

## Errors (statement Section 12)

| Situation | Example status | Useful response |
|---|---|---|
| Empty or invalid input | 400 or 422 | Which field needs correction |
| Unknown service, mesh object, revision or incident | 404 | The record was not found; never substitute a valid identifier |
| Caller not permitted | 403 | The permission required and who holds it |
| Approval not granted | 409 | Approval is missing, the approver role, prior state retained |
| Invalid transition from the current status | 409 | The conflict and the current status, prior state retained |
| Target changed by a human too recently | 409 | The human, the time of the change, the state left in; offer review |
| Closure with no recorded verification | 409 | A verification must be recorded first |
| Replay of an already-applied idempotent action | 200 | The original outcome; the replay is recorded, the side effect is not applied twice |
| AI or telemetry source unavailable | 503 or a processing failure | Input preserved, manual-review options shown |

The three 409 cases are different failures and must be distinguishable.

Error body shape and validation order (field presence and type → identifier resolution → idempotency → authorisation and approval → state preconditions) are in Section 12. Worked request bodies are in [`examples/api/`](../examples/api/).

## Part II and platform endpoints (implemented)

All paths are under `/api`. Mutating calls need a bearer token and accept an `Idempotency-Key`.
Every response is labelled: the advanced evaluation is *measured on fixtures/advanced*,
and the Git host is *simulated*.

| Method | Path | Requirement | Purpose |
|---|---|---|---|
| GET | `/advanced/scenarios` | R8-R10 | I-Q and every variant with verdict, mechanism, severity and headline |
| GET | `/advanced/scenarios/{id}` | R8-R10 | Full evaluation; `?view=observation` or `?view=attribution` trims it |
| GET | `/advanced/scenarios/{id}/query` | R9, §19 | Evidence by query through the telemetry ports, on seeds and `live:<id>`: `lang=promql` (vector selector with `= != =~ !~`), `lang=logql` (stream selector + `\|= != \|~ !~`), `lang=traceql` (`{ a && b }` on service, kind, status, status code, duration, attributes), `lang=trace&q=<trace id>`, `lang=changes&source=&kind=&name=`, `lang=revision&q=<id or sha>`; optional `start`, `end` (RFC 3339), `limit` (1-1000). Returns `evidence_ids` + results; a syntax error is 422 with the position |
| POST | `/advanced/scenarios/{id}/inject` | R8-R10, R14 | Declares the incident and records the evaluation in history (no incident when nothing burns) |
| POST | `/advanced/scenarios/{id}/revert-pr` | R11 | Field-level revert PR as a Saga with compensations; `{"merge":bool,"fail_at":step,"incident_id":id}` |
| GET | `/slo/{service}/export` | R8 | OpenSLO v1 (default) or Prometheus rules (`?format=prometheus`) |
| POST | `/ingest/otlp/{dataset}/v1/{traces,logs,metrics}` | R7 | OTLP/HTTP JSON receiver for a real OpenTelemetry Collector (`otlphttp` exporter, `encoding: json`, gzip ok). Auth: `X-OTLP-Token` = `OTLP_INGEST_TOKEN` (unset = receiver off, 404). Dataset auto-created, analysed as `live:<dataset>`; OTLP sums/gauges/histograms become series. A resent batch (same content) is a replay: `X-Chabagan-Stored: false` |
| GET | `/ingest/otlp/status` | R7 | Per dataset: `receiving`, or `silent` (degraded, labelled with the last data time) after 150 s without a batch; per instance |
| GET | `/platform/slo` | R13 | The platform's own SLO, outbox freshness, the worker dead-man's switch, and the four §14B alerts (`indicator_burn` a monitored indicator above a page burn tier until recovery is verified, `platform_burn` >= 14.4x over 5 m, `worker_stall` heartbeat or queue age, `selfheal_revert` saga compensation in 10 m), each with condition, window, recovery, Prometheus rule and its firing/cleared transitions (per instance) |
| GET | `/metrics` (root) | R13 | Prometheus text; includes `chabagan_deadman_firing`, `chabagan_worker_heartbeat_timestamp_seconds`, `chabagan_alert_firing{alert}` and `chabagan_selfheal_reverts_total` |

Verdicts: `attributed`, `cause_outside_mesh`, `insufficient_evidence`, `cause_removed_symptom_persists`
(metastable), `latency_only` (gray failure), `no_active_burn`.
Mechanisms: `pool_overflow` (UO), `no_healthy_upstream` (UH), `connect_failure`, `retry_exhausted`,
`deadline`, `rate_limited`, `upstream_app_error` (plain 503 at both reporters), `latency_degradation`.

New error code: `NOT_REVERTIBLE` (409). A field-level Git revert cannot undo this. Either no cause is
attributed, the cause is already removed, or the change came from a flag, a ConfigMap or an audit-log
patch rather than Git.

## Live data input (implemented)

Full guide: `docs/LIVE_DATA.md`. Postman collection: `postman/`.

| Method | Path | Purpose |
|---|---|---|
| POST | `/ingest/datasets` | Create a dataset (`id`, `service`, optional `start`/`step_seconds`); analysed as `live:<id>` |
| POST | `/ingest/datasets/{id}/metrics\|traces\|logs\|changes\|bundle` | Push one batch (≤16 MiB); 422 names the bad field; a replayed key is stored once |
| GET | `/ingest/datasets[/{id}]` | Datasets; batches and the handling report |
| GET | `/predictions` | Seed oracle: the expected outcome for each seed scenario's signals |
| GET | `/ingest/datasets/{id}/compare?expect=I` | Live vs seed prediction, 17 fields: MATCH / DIFF |
| GET | `/advanced/scenarios/live:{id}?ai=true` | Evaluation plus the LLM cross-check (`agree`, `disagree`, `unavailable`, `not_applicable`) |
