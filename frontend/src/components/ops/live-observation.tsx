import type { Indicator } from '@/api/types'
import type { BackendObservation } from '@/api/backend'
import { int, rate } from '@/lib/format'
import { BurnLadder, ExclusionTable, IndicatorHeadline, SideSignals } from './observe'
import { Panel } from './panel'
import { Pill } from './badges'

export function LiveObservation({ indicator, routes, title, reason }: { indicator: Indicator; routes?: BackendObservation['routes']; title: string; reason?: string }) {
  const routeRows = Object.entries(routes ?? {}).sort(([a, left], [b, right]) =>
    right.visibleErrors - left.visibleErrors || a.localeCompare(b))
  const affected = routeRows.filter(([, counts]) => counts.visibleErrors > 0).length
  return (
    <div className="min-w-0 space-y-4">
      <Panel title={title} description={`Server calculation · SLO v${indicator.configVersion}`}
        actions={<Pill tone={indicator.pages ? 'critical' : 'good'}>{indicator.pages ? 'Pages' : 'No page'}</Pill>}>
        {reason ? <p className="mb-4 text-sm text-muted-foreground">{reason}</p> : null}
        <IndicatorHeadline ind={indicator} />
        <SideSignals ind={indicator} />
      </Panel>
      {routeRows.length ? (
        <Panel title="Blast radius by route" description={`${affected} of ${routeRows.length} routes recorded user-visible failures.`}>
          <div className="overflow-x-auto">
            <table className="w-full min-w-[450px] text-sm">
              <caption className="sr-only">User-visible failures and raw failed attempts by route</caption>
              <thead><tr className="border-b text-left text-xs text-muted-foreground">
                <th scope="col" className="py-2 pr-3">Route</th>
                <th scope="col" className="px-3 py-2 text-right">Failed / visible</th>
                <th scope="col" className="px-3 py-2 text-right">User error rate</th>
                <th scope="col" className="py-2 pl-3 text-right">Raw failed attempts</th>
              </tr></thead>
              <tbody>{routeRows.map(([route, counts]) => (
                <tr key={route} className="border-b last:border-0">
                  <th scope="row" className="py-2 pr-3 text-left font-mono text-xs font-medium">{route || 'Unknown route'}</th>
                  <td className="px-3 py-2 text-right tabular">{int(counts.visibleErrors)} / {int(counts.visible)}</td>
                  <td className="px-3 py-2 text-right tabular">{rate(counts.visible ? counts.visibleErrors / counts.visible : null)}</td>
                  <td className="py-2 pl-3 text-right tabular">{int(counts.rawErrors)}</td>
                </tr>
              ))}</tbody>
            </table>
          </div>
          <p className="mt-3 text-xs text-muted-foreground">Visible counts use the selected SLO exclusions. Raw failures include retries and other excluded rows. Request counts do not identify unique users.</p>
        </Panel>
      ) : null}
      <Panel title="Request exclusions"><ExclusionTable ind={indicator} /></Panel>
      <Panel title="Two-window burn ladder"><BurnLadder ind={indicator} /></Panel>
    </div>
  )
}
