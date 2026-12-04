import {
  AlertOctagon,
  AlertTriangle,
  Ban,
  Bot,
  CheckCircle2,
  CircleDashed,
  CircleDot,
  Clock3,
  Cog,
  Hand,
  Info,
  Loader2,
  ShieldCheck,
  UserRound,
  type LucideIcon,
} from 'lucide-react'
import type { DecisionSource, GuardOutcome, IncidentStatus, Severity } from '@/api/types'
import { cn } from '@/lib/utils'

type Tone = 'neutral' | 'good' | 'warning' | 'serious' | 'critical' | 'info' | 'brand'

const TONE: Record<Tone, string> = {
  neutral: 'bg-muted text-subtle',
  good: 'bg-good-soft text-good',
  warning: 'bg-warning-soft text-warning',
  serious: 'bg-serious-soft text-serious',
  critical: 'bg-critical-soft text-critical',
  info: 'bg-info-soft text-info',
  brand: 'bg-brand-soft text-brand',
}

const DOT: Record<Tone, string> = {
  neutral: 'bg-faint',
  good: 'bg-good',
  warning: 'bg-warning',
  serious: 'bg-serious',
  critical: 'bg-critical',
  info: 'bg-info',
  brand: 'bg-brand',
}

/** A quiet label chip. Tone fills it softly; `dot` swaps the fill for a neutral chip with a coloured dot. */
export function Pill({
  tone = 'neutral',
  icon: Icon,
  dot = false,
  children,
  className,
  title,
}: {
  tone?: Tone
  icon?: LucideIcon
  dot?: boolean
  children: React.ReactNode
  className?: string
  title?: string
}) {
  return (
    <span
      title={title}
      className={cn(
        'inline-flex h-[22px] items-center gap-1.5 rounded-[5px] px-1.5 text-xs font-medium whitespace-nowrap',
        dot ? 'border bg-card text-foreground' : TONE[tone],
        className,
      )}
    >
      {dot ? <span className={cn('size-1.5 shrink-0 rounded-full', DOT[tone])} aria-hidden /> : null}
      {Icon && !dot ? <Icon className="size-3 shrink-0" aria-hidden /> : null}
      {children}
    </span>
  )
}

const SEVERITY: Record<Severity, { tone: Tone; icon: LucideIcon; hint: string }> = {
  'SEV-1': { tone: 'critical', icon: AlertOctagon, hint: 'User-visible failures burning the budget above the page threshold' },
  'SEV-2': { tone: 'serious', icon: AlertTriangle, hint: 'Degradation confined to a subset' },
  'SEV-3': { tone: 'warning', icon: Info, hint: 'Anomaly with no measured user-visible impact' },
  UNATTRIBUTED: { tone: 'neutral', icon: CircleDashed, hint: 'Evidence does not support a specific cause' },
}

export function SeverityBadge({ severity, className }: { severity: Severity; className?: string }) {
  const s = SEVERITY[severity]
  return (
    <Pill tone={s.tone} className={cn('font-mono text-[11px] tracking-tight', className)} title={s.hint}>
      {severity}
    </Pill>
  )
}

const STATUS: Record<IncidentStatus, { tone: Tone; icon: LucideIcon; label: string }> = {
  DETECTED: { tone: 'info', icon: CircleDot, label: 'Detected' },
  ATTRIBUTING: { tone: 'info', icon: Loader2, label: 'Attributing' },
  ATTRIBUTED: { tone: 'info', icon: CircleDot, label: 'Attributed' },
  NEEDS_REVIEW: { tone: 'warning', icon: Hand, label: 'Needs review' },
  PLANNING: { tone: 'info', icon: Cog, label: 'Planning' },
  AWAITING_APPROVAL: { tone: 'warning', icon: Clock3, label: 'Awaiting approval' },
  EXECUTING: { tone: 'info', icon: Loader2, label: 'Executing' },
  VERIFYING: { tone: 'info', icon: Clock3, label: 'Verifying' },
  RESOLVED: { tone: 'good', icon: CheckCircle2, label: 'Resolved' },
  ESCALATED: { tone: 'critical', icon: AlertOctagon, label: 'Escalated' },
}

export function StatusBadge({ status, className }: { status: IncidentStatus; className?: string }) {
  const s = STATUS[status]
  return (
    <Pill tone={s.tone} dot className={className}>
      {s.label}
    </Pill>
  )
}

/** Who decided: the agent proposes, code checks, a human decides. */
const SOURCE: Record<DecisionSource, { tone: Tone; icon: LucideIcon; label: string }> = {
  agent: { tone: 'brand', icon: Bot, label: 'Sardar proposed' },
  rules: { tone: 'neutral', icon: ShieldCheck, label: 'Code checked' },
  human: { tone: 'info', icon: UserRound, label: 'Human decided' },
  system: { tone: 'neutral', icon: Cog, label: 'System' },
}

export function SourceBadge({ source, className }: { source: DecisionSource; className?: string }) {
  const s = SOURCE[source]
  return (
    <Pill dot tone={s.tone === 'brand' ? 'brand' : s.tone === 'info' ? 'info' : 'neutral'} className={className}>
      {s.label}
    </Pill>
  )
}

const GUARD: Record<GuardOutcome, { tone: Tone; icon: LucideIcon; label: string }> = {
  PASS: { tone: 'good', icon: CheckCircle2, label: 'Pass' },
  HOLD: { tone: 'warning', icon: Hand, label: 'Hold' },
  REFUSE: { tone: 'critical', icon: Ban, label: 'Refuse' },
}

export function GuardBadge({ outcome }: { outcome: GuardOutcome }) {
  const g = GUARD[outcome]
  return (
    <Pill tone={g.tone}>
      {g.label}
    </Pill>
  )
}

export type { Tone }
