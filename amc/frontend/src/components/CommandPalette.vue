<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '../api'
import AppIcon from './AppIcon.vue'

const emit = defineEmits(['close', 'open'])
const query = ref('')
const items = ref([])
const active = ref(0)
const loading = ref(false)
const inputEl = ref(null)
const listEl = ref(null)
const prevFocus = document.activeElement
let seq = 0
let timer = null

const kindMeta = {
  nav: { label: '前往', icon: 'arrow' },
  memory: { label: '记忆', icon: 'library' },
  feed: { label: '精选', icon: 'spark' },
  hot: { label: '热榜', icon: 'clock' },
  chat: { label: '聊天', icon: 'chat' },
  doc: { label: '文档', icon: 'file' },
}

function meta(kind) {
  return kindMeta[kind] || { label: '结果', icon: 'search' }
}

async function run() {
  const mySeq = ++seq
  loading.value = true
  try {
    const res = await api.paletteSearch(query.value.trim(), 40)
    if (mySeq !== seq) return
    items.value = res || []
    active.value = 0
  } catch {
    if (mySeq === seq) items.value = []
  } finally {
    if (mySeq === seq) loading.value = false
  }
}

watch(query, () => {
  // 输入变化立即使旧请求失效，而不是等 140ms 防抖结束后才失效。
  seq += 1
  if (timer) clearTimeout(timer)
  timer = setTimeout(run, 140)
})

function choose(it) {
  if (!it) return
  emit('open', it)
  emit('close')
}

function onKey(e) {
  if (e.key === 'Escape') {
    e.preventDefault()
    emit('close')
    return
  }
  if (e.key === 'Tab') {
    // 搜索面板使用方向键选择结果，Tab 始终留在搜索框，避免焦点落到底层页面。
    e.preventDefault()
    inputEl.value?.focus()
    return
  }
  if (!items.value.length) return
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    active.value = (active.value + 1) % items.value.length
    scrollActive()
    return
  }
  if (e.key === 'ArrowUp') {
    e.preventDefault()
    active.value = (active.value - 1 + items.value.length) % items.value.length
    scrollActive()
    return
  }
  if (e.key === 'Enter') {
    e.preventDefault()
    choose(items.value[active.value])
  }
}

function scrollActive() {
  nextTick(() => {
    const el = listEl.value?.querySelector('.palette-item.is-active')
    if (el && el.scrollIntoView) el.scrollIntoView({ block: 'nearest' })
  })
}

onMounted(async () => {
  await nextTick()
  if (inputEl.value) inputEl.value.focus()
  run()
})

onBeforeUnmount(() => {
  seq += 1
  if (timer) clearTimeout(timer)
  if (prevFocus && typeof prevFocus.focus === 'function') {
    prevFocus.focus({ preventScroll: true })
  }
})

const hasQuery = computed(() => query.value.trim().length > 0)
</script>

<template>
  <div class="palette-mask" @click.self="emit('close')">
    <div class="palette" role="dialog" aria-modal="true" aria-label="全局搜索" @keydown="onKey">
      <div class="palette-input">
        <AppIcon name="search" :size="16" />
        <input
          ref="inputEl"
          v-model="query"
          type="text"
          placeholder="搜索记忆、精选、热榜、聊天、文档，或跳转页面…"
          aria-label="全局搜索"
        />
        <kbd>Esc</kbd>
      </div>

      <div ref="listEl" class="palette-list">
        <div v-if="loading && !items.length" class="palette-empty">搜索中…</div>
        <div v-else-if="!items.length" class="palette-empty">
          {{ hasQuery ? '没有匹配结果' : '输入关键词开始搜索' }}
        </div>
        <button
          v-for="(it, i) in items"
          :key="it.kind + it.ref + i"
          class="palette-item"
          :class="{ 'is-active': i === active }"
          @mouseenter="active = i"
          @click="choose(it)"
        >
          <span class="palette-kind"><AppIcon :name="meta(it.kind).icon" :size="14" /></span>
          <span class="palette-text">
            <span class="palette-title">{{ it.title }}</span>
            <span class="palette-sub">{{ it.sub }}</span>
          </span>
          <span class="palette-badge">{{ meta(it.kind).label }}</span>
        </button>
      </div>

      <div class="palette-foot">
        <span><kbd>↑</kbd><kbd>↓</kbd> 选择</span>
        <span><kbd>Enter</kbd> 打开</span>
        <span><kbd>Esc</kbd> 关闭</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.palette-mask {
  position: fixed;
  inset: 0;
  z-index: 60;
  background: rgba(12, 14, 18, 0.38);
  backdrop-filter: blur(3px);
  display: flex;
  align-items: flex-start;
  justify-content: center;
  padding-top: 12vh;
}
.palette {
  width: min(620px, 92vw);
  max-height: 66vh;
  display: flex;
  flex-direction: column;
  background: var(--surface);
  color: var(--text);
  border: 1px solid var(--line);
  border-radius: var(--card-radius, 16px);
  box-shadow: 0 24px 70px rgba(0, 0, 0, 0.32);
  overflow: hidden;
}
.palette-input {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 14px 16px;
  border-bottom: 1px solid var(--line);
  color: var(--muted);
}
.palette-input input {
  flex: 1;
  border: 0;
  outline: 0;
  background: transparent;
  color: var(--text);
  font-size: 15px;
}
.palette-list {
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  scrollbar-gutter: stable;
  scrollbar-width: thin;
  scrollbar-color: var(--line-strong) transparent;
  padding: 6px;
}
.palette-item {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 10px;
  border: 0;
  border-radius: 10px;
  background: transparent;
  color: var(--text);
  text-align: left;
  cursor: pointer;
}
.palette-item.is-active {
  background: color-mix(in srgb, var(--surface) 74%, var(--accent) 16%);
}
.palette-kind {
  width: 26px;
  height: 26px;
  flex: none;
  display: grid;
  place-items: center;
  border-radius: 8px;
  background: color-mix(in srgb, var(--surface) 66%, var(--accent) 18%);
  color: var(--accent);
}
.palette-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
}
.palette-title {
  font-size: 13.5px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.palette-sub {
  font-size: 11.5px;
  color: var(--muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.palette-badge {
  font-size: 11px;
  color: var(--muted);
  flex: none;
}
.palette-empty {
  padding: 26px 12px;
  text-align: center;
  color: var(--muted);
  font-size: 13px;
}
.palette-foot {
  display: flex;
  gap: 16px;
  padding: 9px 16px;
  border-top: 1px solid var(--line);
  color: var(--muted);
  font-size: 11.5px;
}
kbd {
  display: inline-block;
  min-width: 16px;
  padding: 1px 5px;
  margin-right: 3px;
  border: 1px solid var(--line);
  border-radius: 5px;
  font-size: 10.5px;
  font-family: var(--mono, monospace);
  text-align: center;
}
</style>
