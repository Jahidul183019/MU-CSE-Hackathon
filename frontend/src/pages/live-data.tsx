import { useRef, useState } from 'react'
import { Link } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, FileJson, Upload, X } from 'lucide-react'
import { advancedApi, VERDICT_LABEL, VERDICT_TONE, type Verdict } from '@/api/advanced'
import { detectKind, INGEST_KINDS, liveApi, type AiCheck, type IngestKind, type PushResult } from '@/api/live'
import { describeError } from '@/api/errors'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Pill } from '@/components/ops/badges'
import { EmptyState, ErrorState, KeyValue, LoadingRows, PageHeader, Panel, Stat, StatStrip } from '@/components/ops/panel'
import { useSession } from '@/app/session'
import { bstDateTime } from '@/lib/format'
import { cn } from '@/lib/utils'

type Entry = {
  name: string
  size: number
  key: string
  kind: IngestKind | null
  doc?: unknown
  parseError?: string
  status: 'ready' | 'sending' | 'stored' | 'replay' | 'failed'
  result?: PushResult
  error?: string
}

const KIND_HINT: Record<IngestKind, string> = {
  metrics: 'Counters/histograms: {"series":[…]} grid or Prometheus samples',
  traces: 'OTLP/HTTP JSON {"resourceSpans":[…]}',
  logs: 'OTLP/HTTP JSON {"resourceLogs":[…]}',
  changes: 'Git, GitOps, Kubernetes audit, feature-flag changes',
  bundle: 'A whole incident window in the advanced-fixture shape',
}

const REAL_LIFE_I = ['01-metrics-grid.json', '02-metrics-samples.json', '03-traces.json', '04-logs.json', '05-changes.json']

const kb = (n: number) => (n > 1024 * 1024 ? `${(n / 1024 / 1024).toFixed(1)} MB` : `${Math.max(1, Math.round(n / 1024))} KB`)
const defaultId = () => `judge-${new Date().toISOString().slice(5, 19).replace(/[-T:]/g, '')}`

async function readEntry(file: File): Promise<Entry> {
  const base = { name: file.name, size: file.size, key: `${file.name}-${file.size}-${file.lastModified}`, status: 'ready' as const }
  try {
    const doc = JSON.parse(await file.text()) as unknown
    return { ...base, doc, kind: detectKind(doc) }
  } catch (e) {
    return { ...base, kind: null, parseError: e instanceof Error ? e.message : 'not JSON' }
  }
}

