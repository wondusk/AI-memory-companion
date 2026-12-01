<script setup>
import { computed, onMounted, provide, ref, watch } from 'vue'
import { api, formatError } from './api'
import AppIcon from './components/AppIcon.vue'
import Dashboard from './views/Dashboard.vue'
import Memory from './views/Memory.vue'
import Chat from './views/Chat.vue'
import DocGen from './views/DocGen.vue'
import Graph from './views/Graph.vue'
import Capture from './views/Capture.vue'
import Guide from './views/Guide.vue'
import Pet from './views/Pet.vue'

const mode = ref('center')
const theme = ref(localStorage.getItem('amc-theme') || 'warm')
function applyTheme() {
  document.documentElement.dataset.theme = theme.value === 'dark' ? 'dark' : 'warm'
}
watch(theme, (v) => {
  localStorage.setItem('amc-theme', v)
  applyTheme()
})
onMounted(applyTheme)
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
provide('navigate', (key) => { tab.value = key })
const focusNode = ref(null)
provide('focusNode', focusNode)

async function setMode(next) {
  try {
    await api.setMode(next)
    mode.value = next
  } catch (err) {
    notify(formatError(err), 'error')
    throw err
  }
}
provide('setMode', setMode)

const views = { dashboard: Dashboard, memory: Memory, chat: Chat, doc: DocGen, graph: Graph, capture: Capture, guide: Guide }
const currentView = computed(() => views[tab.value] || Dashboard)

const navItems = [
  { key: 'dashboard', icon: 'home', label: '概览' },
  { key: 'memory', icon: 'library', label: '记忆库' },
  { key: 'chat', icon: 'chat', label: '记忆助手' },
  { key: 'doc', icon: 'pen', label: '写作' },
  { key: 'graph', icon: 'graph', label: '图谱' },
  { key: 'capture', icon: 'scan', label: '采集' },
  { key: 'guide', icon: 'book', label: '功能说明' },
]

async function toggleMode() {
  await setMode(mode.value === 'center' ? 'pet' : 'center')
}

async function openCenter() {
  await setMode('center')
}
</script>

<template>
  <div class="app">
    <header class="titlebar" :style="{ '--wails-draggable': 'drag' }">
      <div class="brand">
        <span class="brand-mark"><AppIcon name="spark" :size="15" /></span>
        <span class="brand-copy">
          <span class="brand-name">AI 记忆增强伙伴</span>
          <span class="brand-sub">Memory Companion</span>
        </span>
      </div>
      <div class="window-actions" :style="{ '--wails-draggable': 'no-drag' }">
        <button
          :title="mode === 'pet' ? '切换到控制中心' : '切换到桌宠'"
          :aria-label="mode === 'pet' ? '切换到控制中心' : '切换到桌宠'"
          @click="toggleMode"
        >
          <AppIcon :name="mode === 'pet' ? 'cards' : 'heart'" :size="15" />
        </button>
        <button :title="theme === 'dark' ? '切换浅色' : '切换深色'" :aria-label="theme === 'dark' ? '切换浅色' : '切换深色'" @click="theme = theme === 'dark' ? 'warm' : 'dark'">
          <AppIcon name="moon" :size="15" />
        </button>
        <button title="最小化" aria-label="最小化" @click="api.minimise()">—</button>
        <button class="close" title="隐藏到托盘（托盘菜单可退出）" aria-label="隐藏到托盘" @click="api.hide()">×</button>
      </div>
    </header>

    <div class="body">
      <nav v-if="mode === 'center'" class="sidebar" aria-label="主导航">
        <span class="sidebar-label">工作台</span>
        <button
          v-for="item in navItems"
          :key="item.key"
          class="nav-item"
          :class="{ active: tab === item.key }"
          :aria-current="tab === item.key ? 'page' : undefined"
          @click="tab = item.key"
        >
          <AppIcon :name="item.icon" :size="18" />
          <span class="nav-text">{{ item.label }}</span>
        </button>
        <div class="spacer"></div>
        <div class="sidebar-footer">
          <b><AppIcon name="lock" :size="13" /> 本地优先</b>
          截图、音频与真实姓名留在本机；云端只接收脱敏文本。
        </div>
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