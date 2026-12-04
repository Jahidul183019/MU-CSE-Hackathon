// Live data input client (backend: routes_ingest.go, docs/LIVE_DATA.md). Real metrics, OTLP traces,
// OTLP logs and change events are pushed per named dataset and analysed as scenario "live:<id>".
import { mutateLive, request, type Actor } from './client'
import { ApiError } from './errors'

export type IngestKind = 'metrics' | 'traces' | 'logs' | 'changes' | 'bundle'
export const INGEST_KINDS: IngestKind[] = ['metrics', 'traces', 'logs', 'changes', 'bundle']

export interface Dataset {
  id: string
  title: string
  service: string
  start?: string
  step_seconds: number
  created_by: string
  created_at: string
  version: number
}

export interface Batch {
  seq: number
  dataset: string
  kind: IngestKind
  counts: Record<string, number>
  actor: string
  idempotency_key?: string
  received_at: string
}

export interface Handling {
  series: number
  points_per_series: number
  hours: number
  spans: number
  logs: number
  changes: number
  start: string
  end: string
  no_data_steps: number
  overwritten_samples: number
  off_grid_samples_snapped: number
  samples_outside_window_dropped: number
  duplicate_changes_dropped: number
  duplicate_otlp_resources_dropped: number
  warnings: string[] | null
}

export interface DatasetView {
  dataset: Dataset
  batches: Batch[]
  handling?: Handling
  assembly_error?: string
}

export interface PushResult { dataset: string; kind: IngestKind; counts: Record<string, number>; stored: boolean; replay: boolean; version: number }

export interface Prediction {
  id: string
  verdict: string
  mechanism: string
  severity: string
  callee?: string
  top_object?: string
  top_field?: string
  top_change?: string
  top_source?: string
  ruled_out_objects: string[]
  gaps: number
  availability_pages: boolean
  latency_pages: boolean
  firing_tier: number
  no_data_alerts: number
  counter_resets: number
  merchant_alerts: string[]
  recommendation?: string
}

export interface Comparison {
  result: 'MATCH' | 'DIFF'
  expected: Prediction
  live: Prediction
  differences: { field: string; predicted: unknown; live: unknown }[]
  fields_compared: number
}

/** The LLM's independent reading of the dataset's logs, set beside the measured mechanism (routes_ingest.go aiReading). */
export interface AiCheck {
  agreement: 'agree' | 'disagree' | 'not_applicable' | 'unavailable'
  expected_mode: string
  reason: string
  records_sent: number
  reading?: {
    decided_by: string
    adapter?: string
    model?: string
    needs_review: boolean
    review_reasons: string[] | null
    model_attempts?: number
    tokens_used?: number
    cached?: boolean
    timing?: { total_ms: number; model_ms?: number }
    cross_check?: { flag_table_mode: string; agrees: boolean }
    reading: {
      failure_mode: string
      call_outcome?: string
      failing_caller?: string
      constrained_callee?: string
      evidence_ids: string[] | null
      evidence_strength?: string
      rationale: string
      unknowns?: string[] | null
      injection_suspected_ids?: string[] | null
    }
  }
}

// Keep the colon literal in scenario ids ("live:<id>"), as advanced.ts does: the API routes on it.
const enc = (id: string) => encodeURIComponent(id).replace(/%3A/gi, ':')
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

/** Mutations honour 429 + Retry-After by resending with the SAME key (a replay, never a second copy). */
async function write<T>(path: string, body: unknown, actor: Actor, key: string): Promise<T> {
  for (let attempt = 0; ; attempt++) {
    try {
      return await mutateLive<T>('POST', path, body, actor, key)
    } catch (e) {
      if (e instanceof ApiError && e.status === 429 && attempt < 8) {
        await sleep(1200 * (attempt + 1))
        continue
      }
      throw e
    }
  }
}

export const liveApi = {
  datasets: async () => (await request<{ items: Dataset[] | null }>('GET', '/ingest/datasets')).items ?? [],
  dataset: (id: string) => request<DatasetView>('GET', `/ingest/datasets/${enc(id)}`),
  create: (d: { id: string; title?: string; service?: string }, actor: Actor) =>
    write<{ dataset: Dataset; created: boolean }>('/ingest/datasets', d, actor, `create-${d.id}-${d.service ?? ''}-${d.title ?? ''}`.slice(0, 190)),
  push: (id: string, kind: IngestKind, body: unknown, actor: Actor, key: string) => write<PushResult>(`/ingest/datasets/${enc(id)}/${kind}`, body, actor, key),
  predictions: async () => (await request<{ items: Prediction[] | null }>('GET', '/predictions')).items ?? [],
  aiCheck: async (id: string) => (await request<{ ai: AiCheck }>('GET', `/advanced/scenarios/${enc(`live:${id}`)}?ai=true`)).ai,
  compare: (id: string, expect: string) => request<Comparison>('GET', `/ingest/datasets/${enc(id)}/compare?expect=${enc(expect)}`),
}

/** Recognise a file's kind from its JSON shape (the data contract in docs/LIVE_DATA.md). */
export function detectKind(doc: unknown): IngestKind | null {
  if (!doc || typeof doc !== 'object' || Array.isArray(doc)) return null
  const o = doc as Record<string, unknown>
  if ('resourceSpans' in o) return 'traces'
  if ('resourceLogs' in o) return 'logs'
  if (Array.isArray(o.series)) return 'metrics'
  if (Array.isArray(o.changes)) return 'changes'
  if ('counters' in o || 'otlp' in o || 'change_events' in o) return 'bundle'
  return null
}
