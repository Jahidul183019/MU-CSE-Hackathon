// Domain types shared by the UI and the API client.
//
// They follow the record shapes in statement Section 10 and the plan's data model
// (FINAL_PLAN.md section 12). When M1 publishes api/openapi.yaml, generate the client
// types with openapi-typescript and replace this file; the field meanings stay the same.

export type IsoTime = string

export type Role = 'sre' | 'platform' | 'owner' | 'manager'
export type AutonomyLevel = 'L0' | 'L1' | 'L2' | 'L3'
export type Severity = 'SEV-1' | 'SEV-2' | 'SEV-3' | 'UNATTRIBUTED'
export type IncidentStatus =
  | 'DETECTED'
  | 'ATTRIBUTING'
  | 'ATTRIBUTED'
  | 'NEEDS_REVIEW'
  | 'PLANNING'
  | 'AWAITING_APPROVAL'
  | 'EXECUTING'
  | 'VERIFYING'
  | 'RESOLVED'
  | 'ESCALATED'

/** Who made a decision: the agent proposes, code checks, a human decides. */
export type DecisionSource = 'agent' | 'rules' | 'human' | 'system'

export type BurnPolicy = 'assume_held' | 'clean_prior'

// ---------- Configuration ----------

export interface ExclusionRule {
  id: 'canary-route' | 'mesh-local-rate-limit' | 'retried-attempt'
  label: string
  match: string
  enabled: boolean
}

export interface BurnTierConfig {
  tier: number
  long: string
  short: string
  longSeconds: number
  shortSeconds: number
  factor: number
}

export interface SloConfig {
  service: string
  objective: number
  windowDays: number
  exclusions: ExclusionRule[]
  ladder: BurnTierConfig[]
  burnPolicy: BurnPolicy
  humanChangeHoldMinutes: number
  emergencyPattern: string
  version: number
  updatedAt: IsoTime
  updatedBy: string
}

// ---------- Observe (R1) ----------

export interface ExclusionResult {
  ruleId: ExclusionRule['id']
  label: string
  match: string
  enabled: boolean
  removed: number
  /** User-visible error rate if this rule alone were switched off. */
  errorRateWithout: number
}

export interface BurnWindow {
  label: string
  seconds: number
  errorRate: number
  burn: number
}

export interface BurnTierResult {
  tier: number
  factor: number
  long: BurnWindow
  short: BurnWindow
  fires: boolean
}

export interface IndicatorPoint {
  /** Seconds from the window start */
  t: number
  at: IsoTime
  visibleErrorRate: number
  rawErrorRate: number
}

export interface Indicator {
  service: string
  measuredAt: string
  window: { start: IsoTime; end: IsoTime; seconds: number }
  objective: number
  allowedErrorRate: number
  requests: { raw: number; rawErrors: number; visible: number; visibleErrors: number }
  rawErrorRate: number
  visibleErrorRate: number
  sli: number
  exclusions: ExclusionResult[]
  singleWindowBurn: number
  tiers: BurnTierResult[]
  pageThreshold: number
  pages: boolean
  burnPolicy: BurnPolicy
  budget: { total: number; consumed: number; consumedFraction: number; remainingFraction: number }
  canaryHealth: { requests: number; errors: number } | null
  shedRate: number | null
  retryAmplification: { attempts: number; requests: number; failedAttemptRate: number; attemptsPerFailedRequest: number; loadAmplification: number } | null
  latency: { p50: number | null; p95: number | null; p99: number | null }
  series: IndicatorPoint[]
  computedAt: IsoTime
  configVersion: number
}

// ---------- Evidence ----------

export type EvidenceKind = 'metric' | 'log' | 'span' | 'revision'

export interface MetricSeries {
  id: string
  name: string
  labels: Record<string, string>
  window_start: IsoTime
  window_end: IsoTime
  value: number
}

export interface LogLine {
  id: string
  timestamp: IsoTime
  service: string
  level: string
  message: string
  trace_id: string | null
  response_flags?: string | null
  upstream_cluster?: string | null
  request_id?: string | null
  reporter?: string | null
}

export interface TraceSpan {
  id: string
  trace_id: string
  span_id: string
  parent_span_id: string | null
  service: string
  span_kind: string
  status_code: string
  attributes: Record<string, unknown>
}

export interface ConfigRevision {
  id: string
  repository: string
  path: string
  object_kind: string
  object_name: string
  field: string
  previous_value: string
  current_value: string
  commit_sha: string
  author: string
  committed_at: IsoTime
  merged_at?: IsoTime
  synced_at?: IsoTime
  merged_by?: string
  message: string
  is_emergency: boolean
}

export interface EvidenceBundle {
  metrics: MetricSeries[]
  logs: LogLine[]
  spans: TraceSpan[]
  revisions: ConfigRevision[]
}

export interface EvidenceRef {
  kind: EvidenceKind
  id: string
  note: string
}

// ---------- Attribute (R2) ----------

export interface FieldChange {
  field: string
  previousValue: string
  currentValue: string
  role: string
}

