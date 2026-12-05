import { useState, type ReactNode } from 'react'
import { Link, useLocation, useParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeft, ArrowRight, GitPullRequest, Radio, Search, Siren } from 'lucide-react'
import { advancedApi, burn, CASE_INTENT, pct, REVERT_FAIL_STEPS, VERDICT_LABEL, VERDICT_TONE, type AdvancedScenario, type Analysis, type SliEval } from '@/api/advanced'
import { describeError } from '@/api/errors'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Pill } from '@/components/ops/badges'
import { EmptyState, ErrorState, KeyValue, LoadingRows, PageHeader, Panel, Stat } from '@/components/ops/panel'
import { useOpsMutation } from '@/app/queries'
import { useSession } from '@/app/session'
import { bstDateTime } from '@/lib/format'
import { cn } from '@/lib/utils'

const isVariant = (id: string) => id.startsWith('variant:')
const shortId = (id: string) => id.replace(/^variant:/, '')
const human = (s: string) => s.replaceAll('_', ' ')

function NeedsBackend() {
  return (
    <EmptyState title="Requires the live backend">
      Part II evaluates 72 hours of OTLP counters on the Go backend. Open the console against the platform API to use it.
    </EmptyState>
  )
}

function VerdictPill({ verdict }: { verdict: AdvancedScenario['verdict'] }) {
  return <Pill tone={VERDICT_TONE[verdict] ?? 'neutral'}>{VERDICT_LABEL[verdict] ?? human(verdict)}</Pill>
}

function SeverityPill({ severity }: { severity: string }) {
  const tone = severity === 'SEV-1' ? 'critical' : severity === 'SEV-2' ? 'serious' : severity === 'SEV-3' ? 'warning' : 'neutral'
  return <Pill tone={tone}>{severity}</Pill>
}

// ---------- List ----------

const SCOPES = [
  { id: 'all', label: 'All results' },
  { id: 'cases', label: 'Scenarios' },
  { id: 'variants', label: 'Variants' },
] as const

function CaseList({ rows }: { rows: AdvancedScenario[] }) {
  return (
    <ul className="divide-y">
      {rows.map((scenario) => {
        const variant = isVariant(scenario.id)
        const name = variant ? shortId(scenario.id).replaceAll('-', ' ') : scenario.title
        const longId = !variant && scenario.id.length > 3
        return (
          <li key={scenario.id}>
            <Link
              to={`/advanced/${encodeURIComponent(scenario.id)}`}
              className="group grid grid-cols-[auto_minmax(0,1fr)_auto] items-start gap-x-3 gap-y-2 px-4 py-3.5 transition-colors hover:bg-accent/40 focus-visible:outline-offset-[-2px] sm:px-5 xl:grid-cols-[auto_minmax(12rem,1fr)_minmax(0,1.25fr)_12rem_auto]"
            >
              <span className="flex size-8 items-center justify-center rounded-lg border bg-surface-raised font-mono text-xs font-medium" aria-hidden>
                {variant ? <Search className="size-3.5" /> : longId ? <Radio className="size-3.5" /> : scenario.id}
              </span>
              <span className="min-w-0">
                <span className="block text-sm font-semibold group-hover:underline">{name}</span>
                {longId ? <span className="mt-0.5 block truncate font-mono text-xs text-muted-foreground" title={scenario.id}>{scenario.id}</span> : null}
                {CASE_INTENT[scenario.id] ? <span className="mt-0.5 block text-xs leading-relaxed text-muted-foreground">{CASE_INTENT[scenario.id]}</span> : null}
              </span>
              <span className="col-start-2 row-start-2 line-clamp-3 min-w-0 text-[13px] leading-relaxed break-words text-muted-foreground xl:col-start-3 xl:row-start-1">{scenario.headline}</span>
              <span className="col-start-2 row-start-3 flex flex-wrap items-center gap-1.5 xl:col-start-4 xl:row-start-1 xl:justify-end">
                <VerdictPill verdict={scenario.verdict} />
                <SeverityPill severity={scenario.severity} />
              </span>
              <ArrowRight className="col-start-3 row-start-1 mt-2 size-4 text-muted-foreground motion-safe:transition-transform motion-safe:group-hover:translate-x-0.5 xl:col-start-5" aria-hidden />
            </Link>
          </li>
        )
      })}
    </ul>
  )
}

