import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { QualityPolicy, QualityPolicyInput, QualityState } from '@/api/admin/accountQuality'
import AccountQualityView from '../AccountQualityView.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.useRealTimers())
const mocks = vi.hoisted(() => ({ list: vi.fn(), state: vi.fn(), savePolicy: vi.fn(), restoreQuarantine: vi.fn(), savePlan: vi.fn(), groups: vi.fn(), error: vi.fn(), success: vi.fn() }))
vi.mock('@/api/admin/accounts', () => ({ accountsAPI: { getAvailableModels: vi.fn().mockResolvedValue([{ id: 'model', display_name: 'Model' }]) } }))
vi.mock('@/api/admin/groups', () => ({ groupsAPI: { getAll: mocks.groups } }))
vi.mock('@/api/admin/accountQuality', () => ({ accountQualityAPI: { overview: mocks.list, state: mocks.state, savePolicy: mocks.savePolicy, restoreQuarantine: mocks.restoreQuarantine, savePlan: mocks.savePlan, metadata: vi.fn().mockResolvedValue(null) } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: mocks.error, showSuccess: mocks.success }) }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: { account: "1" } }), useRouter: () => ({ replace: vi.fn() }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot/></div>' } }))
vi.mock('@/components/admin/account/AccountQualityDetails.vue', () => ({ default: { template: '<div />' } }))
vi.mock('vue-i18n', async importOriginal => ({ ...(await importOriginal<typeof import('vue-i18n')>()), useI18n: () => ({ t: (key: string, args?: Record<string, unknown>) => key.split('.').at(-1) + (args && Object.keys(args).length ? JSON.stringify(args) : '') }) }))

let policies: Map<number, QualityPolicy>
const policy = (id = 1): QualityPolicy => ({ account_id: id, enabled: false, normal_group_id: null, quarantine_group_id: null, revision: 0, phase: 'normal', success_streak: 0, failure_streak: 0, next_run_at: null, message: '' })
const state = (id: number): QualityState => {
  const value = policies.get(id) ?? policy(id)
  return { account_id: id, name: `account-${id}`, platform: 'openai', type: 'oauth', schedulable: true, group_ids: value.phase === 'quarantined' ? [value.quarantine_group_id!] : [id * 10 + 1, id * 10 + 2], quarantine_policy: structuredClone(value), quality_pause: null, plans: [], runs: [], siwc_bound: false, supports_siwc: true }
}
const mountView = () => mount(AccountQualityView)
const configure = async (wrapper: ReturnType<typeof mountView>, normal: number, quarantine: number) => {
  await wrapper.get('[data-testid="quality-quarantine-enabled"]').setValue(true)
  await wrapper.get('[data-testid="quality-normal-group"]').setValue(normal)
  await wrapper.get('[data-testid="quality-quarantine-group"]').setValue(quarantine)
}
const save = async (wrapper: ReturnType<typeof mountView>) => { await wrapper.get('[data-testid="quality-quarantine-form"]').trigger('submit'); await flushPromises() }

beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset()
  policies = new Map()
  mocks.list.mockResolvedValue({ items: [{ id: 1, name: 'account-1', latest: {}, phase: 'normal' }, { id: 2, name: 'account-2', latest: {}, phase: 'normal' }], total: 2 })
  mocks.groups.mockResolvedValue([11, 12, 13, 21, 22, 23].map(id => ({ id, name: `group-${id}`, platform: 'openai', status: 'active' })).concat([{ id: 99, name: 'other-platform', platform: 'anthropic', status: 'active' }]))
  mocks.state.mockImplementation((id: number) => Promise.resolve(state(id)))
  mocks.savePolicy.mockImplementation((id: number, input: QualityPolicyInput) => {
    const saved = { ...policy(id), ...structuredClone(input), revision: input.revision + 1 }
    policies.set(id, saved)
    return Promise.resolve(saved)
  })
  mocks.savePlan.mockResolvedValue({ id: 7 })
})

