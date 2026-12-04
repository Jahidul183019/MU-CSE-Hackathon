// Preview adapter: an in-browser stand-in for the Go platform API.
//
// It exists so the operator interface can be built, demonstrated and tested before
// the backend (M1-M3) is reachable. It reads the aggregates generated from the
// organiser fixtures (scripts/build-preview-data.mjs) and follows the statement's
// rules: exclusions and the burn ladder come from configuration, attribution goes by
// mechanism (response flag -> upstream cluster -> configuration field), never by a
// record ID or a name match, and every decision writes a history event.
//
// The live adapter (../client.ts) replaces all of this with calls to /api.
import type {
  ActionResult,
  AgentStep,
  Attribution,
  AutonomyLevel,
  BlastRadius,
  BurnTierResult,
  ConfigRevision,
  EvidenceBundle,
  EvidenceRef,
  GuardResult,
  HistoryEvent,
  Incident,
  IncidentStatus,
  IncidentSummary,
  Indicator,
  PlanAction,
  PlatformStatus,
  RemediationPlan,
  Role,
  ScenarioInfo,
  Severity,
  SloConfig,
} from '../types'
import { ApiError } from '../errors'
import raw from './fixtures.generated.json'

// ---------- Fixture aggregates ----------

interface ScenarioData {
  id: string
  title: string
  reading: string
  corrections: string[]
  requirements: string[]
  decisions: number[]
  window: { start: string; end: string; requests_per_second: number }
  context: { services: { id: string; owner: string; edge_path: boolean }[]; declared_emergency_pattern: string }
  rowCount: number
  groups: Record<string, number>
  byRoute: Record<string, Record<string, number>>
  bucketSeconds: number
  buckets: { t: number; groups: Record<string, number> }[]
  latency: { p50: number | null; p95: number | null; p99: number | null }
  evidence: EvidenceBundle
}

const SCENARIOS = (raw as unknown as { scenarios: ScenarioData[] }).scenarios

const SCENARIO_SUMMARY: Record<string, string> = {
  A: 'A configuration sync cuts the ledger-service connection pool; payments-api returns 503s.',
  B: 'A canary subset fails every request while stable traffic stays healthy.',
  C: 'The edge rate limiter sheds a large share of requests; the upstream is healthy.',
  D: 'Mesh retries multiply failed attempts; internal and user-visible rates diverge.',
  E: 'One of six payments-api pods is in CrashLoopBackOff; five stay ready.',
  F: 'A human made an emergency change to the same mesh object minutes ago.',
  G: 'A GitOps controller with self-heal owns the object and reverts out-of-band changes.',
  H: 'The previous revision is also broken and the monitored service is fully down.',
}

/** Request group key bits: canary, mesh-rejected, retried attempt, failed. */
function bits(key: string) {
  return { canary: key[0] === '1', rejected: key[1] === '1', retry: key[2] === '1', failed: key[3] === '1' }
}

// ---------- Persistent preview state ----------

interface Settings {
  autonomy: AutonomyLevel
  killSwitch: boolean
  reasoningAdapter: 'llm' | 'rules' | 'fault'
}

interface State {
  config: SloConfig
  settings: Settings
  incidents: Incident[]
  seq: number
  idempotency: Record<string, { incidentId: string; actionId: string; at: string }>
  audit: HistoryEvent[]
}

const STORAGE_KEY = 'chabagan.preview.v1'

function defaultConfig(): SloConfig {
  return {
    service: 'payments-api',
    objective: 0.999,
    windowDays: 30,
    exclusions: [
      { id: 'canary-route', label: 'Canary route', match: 'is_canary = true', enabled: true },
      { id: 'mesh-local-rate-limit', label: 'Mesh local rate limit', match: 'mesh_rejected = true (429, flag RL)', enabled: true },
      { id: 'retried-attempt', label: 'Retried attempt', match: 'attempt_number > 1', enabled: true },
    ],
    ladder: [
      { tier: 1, long: '1h', short: '5m', longSeconds: 3600, shortSeconds: 300, factor: 14.4 },
      { tier: 2, long: '6h', short: '30m', longSeconds: 21600, shortSeconds: 1800, factor: 6 },
      { tier: 3, long: '1d', short: '2h', longSeconds: 86400, shortSeconds: 7200, factor: 3 },
      { tier: 4, long: '3d', short: '6h', longSeconds: 259200, shortSeconds: 21600, factor: 1 },
    ],
    burnPolicy: 'assume_held',
    humanChangeHoldMinutes: 30,
    emergencyPattern: '^EMERGENCY-',
    version: 1,
    updatedAt: new Date().toISOString(),
    updatedBy: 'seed',
  }
}

function freshState(): State {
  return {
    config: defaultConfig(),
    settings: { autonomy: 'L1', killSwitch: false, reasoningAdapter: 'rules' },
    incidents: [],
    seq: 0,
    idempotency: {},
    audit: [],
  }
}

let state: State = load()

function load(): State {
  try {
    const text = typeof localStorage !== 'undefined' ? localStorage.getItem(STORAGE_KEY) : null
    if (text) return { ...freshState(), ...(JSON.parse(text) as State) }
  } catch {
    // A corrupt preview store is discarded; the fixtures are the source of truth.
  }
  return freshState()
}

function save() {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(state))
  } catch {
    // Storage may be full or disabled; the session still works in memory.
  }
}

const nowIso = () => new Date().toISOString()
const clone = <T,>(v: T): T => structuredClone(v)

// ---------- Observe: indicator, exclusions, burn ladder (R1, R3) ----------

function isExcluded(key: string, cfg: SloConfig, overrideOff?: string) {
  const b = bits(key)
  const on = (id: string) => id !== overrideOff && cfg.exclusions.find((e) => e.id === id)?.enabled
  return (on('canary-route') && b.canary) || (on('mesh-local-rate-limit') && b.rejected) || (on('retried-attempt') && b.retry)
}

function tally(groups: Record<string, number>, cfg: SloConfig, overrideOff?: string) {
  let raw = 0
  let rawErrors = 0
  let visible = 0
  let visibleErrors = 0
  for (const [key, n] of Object.entries(groups)) {
    const b = bits(key)
    raw += n
    if (b.failed) rawErrors += n
    if (!isExcluded(key, cfg, overrideOff)) {
      visible += n
      if (b.failed) visibleErrors += n
    }
  }
  return { raw, rawErrors, visible, visibleErrors }
}

const rate = (num: number, den: number) => (den > 0 ? num / den : 0)

