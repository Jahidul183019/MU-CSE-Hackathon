import { useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { Play, Square, Timer } from 'lucide-react'
import { streamLab, type LabCell, type LabConfig, type LabEvent, type LabResult } from '@/api/lab'
import { describeError } from '@/api/errors'
import { Button } from '@/components/ui/button'
import { Pill } from '@/components/ops/badges'
import { EmptyState, ErrorState, PageHeader, Panel, Stat, StatStrip } from '@/components/ops/panel'
import { useSession } from '@/app/session'
import { cn } from '@/lib/utils'

const DEFAULTS: LabConfig = { incidents: 300, workers: 32, think_ms: 20, hot_incidents: 6, writers_per_hot: 16, duplicate_pct: 15, cancel_after_ms: 0 }

type Point = { t: number; inFlight: number; pool: number; committed: number }

interface Live {
  run?: string
  instance?: string
  config: LabConfig
  phase: string
  cells: (LabCell | undefined)[]
  dupOf: Set<number>
  points: Point[]
  last?: LabEvent
  result?: LabResult
}

interface HistoryRow { at: string; config: LabConfig; result: LabResult; instance?: string }

const fmt = (n: number, d = 0) => n.toLocaleString(undefined, { maximumFractionDigits: d, minimumFractionDigits: d })

function Choice<T extends number>({ label, value, options, onChange, render, disabled }: {
  label: string; value: T; options: T[]; onChange: (v: T) => void; render?: (v: T) => string; disabled?: boolean
}) {
  return (
    <label className="flex min-w-0 flex-col gap-1 text-[13px]">
      <span className="text-muted-foreground">{label}</span>
      <select disabled={disabled} value={value} onChange={(e) => onChange(Number(e.target.value) as T)}
        className="h-8 rounded-md border bg-card px-2 text-[13px] disabled:opacity-60">
        {options.map((o) => <option key={o} value={o}>{render ? render(o) : o}</option>)}
      </select>
    </label>
  )
}

/** One small line chart: a measure over run time, with its limit as a dashed line. Hover shows the value. */
function Spark({ title, points, value, limit, limitLabel, unit }: {
  title: string; points: Point[]; value: (p: Point) => number; limit?: number; limitLabel?: string; unit: string
}) {
  const [hover, setHover] = useState<number | null>(null)
  const W = 520, H = 120, P = 6
  const tMax = Math.max(1, ...points.map((p) => p.t))
  const yMax = Math.max(1, limit ?? 0, ...points.map(value))
  const x = (t: number) => P + (t / tMax) * (W - 2 * P)
  const y = (v: number) => H - P - (v / yMax) * (H - 2 * P)
  const path = points.map((p, i) => `${i ? 'L' : 'M'}${x(p.t).toFixed(1)},${y(value(p)).toFixed(1)}`).join(' ')
  const hp = hover !== null ? points[hover] : undefined
  return (
    <figure className="min-w-0">
      <figcaption className="flex items-baseline justify-between gap-2 text-[13px]">
        <span className="font-medium">{title}</span>
        <span className="tabular text-muted-foreground">{hp ? `${fmt(value(hp))} ${unit} at ${fmt(hp.t)} ms` : points.length ? `peak ${fmt(Math.max(...points.map(value)))} ${unit}` : ''}</span>
      </figcaption>
      <svg viewBox={`0 0 ${W} ${H}`} className="mt-1 h-28 w-full rounded-md border bg-surface-raised" role="img"
        aria-label={`${title} over the run; ${limitLabel ?? ''}`}
        onMouseLeave={() => setHover(null)}
        onMouseMove={(e) => {
          if (!points.length) return
          const r = e.currentTarget.getBoundingClientRect()
          const t = ((e.clientX - r.left) / r.width) * tMax
          let best = 0
          points.forEach((p, i) => { if (Math.abs(p.t - t) < Math.abs(points[best].t - t)) best = i })
          setHover(best)
        }}>
        {limit ? (
          <>
            <line x1={P} x2={W - P} y1={y(limit)} y2={y(limit)} className="stroke-muted-foreground" strokeDasharray="4 4" strokeWidth={1} />
            <text x={W - P - 4} y={y(limit) - 4} textAnchor="end" className="fill-muted-foreground text-[11px]">{limitLabel}</text>
          </>
        ) : null}
        <path d={path} fill="none" className="stroke-brand" strokeWidth={2} strokeLinejoin="round" />
        {hp ? (
          <>
            <line x1={x(hp.t)} x2={x(hp.t)} y1={P} y2={H - P} className="stroke-border" strokeWidth={1} />
            <circle cx={x(hp.t)} cy={y(value(hp))} r={4} className="fill-brand stroke-card" strokeWidth={2} />
          </>
        ) : null}
      </svg>
    </figure>
  )
}

function Grid({ live, running }: { live: Live; running: boolean }) {
  const hotUntil = live.phase === 'contend' || live.phase === 'verify' || live.result ? (live.result?.hot?.length ?? live.config.hot_incidents) : 0
  // The runner contends on the lowest-numbered committed jobs; the result names them exactly.
  const hotIds = new Set(live.result?.hot?.map((h) => h.id))
  if (!hotIds.size && hotUntil) {
    for (const c of live.cells) {
      if (hotIds.size >= hotUntil) break
      if (c?.state === 'committed' && c.id) hotIds.add(c.id)
    }
  }
  return (
    <div className="grid gap-[3px]" style={{ gridTemplateColumns: `repeat(${live.config.incidents > 300 ? 25 : 20}, minmax(0, 1fr))` }}>
      {live.cells.map((c, i) => {
        const hot = c?.state === 'committed' && hotIds.has(c.id ?? '')
        const tip = c ? `${c.id ?? `job ${i + 1}`} · ${c.state}${c.sev ? ` · ${c.sev}` : ''}${c.svc ? ` · ${c.svc}` : ''} · worker ${c.w} · ${c.ms} ms${live.dupOf.has(i) ? ' · a duplicate submission was answered with this incident' : ''}${c.err ? ` · ${c.err}` : ''}`
          : running ? `job ${i + 1}: waiting for a free worker` : `job ${i + 1}: not started`
        const cls = cn('aspect-square rounded-[3px] transition-colors duration-300',
          !c && 'bg-muted',
          !c && !running && live.result?.cancelled && 'border border-dashed border-muted-foreground/40 bg-transparent',
          c?.state === 'committed' && 'bg-brand',
          c?.state === 'failed' && 'bg-critical',
          c?.state === 'cancelled' && 'border border-dashed border-muted-foreground/40',
          live.dupOf.has(i) && 'ring-2 ring-info ring-offset-1 ring-offset-card',
          hot && 'bg-warning',
          hot && running && live.phase === 'contend' && 'animate-pulse')
        return c?.id ? <Link key={i} to={`/incidents/${c.id}`} title={tip} aria-label={tip} className={cls} /> : <div key={i} title={tip} className={cls} />
      })}
    </div>
  )
}

function Legend({ children, className }: { children: ReactNode; className: string }) {
  return <span className="inline-flex items-center gap-1.5"><span className={cn('size-3 rounded-[3px]', className)} />{children}</span>
}

const SNIPPETS: { title: string; body: string; code: string }[] = [
  {
    title: 'Bounded worker pool',
    body: 'W goroutines range over one unbuffered channel. The producer blocks until a worker is free, so at most W incidents are in flight; WaitGroup waits for every worker to exit.',
    code: `jobs := make(chan job) // unbuffered: back-pressure
for w := 1; w <= cfg.Workers; w++ {
    wg.Add(1)
    go func(w int) { defer wg.Done()
        for j := range jobs { r.declare(ctx, w, j) } }(w)
}
for _, j := range all { select {
    case jobs <- j:
    case <-ctx.Done(): break produce } }
close(jobs); wg.Wait()`,
  },
  {
    title: 'First submission wins',
    body: 'A job submitted twice at the same moment claims its key in the Idempotency-Key table (UNIQUE in Postgres, shared by both API instances). One declares; the other waits for and returns its result.',
    code: `owner, _ := claims.Claim(ctx, j.key) // INSERT .. UNIQUE
if !owner {
    id, _ := claims.Await(ctx, j.key) // owner's incident
    return id                          // nothing written twice
}
inc, _ := incidents.Declare(ctx, cmd)
claims.Finish(ctx, j.key, inc.ID)`,
  },
  {
    title: 'Starting gun + optimistic retry',
    body: 'All writers block on one channel and start together when it is closed. Each sends expected_version; the row lock serializes them and a stale version is refused, so the writer re-reads and retries with jittered back-off.',
    code: `gun := make(chan struct{})
go func() { <-gun
  for attempt := 1; ; attempt++ {
    v := get(id).Version
    _, err := ChangeSeverity(id, next, &v) // FOR UPDATE + version
    if err == nil { return }
    if code(err) == CONCURRENT_UPDATE { sleep(backoff(attempt)); continue }
  } }()
close(gun) // every writer starts now`,
  },
  {
    title: 'Context and one writer',
    body: 'A context bounds the run (budget or cancel-after). One reporter goroutine samples atomics every 100 ms, and every event leaves through one channel, so the HTTP stream has a single writer.',
    code: `ctx, cancel := context.WithTimeout(ctx, budget)
defer cancel()
var inFlight atomic.Int64 // workers: Add(1) .. Add(-1)
go func() { for { select {
    case <-tick.C:  out <- snapshot()
    case <-stop:    return } } }()
for ev := range out { enc.Encode(ev); flush() }`,
  },
]

export function ConcurrencyLabPage() {
  const { api, actor } = useSession()
  const [cfg, setCfg] = useState<LabConfig>(DEFAULTS)
  const [live, setLive] = useState<Live | null>(null)
  const [running, setRunning] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [history, setHistory] = useState<HistoryRow[]>([])
  const abort = useRef<AbortController | null>(null)
  const set = <K extends keyof LabConfig>(k: K) => (v: LabConfig[K]) => setCfg((c) => ({ ...c, [k]: v }))

  async function start(override?: Partial<LabConfig>) {
    const run = { ...cfg, ...override }
    setError(null)
    setRunning(true)
    setLive({ config: run, phase: 'starting', cells: Array.from({ length: run.incidents }), dupOf: new Set(), points: [] })
    abort.current = new AbortController()
    let instance: string | undefined
    try {
      await streamLab(run, actor, (e) => {
        if (e.type === 'start') instance = e.instance
        setLive((cur) => {
          if (!cur) return cur
          const next: Live = { ...cur }
          if (e.type === 'start') { next.run = e.run; next.instance = e.instance; next.phase = 'declare' }
          if (e.type === 'phase' && e.phase) next.phase = e.phase
          if (e.type === 'tick') {
            next.phase = e.phase ?? next.phase
            next.last = e
            next.points = [...cur.points, { t: e.t_ms, inFlight: e.in_flight, pool: e.pool.acquired, committed: e.committed }]
            if (e.cells?.length) {
              next.cells = [...cur.cells]
              next.dupOf = new Set(cur.dupOf)
              for (const c of e.cells) {
                if (c.state === 'duplicate') next.dupOf.add(c.i)
                else next.cells[c.i] = c
              }
            }
          }
          if (e.type === 'result' && e.result) {
            next.result = e.result
            next.phase = 'done'
          }
          return next
        })
        if (e.type === 'result' && e.result) {
          const result = e.result
          setHistory((h) => [{ at: new Date().toLocaleTimeString(), config: run, result, instance }, ...h].slice(0, 12))
        }
      }, abort.current.signal)
    } catch (err) {
      if (!(err instanceof DOMException && err.name === 'AbortError')) setError(err)
    } finally {
      setRunning(false)
    }
  }

  if (api.mode !== 'live') {
    return (
      <>
        <PageHeader title="Concurrency lab" description="Go concurrency control, measured on the real incident core and Postgres." />
        <EmptyState title="Requires the live backend">The lab runs goroutines inside the Go API against Postgres. Open the console against the live backend to use it.</EmptyState>
      </>
    )
  }

  const last = live?.last
  const res = live?.result
  const tSec = Math.max(0.001, (last?.t_ms ?? 0) / 1000)
  const committed = res?.committed ?? last?.committed ?? 0
  const throughput = res ? res.throughput_per_s : live?.phase === 'declare' ? committed / tSec : undefined
  const passed = res?.checks.filter((c) => c.ok).length ?? 0
  const baseline = (r: HistoryRow) => history.find((h) => h.config.workers === 1 && h.config.incidents === r.config.incidents && h.config.think_ms === r.config.think_ms)

  return (
    <>
      <PageHeader
        title="Concurrency lab"
        description="Hundreds of synthetic incidents through the real incident core and Postgres: a bounded goroutine pool declares them, duplicate submissions race, and many writers fight over the same rows. Every claim is checked against the database afterwards."
        actions={live?.instance ? <Pill tone="info" dot>Running on {live.instance}</Pill> : undefined}
      />

      <div className="space-y-6">
        <Panel
          title="Run"
          description="Synthetic incidents carry the label drill and are hidden from the incident list; each links to its full record."
          actions={
            <div className="flex flex-wrap items-center gap-2">
              {running ? (
                <Button size="sm" variant="outline" onClick={() => abort.current?.abort()}><Square /> Stop run</Button>
              ) : (
                <>
                  <Button size="sm" variant="outline" onClick={() => start({ workers: 1, hot_incidents: 0, duplicate_pct: 0 })}
                    title="The same incidents with one worker, to measure the speed-up"><Timer /> Sequential baseline</Button>
                  <Button size="sm" onClick={() => start()}><Play /> Start run</Button>
                </>
              )}
            </div>
          }
        >
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-7">
            <Choice label="Incidents" value={cfg.incidents} options={[100, 300, 500]} onChange={set('incidents')} disabled={running} />
            <Choice label="Worker goroutines" value={cfg.workers} options={[1, 4, 8, 16, 32, 64]} onChange={set('workers')} disabled={running} />
            <Choice label="Analysis per incident" value={cfg.think_ms} options={[0, 10, 20, 40]} onChange={set('think_ms')} render={(v) => `${v} ms`} disabled={running} />
            <Choice label="Duplicate submissions" value={cfg.duplicate_pct} options={[0, 15, 30]} onChange={set('duplicate_pct')} render={(v) => `${v}%`} disabled={running} />
            <Choice label="Hot incidents" value={cfg.hot_incidents} options={[0, 3, 6, 12]} onChange={set('hot_incidents')} disabled={running} />
            <Choice label="Writers per hot incident" value={cfg.writers_per_hot} options={[8, 16, 32]} onChange={set('writers_per_hot')} disabled={running} />
            <Choice label="Cancel the run after" value={cfg.cancel_after_ms} options={[0, 250, 500, 1000]} onChange={set('cancel_after_ms')} render={(v) => (v ? `${v} ms` : 'never')} disabled={running} />
          </div>
          <p className="mt-3 text-xs text-muted-foreground">
            “Analysis per incident” is a sleep standing in for detector work before the write, so the benefit of parallel workers is visible. Writes are real Postgres transactions.
          </p>
        </Panel>

        {error ? <ErrorState title={describeError(error).title} detail={describeError(error).detail} /> : null}

        {live ? (
          <>
            <StatStrip className="grid-cols-2 md:grid-cols-3 xl:grid-cols-6">
              <Stat label="Incidents committed" value={`${fmt(committed)} / ${fmt(live.config.incidents)}`} tone={res && !res.cancelled && committed === live.config.incidents ? 'good' : 'default'}
                sub={res ? `${fmt(res.declare_ms)} ms with ${res.config.workers} worker${res.config.workers > 1 ? 's' : ''}` : live.phase} />
              <Stat label="Goroutines busy" value={fmt(last?.in_flight ?? 0)} sub={`peak ${fmt(res?.peak_in_flight ?? last?.peak_in_flight ?? 0)} of ${live.config.workers} workers`} />
              <Stat label="Throughput" value={throughput !== undefined ? `${fmt(throughput)}/s` : '--'} sub={res ? `p50 ${fmt(res.latency_p50_ms, 1)} ms · p99 ${fmt(res.latency_p99_ms, 1)} ms` : 'incidents per second'} />
              <Stat label="Postgres connections" value={`${last?.pool.acquired ?? 0} / ${last?.pool.max ?? '--'}`}
                tone={(last?.pool.acquired ?? 0) >= (last?.pool.max ?? 99) ? 'warning' : 'default'} sub={res ? `${fmt(res.pool_waits)} waits for a free connection` : 'the real bound on parallel writes'} />
              <Stat label="Duplicates suppressed" value={fmt(last?.duplicates ?? 0)} sub="same job submitted twice at once" />
              <Stat label="Version conflicts retried" value={fmt(last?.conflicts ?? 0)} tone={last?.conflicts ? 'warning' : 'default'}
                sub={res?.hot?.length ? `${res.hot.reduce((a, h) => a + h.writers, 0)} writers, none lost` : 'writers racing on hot rows'} />
            </StatStrip>

            <div className="grid gap-6 xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
              <Panel
                title="Incidents as they commit"
                description="One square per job, filled by the worker goroutine that committed it. Hover for the incident, worker and time; click to open it."
                actions={res ? (passed === res.checks.length ? <Pill tone="good" dot>{passed}/{res.checks.length} verified</Pill> : <Pill tone="critical" dot>{passed}/{res.checks.length} verified</Pill>)
                  : <Pill tone="info" dot>{live.phase === 'contend' ? 'Writers racing' : live.phase === 'verify' ? 'Verifying in Postgres' : 'Declaring'}</Pill>}
              >
                <Grid live={live} running={running} />
                <div className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
                  <Legend className="bg-muted">Waiting for a worker</Legend>
                  <Legend className="bg-brand">Committed</Legend>
                  <Legend className="bg-brand ring-2 ring-info ring-offset-1 ring-offset-card">Also submitted twice</Legend>
                  <Legend className="bg-warning">Hot: writers raced on it</Legend>
                  <Legend className="bg-critical">Failed</Legend>
                  <Legend className="border border-dashed border-muted-foreground/40">Not started (cancelled)</Legend>
                </div>
              </Panel>
              <Panel title="Over the run" description="Sampled every 100 ms inside the API.">
                <div className="space-y-4">
                  <Spark title="Goroutines busy: workers, then racing writers" unit="busy" points={live.points} value={(p) => p.inFlight}
                    limit={live.config.workers} limitLabel={`${live.config.workers} workers (declare phase)`} />
                  <Spark title="Postgres connections in use" unit="conns" points={live.points} value={(p) => p.pool}
                    limit={last?.pool.max} limitLabel={`pool max ${last?.pool.max ?? ''}`} />
                  <Spark title="Incidents committed" unit="incidents" points={live.points} value={(p) => p.committed} limit={live.config.incidents} limitLabel={`${live.config.incidents} jobs`} />
                </div>
              </Panel>
            </div>

            {res ? (
              <div className="grid gap-6 xl:grid-cols-2">
                <Panel title="Verified against Postgres" description="Re-read from the store after the run, not taken from the goroutines' own counters.">
                  <ul className="space-y-3">
                    {res.checks.map((c) => (
                      <li key={c.name} className="flex items-start gap-3">
                        {c.ok ? <Pill tone="good">PASS</Pill> : <Pill tone="critical">FAIL</Pill>}
                        <div className="min-w-0 text-sm">
                          <p className="font-medium">{c.name}</p>
                          <p className="text-[13px] text-muted-foreground">{c.observed}</p>
                        </div>
                      </li>
                    ))}
                  </ul>
                </Panel>
                <Panel title="Contention on hot incidents" description="Writers per incident released together; each needs the current version to write.">
                  {res.hot?.length ? (
                    <div className="overflow-x-auto">
                      <table className="w-full text-sm">
                        <thead className="text-left text-[13px] text-muted-foreground">
                          <tr><th className="py-1.5 pr-3 font-normal">Incident</th><th className="pr-3 font-normal">Writers</th><th className="pr-3 font-normal">Conflicts retried</th><th className="pr-3 font-normal">Most attempts</th><th className="pr-3 font-normal">Versions written</th><th className="font-normal">Result</th></tr>
                        </thead>
                        <tbody>
                          {res.hot.map((h) => (
                            <tr key={h.id} className="border-t">
                              <td className="py-1.5 pr-3 whitespace-nowrap"><Link className="font-mono text-xs text-primary hover:underline" to={`/incidents/${h.id}`}>{h.id}</Link></td>
                              <td className="pr-3 tabular">{h.succeeded}/{h.writers}</td>
                              <td className="pr-3 tabular">{h.conflicts}</td>
                              <td className="pr-3 tabular">{h.max_attempts}</td>
                              <td className="pr-3 font-mono text-xs">{h.versions?.length ? `v${h.versions[0]} … v${h.versions[h.versions.length - 1]}` : '--'} · final v{h.final_version}</td>
                              <td>{h.serialized ? <Pill tone="good">No lost update</Pill> : <Pill tone="critical">Lost update</Pill>}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  ) : <p className="text-sm text-muted-foreground">{res.cancelled ? 'The run was cancelled before the contention phase.' : 'No hot incidents in this run.'}</p>}
                </Panel>
              </div>
            ) : null}
          </>
        ) : (
          <EmptyState title="Start a run">Try 300 incidents with 32 workers, then the sequential baseline, and compare the time.</EmptyState>
        )}

        {history.length ? (
          <Panel title="Runs in this session" description="Speed-up is against a sequential baseline with the same incidents and analysis time.">
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead className="text-left text-[13px] text-muted-foreground">
                  <tr>{['Time', 'Instance', 'Incidents', 'Workers', 'Analysis', 'Duplicates', 'Hot × writers', 'Declare time', 'Throughput', 'Speed-up', 'Pool waits', 'Checks'].map((h) => <th key={h} className="py-1.5 pr-3 font-normal whitespace-nowrap">{h}</th>)}</tr>
                </thead>
                <tbody>
                  {history.map((h, i) => {
                    const b = baseline(h)
                    const up = b && h.config.workers > 1 && h.result.declare_ms > 0 ? b.result.declare_ms / h.result.declare_ms : undefined
                    const ok = h.result.checks.filter((c) => c.ok).length
                    return (
                      <tr key={i} className="border-t tabular">
                        <td className="py-1.5 pr-3 whitespace-nowrap">{h.at}</td>
                        <td className="pr-3">{h.instance ?? '--'}</td>
                        <td className="pr-3">{h.result.committed}/{h.config.incidents}{h.result.cancelled ? ' (cancelled)' : ''}</td>
                        <td className="pr-3">{h.config.workers}</td>
                        <td className="pr-3">{h.config.think_ms} ms</td>
                        <td className="pr-3">{h.result.duplicates}</td>
                        <td className="pr-3">{h.result.hot?.length ? `${h.result.hot.length} × ${h.config.writers_per_hot}` : '--'}</td>
                        <td className="pr-3">{fmt(h.result.declare_ms)} ms</td>
                        <td className="pr-3">{fmt(h.result.throughput_per_s)}/s</td>
                        <td className="pr-3 font-medium">{up ? `${fmt(up, 1)}×` : h.config.workers === 1 ? 'baseline' : '--'}</td>
                        <td className="pr-3">{fmt(h.result.pool_waits)}</td>
                        <td>{ok === h.result.checks.length ? <Pill tone="good">{ok}/{ok}</Pill> : <Pill tone="critical">{ok}/{h.result.checks.length}</Pill>}</td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          </Panel>
        ) : null}

        <Panel title="How the Go code does it" description="Standard library only: backend/internal/core/conclab/conclab.go, streamed by backend/internal/http/routes_lab.go.">
          <div className="grid gap-4 lg:grid-cols-2">
            {SNIPPETS.map((s) => (
              <div key={s.title} className="min-w-0 rounded-lg border p-4">
                <h3 className="text-sm font-medium">{s.title}</h3>
                <p className="mt-1 text-[13px] leading-relaxed text-muted-foreground">{s.body}</p>
                <pre className="mt-3 overflow-x-auto rounded-md border bg-surface-raised p-3 font-mono text-[12px] leading-relaxed">{s.code}</pre>
              </div>
            ))}
          </div>
        </Panel>
      </div>
    </>
  )
}
