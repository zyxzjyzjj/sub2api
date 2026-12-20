import { apiClient } from '../client'

export type QualityTest = 'candy' | 'fingerprint' | 'pelican' | 'siwc'
export interface QualityRequest {
  test: QualityTest
  model: string
  effort: string
  variant: string
  context_mode: 'auto' | 'codex' | 'minimal'
  runs: number
  failure_threshold: number
  stop_on_failure: boolean
  timeout_seconds: number
  sample_concurrency: number
  fingerprint_confidence: number
  retest_paused: boolean
}
export interface QualitySample {
  instructions?: string
  prompt: string
  text?: string
  error?: string
  accepted: boolean
  parsed_numbers: number
  expected_count: number
  attempts: number
}
export interface QualityAttribution {
  prediction: string
  prediction_name?: string
  probability: number | null
  used_outputs: number
  decision?: string
  family_prediction_name?: string
  results: { model: string; display_name: string; probability: number | null; score: number }[]
}
export interface QualityResult {
  test: QualityTest
  model: string
  effort: string
  status: string
  passed: boolean | null
  answer?: string
  html?: string
  variant?: string
  error?: string
  error_code?: string
  http_status?: number
  attempts: number
  duration_ms: number
  input_tokens: number
  output_tokens: number
  reasoning_tokens: number

  usage_requests: number
  usage_reported_requests: number
  reasoning_reported_requests: number
  attribution?: QualityAttribution
  expected_model?: string
  samples?: QualitySample[]
}
export interface QualityOutcome {
  status: string
  results: QualityResult[] | null
  confirmed_failure: boolean
  message?: string
  reviewed?: boolean
  action?: 'retest_recovered' | 'still_paused' | 'quarantined' | 'quarantine_retest' | 'recovered' | 'quarantine_stopped' | 'quarantine_blocked'
  review_reason?: string
}
export interface QualityRun {
  id: number
  account_id: number
  plan_id: number | null
  plan_revision: number
  spec: QualityRequest
  state: 'queued' | 'running' | 'completed' | 'cancelled' | 'interrupted'
  result: QualityOutcome
  paused_account: boolean
  cancel_requested: boolean
  created_at: string
  started_at: string | null
  finished_at: string | null
  quarantine_cycle?: number
}
export interface QualityPolicy {
  account_id: number
  enabled: boolean
  normal_group_id: number | null
  quarantine_group_id: number | null
  revision: number
  phase: 'normal' | 'quarantined' | 'stopped' | 'blocked'
  success_streak: number
  failure_streak: number
  next_run_at: string | null
  message: string
}
export type QualityPolicyInput = Pick<QualityPolicy, 'enabled' | 'normal_group_id' | 'quarantine_group_id' | 'revision'>
export interface QualityPlan {
  id: number
  account_id: number
  spec: QualityRequest
  enabled: boolean
  interval_minutes: number
  revision: number
  next_run_at: string
}
export interface QualityState {
  account_id: number
  name: string
  platform: string
  type: string
  schedulable: boolean
  quality_pause: { paused: boolean; test?: QualityTest; model?: string; reason?: string; run_id?: number } | null
  plans: QualityPlan[]
  runs: QualityRun[]
  siwc_bound: boolean
  supports_siwc: boolean
  group_ids?: number[]
  quarantine_policy?: QualityPolicy
}
export interface QualityMetadata {
  candy_prompt: string
  variants: { id: string; label: string; prompt: string; language: string }[]
  detector_revision: string
  fingerprint_license: string
}
const base = (id: number) => `/admin/accounts/${id}/quality`
export interface QualityOverviewRow {
  id: number
  name: string
  platform: string
  type: string
  phase: QualityPolicy['phase']
  paused: boolean
  scheduled: boolean
  latest: Partial<Record<QualityTest, { id: number; model: string; status: string; created_at: string }>>
}
export const accountQualityAPI = {
  async overview(after = 0): Promise<{ items: QualityOverviewRow[]; next: number }> {
    return (await apiClient.get('/admin/accounts/quality/overview', { params: { after } })).data
  },
  async metadata(): Promise<QualityMetadata> { return (await apiClient.get('/admin/accounts/quality/metadata')).data },
  async state(id: number, test?: QualityTest): Promise<QualityState> { return (await apiClient.get(base(id), { params: { test } })).data },
  async run(id: number, spec: QualityRequest): Promise<QualityRun> { return (await apiClient.post(base(id) + '/run', spec)).data },
  async detail(id: number, runID: number): Promise<QualityRun> { return (await apiClient.get(base(id) + `/runs/${runID}`)).data },
  async cancel(id: number): Promise<void> { await apiClient.post(base(id) + '/cancel') },
  async resume(id: number): Promise<void> { await apiClient.post(base(id) + '/resume') },
  async savePolicy(id: number, policy: QualityPolicyInput): Promise<QualityPolicy> { return (await apiClient.put(base(id) + '/quarantine', policy)).data },
  async restoreQuarantine(id: number, revision: number): Promise<void> { await apiClient.post(base(id) + '/quarantine/restore', { revision }) },
  async clear(id: number, test: QualityTest): Promise<void> { await apiClient.delete(base(id) + '/history', { params: { test } }) },
  async savePlan(id: number, plan: Pick<QualityPlan, 'spec' | 'enabled' | 'interval_minutes'>, planID?: number): Promise<QualityPlan> {
    return (await apiClient.request({ method: planID ? 'PUT' : 'POST', url: base(id) + '/plans' + (planID ? `/${planID}` : ''), data: plan })).data
  },
  async deletePlan(id: number, planID: number): Promise<void> { await apiClient.delete(base(id) + `/plans/${planID}`) },
  async review(id: number, runID: number, passed: boolean, reason: string): Promise<void> { await apiClient.post(base(id) + `/runs/${runID}/review`, { passed, reason }) }
}
