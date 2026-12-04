import { useRef } from 'react'
import { Link, useNavigate } from 'react-router'
import { motion, type Variants } from 'motion/react'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import type { Role } from '@/api/types'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { PHOTOS, PhotoCredit, type PhotoKey } from '@/components/ops/photo'
import { Mark } from '@/app/layout'
import { useIncidents, useOpsMutation, useStatus } from '@/app/queries'
import { DEMO_USERS, useSession } from '@/app/session'

// Apple-style product page: a sticky product bar, a hero photograph, a highlights carousel,
// a dark numbers section and one closing call to action. Light only, like the reference.
const BLUE = 'bg-[#0071e3] text-white hover:bg-[#0077ed]'
const pill = 'inline-flex items-center justify-center gap-1.5 rounded-full font-normal transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[#0071e3]'
const reveal: Variants = { hidden: { opacity: 0, y: 28 }, show: { opacity: 1, y: 0, transition: { duration: 0.8, ease: [0.22, 1, 0.36, 1] } } }
const inView = { initial: 'hidden', whileInView: 'show', viewport: { once: true, margin: '0px 0px -80px 0px' }, variants: reveal } as const

const HIGHLIGHTS: { photo: PhotoKey; position: string; eyebrow: string; title: string; body: string }[] = [
  { photo: 'pluckerFinlay', position: '50% 35%', eyebrow: 'Observe', title: 'Sees what your customers see.', body: 'The indicator is measured at the edge, with canary, shed and retried requests removed and counted. Not the dashboard’s version.' },
  { photo: 'pluckersSlope', position: '50% 45%', eyebrow: 'Attribute', title: 'Names the exact change.', body: 'Object, field, old and new value, and the commit that made it, with the metric, log and trace that prove it.' },
  { photo: 'leafCollection', position: '50% 30%', eyebrow: 'Decide', title: 'Eight guards. Checked in code.', body: 'Recent human changes, emergency fixes and self-healing controllers stop the agent before it touches anything.' },
  { photo: 'pluckersTerraces', position: '50% 50%', eyebrow: 'Verify', title: 'Closed only when it recovers.', body: 'Cause removed and symptom resolved are recorded separately, and a human closes the incident with the budget spent.' },
]

const NUMBERS: { value: string; label: string }[] = [
  { value: '4,260', label: 'failed payments counted at the edge in scenario A, out of 30,000' },
  { value: '8', label: 'safety checks evaluated, in order, before any action runs' },
  { value: '30 min', label: 'hold after a human changes an object; the agent waits for approval' },
  { value: '1', label: 'effect per action, however many times it is submitted' },
]

