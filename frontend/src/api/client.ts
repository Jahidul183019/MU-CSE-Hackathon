// Platform API client.
//
// live    -> the Go API behind nginx, same origin, under /api (FINAL_PLAN.md section 12)
// preview -> the in-browser preview adapter built from the organiser fixtures
// auto    -> live when /api/readyz confirms a ready backend, otherwise preview
//
// Every mutating call carries an Idempotency-Key, so nginx may retry it on another
// instance and a double click never applies a side effect twice.
import { ApiError } from './errors'
import { SCENARIO_SUMMARY } from './scenario-copy'
import { backendRoles, historyEvent, incidentSummary, type AttributionPreview, type BackendHistory, type BackendIncident, type BackendIncidentView, type BackendObservation, type BackendUser, type BlastRadius, type ClosureInput, type FixtureAgentInput, type FixtureWorkflowInput, type FixtureWorkflowStep, type GuardrailCheck, type RecoveryPlanView, type VerificationInput } from './backend'
// The preview engine and its fixtures load only when preview mode is used.
const engine = () => import('./preview/engine').then((m) => m.previewApi)
const apiBaseUrl = ((import.meta.env.VITE_API_BASE_URL as string | undefined) ?? '').replace(/\/+$/, '')
export const apiUrl = (path: string) => `${apiBaseUrl}/api${path}`
import type {
  ActionResult,
  AutonomyLevel,
  HistoryEvent,
  Incident,
  IncidentSummary,
  Indicator,
  PlatformStatus,
  Role,
  ScenarioInfo,
  SloConfig,
} from './types'

export type ApiMode = 'live' | 'preview'

export interface Actor {
  name: string
  role: Role
}

export interface ScenarioReplay {
  scenario: string
  indicator: Indicator
  routes?: BackendObservation['routes']
  reason: string
  incident: IncidentSummary | null
}

export const fixtureActionKey = (incident: string, action: string, role: Role) => `fixture:${incident}:${action}:${role}`

export interface PlatformApi {
  mode: ApiMode
  backend?: {
    users(): Promise<BackendUser[]>
    observation(scenario: string): Promise<BackendObservation>
    previewAttribution(id: string, version: number, actor: Actor): Promise<AttributionPreview>
    incident(id: string): Promise<BackendIncidentView>
    plan(id: string): Promise<RecoveryPlanView>
    blastRadius(id: string): Promise<{ blast_radius: BlastRadius }>
    evidence(id: string): Promise<{ records: object[] }>
    verification(id: string, input: VerificationInput, actor: Actor): Promise<void>
    closure(id: string, input: ClosureInput, actor: Actor): Promise<void>
    fixtureWorkflow(id: string, step: FixtureWorkflowStep, input: FixtureWorkflowInput, actor: Actor): Promise<{ incident: BackendIncident; replayed?: boolean }>
    guardrailCheck(scenario: 'Q' | 'R', actor: Actor): Promise<GuardrailCheck>
    runAgent(id: string, input: FixtureAgentInput, actor: Actor): Promise<HistoryEvent>
  }
  status(): Promise<PlatformStatus>
  scenarios(): Promise<ScenarioInfo[]>
  injectScenario(id: string, actor: Actor): Promise<ScenarioReplay>
  incidents(): Promise<IncidentSummary[]>
  incident(id: string): Promise<Incident>
  slo(): Promise<SloConfig>
  updateSlo(config: SloConfig, actor: Actor): Promise<SloConfig>
  decideAttribution(id: string, decision: 'confirmed' | 'rejected' | 'corrected', note: string, actor: Actor): Promise<Incident>
  approve(id: string, actionId: string, decision: 'approved' | 'rejected', note: string, actor: Actor): Promise<Incident>
  submitAction(id: string, actionId: string, actor: Actor, asAgent: boolean): Promise<ActionResult>
  verify(id: string, actor: Actor): Promise<Incident>
  close(id: string, note: string, actor: Actor): Promise<Incident>
  setAutonomy(level: AutonomyLevel, actor: Actor): Promise<PlatformStatus>
  setKillSwitch(on: boolean, actor: Actor): Promise<PlatformStatus>
  audit(incidentId?: string): Promise<HistoryEvent[]>
  reset(): Promise<void>
}

