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
  }
  fallback?: { reason: string; detail?: string }
  guardrails: { layer: string; rule: string; result: string; detail?: string }[] | null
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

export type FixtureWorkflowStep = 'attribution' | 'plans' | 'approvals' | 'actions'

export interface FixtureAgentInput {
  command: 'run' | 'approve' | 'takeover'
  expected_version: number
  route: string
  note: string
}

export type GuardrailCheck =
  | { scenario: 'Q'; reading: BackendLogReading }
  | { scenario: 'R'; results: { id: string; guard: string; outcome: string }[] }

export interface VerificationInput {
  recovered: boolean
  cause_removed: boolean
  symptom_resolved: boolean
  reason: string
  sli_after?: number
  expected_version: number
}

// A detector incident is verified by the server: it recomputes the indicator after the
// action. The note is the operator's comment only; nothing in it is trusted as a measurement.
export interface MeasuredVerificationInput {
  reason: string
  expected_version: number
}

// The server's verification (verify.Result). Labelled "simulated": the post-action
// telemetry comes from the world model, not a live cluster.
export interface BackendVerificationResult {
  label: string
  cause_removed: boolean
  symptom_resolved: boolean
  recovered: boolean
  pre_error_rate: number
  post_error_rate: number
  post_sli: number
  post_burn: number
  objective: number
  mechanism_counter?: string
  mechanism_before: number
  mechanism_after: number
  residual_errors: number
  budget_consumed_failures: number
  budget_consumed_percent: number
  reason: string
}

// Budget fields left out: the server computes the consumption from the indicator.
export interface ClosureInput {
  recovery_note: string
  budget_consumed_failures?: number
  budget_consumed_percent?: number
  expected_version: number
}

export interface BackendGuardResult {
  guard: string
  verdict: string
  reason: string
  evidence?: Record<string, unknown>
}

export interface BackendPlanAction {
  id: string
  ladder_rank: number
  ladder_level: string
  target: string
  repository?: string
  path?: string
  sets?: { field: string; from: string; to: string }[] | null
  idempotency_class: string
  reversible: boolean
  reversibility: string
  blast_radius: string
  required_autonomy: string
  expected_effect: string
  recommended: boolean
  reason: string
  safety: { verdict: string; results: BackendGuardResult[] | null; blocker?: BackendGuardResult }
}

export interface BackendPlan {
  id: string
  incident_id: string
  policy_version: number
  actions: BackendPlanAction[] | null
  recommended_action: string
  outcome: string
  blocker?: BackendGuardResult
  ruled_out: string[] | null
  checks: string[] | null
  edited?: boolean
  edit_note?: string
}

export interface BackendTwinPrediction {
  label: string
  action_id: string
  ladder_level: string
  predicted_error_rate: number
  recovers: boolean
  reverted_by?: string
  revert_within_seconds?: number
  flap_expected: boolean
  note: string
}

export interface BackendPlanView {
  plan: BackendPlan
  source: string
  twin: BackendTwinPrediction[] | null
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
