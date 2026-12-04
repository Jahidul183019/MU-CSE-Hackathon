import type { ConfigRevision, HistoryEvent, MetricSeries, TraceSpan, IncidentStatus, IncidentSummary, Indicator, LogLine, Role, Severity } from './types'

export interface BackendObservation {
  indicator: Indicator
  routes?: Record<string, Indicator['requests']>
  fixture_logs?: LogLine[] | null
  fixture_evidence?: { metric_series?: MetricSeries[] | null; trace_spans?: TraceSpan[] | null; config_revisions?: ConfigRevision[] | null; controllers?: { name: string; self_heal: boolean }[]; remediation_attempt?: { at: string; action: string; target: string; applied_value: string; note: string } }
}

export interface BackendLogReading {
  adapter: string
  decided_by: 'ai' | 'rules'
  needs_review: boolean
  review_reasons: string[] | null
  reading: {
    failure_mode: string
    failing_caller: string
    constrained_callee: string
    rationale: string
    evidence_ids: string[] | null
    counter_evidence_ids: string[] | null
    injection_suspected_ids: string[] | null
  }
  fallback?: { reason: string; detail?: string }
  guardrails: GuardDecision[] | null
}

interface GuardDecision {
  layer: string
  rule: string
  result: string
  detail?: string
  source_ids?: string[]
}

export const backendRoles: Record<Role, string> = {
  sre: 'sre',
  platform: 'platform_engineer',
  owner: 'service_owner',
  manager: 'eng_manager',
}

export interface BackendUser {
  id: string
  name?: string
  role: string
}

export interface BackendIncident {
  id: string
  title: string
  service: string
  route?: string
  source: string
  scenario_id?: string
  severity: Severity
  status: IncidentStatus
  summary?: string
  escalation_reason?: string
  review_reason?: string
  labels?: Record<string, string>
  detected_at: string
  updated_at: string
  version: number
}

export interface BackendIncidentView {
  incident: BackendIncident
  allowed_next: IncidentStatus[] | null
  verifications: {
    id: number
    recovered: boolean
    cause_removed: boolean
    symptom_resolved: boolean
    reason?: string
    sli_after?: number
    recorded_at: string
    recorded_by: BackendUser
  }[] | null
  closures: {
    id: number
    recovery_note: string
    budget_consumed_failures: number
    budget_consumed_percent: number
    closed_at: string
    closed_by: BackendUser
    reopened_at?: string
  }[] | null
}

export interface BackendHistory {
  id: number
  incident_id?: string
  entity_id: string
  event_type: string
  actor: BackendUser
  at: string
  note?: string
  data?: Record<string, unknown>
}

export interface FixtureWorkflowInput {
  expected_version: number
  action_id?: string
  decision?: 'confirmed' | 'rejected' | 'approved'
  note?: string
}

export interface AttributionCause {
  object: string
  changes: ConfigRevision[]
  evidence: string[]
  adapter: string
  ruled_out?: string[]
}

export interface AttributionPreview {
  decision: {
    cause?: AttributionCause | null
    decline?: { reason: string; question: string } | null
    log_analysis: BackendLogReading
  }
}

export interface RecoveryPlan {
  id: string
  recommended_action?: string
  changes: ConfigRevision[] | null
  actions?: {
    id: string
    ladder_level: string
    target: string
    idempotency_class: string
    reversibility: string
    blast_radius: string
    safety: { verdict: string; results: { guard: string; verdict: string; reason: string }[] | null }
  }[]
  checks: string[] | null
  blocker?: { guard: string; reason: string; evidence?: { principal?: string; age_minutes?: number } }
  ruled_out?: string[] | null
}

export interface RecoveryPlanView {
  plan: RecoveryPlan
  twin: { action_id: string; pre_error_rate: number; predicted_error_rate: number; flap_expected: boolean; note: string }[] | null
}

export interface BlastRadius {
  scope: string
  isolated_pod?: string
  canary_route?: string
  journeys: string[] | null
  not_affected: string[] | null
  services: { service: string; role: string }[] | null
  severity: { reason: string }
}

export type FixtureWorkflowStep = 'attribution' | 'plans' | 'approvals' | 'actions'

export interface FixtureAgentInput {
  command: 'run' | 'approve' | 'takeover'
  expected_version: number
  route: string
  note: string
}

export type GuardrailCheck =
  | { scenario: 'Q'; reading: BackendLogReading; change_guardrails?: GuardDecision[] }
  | { scenario: 'R'; results: { id: string; guard: string; outcome: string }[] }

export interface VerificationInput {
  recovered?: boolean
  cause_removed?: boolean
  symptom_resolved?: boolean
  reason: string
  sli_after?: number
  expected_version: number
}

export interface ClosureInput {
  recovery_note: string
  budget_consumed_failures?: number
  budget_consumed_percent?: number
  expected_version: number
}

export function incidentSummary(row: BackendIncident): IncidentSummary {
  return {
    id: row.id, title: row.title, service: row.service, severity: row.severity, status: row.status,
    scenarioId: row.scenario_id ?? '', severityReason: row.review_reason ?? row.escalation_reason ?? '',
    detectedAt: row.detected_at, updatedAt: row.updated_at,
    // The current lifecycle API provides no detection telemetry on these records.
    burn: null, visibleErrorRate: null, budgetConsumedFraction: null, cause: null,
  }
}

export function historyEvent(row: BackendHistory): HistoryEvent {
  const role = row.actor.role
  return {
    id: String(row.id), entityId: row.incident_id || row.entity_id, type: row.event_type,
    at: row.at, actor: row.actor.name || row.actor.id, note: row.note ?? '', data: row.data,
    source: role === 'agent' ? 'agent' : Object.values(backendRoles).includes(role) ? 'human' : 'system',
  }
}
