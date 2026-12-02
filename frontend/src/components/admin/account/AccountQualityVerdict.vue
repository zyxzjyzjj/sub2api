<template>
  <span :class="['quality-verdict', verdict.tone, { 'quality-verdict-mark': compact, 'quality-verdict-dim': dim }]" :title="title || label" :aria-label="compact ? (title || label) : undefined" :data-quality-tone="verdict.tone">
    <Icon :name="verdict.icon" size="sm" :class="{ 'quality-spin': status === 'running' }" aria-hidden="true" />
    <span v-if="!compact">{{ label }}</span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { qualityStatus } from '@/utils/accountQualityStatus'
import type { QualityTest } from '@/api/admin/accountQuality'

const props = defineProps<{ test: QualityTest; status: string; reviewed?: boolean; compact?: boolean; dim?: boolean; title?: string }>()
const { t } = useI18n()
const verdict = computed(() => qualityStatus(props.test, props.status))
const label = computed(() => t(`admin.accountQuality.${verdict.value.label}`))
</script>