export function AdvancedListPage() {
  const { api } = useSession()
  const [scope, setScope] = useState<(typeof SCOPES)[number]['id']>('all')
  const [search, setSearch] = useState('')
  const q = useQuery({ queryKey: ['advanced'], queryFn: advancedApi.list, enabled: api.mode === 'live', staleTime: 60_000 })
  const term = search.trim().toLowerCase()
  const rows = q.data?.filter((scenario) =>
    (!term || [scenario.id, scenario.title, scenario.headline, scenario.mechanism, VERDICT_LABEL[scenario.verdict]]
      .some((value) => value?.toLowerCase().includes(term))),
  ) ?? []
  const cases = rows.filter((scenario) => !isVariant(scenario.id))
  const variants = rows.filter((scenario) => isVariant(scenario.id))
  const count = scope === 'all' ? rows.length : scope === 'cases' ? cases.length : variants.length
  return (
    <>
      <PageHeader
        title="Advanced analysis"
        description="Replay 72 hours of telemetry across scenarios I–Q to investigate burn, trace gaps, and changes."
      />
      {api.mode !== 'live' ? <NeedsBackend /> : null}
      {q.isError ? <ErrorState title={describeError(q.error).title} detail={describeError(q.error).detail} /> : null}
      {q.isLoading ? <LoadingRows rows={8} /> : null}
      {q.data ? (
        <div className="space-y-5">
          <div className="grid gap-3 rounded-xl border bg-card p-3 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center">
            <label className="relative block sm:max-w-sm">
              <span className="sr-only">Search advanced scenarios</span>
              <Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted-foreground" aria-hidden />
              <Input type="search" className="h-9 pl-9" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="Search scenarios" />
            </label>
            <div role="group" aria-label="Filter by scenario type" className="flex flex-wrap gap-1">
              {SCOPES.map(({ id, label }) => (
                <Button key={id} size="sm" variant={scope === id ? 'secondary' : 'ghost'} aria-pressed={scope === id} onClick={() => setScope(id)}>{label}</Button>
              ))}
            </div>
          </div>
          <p role="status" className="text-xs text-muted-foreground">{count} {count === 1 ? 'result' : 'results'}</p>
          {scope !== 'variants' && cases.length ? <Panel title="Scenarios" bodyClassName="p-0"><CaseList rows={cases} /></Panel> : null}
          {scope !== 'cases' && variants.length ? <Panel title="Variants" bodyClassName="p-0"><CaseList rows={variants} /></Panel> : null}
          {!count ? <EmptyState title={q.data.length ? 'No matching cases' : 'No advanced scenarios loaded'} action={q.data.length ? (
            <Button variant="outline" onClick={() => { setSearch(''); setScope('all') }}>Clear filters</Button>
          ) : undefined}>{q.data.length ? 'Try another search or include both scenarios and variants.' : 'Check that the backend has the Part II fixture bundle.'}</EmptyState> : null}
        </div>
      ) : null}
    </>
  )
}

// ---------- Detail ----------

