import type { Indicator } from '@/api/types'
import { BurnLadder, ExclusionTable, IndicatorHeadline, SideSignals } from './observe'
import { Panel } from './panel'
import { Pill } from './badges'

export function LiveObservation({ indicator, title, reason }: { indicator: Indicator; title: string; reason?: string }) {
  return (
    <div className="min-w-0 space-y-4">
      <Panel title={title} description={`Server calculation · SLO v${indicator.configVersion}`}
        actions={<Pill tone={indicator.pages ? 'critical' : 'good'}>{indicator.pages ? 'Pages' : 'No page'}</Pill>}>
        {reason ? <p className="mb-4 text-sm text-muted-foreground">{reason}</p> : null}
        <IndicatorHeadline ind={indicator} />
        <SideSignals ind={indicator} />
      </Panel>
      <Panel title="Request exclusions"><ExclusionTable ind={indicator} /></Panel>
      <Panel title="Two-window burn ladder"><BurnLadder ind={indicator} /></Panel>
    </div>
  )
}