// ---------- Live adapter ----------

let lastInstance: string | null = null
export const getLastInstance = () => lastInstance

const newKey = () => (typeof crypto !== 'undefined' && 'randomUUID' in crypto ? crypto.randomUUID() : `${Date.now()}-${Math.random()}`)

export async function request<T>(method: string, path: string, body?: unknown, opts: { idempotencyKey?: string; token?: string; acceptUnavailable?: boolean; acceptBody?: (status: number, data: unknown) => boolean } = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (method !== 'GET') headers['Idempotency-Key'] = opts.idempotencyKey ?? newKey()
  if (opts.token) headers.Authorization = `Bearer ${opts.token}`
  let res: Response
  try {
    res = await fetch(apiUrl(path), { method, headers, body: body === undefined ? undefined : JSON.stringify(body) })
  } catch {
    throw new ApiError(503, { error: 'STORE_UNAVAILABLE', message: 'The platform API is unreachable', detail: 'Showing the last known state; actions are disabled until it returns' })
  }
  lastInstance = res.headers.get('X-Instance') ?? lastInstance
  const text = await res.text()
  let data: unknown
  try {
    data = text ? (JSON.parse(text) as unknown) : undefined
  } catch {
    throw new ApiError(res.status >= 400 ? res.status : 502, { error: 'BAD_RESPONSE', message: 'The platform answered with something other than JSON', detail: `HTTP ${res.status} from ${path}` })
  }
  if (!res.ok && !(opts.acceptUnavailable && res.status === 503 && data && typeof data === 'object' && 'checks' in data) && !opts.acceptBody?.(res.status, data)) {
    const b = (data ?? {}) as Partial<{ error: string; message: string; detail: string }>
    throw new ApiError(res.status, { error: b.error ?? `HTTP_${res.status}`, message: b.message ?? res.statusText, detail: b.detail })
  }
  return data as T
}

type Readiness = {
  instance: string
  checks: Record<string, { ok: boolean; details?: Record<string, unknown> }>
}

async function listIncidents() {
  const items: BackendIncident[] = []
  let cursor: number | undefined
  do {
    const page: { items: BackendIncident[] | null; next_cursor?: number } = await request(
      'GET', cursor ? `/incidents?cursor=${cursor}` : '/incidents',
    )
    items.push(...(page.items ?? []))
    cursor = page.next_cursor
  } while (cursor)
  return items.map(incidentSummary)
}

const liveUsers = async () => (await request<{ items: BackendUser[] }>('GET', '/auth/users')).items
const tokens = new Map<Role, { token: string; expires_at: string }>()
export const forgetToken = (role: Role) => tokens.delete(role)

/** A bearer token for the role's demo account (cached). Streamed routes use it with fetch directly. */
export async function signIn(role: Role) {
  const cached = tokens.get(role)
  if (cached && Date.parse(cached.expires_at) - Date.now() > 30_000) return cached.token
  const user = (await liveUsers()).find((entry) => entry.role === backendRoles[role])
  if (!user) throw new ApiError(403, { error: 'DEMO_ROLE_UNAVAILABLE', message: 'No backend demo account is configured for this role' })
  const login = await request<{ token: string; expires_at: string }>('POST', '/auth/login', { user_id: user.id })
  tokens.set(role, login)
  return login.token
}

/** acceptBody lets a caller keep a non-2xx answer that is a result, not a failure (a compensated saga). */
export async function mutateLive<T>(method: 'POST' | 'PUT', path: string, body: unknown, actor: Actor, key = newKey(), acceptBody?: (status: number, data: unknown) => boolean) {
  try {
    return await request<T>(method, path, body, { token: await signIn(actor.role), idempotencyKey: key, acceptBody })
  } catch (error) {
    if (!(error instanceof ApiError) || error.status !== 401 || !tokens.delete(actor.role)) throw error
    return await request<T>(method, path, body, { token: await signIn(actor.role), idempotencyKey: key, acceptBody })
  }
}

