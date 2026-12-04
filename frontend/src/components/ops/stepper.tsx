import { motion } from 'motion/react'
import { Check, X } from 'lucide-react'
import type { IncidentStatus } from '@/api/types'
import { cn } from '@/lib/utils'

const STAGES = ['Observe', 'Correlate', 'Attribute', 'Decide', 'Remediate', 'Verify', 'Close'] as const

/** Index of the stage the incident is in, and whether the chain stopped there. */
function position(status: IncidentStatus): { at: number; stopped: 'review' | 'escalated' | null } {
  switch (status) {
    case 'DETECTED':
      return { at: 0, stopped: null }
    case 'ATTRIBUTING':
      return { at: 1, stopped: null }
    case 'ATTRIBUTED':
      return { at: 3, stopped: null }
    case 'NEEDS_REVIEW':
      return { at: 2, stopped: 'review' }
    case 'PLANNING':
      return { at: 3, stopped: null }
    case 'AWAITING_APPROVAL':
      return { at: 4, stopped: 'review' }
    case 'EXECUTING':
      return { at: 4, stopped: null }
    case 'VERIFYING':
      return { at: 5, stopped: null }
    case 'RESOLVED':
      return { at: 7, stopped: null }
    case 'ESCALATED':
      return { at: 4, stopped: 'escalated' }
  }
}

export function StageStepper({ status, escalatedAt }: { status: IncidentStatus; escalatedAt?: number }) {
  const p = position(status)
  const at = status === 'ESCALATED' && escalatedAt !== undefined ? escalatedAt : p.at
  return (
    <ol className="grid grid-cols-7 gap-1.5" aria-label={`Lifecycle stage: ${status.replace(/_/g, ' ').toLowerCase()}`}>
      {STAGES.map((label, i) => {
        const done = i < at
        const current = i === at && at < STAGES.length
        const stopHere = current ? p.stopped : null
        return (
          <li key={label} className="min-w-0" aria-current={current ? 'step' : undefined}>
            <div className="h-1 overflow-hidden rounded-full bg-muted">
              <motion.div
                className={cn('h-full origin-left rounded-full', stopHere === 'escalated' ? 'bg-critical' : stopHere === 'review' ? 'bg-warning' : current ? 'bg-info' : 'bg-foreground')}
                initial={false}
                animate={{ scaleX: done || current ? 1 : 0 }}
                transition={{ duration: 0.3, ease: [0.2, 0, 0, 1] }}
              />
            </div>
            <div className="mt-2 flex items-center gap-1 text-xs">
              {done ? <Check className="size-3 shrink-0 text-muted-foreground" aria-hidden /> : stopHere === 'escalated' ? <X className="size-3 shrink-0 text-critical" aria-hidden /> : null}
              <span className={cn('truncate', done ? 'text-muted-foreground' : current ? 'font-medium text-foreground' : 'text-faint')}>{label}</span>
            </div>
            {stopHere ? <div className={cn('truncate text-[11px]', stopHere === 'review' ? 'text-warning' : 'text-critical')}>{stopHere === 'review' ? 'Waiting for a human' : 'Escalated'}</div> : current ? <div className="truncate text-[11px] text-info">In progress</div> : null}
          </li>
        )
      })}
    </ol>
  )
}
