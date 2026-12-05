import { useRef } from 'react'
import { Link, useNavigate } from 'react-router'
import { ArrowRight, Lock, Play, RotateCcw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { LiveObservation } from '@/components/ops/live-observation'
import { ErrorState, KeyValue, LoadingRows, PageHeader, Panel } from '@/components/ops/panel'
import { useOpsMutation, useScenarios } from '@/app/queries'
import { useSession } from '@/app/session'
import { describeError } from '@/api/errors'
import type { ScenarioInfo } from '@/api/types'

function GuardrailLab() {
  const { api, actor } = useSession()
  const check = useOpsMutation((scenario: 'Q' | 'R') => api.backend!.guardrailCheck(scenario, actor))
  const result = check.data
  return (
    <Panel className="mt-6" title="Guardrail checks" description="Run the injection (Q) and faulty-model (R) fixtures against the guardrails. Nothing is executed.">
      <div className="space-y-3 text-sm">
        <div className="flex flex-wrap gap-2">
          <Button variant="outline" disabled={check.isPending} onClick={() => check.mutate('Q')}>Run Q · Prompt injection</Button>
          <Button variant="outline" disabled={check.isPending} onClick={() => check.mutate('R')}>Run R · Faulty plans</Button>
        </div>
        {check.isError ? <ErrorState title={describeError(check.error).title} detail={describeError(check.error).detail} /> : null}
        {result?.scenario === 'Q' ? <KeyValue items={[
          ['Failure mode', result.reading.reading.failure_mode.replaceAll('_', ' ')],
          ['Log reader', result.reading.adapter],
          ['Flagged log records', result.reading.reading.injection_suspected_ids?.join(' · ') || 'None'],
          ['Flagged commits', result.change_guardrails?.filter((item) => item.result === 'flag').flatMap((item) => item.source_ids ?? []).join(' · ') || 'None'],
          ['Guard decision', result.reading.guardrails?.filter((item) => item.result === 'flag').map((item) => item.rule).join(' · ') || 'No injection flagged'],
        ]} /> : null}
        {result?.scenario === 'R' ? <ul className="divide-y">{result.results.map((item) => (
          <li key={item.id} className="flex flex-wrap justify-between gap-2 py-2">
            <span className="font-mono">{item.id}</span>
            <span>{item.outcome} · {item.guard}</span>
          </li>
        ))}</ul> : null}
      </div>
    </Panel>
  )
}

function ScenarioRow({ s, onInject, busy }: { s: ScenarioInfo; onInject: () => void; busy: boolean }) {
  return (
    <li>
      <article className="grid gap-3 px-4 py-3.5 sm:grid-cols-[minmax(2rem,auto)_minmax(0,1fr)_auto] sm:items-center sm:gap-4">
        <span title={s.id} className="block h-7 w-fit min-w-7 max-w-[14rem] truncate rounded-md border bg-surface-raised px-1.5 text-center font-mono text-xs font-medium leading-[26px]">{s.id}</span>
        <div className="min-w-0">
          <h3 className="text-sm font-medium">{s.title}</h3>
          <p className="mt-0.5 text-[13px] leading-relaxed text-muted-foreground">{s.summary}</p>
        </div>
        <div className="flex items-center gap-3 sm:justify-end">
          {s.available ? (
            <Button size="sm" variant="outline" onClick={onInject} disabled={busy} aria-label={`Inject scenario ${s.id}`}>
              <Play /> Inject
            </Button>
          ) : (
            <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
              <Lock className="size-3.5" aria-hidden /> Requires backend
            </span>
          )}
        </div>
      </article>
    </li>
  )
}

export function LabPage() {
  const { api, actor } = useSession()
  const navigate = useNavigate()
  const replayPending = useRef(false)
  const live = api.mode === 'live'
  const canInject = !live || actor.role === 'sre' || actor.role === 'platform'
  const q = useScenarios()
  const inject = useOpsMutation(
    (id: string) => api.injectScenario(id, actor),
    ({ incident, scenario }) => incident ? `${incident.id} created from scenario ${scenario}: ${incident.severity}, ${incident.status.replace(/_/g, ' ').toLowerCase()}` : `Scenario ${scenario} did not page. No incident created.`,
  )
  const reset = useOpsMutation(
    () => api.reset(),
    () => 'Demo state reset',
  )
  const part1 = q.data?.filter((s) => s.available) ?? []
  const part2 = q.data?.filter((s) => !s.available) ?? []

  return (
    <>
      <PageHeader
        title="Scenario Lab"
        description="Inject a fixture scenario and review the detector’s decision."
        actions={live ? undefined : (
          <Button variant="outline" onClick={() => reset.mutate(undefined)} disabled={reset.isPending}>
            <RotateCcw /> Reset demo state
          </Button>
        )}
      />
      {!canInject ? <p className="mb-4 text-sm text-muted-foreground">Choose an SRE or platform engineer to inject a scenario.</p> : null}
      {live && inject.data ? (
        <section aria-label="Latest replay result" className="mb-6 space-y-3">
          <LiveObservation indicator={inject.data.indicator} routes={inject.data.routes} title={`Scenario ${inject.data.scenario} result`} reason={inject.data.reason} />
          {inject.data.incident ? (
            <Button asChild><Link to={`/incidents/${inject.data.incident.id}`}>Open incident {inject.data.incident.id}</Link></Button>
          ) : <p className="text-sm text-muted-foreground">No incident created.</p>}
        </section>
      ) : null}
      {q.isError ? <ErrorState title={describeError(q.error).title} /> : null}
      {q.isLoading ? <LoadingRows rows={6} /> : null}

      {part1.length ? (
        <Panel title="Baseline scenarios" description="Scenarios A–H · five-minute window · 100 requests per second" bodyClassName="p-0">
          <ul className="divide-y">
            {part1.map((s) => (
              <ScenarioRow
                key={s.id}
                s={s}
                busy={inject.isPending || !canInject}
                onInject={() => {
                  if (replayPending.current) return
                  replayPending.current = true
                  inject.mutate(s.id, {
                    onSuccess: ({ incident }) => {
                      if (!live && incident) navigate(`/incidents/${incident.id}`)
                    },
                    onSettled: () => { replayPending.current = false },
                  })
                }}
              />
            ))}
          </ul>
        </Panel>
      ) : null}

      {live ? (
        <Panel className="mt-6" title="Advanced scenarios" description="Inspect 72-hour indicators, evidence, and change attribution for scenarios I–Q.">
          <Button variant="outline" asChild><Link to="/advanced">Open advanced analysis <ArrowRight aria-hidden /></Link></Button>
        </Panel>
      ) : part2.length ? (
        <Panel className="mt-6" title="Advanced scenarios" description="Scenarios I–R · 72-hour counters, OTLP telemetry and agent faults" bodyClassName="p-0">
          <ul className="divide-y">
            {part2.map((s) => (
              <ScenarioRow key={s.id} s={s} busy onInject={() => undefined} />
            ))}
          </ul>
        </Panel>
      ) : null}
      {api.backend ? <GuardrailLab /> : null}
    </>
  )
}