function unavailable(): Promise<never> {
  return Promise.reject(new ApiError(501, { error: 'NOT_IMPLEMENTED', message: 'This workflow is not available on the current Go backend' }))
}

const liveApi: PlatformApi = {
  mode: 'live',
  backend: {
    users: liveUsers,
    observation: (scenario) => request('GET', `/observations?scenario=${encodeURIComponent(scenario)}`),
    previewAttribution: (id, version, actor) => mutateLive('POST', `/incidents/${encodeURIComponent(id)}/attribution`, {
      decision: 'preview', expected_version: version,
    }, actor),
    incident: (id) => request('GET', `/incidents/${encodeURIComponent(id)}`),
    plan: (id) => request('GET', `/incidents/${encodeURIComponent(id)}/plan`),
    blastRadius: (id) => request('GET', `/incidents/${encodeURIComponent(id)}/blast-radius`),
    evidence: (id) => request('GET', `/evidence/${encodeURIComponent(id)}`),
    verification: (id, input, actor) => mutateLive('POST', `/incidents/${encodeURIComponent(id)}/verification`, input, actor),
    closure: (id, input, actor) => mutateLive('POST', `/incidents/${encodeURIComponent(id)}/closure`, input, actor),
    fixtureWorkflow: (id, step, input, actor) => mutateLive(
      'POST', `/incidents/${encodeURIComponent(id)}/${step}`, input, actor,
      step === 'actions' && input.action_id ? fixtureActionKey(id, input.action_id, actor.role) : undefined,
    ),
    guardrailCheck: (scenario, actor) => mutateLive('POST', '/ai/guardrail-checks', { scenario }, actor),
    runAgent: async (id, input, actor) => historyEvent((await mutateLive<{ step: BackendHistory }>(
      'POST', `/agent/runs/${encodeURIComponent(id)}`, input, actor, `agent:${id}:${input.expected_version}:${input.command}:${actor.role}`,
    )).step),
  },
  status: async () => {
    const [ready, ai, kill, autonomy] = await Promise.all([
      request<Readiness>('GET', '/readyz', undefined, { acceptUnavailable: true }),
      request<{ mode?: string; live?: { breaker?: string } }>('GET', '/ai/status').catch(() => null),
      request<{ on: boolean }>('GET', '/agent/kill-switch').catch(() => null),
      request<{ level: AutonomyLevel }>('GET', '/agent/autonomy').catch(() => null),
    ])
    const worker = ready.checks?.worker
    const heartbeat = worker?.details?.heartbeat_age_seconds
    const queue = ready.checks?.outbox?.details?.pending
    const breaker = ai?.live?.breaker
    return {
      mode: 'live', instance: ready.instance, apiHealthy: true, storeReachable: ready.checks?.store?.ok ?? false,
      worker: {
        state: worker?.ok ? 'up' : worker ? 'down' : 'unknown',
        heartbeatAgeSeconds: typeof heartbeat === 'number' ? heartbeat : null,
        queueDepth: typeof queue === 'number' ? queue : null,
      },
      reasoning: {
        adapter: ai?.mode === 'live' ? 'llm' : ai?.mode === 'demo' ? 'recorded' : ai?.mode === 'rules_only' ? 'rules' : 'off',
        breaker: breaker === 'open' || breaker === 'closed' || breaker === 'half-open' ? breaker : 'unknown',
      },
      killSwitch: kill?.on ?? null, autonomy: autonomy?.level ?? null,
    }
  },
  incidents: listIncidents,
  audit: async (id) => {
    if (!id) return []
    const history = await request<{ items: BackendHistory[] | null }>('GET', `/incidents/${encodeURIComponent(id)}/history`)
    return (history.items ?? []).map(historyEvent)
  },
  scenarios: async () => {
    const data = await request<{ items: { id: string; title: string; reading: string; corrections?: string[] | null; rowCount: number }[] | null }>('GET', '/scenarios')
    return (data.items ?? []).map((row) => ({
      id: row.id, title: row.title, reading: row.reading, available: true,
      summary: SCENARIO_SUMMARY[row.id] ?? `${row.rowCount.toLocaleString()} requests in a five-minute window`,
      requirements: [], decisions: [],
    }))
  },
  injectScenario: async (id, actor) => {
    const result = await mutateLive<BackendObservation & { scenario: string; decision: { reason: string }; incident?: BackendIncident }>(
      'POST', `/scenarios/${encodeURIComponent(id)}/inject`, {}, actor,
    )
    return { scenario: result.scenario, indicator: result.indicator, routes: result.routes, reason: result.decision.reason, incident: result.incident ? incidentSummary(result.incident) : null }
  },
  incident: unavailable,
  slo: () => request('GET', '/slo/payments-api'),
  updateSlo: (config, actor) => mutateLive('PUT', `/slo/${encodeURIComponent(config.service)}`, config, actor),
  decideAttribution: unavailable,
  approve: unavailable,
  submitAction: unavailable,
  verify: unavailable,
  close: unavailable,
  setAutonomy: async (level, actor) => {
    await mutateLive('PUT', '/agent/autonomy', { level }, actor)
    return liveApi.status()
  },
  setKillSwitch: async (on, actor) => {
    await mutateLive('POST', '/agent/kill-switch', { on }, actor)
    return liveApi.status()
  },
  reset: unavailable,
}