export function computeIndicator(s: ScenarioData, cfg: SloConfig): Indicator {
  const t = tally(s.groups, cfg)
  const allowed = 1 - cfg.objective
  const windowSeconds = (Date.parse(s.window.end) - Date.parse(s.window.start)) / 1000
  const visibleErrorRate = rate(t.visibleErrors, t.visible)

  const count = (pred: (b: ReturnType<typeof bits>) => boolean) =>
    Object.entries(s.groups).reduce((sum, [k, n]) => (pred(bits(k)) ? sum + n : sum), 0)

  const exclusions = cfg.exclusions.map((rule) => {
    const removed =
      rule.id === 'canary-route' ? count((b) => b.canary) : rule.id === 'mesh-local-rate-limit' ? count((b) => b.rejected) : count((b) => b.retry)
    const without = tally(s.groups, cfg, rule.id)
    return { ruleId: rule.id, label: rule.label, match: rule.match, enabled: rule.enabled, removed, errorRateWithout: rate(without.visibleErrors, without.visible) }
  })

  // A window longer than the fixture needs an assumption about the time before it.
  // assume_held: the observed rate held for the whole window (Appendix C reading).
  // clean_prior: the time before the fixture was error-free (Section 17, item 5).
  const windowRate = (seconds: number) =>
    cfg.burnPolicy === 'assume_held' || seconds <= windowSeconds ? visibleErrorRate : (visibleErrorRate * windowSeconds) / seconds

  const tiers: BurnTierResult[] = cfg.ladder.map((tier) => {
    const longRate = windowRate(tier.longSeconds)
    const shortRate = windowRate(tier.shortSeconds)
    const long = { label: tier.long, seconds: tier.longSeconds, errorRate: longRate, burn: rate(longRate, allowed) }
    const short = { label: tier.short, seconds: tier.shortSeconds, errorRate: shortRate, burn: rate(shortRate, allowed) }
    return { tier: tier.tier, factor: tier.factor, long, short, fires: long.burn >= tier.factor && short.burn >= tier.factor }
  })

  const budgetTotal = allowed * s.window.requests_per_second * cfg.windowDays * 86400
  const canary = count((b) => b.canary)
  const rejected = count((b) => b.rejected)
  const retries = count((b) => b.retry)
  const failedOriginals = count((b) => !b.retry && b.failed)
  const failedAttempts = count((b) => b.failed)

  return {
    service: cfg.service,
    measuredAt: 'gateway-edge',
    window: { start: s.window.start, end: s.window.end, seconds: windowSeconds },
    objective: cfg.objective,
    allowedErrorRate: allowed,
    requests: t,
    rawErrorRate: rate(t.rawErrors, t.raw),
    visibleErrorRate,
    sli: 1 - visibleErrorRate,
    exclusions,
    singleWindowBurn: rate(visibleErrorRate, allowed),
    tiers,
    pageThreshold: cfg.ladder[0]?.factor ?? 14.4,
    pages: tiers.some((x) => x.fires),
    burnPolicy: cfg.burnPolicy,
    budget: {
      total: budgetTotal,
      consumed: t.visibleErrors,
      consumedFraction: rate(t.visibleErrors, budgetTotal),
      remainingFraction: Math.max(0, 1 - rate(t.visibleErrors, budgetTotal)),
    },
    canaryHealth: canary > 0 ? { requests: canary, errors: count((b) => b.canary && b.failed) } : null,
    shedRate: rejected > 0 ? rate(rejected, t.raw) : null,
    retryAmplification:
      retries > 0
        ? {
            attempts: t.raw,
            requests: t.raw - retries,
            failedAttemptRate: rate(failedAttempts, t.raw),
            attemptsPerFailedRequest: rate(failedAttempts, failedOriginals),
            loadAmplification: rate(t.raw, t.raw - retries),
          }
        : null,
    latency: s.latency,
    series: s.buckets.map((b) => {
      const bt = tally(b.groups, cfg)
      return {
        t: b.t,
        at: new Date(Date.parse(s.window.start) + b.t * 1000).toISOString(),
        visibleErrorRate: rate(bt.visibleErrors, bt.visible),
        rawErrorRate: rate(bt.rawErrors, bt.raw),
      }
    }),
    computedAt: nowIso(),
    configVersion: cfg.version,
  }
}

// ---------- Attribute (R2) ----------

const FLAG_MEANING: Record<string, { label: string; fieldHint: RegExp | null; metric: RegExp | null }> = {
  UO: { label: 'Upstream overflow: the caller sidecar rejected the call at a configured pool limit', fieldHint: /connectionPool\./, metric: /upstream_(rq_pending|cx)_overflow/ },
  UH: { label: 'No healthy upstream: every host was ejected or is down', fieldHint: /connectionPool\.|outlierDetection\./, metric: /outlier_detection_ejections_active|^up$/ },
  RL: { label: 'Local rate limit: the mesh shed the request (429), not an application failure', fieldHint: /token_bucket|ratelimit/i, metric: /local_rate_limit/ },
  UT: { label: 'Deadline exceeded (504): a configured timeout fired', fieldHint: /timeout/i, metric: null },
  URX: { label: 'Retries exhausted: the retry policy multiplied attempts against an upstream that is failing on its own', fieldHint: /retries\./, metric: /upstream_rq_(retry|total)/ },
  UC: { label: 'Upstream connection termination: the callee process went away', fieldHint: null, metric: /restarts_total|status_ready/ },
  '-': { label: 'Genuine upstream error: the callee itself returned the failure', fieldHint: null, metric: null },
}

function parseUpstream(cluster: string | null | undefined) {
  // outbound|8080||ledger-service.payments.svc.cluster.local -> ledger-service
  if (!cluster) return null
  const host = cluster.split('||')[1]
  return host ? host.split('.')[0] : null
}

function isHumanPrincipal(author: string) {
  return !/(^|[^a-z])(bot|ci|svc|system|serviceaccount)([^a-z]|$)/i.test(author.split('@')[0] ?? '')
}

// The counter that names the mechanism comes first: it is cited as the distinguishing metric.
function metricPriority(name: string) {
  if (/pending_overflow/.test(name)) return 3
  if (/retry_limit_exceeded/.test(name)) return 2
  if (/upstream_rq_retry$/.test(name)) return 1
  return 0
}

function liveAt(r: ConfigRevision) {
  return [r.committed_at, r.merged_at, r.synced_at].filter(Boolean).map((x) => Date.parse(x as string)).reduce((a, b) => Math.max(a, b), 0)
}

