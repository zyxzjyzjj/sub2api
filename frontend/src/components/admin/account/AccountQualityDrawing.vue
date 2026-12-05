<template>
  <div ref="stage" class="quality-drawing">
    <iframe v-if="visible && html" :key="String(playing)" ref="frame" :title="title"
      src="/api/v1/quality/drawing-frame" sandbox="allow-scripts" referrerpolicy="no-referrer"
      tabindex="-1" :style="{ transform: `scale(${scale})` }"></iframe>
    <slot />
  </div>
</template>

<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref } from 'vue'
import { qualityPreviewDocument } from '@/utils/accountQualityPreview'

const props = defineProps<{ html?: string; playing?: boolean; title: string }>()
const emit = defineEmits<{ visible: [] }>()
const stage = ref<HTMLElement>()
const frame = ref<HTMLIFrameElement>()
const visible = ref(false)
const scale = ref(1)
let resize: ResizeObserver | undefined
let intersection: IntersectionObserver | undefined
let delivered: Window | null = null

function receive(event: MessageEvent) {
  const target = frame.value?.contentWindow
  if (!target || event.source !== target || event.origin !== 'null' ||
      event.data !== 'account-quality-drawing-ready' || !event.ports[0] || !props.html || delivered === target) return
  delivered = target
  const port = event.ports[0]
  port.postMessage({ html: qualityPreviewDocument(props.html), playing: !!props.playing })
  port.close()
}

onMounted(() => {
  window.addEventListener('message', receive)
  if (!stage.value) return
  resize = new ResizeObserver(([entry]) => { if (entry) scale.value = entry.contentRect.width / 800 })
  resize.observe(stage.value)
  intersection = new IntersectionObserver(([entry]) => {
    visible.value = !!entry?.isIntersecting
    if (visible.value) emit('visible')
    else delivered = null
  })
  intersection.observe(stage.value)
})
onBeforeUnmount(() => {
  window.removeEventListener('message', receive)
  resize?.disconnect()
  intersection?.disconnect()
})
</script>
