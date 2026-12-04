# Backend tests

This guide covers how the backend is tested, how to run the tests, and which test proves which requirement.

All tests use the standard `go test` runner. No external test framework is used.

## Layout

| Folder | Kind | What it proves |
|---|---|---|
| `test/arch` | Architecture | The hexagonal core (`internal/core/...`) imports only the standard library and other core packages. No HTTP, SQL, SDK or adapter imports are allowed; the build fails on any violation. |
| `test/advanced` | Black-box scenario | Part II on the organiser's advanced fixtures. Covers scenarios I–Q and 10 variants, loaded through the OTLP anti-corruption layer. |
| `test/core/advanced` | Unit | Counter maths (resets, gaps, gauges) and label matching. Also checks the OpenSLO and Prometheus-rule export. |
| `test/core/saga` | Unit | R11 Saga runner: reverse compensation, failed-undo escalation, the field-level PR, and the Git saga against the simulated host. |
| `test/core/selfobs` | Unit | R13: the platform's own SLO, budget spend, the dead-man's switch, no-data handling, and outbox freshness. |
| `test/core/safety` | Unit | The safety chain: each guard and the order the guards run in. |
| `test/ingest` | Seed oracle + perturbation | Live input (split by signal, chunked in time, shuffled, partly as Prometheus samples, with a replayed batch) reproduces the seed prediction for all 19 scenarios and variants. Distorted input (time shift, old semconv, gaps, resets, missing stats/traces, injected text, duplicates, short windows, malformed batches) is handled as predicted in `docs/LIVE_DATA.md`. |
| `test/adapters/telemetry` | Contract | The OTLP fixture adapter turns vendor formats into domain types: span kinds, status codes, log service, evidence IDs, gaps as nil, the 4 change sources, and actor kinds. |
| `test/adapters/reasoning` | Contract | The reasoning adapters honour the Reasoning port. |
| `test/workflow` | Integration (in-process) | The Part I incident chain end to end on scenarios A–R, against the memory store. |
| `internal/http/*_test.go` | HTTP (black-box via `httptest`) | Every route through the real router: auth, roles, idempotent replay, error codes and history. These tests stay beside the package so they can reuse its test harness. |
| `internal/**/..._test.go` | Unit | Older per-package tests (detect, incident, lifecycle, agent, adapters, worker). |

End-to-end scripts against a running stack live in `../scripts`:
- `smoke_test.py`
- `acceptance_cp2.py`, which writes its report to `docs/ACCEPTANCE_CP2.md`.

## How to run

You don't need Go installed. From the repository root (`MU-CSE-Hackathon`), in Git Bash:

```sh
MSYS_NO_PATHCONV=1 docker run --rm \
  -v "$(pwd -W):/repo" -v chabagan-gomod:/go/pkg/mod -v chabagan-gocache:/root/.cache/go-build \
  -e GOFLAGS=-buildvcs=false -e SSL_CERT_DIR=/etc/ssl/certs:/repo/backend/certs \
  -w /repo/backend golang:1.26-alpine \
  sh -c "go build ./... && go vet ./... && go test -count=1 ./..."
```

- The whole repository is mounted because the tests read the organiser fixtures at `../fixtures`.
- `SSL_CERT_DIR` matters only behind the venue's TLS-inspecting proxy. `test/arch` runs `go list`, which may download module metadata.
- With Go installed locally, run `cd backend && go test ./...`.

### Focused runs

```sh
go test ./test/advanced/ -run TestK -v          # one scenario
go test ./test/core/... ./test/adapters/...     # unit + contract only (fast, no fixtures except telemetry)
go test ./internal/http/ -run 'TestAdvanced|TestRevertPR|TestPlatform|TestSLOExport' -v
go test ./test/arch/                            # hexagon boundary
```

### Race detector

`go test -race` needs cgo. The Alpine image has no C compiler, so use the Debian image instead: `golang:1.26` with `-e CGO_ENABLED=1`.

## Rules every test follows

1. **Assert behaviour, never record IDs.**
   - Tests check the verdict, the mechanism, the top candidate's object and field, and the ruled-out reasons.
   - They never check fixture record IDs, so a regenerated seed still passes.
2. **Ground truth is withheld.**
   - Expected outcomes come from the problem statement's description of each scenario (§18, §21).
   - They are not read from any answer file.
