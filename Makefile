# CHA-BAGAN OPS AI: developer commands (owner M1).
# Needs only Docker. Go, Postgres and nginx all run in containers.
# Windows: run from Git Bash (make ships with Git for Windows / MinGW), or use scripts/dev.ps1.

SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c
export MSYS_NO_PATHCONV := 1   # stop Git Bash rewriting /app/... into C:/Program Files/Git/app/...

COMPOSE  := docker compose $(if $(wildcard .env),--env-file .env,) -f deploy/docker-compose.yml
GO_IMAGE := golang:1.26-alpine
GO_RUN   := docker run --rm -v "$(CURDIR)/backend":/src -v "$(CURDIR)/fixtures":/fixtures:ro -e FIXTURES_DIR=/fixtures/corrected -v chabagan-gomod:/go/pkg/mod -v chabagan-gocache:/root/.cache/go-build \
            -e GOFLAGS=-buildvcs=false -e SSL_CERT_DIR=/etc/ssl/certs:/src/certs -w /src

.DEFAULT_GOAL := help
.PHONY: help up down restart logs ps seed demo-reset smoke failover-demo chaos psql ai-eval ai-record test test-race test-integration test-ai-live lint lint-ci fmt clean

help: ## List the commands
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  \033[32m%-18s\033[0m %s\n", $$1, $$2}'

# ---- stack ----
up: ## Build and start nginx + api-1 + api-2 + worker + postgres (http://localhost:8080)
	$(COMPOSE) up -d --build
	@$(COMPOSE) ps --format "table {{.Service}}\t{{.Status}}"

down: ## Stop the stack (data is kept in the pgdata volume)
	$(COMPOSE) down

restart: ## Restart the API instances and the worker
	$(COMPOSE) restart api-1 api-2 worker

logs: ## Follow API and worker logs
	$(COMPOSE) logs -f --tail=50 api-1 api-2 worker

ps: ## Show service health
	$(COMPOSE) ps --format "table {{.Service}}\t{{.Status}}\t{{.Ports}}"

seed: ## Add the demo incidents if the database is empty
	$(COMPOSE) --profile tools run --rm seed /app/seed

demo-reset: ## Wipe the database, re-migrate, seed the demo incidents, restart the services
	$(COMPOSE) --profile tools run --rm seed /app/seed -reset
	$(COMPOSE) restart api-1 api-2 worker
	@echo "demo data reset; open http://localhost:8080"

smoke: ## End-to-end checks through nginx (run after demo-reset)
	python scripts/smoke_test.py

failover-demo: ## R17: stop api-1, show api-2 serving every request, bring api-1 back
	$(COMPOSE) stop api-1
	@for i in 1 2 3 4 5 6; do curl -s -o /dev/null -w "GET /api/incidents -> %{http_code} served by %header{x-instance}\n" \
	   http://localhost:8080/api/incidents || true; done
	$(COMPOSE) start api-1
	@echo "api-1 restarted; nginx re-adds it once it is healthy"

chaos: ## Chaos + concurrency drill: stop worker/api-1, fault the LLM, race executes; checks exactly-once in Postgres (writes docs/CHAOS_DRILL.md)
	python3 scripts/chaos_drill.py --report

psql: ## Open psql in the postgres container
	$(COMPOSE) exec postgres psql -U chabagan -d chabagan

# ---- AI (M3) ----
ai-eval: ## AI eval through nginx: correctness + measured latency, writes docs/AI_EVAL.md
	python scripts/ai_eval.py --runs 3 --report

ai-record: ## Capture correct live AI answers into config/ai-recordings.json (served when DEMO_MODE=true)
	python scripts/ai_eval.py --runs 2 --record

# ---- quality ----
test: ## Unit + HTTP + architecture tests (in Docker)
	$(GO_RUN) $(GO_IMAGE) go test -count=1 ./...

test-race: ## Tests with the race detector (needs cgo, so Debian-based image)
	$(GO_RUN) -e CGO_ENABLED=1 golang:1.26 go test -race -count=1 ./...

test-integration: ## Postgres integration tests (concurrency, append-only, SKIP LOCKED, leases)
	-docker rm -f chabagan-testpg >/dev/null 2>&1
	docker network create chabagan-test >/dev/null 2>&1 || true
	docker run -d --name chabagan-testpg --network chabagan-test -e POSTGRES_PASSWORD=test -e POSTGRES_DB=chabagan_test postgres:16-alpine >/dev/null
	@until docker exec chabagan-testpg pg_isready -U postgres -d chabagan_test >/dev/null 2>&1; do sleep 1; done
	$(GO_RUN) --network chabagan-test -e "TEST_DATABASE_URL=postgres://postgres:test@chabagan-testpg:5432/chabagan_test?sslmode=disable" \
	  $(GO_IMAGE) go test -count=1 -v ./internal/adapters/store/postgres/ && status=0 || status=$$?; \
	docker rm -f chabagan-testpg >/dev/null; exit $$status

test-ai-live: ## Live Claude API test (needs CLAUDE_API_KEY in .env)
	$(GO_RUN) --env-file .env $(GO_IMAGE) go test -count=1 -v -run TestLiveClaudeAPI ./internal/adapters/reasoning/claude/

lint: ## gofmt check + go vet
	$(GO_RUN) $(GO_IMAGE) sh -c 'test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }; go vet ./...'

lint-ci: ## golangci-lint (depguard hexagonal rule, gosec, errorlint, staticcheck), the same as CI
	$(GO_RUN) golangci/golangci-lint:v2.12-alpine golangci-lint run ./...

fmt: ## gofmt -w
	$(GO_RUN) $(GO_IMAGE) gofmt -w .

clean: ## Stop the stack AND delete the database volume
	$(COMPOSE) down -v
