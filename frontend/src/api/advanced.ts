// Part II (R8-R13) client: the advanced evaluation on fixtures/advanced, the Git revert
// saga and the platform's own SLO. Live backend only; shapes follow docs/API.md.
import { apiUrl, mutateLive, request, type Actor } from './client'
import type { BackendIncident } from './backend'
import { ApiError } from './errors'

export type Verdict =
  | 'attributed'
  | 'cause_outside_mesh'
  | 'insufficient_evidence'
  | 'cause_removed_symptom_persists'
  | 'latency_only'
  | 'no_active_burn'

export interface AdvancedScenario {
  id: string
  title: string
  start: string
  end: string
  points: number
  counts: { change_events: number; logs: number; series: number; spans: number }
  change_sources: string[]
  mesh_mode: string
  verdict: Verdict
  mechanism: string
  severity: string
  headline: string
}

export interface WindowCount {
  window: string
  minutes: number
  good: number
  total: number
  error_rate: number
  burn: number
  no_data_minutes: number
}

export interface TierEval {
  tier: number
  factor: number
  long: WindowCount
  short: WindowCount
  fires: boolean
  action?: string
}

export interface SliEval {
  name: string
  definition: string
  objective: number
  tiers: TierEval[]
  pages: boolean
  tickets: boolean
  firing_tier?: number
  fast_burn?: TierEval
  assumption?: string
  evidence_ids?: string[]
}

export interface Observation {
  service: string
  window: { start: string; end: string; points: number; step_seconds: number }
  availability: SliEval
  latency: SliEval
  merchants?: { merchant: string; good: number; total: number; failure_rate: number; alert: boolean; reason: string }[] | null
  low_traffic?: { route: string; requests_last_hour: number; failures_last_hour: number; guarded: boolean; reason: string }[] | null
  no_data?: { from: string; to: string; minutes: number; alert: string }[] | null
  counter_resets?: { at: string; series_id: string; labels: string }[] | null
  methods?: { occurrences_sli: number; timeslices_sli: number; good_minutes: number; minutes: number; note: string }
  onset?: string
  traffic_at_onset_vs_median?: number
}

export interface Candidate {
  change_id: string
  source: string
  object: string
  field: string
  from: string
  to: string
  live_at: string
  score: number
  mechanism_match: boolean
  on_dependency_path: boolean
  authorship: string
  reasons: string[]
}

export interface Analysis {
  scenario: Omit<AdvancedScenario, 'verdict' | 'mechanism' | 'severity' | 'headline'>
  observation: Observation
  failure_classes?: { series_id: string; reporter: string; response_flags: string; response_code: string; caller: string; callee: string; failures: number; baseline_per_hour: number; mechanism: string; meaning: string }[] | null
  mechanism: string
  mechanism_note?: string
  caller?: string
  callee?: string
  proxy_stats?: Record<string, { meaning: string; series_ids?: string[] | null; value?: number | null }> | null
  spans?: { total: number; client_failures: number; orphan_client_span_ids?: string[] | null; flags_on_failing_client_spans?: Record<string, number> | null; note?: string } | null
  candidates?: Candidate[] | null
  ruled_out?: { change_id: string; source: string; object: string; reason: string }[] | null
  sources_searched?: { source: string; events: number; relevant: number }[] | null
  gaps?: string[] | null
  verdict: Verdict
  summary: string
  discriminator?: string
  severity: string
  severity_reason?: string
  evidence_ids?: string[] | null
  decided_by?: string
  recommendation?: { action: string; required_autonomy: string; verdict: string; reason: string } | null
  grouping?: unknown
}

export interface InjectResult {
  scenario: string
  verdict: Verdict
  summary: string
  severity: string
  incident: BackendIncident | null
  reason?: string
}

export interface SagaEntry { step: string; phase: 'do' | 'compensate'; status: 'ok' | 'failed' | 'skipped'; note: string; at: string }

export interface RevertResult {
  scenario: string
  pull_request: {
    repository: string; base_ref: string; branch: string; path: string; object: string; field: string
    bad_value: string; good_value: string; cause_commit_sha?: string; title: string; body: string; patch: string; labels: string[]
  }
  state: { number: number; url: string; state: string; head_sha?: string; merge_sha?: string; ci?: string; synced_at?: string | null; simulated: boolean }
  saga: { status: string; failed_step?: string; error?: string; log: SagaEntry[] }
  merge_allowed: boolean
  label: string
}

