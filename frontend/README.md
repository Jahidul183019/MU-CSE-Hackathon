# CHA-BAGAN OPS AI: web console

The incident commander's screen for the Kolapata Pay service mesh. It shows what users actually
see at the edge, why the platform believes a change caused it, what it proposes, which safety check
allowed or stopped each action, and who decided.

## Run it

```bash
cd frontend
npm ci
npm run dev                         # http://localhost:5173, proxies /api to http://localhost:8080
VITE_API_PROXY=http://localhost:8001 npm run dev   # proxy to one API instance directly
```

`VITE_API_MODE` picks the data source:

| Value | Behaviour |
|---|---|
| `auto` (default) | Probes `/api/readyz` on page load. Uses the live API when it reports ready, otherwise the preview adapter |
| `live` | Always the platform API behind `/api` |
| `preview` | The in-browser adapter over the corrected organiser fixtures; no backend needed |

The header always says which one is in use ("Preview: organiser fixtures" or "Live API · api-1").

For a separate Vercel frontend and Render backend, set Vercel's `VITE_API_MODE=live` and
`VITE_API_BASE_URL` to the Render API origin (for example, `https://your-service.onrender.com`).
Set Render's `CORS_ALLOWED_ORIGINS` to the exact Vercel origin (comma separated for more than one);
the backend sends CORS headers only to those origins. Without `VITE_API_BASE_URL`, the build calls
`/api` on its own origin, and a Vercel rewrite can forward it to the API instead.
Live mode supports platform readiness, incident listing and detail, per-incident history, verification, and closure. Scenario Lab replays baseline fixtures through the Go detector and displays a result even when no incident is created. The SLO editor saves the versioned policy and shows the server-recomputed result. On a fixture incident, the proxy log reader displays the model, recorded-answer, or rules provenance and links the result to the source log IDs. Writes use the selected backend demo account, bearer authentication, and idempotency keys. Configuration-change attribution, approvals, remediation execution, and agent controls remain fixture-preview workflows.

## Checks

```bash
npm run build        # type-check and production build
npm run lint         # oxlint
npm run e2e          # Playwright: cases A-H, RBAC 403, kill switch, SLO recompute, 404
E2E_BASE_URL=http://localhost:8080 npm run e2e   # the same suite against the running stack
npm run preview-data # rebuild src/api/preview/fixtures.generated.json from fixtures/corrected
```

## Screens

| Route | Purpose | Requirements |
|---|---|---|
| `/` | Open incidents, the one that needs attention, and how the platform decides | R1-R6 |
| `/incidents/:id` | Observe, Attribute, Decide and act, Verify and close, Agent trajectory, History | R1-R6 |
| `/lab` | Replay scenarios A-H; reset fixture state in preview mode | R1 live; R1-R6 preview |
| `/slo` | Objective, window, exclusions and burn policy; saving recalculates the selected observation | R1 |
| `/audit` | Every decision, refusal, replay and correction with its principal | R4, R6 |

## How it is built

- React 19, TypeScript, Vite 8, React Router 7, TanStack Query (2 s polling, which scales predictably behind nginx).
- Tailwind CSS v4 with shadcn/ui (Radix) components, Motion for state changes, Recharts for the one time series, lucide icons.
- IBM Plex Sans and Mono, served from the app (no third-party font requests, so the CSP stays `'self'`).
- `src/api/client.ts` is the only place that talks to the platform. Every mutating call sends an
  `Idempotency-Key`; an action resubmission reuses the same key, so a second click is a replay.
- `src/api/preview/engine.ts` implements the statement's rules over the fixture aggregates
  (exclusions, two-window burn ladder, flag x reporter attribution, the 8-step safety chain,
  lifecycle transitions, idempotent replay, verified closure). It holds no per-scenario answers.
  It is a stand-in for the API while the backend is built, and it loads only in preview mode.
- Status colours are reserved for state and always come with an icon and a label.

## Deployment

The backend Compose stack serves the React production build through its nginx load balancer:

```bash
npm --prefix frontend ci
npm --prefix frontend run build
FRONTEND_DIST=../frontend/dist docker compose -f deploy/docker-compose.yml up -d --build
```

Open `http://localhost:8080`. The optional `frontend/Dockerfile` also packages the build with the same nginx configuration.