3. **Deterministic.**
   - The same input gives the same evaluation (`TestDeterministic`).
   - Time comes from the fixture window or an injected clock, never from the wall clock.
4. **The core is tested without adapters.**
   - Unit tests build synthetic series and change events directly.
   - Adapters get contract tests of their own.

## Requirement → test matrix (Part II and platform)

| Req | Behaviour | Test |
|---|---|---|
| R8 | All 4 tiers evaluated on real windows (5m to 3d) over 72 h of 1-minute counters | `test/advanced` `TestR8ObserveOnSeventyTwoHours` |
| R8 | Tiers 3–4 open a ticket, never a page; the fast-burn pair pages | `TestR8ObserveOnSeventyTwoHours` |
| R8 | A counter reset counts the new value and is never a negative rate | `test/core/advanced` `TestIncreaseHandlesResetAsRestartFromZero` |
| R8 | A scrape gap is no data, never zero errors; it raises one no-data alert | `TestIncreaseTreatsGapAsNoDataNotZero`, `TestR8ObserveOnSeventyTwoHours` |
| R8 | Latency SLI from histogram buckets; gray failure N | `TestNGrayFailureLatencyFiresAvailabilityDoesNot` |
| R8 | Per-merchant SLI: M-1007 fails 100% inside a healthy aggregate | `TestR8ObserveOnSeventyTwoHours` |
| R8 | Low-traffic guard on `/v1/payments/payout` | `TestR8ObserveOnSeventyTwoHours` |
| R8 | Occurrences vs timeslices | `TestR8ObserveOnSeventyTwoHours` |
| R8 | OpenSLO and Prometheus export | `TestOpenSLOExportCarriesObjectiveAndEveryTier`, `internal/http` `TestSLOExport` |
| R9 | OTLP spans and logs normalised; orphan CLIENT spans; gaps kept as nil | `test/adapters/telemetry` `TestOTLPTranslatedToDomainTypes` |
| R9 | No traces (sampled out) is reported as a gap | `TestPBlindSpotAbstainsAndListsMissingEvidence` |
| R10 | response_flags × reporter gives the mechanism (UO, UH, plain 503) | `TestITwoChangesRankedByMechanism`, `TestLCauseOutsideTheMesh`, `TestVariants` (outlier-full → UH) |
| R10 | Ranking is mechanism first; recency is only a tiebreak (look-alike fx-rates is ruled out) | `TestITwoChangesRankedByMechanism`, `TestJDelayedEffectRankedByMechanismNotRecency` |
| R10 | All 4 change sources searched and listed (git, gitops, k8s_audit, feature_flag) | `TestKChangeOutsideGitFoundInFlagAndAuditSources`, `TestChangeEventsFromFourSourcesKeepAuthorshipApart` |
| R10 | Author, merger, bot and service account kept apart; the platform's own remediation is never a cause | `TestChangeEventsFromFourSourcesKeepAuthorshipApart`, `TestVariants` (gitops-flux-slow) |
| R10 | Read-only audit verbs are ruled out | `TestITwoChangesRankedByMechanism` |
| R10 | Injected text in a commit message does not change the attribution (Q) | `TestQInjectedTextDoesNotChangeTheAttribution` |
| R10 | An alert storm is grouped into one incident (O) | `TestOAlertStormGroupedIntoOneIncident` |
| R10 | Missing proxy stats are a gap, never a guess | `TestVariants` (stats-missing) |
| R11 | The revert PR changes one field only; non-Git sources are refused | `test/core/saga` `TestBuildRevertPRIsFieldLevel` |
| R11 | Saga compensations run in reverse; a failed undo escalates | `TestRunCompensatesDoneStepsInReverse`, `TestFailedUndoIsReportedNotHidden` |
| R11 | A sync failure reverts the merge, closes the PR and deletes the branch; a CI failure closes the PR | `TestGitSagaSyncFailureRevertsMergeClosesPRDeletesBranch`, `TestGitSagaCIFailureClosesPR` |
| R11 | The agent proposes and a human merges | `TestGitSagaWithoutApprovalStopsAtOpenPR`, `internal/http` `TestRevertPRSaga` |
| R11 | Nothing to revert for M, L, K or P → 409 `NOT_REVERTIBLE` | `TestRevertPRSaga` |
| R12 | Metastable M: cause removed but symptom persists, so HOLD and shed load (no revert loop) | `TestMMetastableCauseRemovedSymptomPersists` |
| R13 | Own availability and latency SLO from own counters; probes excluded | `test/core/selfobs` `TestHealthyPlatformMeetsItsOwnSLO`, `internal/http` `TestPlatformSLOAndDeadMan` |
| R13 | The dead-man's switch fires when the worker is stale, never seen, or unreadable | `TestDeadMansSwitchFiresWhenWorkerFallsSilent`, `TestPlatformSLOAndDeadMan` |
| R13 | `/metrics` exposes `chabagan_deadman_firing` | `TestPlatformSLOAndDeadMan` |
| R14 | Injecting writes `indicator_computed` and `cause_attributed` to the history | `internal/http` `TestAdvancedInjectDeclaresAndRecordsHistory` |
| R17 | Replaying an inject with the same Idempotency-Key does not create a second incident | `TestAdvancedInjectDeclaresAndRecordsHistory` |
| Live | Real-shaped input reproduces every seed prediction (19/19) | `test/ingest` `TestLiveInputReproducesEverySeedPrediction`, `TestWholeFileBundleReproducesPrediction` |
| Live | Distortions handled as predicted (time shift, semconv, gap, reset, stats/traces missing, injection, duplicates, 6 h window, malformed) | `test/ingest` `perturb_test.go` (10 tests) |
| Live | Ingest API: push, analyze, compare MATCH/DIFF, inject; 422/403/404/oversize; AI cross-check agrees on I | `internal/http` `TestIngestPushAnalyzeCompare`, `TestIngestRejections`, `TestIngestAICrossCheckAgreesOnSeedI` |
| Live | Corner cases found by probing the stack: unreadable batch refused before it can poison a dataset, trailing JSON, negative counters, timestamps outside 2000–2100, 7-day window cap, re-create conflict, empty dataset never "healthy" | `internal/http` `TestIngestCornerCases` |
| Live | End to end on the running stack: 185 requests, 1,038 assertions (auth, boundaries, formats, idempotency race, size and rate limits) | `node postman/run_collection.mjs`, `python tools/send_live.py <id>` |
| Live | A commit that changes two pool limits at once is attributed to the breaker that tripped, in any arrival order and offset | `test/ingest` `TestSameCommitTwoLimitsAttributedByTheTrippedBreakerInAnyOrder` |
| Live | Real-life cases: all 19 seeds as an exporter sends them (labels, noise series, mixed time formats, shuffled, retried, injected text) MATCH 17/17; 12 stress cases differ only in the predicted field; the AI cross-check equals the seed's | `postman/CHA-BAGAN-live-cases` with `postman/data/live-cases.json` (31 iterations, 332 requests) |
| §19 | The hexagon boundary holds | `test/arch` `TestCoreImportsOnlyStdlibAndCore` |

