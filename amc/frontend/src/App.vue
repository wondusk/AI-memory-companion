<script setup>
import { computed, onMounted, provide, ref } from 'vue'
import { api, formatError } from './api'
import Dashboard from './views/Dashboard.vue'
import Memory from './views/Memory.vue'
import Chat from './views/Chat.vue'
import Capture from './views/Capture.vue'
import Guide from './views/Guide.vue'
import Pet from './views/Pet.vue'

const mode = ref('center')
const tab = ref('dashboard')
const toast = ref(null)
const fatal = ref('')
let toastTimer = null

onMounted(() => {
  window.addEventListener('error', (e) => {
    fatal.value = '渲染错误：' + (e.message || e.error || '未知')
  })
  window.addEventListener('unhandledrejection', (e) => {
    fatal.value = '未处理异常：' + (e.reason?.message || e.reason || '未知')
  })
})

function notify(message, kind = 'ok') {
  toast.value = { message, kind }
  if (toastTimer) clearTimeout(toastTimer)
  toastTimer = setTimeout(() => { toast.value = null }, 4200)
}
provide('notify', notify)

const views = { dashboard: Dashboard, memory: Memory, chat: Chat, capture: Capture, guide: Guide }
const currentView = computed(() => views[tab.value] || Dashboard)

const navItems = [
  { key: 'dashboard', icon: '◎', label: '概览' },
  { key: 'memory', icon: '▤', label: '记忆库' },
  { key: 'chat', icon: '✦', label: '记忆助手' },
  { key: 'capture', icon: '◉', label: '采集' },
  { key: 'guide', icon: '？', label: '功能说明' },
]

async function toggleMode() {
  const next = mode.value === 'center' ? 'pet' : 'center'
  try {
    await api.setMode(next)
    mode.value = next
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function openCenter() {
  try {
    await api.setMode('center')
  } catch (err) {
    notify(formatError(err), 'error')
  }
  mode.value = 'center'
}
</script>

<template>
  <div class="app">
    <header class="titlebar" :style="{'--wails-draggable': 'drag'}">
      <div class="brand">AI 记忆增强<span>伙伴</span></div>
      <div class="window-actions" :style="{'--wails-draggable': 'no-drag'}">
        <button :title="mode === 'pet' ? '切换到控制中心' : '切换到桌宠'" @click="toggleMode">
          {{ mode === 'pet' ? '▤' : '❤' }}
        </button>
        <button title="最小化" @click="api.minimise()">—</button>
        <button class="close" title="退出" @click="api.quit()">×</button>
      </div>
    </header>

    <div class="body">
      <nav v-if="mode === 'center'" class="sidebar">
        <div
          v-for="item in navItems"
          :key="item.key"
          class="nav-item"
          :class="{ active: tab === item.key }"
          @click="tab = item.key"
        >
          <span class="mono">{{ item.icon }}</span>
          <span>{{ item.label }}</span>
        </div>
        <div class="spacer"></div>
        <div class="hint">本地采集 · 本地脱敏<br/>云端只接收脱敏文本</div>
      </nav>

      <main class="main" :class="{ 'pet-main': mode === 'pet' }">
        <Pet v-if="mode === 'pet'" @open-center="openCenter" @notify="notify" />
        <component :is="currentView" v-else />
      </main>
    </div>

    <div v-if="toast" class="toast" :class="toast.kind">{{ toast.message }}</div>
    <div v-if="fatal" class="toast error" style="bottom:80px">{{ fatal }}</div>
  </div>
</template>