// ---------- Preview adapter ----------

const previewAdapter: PlatformApi = {
  mode: 'preview',
  status: async () => (await engine()).status(),
  scenarios: async () => (await engine()).scenarios(),
  injectScenario: async (id, actor) => {
    const incident = await (await engine()).injectScenario(id, actor.name)
    return { scenario: id, indicator: incident.indicator, reason: incident.summary, incident }
  },
  incidents: async () => (await engine()).incidents(),
  incident: async (id) => (await engine()).incident(id),
  slo: async () => (await engine()).slo(),
  updateSlo: async (patch, actor) => (await engine()).updateSlo(patch, actor.name),
  decideAttribution: async (id, decision, note, actor) => (await engine()).decideAttribution(id, decision, note, actor.name, actor.role),
  approve: async (id, actionId, decision, note, actor) => (await engine()).approve(id, actionId, decision, note, actor.name, actor.role),
  submitAction: async (id, actionId, actor, asAgent) => (await engine()).submitAction(id, actionId, actor.name, asAgent),
  verify: async (id, actor) => (await engine()).verify(id, actor.name),
  close: async (id, note, actor) => (await engine()).close(id, note, actor.name, actor.role),
  setAutonomy: async (level, actor) => (await engine()).setAutonomy(level, actor.name),
  setKillSwitch: async (on, actor) => (await engine()).setKillSwitch(on, actor.name),
  audit: async () => (await engine()).audit(),
  reset: async () => (await engine()).reset(),
}

export async function resolveApi(): Promise<PlatformApi> {
  const configured = (import.meta.env.VITE_API_MODE as string | undefined) ?? 'auto'
  if (configured === 'preview') return previewAdapter
  if (configured === 'live') return liveApi
  try {
    const ctrl = new AbortController()
    const timer = setTimeout(() => ctrl.abort(), 1500)
    try {
      const res = await fetch(apiUrl('/readyz'), { signal: ctrl.signal })
      if (res.ok && res.headers.get('content-type')?.includes('application/json')) {
        const readiness: unknown = await res.json()
        if (readiness && typeof readiness === 'object' && 'status' in readiness && readiness.status === 'ready') return liveApi
      }
    } finally {
      clearTimeout(timer)
    }
  } catch {
    // No backend: fall through to preview.
  }
  return previewAdapter
}

/** For the preview SLO editor: compute an indicator against a draft configuration. */
export const previewIndicator = (scenarioId: string, cfg: SloConfig): Promise<Indicator> => engine().then((e) => e.previewIndicator(scenarioId, cfg))