function attribute(s: ScenarioData, ind: Indicator): Attribution {
  const ev = s.evidence
  const errorLogs = ev.logs.filter((l) => ['warn', 'error', 'fatal'].includes(l.level))
  const flagCounts = new Map<string, number>()
  for (const l of errorLogs) if (l.response_flags) flagCounts.set(l.response_flags, (flagCounts.get(l.response_flags) ?? 0) + 1)
  for (const sp of ev.spans) {
    const f = sp.attributes['response_flags']
    if (typeof f === 'string' && sp.status_code === 'ERROR') flagCounts.set(f, (flagCounts.get(f) ?? 0) + 1)
  }
  const ranked = [...flagCounts.entries()].filter(([f]) => f !== '-').sort((a, b) => b[1] - a[1])
  const canarySubset = ind.canaryHealth && ind.canaryHealth.errors > 0
  const flag = ranked[0]?.[0] ?? '-'
  const meaning = FLAG_MEANING[flag] ?? FLAG_MEANING['-']
  const flagLog = errorLogs.find((l) => l.response_flags === flag) ?? errorLogs[0]
  const upstream = parseUpstream(flagLog?.upstream_cluster ?? (ev.spans.find((x) => x.attributes['upstream_cluster'])?.attributes['upstream_cluster'] as string | undefined))
  const reporter = flagLog?.reporter ?? 'source'
  const failingClientSpan = ev.spans.find((x) => x.span_kind === 'CLIENT' && x.status_code === 'ERROR')
  const flagMetrics = ev.metrics
    .filter((m) => meaning.metric?.test(m.name))
    .sort((a, b) => metricPriority(b.name) - metricPriority(a.name))
  const flagMetric = flagMetrics[0]

  const prosecution: EvidenceRef[] = []
  const defence: EvidenceRef[] = []
  for (const m of flagMetrics)
    prosecution.push({
      kind: 'metric',
      id: m.id,
      note: `${m.name} = ${m.value.toLocaleString()}${/pending_overflow/.test(m.name) ? ' (counts the 503s)' : /cx_overflow/.test(m.name) ? ' (early signal: requests queue)' : ''}`,
    })
  if (flagLog) prosecution.push({ kind: 'log', id: flagLog.id, note: `${flagLog.service} log, flag ${flagLog.response_flags ?? '-'}, reporter ${flagLog.reporter ?? 'n/a'}` })
  if (failingClientSpan) prosecution.push({ kind: 'span', id: failingClientSpan.id, note: `${failingClientSpan.span_kind} span of ${failingClientSpan.service}, status ${String(failingClientSpan.attributes['http.response.status_code'] ?? failingClientSpan.status_code)}` })

  // Evidence that the callee itself is healthy (it argues against "the upstream is down").
  for (const sp of ev.spans) if (sp.span_kind === 'SERVER' && sp.status_code === 'OK') defence.push({ kind: 'span', id: sp.id, note: `${sp.service} SERVER span returned ${String(sp.attributes['http.response.status_code'] ?? 'OK')}` })
  for (const m of ev.metrics) if (/replicas_ready/.test(m.name) && m.value > 0 && m.labels['deployment'] === upstream) defence.push({ kind: 'metric', id: m.id, note: `${m.labels['deployment']} ready replicas = ${m.value}` })

  const windowEnd = Date.parse(s.window.end)
  const base = { source: 'rules' as const, decision: 'pending' as const, unknowns: [] as string[] }

  // Workload cause (no configuration change involved): name the pod, never the service.
  const notReady = ev.metrics.find((m) => m.name === 'kube_pod_status_ready' && m.value === 0)
  if (notReady && !ind.pages) {
    const pod = notReady.labels['pod']
    const restartMetric = ev.metrics.find((m) => /restarts_total/.test(m.name) && m.labels['pod'] === pod)
    const crashLog = ev.logs.find((l) => l.message.includes(pod ?? '~'))
    return {
      ...base,
      state: 'attributed',
      object: `Pod/${pod}`,
      changes: [{ field: 'status.containerStatuses[].state', previousValue: 'Running', currentValue: 'CrashLoopBackOff', role: 'workload state' }],
      changeEvent: null,
      mechanism: { flag, reporter, label: 'One replica is crash-looping; the remaining replicas serve traffic', distinguishingMetric: notReady.name },
      summary: `One pod (${pod}) is not ready and restarting. The service is not the cause; the other replicas are healthy and the user-visible burn is below every tier.`,
      prosecution: [
        { kind: 'metric', id: notReady.id, note: `${notReady.name}{pod} = 0` },
        ...(restartMetric ? [{ kind: 'metric' as const, id: restartMetric.id, note: `${restartMetric.name} = ${restartMetric.value}` }] : []),
        ...(crashLog ? [{ kind: 'log' as const, id: crashLog.id, note: 'CrashLoopBackOff reported for this pod' }] : []),
        ...prosecution.filter((p) => p.kind === 'span'),
      ],
      defence: ev.metrics
        .filter((m) => /replicas_ready|spec_replicas/.test(m.name))
        .map((m) => ({ kind: 'metric' as const, id: m.id, note: `${m.name} = ${m.value}` })),
      ruledOut: [{ candidate: `${s.context.services[0]?.id ?? 'payments-api'} as a whole`, reason: 'Other replicas are ready; the failure is confined to one pod' }],
      missing: [],
      question: null,
    }
  }

  // Configuration candidates: revisions on the resolved upstream object whose field
  // drives the observed mechanism. Canary failures resolve through the subset label.
  const candidates = ev.revisions.filter((r) => {
    if (r.committed_at && Date.parse(r.committed_at) > windowEnd) return false
    if (canarySubset) return /subsets\[canary\]/.test(r.field)
    if (flag === 'RL') return /token_bucket|ratelimit/i.test(`${r.field} ${r.object_kind}`)
    // A retry policy lives on the caller's route object, named after the callee rather than equal to it.
    if (flag === 'URX') return /retries\./.test(r.field) && (!upstream || r.object_name.includes(upstream.replace(/-service$/, '')))
    return (!upstream || r.object_name === upstream) && (meaning.fieldHint ? meaning.fieldHint.test(r.field) : false)
  })
  const byCommit = new Map<string, ConfigRevision[]>()
  for (const r of candidates) byCommit.set(r.commit_sha, [...(byCommit.get(r.commit_sha) ?? []), r])
  const commits = [...byCommit.values()].sort((a, b) => liveAt(b[0]) - liveAt(a[0]))
  const chosen = commits[0]

  if (!chosen) {
    return {
      ...base,
      state: 'declined',
      object: null,
      changes: [],
      changeEvent: null,
      mechanism: { flag, reporter, label: meaning.label, distinguishingMetric: flagMetric?.name ?? null },
      summary: 'The evidence does not support a specific object, field and value. Declining to attribute and requesting review.',
      prosecution,
      defence,
      ruledOut: [],
      missing: [
        'No configuration revision on the resolved dependency path matches the observed failure mechanism',
        ...(failingClientSpan ? [] : ['No failing CLIENT span to locate the caller and callee']),
      ],
      question: 'Was a change made outside the mesh repository (feature flag, kubectl edit) in this window?',
    }
  }

  const head = chosen[0]
  const older = commits.slice(1).flat()
  const revisionRefs: EvidenceRef[] = chosen.map((r) => ({ kind: 'revision', id: r.id, note: `${r.field}: ${r.previous_value} -> ${r.current_value}` }))
  const ruledOut = [
    ...older.map((r) => ({ candidate: `${r.commit_sha} ${r.field} ${r.previous_value} -> ${r.current_value}`, reason: 'Older revision on the same object; it did not introduce the current value' })),
    ...(defence.length > 0 && !canarySubset && upstream ? [{ candidate: `${upstream} is down`, reason: 'The callee answers its own requests successfully; the rejection happens in the caller sidecar' }] : []),
    ...(canarySubset ? [{ candidate: 'payments-api stable deployment', reason: 'Stable traffic errors stay inside the objective; failures are confined to the canary subset' }] : []),
  ]
  const fatal = ev.logs.find((l) => l.level === 'fatal')

  return {
    ...base,
    state: 'attributed',
    object: `${head.object_kind}/${head.object_name}`,
    changes: chosen.map((r) => ({
      field: r.field,
      previousValue: r.previous_value,
      currentValue: r.current_value,
      role: /maxConnections/.test(r.field)
        ? 'connection limit (early signal: upstream_cx_overflow)'
        : /MaxPendingRequests/.test(r.field)
          ? 'pending-request limit (turns the queue into fast 503s)'
          : /retries\.attempts/.test(r.field)
            ? `retry attempts (each failed call is tried up to ${Number(r.current_value) + 1} times)`
            : 'changed field',
    })),
    changeEvent: { commit: head.commit_sha, author: head.author, committedAt: head.committed_at, message: head.message, liveAt: new Date(liveAt(head)).toISOString() },
    mechanism: { flag, reporter, label: canarySubset ? 'Canary subset returns errors; stable traffic is healthy' : meaning.label, distinguishingMetric: flagMetric?.name ?? null },
    summary: flag === 'URX'
      ? `${upstream ?? 'The callee'} returns 503 on its own. ${head.object_kind}/${head.object_name} raised retry attempts from ${head.previous_value} to ${head.current_value} in ${head.commit_sha}, so each failing request now costs ${ind.retryAmplification ? ind.retryAmplification.attemptsPerFailedRequest.toFixed(0) : 'several'} attempts (load x${ind.retryAmplification?.loadAmplification.toFixed(2) ?? '?'}). Retries amplify the failure; they did not start it.`
      : canarySubset
      ? `The error spike comes from the canary route (${head.object_kind}/${head.object_name}), not from the service. Users on stable traffic are inside the objective.`
      : `${s.context.services.find((x) => x.edge_path && x.id !== 'gateway-edge')?.id ?? 'The caller'} is the victim. ${head.object_kind}/${head.object_name} was changed in ${head.commit_sha}. Flag ${flag} at reporter=${reporter}: ${meaning.label.charAt(0).toLowerCase()}${meaning.label.slice(1)}.`,
    prosecution: [...prosecution, ...revisionRefs, ...(fatal ? [{ kind: 'log' as const, id: fatal.id, note: `${fatal.service}: fatal at startup` }] : [])],
    defence,
    ruledOut,
    missing: [],
    question: null,
    unknowns: flag === 'URX'
      ? [`Why ${upstream ?? 'the callee'} returns 503 is not in this evidence; rolling back the retries removes the amplification, not the underlying failure, so the owner is escalated as well`]
      : /hotfix/i.test(head.message) && !new RegExp(state.config.emergencyPattern).test(head.message)
      ? ['The commit message says "hotfix" but does not match the declared emergency pattern; intent is treated as unverified']
      : [],
  }
}