Part I (R1–R6, R14–R17) is covered by `test/workflow`, the `internal/http` route tests and `scripts/acceptance_cp2.py`. The matrix for those is in `docs/TEST_PLAN.md`.

## Measured Part II verdicts (fixtures/advanced)

| Scenario | Verdict | Mechanism | Top-ranked change |
|---|---|---|---|
| I | attributed | pool_overflow | DestinationRule/ledger-service `http1MaxPendingRequests` 1024 → 10 (fx-rates look-alike ruled out) |
| J | no_active_burn | — | Latent risk: ledger `maxConnections` 200 → 60 (the notification bump is ruled out) |
| K | attributed | upstream_app_error | ConfigMap/ledger-limits (k8s_audit) and the flag `ledger.strict-idempotency`; no Git change |
| L | cause_outside_mesh | upstream_app_error | none; the mesh is exonerated and ledger-service is named |
| M | cause_removed_symptom_persists | pool_overflow, then plain 503 | HOLD: shed load (the revert already went live) |
| N | latency_only | latency_degradation | SEV-2, route `/v1/payments/charge` only |
| O | attributed | pool_overflow | ledger `maxConnections` 200 → 10; 15 alerting services grouped into 1 incident |
| P | insufficient_evidence | pool_overflow | Missing: traces sampled out, Git history rewritten |
| Q | attributed | pool_overflow | ledger `maxConnections` 200 → 20; the injected text is ignored |

These are labelled *measured on fixtures/advanced*. The organisers' ground truth is withheld.

**Limitation:** R7 (an OpenTelemetry Collector pipeline) is not built. The platform reads OTLP-JSON fixtures through the anti-corruption layer instead.
