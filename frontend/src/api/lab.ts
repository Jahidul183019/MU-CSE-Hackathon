// Concurrency lab client: POST /lab/concurrency streams NDJSON events from the Go runner
// (backend/internal/core/conclab). Live backend only.
import { apiUrl, forgetToken, signIn, type Actor } from './client'
import { ApiError } from './errors'

export interface LabConfig {
  incidents: number
  workers: number
  think_ms: number
  hot_incidents: number
  writers_per_hot: number
  duplicate_pct: number
  cancel_after_ms: number
  seed?: number
}

export interface LabCell {
  i: number
  id?: string
  sev?: string
  svc?: string
  w: number
  ms: number
  state: 'committed' | 'duplicate' | 'failed' | 'cancelled'
  err?: string
}

export interface LabPool { acquired: number; max: number; waits: number }

export interface LabHot {
  id: string
  writers: number
  succeeded: number
  conflicts: number
  versions: number[] | null
  final_version: number
  severity_events: number
  max_attempts: number
  serialized: boolean
}

export interface LabCheck { name: string; ok: boolean; observed: string }

export interface LabResult {
  run: string
  config: LabConfig
  cancelled: boolean
  declare_ms: number
  contend_ms: number
  total_ms: number
  committed: number
  duplicates: number
  failed: number
  throughput_per_s: number
  peak_in_flight: number
  peak_writers: number
  pool_max: number
  pool_peak: number
  pool_waits: number
  latency_p50_ms: number
  latency_p99_ms: number
  goroutines_before: number
  goroutines_after: number
  hot: LabHot[] | null
  checks: LabCheck[]
  ids: string[] | null
}

export interface LabEvent {
  type: 'start' | 'phase' | 'tick' | 'result' | 'error'
  t_ms: number
  phase?: string
  run?: string
  config?: LabConfig
  instance?: string
  in_flight: number
  peak_in_flight: number
  goroutines: number
  committed: number
  duplicates: number
  failed: number
  conflicts: number
  writes: number
  pool: LabPool
  cells?: LabCell[] | null
  result?: LabResult
  error?: string
}

async function open(cfg: LabConfig, actor: Actor, signal?: AbortSignal) {
  return fetch(apiUrl('/lab/concurrency'), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'application/x-ndjson', Authorization: `Bearer ${await signIn(actor.role)}` },
    body: JSON.stringify(cfg),
    signal,
  })
}

/** Runs the lab and calls onEvent for every line as it arrives. */
export async function streamLab(cfg: LabConfig, actor: Actor, onEvent: (e: LabEvent) => void, signal?: AbortSignal) {
  let res = await open(cfg, actor, signal)
  if (res.status === 401 && forgetToken(actor.role)) res = await open(cfg, actor, signal)
  if (!res.ok || !res.body) {
    const b = (await res.json().catch(() => ({}))) as Partial<{ error: string; message: string; detail: string }>
    throw new ApiError(res.status, { error: b.error ?? `HTTP_${res.status}`, message: b.message ?? res.statusText, detail: b.detail })
  }
  const reader = res.body.getReader()
  const dec = new TextDecoder()
  let buf = ''
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    buf += dec.decode(value, { stream: true })
    let nl: number
    while ((nl = buf.indexOf('\n')) >= 0) {
      const line = buf.slice(0, nl).trim()
      buf = buf.slice(nl + 1)
      if (line) onEvent(JSON.parse(line) as LabEvent)
    }
  }
  if (buf.trim()) onEvent(JSON.parse(buf) as LabEvent)
}