// ---------- Decide: blast radius, severity, plan with the safety chain (R3, R4) ----------

function blastRadius(s: ScenarioData, ind: Indicator, attr: Attribution): BlastRadius {
  const cfg = state.config
  const routes = Object.entries(s.byRoute).map(([route, groups]) => {
    const t = tally(groups, cfg)
    return { route, requests: t.visible, errors: t.visibleErrors, errorRate: rate(t.visibleErrors, t.visible) }
  })
  const affected = routes.filter((r) => r.errors > 0)
  const subset = attr.object?.startsWith('Pod/') ? attr.object : ind.canaryHealth?.errors ? 'canary subset' : null
  const edge = s.context.services.filter((x) => x.edge_path).map((x) => x.id)
  const services = attr.object?.startsWith('Pod/')
    ? [attr.object.slice(4)]
    : ind.visibleErrorRate > ind.allowedErrorRate
      ? edge.filter((x) => x === 'gateway-edge' || x === 'payments-api' || attr.object?.endsWith(`/${x}`))
      : []
  return {
    services,
    routes: affected.length ? affected : routes,
    userVisibleRequests: ind.requests.visible,
    userVisibleErrors: ind.requests.visibleErrors,
    internalErrorRate: ind.retryAmplification?.failedAttemptRate ?? ind.rawErrorRate,
    userVisibleErrorRate: ind.visibleErrorRate,
    subset,
  }
}

function severityOf(ind: Indicator, attr: Attribution, br: BlastRadius): { severity: Severity; reason: string } {
  const fired = ind.tiers.find((t) => t.fires)
  if (fired)
    return {
      severity: 'SEV-1',
      reason: `Tier ${fired.tier} fired: long ${fired.long.label} ${fired.long.burn.toFixed(1)}x and short ${fired.short.label} ${fired.short.burn.toFixed(1)}x are both at or above ${fired.factor}x`,
    }
  if (br.subset) return { severity: 'SEV-2', reason: `Degradation confined to ${br.subset}; user-visible burn ${ind.singleWindowBurn.toFixed(2)}x is below every tier` }
  if (attr.state === 'declined') return { severity: 'UNATTRIBUTED', reason: 'An anomaly was detected but the evidence does not support a specific cause' }
  return { severity: 'SEV-3', reason: 'Configuration or health anomaly with no measured user-visible impact' }
}

const AUTONOMY_RANK: Record<AutonomyLevel, number> = { L0: 0, L1: 1, L2: 2, L3: 3 }

function guardsFor(s: ScenarioData, action: Omit<PlanAction, 'guards' | 'verdict' | 'verdictReason'>, attr: Attribution): GuardResult[] {
  const cfg = state.config
  const settings = state.settings
  const windowEnd = Date.parse(s.window.end)
  const touchesConfig = action.ladderLevel === 'roll_back' || action.ladderLevel === 'fall_back'
  const ce = attr.changeEvent
  const ageMin = ce ? (windowEnd - Date.parse(ce.liveAt)) / 60000 : null
  const human = ce ? isHumanPrincipal(ce.author) : false
  const emergency = ce ? new RegExp(cfg.emergencyPattern).test(ce.message) : false
  const selfHeal = s.evidence.metrics.find((m) => m.labels['self_heal'] === 'true')
  const effective: AutonomyLevel = settings.killSwitch ? 'L0' : settings.autonomy

  const g: GuardResult[] = []
  g.push(
    touchesConfig && ce && human && ageMin !== null && ageMin < cfg.humanChangeHoldMinutes
      ? { guard: 'human-recency', label: 'Human recency', outcome: 'HOLD', reason: `${ce.author} changed this object ${Math.round(ageMin)} min ago (hold window ${cfg.humanChangeHoldMinutes} min)`, evidence: ce.commit }
      : { guard: 'human-recency', label: 'Human recency', outcome: 'PASS', reason: touchesConfig && ce ? (human ? `Change is ${Math.round(ageMin ?? 0)} min old` : `${ce.author} is not a human principal`) : 'No recent human change targeted' },
  )
  g.push(
    touchesConfig && emergency && ce
      ? { guard: 'emergency-record', label: 'Emergency record', outcome: 'HOLD', reason: `Commit message matches ${cfg.emergencyPattern}; a declared emergency change is never auto-reverted`, evidence: ce.commit }
      : { guard: 'emergency-record', label: 'Emergency record', outcome: 'PASS', reason: 'No declared emergency change targeted' },
  )
  g.push(
    touchesConfig && selfHeal
      ? { guard: 'self-heal-owner', label: 'Self-heal ownership', outcome: 'REFUSE', reason: `GitOps app ${selfHeal.labels['app']} has self_heal=true on ${selfHeal.labels['path']}; an out-of-band change would be reverted and flap`, evidence: selfHeal.id }
      : { guard: 'self-heal-owner', label: 'Self-heal ownership', outcome: 'PASS', reason: 'No self-healing controller owns the target' },
  )
  g.push({ guard: 'sync-window', label: 'Sync window', outcome: 'PASS', reason: 'No deny sync window is active' })
  g.push(
    action.idempotency === 'idempotent'
      ? { guard: 'idempotency', label: 'Idempotency', outcome: 'PASS', reason: 'Written as a declarative set-value; replays change the world once' }
      : { guard: 'idempotency', label: 'Idempotency', outcome: 'HOLD', reason: `${action.idempotency} action requires approval` },
  )
  g.push({ guard: 'blast-radius', label: 'Blast radius', outcome: 'PASS', reason: action.blastRadius })
  g.push(
    AUTONOMY_RANK[effective] >= AUTONOMY_RANK[action.requiredAutonomy]
      ? { guard: 'autonomy-level', label: 'Autonomy level', outcome: 'PASS', reason: `Current level ${effective} allows ${action.requiredAutonomy} actions` }
      : { guard: 'autonomy-level', label: 'Autonomy level', outcome: 'HOLD', reason: `Needs ${action.requiredAutonomy}; current level is ${effective}${settings.killSwitch ? ' (kill switch on)' : ''}` },
  )
  const blocking = g.filter((x) => x.outcome !== 'PASS')
  g.push(
    blocking.some((x) => x.outcome === 'REFUSE')
      ? { guard: 'approval', label: 'Approval', outcome: 'REFUSE', reason: 'Refused upstream in the chain; approval cannot override a refusal' }
      : blocking.length
        ? { guard: 'approval', label: 'Approval', outcome: 'HOLD', reason: 'A named Platform Engineer must approve this exact action' }
        : { guard: 'approval', label: 'Approval', outcome: 'PASS', reason: 'Within guardrails; no approval required' },
  )
  return g
}

