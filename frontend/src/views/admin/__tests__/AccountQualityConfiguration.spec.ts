import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { QualityPlan, QualityRequest, QualityState } from '@/api/admin/accountQuality'
import AccountQualityView from '../AccountQualityView.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.useRealTimers())
const mocks = vi.hoisted(() => ({ list: vi.fn(), state: vi.fn(), run: vi.fn(), savePlan: vi.fn(), getAvailableModels: vi.fn(), error: vi.fn(), success: vi.fn() }))
vi.mock('@/api/admin/groups', () => ({ groupsAPI: { getAll: vi.fn().mockResolvedValue([]) } }))
vi.mock('@/api/admin/accounts', () => ({ accountsAPI: { getAvailableModels: mocks.getAvailableModels } }))
vi.mock('@/api/admin/accountQuality', () => ({ accountQualityAPI: { overview: mocks.list, state: mocks.state, run: mocks.run, savePlan: mocks.savePlan, metadata: vi.fn().mockResolvedValue(null) } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: mocks.error, showSuccess: mocks.success }) }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: { account: "1" } }), useRouter: () => ({ replace: vi.fn() }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot/></div>' } }))
vi.mock('@/components/admin/account/AccountQualityDetails.vue', () => ({ default: { template: '<div />' } }))
vi.mock('vue-i18n', async importOriginal => ({ ...(await importOriginal<typeof import('vue-i18n')>()), useI18n: () => ({ t: (key: string) => key.split('.').at(-1) }) }))

let stored: Map<number, QualityPlan[]>
let nextID: number
const spec = (test: QualityRequest['test'] = 'candy'): QualityRequest => ({ test, model: 'saved-model', effort: 'high', variant: 'original', context_mode: 'auto', runs: 2, failure_threshold: 3, stop_on_failure: true, timeout_seconds: 420, sample_concurrency: 2, fingerprint_confidence: 0.9, retest_paused: false })
const plan = (id = 7, accountID = 1, test: QualityRequest['test'] = 'candy'): QualityPlan => ({ id, account_id: accountID, spec: spec(test), enabled: true, interval_minutes: 17, revision: 1, next_run_at: '2026-12-02T02:00:00Z' })
const state = (id: number): QualityState => ({ account_id: id, name: `account-${id}`, platform: 'openai', type: 'oauth', schedulable: true, quality_pause: null, plans: structuredClone(stored.get(id) ?? []), runs: [], siwc_bound: false, supports_siwc: true })
const mountView = () => mount(AccountQualityView)
const save = async (wrapper: ReturnType<typeof mountView>) => { await wrapper.get('[data-testid="quality-settings-form"]').trigger('submit'); await flushPromises() }
const selectTest = async (wrapper: ReturnType<typeof mountView>, test: string) => { await wrapper.findAll('[role="tab"]').find(tab => tab.text() === test)!.trigger('click'); await flushPromises() }

beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset()
  stored = new Map(); nextID = 20
  mocks.list.mockResolvedValue({ items: [{ id: 1, name: 'account-1', latest: {}, phase: 'normal' }, { id: 2, name: 'account-2', latest: {}, phase: 'normal' }], total: 2 })
  mocks.getAvailableModels.mockResolvedValue([{ id: 'native-alias', display_name: 'Native alias' }])
  mocks.state.mockImplementation((id: number) => Promise.resolve(state(id)))
  mocks.run.mockImplementation((id: number, request: QualityRequest) => Promise.resolve({ id: id * 10, account_id: id, spec: request, state: 'queued', result: { status: '', results: [], confirmed_failure: false }, plan_revision: 0, created_at: '2026-12-02T02:00:00Z' }))
  mocks.savePlan.mockImplementation((id: number, payload: Pick<QualityPlan, 'spec' | 'enabled' | 'interval_minutes'>, planID?: number) => {
    const saved = { ...plan(planID ?? nextID++, id), ...structuredClone(payload) }
    const other = (stored.get(id) ?? []).filter(value => value.id !== saved.id)
    stored.set(id, [...other, saved])
    return Promise.resolve(saved)
  })
})

