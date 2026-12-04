import { CheckCircle2, MinusCircle } from 'lucide-react'
import { CartesianGrid, Line, LineChart, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import type { Indicator } from '@/api/types'
import { burn, int, objectiveLabel, pct, rate } from '@/lib/format'
import { cn } from '@/lib/utils'
import { Pill } from './badges'
import { Stat } from './panel'

export function IndicatorHeadline({ ind }: { ind: Indicator }) {
  const breach = ind.visibleErrorRate > ind.allowedErrorRate
  return (
    <div className="grid grid-cols-2 gap-x-6 gap-y-5 sm:grid-cols-3 xl:grid-cols-5">
      <Stat label={`Edge SLI (target ${objectiveLabel(ind.objective)})`} value={pct(ind.sli, ind.sli > 0.99 ? 3 : 2)} tone={breach ? 'critical' : 'good'} sub={`${int(ind.requests.visible - ind.requests.visibleErrors)} good of ${int(ind.requests.visible)}`} />
      <Stat label="User-visible error rate" value={rate(ind.visibleErrorRate)} tone={breach ? 'critical' : 'default'} sub={`${int(ind.requests.visibleErrors)} failed requests`} />
      <Stat label="Dashboard (raw) error rate" value={rate(ind.rawErrorRate)} sub={`${int(ind.requests.rawErrors)} of ${int(ind.requests.raw)} rows, no exclusions`} />
      <Stat label="Burn rate (5 min)" value={burn(ind.singleWindowBurn)} tone={ind.pages ? 'critical' : 'default'} sub={`Page threshold ${burn(ind.pageThreshold)} on two windows`} />
      <Stat
        label={`Error budget remaining`}
        value={pct(ind.budget.remainingFraction, 2)}
        tone={ind.budget.remainingFraction < 0.9 ? 'warning' : 'default'}
        sub={`${int(ind.budget.consumed)} of ${int(ind.budget.total)} failures used`}
      />
    </div>
  )
}

export function ExclusionTable({ ind }: { ind: Indicator }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[620px] text-sm">
        <caption className="sr-only">Requests removed by each exclusion rule, and the indicator without each rule</caption>
        <thead>
          <tr className="border-b bg-surface-raised text-left text-xs text-muted-foreground">
            <th className="py-2 pr-3 font-medium">Exclusion rule</th>
            <th className="py-2 pr-3 font-medium">Matches</th>
            <th className="py-2 pr-3 text-right font-medium">Removed</th>
            <th className="py-2 pr-3 text-right font-medium">Error rate without this rule</th>
            <th className="py-2 text-right font-medium">State</th>
          </tr>
        </thead>
        <tbody>
          {ind.exclusions.map((e) => {
            const differs = Math.abs(e.errorRateWithout - ind.visibleErrorRate) > 1e-9
            return (
              <tr key={e.ruleId} className="border-b last:border-0">
                <td className="py-2.5 pr-3 font-medium">{e.label}</td>
                <td className="py-2.5 pr-3 font-mono text-xs text-muted-foreground">{e.match}</td>
                <td className={cn('py-2.5 pr-3 text-right font-mono tabular', e.removed > 0 ? 'text-foreground' : 'text-muted-foreground')}>{int(e.removed)}</td>
                <td className={cn('py-2.5 pr-3 text-right font-mono tabular', differs ? 'text-warning' : 'text-muted-foreground')}>
                  {rate(e.errorRateWithout)}
                  {differs ? <span className="ml-1.5 text-xs text-muted-foreground">(burn {burn(e.errorRateWithout / ind.allowedErrorRate)})</span> : null}
                </td>
                <td className="py-2.5 text-right">
                  {e.enabled ? (
                    <Pill tone="good" icon={CheckCircle2}>
                      Applied
                    </Pill>
                  ) : (
                    <Pill icon={MinusCircle}>Off</Pill>
                  )}
                </td>
              </tr>
            )
          })}
        </tbody>
        <tfoot>
          <tr className="text-xs text-muted-foreground">
            <td colSpan={5} className="pt-3">
              User-visible requests: {int(ind.requests.raw)} rows - excluded = <span className="font-mono text-foreground tabular">{int(ind.requests.visible)}</span>. A retried attempt is never counted as a new request.
            </td>
          </tr>
        </tfoot>
      </table>
    </div>
  )
}

