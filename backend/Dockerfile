# syntax=docker/dockerfile:1
# One image holds every backend binary: /app/api, /app/worker and /app/seed.
# Compose runs it as api-1, api-2, worker and (on demand) seed.

ARG GO_VERSION=1.26
FROM golang:${GO_VERSION}-alpine AS build
WORKDIR /src

# Optional: trust local TLS-inspection roots (antivirus or a corporate proxy) while
# downloading modules. Put *.crt files in backend/certs/ (gitignored). They are used in
# this build stage only and never reach the runtime image.
COPY certs/ /usr/local/share/ca-certificates/extra/
RUN if ls /usr/local/share/ca-certificates/extra/*.crt >/dev/null 2>&1; then \
      cat /usr/local/share/ca-certificates/extra/*.crt >> /etc/ssl/certs/ca-certificates.crt; fi

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOFLAGS=-buildvcs=false go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

FROM alpine:3.22 AS runtime
# Busybox wget (already in alpine) serves the container health checks. Runs as non-root.
RUN addgroup -S app && adduser -S -G app -u 10001 app
WORKDIR /app
COPY --from=build /out/ /app/
USER app
EXPOSE 8001 8002 9101
CMD ["/app/api"]