describe('account quarantine settings', () => {
  it('saves a single account policy independently and restores it after reload', async () => {
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('input[list="quality-models"]').setValue('unsaved-test-model')
    await configure(wrapper, 11, 13)
    expect(wrapper.get('[data-testid="quality-normal-group"]').text()).not.toContain('group-21')
    expect(wrapper.get('[data-testid="quality-quarantine-group"]').text()).not.toContain('group-12')
    expect(wrapper.get('[data-testid="quality-quarantine-group"]').text()).not.toContain('other-platform')
    await save(wrapper)
    expect(mocks.savePolicy).toHaveBeenCalledWith(1, { enabled: true, normal_group_id: 11, quarantine_group_id: 13, revision: 0 })
    expect(mocks.savePlan).not.toHaveBeenCalled()
    expect((wrapper.get('input[list="quality-models"]').element as HTMLInputElement).value).toBe('unsaved-test-model')
    wrapper.unmount()
    const reloaded = mountView(); await flushPromises()
    expect((reloaded.get('[data-testid="quality-normal-group"]').element as HTMLSelectElement).value).toBe('11')
    expect((reloaded.get('[data-testid="quality-quarantine-group"]').element as HTMLSelectElement).value).toBe('13')
    expect(reloaded.find('input[max="5"]').exists()).toBe(false)
    expect((reloaded.get('input[max="10"]').element as HTMLInputElement).disabled).toBe(true)
  })

  it('keeps separate account drafts and never copies groups with batch test settings', async () => {
    const wrapper = mountView(); await flushPromises()
    await configure(wrapper, 11, 13)
    await wrapper.get('[data-testid="quality-account-2"]').trigger('click'); await flushPromises()
    await configure(wrapper, 21, 23)
    await wrapper.get('[data-testid="quality-account-1"]').trigger('click'); await flushPromises()
    expect((wrapper.get('[data-testid="quality-normal-group"]').element as HTMLSelectElement).value).toBe('11')
    await save(wrapper)
    await wrapper.get('[data-testid="quality-account-2"]').trigger('click'); await flushPromises()
    expect((wrapper.get('[data-testid="quality-quarantine-group"]').element as HTMLSelectElement).value).toBe('23')
    await save(wrapper)
    expect(mocks.savePolicy.mock.calls.map(call => [call[0], call[1].normal_group_id, call[1].quarantine_group_id])).toEqual([[1, 11, 13], [2, 21, 23]])
    for (const checkbox of wrapper.findAll('.quality-account-row > input[type="checkbox"]')) await checkbox.setValue(true)
    await wrapper.get('[data-testid="quality-save-batch"]').trigger('click'); await flushPromises()
    expect(mocks.savePolicy).toHaveBeenCalledTimes(2)
    expect(mocks.savePlan).toHaveBeenCalledTimes(2)
  })

  it('preserves edits after polling and failed saves', async () => {
    vi.useFakeTimers()
    const wrapper = mountView(); await flushPromises()
    await configure(wrapper, 11, 13)
    await vi.advanceTimersByTimeAsync(3000); await flushPromises()
    expect((wrapper.get('[data-testid="quality-quarantine-group"]').element as HTMLSelectElement).value).toBe('13')
    mocks.savePolicy.mockRejectedValueOnce(new Error('policy rejected'))
    await save(wrapper)
    expect(mocks.error).toHaveBeenCalledWith('policy rejected')
    expect(mocks.success).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="quality-quarantine-form"]').text()).toContain('unsaved')
    await save(wrapper)
    expect(mocks.savePolicy).toHaveBeenLastCalledWith(1, expect.objectContaining({ quarantine_group_id: 13, revision: 0 }))
  })

  it('shows persistent streaks and locks group edits during quarantine', async () => {
    policies.set(1, { ...policy(), enabled: true, normal_group_id: 11, quarantine_group_id: 13, revision: 4, phase: 'quarantined', success_streak: 4, next_run_at: '2026-12-05T12:10:00Z' })
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.text()).toContain('quarantineStreaks{"passed":4,"failed":0}')
    expect(wrapper.text()).toContain('quarantinePhase_quarantined')
    expect((wrapper.get('[data-testid="quality-normal-group"]').element as HTMLSelectElement).disabled).toBe(true)
    expect((wrapper.get('[data-testid="quality-quarantine-group"]').element as HTMLSelectElement).disabled).toBe(true)
    await wrapper.get('[data-testid="quality-quarantine-enabled"]').setValue(false)
    await save(wrapper)
    expect(mocks.savePolicy).toHaveBeenCalledWith(1, { enabled: false, normal_group_id: 11, quarantine_group_id: 13, revision: 4 })
    expect(mocks.restoreQuarantine).not.toHaveBeenCalled()
  })
})