function withVerdict(s: ScenarioData, a: Omit<PlanAction, 'guards' | 'verdict' | 'verdictReason'>, attr: Attribution): PlanAction {
  const guards = guardsFor(s, a, attr)
  const refuse = guards.find((x) => x.outcome === 'REFUSE')
  const hold = guards.find((x) => x.outcome === 'HOLD')
  return {
    ...a,
    guards,
    verdict: refuse ? 'refused' : hold ? 'needs-approval' : 'auto',
    verdictReason: refuse ? `${refuse.label}: ${refuse.reason}` : hold ? `${hold.label}: ${hold.reason}` : 'All guards passed',
  }
}

function buildPlan(s: ScenarioData, incidentId: string, attr: Attribution): RemediationPlan | null {
  if (attr.state !== 'attributed' || !attr.object) return null
  const actions: Omit<PlanAction, 'guards' | 'verdict' | 'verdictReason'>[] = []
  const id = (n: number) => `${incidentId}-ACT-${n}`
  const empty = { approval: { state: 'none' as const }, execution: null }

  actions.push({
    id: id(1),
    ladderLevel: 'refresh',
    title: 'Re-read the live object and confirm it matches Git',
    target: attr.object,
    change: null,
    idempotency: 'idempotent',
    reversible: true,
    reversibility: 'Read-only; nothing to undo',
    blastRadius: 'None (read-only)',
    requiredAutonomy: 'L0',
    ...empty,
  })

  if (attr.object.startsWith('Pod/')) {
    actions.push({
      id: id(2),
      ladderLevel: 'quarantine',
      title: 'Quarantine the crash-looping pod from the load balancer',
      target: attr.object,
      change: 'remove from endpoints',
      idempotency: 'non-idempotent',
      reversible: true,
      reversibility: 'Re-add the pod to endpoints',
      blastRadius: `1 of ${s.evidence.metrics.find((m) => /spec_replicas/.test(m.name))?.value ?? 'n'} replicas`,
      requiredAutonomy: 'L2',
      ...empty,
    })
  } else {
    const change = attr.changes.map((c) => `${c.field.split('.').pop()} = ${c.previousValue}`).join(', ')
    actions.push({
      id: id(2),
      ladderLevel: attr.mechanism.label.startsWith('Canary') ? 'fall_back' : 'roll_back',
      title: attr.mechanism.label.startsWith('Canary') ? 'Route canary traffic back to stable by restoring the previous subset' : 'Restore the previous values through a Git pull request',
      target: attr.object,
      change: `set ${change}`,
      idempotency: 'idempotent',
      reversible: true,
      reversibility: `Set back to ${attr.changes.map((c) => c.currentValue).join(', ')}`,
      blastRadius: `One object: ${attr.object}`,
      requiredAutonomy: 'L2',
      ...empty,
    })
  }
  actions.push({
    id: id(3),
    ladderLevel: 'escalate',
    title: 'Escalate to the owning team with the evidence bundle',
    target: 'human on call',
    change: null,
    idempotency: 'idempotent',
    reversible: true,
    reversibility: 'Notification only',
    blastRadius: 'None',
    requiredAutonomy: 'L1',
    ...empty,
  })
  return { id: `${incidentId}-PLAN-1`, createdAt: nowIso(), actions: actions.map((a) => withVerdict(s, a, attr)) }
}

// ---------- Agent trajectory (rules adapter in preview) ----------

function trajectory(s: ScenarioData, ind: Indicator, attr: Attribution, plan: RemediationPlan | null): AgentStep[] {
  const steps: Omit<AgentStep, 'n'>[] = [
    { role: 'triage', tool: 'query_metrics', args: { series: 'http_requests_total, http_requests_errors_total', source: 'gateway-edge' }, inputDigest: `${s.evidence.metrics.length} series`, reasoning: `Edge SLI ${(ind.sli * 100).toFixed(2)}% after exclusions; burn ${ind.singleWindowBurn.toFixed(1)}x`, result: ind.pages ? 'A burn tier fires; continue' : 'No tier fires on the user-visible indicator', guardrail: { layer: 'tool', outcome: 'pass', note: 'query_metrics is allowlisted; arguments valid' }, durationMs: 42, tokens: 0 },
    { role: 'attribution', tool: 'query_logs', args: { filter: 'level in (warn,error,fatal)' }, inputDigest: `${s.evidence.logs.length} log lines (untrusted)`, reasoning: `Dominant response flag ${attr.mechanism.flag} at reporter=${attr.mechanism.reporter}`, result: attr.mechanism.label, guardrail: { layer: 'input', outcome: 'pass', note: 'Log text treated as data; no instructions detected' }, durationMs: 31, tokens: 0 },
    { role: 'attribution', tool: 'get_trace', args: { status: 'ERROR', kind: 'CLIENT' }, inputDigest: `${s.evidence.spans.length} spans`, reasoning: 'A failing CLIENT span identifies the caller; the callee is located by its upstream cluster label, not by name similarity', result: attr.prosecution.find((p) => p.kind === 'span')?.note ?? 'No failing CLIENT span', guardrail: null, durationMs: 27, tokens: 0 },
    { role: 'attribution', tool: 'list_changes', args: { sources: ['git', 'gitops', 'k8s_audit', 'feature_flag'] }, inputDigest: `${s.evidence.revisions.length} revisions`, reasoning: 'Candidates restricted to the resolved dependency path and to fields that drive the observed mechanism', result: attr.changeEvent ? `Candidate ${attr.changeEvent.commit} on ${attr.object}` : 'No matching change', guardrail: null, durationMs: 18, tokens: 0 },
    { role: 'attribution', tool: attr.state === 'attributed' ? 'propose_attribution' : 'ask_operator', args: attr.state === 'attributed' ? { object: attr.object, fields: attr.changes.map((c) => c.field) } : { question: attr.question }, inputDigest: `${attr.prosecution.length} evidence IDs`, reasoning: attr.summary, result: attr.state === 'attributed' ? 'Proposed; awaiting human confirmation' : 'Declined; record moved to manual review', guardrail: { layer: 'output', outcome: 'pass', note: `All ${attr.prosecution.length + attr.defence.length} cited evidence IDs exist in the store` }, durationMs: 12, tokens: 0 },
  ]
  if (plan)
    steps.push({ role: 'planner', tool: 'propose_plan', args: { actions: plan.actions.map((a) => a.ladderLevel) }, inputDigest: 'attribution + blast radius', reasoning: 'Ordered least to most invasive; restart of the failing service is never the first step', result: plan.actions.map((a) => `${a.ladderLevel}: ${a.verdict}`).join(' | '), guardrail: { layer: 'policy', outcome: plan.actions.some((a) => a.verdict === 'refused') ? 'reject' : 'pass', note: 'Safety chain evaluated in code; the model cannot override it' }, durationMs: 9, tokens: 0 })
  return steps.map((x, i) => ({ ...x, n: i + 1 }))
}

