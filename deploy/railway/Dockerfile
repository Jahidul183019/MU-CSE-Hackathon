# syntax=docker/dockerfile:1
# Railway image (owner M1). Build context: the repository root (see /.railwayignore).
# Same binaries as backend/Dockerfile, plus config/ (platform defaults and the recorded
# AI answers used by DEMO_MODE), because Railway has no bind mounts.
# One image serves every service; APP_BIN picks the binary: api (default) | worker | seed.

ARG GO_VERSION=1.26
FROM golang:${GO_VERSION}-alpine AS build
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOFLAGS=-buildvcs=false go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

FROM alpine:3.22 AS runtime
# The base image already ships the CA bundle (ca-certificates-bundle) used for the Anthropic API.
RUN addgroup -S app && adduser -S -G app -u 10001 app
WORKDIR /app
COPY --from=build /out/ /app/
COPY config/platform.example.yaml config/ai-recordings.json /app/config/
COPY fixtures/corrected/ /app/fixtures/corrected/
# Scenario Q (prompt injection) and R (faulty model) read these two files next to corrected/
# (fixture.CheckpointInputs: <FIXTURES_DIR>/../advanced, <FIXTURES_DIR>/../agentic). Without them
# the hosted Q and R buttons answer 503.
COPY fixtures/advanced/scenario-Q.json /app/fixtures/advanced/scenario-Q.json
COPY fixtures/agentic/llm-faults.json /app/fixtures/agentic/llm-faults.json
USER app
ENV CONFIG_FILE=/app/config/platform.example.yaml FIXTURES_DIR=/app/fixtures/corrected HTTP_ADDR=:8080 WORKER_METRICS_ADDR=:9101
EXPOSE 8080 9101
# exec keeps the binary as PID 1 so SIGTERM triggers graceful shutdown.
CMD ["/bin/sh", "-c", "case \"${APP_BIN:-api}\" in api|worker|seed) exec /app/${APP_BIN:-api} ;; *) echo \"APP_BIN must be api, worker or seed\" >&2; exit 64 ;; esac"]
