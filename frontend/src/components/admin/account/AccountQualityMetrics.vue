<template>
  <div class="quality-metrics">
    <span :title="q('duration')"><Icon name="clock" size="xs" aria-hidden="true" /><span>{{ (total.duration / 1000).toFixed(1) }}s</span></span>
    <span :title="`${q('inputTokens')}${partial ? ` · ${q('partialUsage')}` : ''}`"><Icon name="login" size="xs" aria-hidden="true" /><span>{{ total.reported ? number(total.input) : '—' }}</span></span>
    <span :title="`${q('outputTokens')}${partial ? ` · ${q('partialUsage')}` : ''}`"><Icon name="externalLink" size="xs" aria-hidden="true" /><span>{{ total.reported ? number(total.output) : '—' }}</span></span>
    <span v-if="total.reasoningReported" :title="q('reasoningTokens')"><Icon name="brain" size="xs" aria-hidden="true" /><span>{{ number(total.reasoning) }}</span></span>
    <span v-if="partial" :title="q('partialUsage')" class="quality-usage-partial">{{ q('partial') }}</span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { QualityResult } from '@/api/admin/accountQuality'

const props = defineProps<{ results: QualityResult[] | null }>()
const { t } = useI18n()
const q = (key: string) => t(`admin.accountQuality.${key}`)
const number = (value: number) => value.toLocaleString()
const total = computed(() => (props.results ?? []).reduce((sum, result) => ({ duration: sum.duration + result.duration_ms, input: sum.input + result.input_tokens, output: sum.output + result.output_tokens, reasoning: sum.reasoning + result.reasoning_tokens, reported: sum.reported + (result.usage_reported_requests || 0), requests: sum.requests + (result.usage_requests || 0), reasoningReported: sum.reasoningReported + (result.reasoning_reported_requests || 0) }), { duration: 0, input: 0, output: 0, reasoning: 0, reported: 0, requests: 0, reasoningReported: 0 }))
const partial = computed(() => total.value.reported > 0 && total.value.reported < total.value.requests)
</script>
