import { Suspense, useEffect, useState } from 'react'
import { motion, useReducedMotion } from 'motion/react'
import { Link, matchPath, NavLink, Outlet, useLocation } from 'react-router'
import { Activity, ChevronDown, ClipboardList, Cpu, DatabaseZap, FlaskConical, HeartPulse, LayoutGrid, Menu, Microscope, Moon, OctagonX, SlidersHorizontal, Sun } from 'lucide-react'
import { backendRoles } from '@/api/backend'
import type { AutonomyLevel, Role } from '@/api/types'
import { getLastInstance } from '@/api/client'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { LoadingRows } from '@/components/ops/panel'
import { bstTime } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useBackendUsers, useIncidents, useOpsMutation, useStatus } from './queries'
import { DEMO_USERS, useSession } from './session'
import { ErrorBoundary } from './error-boundary'

const NAV = [
  { to: '/overview', label: 'Overview', icon: LayoutGrid, end: true },
  { to: '/incidents', label: 'Incidents', icon: Activity },
  { to: '/lab', label: 'Scenario Lab', icon: FlaskConical },
  { to: '/advanced', label: 'Advanced analysis', icon: Microscope },
  { to: '/live', label: 'Live data', icon: DatabaseZap },
  { to: '/concurrency', label: 'Concurrency lab', icon: Cpu },
  { to: '/slo', label: 'SLO and policy', icon: SlidersHorizontal },
  { to: '/audit', label: 'Audit log', icon: ClipboardList },
  { to: '/platform', label: 'Platform health', icon: HeartPulse },
]

const AUTONOMY: { value: AutonomyLevel; label: string; hint: string }[] = [
  { value: 'L0', label: 'L0 Observe', hint: 'Read telemetry and explain' },
  { value: 'L1', label: 'L1 Suggest', hint: 'Propose; a human confirms each step' },
  { value: 'L2', label: 'L2 Act with approval', hint: 'Execute after a named human approves' },
  { value: 'L3', label: 'L3 Act within guardrails', hint: 'Execute idempotent, reversible, allowlisted actions' },
]

/** Two leaves and a bud, the tea plucking standard; the same asset is the browser favicon. */
export function Mark({ className = 'size-7' }: { className?: string }) {
  return <img src="/favicon.svg" alt="" aria-hidden="true" width={32} height={32} className={className} />
}

function Clock() {
  const [now, setNow] = useState(() => new Date().toISOString())
  useEffect(() => {
    const t = setInterval(() => setNow(new Date().toISOString()), 1000)
    return () => clearInterval(t)
  }, [])
  return (
    <span className="font-mono text-xs text-muted-foreground tabular" aria-label="Current time in Bangladesh Standard Time">
      {bstTime(now)} BST
    </span>
  )
}

function initials(name: string) {
  // "Rahim (SRE on-call)" -> "R": the role in brackets is not part of the name.
  return name
    .replace(/\(.*?\)/g, '')
    .split(/\s+/)
    .filter((w) => /^\p{L}/u.test(w))
    .map((w) => w[0].toUpperCase())
    .join('')
    .slice(0, 2)
}