describe('account quality configuration workflow', () => {
  it('uses CPA defaults for a new OpenAI drawing and honors a saved configuration', async () => {
    mocks.getAvailableModels.mockResolvedValue([{ id: 'first' }, { id: 'gpt-6.1-sol' }])
    const wrapper = mountView(); await flushPromises()
    await selectTest(wrapper, 'pelican'); await save(wrapper)
    expect(mocks.savePlan.mock.calls[0]?.[1].spec).toMatchObject({ test: 'pelican', model: 'gpt-6.1-sol', effort: 'low', timeout_seconds: 600 })
    wrapper.unmount()
    const previous = plan(11, 1, 'pelican')
    previous.spec.effort = 'none'; previous.spec.timeout_seconds = 300
    stored.set(1, [previous])
    const reloaded = mountView(); await flushPromises()
    await selectTest(reloaded, 'pelican')
    await reloaded.get('[data-testid="quality-run"]').trigger('click'); await flushPromises()
    expect(mocks.run).toHaveBeenCalledWith(1, expect.objectContaining({ model: 'saved-model', effort: 'none', timeout_seconds: 300 }))
  })

  it('saves custom settings independently without starting tests or enabling a schedule', async () => {
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.get('[data-testid="quality-save-config"]').text()).toBe('saveConfiguration')
    await wrapper.get('input[min="30"]').setValue(420)
    await wrapper.get('input[max="5"]').setValue(3)
    await wrapper.get('[data-testid="quality-interval"]').setValue(17)
    await save(wrapper)
    expect(mocks.savePlan).toHaveBeenCalledWith(1, expect.objectContaining({ interval_minutes: 17, enabled: false, spec: expect.objectContaining({ model: 'native-alias', timeout_seconds: 420, failure_threshold: 3, retest_paused: false }) }), undefined)
    expect(mocks.run).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="quality-save-status"]').text()).toBe('saved')
    await wrapper.get('input[list="quality-models"]').setValue('changed-model')
    await save(wrapper)
    expect(mocks.savePlan.mock.calls[1]![2]).toBe(20)
    expect(stored.get(1)).toHaveLength(1)
    await wrapper.get('[data-testid="quality-run"]').trigger('click'); await flushPromises()
    expect(mocks.run).toHaveBeenCalledWith(1, expect.objectContaining({ model: 'changed-model', timeout_seconds: 420, failure_threshold: 3 }))
  })

  it('restores saved settings after reload and updates the same enabled plan', async () => {
    stored.set(1, [plan()])
    const first = mountView(); await flushPromises()
    expect((first.get('input[list="quality-models"]').element as HTMLInputElement).value).toBe('saved-model')
    expect((first.get('[data-testid="quality-schedule-enabled"]').element as HTMLInputElement).checked).toBe(true)
    expect((first.get('[data-testid="quality-interval"]').element as HTMLInputElement).value).toBe('17')
    await first.get('input[min="30"]').setValue(510)
    await save(first)
    expect(mocks.savePlan).toHaveBeenCalledWith(1, expect.objectContaining({ enabled: true, interval_minutes: 17, spec: expect.objectContaining({ timeout_seconds: 510 }) }), 7)
    first.unmount()
    const reloaded = mountView(); await flushPromises()
    expect((reloaded.get('input[min="30"]').element as HTMLInputElement).value).toBe('510')
    expect(reloaded.get('[data-testid="quality-save-status"]').text()).toBe('saved')
    expect(mocks.run).not.toHaveBeenCalled()
    expect(stored.get(1)).toHaveLength(1)
  })

  it('keeps unsaved account drafts separate and ignores stale responses', async () => {
    let resolveFirst: (value: QualityState) => void = () => {}
    mocks.state.mockImplementationOnce(() => new Promise(resolve => { resolveFirst = resolve }))
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('[data-testid="quality-account-2"]').trigger('click'); await flushPromises()
    await wrapper.get('input[list="quality-models"]').setValue('account-2-draft')
    resolveFirst(state(1)); await flushPromises()
    expect(wrapper.text()).toContain('account-2')
    expect((wrapper.get('input[list="quality-models"]').element as HTMLInputElement).value).toBe('account-2-draft')
    await wrapper.get('[data-testid="quality-account-1"]').trigger('click'); await flushPromises()
    expect((wrapper.get('input[list="quality-models"]').element as HTMLInputElement).value).toBe('native-alias')
    await wrapper.get('[data-testid="quality-account-2"]').trigger('click'); await flushPromises()
    expect((wrapper.get('input[list="quality-models"]').element as HTMLInputElement).value).toBe('account-2-draft')
    await save(wrapper)
    expect(mocks.savePlan).toHaveBeenCalledWith(2, expect.objectContaining({ spec: expect.objectContaining({ model: 'account-2-draft' }) }), undefined)
  })

  it('loads settings by test type and preserves each unsaved draft', async () => {
    stored.set(1, [plan(), { ...plan(8, 1, 'fingerprint'), enabled: false }])
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('input[min="30"]').setValue(600)
    await selectTest(wrapper, 'fingerprint')
    expect((wrapper.get('input[min="30"]').element as HTMLInputElement).value).toBe('420')
    expect((wrapper.get('[data-testid="quality-schedule-enabled"]').element as HTMLInputElement).checked).toBe(false)
    await save(wrapper)
    expect(mocks.savePlan).toHaveBeenLastCalledWith(1, expect.objectContaining({ spec: expect.objectContaining({ test: 'fingerprint', effort: 'none' }) }), 8)
    await selectTest(wrapper, 'candy')
    expect((wrapper.get('input[min="30"]').element as HTMLInputElement).value).toBe('600')
    expect(wrapper.get('[data-testid="quality-save-status"]').text()).toBe('unsaved')
  })

  it('does not overwrite edited fields on polling or claim a failed save succeeded', async () => {
    vi.useFakeTimers()
    stored.set(1, [plan()])
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('input[list="quality-models"]').setValue('unsaved-custom-model')
    await vi.advanceTimersByTimeAsync(3000); await flushPromises()
    expect((wrapper.get('input[list="quality-models"]').element as HTMLInputElement).value).toBe('unsaved-custom-model')
    mocks.savePlan.mockRejectedValueOnce(new Error('save rejected'))
    await save(wrapper)
    expect(mocks.error).toHaveBeenCalledWith('save rejected')
    expect(mocks.success).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="quality-save-status"]').text()).toBe('unsaved')
    await save(wrapper)
    expect(mocks.savePlan).toHaveBeenLastCalledWith(1, expect.objectContaining({ spec: expect.objectContaining({ model: 'unsaved-custom-model' }) }), 7)
  })

  it('updates matching batch configurations and reports ambiguous accounts without adding duplicates', async () => {
    stored.set(1, [plan()]); stored.set(2, [plan(9, 2), plan(10, 2)])
    const wrapper = mountView(); await flushPromises()
    for (const checkbox of wrapper.findAll('.quality-account-row > input[type="checkbox"]')) await checkbox.setValue(true)
    await wrapper.get('[data-testid="quality-save-batch"]').trigger('click'); await flushPromises()
    expect(mocks.savePlan).toHaveBeenCalledTimes(1)
    expect(mocks.savePlan.mock.calls[0]![2]).toBe(7)
    expect(wrapper.text()).toContain('ambiguousConfigurations')
    expect(stored.get(2)).toHaveLength(2)
    stored.set(2, [plan(9, 2)])
    await wrapper.get('[data-testid="quality-save-batch"]').trigger('click'); await flushPromises()
    expect(mocks.savePlan).toHaveBeenLastCalledWith(2, expect.anything(), 9)
    expect(stored.get(2)).toHaveLength(1)
  })

  it('reads only the opened account at mount and bounds polling for submitted batch work', async () => {
    vi.useFakeTimers()
    const accounts = Array.from({ length: 8 }, (_, index) => ({ id: index + 1, name: `account-${index + 1}`, latest: {}, phase: "normal" }))
    mocks.list.mockResolvedValue({ items: accounts, total: accounts.length })
    const wrapper = mountView(); await flushPromises()
    expect(mocks.state).toHaveBeenCalledTimes(1)
    for (const checkbox of wrapper.findAll('.quality-account-row > input[type="checkbox"]')) await checkbox.setValue(true)
    await wrapper.get('[data-testid="quality-run-batch"]').trigger('click'); await flushPromises()
    expect(mocks.run).toHaveBeenCalledTimes(8)
    const beforePoll = mocks.state.mock.calls.length
    await vi.advanceTimersByTimeAsync(3000); await flushPromises()
    expect(mocks.state.mock.calls.length - beforePoll).toBe(1)
    expect(mocks.list).toHaveBeenCalledTimes(3)
  })
})
