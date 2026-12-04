# Rules of evidence (statement §14D)

Every claim is labelled **implemented** (code exists and an automated test asserts it), **simulated** (it runs against the simulated cluster or the fixtures, not a real system), **measured** (a number from a real run, with its timestamp) or **proposed** (designed, not built). Anything without a test is listed under **Not tested**.

## Environment

- **Laptop:** Ubuntu 26.04 (Linux 7.0), Intel Core i5-8350U (4 cores / 8 threads), 7 GB RAM.
- **Toolchain:** Docker 29.1.3, Go 1.26.8 (`make` runs the tests in the `golang:1.26-alpine` image), Node 26.12, Python 3.14.
- **Stack:** `deploy/docker-compose.yml`: nginx 1.27, two API instances, one worker, Postgres 16.
- **Data:** `fixtures/corrected` (the organiser's Section 17 corrected readings), seed 20261203. The fixtures are the fault injection (§16).
- **AI:** Claude (`claude-haiku-4-5-20251001`) through the Anthropic Go SDK when a key is set; otherwise recorded answers, then the deterministic rules adapter.
- **Dependencies:** pinned in `backend/go.mod`, `frontend/package-lock.json` and the compose image tags.
- **Code:** branch `qa-testing-and-presentation`, merged with `main` at `95e0805` on 5 Dec. The Section 13 tests below were added on 4 Dec; `make test` passes on the merged code.
- **Part II:** the backend's Part II tests (R8–R13, scenarios I–Q) and their requirement matrix are in `backend/test/README.md`; this file does not repeat them.

## Section 13 acceptance checks

| Claim | Label | Test (steps) | Expected | Observed (4 Dec, laptop) | Limitations |
|---|---|---|---|---|---|
| Scenarios A–H behave as the statement requires | implemented, simulated | `backend/test/workflow/scenarios_test.go`; `scripts/acceptance_cp2.py`; `frontend/e2e/scenarios.spec.ts` | numbers and decisions match `tests/acceptance/cases-part1.json` | Go tests pass; Playwright 13/13; acceptance report 51/51 (`docs/ACCEPTANCE_CP2.md`, 22:28 BST) | remediation runs on the simulated cluster, not a real mesh |
| Exclusion rules are configurable | implemented | `TestExclusionRulesAreConfigurableAndAuditable`: disable the canary rule, observe scenario B again | the rule is off, the user-visible error rate rises, config version 2 | pass | — |
| Exclusion rules are auditable | implemented | same test: read the stored config and the incident's `indicator_computed` history event | the config carries its version and author; every incident records each rule (id, match, enabled, requests matched) and the config version it used | pass | only the latest SLO config is stored (`slo_configs`, one row per service); earlier versions are not kept as rows. Past settings are recoverable from each incident's history and the API log line `slo updated`, not from a config history table. |
| Error budget consumption persists across a restart | implemented | `backend/test/persistence/restart_test.go`: run A to closure on Postgres, close every connection, start new services on the same database | the same closure budget, SLO and recomputed budget after the restart | pass (real Postgres 16) | needs `TEST_DATABASE_URL`; it restarts the Go services inside one test process, not the Docker containers |
| Every cause claim links to a metric series and a trace span | implemented | `TestEveryCauseLinksAMetricSeriesAndATraceSpan`: attribute every scenario that opens an incident and open each cited ID; repeat A without spans and without metrics | each cause cites a metric and a span that open as records of that kind; without either, the platform declines and names what is missing | pass | checked on the fixtures' telemetry only |
| A change with no evidence is shown as "unknown", not as a cause | implemented | `TestNoAttributionWithoutEvidence` (B, C, D, E) | `NEEDS_REVIEW` with a decline; severity `UNATTRIBUTED` | pass | — |
| Rephrasing a fault's description changes the analysis | implemented | `TestRephrasedFaultChangesTheAnalysis`: A's caller logs rewritten as a timeout (same scenario and log IDs); A with renamed log IDs | timeout wording → reading `upstream_timeout`, no pool cause, a different model request key; renamed IDs → the same object and field | pass | runs with the rules reader; the live model's reading of different wording is covered by the AI eval, not by this test |
| A controlled AI failure leaves the observations available and the record in manual review | implemented | `TestControlledAIFailureKeepsObservationsAndGoesToReview`: (1) a model answer that passes the output guard but contradicts the flag table; (2) every adapter down | (1) `NEEDS_REVIEW`, severity `UNATTRIBUTED`; (2) `AI_UNAVAILABLE` with `input_preserved`; in both, raw logs, the indicator and the detection history stay readable | pass | in case (2) the incident stays `DETECTED` and unchanged. It is **not** moved to manual review automatically; an operator moves it. |

## Section 14D engineering quality

| Claim | Label | Test (steps) | Observed | Limitations |
|---|---|---|---|---|
| A state transition asserted on the resulting history | implemented | `backend/internal/core/incident/service_test.go` (`TestTransitionRecordsBeforeAndAfter` and others); Postgres `TestFullLifecycleRoundTrip` | pass | — |
| Lint and format check | implemented | `make lint` (gofmt, go vet); `make lint-ci` (golangci-lint); `npx oxlint` | `make lint` and oxlint are clean. CI's golangci-lint reports **19 issues** on `main` after PR #15 (5 Dec): errcheck 2 (unchecked `resp.Body.Close` in the Gemini adapter), errorlint 1, gosec 4 (`crypto/sha1` in the simulated `gitpr` host, 2 taint warnings in `routes_advanced.go`), staticcheck 10 (style suggestions), unused 2. CI's lint job is red | not fixed yet |
| The eight scenarios replayed from the fixtures, with what the platform did recorded | measured, simulated | `python3 scripts/acceptance_cp2.py --report` | 51/51 in `docs/ACCEPTANCE_CP2.md` (22:28 BST) | one run on one laptop |
| Two identical action submissions with the same idempotency key: one effect, two records | implemented | `TestSameKeyTwiceOneEffectTwoRecords` (HTTP); `TestIdempotencyKeyReservedOnce` (Postgres, 10 concurrent reservations); `TestScenarioAFullChain`; smoke test | pass | — |
| Concurrent decisions: one wins, the loser gets `CONCURRENT_UPDATE` | implemented | Postgres `TestConcurrentDecisionsOneWins`; smoke-test race across api-1 and api-2 | pass | — |
| Unit tests per safety guard (Part II, Section 19) | implemented | `backend/test/core/safety/chain_test.go` (kill-switch, human-recency, emergency-record, self-heal-owner, approval); `guards_test.go`, added 5 Dec (sync-window, idempotency, blast-radius, autonomy-level): each guard alone, then inside the full chain | pass. A deliberate break of the sync-window and blast-radius guards made 4 tests fail, so the tests catch a broken guard | remediation-failed has no unit test (scenario H only) |
| Chaos test: break the platform mid-incident, no action lost or duplicated (Part II, Section 19) | measured | `make chaos` (`scripts/chaos_drill.py --report`) on the local Docker stack: scenario A approved; the worker and api-1 are stopped and the reasoning port is switched to the fault adapter; 12 different keys race the execute; 200 concurrent replays of the winner's key (api-1 restarted mid-storm); then the outcome is read from Postgres | 10/10 checks pass (`docs/CHAOS_DRILL.md`, 5 Dec 03:27 BST, run by the backend team): 1 executed and 11 refused (409); 200/200 replayed; reading decided by rules while the LLM adapter was faulty; outbox events queued while the worker was down, then all delivered with 0 duplicates; dead-man's switch fired; exactly 1 `action_executed`; 0 idempotency keys left in progress | one run on one laptop; not re-run by QA because it stops containers on the running stack. The Collector leg is not exercised (no Collector, R7). The LLM adapter is switched to a faulty adapter rather than its process being killed |
| No data races in the tested code | implemented | `go test -race ./...` with Postgres, as CI runs it | pass, no race reported (re-run 5 Dec on the merged code, including the restart test and the 6 Postgres store tests on Postgres 16) | finds races only in code paths the tests run |
| The AI reads proxy logs correctly | measured | `python3 scripts/ai_eval.py --runs 3 --report` | 13/13 correct on the first run; p50 3154 ms, p95 3612 ms (`docs/AI_EVAL.md`, 19:55 BST) | 13 cases over home Wi-Fi; latency varies with the link |
| Dependency vulnerabilities | measured | `govulncheck` in CI | **fails** on `main` (5 Dec): 4 standard-library vulnerabilities in the Go 1.26 toolchain: GO-2026-6859, GO-2026-6617, GO-2026-6613 (`net/http`) and GO-2026-6809 (`crypto/x509`); all are fixed in Go 1.26.11. No third-party module is affected | not fixed yet (needs a Go toolchain bump) |

## Not tested

- **Contract tests per port** (Part II, Section 19): partly covered. `backend/test/adapters/` has contract tests for the OTLP telemetry adapter and for the reasoning `fault` adapter and configuration swap. There is no shared suite run against every adapter of each port.
- **Replay tests on event history** (Part II): no test rebuilds an incident's state from its history and compares it. `TestReplayIsRecordedWithoutStateChange` covers idempotent request replay, which is something else.
- **Chaos test, Collector leg** (Part II): there is no OpenTelemetry Collector process (R7 is not built; telemetry is replayed from fixtures), so killing the Collector mid-incident is not tested. The worker, API-instance and LLM-adapter legs are covered by the chaos drill above.
- **Unit test for the remediation-failed guard:** it is covered only through scenario H. The other nine safety guards have direct unit tests (see "Unit tests per safety guard" above).
- **Load:** no load test or latency benchmark (the statement does not require one, §16).
