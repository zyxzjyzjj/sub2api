import { describe, expect, it } from 'vitest'
import type { QualityRun } from '@/api/admin/accountQuality'
import { qualityPassRate, qualityRunStatus, qualityStatus } from '../accountQualityStatus'

const run = (status: string, overrides: Partial<QualityRun> = {}): QualityRun => ({ id: 1, account_id: 1, plan_id: null, plan_revision: 0, spec: { test: 'candy', model: 'gpt-test', effort: 'low', variant: 'original', context_mode: 'auto', runs: 1, failure_threshold: 2, stop_on_failure: true, timeout_seconds: 300, sample_concurrency: 1, fingerprint_confidence: .8, retest_paused: false }, state: 'completed', result: { status, results: [], confirmed_failure: false }, cancel_requested: false, paused_account: false, created_at: '2026-12-02T02:00:00Z', started_at: null, finished_at: null, ...overrides })

describe('CPA result presentation', () => {
  it('shows the first wrong answer in red without conflating it with account pausing or request errors', () => {
    const wrong = run('wrong')
    expect(wrong.result.confirmed_failure).toBe(false)
    expect(qualityStatus(wrong.spec.test, qualityRunStatus(wrong))).toMatchObject({ tone: 'bad', label: 'incorrect' })
    expect(qualityStatus('candy', 'error')).toMatchObject({ tone: 'err', label: 'requestError' })
    expect(qualityStatus('siwc', 'limited')).toMatchObject({ tone: 'skip', label: 'limited' })
    expect(qualityStatus('siwc', 'auth_error')).toMatchObject({ tone: 'err', label: 'auth_error' })
  })
  it('keeps generated drawings and uncertain fingerprints distinct from quality approval', () => {
    expect(qualityStatus('pelican', 'review')).toMatchObject({ tone: 'ok', label: 'generated' })
    expect(qualityStatus('pelican', 'wrong')).toMatchObject({ tone: 'bad', label: 'reviewFailed' })
    expect(qualityStatus('fingerprint', 'wrong')).toMatchObject({ tone: 'warn', label: 'fingerprintMismatch' })
    expect(qualityStatus('fingerprint', 'inconclusive')).toMatchObject({ tone: 'warn', label: 'inconclusive' })
    expect(qualityRunStatus(run('passed', { state: 'running' }))).toBe('running')
  })
  it('calculates accuracy for the selected candy model and effort, excluding diagnostics and drawings', () => {
    const otherEffort = run('passed'); otherEffort.spec.effort = 'high'
    const otherModel = run('wrong'); otherModel.spec.model = 'other'
    const drawing = run('passed'); drawing.spec.test = 'pelican'
    const records = [run('passed'), run('wrong'), run('error'), run('skipped'), run('passed', { state: 'queued' }), otherEffort, otherModel, drawing]
    expect(qualityPassRate(records, 'gpt-test', 'low')).toEqual({ correct: 1, total: 2, percent: 50 })
    expect(qualityPassRate(records, 'unknown', 'low').percent).toBeNull()
  })
})
