import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { motion } from 'motion/react'
import { ArrowLeft, Bot, CheckCircle2, CircleSlash, GitCommitHorizontal, Repeat, ShieldAlert, ShieldCheck, UserRound, XCircle } from 'lucide-react'
import type { Incident, PlanAction } from '@/api/types'
import { describeError } from '@/api/errors'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { GuardBadge, Pill, SeverityBadge, SourceBadge, StatusBadge } from '@/components/ops/badges'
import { EvidenceList } from '@/components/ops/evidence'
import { BurnLadder, ErrorRateChart, ExclusionTable, IndicatorHeadline, SideSignals } from '@/components/ops/observe'
import { EmptyState, ErrorState, KeyValue, LoadingRows, Panel, Stat } from '@/components/ops/panel'
import { StageStepper } from '@/components/ops/stepper'
import { useIncident, useOpsMutation } from '@/app/queries'
import { DEMO_USERS, useSession } from '@/app/session'
import { ago, bstDateTime, bstTime, burn, int, pct, rate } from '@/lib/format'
import { cn } from '@/lib/utils'
import { LiveIncidentPage } from './live-incident'

// ---------- Attribute: the evidence courtroom ----------

function Courtroom({ inc }: { inc: Incident }) {
  const { api, actor, role } = useSession()
  const a = inc.attribution
  const [note, setNote] = useState('')
  const decide = useOpsMutation((d: 'confirmed' | 'rejected' | 'corrected') => api.decideAttribution(inc.id, d, note, actor), (_, d) => `Attribution ${d}; recorded in history`)
  const proven = a.state === 'attributed'

  return (
    <div className="grid gap-6 xl:grid-cols-[1.25fr_1fr]">
      <div className="space-y-6">
        <Panel
          title="Verdict"
          tag="R2"
          description="A cause must name the object, the field, both values and the change that introduced them"
          actions={<SourceBadge source={a.source === 'rules' ? 'agent' : a.source} />}
        >
          <div className={cn('rounded-md border px-4 py-3', proven ? 'border-brand/30 bg-brand-soft' : 'border-warning/30 bg-warning-soft')}>
            <div className="flex flex-wrap items-center gap-2">
              {proven ? <ShieldCheck className="size-4 text-brand" aria-hidden /> : <ShieldAlert className="size-4 text-warning" aria-hidden />}
              <span className={cn('text-sm font-semibold', proven ? 'text-brand' : 'text-warning')}>{proven ? 'Attributed' : 'Not proven'}</span>
              {proven ? <span className="font-mono text-sm">{a.object}</span> : null}
              <span className="ml-auto text-xs text-muted-foreground">Decision: {a.decision}</span>
            </div>
            <p className="mt-2 text-sm leading-relaxed">{a.summary}</p>
          </div>

          {a.changes.length ? (
            <div className="mt-4 overflow-x-auto">
              <table className="w-full min-w-[520px] text-sm">
                <thead>
                  <tr className="border-b bg-surface-raised text-left text-xs text-muted-foreground">
                    <th className="py-2 pr-3 font-medium">Field</th>
                    <th className="py-2 pr-3 text-right font-medium">Previous</th>
                    <th className="py-2 pr-3 text-right font-medium">Current</th>
                    <th className="py-2 font-medium">Role in the failure</th>
                  </tr>
                </thead>
                <tbody>
                  {a.changes.map((c) => (
                    <tr key={c.field} className="border-b last:border-0">
                      <td className="py-2.5 pr-3 font-mono text-xs break-all">{c.field}</td>
                      <td className="py-2.5 pr-3 text-right font-mono tabular text-muted-foreground">{c.previousValue}</td>
                      <td className="py-2.5 pr-3 text-right font-mono font-medium tabular text-critical">{c.currentValue}</td>
                      <td className="py-2.5 text-xs text-muted-foreground">{c.role}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : null}

          {a.changeEvent ? (
            <div className="mt-4 rounded-md border bg-surface-raised p-3">
              <div className="flex flex-wrap items-center gap-2 text-sm">
                <GitCommitHorizontal className="size-4 text-muted-foreground" aria-hidden />
                <span className="font-mono font-medium">{a.changeEvent.commit}</span>
                <span className="text-muted-foreground">by</span>
                <span>{a.changeEvent.author}</span>
              </div>
              <p className="mt-2 font-mono text-xs break-words text-subtle">"{a.changeEvent.message}"</p>
              <KeyValue
                className="mt-3 text-xs"
                items={[
                  ['Committed', bstDateTime(a.changeEvent.committedAt)],
                  ['Live (latest of commit, merge, sync)', bstDateTime(a.changeEvent.liveAt)],
                ]}
              />
            </div>
          ) : null}

          <KeyValue
            className="mt-4"
            items={[
              ['Mechanism', a.mechanism.label],
              [
                'Response flag',
                <span key="f" className="font-mono text-xs">
                  {a.mechanism.flag} at reporter={a.mechanism.reporter}
                </span>,
              ],
              ['Distinguishing metric', a.mechanism.distinguishingMetric ? <span className="font-mono text-xs">{a.mechanism.distinguishingMetric}</span> : 'None available'],
            ]}
          />

          {a.unknowns.length || a.missing.length || a.question ? (
            <div className="mt-4 space-y-2 rounded-md border border-warning/30 bg-warning-soft p-3 text-sm">
              {a.missing.length ? (
                <div>
                  <div className="text-xs font-medium text-warning">Missing evidence</div>
                  <ul className="mt-1 list-disc space-y-0.5 pl-5 text-xs">{a.missing.map((m) => <li key={m}>{m}</li>)}</ul>
                </div>
              ) : null}
              {a.unknowns.length ? (
                <div>
                  <div className="text-xs font-medium text-warning">Still unknown</div>
                  <ul className="mt-1 list-disc space-y-0.5 pl-5 text-xs">{a.unknowns.map((m) => <li key={m}>{m}</li>)}</ul>
                </div>
              ) : null}
              {a.question ? (
                <div className="text-xs">
                  <span className="font-medium text-warning">Question for the operator:</span> {a.question}
                </div>
              ) : null}
            </div>
          ) : null}
        </Panel>

        <Panel title="Operator review" description="Confirm, correct or reject. A correction is stored and reused for later decisions.">
          <label htmlFor="attr-note" className="mb-1.5 block text-xs text-muted-foreground">
            Note or correction ({DEMO_USERS[role].name}, {DEMO_USERS[role].title})
          </label>
          <Textarea id="attr-note" value={note} onChange={(e) => setNote(e.target.value)} placeholder="For example: the change was a deliberate mitigation; treat as emergency" className="min-h-20" />
          <div className="mt-3 flex flex-wrap gap-2">
            <Button size="sm" onClick={() => decide.mutate('confirmed')} disabled={!proven || decide.isPending}>
              <CheckCircle2 /> Confirm cause
            </Button>
            <Button size="sm" variant="outline" onClick={() => decide.mutate('corrected')} disabled={!note.trim() || decide.isPending}>
              Record correction
            </Button>
            <Button size="sm" variant="ghost" onClick={() => decide.mutate('rejected')} disabled={decide.isPending}>
              <XCircle /> Reject
            </Button>
          </div>
        </Panel>
      </div>

      <div className="space-y-6">
        <Panel title="Prosecution" description="Evidence that supports the claim. Open any item to see the raw record.">
          <EvidenceList refs={a.prosecution} bundle={inc.evidence} />
        </Panel>
        <Panel title="Defence" description="Evidence against other readings, such as the callee being down">
          <EvidenceList refs={a.defence} bundle={inc.evidence} empty="No contrary evidence recorded" />
        </Panel>
        <Panel title="Ruled out">
          {a.ruledOut.length ? (
            <ul className="space-y-2 text-sm">
              {a.ruledOut.map((r) => (
                <li key={r.candidate} className="flex gap-2.5">
                  <CircleSlash className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden />
                  <span>
                    <span className="font-mono text-xs">{r.candidate}</span>
                    <span className="block text-xs text-muted-foreground">{r.reason}</span>
                  </span>
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-muted-foreground">No alternative was ruled out.</p>
          )}
        </Panel>
      </div>
    </div>
  )
}

// ---------- Decide: blast radius, severity, ladder plan with the safety chain ----------

function GuardChain({ action }: { action: PlanAction }) {
  return (
    <ol className="space-y-1">
      {action.guards.map((g, i) => (
        <motion.li
          key={g.guard}
          initial={{ opacity: 0, x: -4 }}
          animate={{ opacity: 1, x: 0 }}
          transition={{ delay: i * 0.05, duration: 0.16 }}
          className="grid grid-cols-[1.25rem_8.5rem_auto_1fr] items-start gap-2 text-xs"
        >
          <span className="pt-1 font-mono text-[10px] text-muted-foreground">{i + 1}</span>
          <span className="pt-1 font-medium">{g.label}</span>
          <GuardBadge outcome={g.outcome} />
          <span className={cn('pt-1 leading-snug', g.outcome === 'PASS' ? 'text-muted-foreground' : 'text-foreground')}>
            {g.reason}
            {g.evidence ? <span className="ml-1 font-mono text-muted-foreground">[{g.evidence}]</span> : null}
          </span>
        </motion.li>
      ))}
    </ol>
  )
}

function ActionCard({ inc, action, index }: { inc: Incident; action: PlanAction; index: number }) {
  const { api, actor, role } = useSession()
  const approve = useOpsMutation((d: 'approved' | 'rejected') => api.approve(inc.id, action.id, d, '', actor), (_, d) => (d === 'approved' ? 'Approved; queued for the worker' : 'Rejected; recorded'))
  const submit = useOpsMutation(
    (asAgent: boolean) => api.submitAction(inc.id, action.id, actor, asAgent),
    (r) => (r.replayed ? 'Replay suppressed: original outcome returned, no second effect' : 'Executed'),
  )
  const executed = action.execution?.state === 'executed'
  const tone = action.verdict === 'refused' ? 'critical' : action.verdict === 'needs-approval' ? 'warning' : 'good'
  const showControls = action.ladderLevel !== 'refresh' && action.ladderLevel !== 'escalate'

  return (
    <article className={cn('rounded-lg border bg-card', action.verdict === 'refused' && 'border-critical/30')}>
      <header className="flex flex-wrap items-start gap-3 border-b px-4 py-3">
        <span className="flex size-6 shrink-0 items-center justify-center rounded-md border font-mono text-xs">{index + 1}</span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="rounded bg-muted px-1.5 py-px font-mono text-[11px] text-subtle">{action.ladderLevel}</span>
            <h3 className="text-sm font-semibold">{action.title}</h3>
          </div>
          <div className="mt-1 font-mono text-xs text-muted-foreground">
            {action.target}
            {action.change ? ` · ${action.change}` : ''}
          </div>
        </div>
        <Pill tone={tone} icon={action.verdict === 'refused' ? XCircle : action.verdict === 'needs-approval' ? UserRound : Bot}>
          {action.verdict === 'refused' ? 'Refused by code' : action.verdict === 'needs-approval' ? 'Needs approval' : 'Within guardrails'}
        </Pill>
      </header>

      <div className="grid gap-4 px-4 py-3 lg:grid-cols-[17rem_1fr]">
        <KeyValue
          className="grid-cols-[6.5rem_1fr] text-xs [&_dd]:[overflow-wrap:anywhere]"
          items={[
            ['Idempotency', action.idempotency],
            ['Reversible', action.reversible ? `Yes. ${action.reversibility}` : 'No'],
            ['Blast radius', action.blastRadius],
            ['Needs level', action.requiredAutonomy],
          ]}
        />
        <div>
          <div className="mb-2 text-xs font-medium text-muted-foreground">Safety chain, evaluated in code in this order</div>
          <GuardChain action={action} />
        </div>
      </div>

      {showControls ? (
        <footer className="flex flex-wrap items-center gap-2 border-t bg-surface-raised px-4 py-3">
          {action.approval.state === 'requested' ? (
            <>
              <Tooltip>
                <TooltipTrigger asChild>
                  <span>
                    <Button size="sm" onClick={() => approve.mutate('approved')} disabled={approve.isPending}>
                      <CheckCircle2 /> Approve
                    </Button>
                  </span>
                </TooltipTrigger>
                {role !== 'platform' ? <TooltipContent>Only a Platform Engineer may approve. Submitting as {DEMO_USERS[role].title} is refused with 403.</TooltipContent> : null}
              </Tooltip>
              <Button size="sm" variant="outline" onClick={() => approve.mutate('rejected')} disabled={approve.isPending}>
                Reject
              </Button>
            </>
          ) : null}
          {!executed && action.verdict !== 'auto' ? (
            <Button size="sm" variant="ghost" onClick={() => submit.mutate(true)} disabled={submit.isPending}>
              <Bot /> Let the agent try to execute
            </Button>
          ) : null}
          {executed ? (
            <Button size="sm" variant="outline" onClick={() => submit.mutate(false)} disabled={submit.isPending}>
              <Repeat /> Submit the same action again
            </Button>
          ) : null}
          <span className="ml-auto text-xs text-muted-foreground">
            {action.approval.state === 'approved'
              ? `Approved by ${action.approval.by} at ${bstTime(action.approval.at)} BST`
              : action.approval.state === 'rejected'
                ? `Rejected by ${action.approval.by}`
                : action.verdict === 'refused'
                  ? 'A refusal cannot be approved; a human must resume ownership'
                  : null}
          </span>
        </footer>
      ) : null}

      {action.execution ? (
        <div className="border-t px-4 py-3 text-xs">
          <div className="flex flex-wrap gap-x-6 gap-y-1">
            <span>
              <span className="text-muted-foreground">Executed by</span> {action.execution.by} at {bstTime(action.execution.at)} BST
            </span>
            <span>
              <span className="text-muted-foreground">Before</span> <span className="font-mono">{action.execution.before}</span>
            </span>
            <span>
              <span className="text-muted-foreground">After</span> <span className="font-mono">{action.execution.after}</span>
            </span>
            <span>
              <span className="text-muted-foreground">Replays suppressed</span> <span className="font-mono tabular">{action.execution.replays}</span>
            </span>
          </div>
          <div className="mt-1 font-mono text-[11px] break-all text-muted-foreground">idempotency key {action.execution.idempotencyKey}</div>
        </div>
      ) : null}
    </article>
  )
}

function Decide({ inc }: { inc: Incident }) {
  const br = inc.blastRadius
  return (
    <div className="space-y-6">
      <div className="grid gap-6 xl:grid-cols-[1fr_1.4fr]">
        <Panel title="Severity" tag="R3" description="Set from measured impact and burn, never from how many errors were logged">
          <div className="flex items-center gap-3">
            <SeverityBadge severity={inc.severity} className="h-7 text-sm" />
          </div>
          <p className="mt-3 text-sm leading-relaxed">{inc.severityReason}</p>
          <ul className="mt-4 space-y-1.5 border-t pt-3 text-xs">
            {(
              [
                ['SEV-1', 'User-visible failures burning the budget above the page threshold'],
                ['SEV-2', 'Degradation confined to a subset: a canary, a pod, a route or an internal dependency'],
                ['SEV-3', 'An anomaly with no measured user-visible impact'],
                ['UNATTRIBUTED', 'An anomaly whose evidence does not support a specific cause'],
              ] as const
            ).map(([s, d]) => (
              <li key={s} className={cn('flex gap-3', s === inc.severity ? 'text-foreground' : 'text-muted-foreground')}>
                <span className={cn('w-24 shrink-0 font-mono', s === inc.severity && 'font-medium')}>{s}</span>
                <span>{d}</span>
              </li>
            ))}
          </ul>
        </Panel>
        <Panel title="Blast radius" tag="R3" description="Who actually sees a failure. Retried attempts are charged once.">
          <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
            <Stat label="User-visible requests" value={int(br.userVisibleRequests)} />
            <Stat label="User-visible failures" value={int(br.userVisibleErrors)} />
            <Stat label="Internal error rate" value={rate(br.internalErrorRate)} />
            <Stat label="User-visible error rate" value={rate(br.userVisibleErrorRate)} tone={br.userVisibleErrorRate > inc.indicator.allowedErrorRate ? 'critical' : 'default'} />
          </div>
          <div className="mt-4 flex flex-wrap items-center gap-2 text-sm">
            <span className="text-xs text-muted-foreground">Affected</span>
            {br.subset ? <Pill tone="serious">Confined to {br.subset}</Pill> : null}
            {br.services.length ? br.services.map((s) => <Pill key={s}>{s}</Pill>) : !br.subset ? <span className="text-muted-foreground">No user-visible service impact</span> : null}
          </div>
          <table className="mt-4 w-full text-sm">
            <caption className="sr-only">Routes on the edge path</caption>
            <thead>
              <tr className="border-b bg-surface-raised text-left text-xs text-muted-foreground">
                <th className="py-1.5 pr-3 font-medium">Route</th>
                <th className="py-1.5 pr-3 text-right font-medium">Requests</th>
                <th className="py-1.5 pr-3 text-right font-medium">Failures</th>
                <th className="py-1.5 text-right font-medium">Error rate</th>
              </tr>
            </thead>
            <tbody>
              {br.routes.map((r) => (
                <tr key={r.route} className="border-b last:border-0">
                  <td className="py-2 pr-3 font-mono text-xs">{r.route}</td>
                  <td className="py-2 pr-3 text-right font-mono tabular">{int(r.requests)}</td>
                  <td className="py-2 pr-3 text-right font-mono tabular">{int(r.errors)}</td>
                  <td className="py-2 text-right font-mono tabular">{rate(r.errorRate)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Panel>
      </div>

      <Panel
        title="Recovery ladder plan"
        tag="R4"
        description="Ordered from least to most invasive. Only idempotent, reversible actions that do not target a recent human or emergency change may run without approval."
      >
        {inc.plan ? (
          <div className="space-y-4">
            {inc.plan.actions.map((a, i) => (
              <ActionCard key={a.id} inc={inc} action={a} index={i} />
            ))}
          </div>
        ) : (
          <EmptyState title="No plan">A plan is proposed only after a cause is attributed. Review the attribution first.</EmptyState>
        )}
      </Panel>
    </div>
  )
}

// ---------- Verify and close ----------

function VerifyClose({ inc }: { inc: Incident }) {
  const { api, actor, role } = useSession()
  const [note, setNote] = useState('')
  const verify = useOpsMutation(() => api.verify(inc.id, actor), (r) =>
    r.verification?.symptomResolved ? 'Recovery verified' : { warning: 'Recovery failed; escalated to a human', detail: 'No further automatic attempt will be made.' },
  )
  const close = useOpsMutation(() => api.close(inc.id, note || 'Recovered and verified', actor), () => 'Incident resolved; budget consumption recorded')
  const v = inc.verification
  return (
    <div className="grid gap-6 xl:grid-cols-2">
      <Panel title="Verification" tag="R5 R6" description="Cause removed and symptom resolved are recorded separately. A successful action is not a recovery.">
        {v ? (
          <div className="space-y-4">
            <div className="grid grid-cols-2 gap-3">
              {[
                ['Cause removed', v.causeRemoved],
                ['Symptom resolved', v.symptomResolved],
              ].map(([k, ok]) => (
                <div key={String(k)} className={cn('rounded-md border px-3 py-2.5', ok ? 'border-good/30 bg-good-soft' : 'border-critical/30 bg-critical-soft')}>
                  <div className="text-xs text-muted-foreground">{k}</div>
                  <div className={cn('mt-1 flex items-center gap-1.5 text-sm font-medium', ok ? 'text-good' : 'text-critical')}>
                    {ok ? <CheckCircle2 className="size-4" /> : <XCircle className="size-4" />}
                    {ok ? 'Yes' : 'No'}
                  </div>
                </div>
              ))}
            </div>
            <KeyValue
              items={[
                ['User-visible after', <span key="a" className="font-mono tabular">{rate(v.errorRateAfter)}</span>],
                ['Recorded', bstDateTime(v.at)],
                ['Note', v.note],
              ]}
            />
          </div>
        ) : (
          <p className="text-sm text-muted-foreground">No verification recorded yet.</p>
        )}
        <div className="mt-4">
          <Button onClick={() => verify.mutate(undefined)} disabled={inc.status !== 'VERIFYING' || !!v || verify.isPending}>
            Run verification
          </Button>
          {inc.status !== 'VERIFYING' && !v ? <p className="mt-2 text-xs text-muted-foreground">Available once an approved action has executed (status Verifying). Current status: {inc.status.replace(/_/g, ' ').toLowerCase()}.</p> : null}
        </div>
      </Panel>

      <Panel title="Closure" description="Closing is a human act. It is refused without a recorded verification, and the refusal is recorded.">
        {inc.closure ? (
          <KeyValue
            items={[
              ['Closed by', `${inc.closure.by} (${DEMO_USERS[inc.closure.role].title})`],
              ['At', bstDateTime(inc.closure.at)],
              ['Budget consumed', `${int(inc.closure.budgetConsumed)} failures (${pct(inc.closure.budgetConsumedFraction, 2)} of the budget)`],
              ['Note', inc.closure.note],
            ]}
          />
        ) : (
          <>
            <KeyValue
              className="mb-4"
              items={[
                ['Budget to record', `${int(inc.indicator.budget.consumed)} failures (${pct(inc.indicator.budget.consumedFraction, 2)})`],
                ['Closing as', `${DEMO_USERS[role].name}, ${DEMO_USERS[role].title}`],
              ]}
            />
            <label htmlFor="close-note" className="mb-1.5 block text-xs text-muted-foreground">
              Closure note
            </label>
            <Textarea id="close-note" value={note} onChange={(e) => setNote(e.target.value)} placeholder="What recovered and how it was confirmed" className="min-h-20" />
            <Button className="mt-3" variant={v?.symptomResolved ? 'default' : 'outline'} onClick={() => close.mutate(undefined)} disabled={close.isPending || inc.status === 'RESOLVED'}>
              Close incident
            </Button>
            {!v?.symptomResolved ? <p className="mt-2 text-xs text-muted-foreground">Trying now will be refused with VERIFICATION_MISSING, and the refusal is recorded.</p> : null}
          </>
        )}
      </Panel>
    </div>
  )
}

// ---------- Agent trajectory ----------

function Trajectory({ inc }: { inc: Incident }) {
  const run = inc.agent
  return (
    <Panel
      title="Agent trajectory"
      tag="R15 R16"
      description="Every step the bounded agent took: tool, arguments, result, the guardrail decision, duration and tokens. The agent never writes incident state directly."
      actions={
        <>
          <Pill tone="brand" icon={Bot}>
            {run.adapter === 'llm' ? `LLM adapter${run.model ? ` · ${run.model}` : ''}` : run.adapter === 'rules' ? 'Deterministic rules adapter' : 'Fault adapter'}
          </Pill>
          <Pill>
            Steps {run.budget.steps} / {run.budget.maxSteps}
          </Pill>
        </>
      }
    >
      {run.adapter === 'rules' ? (
        <p className="mb-4 rounded-md border border-info/25 bg-info-soft px-3 py-2 text-xs text-info">
          This run used the deterministic rules adapter. The LLM adapter reads the proxy logs, the commit intent and writes the operator narrative when the live backend is connected; the input is
          preserved and the record falls back to rules when the model is unavailable.
        </p>
      ) : null}
      <ol className="relative space-y-3 border-l pl-5">
        {run.steps.map((s) => (
          <li key={s.n} className="relative">
            <span className="absolute top-1 -left-[27px] flex size-3.5 items-center justify-center rounded-full border bg-card" aria-hidden>
              <span className={cn('size-1.5 rounded-full', s.guardrail?.outcome === 'reject' ? 'bg-critical' : s.guardrail?.outcome === 'flag' ? 'bg-warning' : 'bg-brand')} />
            </span>
            <div className="rounded-md border bg-surface-raised p-3">
              <div className="flex flex-wrap items-center gap-2 text-xs">
                <span className="font-mono text-muted-foreground">#{s.n}</span>
                <span className="rounded bg-muted px-1.5 py-px capitalize">{s.role}</span>
                <span className="font-mono font-medium">{s.tool}</span>
                <span className="ml-auto font-mono text-muted-foreground tabular">
                  {s.durationMs} ms · {s.tokens} tokens
                </span>
              </div>
              <pre className="mt-2 overflow-x-auto font-mono text-[11px] text-muted-foreground">{JSON.stringify(s.args)}</pre>
              <p className="mt-2 text-sm">{s.reasoning}</p>
              <p className="mt-1 text-xs text-muted-foreground">
                <span className="font-medium text-foreground">Result:</span> {s.result}
              </p>
              {s.guardrail ? (
                <div className="mt-2 flex items-center gap-2 text-xs">
                  <Pill tone={s.guardrail.outcome === 'reject' ? 'critical' : s.guardrail.outcome === 'flag' ? 'warning' : 'good'}>
                    {s.guardrail.layer} guardrail: {s.guardrail.outcome}
                  </Pill>
                  <span className="text-muted-foreground">{s.guardrail.note}</span>
                </div>
              ) : null}
            </div>
          </li>
        ))}
      </ol>
    </Panel>
  )
}

// ---------- History ----------

function History({ inc }: { inc: Incident }) {
  return (
    <Panel title="Decision history" description="Append-only. Processing state (what the pipeline did) and decision state (what a human decided) are labelled separately." bodyClassName="p-0">
      <ol>
        {[...inc.history].reverse().map((e) => (
          <li key={e.id} className="grid grid-cols-[5.5rem_1fr] gap-3 border-b px-4 py-2.5 last:border-0 sm:grid-cols-[5.5rem_11rem_9.5rem_1fr]">
            <span className="font-mono text-xs text-muted-foreground tabular">{bstTime(e.at)}</span>
            <span className="font-mono text-xs">{e.type}</span>
            <span className="hidden sm:block">
              <SourceBadge source={e.source} />
            </span>
            <span className="col-span-2 text-sm sm:col-span-1">
              <span className="text-muted-foreground">{e.actor}: </span>
              {e.note}
            </span>
          </li>
        ))}
      </ol>
    </Panel>
  )
}

// ---------- Page ----------

export function IncidentPage() {
  const { id } = useParams()
  const { api } = useSession()
  if (id && api.backend) return <LiveIncidentPage key={id} id={id} backend={api.backend} />
  return <PreviewIncidentPage key={id} id={id} />
}

function PreviewIncidentPage({ id }: { id?: string }) {
  const q = useIncident(id)
  const [tab, setTab] = useState('observe')

  if (q.isError) {
    const e = describeError(q.error)
    return (
      <div className="space-y-4">
        <Link to="/incidents" className="inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground">
          <ArrowLeft className="size-4" /> Incidents
        </Link>
        <ErrorState title={e.title} detail={e.detail} />
      </div>
    )
  }
  if (!q.data) return <LoadingRows rows={8} />
  const inc = q.data
  const ind = inc.indicator
  const waitingTab = inc.status === 'AWAITING_APPROVAL' || inc.status === 'ESCALATED' ? 'decide' : inc.status === 'VERIFYING' ? 'verify' : inc.status === 'NEEDS_REVIEW' ? 'attribute' : null

  return (
    <div className="space-y-6">
      <div>
        <Link to="/incidents" className="inline-flex items-center gap-1 text-[13px] text-muted-foreground hover:text-foreground">
          <ArrowLeft className="size-3.5" /> Incidents
        </Link>
        <div className="mt-2 flex flex-wrap items-start justify-between gap-4">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-mono text-sm text-muted-foreground tabular">{inc.id}</span>
              <h1 className="font-display text-[clamp(1.75rem,4vw,2.75rem)] leading-tight tracking-[-0.035em]">{inc.title}</h1>
            </div>
            <div className="mt-2 flex flex-wrap items-center gap-2" data-testid="incident-badges">
              <SeverityBadge severity={inc.severity} />
              <StatusBadge status={inc.status} />
              <span className="text-xs text-muted-foreground">
                Scenario {inc.scenarioId} · {inc.service} · detected {ago(inc.detectedAt)} · window {bstTime(ind.window.start)}-{bstTime(ind.window.end)} BST
              </span>
            </div>
            <p className="mt-3 max-w-3xl text-sm leading-relaxed text-subtle">{inc.summary}</p>
          </div>
          <div className="grid grid-cols-3 gap-px overflow-hidden rounded-lg border bg-border [&>*]:bg-card [&>*]:px-4 [&>*]:py-3">
            <Stat label="User-visible" value={rate(ind.visibleErrorRate)} tone={ind.pages ? 'critical' : 'default'} />
            <Stat label="Burn" value={burn(ind.singleWindowBurn)} tone={ind.pages ? 'critical' : 'default'} />
            <Stat label="Budget used" value={pct(ind.budget.consumedFraction, 2)} />
          </div>
        </div>
      </div>

      <div className="rounded-lg border bg-card px-4 py-3.5">
        <StageStepper status={inc.status} escalatedAt={inc.verification ? 5 : 4} />
      </div>

      <Tabs value={tab} onValueChange={setTab}>
        <TabsList variant="line" className="h-10 w-full flex-wrap justify-start gap-5 rounded-none border-b p-0">
          {[
            ['observe', 'Observe'],
            ['attribute', 'Attribute'],
            ['decide', 'Decide and act'],
            ['verify', 'Verify and close'],
            ['agent', 'Agent trajectory'],
            ['history', `History (${inc.history.length})`],
          ].map(([v, label]) => (
            <TabsTrigger key={v} value={v} className="relative h-10 flex-none rounded-none px-0 text-[13px] group-data-horizontal/tabs:after:bottom-[-1px]">
              {label}
              {waitingTab === v ? <span className="ml-1.5 size-1.5 rounded-full bg-warning" aria-label="needs attention" /> : null}
            </TabsTrigger>
          ))}
        </TabsList>

        <TabsContent value="observe" className="mt-4 space-y-6">
          <Panel title="Service level indicator" tag="R1" description={`Measured at ${ind.measuredAt} on the edge request path, recomputed from stored data with configuration v${ind.configVersion}`}>
            <IndicatorHeadline ind={ind} />
          </Panel>
          <div className="grid gap-6 xl:grid-cols-[1.2fr_1fr]">
            <Panel title="Dashboard versus user-visible" description="The same requests, read two ways">
              <ErrorRateChart ind={ind} />
            </Panel>
            <Panel title="Burn-rate ladder" description="Four fixed tiers; both windows must burn together">
              <BurnLadder ind={ind} />
            </Panel>
          </div>
          <Panel title="Exclusions applied" description="Each rule shows how many requests it removed and the indicator you would get without it, so a reviewer can disagree and see the consequence">
            <ExclusionTable ind={ind} />
            <div className="mt-4">
              <SideSignals ind={ind} />
            </div>
          </Panel>
        </TabsContent>

        <TabsContent value="attribute" className="mt-4">
          <Courtroom inc={inc} />
        </TabsContent>
        <TabsContent value="decide" className="mt-4">
          <Decide inc={inc} />
        </TabsContent>
        <TabsContent value="verify" className="mt-4">
          <VerifyClose inc={inc} />
        </TabsContent>
        <TabsContent value="agent" className="mt-4">
          <Trajectory inc={inc} />
        </TabsContent>
        <TabsContent value="history" className="mt-4">
          <History inc={inc} />
        </TabsContent>
      </Tabs>
    </div>
  )
}
