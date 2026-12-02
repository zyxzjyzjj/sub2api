<template>
  <BaseDialog :show="!!run" :title="`${q('details')} #${run?.id ?? ''}`" width="extra-wide" @close="$emit('close')">
    <div v-if="run" class="quality-theme quality-details">
      <div class="quality-detail-summary"><AccountQualityVerdict :test="run.spec.test" :status="qualityRunStatus(run)" :reviewed="run.result.reviewed" /><span class="quality-mono">#{{ run.account_id }} · {{ run.spec.model }}</span><span v-if="run.paused_account" class="quality-tag paused">{{ q('pausedShort') }}</span><span v-if="run.result.status === 'review'" class="quality-review-note">{{ q('review') }}</span></div>
      <p v-if="run.result.message" role="status" class="quality-notice">{{ run.result.message }}</p>
      <article v-for="(result, index) in run.result.results || []" :key="index" class="quality-history-card">
        <div class="quality-history-card-head"><span class="quality-mono">#{{ index + 1 }}</span><AccountQualityVerdict :test="run.spec.test" :status="run.result.reviewed ? run.result.status : result.status" :reviewed="run.result.reviewed" /><AccountQualityMetrics :results="[result]" /><span class="quality-mono">{{ q('attempts') }} {{ result.attempts }}</span></div>
        <div class="quality-history-card-body space-y-3">
        <p v-if="!result.usage_reported_requests" class="quality-muted">{{ q('unknownUsage') }}</p>
        <p v-if="result.error" role="alert" class="quality-detail-error">{{ result.error }} <span v-if="result.error_code">({{ result.error_code }})</span></p>
        <!-- Only sanitized answer Markdown is rendered. Model markup belongs in the opaque iframe below. -->
        <details v-if="result.answer" open>
          <summary><Icon name="chevronRight" size="xs" class="quality-chevron" aria-hidden="true" />{{ q('answer') }}</summary>
          <div class="quality-answer max-h-96 overflow-auto" v-html="qualityAnswerHTML(result.answer)"></div>
        </details>
        <div v-if="result.attribution" class="quality-ranking space-y-2">
          <h4>{{ q('matchedModel') }}: {{ result.attribution.prediction_name || result.attribution.prediction }} <span class="quality-mono">{{ percent(result.attribution.probability) }}</span></h4>
          <p v-if="result.expected_model" class="quality-muted">{{ q('expectedModel') }}: {{ result.expected_model }} · {{ result.attribution.used_outputs }}/{{ result.samples?.length ?? '—' }}</p>
          <div class="max-h-64 overflow-auto"><div v-for="candidate in result.attribution.results" :key="candidate.model" class="quality-ranking-row"><span>{{ candidate.display_name || candidate.model }}</span><progress v-if="candidate.probability != null" :aria-label="`${candidate.display_name || candidate.model} ${q('probability')}`" :value="candidate.probability" max="1"></progress><span v-else></span><span class="quality-mono">{{ percent(candidate.probability) }}</span></div></div>
        </div>
        <details v-if="result.samples?.length">
          <summary><Icon name="chevronRight" size="xs" class="quality-chevron" aria-hidden="true" />{{ q('samples') }} ({{ result.samples.length }})</summary>
          <details v-for="(sample, sampleIndex) in result.samples" :key="sampleIndex" class="quality-detail-error mt-2">
            <summary class="cursor-pointer">{{ sampleIndex + 1 }} · {{ sample.parsed_numbers }}/{{ sample.expected_count }} · {{ q(sample.accepted ? 'passed' : 'error') }} · {{ sample.attempts }} {{ q('attempts') }}</summary>
            <pre class="mt-3 whitespace-pre-wrap break-words">{{ sample.instructions }}{{ sample.instructions ? '\n\n' : '' }}{{ sample.prompt }}</pre>
            <pre class="mt-3 max-h-60 overflow-auto whitespace-pre-wrap break-words">{{ sample.error || sample.text }}</pre>
          </details>
        </details>
        <div v-if="result.html" class="space-y-2">
          <div class="flex items-center justify-between gap-3"><h4 class="text-sm font-semibold">{{ q('preview') }}</h4><button class="quality-button ghost small" @click="animationIndex = animationIndex === index ? null : index"><Icon name="play" size="xs" aria-hidden="true" />{{ q(animationIndex === index ? 'stopAnimation' : 'play') }}</button></div>
          <p class="quality-muted">{{ q('previewHint') }}</p>
          <iframe :key="`${run.id}-${index}-${animationIndex === index}`" :title="q('preview')" :sandbox="animationIndex === index ? 'allow-scripts' : ''" referrerpolicy="no-referrer" :srcdoc="qualityPreviewDocument(result.html, animationIndex === index)" class="quality-preview"></iframe>
          <details><summary class="cursor-pointer text-sm">HTML / SVG</summary><pre class="mt-2 max-h-72 overflow-auto whitespace-pre-wrap break-words rounded bg-gray-50 p-3 text-xs dark:bg-dark-800">{{ result.html }}</pre></details>
        </div>
        </div>
      </article>
      <form v-if="run.state === 'completed' && run.result.status === 'review' && !run.result.reviewed" class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600" @submit.prevent>
        <p class="text-sm text-gray-500">{{ q('reviewHint') }}</p>
        <label class="block text-sm">{{ q('reviewReason') }}<textarea v-model="reason" class="input mt-1 w-full" rows="2" maxlength="1000"></textarea></label>
        <div class="flex gap-2"><button class="quality-button ghost" :disabled="busy" @click="review(true)">{{ q('markPassed') }}</button><button class="quality-button danger" :disabled="busy || reason.trim().length < 3" @click="review(false)">{{ q('markFailed') }}</button></div>
      </form>
      <p v-if="run.result.reviewed" class="text-sm text-gray-500">{{ q('reviewReason') }}: {{ run.result.review_reason || '—' }}</p>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import AccountQualityVerdict from './AccountQualityVerdict.vue'
import AccountQualityMetrics from './AccountQualityMetrics.vue'
import { qualityRunStatus } from '@/utils/accountQualityStatus'
import '@/styles/account-quality.css'
import { accountQualityAPI, type QualityRun } from '@/api/admin/accountQuality'
import { qualityAnswerHTML, qualityPreviewDocument } from '@/utils/accountQualityPreview'
import { useAppStore } from '@/stores/app'

const props = defineProps<{ run: QualityRun | null }>()
const emit = defineEmits<{ close: []; reviewed: [] }>()
const { t } = useI18n()
const app = useAppStore()
const q = (key: string) => t(`admin.accountQuality.${key}`)
const reason = ref('')
const busy = ref(false)
const animationIndex = ref<number | null>(null)
watch(() => props.run?.id, () => { reason.value = ''; animationIndex.value = null })
const percent = (value: number | null) => value == null ? '—' : `${(value * 100).toFixed(1)}%`
async function review(passed: boolean) {
  if (!props.run || busy.value) return
  const { account_id, id } = props.run
  busy.value = true
  try { await accountQualityAPI.review(account_id, id, passed, reason.value.trim()); app.showSuccess(q('reviewSaved')); emit('reviewed') }
  catch (error) { app.showError(error instanceof Error ? error.message : q('actionError')) }
  finally { busy.value = false }
}
</script>