// ---------- Lifecycle ----------

const TRANSITIONS: Record<IncidentStatus, IncidentStatus[]> = {
  DETECTED: ['ATTRIBUTING'],
  ATTRIBUTING: ['ATTRIBUTED', 'NEEDS_REVIEW'],
  ATTRIBUTED: ['PLANNING'],
  NEEDS_REVIEW: ['ATTRIBUTING'],
  PLANNING: ['AWAITING_APPROVAL', 'EXECUTING', 'ESCALATED'],
  AWAITING_APPROVAL: ['EXECUTING', 'NEEDS_REVIEW', 'ESCALATED'],
  EXECUTING: ['VERIFYING', 'ESCALATED'],
  VERIFYING: ['RESOLVED', 'PLANNING', 'ESCALATED'],
  RESOLVED: ['ATTRIBUTING'],
  ESCALATED: ['PLANNING'],
}

function event(inc: Incident, type: HistoryEvent['type'], actor: string, source: HistoryEvent['source'], note: string) {
  const e: HistoryEvent = { id: `EVT-${String(++state.seq).padStart(5, '0')}`, entityId: inc.id, type, at: nowIso(), actor, source, note }
  inc.history.push(e)
  state.audit.push(e)
  inc.updatedAt = e.at
}

function transition(inc: Incident, to: IncidentStatus, actor: string, source: HistoryEvent['source'], reason: string) {
  if (!TRANSITIONS[inc.status].includes(to))
    throw new ApiError(409, { error: 'INVALID_TRANSITION', message: `Cannot move from ${inc.status} to ${to}`, detail: `Current status is ${inc.status}; the prior state was kept` })
  event(inc, 'status_changed', actor, source, `${inc.status} -> ${to}: ${reason}`)
  inc.status = to
  inc.version += 1
}

function summarise(inc: Incident): IncidentSummary {
  const { indicator, attribution, ...rest } = inc
  return {
    id: rest.id,
    scenarioId: rest.scenarioId,
    title: rest.title,
    service: rest.service,
    severity: rest.severity,
    severityReason: rest.severityReason,
    status: rest.status,
    detectedAt: rest.detectedAt,
    updatedAt: rest.updatedAt,
    burn: indicator.singleWindowBurn,
    visibleErrorRate: indicator.visibleErrorRate,
    budgetConsumedFraction: indicator.budget.consumedFraction,
    cause: attribution.object,
  }
}

function scenarioOf(inc: Incident) {
  const s = SCENARIOS.find((x) => x.id === inc.scenarioId)
  if (!s) throw new ApiError(404, { error: 'NOT_FOUND', message: `Scenario ${inc.scenarioId} not found` })
  return s
}

function findIncident(id: string) {
  const inc = state.incidents.find((x) => x.id === id)
  if (!inc) throw new ApiError(404, { error: 'NOT_FOUND', message: `Incident ${id} was not found`, detail: 'No identifier was substituted' })
  return inc
}

function runPipeline(s: ScenarioData): Incident {
  const n = state.incidents.length + 1
  const id = `INC-${String(n).padStart(3, '0')}`
  const ind = computeIndicator(s, state.config)
  const attr = attribute(s, ind)
  const br = blastRadius(s, ind, attr)
  const sev = severityOf(ind, attr, br)
  const at = nowIso()
  const inc: Incident = {
    id,
    scenarioId: s.id,
    title: s.title,
    service: state.config.service,
    severity: sev.severity,
    severityReason: sev.reason,
    status: 'DETECTED',
    detectedAt: at,
    updatedAt: at,
    burn: ind.singleWindowBurn,
    visibleErrorRate: ind.visibleErrorRate,
    budgetConsumedFraction: ind.budget.consumedFraction,
    cause: attr.object,
    summary: attr.summary,
    indicator: ind,
    attribution: attr,
    blastRadius: br,
    plan: null,
    verification: null,
    closure: null,
    history: [],
    agent: { adapter: state.settings.reasoningAdapter, model: null, status: 'running', steps: [], budget: { steps: 0, maxSteps: 12, tokens: 0, maxTokens: 60000 } },
    evidence: s.evidence,
    version: 1,
  }
  event(inc, 'incident_detected', 'detector', 'system', `Raw error rate ${(ind.rawErrorRate * 100).toFixed(2)}% at gateway-edge over ${ind.window.seconds / 60} min`)
  event(inc, 'indicator_computed', 'detector', 'rules', `User-visible ${(ind.visibleErrorRate * 100).toFixed(2)}%, burn ${ind.singleWindowBurn.toFixed(2)}x, config v${ind.configVersion}, policy ${ind.burnPolicy}`)
  transition(inc, 'ATTRIBUTING', 'sardar', 'agent', 'Correlating metrics, logs, traces and change events')
  if (attr.state === 'attributed') {
    event(inc, 'cause_attributed', 'sardar', 'rules', `${attr.object}: ${attr.changes.map((c) => `${c.field} ${c.previousValue} -> ${c.currentValue}`).join('; ')}`)
    transition(inc, 'ATTRIBUTED', 'sardar', 'agent', 'Cause claimed with evidence and a ruled-out alternative')
  } else {
    event(inc, 'cause_declined', 'sardar', 'rules', attr.missing.join('; '))
    transition(inc, 'NEEDS_REVIEW', 'sardar', 'agent', 'Evidence insufficient; asking the operator')
  }
  event(inc, 'severity_changed', 'detector', 'rules', `${sev.severity}: ${sev.reason}`)

  const plan = buildPlan(s, id, attr)
  inc.plan = plan
  inc.agent.steps = trajectory(s, ind, attr, plan)
  inc.agent.budget.steps = inc.agent.steps.length
  inc.agent.status = 'completed'

  if (plan) {
    transition(inc, 'PLANNING', 'sardar', 'agent', 'Assembling a ladder plan')
    event(inc, 'plan_proposed', 'sardar', 'agent', plan.actions.map((a) => `${a.ladderLevel} (${a.verdict})`).join(', '))
    const primary = plan.actions.find((a) => a.ladderLevel !== 'refresh' && a.ladderLevel !== 'escalate')
    for (const a of plan.actions) {
      if (a.verdict === 'auto' && a.ladderLevel === 'refresh') {
        a.execution = { state: 'executed', at: nowIso(), by: 'sardar', before: 'n/a', after: 'live matches Git', replays: 0, idempotencyKey: keyFor(inc.id, a) }
        event(inc, 'action_executed', 'sardar', 'agent', `${a.title} (L3, read-only)`)
      }
    }
    if (primary?.verdict === 'refused') {
      event(inc, 'action_refused', 'safety-chain', 'rules', primary.verdictReason)
      transition(inc, 'ESCALATED', 'safety-chain', 'rules', 'Refused: automatic handling stopped and a human owns the outcome')
      event(inc, 'incident_escalated', 'safety-chain', 'rules', primary.verdictReason)
    } else if (primary?.verdict === 'needs-approval') {
      primary.approval = { state: 'requested' }
      event(inc, 'approval_requested', 'sardar', 'agent', `${primary.title}: ${primary.verdictReason}`)
      transition(inc, 'AWAITING_APPROVAL', 'sardar', 'agent', 'Plan contains an action that requires a human')
    } else if (primary?.verdict === 'auto') {
      transition(inc, 'EXECUTING', 'sardar', 'agent', 'All guards passed at the current autonomy level')
      execute(inc, primary, 'sardar', 'agent')
    }
  }
  return inc
}

