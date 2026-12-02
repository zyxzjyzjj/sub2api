<template>
  <AppLayout>
    <div class="space-y-5">
      <header class="border-b border-gray-200 pb-4 dark:border-dark-600">
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ q('title') }}</h2>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ q('description') }}</p>
      </header>
      <div class="grid items-start gap-5 xl:grid-cols-[270px_minmax(0,1fr)]">
        <aside class="card overflow-hidden">
          <form class="border-b border-gray-100 p-4 dark:border-dark-600" @submit.prevent="searchAccounts">
            <label class="text-sm font-semibold" for="quality-search">{{ q('accounts') }}</label>
            <div class="mt-2 flex gap-1"><input id="quality-search" v-model="search" class="input min-w-0 flex-1" :placeholder="q('search')" /><button class="btn btn-secondary px-2" :aria-label="q('search')">↵</button></div>
          </form>
          <div class="flex items-center justify-between px-4 py-3 text-xs text-gray-500">
            <label class="flex items-center gap-2"><input type="checkbox" :checked="allPageSelected" :disabled="!accounts.length" @change="togglePage" />{{ q('selected', { count: selected.size }) }}</label>
            <button v-if="selected.size" class="underline" @click="selected = new Set()">{{ q('deselect') }}</button>
          </div>
          <p v-if="listLoading" class="px-4 py-3 text-sm text-gray-500">{{ t('common.loading') }}</p>
          <ul v-else class="max-h-[520px] overflow-y-auto">
            <li v-for="account in accounts" :key="account.id" :class="['flex gap-2 border-l-2 px-4 py-3', currentID === account.id ? 'border-primary-500 bg-primary-50 dark:bg-primary-950/20' : 'border-transparent hover:bg-gray-50 dark:hover:bg-dark-700']">
              <input type="checkbox" class="mt-1" :aria-label="`${q('selected', { count: 1 })}: ${account.name}`" :checked="selected.has(account.id)" @change="toggleSelected(account.id)" />
              <button class="min-w-0 flex-1 text-left" :disabled="busy" :aria-current="currentID === account.id ? 'true' : undefined" @click="selectAccount(account.id)">
                <span class="block truncate text-sm font-medium">{{ account.name }}</span>
                <span class="mt-1 block font-mono text-[11px] text-gray-500">#{{ account.id }} · {{ account.platform }} · {{ account.type }}</span>
              </button>
            </li>
          </ul>
          <p v-if="!listLoading && !accounts.length" class="p-4 text-sm text-gray-500">{{ q('emptyAccounts') }}</p>
          <div class="flex items-center justify-between border-t border-gray-100 p-3 text-xs dark:border-dark-600">
            <button class="btn btn-secondary btn-sm" :disabled="page <= 1 || listLoading" @click="page--; loadAccounts()">{{ q('prev') }}</button>
            <span>{{ q('page', { page }) }}</span>
            <button class="btn btn-secondary btn-sm" :disabled="page * 20 >= total || listLoading" @click="page++; loadAccounts()">{{ q('next') }}</button>
          </div>
        </aside>

        <main class="min-w-0 space-y-5">
          <section v-if="state" class="flex flex-wrap items-center justify-between gap-3 border-l-4 border-primary-500 bg-gray-50 px-4 py-3 dark:bg-dark-800">
            <div><p class="text-xs text-gray-500">{{ q('current') }} <span class="font-mono">#{{ state.account_id }}</span></p><h3 class="mt-1 font-semibold">{{ state.name }}</h3></div>
            <span class="text-xs text-gray-500">{{ state.platform }} · {{ state.type }} · {{ q(state.schedulable && !state.quality_pause?.paused ? 'healthy' : 'disabled') }}</span>
          </section>
          <p v-if="loadError" role="alert" class="rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-700 dark:bg-red-950">{{ loadError }}</p>
          <section v-if="state?.quality_pause?.paused" class="space-y-2 rounded-lg border border-red-200 bg-red-50 p-4 text-sm text-red-900 dark:border-red-900 dark:bg-red-950 dark:text-red-200">
            <strong>{{ q('paused') }}</strong><p>{{ state.quality_pause.reason }} · #{{ state.quality_pause.run_id }}</p>
            <button class="btn btn-secondary btn-sm" :disabled="busy" @click="resume">{{ q('resume') }}</button>
          </section>
          <form ref="settingsForm" class="card" @submit.prevent="saveConfiguration(false)">
            <div class="flex flex-wrap gap-1 border-b border-gray-100 p-3 dark:border-dark-600" role="tablist" :aria-label="q('title')">
              <button v-for="test in tests" :key="test" type="button" role="tab" :disabled="busy" :aria-selected="form.test === test" :class="['rounded-lg px-4 py-2 text-sm font-medium', form.test === test ? 'bg-primary-600 text-white' : 'text-gray-500 hover:bg-gray-100 dark:hover:bg-dark-700']" @click="selectTest(test)">{{ q(test) }}</button>
            </div>
            <fieldset class="min-w-0 space-y-4 p-4 sm:p-5" :disabled="busy || stateLoading || !state">
              <div class="flex flex-wrap items-center justify-between gap-3">
                <div><h3 class="font-semibold">{{ q('configuration') }} <span v-if="editingPlan" class="font-mono text-xs text-gray-500">#{{ editingPlan }}</span></h3><p class="mt-1 text-xs" :class="dirty ? 'text-amber-700 dark:text-amber-400' : 'text-green-700 dark:text-green-400'" role="status" data-testid="quality-save-status">{{ q(dirty ? 'unsaved' : 'saved') }}</p></div>
                <button type="submit" class="btn btn-primary" data-testid="quality-save-config">{{ q(busy ? 'saving' : 'saveConfiguration') }}</button>
              </div>
              <p class="text-xs leading-relaxed text-gray-500">{{ q('configurationHint') }}</p>
              <p class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ q('compatibility') }}</p>
              <p v-if="form.test === 'siwc'" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-950 dark:text-amber-200">{{ q('siwcHint') }} <strong v-if="state && !state.siwc_bound">{{ q('unbound') }}</strong></p>
              <div class="grid gap-4 md:grid-cols-2">
                <label class="quality-label">{{ q('model') }}<input v-model.trim="form.model" class="input mt-1 w-full" list="quality-models" required maxlength="200" /><datalist id="quality-models"><option v-for="model in models" :key="model.id" :value="model.id">{{ model.display_name }}</option></datalist></label>
                <label class="quality-label">{{ q('effort') }}<select v-model="form.effort" class="input mt-1 w-full" :disabled="form.test === 'fingerprint' || form.test === 'siwc'"><option value="none">{{ q('defaultEffort') }}</option><option v-for="effort in efforts" :key="effort" :value="effort">{{ effort }}</option></select></label>
                <label class="quality-label">{{ q('context') }}<select v-model="form.context_mode" class="input mt-1 w-full" :disabled="form.test === 'siwc'"><option value="auto">{{ q('auto') }}</option><option value="minimal">{{ q('minimalContext') }}</option><option value="codex">{{ q('codexContext') }}</option></select></label>
                <label v-if="form.test === 'pelican'" class="quality-label">{{ q('variant') }}<select v-model="form.variant" class="input mt-1 w-full"><option value="original">{{ q('original') }}</option><option value="all-in-one">{{ q('allInOne') }}</option></select></label>
                <label class="quality-label">{{ q('runs') }}<input v-model.number="form.runs" type="number" min="1" max="10" required class="input mt-1 w-full" /></label>
                <label class="quality-label">{{ q('timeout') }}<input v-model.number="form.timeout_seconds" type="number" min="30" max="1800" required class="input mt-1 w-full" /></label>
                <label v-if="form.test === 'fingerprint'" class="quality-label">{{ q('sampleConcurrency') }}<input v-model.number="form.sample_concurrency" type="number" min="1" max="3" required class="input mt-1 w-full" /></label>
                <label v-if="form.test === 'fingerprint'" class="quality-label">{{ q('confidence') }}<input v-model.number="form.fingerprint_confidence" type="number" min="0.5" max="1" step="0.01" required class="input mt-1 w-full" /></label>
              </div>
              <div class="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
                <label class="flex items-center gap-2 text-sm font-medium"><input v-model="form.stop_on_failure" type="checkbox" />{{ q('stopOnFailure') }}</label>
                <label v-if="form.stop_on_failure && form.test !== 'pelican'" class="flex flex-wrap items-center gap-3 text-sm">{{ q('confirmations') }}<input v-model.number="form.failure_threshold" type="number" min="1" max="5" required class="input w-20" /></label>
                <p class="text-xs leading-relaxed text-gray-500">{{ q('heuristic') }}</p>
              </div>
              <div class="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
                <label class="flex items-center gap-2 text-sm font-medium"><input v-model="planEnabled" type="checkbox" data-testid="quality-schedule-enabled" />{{ q('enableSchedule') }}</label>
                <label class="quality-label">{{ q('interval') }}<input v-model.number="interval" type="number" min="5" max="10080" required class="input mt-1 block w-36" data-testid="quality-interval" /></label>
                <p class="text-xs leading-relaxed text-gray-500">{{ q('scheduleHint') }}</p>
              </div>
              <details v-if="prompt" class="text-xs"><summary class="cursor-pointer text-gray-500">{{ q('prompt') }}</summary><pre class="mt-2 max-h-72 overflow-auto whitespace-pre-wrap rounded-lg bg-gray-50 p-3 dark:bg-dark-800">{{ prompt }}</pre></details>
              <label class="flex items-center gap-2 text-sm"><input v-model="form.retest_paused" type="checkbox" />{{ q('retestPaused') }}</label>
              <p class="text-xs text-gray-500">{{ q('quota') }}</p>
              <div class="flex flex-wrap gap-2 border-t border-gray-100 pt-4 dark:border-dark-600">
                <button type="button" class="btn btn-secondary" :disabled="busy || !selected.size" data-testid="quality-save-batch" @click="saveConfiguration(true)">{{ q('saveBatchConfigurations') }}</button>
                <button type="button" class="btn btn-secondary" :disabled="busy || !state || active" data-testid="quality-run" @click="runTests(false)">{{ q('run') }}</button>
                <button type="button" class="btn btn-secondary" :disabled="busy || !selected.size" @click="runTests(true)">{{ q('runBatch', { count: selected.size }) }}</button>
                <button v-if="selected.size" type="button" class="btn btn-secondary" :disabled="busy" @click="cancelSelected">{{ q('cancelSelected') }}</button>
                <button v-if="active" type="button" class="btn btn-secondary" :disabled="busy" @click="cancel">{{ q('cancel') }}</button>
              </div>
            </fieldset>
          </form>
          <section v-if="batchReport.length" class="card p-4 text-sm" aria-live="polite"><ul class="max-h-48 space-y-1 overflow-auto"><li v-for="line in batchReport" :key="line">{{ line }}</li></ul></section>

          <section class="card space-y-4 p-4 sm:p-5">
            <div class="flex flex-wrap items-center justify-between gap-3"><h3 class="font-semibold">{{ q('savedConfigurations') }}</h3><button class="btn btn-secondary btn-sm" :disabled="busy || !state || stateLoading" data-testid="quality-new-config" @click="newConfiguration">{{ q('newConfiguration') }}</button></div>
            <p class="text-xs text-gray-500">{{ q('savedConfigurationsHint') }}</p>
            <div v-if="state?.plans.length" class="divide-y divide-gray-100 dark:divide-dark-600">
              <div v-for="plan in state.plans" :key="plan.id" class="flex flex-wrap items-center justify-between gap-3 py-3 text-sm">
                <div><p><span class="font-mono text-xs text-gray-500">#{{ plan.id }}</span> {{ q(plan.spec.test) }} · {{ plan.spec.model }} <span v-if="editingPlan === plan.id" class="ml-2 text-xs text-primary-600 dark:text-primary-400">{{ q('currentConfiguration') }}</span></p><p class="mt-1 text-xs text-gray-500">{{ q(plan.enabled ? 'scheduleEnabled' : 'scheduleDisabled') }} · {{ plan.interval_minutes }} min<span v-if="plan.enabled"> · {{ q('nextRun') }} {{ formatTime(plan.next_run_at) }}</span></p></div>
                <div class="flex gap-2"><button class="btn btn-secondary btn-sm" :disabled="busy" @click="editPlan(plan)">{{ q('editPlan') }}</button><button class="btn btn-secondary btn-sm" :disabled="busy" @click="deletePlan(plan.id)">{{ q('deletePlan') }}</button></div>
              </div>
            </div>
            <p v-else class="text-sm text-gray-500">{{ q('noConfigurations') }}</p>
          </section>

          <section class="card overflow-hidden">
            <div class="flex flex-wrap items-center justify-between gap-2 p-4"><h3 class="font-semibold">{{ q('history') }} · {{ q(form.test) }}</h3><button class="btn btn-secondary btn-sm" :disabled="busy || !state" @click="clearHistory">{{ q('clear') }}</button></div>
            <div class="overflow-x-auto"><table class="w-full text-left text-sm"><thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-800"><tr><th class="p-3">{{ q('time') }}</th><th class="p-3">{{ q('model') }}</th><th class="p-3">{{ q('source') }}</th><th class="p-3">{{ q('result') }}</th><th class="p-3"><span class="sr-only">{{ q('details') }}</span></th></tr></thead><tbody>
              <tr v-for="run in filteredRuns" :key="run.id" class="border-t border-gray-100 dark:border-dark-600"><td class="whitespace-nowrap p-3 text-xs">{{ formatTime(run.created_at) }}</td><td class="p-3 font-mono text-xs">{{ run.spec.model }}</td><td class="p-3 text-xs">{{ q(run.plan_revision ? 'scheduled' : 'manual') }}</td><td class="p-3"><span :class="statusClass(run)">{{ q(run.state === 'completed' ? run.result.status : run.state) }}</span><span v-if="run.paused_account" class="ml-2 text-xs text-red-600">{{ q('paused') }}</span></td><td class="p-3"><button class="btn btn-secondary btn-sm" :disabled="busy" @click="openDetails(run)">{{ q('details') }}</button></td></tr>
              <tr v-if="!filteredRuns.length"><td colspan="5" class="p-6 text-center text-sm text-gray-500">{{ stateLoading ? t('common.loading') : q('noHistory') }}</td></tr>
            </tbody></table></div>
          </section>
          <details v-if="metadata" class="text-xs text-gray-500"><summary class="cursor-pointer">{{ q('fingerprintSource') }}</summary><p class="my-2 break-all font-mono">{{ metadata.detector_revision }}</p><pre class="max-h-48 overflow-auto whitespace-pre-wrap">{{ metadata.fingerprint_license }}</pre></details>
        </main>
      </div>
      <AccountQualityDetails :run="detail" @close="detail = null" @reviewed="reviewed" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import AccountQualityDetails from '@/components/admin/account/AccountQualityDetails.vue'