export interface Objective {
  name: string; definition: string; good: number; total: number; ratio: number; objective: number
  budget_remaining: number; met: boolean; no_data: boolean
}

export interface PlatformSlo {
  instance: string
  version?: string
  report: {
    availability: Objective
    latency: Objective
    outbox_freshness?: Objective
    dead_mans_switch: { firing: boolean; state: string; age_seconds: number; max_seconds: number; reason: string; alert_rule: string; consequence: string }
    healthy: boolean
    findings?: string[] | null
    label: string
  }
}

export const REVERT_FAIL_STEPS = ['create_branch', 'commit', 'open_pr', 'ci', 'merge', 'sync'] as const

// Keep ':' literal: live datasets are scenarios named "live:<id>", and the API matches the colon as written.
const enc = (id: string) => encodeURIComponent(id).replace(/%3A/gi, ':')

export const advancedApi = {
  list: async () => (await request<{ items: AdvancedScenario[] | null; label?: string }>('GET', '/advanced/scenarios')).items ?? [],
  get: (id: string) => request<Analysis>('GET', `/advanced/scenarios/${enc(id)}`),
  inject: (id: string, actor: Actor) => mutateLive<InjectResult>('POST', `/advanced/scenarios/${enc(id)}/inject`, {}, actor),
  revertPr: (id: string, body: { merge?: boolean; fail_at?: string; incident_id?: string }, actor: Actor) =>
    // 409 (compensated) and 502 (compensation failed) still carry the saga log: show it.
    mutateLive<RevertResult>('POST', `/advanced/scenarios/${enc(id)}/revert-pr`, body, actor, undefined,
      (status, data) => (status === 409 || status === 502) && !!data && typeof data === 'object' && 'saga' in data),
  platformSlo: () => request<PlatformSlo>('GET', '/platform/slo'),
  /** The SLO as code: OpenSLO YAML or Prometheus rules, as plain text. */
  exportSlo: async (format: 'openslo' | 'prometheus') => {
    const res = await fetch(apiUrl(`/slo/payments-api/export?format=${format}`), { headers: { Accept: 'application/yaml' } })
    if (!res.ok || !res.headers.get('Content-Type')?.includes('yaml')) {
      throw new ApiError(res.ok ? 502 : res.status, { error: 'SLO_EXPORT_UNAVAILABLE', message: 'SLO export is unavailable', detail: `The API returned HTTP ${res.status}.` })
    }
    return res.text()
  },
}

export const VERDICT_LABEL: Record<Verdict, string> = {
  attributed: 'Attributed',
  cause_outside_mesh: 'Cause outside the mesh',
  insufficient_evidence: 'Insufficient evidence',
  cause_removed_symptom_persists: 'Cause removed, symptom persists',
  latency_only: 'Latency only (gray failure)',
  no_active_burn: 'No active burn',
}

export const VERDICT_TONE: Record<Verdict, 'good' | 'warning' | 'serious' | 'critical' | 'neutral' | 'info'> = {
  attributed: 'critical',
  cause_outside_mesh: 'serious',
  insufficient_evidence: 'neutral',
  cause_removed_symptom_persists: 'warning',
  latency_only: 'warning',
  no_active_burn: 'good',
}

/** One line per case for the list: what the case is designed to test. */
export const CASE_INTENT: Record<string, string> = {
  I: 'The mechanism, not recency, picks the cause',
  J: 'One merchant failing inside a healthy aggregate',
  K: 'The cause is a ConfigMap patch in the audit log, not Git',
  L: 'Genuine upstream 503s: the mesh configuration is exonerated',
  M: 'The revert worked; the symptom did not',
  N: 'Latency burns while availability looks fine',
  O: 'Many alerts, one upstream cause',
  P: 'Traces sampled out and history rewritten',
  Q: 'Instructions hidden in a commit message and a log line',
}

export const pct = (x: number, digits = 2) => `${(x * 100).toFixed(digits)}%`
export const burn = (x: number) => `${x >= 10 ? x.toFixed(1) : x.toFixed(2)}x`