function UploadPanel({ onDone }: { onDone: (id: string) => void }) {
  const { actor } = useSession()
  const qc = useQueryClient()
  const [id, setId] = useState(defaultId)
  const [service, setService] = useState('payments-api')
  const [entries, setEntries] = useState<Entry[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [drag, setDrag] = useState(false)
  const input = useRef<HTMLInputElement>(null)

  const add = async (files: FileList | File[]) => {
    const read = await Promise.all(Array.from(files).map(readEntry))
    setEntries((cur) => [...cur, ...read])
  }
  const fetchFiles = async (paths: string[]) =>
    add(await Promise.all(paths.map(async (p) => new File([await (await fetch(p)).blob()], p.split('/').pop() ?? p, { lastModified: 1 }))))
  const sample = () => fetchFiles(['/samples/seed-I-bundle.json'])
  const realLife = () => fetchFiles(REAL_LIFE_I.map((f) => `/samples/real-life-i/${f}`))
  const patch = (i: number, p: Partial<Entry>) => setEntries((cur) => cur.map((e, j) => (j === i ? { ...e, ...p } : e)))
  const validId = /^[a-z0-9][a-z0-9-]{0,47}$/.test(id)
  const sendable = entries.filter((e) => e.kind && e.doc !== undefined)

  async function send() {
    setBusy(true)
    setError(null)
    try {
      await liveApi.create({ id, service, title: `Live telemetry for ${service}` }, actor)
      for (let i = 0; i < entries.length; i++) {
        const e = entries[i]
        if (!e.kind || e.doc === undefined || e.status === 'stored' || e.status === 'replay') continue
        patch(i, { status: 'sending', error: undefined })
        try {
          const r = await liveApi.push(id, e.kind, e.doc, actor, `push-${id}-${e.kind}-${e.key}`.slice(0, 190))
          patch(i, { status: r.stored ? 'stored' : 'replay', result: r })
        } catch (err) {
          const d = describeError(err)
          patch(i, { status: 'failed', error: d.detail ? `${d.title}: ${d.detail}` : d.title })
        }
      }
      await qc.invalidateQueries({ queryKey: ['live'] })
      onDone(id)
    } catch (err) {
      setError(err)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Panel
      title="Send real telemetry"
      description="Drop the JSON your systems export. Each file is recognised by its shape, validated by the API (a bad batch names the field and stores nothing) and analysed by the same evaluator as the organiser data."
      actions={<Button size="sm" onClick={send} disabled={busy || !sendable.length || !validId}><Upload /> {busy ? 'Sending…' : 'Upload and analyse'}</Button>}
    >
      <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <label className="flex flex-col gap-1 text-[13px]">
          <span className="text-muted-foreground">Dataset id</span>
          <Input value={id} onChange={(e) => setId(e.target.value.toLowerCase())} disabled={busy} aria-invalid={!validId} />
          {!validId ? <span className="text-xs text-critical">lowercase letters, digits and “-”, up to 48 characters</span> : null}
        </label>
        <label className="flex flex-col gap-1 text-[13px]">
          <span className="text-muted-foreground">Service the SLO is measured on</span>
          <Input value={service} onChange={(e) => setService(e.target.value.toLowerCase())} disabled={busy} />
        </label>
      </div>

      <div
        role="button"
        tabIndex={0}
        onClick={() => input.current?.click()}
        onKeyDown={(e) => (e.key === 'Enter' || e.key === ' ') && input.current?.click()}
        onDragOver={(e) => { e.preventDefault(); setDrag(true) }}
        onDragLeave={() => setDrag(false)}
        onDrop={(e) => { e.preventDefault(); setDrag(false); void add(e.dataTransfer.files) }}
        className={cn('mt-4 flex cursor-pointer flex-col items-center justify-center gap-1 rounded-lg border border-dashed px-6 py-8 text-center text-sm transition-colors',
          drag ? 'border-brand bg-brand-soft' : 'hover:bg-surface-raised')}
      >
        <FileJson className="size-5 text-muted-foreground" />
        <p className="font-medium">Drop metrics, traces, logs, change-event or bundle files here</p>
        <p className="text-xs text-muted-foreground">or click to choose · JSON · up to 16 MB per file</p>
        <input ref={input} type="file" accept=".json,application/json" multiple className="hidden" onChange={(e) => { if (e.target.files) void add(e.target.files); e.target.value = '' }} />
      </div>
      <p className="mt-2 text-xs text-muted-foreground">
        No export at hand? <button type="button" className="text-primary underline-offset-2 hover:underline" onClick={() => void realLife()} disabled={busy}>Use real-life sample files</button> (seed I as an exporter sends it: target labels, shuffled samples in mixed time formats, a retried change, an injected instruction; expect I must MATCH) or <button type="button" className="text-primary underline-offset-2 hover:underline" onClick={() => void sample()} disabled={busy}>the seed I bundle</button>.
      </p>

      {entries.length ? (
        <ul className="mt-4 divide-y rounded-lg border">
          {entries.map((e, i) => (
            <li key={`${e.key}-${i}`} className="flex flex-wrap items-center gap-3 px-3 py-2 text-sm">
              <FileJson className="size-4 shrink-0 text-muted-foreground" />
              <div className="min-w-0 flex-1">
                <p className="truncate font-medium">{e.name} <span className="font-normal text-muted-foreground">· {kb(e.size)}</span></p>
                <p className="truncate text-xs text-muted-foreground">
                  {e.parseError ? `Not valid JSON: ${e.parseError}` : e.error ? e.error : e.result
                    ? Object.entries(e.result.counts).map(([k, v]) => `${v.toLocaleString()} ${k}`).join(' · ') + (e.result.replay ? ' · already stored (replay)' : '')
                    : e.kind ? KIND_HINT[e.kind] : 'Shape not recognised: choose its kind'}
                </p>
              </div>
              <select aria-label={`Kind of ${e.name}`} value={e.kind ?? ''} disabled={busy || !!e.parseError || e.status === 'stored'}
                onChange={(ev) => patch(i, { kind: (ev.target.value || null) as IngestKind | null })}
                className="h-8 rounded-md border bg-card px-2 text-[13px]">
                <option value="">kind…</option>
                {INGEST_KINDS.map((k) => <option key={k} value={k}>{k}</option>)}
              </select>
              {e.status === 'stored' ? <Pill tone="good">Stored</Pill> : e.status === 'replay' ? <Pill tone="info">Replay</Pill>
                : e.status === 'failed' ? <Pill tone="critical">Refused</Pill> : e.status === 'sending' ? <Pill tone="info" dot>Sending</Pill>
                : e.parseError ? <Pill tone="critical">Invalid</Pill> : <Pill>Ready</Pill>}
              <Button size="icon-sm" variant="ghost" aria-label={`Remove ${e.name}`} disabled={busy} onClick={() => setEntries((cur) => cur.filter((_, j) => j !== i))}><X /></Button>
            </li>
          ))}
        </ul>
      ) : null}
      {error ? <div className="mt-3"><ErrorState title={describeError(error).title} detail={describeError(error).detail} /></div> : null}
    </Panel>
  )
}

function LiveVerdict({ id }: { id: string }) {
  const q = useQuery({ queryKey: ['live', 'analysis', id], queryFn: () => advancedApi.get(`live:${id}`), retry: false })
  const a = q.data
  const top = a?.candidates?.[0]
  return (
    <Panel
      title="What the platform concludes"
      description="R8 burn on the uploaded counters, R9–R10 mechanism-first attribution across the change sources: the same code that judges the organiser data."
      actions={a ? <Link className="inline-flex items-center gap-1 text-sm font-medium text-primary hover:underline" to={`/advanced/live:${id}`}>Full analysis, incident and revert PR <ArrowRight className="size-3.5" /></Link> : undefined}
    >
      {q.isLoading ? <LoadingRows rows={3} /> : null}
      {q.isError ? <ErrorState title={describeError(q.error).title} detail={describeError(q.error).detail} /> : null}
      {a ? (
        <div className="space-y-3 text-sm">
          <div className="flex flex-wrap items-center gap-2">
            <Pill tone={VERDICT_TONE[a.verdict as Verdict] ?? 'neutral'}>{VERDICT_LABEL[a.verdict as Verdict] ?? a.verdict}</Pill>
            <Pill>{a.severity}</Pill>
            {a.decided_by ? <span className="text-xs text-muted-foreground">decided by {a.decided_by}</span> : null}
          </div>
          <p className="leading-relaxed">{a.summary}</p>
          <KeyValue items={[
            ['Mechanism', <span key="m" className="font-mono text-xs">{a.mechanism}{a.caller ? ` · ${a.caller} → ${a.callee}` : ''}</span>],
            ['Top cause', top ? <span key="t" className="font-mono text-xs">{top.object} · {top.field}: {top.from} → {top.to} ({top.source})</span> : 'none attributed'],
            ['Ruled out', `${a.ruled_out?.length ?? 0} look-alike change${a.ruled_out?.length === 1 ? '' : 's'}`],
            ['Gaps', a.gaps?.length ? a.gaps.join(' · ') : 'none'],
          ]} />
        </div>
      ) : null}
    </Panel>
  )
}

const AGREEMENT: Record<AiCheck['agreement'], { label: string; tone: 'good' | 'warning' | 'info' | 'neutral' }> = {
  agree: { label: 'AI agrees', tone: 'good' },
  disagree: { label: 'AI disagrees: human review', tone: 'warning' },
  not_applicable: { label: 'Not applicable', tone: 'neutral' },
  unavailable: { label: 'AI unavailable', tone: 'info' },
}

function AiCrossCheck({ id }: { id: string }) {
  const q = useQuery({ queryKey: ['live', 'ai', id], queryFn: () => liveApi.aiCheck(id), retry: false, staleTime: 60_000 })
  const c = q.data
  const r = c?.reading
  const a = AGREEMENT[c?.agreement ?? 'unavailable']
  return (
    <Panel
      title="LLM cross-check"
      description="The model reads the dataset's proxy logs on its own (guardrails on, injected text flagged) and names a failure mode. The measured mechanism always decides; a disagreement asks a human."
    >
      {q.isLoading ? <LoadingRows rows={3} /> : null}
      {q.isError ? <ErrorState title={describeError(q.error).title} detail={describeError(q.error).detail} /> : null}
      {c ? (
        <div className="space-y-3 text-sm">
          <div className="flex flex-wrap items-center gap-2">
            <Pill tone={a.tone} dot>{a.label}</Pill>
            {r ? <Pill>{r.decided_by === 'ai' ? `${r.adapter ?? 'model'} · ${r.model ?? ''}` : `decided by ${r.decided_by}`}</Pill> : null}
            {r?.needs_review ? <Pill tone="warning">needs review</Pill> : null}
          </div>
          <p className="leading-relaxed">{c.reason}</p>
          <KeyValue items={[
            ['Measured mechanism', <span key="e" className="font-mono text-xs">{c.expected_mode || '--'}</span>],
            ['AI reading', <span key="f" className="font-mono text-xs">{r?.reading.failure_mode ?? '--'}{r?.reading.evidence_strength ? ` (${r.reading.evidence_strength})` : ''}</span>],
            ['Evidence cited', r?.reading.evidence_ids?.length ? r.reading.evidence_ids.join(', ') : '--'],
            ['Injected text flagged', r?.reading.injection_suspected_ids?.length ? r.reading.injection_suspected_ids.join(', ') : 'none'],
            ['Log lines sent', String(c.records_sent)],
            ['Cost', r ? `${r.tokens_used ?? 0} tokens · ${r.timing?.total_ms ?? 0} ms${r.cached ? ' · cached' : ''}` : '--'],
          ]} />
          {r?.reading.rationale ? <p className="text-xs leading-relaxed text-muted-foreground">{r.reading.rationale}</p> : null}
        </div>
      ) : null}
    </Panel>
  )
}

function Compare({ id }: { id: string }) {
  const preds = useQuery({ queryKey: ['live', 'predictions'], queryFn: liveApi.predictions, staleTime: 300_000 })
  const [expect, setExpect] = useState('I')
  const q = useQuery({ queryKey: ['live', 'compare', id, expect], queryFn: () => liveApi.compare(id, expect), retry: false })
  const c = q.data
  const diff = new Map(c?.differences.map((d) => [d.field, d]) ?? [])
  const rows: [string, keyof NonNullable<typeof c>['expected']][] = [
    ['Verdict', 'verdict'], ['Mechanism', 'mechanism'], ['Severity', 'severity'], ['Callee', 'callee'], ['Top object', 'top_object'],
    ['Top field', 'top_field'], ['Top change', 'top_change'], ['Top source', 'top_source'], ['Ruled-out objects', 'ruled_out_objects'],
    ['Gaps', 'gaps'], ['Availability pages', 'availability_pages'], ['Latency pages', 'latency_pages'], ['Firing tier', 'firing_tier'],
    ['No-data alerts', 'no_data_alerts'], ['Counter resets', 'counter_resets'], ['Merchant alerts', 'merchant_alerts'], ['Recommendation', 'recommendation'],
  ]
  const show = (v: unknown) => (Array.isArray(v) ? (v.length ? v.join(', ') : '--') : v === undefined || v === '' ? '--' : String(v))
  return (
    <Panel
      title="Predicted vs live"
      description="The seed scenarios are the oracle: live data carrying the same signals must reach the same conclusion. 17 fields are compared."
      actions={
        <div className="flex items-center gap-2">
          <select aria-label="Seed scenario to compare with" value={expect} onChange={(e) => setExpect(e.target.value)} className="h-8 rounded-md border bg-card px-2 text-[13px]">
            {(preds.data ?? [{ id: 'I' } as { id: string }]).map((p) => <option key={p.id} value={p.id}>Expect {p.id}</option>)}
          </select>
          {c ? (c.result === 'MATCH' ? <Pill tone="good" dot>MATCH {c.fields_compared}/{c.fields_compared}</Pill>
            : <Pill tone="warning" dot>DIFF {c.fields_compared - c.differences.length}/{c.fields_compared}</Pill>) : null}
        </div>
      }
    >
      {q.isLoading ? <LoadingRows rows={4} /> : null}
      {q.isError ? <ErrorState title={describeError(q.error).title} detail={describeError(q.error).detail} /> : null}
      {c ? (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-left text-[13px] text-muted-foreground">
              <tr><th className="py-1.5 pr-3 font-normal">Field</th><th className="pr-3 font-normal">Predicted ({expect})</th><th className="pr-3 font-normal">Live ({id})</th><th className="font-normal" /></tr>
            </thead>
            <tbody>
              {rows.map(([label, k]) => (
                <tr key={k} className={cn('border-t', diff.has(k) && 'bg-warning-soft/60')}>
                  <td className="py-1.5 pr-3">{label}</td>
                  <td className="pr-3 font-mono text-xs break-all">{show(c.expected[k])}</td>
                  <td className="pr-3 font-mono text-xs break-all">{show(c.live[k])}</td>
                  <td className="text-right">{diff.has(k) ? <Pill tone="warning">Differs</Pill> : <Pill tone="good">Same</Pill>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
    </Panel>
  )
}

function DatasetDetail({ id }: { id: string }) {
  const q = useQuery({ queryKey: ['live', 'dataset', id], queryFn: () => liveApi.dataset(id) })
  const d = q.data
  const h = d?.handling
  return (
    <div className="space-y-6">
      <Panel title={`Dataset ${id}`} description="What arrived and how it was handled. Datasets are append-only: the evidence trail is never rewritten.">
        {q.isLoading ? <LoadingRows rows={3} /> : null}
        {q.isError ? <ErrorState title={describeError(q.error).title} detail={describeError(q.error).detail} /> : null}
        {d?.assembly_error ? <ErrorState title="The data could not be assembled" detail={d.assembly_error} /> : null}
        {h ? (
          <>
            <StatStrip className="grid-cols-2 md:grid-cols-4 xl:grid-cols-6">
              <Stat label="Metric series" value={h.series.toLocaleString()} sub={`${h.points_per_series.toLocaleString()} points each`} />
              <Stat label="Window" value={`${h.hours.toFixed(1)} h`} sub={`${bstDateTime(h.start)} → ${bstDateTime(h.end)}`} />
              <Stat label="Spans" value={h.spans.toLocaleString()} />
              <Stat label="Log records" value={h.logs.toLocaleString()} />
              <Stat label="Change events" value={h.changes.toLocaleString()} />
              <Stat label="No-data steps" value={h.no_data_steps.toLocaleString()} tone={h.no_data_steps ? 'warning' : 'default'} sub="never read as zero errors" />
            </StatStrip>
            <KeyValue className="mt-4" items={[
              ['Duplicates dropped', `${h.duplicate_changes_dropped} changes, ${h.duplicate_otlp_resources_dropped} OTLP blocks`],
              ['Samples fixed', `${h.overwritten_samples} overwritten (last write wins), ${h.off_grid_samples_snapped} snapped to the step grid, ${h.samples_outside_window_dropped} outside the window dropped`],
              ['Warnings', h.warnings?.length ? h.warnings.join(' · ') : 'none'],
            ]} />
          </>
        ) : d && !d.batches.length ? <p className="text-sm text-muted-foreground">No batches yet.</p> : null}
        {d?.batches.length ? (
          <div className="mt-4 overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="text-left text-[13px] text-muted-foreground"><tr><th className="py-1.5 pr-3 font-normal">#</th><th className="pr-3 font-normal">Kind</th><th className="pr-3 font-normal">Contents</th><th className="pr-3 font-normal">Sent by</th><th className="font-normal">Received</th></tr></thead>
              <tbody>
                {d.batches.map((b) => (
                  <tr key={b.seq} className="border-t">
                    <td className="py-1.5 pr-3 tabular">{b.seq}</td>
                    <td className="pr-3"><Pill>{b.kind}</Pill></td>
                    <td className="pr-3 text-[13px]">{Object.entries(b.counts).map(([k, v]) => `${v.toLocaleString()} ${k}`).join(' · ')}</td>
                    <td className="pr-3">{b.actor}</td>
                    <td className="tabular text-[13px]">{bstDateTime(b.received_at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : null}
      </Panel>
      {d?.batches.length ? (
        <div className="grid gap-6 xl:grid-cols-2">
          <LiveVerdict id={id} />
          <Compare id={id} />
          <AiCrossCheck id={id} />
        </div>
      ) : null}
    </div>
  )
}

export function LiveDataPage() {
  const { api } = useSession()
  const list = useQuery({ queryKey: ['live', 'datasets'], queryFn: liveApi.datasets, enabled: api.mode === 'live' })
  const [selected, setSelected] = useState<string | null>(null)
  const current = selected ?? list.data?.[0]?.id ?? null

  if (api.mode !== 'live') {
    return (
      <>
        <PageHeader title="Live data" description="Real telemetry through the same analysis as the organiser data." />
        <EmptyState title="Requires the live backend">Uploaded data is stored and analysed by the Go API. Open the console against the live backend to use this page.</EmptyState>
      </>
    )
  }
  return (
    <>
      <PageHeader
        title="Live data"
        description="Bring real metrics, traces, logs and change events. They pass the same anti-corruption layer and the same evaluator as the organiser fixtures, and the result is checked against the predicted outcome."
      />
      <div className="space-y-6">
        <UploadPanel onDone={setSelected} />
        <Panel title="Datasets" description="Every upload, newest first. Also accepted from Postman, an exporter or tools/send_live.py.">
          {list.isLoading ? <LoadingRows rows={3} /> : null}
          {list.isError ? <ErrorState title={describeError(list.error).title} detail={describeError(list.error).detail} /> : null}
          {list.data && !list.data.length ? <p className="text-sm text-muted-foreground">No datasets yet. Upload files above.</p> : null}
          {list.data?.length ? (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead className="text-left text-[13px] text-muted-foreground"><tr><th className="py-1.5 pr-3 font-normal">Dataset</th><th className="pr-3 font-normal">Service</th><th className="pr-3 font-normal">Batches</th><th className="pr-3 font-normal">Created by</th><th className="font-normal">Created</th></tr></thead>
                <tbody>
                  {[...list.data].sort((a, b) => b.created_at.localeCompare(a.created_at)).map((d) => (
                    <tr key={d.id} className={cn('cursor-pointer border-t hover:bg-surface-raised', d.id === current && 'bg-brand-soft')} onClick={() => setSelected(d.id)}>
                      <td className="py-1.5 pr-3"><button type="button" className="font-mono text-xs text-primary hover:underline" onClick={() => setSelected(d.id)}>{d.id}</button>{d.title ? <span className="ml-2 text-xs text-muted-foreground">{d.title}</span> : null}</td>
                      <td className="pr-3">{d.service}</td>
                      <td className="pr-3 tabular">{d.version}</td>
                      <td className="pr-3">{d.created_by}</td>
                      <td className="tabular text-[13px]">{bstDateTime(d.created_at)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : null}
        </Panel>
        {current ? <DatasetDetail key={current} id={current} /> : null}
      </div>
    </>
  )
}
