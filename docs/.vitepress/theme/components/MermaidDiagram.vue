<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useData } from 'vitepress'

const props = withDefaults(
  defineProps<{
    encoded: string
    title?: string
    collapsible?: boolean
  }>(),
  {
    title: '',
    collapsible: false,
  }
)

const { isDark, lang } = useData()
const isZh = computed(() => lang.value.startsWith('zh'))

const code = computed(() => {
  try {
    return decodeURIComponent(props.encoded)
  } catch {
    return props.encoded
  }
})

const isOpen = ref(!props.collapsible)
const showSource = ref(false)
const svgHtml = ref('')
const renderError = ref('')
const copied = ref(false)

let renderCounter = 0

async function renderDiagram() {
  if (!isOpen.value || typeof window === 'undefined') return
  const src = code.value.trim()
  if (!src) return
  try {
    const mermaidMod = await import('mermaid')
    const mermaid = mermaidMod.default
    mermaid.initialize({
      startOnLoad: false,
      securityLevel: 'strict',
      theme: isDark.value ? 'dark' : 'neutral',
      fontFamily: 'ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", sans-serif',
      flowchart: { htmlLabels: true, curve: 'basis' },
    })
    renderCounter += 1
    const id = `lc-mmd-${Date.now()}-${renderCounter}`
    const { svg } = await mermaid.render(id, src)
    svgHtml.value = svg
    renderError.value = ''
  } catch (err) {
    renderError.value = err instanceof Error ? err.message : String(err)
  }
}

function onToggleDetails(event: Event) {
  const el = event.target as HTMLDetailsElement
  isOpen.value = el.open
}

async function copySource() {
  if (typeof navigator === 'undefined' || !navigator.clipboard) return
  await navigator.clipboard.writeText(code.value)
  copied.value = true
  setTimeout(() => {
    copied.value = false
  }, 1600)
}

onMounted(() => {
  if (isOpen.value) {
    void renderDiagram()
  }
})

watch([isOpen, isDark, code], () => {
  if (isOpen.value) {
    void renderDiagram()
  }
})

const summaryLabel = computed(() => {
  if (props.title) {
    return isZh.value
      ? `交互式 Mermaid 拓扑视图（${props.title}）`
      : `Interactive Mermaid Topology (${props.title})`
  }
  return isZh.value ? '交互式 Mermaid 图表' : 'Interactive Mermaid Diagram'
})
</script>

<template>
  <details
    v-if="collapsible"
    class="lc-mermaid-card lc-mermaid-collapsible"
    @toggle="onToggleDetails"
  >
    <summary class="lc-mermaid-summary">
      <span class="lc-mermaid-badge">Mermaid</span>
      <span>{{ summaryLabel }}</span>
    </summary>
    <div class="lc-mermaid-panel">
      <div class="lc-mermaid-toolbar">
        <button type="button" class="lc-mermaid-btn" @click="showSource = !showSource">
          {{ showSource ? (isZh ? '隐藏源码' : 'Hide .mmd source') : (isZh ? '查看 .mmd 源码' : 'View .mmd source') }}
        </button>
        <button type="button" class="lc-mermaid-btn" @click="copySource">
          {{ copied ? (isZh ? '已复制' : 'Copied') : (isZh ? '复制源码' : 'Copy source') }}
        </button>
      </div>
      <div v-if="renderError" class="lc-mermaid-error" role="alert">
        {{ renderError }}
      </div>
      <div v-else-if="svgHtml" class="lc-mermaid-canvas" v-html="svgHtml" />
      <div v-else class="lc-mermaid-loading">
        {{ isZh ? '正在渲染拓扑图…' : 'Rendering diagram…' }}
      </div>
      <pre v-if="showSource" class="lc-mermaid-source"><code>{{ code }}</code></pre>
    </div>
  </details>

  <div v-else class="lc-mermaid-card">
    <div class="lc-mermaid-toolbar">
      <span class="lc-mermaid-badge">Mermaid</span>
      <div class="lc-mermaid-actions">
        <button type="button" class="lc-mermaid-btn" @click="showSource = !showSource">
          {{ showSource ? (isZh ? '隐藏源码' : 'Hide source') : (isZh ? '查看源码' : 'View source') }}
        </button>
        <button type="button" class="lc-mermaid-btn" @click="copySource">
          {{ copied ? (isZh ? '已复制' : 'Copied') : (isZh ? '复制' : 'Copy') }}
        </button>
      </div>
    </div>
    <div v-if="renderError" class="lc-mermaid-error" role="alert">
      {{ renderError }}
    </div>
    <div v-else-if="svgHtml" class="lc-mermaid-canvas" v-html="svgHtml" />
    <pre v-else class="lc-mermaid-source"><code>{{ code }}</code></pre>
    <pre v-if="showSource && svgHtml" class="lc-mermaid-source"><code>{{ code }}</code></pre>
  </div>
</template>

<style scoped>
.lc-mermaid-card {
  margin: 1rem 0 1.5rem;
  border: 1px solid var(--lc-border-subtle);
  border-radius: 10px;
  background: var(--lc-surface-card);
  overflow: hidden;
}

.lc-mermaid-summary {
  display: flex;
  align-items: center;
  gap: 0.6rem;
  padding: 0.65rem 1rem;
  cursor: pointer;
  font-size: 0.875rem;
  font-weight: 600;
  color: var(--lc-text-secondary);
  background: var(--lc-surface-elevated);
  user-select: none;
  min-block-size: 38px;
}

.lc-mermaid-summary:hover {
  color: var(--vp-c-brand-1);
}

.lc-mermaid-badge {
  display: inline-flex;
  align-items: center;
  padding: 0.12rem 0.48rem;
  border-radius: 999px;
  font-size: 0.72rem;
  font-weight: 700;
  letter-spacing: 0.03em;
  text-transform: uppercase;
  background: var(--vp-c-brand-soft);
  color: var(--vp-c-brand-1);
}

.lc-mermaid-panel {
  border-top: 1px solid var(--lc-border-subtle);
}

.lc-mermaid-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.5rem 0.85rem;
  background: var(--lc-surface-elevated);
  border-bottom: 1px solid var(--lc-border-subtle);
}

.lc-mermaid-actions {
  display: flex;
  gap: 0.45rem;
}

.lc-mermaid-btn {
  min-block-size: 26px;
  padding: 0.2rem 0.6rem;
  border-radius: 6px;
  border: 1px solid var(--lc-border-strong);
  background: var(--lc-surface-card);
  color: var(--lc-text-secondary);
  font-size: 0.75rem;
  font-weight: 600;
  cursor: pointer;
}

.lc-mermaid-btn:hover {
  border-color: var(--vp-c-brand-1);
  color: var(--vp-c-brand-1);
}

.lc-mermaid-canvas {
  padding: 1rem;
  overflow-x: auto;
  display: flex;
  justify-content: center;
}

.lc-mermaid-canvas :deep(svg) {
  max-width: 100%;
  height: auto;
}

.lc-mermaid-loading {
  padding: 1.25rem;
  text-align: center;
  font-size: 0.85rem;
  color: var(--lc-text-muted);
}

.lc-mermaid-error {
  padding: 0.85rem 1rem;
  color: #dc2626;
  font-size: 0.82rem;
}

.lc-mermaid-source {
  margin: 0 !important;
  padding: 0.85rem 1rem;
  border-top: 1px solid var(--lc-border-subtle);
  background: var(--vp-c-bg-alt);
  font-size: 0.78rem;
  line-height: 1.55;
  overflow-x: auto;
}
</style>
