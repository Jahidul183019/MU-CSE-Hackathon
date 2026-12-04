# ADR 0003: Hexagonal core with a composition root; adapters swapped by config
- **Status:** accepted (mandatory per statement §19)
- **Decision:**
  - `internal/core/**` imports only the standard library and its own packages.
  - Ports are Go interfaces (MetricsQuery, LogQuery, TraceQuery, ChangeEvent, Remediation, Reasoning, Notification, AuditStore, Clock; driving: IncidentCommand).
  - `cmd/api` and `cmd/worker` wire adapters from `config/platform.yaml`. `PUT /api/adapters/{port}` swaps one live and propagates it to every process via Postgres LISTEN/NOTIFY.
  - `depguard` and `test/arch` fail the build on a boundary violation.
- **Consequences:** fixture and live telemetry adapters are interchangeable; tests run the core without HTTP, DB or LLM; there is a small amount of wiring boilerplate.