export function BurnLadder({ ind }: { ind: Indicator }) {
  return (
    <div className="space-y-3">
      <div className="overflow-x-auto">
        <table className="w-full min-w-[560px] text-sm">
          <caption className="sr-only">Multi-window multi-burn-rate ladder</caption>
          <thead>
            <tr className="border-b bg-surface-raised text-left text-xs text-muted-foreground">
              <th className="py-2 pr-3 font-medium">Tier</th>
              <th className="py-2 pr-3 text-right font-medium">Threshold</th>
              <th className="py-2 pr-3 text-right font-medium">Long window</th>
              <th className="py-2 pr-3 text-right font-medium">Short window</th>
              <th className="py-2 text-right font-medium">Decision</th>
            </tr>
          </thead>
          <tbody>
            {ind.tiers.map((t) => (
              <tr key={t.tier} className="border-b last:border-0">
                <td className="py-2.5 pr-3">Tier {t.tier}</td>
                <td className="py-2.5 pr-3 text-right font-mono tabular">{burn(t.factor)}</td>
                <td className={cn('py-2.5 pr-3 text-right font-mono tabular', t.long.burn >= t.factor ? 'text-critical' : 'text-muted-foreground')}>
                  {t.long.label} <span className="text-foreground">{burn(t.long.burn)}</span>
                </td>
                <td className={cn('py-2.5 pr-3 text-right font-mono tabular', t.short.burn >= t.factor ? 'text-critical' : 'text-muted-foreground')}>
                  {t.short.label} <span className="text-foreground">{burn(t.short.burn)}</span>
                </td>
                <td className="py-2.5 text-right">
                  {t.fires ? (
                    <Pill tone="critical">Pages: both windows burn</Pill>
                  ) : t.long.burn >= t.factor || t.short.burn >= t.factor ? (
                    <Pill tone="warning">One window only</Pill>
                  ) : (
                    <Pill>Quiet</Pill>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="text-xs leading-relaxed text-muted-foreground">
        Single-window rate for comparison: <span className="font-mono text-foreground tabular">{burn(ind.singleWindowBurn)}</span> over 5 min. A tier pages only when its long and
        short windows burn together. Windows longer than the {ind.window.seconds / 60}-minute fixture use the{' '}
        <span className="font-medium text-foreground">{ind.burnPolicy === 'assume_held' ? 'assume-held' : 'clean-prior'}</span> assumption
        {ind.burnPolicy === 'assume_held' ? ' (the observed rate held for the whole window, Appendix C).' : ' (the time before the fixture was error-free, Section 17 item 5).'}
      </p>
    </div>
  )
}

export function ErrorRateChart({ ind, height = 220 }: { ind: Indicator; height?: number }) {
  const data = ind.series.map((p) => ({ t: p.t, raw: p.rawErrorRate * 100, visible: p.visibleErrorRate * 100 }))
  const max = Math.max(1, ...data.map((d) => Math.max(d.raw, d.visible)))
  const last = data[data.length - 1]
  const startMs = Date.parse(ind.window.start)
  const tick = (t: number) => new Date(startMs + t * 1000).toLocaleTimeString('en-GB', { timeZone: 'Asia/Dhaka', hour: '2-digit', minute: '2-digit' })
  return (
    <figure>
      <div className="mb-2 flex flex-wrap items-center gap-4 text-xs text-muted-foreground" aria-hidden>
        <span className="flex items-center gap-1.5">
          <span className="h-0.5 w-4 rounded bg-faint" /> Dashboard (raw)
        </span>
        <span className="flex items-center gap-1.5">
          <span className="h-0.5 w-4 rounded bg-series-1" /> User-visible (edge SLI)
        </span>
        <span className="flex items-center gap-1.5">
          <span className="h-px w-4 border-t border-critical" /> Objective allowance {rate(ind.allowedErrorRate)}
        </span>
      </div>
      <div style={{ height }}>
        <ResponsiveContainer width="100%" height="100%">
          <LineChart data={data} margin={{ top: 8, right: 84, bottom: 0, left: 0 }}>
            <CartesianGrid stroke="var(--border)" vertical={false} />
            <XAxis dataKey="t" tickFormatter={tick} stroke="var(--faint)" tick={{ fontSize: 11, fill: 'var(--muted-foreground)' }} tickLine={false} axisLine={{ stroke: 'var(--border)' }} interval="preserveStartEnd" minTickGap={40} />
            <YAxis
              domain={[0, Math.ceil(max * 1.1)]}
              tickFormatter={(v: number) => `${v}%`}
              stroke="var(--faint)"
              tick={{ fontSize: 11, fill: 'var(--muted-foreground)' }}
              tickLine={false}
              axisLine={false}
              width={44}
            />
            <ReferenceLine y={ind.allowedErrorRate * 100} stroke="var(--critical)" strokeWidth={1} />
            <Tooltip
              cursor={{ stroke: 'var(--faint)', strokeWidth: 1 }}
              contentStyle={{ background: 'var(--popover)', border: '1px solid var(--border)', borderRadius: 8, fontSize: 12 }}
              labelStyle={{ color: 'var(--muted-foreground)' }}
              labelFormatter={(t) => `${tick(Number(t))} BST`}
              formatter={(v, name) => [`${Number(v).toFixed(3)}%`, name === 'raw' ? 'Dashboard (raw)' : 'User-visible']}
            />
            <Line type="monotone" dataKey="raw" stroke="var(--faint)" strokeWidth={2} dot={false} isAnimationActive={false} />
            <Line
              type="monotone"
              dataKey="visible"
              stroke="var(--series-1)"
              strokeWidth={2}
              dot={false}
              isAnimationActive={false}
              label={(props: { index?: number; x?: number | string; y?: number | string }) =>
                props.index === data.length - 1 && last ? (
                  <text key="lbl" x={Number(props.x) + 8} y={Number(props.y) + 4} fontSize={11} fill="var(--foreground)">
                    User-visible
                  </text>
                ) : (
                  <g key={`n${props.index}`} />
                )
              }
            />
          </LineChart>
        </ResponsiveContainer>
      </div>
      <figcaption className="mt-2 text-xs text-muted-foreground">
        Error rate per 10-second bucket at gateway-edge, {ind.window.seconds / 60}-minute window. Exact values are in the tables beside this chart.
      </figcaption>
    </figure>
  )
}

export function SideSignals({ ind }: { ind: Indicator }) {
  const items: [string, string, string][] = []
  if (ind.canaryHealth)
    items.push(['Canary health', rate(ind.canaryHealth.errors / ind.canaryHealth.requests), `${int(ind.canaryHealth.errors)} of ${int(ind.canaryHealth.requests)} canary requests failed; reported separately, excluded from the SLI`])
  if (ind.shedRate !== null) items.push(['Shed rate', rate(ind.shedRate), 'Rejected by the mesh local rate limiter (429, flag RL); real users were refused, so it is reported even though it is excluded'])
  if (ind.retryAmplification) {
    const r = ind.retryAmplification
    items.push(['Failed-attempt rate (internal)', rate(r.failedAttemptRate), `${int(r.attempts)} attempts for ${int(r.requests)} requests`])
    items.push(['Attempts per failed request', `${r.attemptsPerFailedRequest.toFixed(1)}`, `Load amplification ${r.loadAmplification.toFixed(2)}x (total / (total - retries))`])
  }
  if (items.length === 0) return null
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      {items.map(([label, value, note]) => (
        <div key={label} className="rounded-md border bg-surface-raised px-3 py-2.5">
          <div className="flex items-baseline justify-between gap-3">
            <span className="text-xs text-muted-foreground">{label}</span>
            <span className="font-mono text-sm font-medium tabular">{value}</span>
          </div>
          <p className="mt-1 text-xs leading-snug text-muted-foreground">{note}</p>
        </div>
      ))}
    </div>
  )
}
