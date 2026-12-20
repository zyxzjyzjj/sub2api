import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AccountQualityView from '../AccountQualityView.vue'

enableAutoUnmount(afterEach)
const mocks = vi.hoisted(() => ({ query: { account: "1" }, list: vi.fn(), state: vi.fn(), run: vi.fn(), savePlan: vi.fn(), getAvailableModels: vi.fn(), error: vi.fn() }))
vi.mock('@/api/admin/groups', () => ({ groupsAPI: { getAll: vi.fn().mockResolvedValue([]) } }))
vi.mock('@/api/admin/accounts', () => ({ accountsAPI: { getAvailableModels: mocks.getAvailableModels } }))
vi.mock('@/api/admin/accountQuality', () => ({ accountQualityAPI: { overview: mocks.list, state: mocks.state, run: mocks.run, savePlan: mocks.savePlan, metadata: vi.fn().mockResolvedValue(null) } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: mocks.error, showSuccess: vi.fn() }) }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: mocks.query }), useRouter: () => ({ replace: vi.fn() }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot/></div>' } }))
vi.mock('@/components/admin/account/AccountQualityDetails.vue', () => ({ default: { template: '<div />' } }))
vi.mock('vue-i18n', async importOriginal => ({ ...(await importOriginal<typeof import('vue-i18n')>()), useI18n: () => ({ t: (key: string) => key.split('.').at(-1) }) }))

const state = (id: number) => ({ account_id: id, name: `account-${id}`, platform: 'openai', type: 'oauth', schedulable: true, quality_pause: null, plans: [], runs: [], siwc_bound: false, supports_siwc: true })
const mountView = () => mount(AccountQualityView, { global: { stubs: { AppLayout: { template: '<div><slot/></div>' }, AccountQualityDetails: true } } })

beforeEach(() => {
  vi.clearAllMocks()
  mocks.query.account = "1"
  mocks.list.mockResolvedValue({ items: [{ id: 1, name: 'account-1', latest: {}, phase: 'normal' }, { id: 2, name: 'account-2', latest: {}, phase: 'normal' }], total: 2 })
  mocks.getAvailableModels.mockResolvedValue([{ id: 'native-alias', display_name: 'Native alias' }])
  mocks.state.mockImplementation((id: number) => Promise.resolve(state(id)))
  mocks.run.mockImplementation((id: number, spec: Record<string, unknown>) => Promise.resolve({ id: 10, account_id: id, spec, state: 'queued', result: { status: '', results: [], confirmed_failure: false }, plan_revision: 0, created_at: '2026-12-02T02:00:00Z' }))
  mocks.savePlan.mockResolvedValue({ id: 20 })
})

describe('account quality admin workflow', () => {
  it('retests the original pause trigger without opening history or using another account settings', async () => {
    mocks.query.account = ''
    mocks.list.mockResolvedValue({ items: [{ id: 2, name: 'paused', phase: 'stopped', paused: true, latest: {} }], next: 0 })
    const spec = { test: 'candy', model: 'paused-model', effort: 'high', runs: 1 }
    mocks.state.mockResolvedValue({
      ...state(2), schedulable: false,
      quality_pause: { paused: true, run_id: 42, test: 'candy', model: 'paused-model' },
      runs: [{ id: 42, account_id: 2, spec }]
    })
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('[data-testid="quality-retest-2"]').trigger('click'); await flushPromises()
    expect(mocks.run).toHaveBeenCalledWith(2, { ...spec, retest_paused: true })
    expect(wrapper.find('.quality-history-panel').exists()).toBe(false)
    mocks.state.mockResolvedValue(state(2))
    await wrapper.get('[data-testid="quality-retest-2"]').trigger('click'); await flushPromises()
    expect(mocks.run).toHaveBeenCalledTimes(1)
    expect(mocks.error).toHaveBeenCalledWith('pauseChanged')
  })
  it('shows all pages and all tests without loading histories, including after refresh and filtering', async () => {
    mocks.query.account = ''
    const latest = { id: 10, created_at: '2026-12-02T02:00:00Z', model: 'native-alias', status: 'passed' }
    const first = { id: 1, name: 'alpha', phase: 'normal', latest: { candy: latest, fingerprint: { ...latest, status: 'wrong' } } }
    const second = { id: 2, name: 'beta', phase: 'normal', latest: { pelican: { ...latest, status: 'review' }, siwc: latest } }
    mocks.list.mockImplementation((cursor: number) => Promise.resolve(cursor ? { items: [second], next: 0 } : { items: [first], next: 1 }))
    mocks.state.mockResolvedValue({ ...state(1), runs: [{ ...latest, spec: { test: 'candy', model: latest.model }, state: 'completed', result: { status: 'passed', message: 'hidden evidence' } }] })
    const wrapper = mountView(); await flushPromises()
    expect(wrapper.findAll('.quality-cell')).toHaveLength(8)
    expect(wrapper.findAll('.quality-cell .quality-verdict')).toHaveLength(4)
    expect(mocks.state).not.toHaveBeenCalled()
    expect(wrapper.find('.quality-history-panel').exists()).toBe(false)
    await wrapper.get('.quality-cell').trigger('click'); await flushPromises()
    expect(wrapper.get('.quality-history-card-head').attributes('aria-expanded')).toBe('false')
    expect(wrapper.text()).not.toContain('hidden evidence')
    await wrapper.get('.quality-history-card-head').trigger('click')
    expect(wrapper.text()).toContain('hidden evidence')
    await wrapper.get('[data-testid="quality-account-1"]').trigger('click')
    await wrapper.get('header button').trigger('click'); await flushPromises()
    expect(wrapper.find('.quality-history-panel').exists()).toBe(false)
    await wrapper.get('#quality-search').setValue('beta')
    expect(wrapper.findAll('.quality-account-row')).toHaveLength(1)
    expect(wrapper.get('.quality-account-row').text()).toContain('beta')
  })
  it('queues the selected logical account and saves the exact custom settings', async () => {
    const wrapper = mountView(); await flushPromises()
    await wrapper.get('input[min="30"]').setValue(420)
    await wrapper.get('input[max="5"]').setValue(3)
    await wrapper.get('[data-testid="quality-run"]').trigger('click'); await flushPromises()
    expect(mocks.run).toHaveBeenCalledWith(1, expect.objectContaining({ model: 'native-alias', timeout_seconds: 420, failure_threshold: 3, stop_on_failure: true }))
    await wrapper.get('[data-testid="quality-interval"]').setValue(17)
    await wrapper.get('[data-testid="quality-settings-form"]').trigger('submit'); await flushPromises()
    expect(mocks.savePlan).toHaveBeenCalledWith(1, expect.objectContaining({ interval_minutes: 17, enabled: false, spec: expect.objectContaining({ timeout_seconds: 420, failure_threshold: 3 }) }), undefined)
  })
  it('ignores stale account responses without applying another account draft', async () => {
    let resolveFirst: (value: unknown) => void = () => {}
    mocks.state.mockImplementationOnce(() => new Promise(resolve => { resolveFirst = resolve }))
    const wrapper = mountView(); await flushPromises()
    const model = wrapper.find('input[list="quality-models"]'); await model.setValue('unsaved-custom-model')
    await wrapper.get('[data-testid="quality-account-2"]').trigger('click'); await flushPromises()
    resolveFirst(state(1)); await flushPromises()
    expect(wrapper.text()).toContain('account-2')
    expect((wrapper.find('input[list="quality-models"]').element as HTMLInputElement).value).toBe('native-alias')
    await wrapper.get('[data-testid="quality-run"]').trigger('click'); await flushPromises()
    expect(mocks.run).toHaveBeenCalledWith(2, expect.objectContaining({ model: 'native-alias' }))
  })
})