export function AppLayout() {
  const reduceMotion = useReducedMotion()
  const { api, role, setRole, actor, theme, toggleTheme } = useSession()
  const status = useStatus()
  const incidents = useIncidents()
  const location = useLocation()
  const currentSection = NAV.find(({ to, end }) => matchPath({ path: to, end: end ?? false }, location.pathname))
  const open = incidents.data?.filter((i) => i.status !== 'RESOLVED').length ?? 0
  const kill = useOpsMutation((on: boolean) => api.setKillSwitch(on, actor), (_, on) => (on ? (api.mode === 'live' ? 'Simulated remediation paused' : 'Kill switch on: every incident dropped to L0') : 'Kill switch released'))
  const autonomy = useOpsMutation((l: AutonomyLevel) => api.setAutonomy(l, actor), (_, l) => `Autonomy set to ${l}`)
  const killOn = status.data?.killSwitch ?? false
  const level = killOn ? 'L0' : (status.data?.autonomy ?? 'L1')
  const instance = api.mode === 'live' ? (getLastInstance() ?? status.data?.instance ?? 'api') : null
  const users = useBackendUsers()
  const roleName = (r: Role) => api.mode === 'preview'
    ? DEMO_USERS[r].name
    : users.data?.find((entry) => entry.role === backendRoles[r])?.name ?? DEMO_USERS[r].title
  const user = { ...DEMO_USERS[role], name: roleName(role) }

  useEffect(() => {
    document.getElementById('main')?.focus({ preventScroll: true })
  }, [location.pathname])

  return (
    <div className="flex min-h-dvh flex-col lg:grid lg:grid-cols-[12.5rem_minmax(0,1fr)] lg:grid-rows-[3.5rem_auto_1fr]">
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-50 focus:rounded-md focus:border focus:bg-card focus:px-3 focus:py-2 focus:text-sm">
        Skip to content
      </a>

      <header className="sticky top-0 z-40 border-b bg-surface/95 backdrop-blur-md lg:col-span-2 lg:row-start-1">
        <div className="mx-auto flex min-h-14 w-full flex-col gap-2 px-4 py-2 sm:px-6 lg:flex-row lg:items-center lg:justify-between">
          <div className="flex min-w-0 items-center justify-between gap-2 lg:justify-start">
            <Link to="/" className="flex min-w-0 items-center gap-2 rounded-md text-foreground" aria-label="CHA-BAGAN OPS AI home">
              <Mark className="size-7 shrink-0" />
              <span className="app-title truncate font-display text-sm font-semibold tracking-tight italic">CHA-BAGAN OPS AI</span>
            </Link>
            <svg viewBox="0 0 24 24" className="hidden size-5 shrink-0 text-border xl:block" aria-hidden>
              <path d="M16 3 8 21" stroke="currentColor" strokeWidth="1.25" fill="none" />
            </svg>
            <div className="flex shrink-0 items-center gap-2">
              <span className="hidden text-sm xl:inline">payments-api</span>
              <Tooltip>
                <TooltipTrigger asChild>
                  <span className="inline-flex h-[22px] shrink-0 items-center gap-1.5 rounded-full border bg-card px-1.5 text-xs text-muted-foreground sm:px-2">
                    <span className={cn('size-1.5 rounded-full', instance ? 'bg-good' : 'bg-info')} aria-hidden />
                    <span className="max-w-24 truncate sm:max-w-40">{instance ? `Live · ${instance}` : 'Preview'}</span>
                  </span>
                </TooltipTrigger>
                <TooltipContent className="max-w-xs">
                  {instance
                    ? 'Connected to the platform API. The instance is the replica that answered the last request.'
                    : 'Fixture preview. In automatic mode, the console uses the live API on page load if it reports ready.'}
                </TooltipContent>
              </Tooltip>
            </div>
          </div>

          <div className="flex min-w-0 items-center gap-1.5 sm:gap-2">
            {api.mode === 'preview' ? (
              <>
                <label htmlFor="autonomy" className="sr-only">
                  Autonomy
                </label>
                <Select value={level} onValueChange={(v) => autonomy.mutate(v as AutonomyLevel)} disabled={killOn}>
                  <SelectTrigger id="autonomy" size="sm" aria-label="Autonomy" className="h-8 min-w-0 gap-2 rounded-md bg-card px-2.5 text-[13px] shadow-none">
                    <SelectValue>
                      <span className="hidden text-muted-foreground lg:inline">Autonomy</span>
                    <span className="truncate font-medium">{AUTONOMY.find((a) => a.value === level)?.label}</span>
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent align="end">
                    {AUTONOMY.map((a) => (
                      <SelectItem key={a.value} value={a.value}>
                        <span className="flex flex-col items-start">
                          <span>{a.label}</span>
                          <span className="text-xs text-muted-foreground">{a.hint}</span>
                        </span>
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>

                <label
                  className={cn(
                    'flex h-8 shrink-0 cursor-pointer items-center gap-2 rounded-md border pr-1.5 pl-2.5 text-[13px] transition-colors',
                    killOn ? 'border-critical/40 bg-critical-soft text-critical' : 'bg-card text-muted-foreground hover:text-foreground',
                  )}
                >
                  <OctagonX className="size-3.5" aria-hidden />
                  <span className="hidden md:inline">Kill switch</span>
                  <Switch checked={killOn} onCheckedChange={(v) => kill.mutate(v)} aria-label="Kill switch: drop every incident to L0" />
                </label>

                <span className="mx-1 hidden h-5 w-px bg-border sm:block" aria-hidden />
              </>
            ) : null}

            {api.mode === 'live' && status.data?.autonomy ? (
              <label className="flex h-8 min-w-0 max-w-fit items-center gap-2 rounded-md border bg-card px-2 text-[13px]">
                <span className="hidden lg:inline">Agent autonomy</span>
                <select aria-label="Agent autonomy" className="min-w-0 truncate bg-card font-medium" value={level}
                  disabled={killOn || autonomy.isPending || (role !== 'sre' && role !== 'platform')}
                  onChange={(e) => autonomy.mutate(e.target.value as AutonomyLevel)}>
                  {AUTONOMY.map((item) => <option key={item.value} value={item.value}>{item.label}</option>)}
                </select>
              </label>
            ) : null}
            {api.mode === 'live' && status.data?.killSwitch != null ? (
              <label className={cn('flex h-8 shrink-0 items-center gap-2 rounded-md border px-2 text-[13px]', killOn ? 'border-critical/40 bg-critical-soft text-critical' : 'bg-card text-muted-foreground')}>
                <OctagonX className="size-3.5" aria-hidden />
                <span className="hidden md:inline">Kill switch</span>
                <Switch checked={killOn} disabled={kill.isPending || (role !== 'sre' && role !== 'platform')} onCheckedChange={(v) => kill.mutate(v)} aria-label="Pause simulated remediation" />
              </label>
            ) : null}
            <label htmlFor="role" className="sr-only">
              Acting as
            </label>
            <Select value={role} onValueChange={(v) => setRole(v as Role)}>
              <SelectTrigger
                id="role"
                size="sm"
                aria-label={`Acting as ${user.name}, ${user.title}`}
                className="h-8 shrink-0 gap-2 rounded-md border-transparent bg-transparent pr-2 pl-1 text-[13px] shadow-none hover:bg-muted"
              >
                <SelectValue>
                  <span className="flex size-6 items-center justify-center rounded-full bg-primary text-[10px] font-semibold text-primary-foreground">{initials(user.name)}</span>
                  <span className="hidden flex-col items-start leading-tight xl:flex">
                    <span className="font-medium">{user.name}</span>
                  </span>
                </SelectValue>
              </SelectTrigger>
              <SelectContent align="end" className="w-72">
                {(Object.keys(DEMO_USERS) as Role[]).map((r) => (
                  <SelectItem key={r} value={r}>
                    <span className="flex flex-col items-start">
                      <span>
                        {roleName(r)} <span className="text-muted-foreground">· {DEMO_USERS[r].title}</span>
                      </span>
                      <span className="text-xs text-muted-foreground">{DEMO_USERS[r].can}</span>
                    </span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>

            <Button variant="ghost" size="icon" onClick={toggleTheme} aria-label={theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'} className="ml-auto shrink-0 text-muted-foreground">
              {theme === 'dark' ? <Sun /> : <Moon />}
            </Button>
          </div>
        </div>

      </header>

      <nav aria-label="Primary" className="border-b bg-surface lg:sticky lg:top-14 lg:col-start-1 lg:row-span-2 lg:row-start-2 lg:flex lg:h-[calc(100dvh-3.5rem)] lg:self-start lg:border-r lg:border-b-0">
          <div className="flex items-center px-4 py-1.5 lg:hidden">
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="outline" aria-label={`Navigation menu, current section: ${currentSection?.label ?? 'Console'}`}>
                  <Menu aria-hidden />
                  {currentSection?.label ?? 'Console'}
                  <ChevronDown aria-hidden className="size-3 text-muted-foreground" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent className="w-52">
                {NAV.map(({ to, label, end, icon: Icon }) => (
                  <DropdownMenuItem key={to} asChild className="min-h-9 cursor-pointer gap-2 px-2">
                    <NavLink to={to} end={end} className={({ isActive }) => isActive ? 'bg-accent font-medium text-accent-foreground' : undefined}>
                      <Icon aria-hidden />
                      {label}
                      {to === '/incidents' && open > 0 ? (
                        <span className="ml-auto font-mono text-xs text-muted-foreground" aria-label={`${open} open`}>{open}</span>
                      ) : null}
                    </NavLink>
                  </DropdownMenuItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
          <div className="hidden min-h-0 flex-1 flex-col gap-1 overflow-y-auto p-3 lg:flex">
            {NAV.map(({ to, label, end, icon: Icon }) => (
              <NavLink
                key={to}
                to={to}
                end={end}
                className={({ isActive }) => cn(
                  'flex min-h-10 shrink-0 items-center gap-2.5 rounded-md px-3 text-[13px] font-medium transition-colors',
                  isActive ? 'bg-accent text-accent-foreground' : 'text-muted-foreground hover:bg-muted hover:text-foreground',
                )}
              >
                <Icon className="size-4 shrink-0" aria-hidden />
                {label}
                {to === '/incidents' && open > 0 ? (
                  <span className="ml-auto rounded-full bg-surface-raised px-1.5 font-mono text-[11px] text-foreground tabular" aria-label={`${open} open`}>
                    {open}
                  </span>
                ) : null}
              </NavLink>
            ))}
            <div className="mt-auto border-t px-3 pt-3">
              <Clock />
            </div>
          </div>
      </nav>

      {killOn ? (
        <div role="status" className="border-b border-critical/25 bg-critical-soft lg:col-start-2 lg:row-start-2">
          <p className="mx-auto flex max-w-[1280px] items-center gap-2 px-4 py-2 text-[13px] text-critical sm:px-6">
            <OctagonX className="size-4 shrink-0" aria-hidden />
            {api.mode === 'live' ? 'Kill switch is on. Simulated remediation is paused.' : 'Kill switch is on. The agent only observes and explains (L0); no action runs until a human releases it.'}
          </p>
        </div>
      ) : null}

      <main id="main" tabIndex={-1} className="mx-auto w-full max-w-[1280px] flex-1 px-4 pt-8 pb-16 outline-none sm:px-6 lg:col-start-2 lg:row-start-3">
        <ErrorBoundary key={location.pathname}>
          <Suspense fallback={<LoadingRows rows={6} />}>
            <motion.div key={location.pathname} initial={reduceMotion ? false : { opacity: 0 }} animate={{ opacity: 1 }} transition={{ duration: reduceMotion ? 0 : 0.15 }}>
              <Outlet />
            </motion.div>
          </Suspense>
        </ErrorBoundary>
      </main>
    </div>
  )
}
