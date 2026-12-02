import type { QualityRun, QualityTest } from '@/api/admin/accountQuality'

export type QualityTone = 'ok' | 'bad' | 'err' | 'skip' | 'warn' | 'active' | 'idle'
export type QualityStatus = { tone: QualityTone; icon: 'checkCircle' | 'xCircle' | 'exclamationCircle' | 'ban' | 'clock' | 'refresh' | 'questionCircle' | 'swap'; label: string }

// Presentation follows CPA's candy/SIWC verdicts and fingerprint comparisons.
// Request errors stay distinct from an incorrect answer; they are never red "wrong" results.
export function qualityStatus(test: QualityTest, status: string): QualityStatus {
  if (status === 'running') return { tone: 'active', icon: 'refresh', label: 'running' }
  if (status === 'queued') return { tone: 'active', icon: 'clock', label: 'queued' }
  if (status === 'skipped' || status === 'unsupported') return { tone: 'skip', icon: 'ban', label: status }
  if (status === 'cancelled' || status === 'interrupted') return { tone: 'skip', icon: 'ban', label: status }
  if (status === 'limited') return { tone: 'skip', icon: 'ban', label: 'limited' }
  if (test === 'siwc') {
    if (status === 'passed') return { tone: 'ok', icon: 'checkCircle', label: 'siwcAvailable' }
    if (status === 'restricted') return { tone: 'bad', icon: 'xCircle', label: 'restricted' }
    return { tone: 'err', icon: 'exclamationCircle', label: status === 'auth_error' ? 'auth_error' : 'siwcIncomplete' }
  }
  if (test === 'pelican') {
    if (status === 'review') return { tone: 'ok', icon: 'checkCircle', label: 'generated' }
    if (status === 'passed') return { tone: 'ok', icon: 'checkCircle', label: 'reviewPassed' }
    if (status === 'wrong') return { tone: 'bad', icon: 'xCircle', label: 'reviewFailed' }
    if (status === 'error') return { tone: 'err', icon: 'exclamationCircle', label: 'notGenerated' }
  }
  if (test === 'fingerprint') {
    if (status === 'passed') return { tone: 'ok', icon: 'checkCircle', label: 'fingerprintMatch' }
    if (status === 'wrong') return { tone: 'warn', icon: 'swap', label: 'fingerprintMismatch' }
    if (status === 'inconclusive') return { tone: 'warn', icon: 'questionCircle', label: 'inconclusive' }
    return { tone: 'bad', icon: 'xCircle', label: 'fingerprintFailed' }
  }
  if (status === 'passed') return { tone: 'ok', icon: 'checkCircle', label: 'correct' }
  if (status === 'wrong') return { tone: 'bad', icon: 'xCircle', label: 'incorrect' }
  if (status === 'inconclusive' || status === 'review') return { tone: 'warn', icon: 'questionCircle', label: status }
  return { tone: 'err', icon: 'exclamationCircle', label: 'requestError' }
}

export function qualityRunStatus(run: QualityRun): string {
  return run.state === 'completed' ? run.result.status : run.state
}

// Rates use the selected model/effort only, like CPA. Diagnostics and drawings do not count.
export function qualityPassRate(runs: QualityRun[], model: string, effort: string) {
  const graded = runs.filter(run => run.state === 'completed' && run.spec.model === model && run.spec.effort === effort && ['passed', 'wrong'].includes(run.result.status) && run.spec.test === 'candy')
  const correct = graded.filter(run => run.result.status === 'passed').length
  return { correct, total: graded.length, percent: graded.length ? Math.round(correct / graded.length * 100) : null }
}
