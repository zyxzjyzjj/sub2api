<template>
  <BaseDialog :show="!!run" :title="`${q('details')} #${run?.id ?? ''}`" width="extra-wide" @close="$emit('close')">
    <div v-if="run" class="space-y-5">
      <p class="text-sm text-gray-500">#{{ run.account_id }} · {{ run.spec.model }} · {{ q(run.result.status || run.state) }}</p>
      <p v-if="run.result.message" role="status" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-950 dark:text-amber-200">{{ run.result.message }}</p>
      <article v-for="(result, index) in run.result.results || []" :key="index" class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600">
        <div class="flex flex-wrap justify-between gap-2 text-sm">
          <strong>{{ index + 1 }} · {{ q(run.result.reviewed ? run.result.status : result.status) }}</strong>
          <span class="font-mono text-xs text-gray-500">{{ q('attempts') }} {{ result.attempts }} · {{ q('duration') }} {{ (result.duration_ms / 1000).toFixed(1) }} s</span>
        </div>
        <p class="text-xs text-gray-500">
          {{ q('tokens') }}:
          <span v-if="result.usage_reported_requests" class="font-mono">{{ result.input_tokens }} / {{ result.output_tokens }} / {{ result.reasoning_reported_requests ? result.reasoning_tokens : '—' }}</span>
          <span v-else>{{ q('unknownUsage') }}</span>
          <span v-if="result.usage_reported_requests && result.usage_reported_requests < result.usage_requests"> · {{ q('partialUsage') }}</span>
        </p>
        <p v-if="result.error" role="alert" class="whitespace-pre-wrap break-words text-sm text-red-600 dark:text-red-400">{{ result.error }} <span v-if="result.error_code">({{ result.error_code }})</span></p>
        <!-- Only sanitized answer Markdown is rendered. Model markup belongs in the opaque iframe below. -->
        <details v-if="result.answer" open>
          <summary class="cursor-pointer text-sm font-medium">{{ q('answer') }}</summary>
          <div class="quality-answer mt-2 max-h-96 overflow-auto rounded-lg bg-gray-50 p-4 text-sm dark:bg-dark-800" v-html="qualityAnswerHTML(result.answer)"></div>
        </details>
        <div v-if="result.attribution" class="space-y-2">
          <h4 class="text-sm font-semibold">{{ q('attribution') }}</h4>
          <p v-if="result.expected_model" class="text-xs text-gray-500">{{ q('expectedModel') }}: {{ result.expected_model }}</p>
          <p class="text-sm">{{ q('matchedModel') }}: <strong>{{ result.attribution.prediction_name || result.attribution.prediction }}</strong> · {{ percent(result.attribution.probability) }} · {{ result.attribution.used_outputs }}/{{ result.samples?.length ?? '—' }}</p>
          <div class="max-h-64 overflow-auto rounded-lg border border-gray-200 dark:border-dark-600">
            <table class="w-full text-left text-xs">
              <thead><tr class="bg-gray-50 dark:bg-dark-800"><th class="p-2">{{ q('model') }}</th><th class="p-2">{{ q('probability') }}</th></tr></thead>
              <tbody><tr v-for="candidate in result.attribution.results" :key="candidate.model" class="border-t border-gray-100 dark:border-dark-700"><td class="p-2">{{ candidate.display_name || candidate.model }}</td><td class="p-2 font-mono">{{ percent(candidate.probability) }}</td></tr></tbody>
            </table>
          </div>
        </div>
        <details v-if="result.samples?.length">
          <summary class="cursor-pointer text-sm font-medium">{{ q('samples') }} ({{ result.samples.length }})</summary>
          <details v-for="(sample, sampleIndex) in result.samples" :key="sampleIndex" class="mt-2 rounded-lg border border-gray-200 p-3 text-xs dark:border-dark-600">
            <summary class="cursor-pointer">{{ sampleIndex + 1 }} · {{ sample.parsed_numbers }}/{{ sample.expected_count }} · {{ q(sample.accepted ? 'passed' : 'error') }} · {{ sample.attempts }} {{ q('attempts') }}</summary>
            <pre class="mt-3 whitespace-pre-wrap break-words">{{ sample.instructions }}{{ sample.instructions ? '\n\n' : '' }}{{ sample.prompt }}</pre>
            <pre class="mt-3 max-h-60 overflow-auto whitespace-pre-wrap break-words">{{ sample.error || sample.text }}</pre>
          </details>
        </details>
        <div v-if="result.html" class="space-y-2">
          <div class="flex items-center justify-between gap-3"><h4 class="text-sm font-semibold">{{ q('preview') }}</h4><button class="btn btn-secondary btn-sm" @click="animationIndex = animationIndex === index ? null : index">{{ q(animationIndex === index ? 'stopAnimation' : 'play') }}</button></div>
          <p class="text-xs text-gray-500">{{ q('previewHint') }}</p>
          <iframe :key="`${run.id}-${index}-${animationIndex === index}`" :title="q('preview')" :sandbox="animationIndex === index ? 'allow-scripts' : ''" referrerpolicy="no-referrer" :srcdoc="qualityPreviewDocument(result.html, animationIndex === index)" class="h-[420px] w-full rounded-lg border border-gray-200 bg-white"></iframe>
          <details><summary class="cursor-pointer text-sm">HTML / SVG</summary><pre class="mt-2 max-h-72 overflow-auto whitespace-pre-wrap break-words rounded bg-gray-50 p-3 text-xs dark:bg-dark-800">{{ result.html }}</pre></details>
        </div>
      </article>
      <form v-if="run.state === 'completed' && run.result.status === 'review' && !run.result.reviewed" class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600" @submit.prevent>
        <p class="text-sm text-gray-500">{{ q('reviewHint') }}</p>
        <label class="block text-sm">{{ q('reviewReason') }}<textarea v-model="reason" class="input mt-1 w-full" rows="2" maxlength="1000"></textarea></label>
        <div class="flex gap-2"><button class="btn btn-secondary" :disabled="busy" @click="review(true)">{{ q('markPassed') }}</button><button class="btn bg-red-600 text-white hover:bg-red-700" :disabled="busy || reason.trim().length < 3" @click="review(false)">{{ q('markFailed') }}</button></div>
      </form>
      <p v-if="run.result.reviewed" class="text-sm text-gray-500">{{ q('reviewReason') }}: {{ run.result.review_reason || '—' }}</p>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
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

<style scoped>
.quality-answer :deep(pre) { overflow: auto; white-space: pre-wrap; }
.quality-answer :deep(p) { margin-bottom: 0.5rem; overflow-wrap: anywhere; }
.quality-answer :deep(a) { text-decoration: underline; }
</style>
