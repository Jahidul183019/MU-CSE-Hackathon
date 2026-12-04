# Security plan

> Generated from `prompts/FINAL_PLAN.md` (the approved master plan). Edit the master plan first, then regenerate this file.

## 16. Security plan
### 16.1 Threat model (STRIDE-lite) and controls
| Threat | Where | Control (implemented in code) |
|---|---|---|
| Prompt injection via telemetry or commit text | LLM input | Untrusted-data blocks, injection detector (flag + record), tools only via allowlist, policy decided outside the model (Q) |
| Malicious or faulty model output | LLM output | JSON-schema validation, evidence-ID existence check, action vocabulary, autonomy-escalation rejection, budgets (R) |
| Unauthorised action / role spoofing | API | Seeded demo users with signed short-lived tokens (HS256); server-side permission matrix (approver = platform engineer); 403 names the required role |
| Double execution / replay | actions | UNIQUE idempotency key, outbox, `SKIP LOCKED` |
| Secret leak | repo, logs | `.env` gitignored, `.env.example` placeholders, gitleaks pre-commit + CI, API key only in the Go backend, LLM request logs redacted |
| SQL injection | DB | `sqlc` / pgx parameterised queries only |
| XSS from log/commit text | UI | React escaping, **no `dangerouslySetInnerHTML`** for telemetry, CSP header in nginx |
| SSRF | LLM adapter, tools | LLM base URL fixed by config; agent tools take no URL arguments |
| DoS on our API | edge | nginx `limit_req`, body size limit, Go `ReadHeaderTimeout` and handler timeouts |
| Audit tampering | history | App DB role has INSERT only on `history_events` (REVOKE UPDATE/DELETE) |
| Acting blind | remediation | Fail-closed when the DB or audit is unreachable; labelled read-only mode |
| Supply chain | deps, images | Pinned versions, govulncheck, `npm audit --omit=dev`, trivy image scan |
| Destructive remediation | agent | Irreversible actions are absent from the tool allowlist; dry-run first; L2 approval |

### 16.2 Security testing (tools and schedule)
| When | Tool | Command | Owner |
|---|---|---|---|
| Every commit | gitleaks (pre-commit + CI) | `gitleaks protect --staged` | all |
| Every PR | golangci-lint (gosec, depguard), `go test -race`, `npm run lint && npm run build` | CI | all |
| 00:00 and 06:00 | govulncheck, npm audit, trivy | `govulncheck ./...` · `npm audit --omit=dev` · `trivy fs .` · `trivy image chabagan-api` | M3 |
| ~02:30 (scan 1), ~06:00 (scan 2) | **Strix** (Apache-2.0, AI pentest agent, needs Docker) | `STRIX_TELEMETRY=0 strix -n --target <fresh-clone-dir> --target http://host.docker.internal:8080 --scan-mode quick --max-budget 5 --fail-on high` | M3 |
| P2, if time and RAM allow | **ARTEX** (AGPL-3.0, self-hosted autonomous pentest, Go + Postgres + sandbox, needs Docker Desktop overlay on Windows) | run from its own checkout **outside our repo**; target only our local stack; keep `ARTEX_SANDBOX=required` and token/turn budgets | M3 |
| Optional | OWASP ZAP baseline | `zap-baseline.py -t http://host.docker.internal:8080` | M3 |

**Rules for using Strix and ARTEX:**
- Scan **only our own app** (both tools are "authorized use only").
- Strix mounts a local directory **writable**, so scan a **fresh clone copy**, never the working repo.
- Point Strix's LLM at the Meta API in LiteLLM format: `STRIX_LLM=openai/<meta-model>`, with `LLM_API_BASE` and `LLM_API_KEY`. Cap spend with `--max-budget`.
- Never vendor ARTEX code (AGPL); use it only as an external tool.
- Record each tool and version in the README Credits.

**Results:** go in `security/reports/` (Strix `strix_runs/*`, labelled *measured* with time and commit). Each finding is fixed or listed as a known limitation in `docs/SECURITY.md`.

**Design ideas we borrow (credited as inspiration, not code).** ARTEX marks a finding "verified" only when bound evidence supports it. It also uses approval gates,
token and turn budgets, an **untrusted-output boundary** and human takeover. These map one-to-one onto our R15/R16 design: evidence-ID validation, L2 approvals,
budgets, untrusted-data blocks, take-over. That gives a strong line for judges: *"we built our agent's guardrails the way security agents guard themselves."*
