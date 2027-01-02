<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import DefaultTheme from 'vitepress/theme'
import { useData, useRouter, withBase } from 'vitepress'

const { Layout } = DefaultTheme
const { frontmatter, lang } = useData()
const router = useRouter()

const isZh = computed(() => lang.value.startsWith('zh'))
const fallbackRoute = computed(() => frontmatter.value.localeFallback as string | undefined)
const sharedLangNote = computed(() => frontmatter.value.sharedLangNote as string | undefined)

const docZoomDialog = ref<HTMLDialogElement | null>(null)
const zoomedImg = ref<{ src: string; alt: string } | null>(null)

function handleDocClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  if (!target) return

  // 1. Click-to-zoom for architecture diagrams inside markdown articles
  if (target.tagName === 'IMG' && target.closest('.vp-doc')) {
    const img = target as HTMLImageElement
    if (img.src.includes('architecture/') || img.alt.toLowerCase().includes('architecture') || img.alt.includes('架构') || img.alt.includes('流程') || img.alt.includes('平面')) {
      zoomedImg.value = { src: img.src, alt: img.alt || 'Architecture Diagram' }
      docZoomDialog.value?.showModal()
      return
    }
  }

  // 2. Prevent 404 when clicking the top-right language switcher on single-language pages
  if (fallbackRoute.value) {
    const anchor = target.closest('.VPNavBarTranslations a, .VPNavScreenTranslations a') as HTMLAnchorElement | null
    if (anchor) {
      event.preventDefault()
      void router.go(withBase(fallbackRoute.value))
    }
  }
}

function closeDocZoom() {
  docZoomDialog.value?.close()
}

function onBackdropClick(event: MouseEvent) {
  if (event.target === docZoomDialog.value) {
    closeDocZoom()
  }
}

onMounted(() => {
  document.addEventListener('click', handleDocClick)
})

onBeforeUnmount(() => {
  document.removeEventListener('click', handleDocClick)
})
</script>

<template>
  <Layout>
    <template #doc-before>
      <div v-if="sharedLangNote && fallbackRoute" class="lc-shared-spec-banner" role="note">
        <span>{{ sharedLangNote }}</span>
        <a :href="withBase(fallbackRoute)">
          {{ isZh ? '返回英文总览 →' : '查看中文导航目录 →' }}
        </a>
      </div>
    </template>
  </Layout>

  <dialog ref="docZoomDialog" class="lc-lightbox" aria-labelledby="lc-doc-zoom-title" @click="onBackdropClick">
    <div class="lc-lightbox-bar">
      <p id="lc-doc-zoom-title" class="lc-lightbox-title">{{ zoomedImg?.alt }}</p>
      <button type="button" class="lc-lightbox-close" @click="closeDocZoom">
        {{ isZh ? '关闭 (Esc)' : 'Close (Esc)' }}
      </button>
    </div>
    <div v-if="zoomedImg" class="lc-lightbox-body">
      <img :src="zoomedImg.src" :alt="zoomedImg.alt" />
    </div>
  </dialog>
</template>