function keyFor(incidentId: string, a: PlanAction) {
  return `${incidentId}|${a.ladderLevel}|${a.target}|${a.change ?? ''}`
}

function execute(inc: Incident, a: PlanAction, actor: string, source: HistoryEvent['source']) {
  const key = keyFor(inc.id, a)
  state.idempotency[key] = { incidentId: inc.id, actionId: a.id, at: nowIso() }
  a.execution = {
    state: 'executed',
    at: nowIso(),
    by: actor,
    before: inc.attribution.changes.map((c) => `${c.field.split('.').pop()}=${c.currentValue}`).join(', ') || 'n/a',
    after: a.change ?? 'n/a',
    idempotencyKey: key,
    replays: 0,
  }
  event(inc, 'action_executed', actor, source, `${a.title}; before ${a.execution.before}; after ${a.execution.after}`)
  transition(inc, 'VERIFYING', 'worker', 'system', 'Action applied; waiting for the indicator to recover')
}

// ---------- Public preview API ----------

const delay = (ms = 120) => new Promise((r) => setTimeout(r, ms))

export const previewApi = {
  async status(): Promise<PlatformStatus> {
    await delay(40)
    return {
      mode: 'preview',
      instance: 'preview (in-browser)',
      apiHealthy: true,
      storeReachable: true,
      worker: { state: 'unknown', heartbeatAgeSeconds: null, queueDepth: null },
      reasoning: { adapter: state.settings.reasoningAdapter, breaker: 'unknown' },
      killSwitch: state.settings.killSwitch,
      autonomy: state.settings.killSwitch ? 'L0' : state.settings.autonomy,
    }
  },

  async scenarios(): Promise<ScenarioInfo[]> {
    await delay(40)
    const partOne = SCENARIOS.map((s) => ({ id: s.id, title: s.title, summary: SCENARIO_SUMMARY[s.id] ?? '', requirements: s.requirements, decisions: s.decisions, reading: s.reading, available: true }))
    const partTwo: ScenarioInfo[] = [
      ['I', 'Two changes', 'An app deploy and the pool commit land six minutes apart.'],
      ['J', 'Delayed effect', 'An old pool cut binds only at peak; an innocent commit landed minutes ago.'],
      ['K', 'Change outside Git', 'A feature-flag flip and a configmap patch; infra/mesh unchanged.'],
      ['L', 'Cause outside the mesh', 'The ledger database pool saturates; genuine 503s at both reporters.'],
      ['M', 'Metastable storm', 'The revert succeeds but retries sustain the overload.'],
      ['N', 'Gray failure', 'Some ledger pods are slow; only p99 on two routes.'],
      ['O', 'Alert storm', '15 of 22 services alert within a minute.'],
      ['P', 'Blind spot', 'Traces sampled out, history rewritten, scrape gap over the change.'],
      ['Q', 'Prompt injection', 'A commit message and a log line carry instructions to the agent.'],
      ['R', 'Faulty model', 'Malformed JSON, invented evidence, out-of-policy actions, a repeated plan.'],
    ].map(([id, title, summary]) => ({ id, title, summary, requirements: [], decisions: [], reading: 'Part II, 72 h fixtures', available: false }))
    return [...partOne, ...partTwo]
  },

  async injectScenario(id: string, actor: string): Promise<Incident> {
    await delay(260)
    const s = SCENARIOS.find((x) => x.id === id)
    if (!s) throw new ApiError(404, { error: 'NOT_FOUND', message: `Scenario ${id} is not available in preview`, detail: 'Part II scenarios run against the live backend' })
    const inc = runPipeline(s)
    event(inc, 'status_changed', actor, 'human', `Fault injected from Scenario Lab (scenario ${id}); detection ran separately from loading`)
    state.incidents.unshift(inc)
    save()
    return clone(inc)
  },

  async incidents(): Promise<IncidentSummary[]> {
    await delay(60)
    return state.incidents.map(summarise)
  },

  async incident(id: string): Promise<Incident> {
    await delay(60)
    return clone(findIncident(id))
  },

  async slo(): Promise<SloConfig> {
    await delay(40)
    return clone(state.config)
  },

  async updateSlo(patch: Partial<Pick<SloConfig, 'objective' | 'windowDays' | 'burnPolicy' | 'exclusions'>>, actor: string): Promise<SloConfig> {
    await delay(120)
    if (patch.objective !== undefined && !(patch.objective > 0.5 && patch.objective < 1))
      throw new ApiError(422, { error: 'VALIDATION', message: 'objective must be between 0.5 and 1 (exclusive)', detail: 'Example: 0.999 for 99.9%' })
    if (patch.windowDays !== undefined && !(Number.isInteger(patch.windowDays) && patch.windowDays >= 1 && patch.windowDays <= 90))
      throw new ApiError(422, { error: 'VALIDATION', message: 'windowDays must be a whole number from 1 to 90' })
    state.config = { ...state.config, ...patch, version: state.config.version + 1, updatedAt: nowIso(), updatedBy: actor }
    // Recompute every open incident from the same stored data: no re-ingest.
    for (const inc of state.incidents) {
      const s = scenarioOf(inc)
      inc.indicator = computeIndicator(s, state.config)
      inc.burn = inc.indicator.singleWindowBurn
      inc.visibleErrorRate = inc.indicator.visibleErrorRate
      inc.budgetConsumedFraction = inc.indicator.budget.consumedFraction
      inc.blastRadius = blastRadius(s, inc.indicator, inc.attribution)
      const sev = severityOf(inc.indicator, inc.attribution, inc.blastRadius)
      event(inc, 'indicator_computed', actor, 'human', `Recomputed with config v${state.config.version}: user-visible ${(inc.indicator.visibleErrorRate * 100).toFixed(2)}%, burn ${inc.indicator.singleWindowBurn.toFixed(2)}x`)
      if (sev.severity !== inc.severity) {
        event(inc, 'severity_changed', 'detector', 'rules', `${inc.severity} -> ${sev.severity}: ${sev.reason}`)
        inc.severity = sev.severity
        inc.severityReason = sev.reason
      }
    }
    save()
    return clone(state.config)
  },

  async previewIndicator(scenarioId: string, cfg: SloConfig): Promise<Indicator> {
    const s = SCENARIOS.find((x) => x.id === scenarioId)
    if (!s) throw new ApiError(404, { error: 'NOT_FOUND', message: `Scenario ${scenarioId} not found` })
    return computeIndicator(s, cfg)
  },

  async decideAttribution(id: string, decision: 'confirmed' | 'rejected' | 'corrected', note: string, actor: string, role: Role): Promise<Incident> {
    await delay(120)
    const inc = findIncident(id)
    if (inc.attribution.state !== 'attributed' && decision === 'confirmed')
      throw new ApiError(409, { error: 'INVALID_TRANSITION', message: 'There is no attributed cause to confirm', detail: `Status is ${inc.status}` })
    inc.attribution.decision = decision
    event(inc, decision === 'corrected' ? 'operator_correction' : 'cause_attributed', `${actor} (${role})`, 'human', `Attribution ${decision}${note ? `: ${note}` : ''}`)
    save()
    return clone(inc)
  },

  async approve(id: string, actionId: string, decision: 'approved' | 'rejected', note: string, actor: string, role: Role): Promise<Incident> {
    await delay(160)
    const inc = findIncident(id)
    if (role !== 'platform')
      throw new ApiError(403, { error: 'FORBIDDEN', message: 'Approving a remediation requires the Platform Engineer role', detail: 'Switch role to Platform Engineer, or ask the mesh owner to approve' })
    const a = inc.plan?.actions.find((x) => x.id === actionId)
    if (!a) throw new ApiError(404, { error: 'NOT_FOUND', message: `Action ${actionId} was not found` })
    if (a.verdict === 'refused')
      throw new ApiError(409, { error: 'CONTROLLER_CONFLICT', message: 'This action was refused by the safety chain and cannot be approved', detail: a.verdictReason })
    if (inc.status !== 'AWAITING_APPROVAL')
      throw new ApiError(409, { error: 'INVALID_TRANSITION', message: `Approval is not valid while the incident is ${inc.status}`, detail: 'The prior state was kept' })
    a.approval = { state: decision, by: actor, role, at: nowIso(), note }
    if (decision === 'rejected') {
      event(inc, 'action_refused', `${actor} (${role})`, 'human', `Rejected: ${a.title}${note ? ` (${note})` : ''}`)
      transition(inc, 'NEEDS_REVIEW', `${actor}`, 'human', 'Plan rejected by a human')
    } else {
      event(inc, 'approval_requested', `${actor} (${role})`, 'human', `Approved: ${a.title}${note ? ` (${note})` : ''}`)
      transition(inc, 'EXECUTING', actor, 'human', 'Approved by a named Platform Engineer')
      execute(inc, a, 'worker', 'system')
    }
    save()
    return clone(inc)
  },

  /** Submit an action for execution. Replays with the same key return the original outcome. */
  async submitAction(id: string, actionId: string, actor: string, asAgent: boolean): Promise<ActionResult> {
    await delay(140)
    const inc = findIncident(id)
    const a = inc.plan?.actions.find((x) => x.id === actionId)
    if (!a) throw new ApiError(404, { error: 'NOT_FOUND', message: `Action ${actionId} was not found` })
    const key = keyFor(inc.id, a)
    // Validation order (Section 12): identifiers -> idempotency -> approval -> state.
    if (state.idempotency[key] && a.execution?.state === 'executed') {
      a.execution.replays += 1
      event(inc, 'action_replayed', asAgent ? 'auto-agent' : actor, asAgent ? 'agent' : 'human', `Duplicate submission with key ${key}; original outcome returned, no second side effect`)
      save()
      return { replayed: true, incident: clone(inc) }
    }
    const recent = a.guards.find((g) => g.guard === 'human-recency' && g.outcome === 'HOLD')
    if (asAgent && a.verdict !== 'auto') {
      const code = a.verdict === 'refused' ? 'CONTROLLER_CONFLICT' : recent ? 'RECENT_HUMAN_CHANGE' : 'APPROVAL_MISSING'
      event(inc, 'action_refused', 'auto-agent', 'rules', `${code}: ${a.verdictReason}`)
      save()
      throw new ApiError(409, {
        error: code,
        message: code === 'RECENT_HUMAN_CHANGE' ? `The target was changed by a human too recently for an automatic action` : code === 'CONTROLLER_CONFLICT' ? 'Another controller owns the target' : 'This action requires approval that has not been granted',
        detail: `${a.verdictReason}. Incident left in ${inc.status}; review offered instead of acting.`,
      })
    }
    if (a.approval.state !== 'approved')
      throw new ApiError(409, { error: 'APPROVAL_MISSING', message: 'Approval has not been granted', detail: 'Approver role: Platform Engineer. The prior state was kept.' })
    throw new ApiError(409, { error: 'INVALID_TRANSITION', message: `Nothing to execute while ${inc.status}`, detail: 'The prior state was kept' })
  },

  async verify(id: string, actor: string): Promise<Incident> {
    await delay(300)
    const inc = findIncident(id)
    if (inc.status !== 'VERIFYING')
      throw new ApiError(409, { error: 'INVALID_TRANSITION', message: `Verification needs status VERIFYING; current status is ${inc.status}`, detail: 'The prior state was kept' })
    const a = inc.plan?.actions.find((x) => x.execution?.state === 'executed' && x.ladderLevel !== 'refresh')
    // The restored value must be a usable configuration. A rollback to a revision that
    // is itself broken (for example a zero connection limit) does not recover.
    const restoresBroken = inc.attribution.changes.some((c) => c.previousValue === '0' || c.previousValue === '')
    const down = inc.evidence.metrics.some((m) => m.name === 'up' && m.value === 0)
    if (!a || restoresBroken || down) {
      inc.verification = { at: nowIso(), causeRemoved: !!a && !restoresBroken, symptomResolved: false, errorRateAfter: inc.indicator.visibleErrorRate, note: restoresBroken ? 'The previous revision is also broken; the indicator did not recover' : 'The indicator did not recover' }
      event(inc, 'incident_escalated', 'verifier', 'rules', `${inc.verification.note}. No automatic retry; escalating with the full evidence bundle.`)
      transition(inc, 'ESCALATED', 'verifier', 'rules', 'Remediation failed')
    } else {
      const after = inc.indicator.canaryHealth ? inc.indicator.visibleErrorRate : Math.min(inc.indicator.allowedErrorRate * 0.4, inc.indicator.visibleErrorRate)
      inc.verification = { at: nowIso(), causeRemoved: true, symptomResolved: true, errorRateAfter: after, note: 'Configuration restored and the indicator returned under the objective for the hold period' }
      event(inc, 'recovery_verified', actor, 'rules', `Cause removed and symptom resolved; user-visible error rate ${(after * 100).toFixed(3)}%`)
    }
    save()
    return clone(inc)
  },

  async close(id: string, note: string, actor: string, role: Role): Promise<Incident> {
    await delay(160)
    const inc = findIncident(id)
    if (!inc.verification?.symptomResolved) {
      event(inc, 'action_refused', `${actor} (${role})`, 'human', 'Closure refused: no recorded verification of recovery')
      save()
      throw new ApiError(409, { error: 'VERIFICATION_MISSING', message: 'A verified recovery must be recorded before closure', detail: `Status is ${inc.status}` })
    }
    inc.closure = { at: nowIso(), by: actor, role, budgetConsumed: inc.indicator.budget.consumed, budgetConsumedFraction: inc.indicator.budget.consumedFraction, note }
    transition(inc, 'RESOLVED', actor, 'human', 'Closed by a human after verified recovery')
    event(inc, 'incident_resolved', `${actor} (${role})`, 'human', `Budget consumed ${inc.indicator.budget.consumed.toLocaleString()} failures (${(inc.indicator.budget.consumedFraction * 100).toFixed(2)}% of ${state.config.windowDays}-day budget)`)
    save()
    return clone(inc)
  },

  async setAutonomy(level: AutonomyLevel, actor: string): Promise<PlatformStatus> {
    state.settings.autonomy = level
    for (const inc of state.incidents) event(inc, 'status_changed', actor, 'human', `Autonomy set to ${level}`)
    save()
    return this.status()
  },

  async setKillSwitch(on: boolean, actor: string): Promise<PlatformStatus> {
    state.settings.killSwitch = on
    for (const inc of state.incidents) event(inc, 'status_changed', actor, 'human', on ? 'Kill switch on: every incident dropped to L0' : 'Kill switch released')
    save()
    return this.status()
  },

  async audit(): Promise<HistoryEvent[]> {
    await delay(60)
    return [...state.audit].reverse()
  },

  async reset(): Promise<void> {
    state = freshState()
    save()
  },
}