import { accountsAPI } from '@/api/admin/accounts'
import { accountQualityAPI, type QualityMetadata, type QualityPlan, type QualityRequest, type QualityRun, type QualityState, type QualityTest } from '@/api/admin/accountQuality'
import type { AccountListItem, ClaudeModel } from '@/types'
import { useAppStore } from '@/stores/app'

const { t } = useI18n()
const app = useAppStore()
const route = useRoute()
const router = useRouter()
const q = (key: string, args: Record<string, string | number> = {}) => t(`admin.accountQuality.${key}`, args)
const tests: QualityTest[] = ['candy', 'fingerprint', 'pelican', 'siwc']
const efforts = ['minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra']
const defaultSpec = (test: QualityTest, model = ''): QualityRequest => ({ test, model, effort: 'none', variant: 'original', context_mode: 'auto', runs: 1, failure_threshold: 2, stop_on_failure: true, timeout_seconds: 300, sample_concurrency: 1, fingerprint_confidence: 0.8, retest_paused: false })
const form = reactive<QualityRequest>(defaultSpec('candy'))
const settingsForm = ref<HTMLFormElement>()
const accounts = ref<AccountListItem[]>([])
const models = ref<ClaudeModel[]>([])
const selected = ref(new Set<number>())
const currentID = ref<number | null>(null)
const state = ref<QualityState | null>(null)
const metadata = ref<QualityMetadata | null>(null)
const detail = ref<QualityRun | null>(null)
const listLoading = ref(false)
const stateLoading = ref(false)
const busy = ref(false)
const loadError = ref('')
const search = ref('')
const page = ref(1)
const total = ref(0)
const interval = ref(360)
const planEnabled = ref(false)
const editingPlan = ref<number | null>(null)
const savedSignature = ref('')
type EditorDraft = { spec: QualityRequest; interval: number; enabled: boolean; planID: number | null; savedSignature: string }
const drafts = new Map<string, EditorDraft>()
const batchReport = ref<string[]>([])
let disposed = false
let stateVersion = 0
let listVersion = 0
let detailVersion = 0
let editorReady = false
let timer: ReturnType<typeof setTimeout> | undefined
const filteredRuns = computed(() => state.value?.runs.filter(run => run.spec.test === form.test) ?? [])
const active = computed(() => state.value?.runs.some(run => run.state === 'queued' || run.state === 'running') ?? false)
const allPageSelected = computed(() => accounts.value.length > 0 && accounts.value.every(account => selected.value.has(account.id)))
const prompt = computed(() => form.test === 'candy' ? metadata.value?.candy_prompt : form.test === 'pelican' ? metadata.value?.variants.find(v => v.id === form.variant)?.prompt : '')
const formatTime = (time: string) => new Date(time).toLocaleString()
const errorMessage = (error: unknown) => {
  const responseError = error as { response?: { data?: { message?: string } }; message?: string }
  return responseError.response?.data?.message || responseError.message || q('actionError')
}
const requestSpec = (): QualityRequest => ({ ...form, effort: form.test === 'fingerprint' || form.test === 'siwc' ? 'none' : form.effort })
// Diagnostic retesting is an explicit manual action, never an automatic schedule setting.
const configurationPayload = () => ({ spec: { ...requestSpec(), retest_paused: false }, enabled: planEnabled.value, interval_minutes: interval.value })
const dirty = computed(() => JSON.stringify(configurationPayload()) !== savedSignature.value)
const draftKey = (id: number, test: QualityTest) => `${id}:${test}`
function rememberEditor() {
  if (!currentID.value || state.value?.account_id !== currentID.value) return
  drafts.set(draftKey(currentID.value, form.test), { spec: { ...form }, interval: interval.value, enabled: planEnabled.value, planID: editingPlan.value, savedSignature: savedSignature.value })
}
function applyPlan(plan: QualityPlan) {
  Object.assign(form, defaultSpec(plan.spec.test), plan.spec, { retest_paused: false })
  editingPlan.value = plan.id; interval.value = plan.interval_minutes; planEnabled.value = plan.enabled
  savedSignature.value = JSON.stringify(configurationPayload())
}
function loadEditor() {
  const id = currentID.value
  if (!id || state.value?.account_id !== id) return
  const draft = drafts.get(draftKey(id, form.test))
  if (draft) {
    Object.assign(form, draft.spec); interval.value = draft.interval; planEnabled.value = draft.enabled; editingPlan.value = draft.planID; savedSignature.value = draft.savedSignature
    return
  }
  const matching = state.value.plans.filter(plan => plan.spec.test === form.test).slice().reverse()
  const plan = matching.find(value => value.enabled) ?? matching[0]
  if (plan) applyPlan(plan)
  else {
    Object.assign(form, defaultSpec(form.test, models.value[0]?.id))
    interval.value = 360; planEnabled.value = false; editingPlan.value = null; savedSignature.value = ''
  }
}
function selectTest(test: QualityTest) {
  if (test === form.test || busy.value) return
  rememberEditor(); Object.assign(form, defaultSpec(test, models.value[0]?.id)); loadEditor()
}
function toggleSelected(id: number) { const next = new Set(selected.value); if (next.has(id)) next.delete(id); else next.add(id); selected.value = next }
function togglePage() { const next = new Set(selected.value); for (const account of accounts.value) { if (allPageSelected.value) next.delete(account.id); else next.add(account.id) } selected.value = next }
function statusClass(run: QualityRun) { return run.result.status === 'passed' ? 'text-green-700 dark:text-green-400' : run.result.confirmed_failure ? 'text-red-600 dark:text-red-400' : 'text-gray-600 dark:text-gray-400' }
async function loadAccounts() {
  const version = ++listVersion
  listLoading.value = true
  try { const data = await accountsAPI.list(page.value, 20, { search: search.value, lite: 'true' }); if (disposed || version !== listVersion) return; accounts.value = data.items; total.value = data.total; if (!currentID.value && data.items[0]) void selectAccount(data.items[0].id) }
  catch (error) { if (!disposed && version === listVersion) app.showError(errorMessage(error)) }
  finally { if (version === listVersion) listLoading.value = false }
}
function searchAccounts() { page.value = 1; void loadAccounts() }
async function selectAccount(id: number) {
  if (currentID.value === id || busy.value) return
  rememberEditor()
  currentID.value = id; state.value = null; models.value = []; editingPlan.value = null; detail.value = null; detailVersion++; loadError.value = ''
  editorReady = false
  Object.assign(form, defaultSpec(form.test)); interval.value = 360; planEnabled.value = false; savedSignature.value = ''
  void router.replace({ query: { ...route.query, account: String(id) } })
  const modelPromise = accountsAPI.getAvailableModels(id).then(value => { if (!disposed && currentID.value === id) { models.value = value; if (!form.model && value[0]) form.model = value[0].id } }).catch(() => { /* Custom model IDs remain usable when discovery is unsupported. */ })
  await Promise.all([refreshState(false), modelPromise])
}
async function refreshState(quiet = true) {
  const id = currentID.value
  if (!id || disposed) return
  const version = ++stateVersion
  if (!quiet) stateLoading.value = true
  try { const value = await accountQualityAPI.state(id); if (!disposed && version === stateVersion && currentID.value === id) { state.value = value; loadError.value = ''; if (!editorReady) { loadEditor(); editorReady = true } } }
  catch (error) { if (!disposed && version === stateVersion && currentID.value === id) loadError.value = `${q('loadError')}: ${errorMessage(error)}` }
  finally { if (version === stateVersion) stateLoading.value = false }
}
async function act(action: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  try { await action() } catch (error) { app.showError(errorMessage(error)) }
  finally { busy.value = false; await refreshState() }
}
async function forAccounts(ids: number[], action: (id: number) => Promise<unknown>, success: string) {
  // Bounded admin requests; the durable server queue controls model concurrency.
  batchReport.value = []
  let cursor = 0
  await Promise.all(Array.from({ length: Math.min(3, ids.length) }, async () => {
    while (cursor < ids.length && !disposed) { const id = ids[cursor++]!; try { await action(id); batchReport.value.push(`#${id} · ${success}`) } catch (error) { batchReport.value.push(`#${id} · ${errorMessage(error)}`) } }
  }))
}
async function runTests(batch: boolean) {
  if (!settingsForm.value?.reportValidity()) return
  const ids = batch ? [...selected.value] : currentID.value ? [currentID.value] : []
  const spec = requestSpec()
  await act(async () => { await forAccounts(ids, id => accountQualityAPI.run(id, spec), q('started')) })
}
async function cancel() { const id = currentID.value; if (id) await act(() => accountQualityAPI.cancel(id)) }
async function cancelSelected() { const ids = [...selected.value]; await act(() => forAccounts(ids, id => accountQualityAPI.cancel(id), q('cancelled'))) }
async function resume() { const id = currentID.value; if (id && window.confirm(q('resumeConfirm', { id }))) await act(async () => { await accountQualityAPI.resume(id); app.showSuccess(q('resumed')) }) }
async function clearHistory() { const id = currentID.value; const test = form.test; if (id && window.confirm(q('clearConfirm'))) await act(() => accountQualityAPI.clear(id, test)) }
function editPlan(plan: QualityPlan) { rememberEditor(); applyPlan(plan) }
function newConfiguration() { editingPlan.value = null; planEnabled.value = false; savedSignature.value = '' }
async function saveConfiguration(batch: boolean) {
  if (!settingsForm.value?.reportValidity()) return
  if (!Number.isInteger(interval.value) || interval.value < 5 || interval.value > 10080) { app.showError(q('invalidInterval')); return }
  const ids = batch ? [...selected.value] : currentID.value ? [currentID.value] : []
  const payload = configurationPayload()
  const accountID = currentID.value
  const selectedPlanID = editingPlan.value ?? undefined
  const save = async (id: number) => {
    let planID = selectedPlanID
    if (id !== accountID) {
      const target = await accountQualityAPI.state(id)
      const matching = target.plans.filter(plan => plan.spec.test === payload.spec.test)
      if (matching.length > 1) throw new Error(q('ambiguousConfigurations'))
      planID = matching[0]?.id
    }
    const saved = await accountQualityAPI.savePlan(id, payload, planID)
    if (!disposed && currentID.value === id && form.test === payload.spec.test) {
      editingPlan.value = saved.id; savedSignature.value = JSON.stringify(payload); rememberEditor()
    } else {
      // A later account switch must read the new persisted configuration, not a stale local draft.
      drafts.delete(draftKey(id, payload.spec.test))
    }
  }
  await act(async () => {
    if (batch) await forAccounts(ids, save, q('configurationSaved'))
    else if (accountID) { await save(accountID); app.showSuccess(q('configurationSaved')) }
  })
}
async function deletePlan(planID: number) {
  const id = currentID.value
  if (id) await act(async () => {
    await accountQualityAPI.deletePlan(id, planID)
    for (const [key, draft] of drafts) if (key.startsWith(`${id}:`) && draft.planID === planID) drafts.delete(key)
    if (state.value?.account_id === id) state.value.plans = state.value.plans.filter(plan => plan.id !== planID)
    if (editingPlan.value === planID) { editingPlan.value = null; loadEditor() }
  })
}
async function openDetails(run: QualityRun) {
  const version = ++detailVersion
  await act(async () => { const value = await accountQualityAPI.detail(run.account_id, run.id); if (!disposed && version === detailVersion && currentID.value === run.account_id) detail.value = value })
}
async function reviewed() { detail.value = null; await refreshState() }
async function poll() { if (disposed) return; if (document.visibilityState !== 'hidden') await refreshState(); if (!disposed) timer = setTimeout(poll, active.value ? 3000 : 15000) }
onMounted(async () => {
  const id = Number(route.query.account)
  const initial = Number.isSafeInteger(id) && id > 0 ? selectAccount(id) : Promise.resolve()
  await Promise.all([initial, loadAccounts(), accountQualityAPI.metadata().then(value => { if (!disposed) metadata.value = value }).catch(() => {})])
  if (!disposed) timer = setTimeout(poll, 3000)
})
onUnmounted(() => { disposed = true; stateVersion++; listVersion++; detailVersion++; clearTimeout(timer) })
</script>

<style scoped>
.quality-label { @apply block text-sm font-medium text-gray-700 dark:text-gray-300; }
</style>