export function WelcomePage() {
  const { api, role, setRole, actor } = useSession()
  const navigate = useNavigate()
  const status = useStatus()
  const incidents = useIncidents()
  const open = incidents.data?.filter((i) => i.status !== 'RESOLVED').length ?? 0
  const track = useRef<HTMLDivElement>(null)
  const runA = useOpsMutation(
    () => api.injectScenario('A', actor),
    ({ incident }) => {
      if (!incident) return 'Scenario A did not page. See Scenario Lab for the live decision.'
      navigate(`/incidents/${incident.id}`)
      return `${incident.id} created from scenario A: ${incident.severity}`
    },
  )
  const scrollBy = (dir: 1 | -1) => track.current?.scrollBy({ left: dir * Math.min(420, track.current.clientWidth * 0.8), behavior: 'smooth' })
  const hero = PHOTOS.pluckerFinlay
  const worker = PHOTOS.leafCollection

  return (
    <div className="min-h-dvh bg-white font-[-apple-system,BlinkMacSystemFont,'SF_Pro_Display','Inter_Variable',sans-serif] text-[#1d1d1f] antialiased">
      {/* One sticky header, aligned to the hero photograph's edges */}
      <header className="sticky top-0 z-40 border-b border-[#d2d2d7]/70 bg-white/80 backdrop-blur-xl backdrop-saturate-150">
        <div className="mx-auto flex h-14 max-w-[1280px] items-center gap-6 px-4 sm:px-8">
          <Link to="/" aria-label="CHA-BAGAN OPS AI home" className="flex shrink-0 items-center gap-2.5 rounded-md focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[#0071e3]">
            <Mark className="size-7" />
            <span className="text-[15px] font-semibold tracking-tight">CHA-BAGAN OPS AI</span>
          </Link>
          <nav aria-label="Page sections" className="ml-auto flex items-center gap-6 text-[13px] text-[#1d1d1f]/75">
            {[
              ['#highlights', 'Highlights'],
              ['#numbers', 'By the numbers'],
              ['#garden', 'Why a garden'],
            ].map(([href, label]) => (
              <a key={href} href={href} className="hidden transition-colors hover:text-[#1d1d1f] lg:inline">
                {label}
              </a>
            ))}
            <span className="hidden h-4 w-px bg-[#d2d2d7] lg:block" aria-hidden />
            <Link to="/lab" className="hidden transition-colors hover:text-[#1d1d1f] md:inline">
              Scenario Lab
            </Link>
            <Link to="/overview" className={`${pill} ${BLUE} h-8 shrink-0 px-4 text-[13px]`}>
              Open console
            </Link>
          </nav>
        </div>
      </header>

      <main id="main">
        {/* Hero */}
        <section className="bg-[linear-gradient(180deg,#e7f1ea_0%,#f5f5f7_100%)] pb-20">
          <div className="mx-auto max-w-[1280px] px-4 pt-8 sm:px-8">
            <motion.div initial={{ opacity: 0, scale: 0.98 }} animate={{ opacity: 1, scale: 1 }} transition={{ duration: 1.1, ease: [0.22, 1, 0.36, 1] }} className="relative overflow-hidden rounded-[28px]">
              <img src={hero.src} srcSet={hero.srcSet} sizes="(min-width: 1280px) 1216px, 100vw" alt={hero.alt} fetchPriority="high" className="kenburns aspect-[16/9] w-full object-cover object-[50%_35%] sm:aspect-[21/9]" />
              <PhotoCredit photo="pluckerFinlay" className="absolute right-4 bottom-4 rounded-full bg-black/45 px-2.5 py-1 text-white/90 backdrop-blur" />
            </motion.div>
          </div>
          <div className="mx-auto max-w-[1024px] px-5 pt-14">
            <motion.h1 {...inView} className="text-[clamp(2rem,4vw,3rem)] font-semibold tracking-tight">
              CHA-BAGAN OPS AI
            </motion.h1>
            <motion.p
              {...inView}
              className="mt-1 bg-gradient-to-r from-[#0b3d2a] via-[#2f7a4f] to-[#8cc29a] bg-clip-text pb-2 text-[clamp(3.2rem,9vw,7.5rem)] leading-[1.02] font-semibold tracking-[-0.035em] text-transparent"
            >
              <span className="block">Find the change.</span>
              <span className="block">Fix it safely.</span>
            </motion.p>
            <motion.div {...inView} className="mt-8 grid gap-8 md:grid-cols-[1fr_auto] md:items-end">
              <p className="max-w-xl text-[clamp(1.05rem,1.8vw,1.3rem)] leading-snug font-medium text-[#6e6e73]">
                An agentic incident commander for <span className="text-[#1d1d1f]">Kolapata Pay’s payment mesh</span>. It reads the edge like a customer, proves which change broke it,
                and acts only inside guardrails a human can stop.
              </p>
              <div className="flex flex-col items-start gap-3">
                <form
                  className="flex flex-wrap items-center gap-2"
                  onSubmit={(e) => {
                    e.preventDefault()
                    navigate('/overview')
                  }}
                >
                  {api.mode === 'preview' ? (
                    <>
                      <label htmlFor="welcome-role" className="sr-only">
                        Act as
                      </label>
                      <Select value={role} onValueChange={(v) => setRole(v as Role)}>
                        <SelectTrigger id="welcome-role" className="h-11 rounded-full border-[#d2d2d7] bg-white px-4 text-[15px] shadow-none">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {(Object.keys(DEMO_USERS) as Role[]).map((r) => (
                            <SelectItem key={r} value={r}>
                              {DEMO_USERS[r].name}, {DEMO_USERS[r].title}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    </>
                  ) : null}
                  <button type="submit" className={`${pill} ${BLUE} h-11 px-5 text-[17px]`}>
                    Open console
                  </button>
                </form>
                {api.mode === 'preview' ? (
                  <button type="button" onClick={() => runA.mutate(undefined)} disabled={runA.isPending} className="inline-flex items-center gap-0.5 text-[17px] text-[#0066cc] hover:underline disabled:opacity-50">
                    Run scenario A <ChevronRight className="size-4" aria-hidden />
                  </button>
                ) : null}
              </div>
            </motion.div>
            <motion.ul {...inView} aria-label="Platform state" className="mt-10 flex flex-wrap gap-x-8 gap-y-2 text-sm text-[#6e6e73]">
              <li>
                <span className="font-semibold text-[#1d1d1f] tabular">{open}</span> open incident{open === 1 ? '' : 's'}
              </li>
              <li>
                Autonomy <span className="font-semibold text-[#1d1d1f]">{status.data?.killSwitch ? 'L0, kill switch on' : (status.data?.autonomy ?? 'Unavailable')}</span>
              </li>
              <li>{api.mode === 'live' ? 'Live platform API' : 'Running on the organiser fixtures'}</li>
            </motion.ul>
          </div>
        </section>

        {/* Highlights carousel */}
        <section id="highlights" className="scroll-mt-14 bg-[#f5f5f7] py-20">
          <div className="mx-auto max-w-[1024px] px-5">
            <motion.h2 {...inView} className="text-[clamp(2rem,4.5vw,3.5rem)] font-semibold tracking-tight">
              Get the highlights.
            </motion.h2>
          </div>
          <div ref={track} className="mt-10 flex snap-x snap-mandatory gap-5 overflow-x-auto scroll-smooth px-[max(1.25rem,calc((100vw-1024px)/2+1.25rem))] pb-4 [scrollbar-width:none]">
            {HIGHLIGHTS.map((h, i) => {
              const p = PHOTOS[h.photo]
              return (
                <motion.article
                  key={h.title}
                  initial={{ opacity: 0, y: 30 }}
                  whileInView={{ opacity: 1, y: 0 }}
                  viewport={{ once: true }}
                  transition={{ duration: 0.7, delay: i * 0.08, ease: [0.22, 1, 0.36, 1] }}
                  className="relative h-[34rem] w-[min(86vw,23rem)] shrink-0 snap-start overflow-hidden rounded-[28px] bg-black text-white"
                >
                  <img src={p.src} srcSet={p.srcSet} sizes="400px" alt={p.alt} loading="lazy" className="absolute inset-0 size-full object-cover transition-transform duration-[1600ms] hover:scale-105" style={{ objectPosition: h.position }} />
                  <div aria-hidden className="pointer-events-none absolute inset-0 bg-[linear-gradient(180deg,rgba(0,0,0,0.72)_0%,rgba(0,0,0,0.15)_45%,rgba(0,0,0,0.6)_100%)]" />
                  <div className="pointer-events-none relative flex h-full flex-col justify-between p-7">
                    <div>
                      <div className="text-sm font-semibold text-white/75">{h.eyebrow}</div>
                      <h3 className="mt-2 text-[28px] leading-tight font-semibold tracking-tight">{h.title}</h3>
                    </div>
                    <div>
                      <p className="text-[15px] leading-snug text-white/90">{h.body}</p>
                      <PhotoCredit photo={h.photo} className="pointer-events-auto mt-4 block text-white/65" />
                    </div>
                  </div>
                </motion.article>
              )
            })}
          </div>
          <div className="mx-auto mt-4 flex max-w-[1024px] justify-end gap-3 px-5">
            <button type="button" onClick={() => scrollBy(-1)} aria-label="Previous highlight" className="flex size-11 items-center justify-center rounded-full bg-[#e8e8ed] text-[#1d1d1f] transition-colors hover:bg-[#dfdfe3]">
              <ChevronLeft className="size-5" />
            </button>
            <button type="button" onClick={() => scrollBy(1)} aria-label="Next highlight" className="flex size-11 items-center justify-center rounded-full bg-[#e8e8ed] text-[#1d1d1f] transition-colors hover:bg-[#dfdfe3]">
              <ChevronRight className="size-5" />
            </button>
          </div>
        </section>

        {/* Numbers, dark */}
        <section id="numbers" className="scroll-mt-14 bg-black py-28 text-white">
          <div className="mx-auto max-w-[1024px] px-5">
            <motion.p {...inView} className="text-[clamp(1.2rem,2.2vw,1.6rem)] font-semibold text-[#86868b]">
              Scenario A, first five minutes.
            </motion.p>
            <motion.p {...inView} className="mt-2 bg-gradient-to-r from-[#8cc29a] via-[#f5d48a] to-[#ff8a5b] bg-clip-text text-[clamp(5rem,18vw,13rem)] leading-none font-semibold tracking-[-0.05em] text-transparent">
              142x
            </motion.p>
            <motion.p {...inView} className="mt-4 max-w-2xl text-[clamp(1.1rem,2vw,1.4rem)] leading-snug font-semibold text-[#86868b]">
              <span className="text-white">Burn rate on the user-visible indicator,</span> against a page threshold of 14.4x on two windows. In the canary scenario the dashboard reads
              14.2% failing while users see 0.07%, and the platform says which one to believe.
            </motion.p>
            <div className="mt-20 grid gap-x-10 gap-y-12 sm:grid-cols-2 lg:grid-cols-4">
              {NUMBERS.map((n, i) => (
                <motion.div key={n.label} initial={{ opacity: 0, y: 24 }} whileInView={{ opacity: 1, y: 0 }} viewport={{ once: true }} transition={{ duration: 0.7, delay: i * 0.1 }}>
                  <div className="text-[clamp(2.4rem,4vw,3.4rem)] font-semibold tracking-tight">{n.value}</div>
                  <p className="mt-2 text-[15px] leading-snug text-[#86868b]">{n.label}</p>
                </motion.div>
              ))}
            </div>
          </div>
        </section>

        {/* The garden */}
        <section id="garden" className="scroll-mt-14 bg-white py-28">
          <div className="mx-auto grid max-w-[1024px] items-center gap-12 px-5 md:grid-cols-2">
            <motion.div {...inView} className="overflow-hidden rounded-[28px]">
              <img src={worker.src} srcSet={worker.srcSet} sizes="(min-width: 1024px) 500px, 100vw" alt={worker.alt} loading="lazy" className="aspect-[4/5] w-full object-cover object-[50%_30%]" />
            </motion.div>
            <motion.div {...inView}>
              <p className="text-[17px] font-semibold text-[#2f7a4f]">Why a tea garden</p>
              <h2 className="mt-3 text-[clamp(2rem,4vw,3rem)] leading-[1.08] font-semibold tracking-tight">The sardar proposes. The people decide.</h2>
              <p className="mt-6 text-[19px] leading-relaxed text-[#6e6e73]">
                In a Sreemangal garden the sardar walks the rows, knows which section is struggling and why, and reports to the people who run the estate. Every kilo of leaf is weighed
                and written down.
              </p>
              <p className="mt-4 text-[19px] leading-relaxed text-[#6e6e73]">
                The agent here works the same way: it watches every row of the mesh, explains what it found with evidence, and records every decision. It never takes a decision that
                belongs to a person.
              </p>
              <PhotoCredit photo="leafCollection" className="mt-6 block text-[#86868b]" />
            </motion.div>
          </div>
        </section>

        {/* Closing */}
        <section className="bg-[#f5f5f7] py-28 text-center">
          <motion.div {...inView} className="mx-auto max-w-[760px] px-5">
            <h2 className="text-[clamp(2.2rem,5vw,3.8rem)] font-semibold tracking-tight">Ready when the pager is.</h2>
            <p className="mt-4 text-[19px] text-[#6e6e73]">Inject any of the eight baseline scenarios and watch the platform observe, attribute, decide and verify.</p>
            <div className="mt-8 flex flex-wrap items-center justify-center gap-4">
              <Link to="/lab" className={`${pill} ${BLUE} h-12 px-6 text-[17px]`}>
                Go to the Scenario Lab
              </Link>
              <Link to="/overview" className="inline-flex items-center gap-0.5 text-[17px] text-[#0066cc] hover:underline">
                See the console <ChevronRight className="size-4" aria-hidden />
              </Link>
            </div>
          </motion.div>
        </section>
      </main>

      <footer className="bg-[#f5f5f7] text-xs leading-relaxed text-[#6e6e73]">
        <div className="mx-auto max-w-[1024px] space-y-3 border-t border-[#d2d2d7] px-5 py-6">
          <p>Kolapata Pay is a fictional payments company created for the AI Builders Hackathon 2026. All telemetry comes from the organiser fixtures.</p>
          <p className="flex flex-col gap-1">
            <PhotoCredit photo="pluckerFinlay" />
            <PhotoCredit photo="pluckersSlope" />
            <PhotoCredit photo="leafCollection" />
            <PhotoCredit photo="pluckersTerraces" />
          </p>
          <p>CHA-BAGAN OPS AI · চা-বাগান অপস এআই</p>
        </div>
      </footer>
    </div>
  )
}
