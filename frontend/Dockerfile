# Cha-Bagan Ops web edge: the React build served by nginx, which also load-balances /api.
# Build context is the repository root, because the edge config lives in deploy/nginx:
#   docker build -f frontend/Dockerfile -t cha-bagan-ops-edge .

# Debian-based build stage: the TypeScript 7, Rolldown and Tailwind native binaries all ship for glibc.
FROM node:22-bookworm-slim AS build
WORKDIR /app/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
# auto: use the live API when /api/readyz reports ready, otherwise use the bundled fixtures.
ARG VITE_API_MODE=auto
ENV VITE_API_MODE=${VITE_API_MODE}
RUN npm run build

FROM nginx:1.27-alpine
COPY deploy/nginx/nginx.conf /etc/nginx/nginx.conf
COPY --from=build /app/frontend/dist /usr/share/nginx/html
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/lb-healthz >/dev/null || exit 1