export interface Attribution {
  state: 'attributed' | 'declined'
  source: DecisionSource
  decision: 'pending' | 'confirmed' | 'corrected' | 'rejected'
  object: string | null
  changes: FieldChange[]
  changeEvent: { commit: string; author: string; committedAt: IsoTime; message: string; liveAt: IsoTime } | null
  mechanism: { flag: string; reporter: string; label: string; distinguishingMetric: string | null }
  summary: string
  prosecution: EvidenceRef[]
  defence: EvidenceRef[]
  ruledOut: { candidate: string; reason: string }[]
  missing: string[]
  question: string | null
  unknowns: string[]
}

// ---------- Decide (R3, R4) ----------

export interface BlastRadius {
  services: string[]
  routes: { route: string; requests: number; errors: number; errorRate: number }[]
  userVisibleRequests: number
  userVisibleErrors: number
  internalErrorRate: number
  userVisibleErrorRate: number
  subset: string | null
}

export type GuardOutcome = 'PASS' | 'HOLD' | 'REFUSE'

export interface GuardResult {
  guard:
    | 'human-recency'
    | 'emergency-record'
    | 'self-heal-owner'
    | 'sync-window'
    | 'idempotency'
    | 'blast-radius'
    | 'autonomy-level'
    | 'approval'
  label: string
  outcome: GuardOutcome
  reason: string
  evidence?: string
}

export type LadderLevel =
  | 'retry_with_backoff'
  | 'refresh'
  | 'circuit_break'
  | 'fall_back'
  | 'roll_back'
  | 'quarantine'
  | 'escalate'

export interface PlanAction {
  id: string
  ladderLevel: LadderLevel
  title: string
  target: string
  change: string | null
  idempotency: 'idempotent' | 'non-idempotent' | 'irreversible'
  reversible: boolean
  reversibility: string
  blastRadius: string
  requiredAutonomy: AutonomyLevel
  guards: GuardResult[]
  verdict: 'auto' | 'needs-approval' | 'refused'
  verdictReason: string
  approval: { state: 'none' | 'requested' | 'approved' | 'rejected'; by?: string; role?: Role; at?: IsoTime; note?: string }
  execution: { state: 'not-run' | 'executed' | 'failed'; at?: IsoTime; by?: string; before?: string; after?: string; idempotencyKey?: string; replays: number } | null
}

export interface RemediationPlan {
  id: string
  createdAt: IsoTime
  actions: PlanAction[]
  editedBy?: string
}

// ---------- Verify / close (R5, R6) ----------

export interface Verification {
  at: IsoTime
  causeRemoved: boolean
  symptomResolved: boolean
  errorRateAfter: number
  note: string
}

export interface Closure {
  at: IsoTime
  by: string
  role: Role
  budgetConsumed: number
  budgetConsumedFraction: number
  note: string
}

// ---------- Agent (R15, R16) ----------

export interface AgentStep {
  n: number
  role: 'triage' | 'attribution' | 'planner' | 'critic'
  tool: string
  args: Record<string, unknown>
  inputDigest: string
  reasoning: string
  result: string
  guardrail: { layer: 'input' | 'tool' | 'output' | 'policy' | 'budget'; outcome: 'pass' | 'flag' | 'reject'; note: string } | null
  durationMs: number
  tokens: number
}

export interface AgentRun {
  adapter: 'llm' | 'rules' | 'fault'
  model: string | null
  status: 'running' | 'completed' | 'stopped' | 'escalated'
  steps: AgentStep[]
  budget: { steps: number; maxSteps: number; tokens: number; maxTokens: number }
}

// ---------- Incident ----------

export interface HistoryEvent {
  id: string
  entityId: string
  type: string
  at: IsoTime
  actor: string
  source: DecisionSource
  note: string
  data?: Record<string, unknown>
}

export interface IncidentSummary {
  id: string
  scenarioId: string
  title: string
  service: string
  severity: Severity
  severityReason: string
  status: IncidentStatus
  detectedAt: IsoTime
  updatedAt: IsoTime
  burn: number | null
  visibleErrorRate: number | null
  budgetConsumedFraction: number | null
  cause: string | null
}

export interface Incident extends IncidentSummary {
  burn: number
  visibleErrorRate: number
  budgetConsumedFraction: number
  summary: string
  indicator: Indicator
  attribution: Attribution
  blastRadius: BlastRadius
  plan: RemediationPlan | null
  verification: Verification | null
  closure: Closure | null
  history: HistoryEvent[]
  agent: AgentRun
  evidence: EvidenceBundle
  version: number
}

// ---------- Platform ----------

export interface ScenarioInfo {
  id: string
  title: string
  summary: string
  requirements: string[]
  decisions: number[]
  reading: string
  available: boolean
}

export interface PlatformStatus {
  mode: 'preview' | 'live'
  instance: string
  apiHealthy: boolean
  storeReachable: boolean
  worker: { state: 'up' | 'down' | 'unknown'; heartbeatAgeSeconds: number | null; queueDepth: number | null }
  reasoning: { adapter: 'llm' | 'rules' | 'fault' | 'recorded' | 'off'; breaker: 'closed' | 'open' | 'half-open' | 'unknown' }
  killSwitch: boolean | null
  autonomy: AutonomyLevel | null
}

export interface ApiErrorBody {
  error: string
  message: string
  detail?: string
}

export interface ActionResult {
  replayed: boolean
  incident: Incident
}