function SliTable({ sli }: { sli: SliEval }) {
  const rows = [...sli.tiers, ...(sli.fast_burn ? [sli.fast_burn] : [])]
  return (
    <div role="region" tabIndex={0} aria-label={`${sli.name} burn tiers`} className="overflow-x-auto">
      <table className="w-full min-w-[560px] text-sm">
        <thead>
          <tr className="border-b bg-surface-raised text-left text-xs text-muted-foreground">
            <th className="py-2 pr-3 pl-1 font-medium">Tier</th>
            <th className="py-2 pr-3 text-right font-medium">Threshold</th>
            <th className="py-2 pr-3 text-right font-medium">Long window</th>
            <th className="py-2 pr-3 text-right font-medium">Short window</th>
            <th className="py-2 text-right font-medium">Decision</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((t) => (
            <tr key={t.tier} className="border-b last:border-0">
              <td className="py-2.5 pr-3 pl-1">{t.tier === 0 ? 'Fast burn' : `Tier ${t.tier}`}</td>
              <td className="py-2.5 pr-3 text-right font-mono tabular">{burn(t.factor)}</td>
              {[t.long, t.short].map((w) => (
                <td key={w.window} className={cn('py-2.5 pr-3 text-right font-mono tabular', w.burn >= t.factor ? 'text-critical' : 'text-muted-foreground')}>
                  {w.window} <span className="text-foreground">{burn(w.burn)}</span>
                  {w.no_data_minutes ? <span className="ml-1 text-warning" title="Minutes without data in this window">({w.no_data_minutes}m no data)</span> : null}
                </td>
              ))}
              <td className="py-2.5 text-right">
                {t.fires ? <Pill tone={t.action === 'ticket' ? 'warning' : 'critical'}>{t.action === 'ticket' ? 'Ticket' : 'Page'}: both windows</Pill> : <Pill>Quiet</Pill>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function ObservePanel({ a }: { a: Analysis }) {
  const o = a.observation
  const avail = o.availability
  const lat = o.latency
  return (
    <Panel id="observe" className="scroll-mt-24" title="Service-level indicators" description={`${o.window.points.toLocaleString()} one-minute points, ${bstDateTime(o.window.start)} to ${bstDateTime(o.window.end)}`}>
      <div className="grid gap-4 sm:grid-cols-4">
        <Stat label="Availability" value={avail.pages ? 'Pages' : avail.tickets ? 'Ticket' : 'Quiet'} tone={avail.pages ? 'critical' : avail.tickets ? 'warning' : 'good'} sub={`objective ${pct(avail.objective, 1)}`} />
        <Stat label="Latency" value={lat.pages ? 'Pages' : lat.tickets ? 'Ticket' : 'Quiet'} tone={lat.pages ? 'critical' : lat.tickets ? 'warning' : 'good'} sub={`objective ${pct(lat.objective, 0)}`} />
        <Stat label="Onset" value={o.onset ? bstDateTime(o.onset).replace(' BST', '') : '--'} sub={o.traffic_at_onset_vs_median ? `traffic ${o.traffic_at_onset_vs_median.toFixed(2)}x the median` : undefined} />
        <Stat label="Occurrences vs timeslices" value={o.methods ? `${pct(o.methods.occurrences_sli, 1)} / ${pct(o.methods.timeslices_sli, 0)}` : '--'} sub={o.methods ? `${o.methods.good_minutes} of ${o.methods.minutes} good minutes` : undefined} />
      </div>
      <div className="mt-5 grid gap-5 xl:grid-cols-2">
        <div>
          <h3 className="mb-1 text-sm font-medium">Availability SLI</h3>
          <p className="mb-2 text-xs text-muted-foreground">{avail.definition}</p>
          <SliTable sli={avail} />
        </div>
        <div>
          <h3 className="mb-1 text-sm font-medium">Latency SLI</h3>
          <p className="mb-2 text-xs text-muted-foreground">{lat.definition}</p>
          <SliTable sli={lat} />
        </div>
      </div>
      <div className="mt-5 grid gap-3 md:grid-cols-2">
        {o.merchants?.map((m) => (
          <Signal key={m.merchant} tone={m.alert ? 'critical' : 'neutral'} title={`Merchant ${m.merchant}: ${pct(m.failure_rate, 0)} failing`}>{m.reason}</Signal>
        ))}
        {o.low_traffic?.map((r) => (
          <Signal key={r.route} tone="info" title={`Low-traffic guard · ${r.route}`}>{r.reason}</Signal>
        ))}
        {o.no_data?.map((g) => (
          <Signal key={g.from} tone="warning" title={`No data for ${g.minutes} min (${bstDateTime(g.from).replace(' BST', '')})`}>{g.alert}</Signal>
        ))}
        {o.counter_resets?.map((r) => (
          <Signal key={r.at + r.series_id} tone="neutral" title={`Counter reset handled · ${r.series_id}`}>
            {bstDateTime(r.at)} · <span className="font-mono text-xs">{r.labels}</span>
          </Signal>
        ))}
        {o.methods ? <Signal tone="neutral" title="Occurrences vs timeslices">{o.methods.note}</Signal> : null}
      </div>
    </Panel>
  )
}

function Signal({ tone, title, children }: { tone: 'critical' | 'warning' | 'info' | 'neutral'; title: string; children: ReactNode }) {
  return (
    <div className={cn('rounded-lg border px-3 py-2.5 text-sm', tone === 'critical' && 'border-critical/30 bg-critical-soft', tone === 'warning' && 'border-warning/30 bg-warning-soft', tone === 'info' && 'border-info/30 bg-info-soft')}>
      <p className="font-medium">{title}</p>
      <p className="mt-0.5 text-[13px] leading-relaxed text-muted-foreground">{children}</p>
    </div>
  )
}

function AttributePanel({ a }: { a: Analysis }) {
  return (
    <Panel id="evidence" className="scroll-mt-24" title="Evidence and attribution" description={a.decided_by ? `Decided by ${a.decided_by}` : undefined}>
      <div className="space-y-5 text-sm">
        {a.failure_classes?.length ? (
          <div>
            <h3 className="mb-2 font-medium">Failure classes (response_flags × reporter)</h3>
            <div role="region" tabIndex={0} aria-label="Failure classes table" className="overflow-x-auto">
              <table className="w-full min-w-[640px] text-sm">
                <thead>
                  <tr className="border-b bg-surface-raised text-left text-xs text-muted-foreground">
                    <th className="py-2 pr-3 pl-1 font-medium">Reporter</th>
                    <th className="py-2 pr-3 font-medium">Flags · code</th>
                    <th className="py-2 pr-3 font-medium">Path</th>
                    <th className="py-2 pr-3 text-right font-medium">Failures</th>
                    <th className="py-2 font-medium">Meaning</th>
                  </tr>
                </thead>
                <tbody>
                  {a.failure_classes.map((f) => (
                    <tr key={f.series_id} className="border-b align-top last:border-0">
                      <td className="py-2 pr-3 pl-1">{f.reporter}</td>
                      <td className="py-2 pr-3 font-mono text-xs">{f.response_flags || '-'} · {f.response_code}</td>
                      <td className="py-2 pr-3 text-xs">{f.caller} → {f.callee}</td>
                      <td className="py-2 pr-3 text-right font-mono tabular">{f.failures.toLocaleString()}</td>
                      <td className="py-2 text-[13px] text-muted-foreground">{f.meaning}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : null}

        <div className="grid gap-4 lg:grid-cols-2">
          {a.proxy_stats && Object.keys(a.proxy_stats).length ? (
            <div>
              <h3 className="mb-2 font-medium">Envoy proxy stats</h3>
              <ul className="space-y-1.5">
                {Object.entries(a.proxy_stats).map(([name, s]) => (
                  <li key={name} className="flex items-start justify-between gap-3">
                    <span className="min-w-0"><span className="block font-mono text-xs break-all">{name}</span><span className="text-xs text-muted-foreground">{s.meaning}</span></span>
                    <span className="font-mono tabular">{s.value == null ? 'missing' : s.value.toLocaleString()}</span>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
          {a.spans ? (
            <div>
              <h3 className="mb-2 font-medium">Traces</h3>
              <KeyValue items={[
                ['Spans', a.spans.total.toLocaleString()],
                ['Failing CLIENT spans', a.spans.client_failures.toLocaleString()],
                ['Orphan CLIENT spans', a.spans.orphan_client_span_ids?.length ? <span className="font-mono text-xs">{a.spans.orphan_client_span_ids.join(' · ')}</span> : 'None'],
              ]} />
              {a.spans.note ? <p className="mt-2 text-xs text-muted-foreground">{a.spans.note}</p> : null}
            </div>
          ) : null}
        </div>

        <div>
          <h3 className="mb-2 font-medium">Candidate changes, ranked by mechanism</h3>
          {a.candidates?.length ? (
            <ol className="space-y-2">
              {a.candidates.map((c, i) => (
                <li key={c.change_id} className={cn('rounded-lg border px-3 py-2.5', i === 0 && 'border-critical/30 bg-critical-soft/40')}>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-xs">{c.change_id}</span>
                    <Pill>{c.source}</Pill>
                    {c.mechanism_match ? <Pill tone="critical">mechanism match</Pill> : null}
                    {c.on_dependency_path ? <Pill tone="info">on the failing path</Pill> : null}
                    <span className="ml-auto text-xs text-muted-foreground">score {c.score}</span>
                  </div>
                  <p className="mt-1.5 font-mono text-xs break-all">{c.object} · {c.field}: <span className="text-muted-foreground">{c.from}</span> → <span className="font-semibold">{c.to}</span></p>
                  <p className="mt-1 text-xs text-muted-foreground">{c.authorship} · live {bstDateTime(c.live_at)}</p>
                  <ul className="mt-1.5 list-disc pl-5 text-[13px] text-muted-foreground">{c.reasons.map((r) => <li key={r}>{r}</li>)}</ul>
                </li>
              ))}
            </ol>
          ) : <p className="text-muted-foreground">No change is attributed. {a.verdict === 'insufficient_evidence' ? 'The evidence is not enough to name one; the platform says so instead of guessing.' : ''}</p>}
        </div>

        {a.ruled_out?.length ? (
          <details>
            <summary className="cursor-pointer font-medium">Ruled out ({a.ruled_out.length})</summary>
            <ul className="mt-2 space-y-1.5">
              {a.ruled_out.map((r) => (
                <li key={r.change_id} className="text-[13px]"><span className="font-mono text-xs">{r.change_id}</span> <Pill>{r.source}</Pill> <span className="text-muted-foreground">{r.object}: {r.reason}</span></li>
              ))}
            </ul>
          </details>
        ) : null}

        {a.sources_searched?.length ? (
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-muted-foreground">Sources searched</span>
            {a.sources_searched.map((s) => <Pill key={s.source} tone={s.relevant ? 'brand' : 'neutral'}>{s.source}: {s.relevant}/{s.events} relevant</Pill>)}
          </div>
        ) : null}

        {a.gaps?.length ? (
          <div>
            <h3 className="mb-1 font-medium">Gaps (reported, never guessed)</h3>
            <ul className="list-disc pl-5 text-[13px] text-muted-foreground">{a.gaps.map((g) => <li key={g}>{g}</li>)}</ul>
          </div>
        ) : null}
      </div>
    </Panel>
  )
}

function RevertPanel({ a, id, incidentId }: { a: Analysis; id: string; incidentId?: string }) {
  const { actor } = useSession()
  const [failAt, setFailAt] = useState('')
  const [approveMerge, setApproveMerge] = useState(false)
  const canPropose = actor.role === 'sre' || actor.role === 'platform'
  const merge = actor.role === 'platform' && approveMerge
  const steps = REVERT_FAIL_STEPS.filter((step) => merge || (step !== 'merge' && step !== 'sync'))
  const selectedFailure = steps.some((step) => step === failAt) ? failAt : ''
  const run = useOpsMutation(
    () => advancedApi.revertPr(id, { merge, fail_at: selectedFailure || undefined, incident_id: incidentId }, actor),
  )
  const res = run.data
  const error = run.isError ? describeError(run.error) : undefined
  const revertible = a.verdict === 'attributed' && !!a.candidates?.length
  return (
    <Panel
      id="remediation"
      className="scroll-mt-24"
      title="Git remediation simulation"
      description="Test a field-level revert, CI, and GitOps sync on the simulated Git host."
    >
      <div className="space-y-4 text-sm">
        <div className="flex flex-wrap items-end gap-3 rounded-lg border bg-surface-raised/50 p-3">
          <label className="grid min-w-0 flex-1 gap-1 text-xs font-medium sm:flex-none">
            Simulate a failure
            <select value={selectedFailure} onChange={(e) => { setFailAt(e.target.value); run.reset() }} disabled={!canPropose || run.isPending}
              className="min-h-9 min-w-0 rounded-md border bg-card px-2 text-sm">
              <option value="">No injected failure</option>
              {steps.map((step) => <option key={step} value={step}>Fail at {human(step)}</option>)}
            </select>
          </label>
          <Button className="min-h-9" onClick={() => run.mutate(undefined)} disabled={run.isPending || !canPropose}>
            <GitPullRequest aria-hidden /> {run.isPending ? 'Running simulation…' : merge ? 'Run approved merge' : 'Open simulated PR'}
          </Button>
          {actor.role === 'platform' ? (
            <label className="flex w-full items-center gap-2 text-sm">
              <input type="checkbox" checked={merge} disabled={run.isPending} onChange={(event) => { setApproveMerge(event.target.checked); run.reset() }} className="size-4 accent-primary" />
              Approve merge and GitOps sync after CI passes
            </label>
          ) : null}
        </div>
        {!canPropose ? <p className="text-muted-foreground">Switch to SRE or Platform Engineer to run the simulation.</p> : null}
        {!revertible && !res && !error ? (
          <p className="text-muted-foreground">{a.recommendation?.reason ?? 'The evidence did not identify a change that Git can revert.'}</p>
        ) : null}
        {error ? <ErrorState title={error.code ? `${error.code}: ${error.title}` : error.title} detail={error.detail} /> : null}
        {res ? (
          <>
            <div role="status" className="flex flex-wrap items-center gap-2">
              <Pill tone={res.saga.status === 'completed' ? 'good' : res.saga.status === 'compensated' ? 'warning' : 'neutral'}>Saga {human(res.saga.status)}</Pill>
              {res.state.number > 0 ? <Pill>PR #{res.state.number} · {res.state.state}</Pill> : null}
              {res.state.ci ? <Pill tone={res.state.ci === 'passed' ? 'good' : res.state.ci === 'failed' ? 'critical' : 'neutral'}>CI {res.state.ci}</Pill> : null}
              {!res.merge_allowed && res.state.state === 'open' ? <Pill tone="warning">Awaiting a human merge</Pill> : null}
              <span className="text-xs text-muted-foreground">{res.label}</span>
            </div>
            {res.saga.error ? <p className="break-words text-sm text-warning">{res.saga.error}</p> : null}
            <KeyValue items={[
              ['Title', res.pull_request.title],
              ['Branch', <span key="b" className="font-mono text-xs">{res.pull_request.branch} → {res.pull_request.base_ref}</span>],
              ['Field', <span key="f" className="font-mono text-xs">{res.pull_request.object} · {res.pull_request.field}: {res.pull_request.bad_value} → {res.pull_request.good_value}</span>],
            ]} />
            {res.pull_request.patch ? <pre className="max-h-48 overflow-auto rounded-md border bg-surface-raised p-3 font-mono text-xs leading-relaxed">{res.pull_request.patch}</pre> : null}
            <ol aria-label="Simulation steps" className="divide-y rounded-lg border px-3">
              {(res.saga.log ?? []).map((e, i) => (
                <li key={i} className="flex flex-wrap items-center gap-2 py-2 text-[13px]">
                  <Pill tone={e.status === 'ok' ? (e.phase === 'compensate' ? 'warning' : 'good') : e.status === 'failed' ? 'critical' : 'neutral'}>{e.phase === 'compensate' ? 'Compensation' : 'Step'} · {e.status}</Pill>
                  <span className="font-mono text-xs">{e.step}</span>
                  <span className="text-muted-foreground">{e.note}</span>
                </li>
              ))}
            </ol>
          </>
        ) : null}
      </div>
    </Panel>
  )
}

export function AdvancedDetailPage() {
  const { id = '' } = useParams()
  const { api, actor } = useSession()
  const location = useLocation()
  const q = useQuery({ queryKey: ['advanced', id], queryFn: () => advancedApi.get(id), enabled: api.mode === 'live' && !!id, staleTime: 60_000 })
  const inject = useOpsMutation(
    () => advancedApi.inject(id, actor),
    (r) => (r.incident ? `${r.incident.id} declared from ${shortId(id)}: ${r.severity}` : { warning: 'No incident declared', detail: r.reason }),
  )
  const canAct = actor.role === 'sre' || actor.role === 'platform'
  const a = q.data
  const linkedIncident = typeof location.state?.incidentId === 'string' ? location.state.incidentId : undefined
  const incidentId = inject.data?.incident?.id ?? linkedIncident
  return (
    <>
      <Link to="/advanced" className="mb-3 inline-flex items-center gap-1 text-[13px] text-muted-foreground hover:text-foreground"><ArrowLeft className="size-3.5" /> Advanced analysis</Link>
      <PageHeader
        eyebrow={isVariant(id) ? `Variant · ${shortId(id)}` : `Scenario ${id}`}
        title={a?.scenario.title ?? shortId(id)}
        description={CASE_INTENT[id] ?? (isVariant(id) ? shortId(id).replaceAll('-', ' ') : undefined)}
        actions={a ? (
          <>
            <VerdictPill verdict={a.verdict} />
            <SeverityPill severity={a.severity} />
            {!incidentId ? <Button onClick={() => inject.mutate(undefined)} disabled={inject.isPending || !canAct} title={canAct ? undefined : 'An SRE or platform engineer declares incidents'}><Siren /> {inject.isPending ? 'Declaring incident…' : 'Declare incident'}</Button> : null}
          </>
        ) : undefined}
      />
      {api.mode !== 'live' ? <NeedsBackend /> : null}
      {q.isError ? <ErrorState title={describeError(q.error).title} detail={describeError(q.error).detail} /> : null}
      {q.isLoading ? <LoadingRows rows={8} /> : null}
      {incidentId ? (
        <div role="status" className="mb-4 flex flex-wrap items-center gap-3 rounded-lg border border-good/25 bg-good-soft px-4 py-3 text-sm">
          <span>Evaluation linked to <span className="font-medium">{incidentId}</span>.</span>
          <Button asChild size="sm" variant="outline"><Link to={`/incidents/${encodeURIComponent(incidentId)}`}>Open incident <ArrowRight /></Link></Button>
        </div>
      ) : null}
      {inject.isError ? <div className="mb-4"><ErrorState title={describeError(inject.error).title} detail={describeError(inject.error).detail} /></div> : null}
      {inject.data && !inject.data.incident ? <p role="status" className="mb-4 rounded-lg border bg-card px-4 py-3 text-sm">{inject.data.reason ?? 'No incident declared.'}</p> : null}
      {a ? (
        <div className="space-y-5">
          <nav aria-label="Analysis sections" className="flex flex-wrap gap-1 rounded-xl border bg-card p-1.5">
            <Button asChild variant="ghost" size="sm"><a href="#verdict">Verdict</a></Button>
            <Button asChild variant="ghost" size="sm"><a href="#observe">Indicators</a></Button>
            <Button asChild variant="ghost" size="sm"><a href="#evidence">Evidence</a></Button>
            <Button asChild variant="ghost" size="sm"><a href="#remediation">Git simulation</a></Button>
          </nav>
          <Panel id="verdict" className="scroll-mt-24 border-t-2 border-t-primary" title="Verdict">
            <p className="text-[15px] leading-relaxed">{a.summary}</p>
            <KeyValue className="mt-3" items={[
              ...(a.discriminator ? [['Discriminator', a.discriminator] as [string, string]] : []),
              ['Mechanism', <span key="m" className="font-mono text-xs">{a.mechanism}{a.caller ? ` · ${a.caller} → ${a.callee}` : ''}</span>],
              ...(a.severity_reason ? [['Severity', `${a.severity}: ${a.severity_reason}`] as [string, string]] : []),
              ...(a.evidence_ids?.length ? [['Evidence', <span key="e" className="font-mono text-xs">{[...new Set(a.evidence_ids)].join(' · ')}</span>] as [string, ReactNode]] : []),
            ]} />
            {a.recommendation ? (
              <div className="mt-4 rounded-lg border border-warning/30 bg-warning-soft px-3 py-2.5 text-sm">
                <p className="font-medium">{a.recommendation.verdict} · needs {a.recommendation.required_autonomy}: {a.recommendation.action}</p>
                <p className="mt-0.5 text-[13px] text-muted-foreground">{a.recommendation.reason}</p>
              </div>
            ) : null}
          </Panel>
          <ObservePanel a={a} />
          <AttributePanel a={a} />
          <RevertPanel a={a} id={id} incidentId={incidentId} />
        </div>
      ) : null}
    </>
  )
}
