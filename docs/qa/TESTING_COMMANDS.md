# Testing commands

Run everything from the repo root. You only need Docker: the Go tests and lint run in containers.
`make help` lists every target. Use `python3` (there is no `python` on this laptop).

## 1. Start the stack (needed for sections 4–6)

```bash
make up            # nginx + api-1 + api-2 + worker + postgres on http://localhost:8080
make demo-reset    # wipe the database, re-seed the demo incidents, restart the services
make ps            # check that every service is healthy
```

`make up` rebuilds the images from the branch you are on. Run it from `main`, or the stack serves old code (agent endpoints return 501).

## 2. Go tests (backend)

```bash
make test               # unit + HTTP + architecture tests (all backend/**/*_test.go)
make test-race          # the same tests with Go's race detector
make test-integration   # Postgres integration tests (starts and removes a temporary Postgres)
make test-ai-live       # live AI API test; SKIPs unless the key is in .env (main: CLAUDE_API_KEY)
```

Statement Section 13 checks (exclusions, cause links, rephrasing, AI failure). Results are in `docs/RULES_OF_EVIDENCE.md`:

```bash
cd backend && go test -v -run 'Exclusion|EveryCause|Rephrased|ControlledAI|NoAttribution' ./test/workflow/
```

Safety guards, one unit test per guard (Part II, Section 19):

```bash
cd backend && go test -v ./test/core/safety/
```

Section 19 replay tests on event history, the telemetry ports and evidence by query, and the three R13 alerts:

```bash
cd backend && FIXTURES_DIR=$PWD/../fixtures/corrected go test -v -run 'HistoryReplay' ./test/workflow/
```

```bash
cd backend && go test -v -run 'TestQueryAdapterAnswersTheFourPorts|TestEvidenceByQuery' ./test/adapters/telemetry/ ./internal/http/
```

```bash
cd backend && go test -v -run TestSelfAlertsFireAndClear ./test/core/
```

Error budget survives a restart (needs Postgres; `make test-integration` does not run this package):

```bash
docker run -d --rm --name chabagan-p1pg -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=test -e POSTGRES_DB=chabagan_test postgres:16-alpine
```

```bash
cd backend && TEST_DATABASE_URL="postgres://postgres:test@127.0.0.1:55432/chabagan_test?sslmode=disable" go test -v ./test/persistence/
```

```bash
docker stop chabagan-p1pg
```

Run a single package or test (needs Go 1.26 installed locally):

```bash
cd backend && go test -v ./internal/core/lifecycle/
```

```bash
cd backend && go test -v -run TestName ./internal/http/
```

## 3. Lint and static checks

```bash
make lint      # gofmt check + go vet
make lint-ci   # golangci-lint (depguard, gosec, staticcheck), the same as CI
```

```bash
cd frontend && npx oxlint
```

## 4. End-to-end smoke test (stack must be running)

```bash
python3 scripts/smoke_test.py   # through nginx on :8080 (`make smoke` needs `python`; this laptop only has python3)
```

## 5. Acceptance run and AI eval (stack must be running)

```bash
python3 scripts/acceptance_cp2.py --report  # scenarios A–H, Q, R; writes docs/ACCEPTANCE_CP2.md
python3 scripts/ai_eval.py --runs 3 --report  # AI correctness + latency; writes docs/AI_EVAL.md
```

`scripts/acceptance_cp2.py` is on `main` only. It is not on the `qa-testing-and-presentation` branch.
Run the AI eval on its own, not straight after the smoke or acceptance run, or the API's rate limiter answers some cases with 429.

## 6. Playwright UI tests

```bash
cd frontend && npm install && npx playwright install chromium   # first time only
```

```bash
cd frontend && npm run e2e                                       # builds and serves the UI itself, no backend needed
```

```bash
cd frontend && E2E_BASE_URL=http://localhost:8080 npm run e2e    # against the running stack
```

## 7. Fixture and test-case checks

```bash
python3 tools/check_fixtures.py   # fixtures match the statement
python3 tests/check_cases.py      # test cases match the fixtures
```

```bash
python3 tools/make_fixtures.py --out /tmp/regen && diff -r fixtures /tmp/regen   # fixtures are reproducible
```

## 8. Failover demo (R17)

```bash
make failover-demo   # stops api-1, shows api-2 serving every request, brings api-1 back
```

## 9. CI

Every push and pull request runs `.github/workflows/backend.yml` (gofmt, vet, `-race` tests with Postgres, golangci-lint, govulncheck, gitleaks, and the Compose stack + smoke test) and `.github/workflows/fixtures.yml`.

```bash
gh run list --limit 5   # latest CI results
```

## Before the judges

```bash
git switch main && make up && make demo-reset && make test && python3 scripts/smoke_test.py
```
