# Chaos and concurrency drill

_Measured 2026-12-05 03:27 BST by `python scripts/chaos_drill.py --report` (`make chaos`) against `http://localhost:8080`, incident INC-0064. Result: **10/10 checks pass**._

Section 19 asks for a chaos test that kills the worker, the Collector and the LLM adapter mid-incident with no action lost or duplicated. The drill stops the worker and one API instance, switches the reasoning port to the fault adapter, races concurrent executes and replays, then reads the outcome back from Postgres.

| Area | Expectation | Result | Observed |
|---|---|---|---|
| concurrency | 12 different keys race the same execute: one executes; every other is refused (409) or given the original outcome | PASS | 1 executed, 11 refused (CONCURRENT_UPDATE), 0 answered as replays; first attempts 200: 1, 409: 10, 429: 1 |
| concurrency | 200 concurrent retries with the winner's key all replay the stored response | PASS | 200/200 replayed=true in 21.3s at concurrency 40; first attempts 200: 14, 429: 186; served by api-1, api-2 |
| chaos | LLM adapter faulty mid-incident: the reading is still answered, decided without the model | PASS | HTTP 200 decided by rules |
| chaos | worker down: the incident's events wait in the outbox (queued, not lost) | PASS | outbox for INC-0064: {'done': 6, 'pending': 1} |
| chaos | worker down: the dead-man's switch fires (a silent worker is an alert) | PASS | firing=True after a 32s heartbeat gap |
| exactly once | worker back: every queued event delivered, none dead, none written twice | PASS | outbox for INC-0064: {'done': 7}; duplicate messages 0 |
| exactly once | Postgres: the rollback was executed exactly once | PASS | action_executed 1, action_replayed 200 (replays recorded, never re-run) |
| exactly once | no idempotency key left in progress after the instance stop | PASS | 8 keys for this run, 0 in progress |
| lifecycle | after the chaos the incident is verified by the server and closed by a human | PASS | verification HTTP 201, closure HTTP 201 -> RESOLVED |
| latency 14B | reads stay fast and error-free under steady concurrent load | PASS | GET /api/incidents through nginx, 8 concurrent clients, 40 req/s for 15s (600 requests): p50 6.2 ms, p95 8.1 ms, p99 10.1 ms, max 16.9 ms; 600/600 200 (200: 600) |

## Notes

- INC-0064: scenario A, rollback INC-0064-rollback-v3 approved, status EXECUTING, version 6
- worker stopped (0.2s)
- reasoning adapter live -> fault (HTTP 200)
- api-1 stopped: nginx must serve every request from api-2
- There is no separate OpenTelemetry Collector process in this stack (telemetry is replayed from fixtures), so the Collector leg of the chaos test is not exercised; the worker, an API instance and the LLM adapter are.
- 429 answers are the rate limiter doing its job (5 writes/s per user per instance, 50 r/s per IP at nginx); the client retries them with the same Idempotency-Key.

## Latency (14B)

- GET /api/incidents through nginx, 8 concurrent clients, 40 req/s for 15s (600 requests): p50 6.2 ms, p95 8.1 ms, p99 10.1 ms, max 16.9 ms; 600/600 200 (200: 600)
