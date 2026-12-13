<script setup>
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, provide, ref, watch } from 'vue'
import { api, formatError } from './api'
import { getStored, setStored } from './storage'
import AppIcon from './components/AppIcon.vue'
import ConfirmDialog from './components/ConfirmDialog.vue'
import Dashboard from './views/Dashboard.vue'
import Pet from './views/Pet.vue'
import CommandPalette from './components/CommandPalette.vue'
import { navGroups, labelOf, isTargetEnabled } from './navConfig'
import { loadModules, saveModules } from './modules'

// 其余视图按需加载：主包不再携带 KaTeX/marked/DOMPurify 等只在个别页面用到的库。
const Memory = defineAsyncComponent(() => import('./views/Memory.vue'))
const Chat = defineAsyncComponent(() => import('./views/Chat.vue'))
const DocGen = defineAsyncComponent(() => import('./views/DocGen.vue'))
const Graph = defineAsyncComponent(() => import('./views/Graph.vue'))
const Reports = defineAsyncComponent(() => import('./views/Reports.vue'))
const Feed = defineAsyncComponent(() => import('./views/Feed.vue'))
const Hot = defineAsyncComponent(() => import('./views/Hot.vue'))
const Capture = defineAsyncComponent(() => import('./views/Capture.vue'))
const WeChat = defineAsyncComponent(() => import('./views/WeChat.vue'))
const QQ = defineAsyncComponent(() => import('./views/QQ.vue'))
const Guide = defineAsyncComponent(() => import('./views/Guide.vue'))
const Settings = defineAsyncComponent(() => import('./views/Settings.vue'))
const Notifications = defineAsyncComponent(() => import('./views/Notifications.vue'))
const Calendar = defineAsyncComponent(() => import('./views/Calendar.vue'))
const ChatImport = defineAsyncComponent(() => import('./views/ChatImport.vue'))

// 10 套配色（色相）；深浅模式单独切换，深色沿用同一色相。
const THEMES = [
  { key: 'sage', color: '#60866a' },
  { key: 'sky', color: '#7098b5' },
  { key: 'rose', color: '#bd8396' },
  { key: 'sand', color: '#c2a875' },
  { key: 'lavender', color: '#9b91bf' },
  { key: 'mint', color: '#69a798' },
  { key: 'apricot', color: '#c19a67' },
  { key: 'ice', color: '#75aabd' },
  { key: 'pearl', color: '#8e97a3' },
  { key: 'peach', color: '#ca9391' },
]
const THEME_KEYS = THEMES.map((t) => t.key)
const MODE_KEYS = ['light', 'dark', 'system']

// 一次性迁移：旧版 night 主题 → sage + 深色；旧主题偏好 → 模式；默认玻璃开、圆角 18。
if (getStored('amc-theme') === 'night') {
  setStored('amc-theme', 'sage')
  setStored('amc-mode', 'dark')
}
if (!getStored('amc-mode')) {
  const legacy = getStored('amc-theme-pref')
  if (MODE_KEYS.includes(legacy)) setStored('amc-mode', legacy)
}
if (getStored('amc-ui-v') !== '2') {
  setStored('amc-glass', '1')
  setStored('amc-radius', '18')
  setStored('amc-ui-v', '2')
}

const mode = ref('center')

const themeId = ref((() => {
  const saved = getStored('amc-theme')
  return THEME_KEYS.includes(saved) ? saved : 'sage'
})())
const colorMode = ref((() => {
  const saved = getStored('amc-mode')
  return MODE_KEYS.includes(saved) ? saved : 'system'
})())
const glass = ref(getStored('amc-glass') !== '0')
const radius = ref((() => {
  const n = Number(getStored('amc-radius', '18'))
  return Number.isFinite(n) ? Math.max(0, Math.min(28, Math.round(n))) : 18
})())

const media = window.matchMedia('(prefers-color-scheme: dark)')
const systemDark = ref(media.matches)
const resolvedDark = computed(() =>
  colorMode.value === 'system' ? systemDark.value : colorMode.value === 'dark',
)

function applyAppearance() {
  const el = document.documentElement
  el.dataset.theme = themeId.value
  el.dataset.mode = resolvedDark.value ? 'dark' : 'light'
  el.dataset.glass = glass.value ? 'on' : 'off'
  el.style.setProperty('--card-radius', `${radius.value}px`)
  el.style.colorScheme = resolvedDark.value ? 'dark' : 'light'
}
watch([themeId, colorMode, systemDark, glass, radius], () => {
  setStored('amc-theme', themeId.value)
  setStored('amc-mode', colorMode.value)
  setStored('amc-glass', glass.value ? '1' : '0')
  setStored('amc-radius', String(radius.value))
  applyAppearance()
}, { immediate: true })

function setTheme(id) {
  if (THEME_KEYS.includes(id)) themeId.value = id
}
function setColorMode(m) {
  if (MODE_KEYS.includes(m)) colorMode.value = m
}
function toggleColorMode() {
  colorMode.value = resolvedDark.value ? 'light' : 'dark'
}
function setGlass(on) { glass.value = !!on }
function toggleGlass() { glass.value = !glass.value }
function setRadius(v) {
  const n = Number(v)
  if (Number.isFinite(n)) radius.value = Math.max(0, Math.min(28, Math.round(n)))
}

const tab = ref('dashboard')
const toast = ref(null)
const fatal = ref('')
let toastTimer = null

function onSystemDarkChange(e) { systemDark.value = e.matches }
function onWindowError(e) { fatal.value = '渲染错误：' + (e.message || e.error || '未知') }
function onUnhandledRejection(e) { fatal.value = '未处理异常：' + (e.reason?.message || e.reason || '未知') }

onMounted(() => {
  media.addEventListener('change', onSystemDarkChange)
  window.addEventListener('keydown', onGlobalKey)
  window.addEventListener('error', onWindowError)
  window.addEventListener('unhandledrejection', onUnhandledRejection)
})

function notify(message, kind = 'ok') {
  toast.value = { message, kind }
  if (toastTimer) clearTimeout(toastTimer)
  toastTimer = setTimeout(() => { toast.value = null }, 4200)
}
provide('notify', notify)
provide('navigate', (key) => { tab.value = key })
const unreadBadge = ref(0)
provide('unreadBadge', unreadBadge)
provide('themePref', themeId)
provide('setTheme', setTheme)
provide('colorMode', colorMode)
provide('setColorMode', setColorMode)
provide('glass', glass)
provide('setGlass', setGlass)
provide('radius', radius)
provide('setRadius', setRadius)
const focusNode = ref(null)
provide('focusNode', focusNode)
const settingsSection = ref('')
provide('settingsSection', settingsSection)

const confirmState = ref(null)
let confirmResolve = null
function askConfirm(options) {
  const opts = typeof options === 'string' ? { message: options } : (options || {})
  if (confirmResolve) confirmResolve(false)
  return new Promise((resolve) => {
    confirmResolve = resolve
    confirmState.value = {
      title: '确认操作',
      message: '',
      confirmText: '确定',
      cancelText: '取消',
      danger: false,
      ...opts,
    }
  })
}
function resolveConfirm(ok) {
  const resolve = confirmResolve
  confirmResolve = null
  confirmState.value = null
  if (resolve) resolve(ok)
}
provide('confirm', askConfirm)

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

const views = {
  dashboard: Dashboard, memory: Memory, chat: Chat, doc: DocGen,
  feed: Feed, hot: Hot, graph: Graph, reports: Reports, capture: Capture, wechat: WeChat, qq: QQ, guide: Guide, settings: Settings,
  notifications: Notifications, calendar: Calendar, 'chat-import': ChatImport,
}
const currentView = computed(() => views[tab.value] || Dashboard)

// ===== 模块可见性（前端开关，默认全部开启）=====
const modules = ref(loadModules())
function setModule(key, on) {
  modules.value = { ...modules.value, [key]: !!on }
  saveModules(modules.value)
}
provide('modules', modules)
provide('setModule', setModule)

const visibleGroups = computed(() =>
  navGroups
    .map((g) => ({ ...g, items: g.items.filter((i) => !i.module || modules.value[i.module]) }))
    .filter((g) => g.items.length > 0),
)

// 聊天导入子标签（微信 / QQ），供命令面板直达时定位。
const chatImportTab = ref('wechat')
provide('chatImportTab', chatImportTab)

const currentLabel = computed(() => labelOf(tab.value))

function openAppearance() {
  settingsSection.value = 'appearance'
  tab.value = 'settings'
}

async function refreshUnread() {
  try {
    unreadBadge.value = await api.notificationUnread()
  } catch {
    unreadBadge.value = 0
  }
}
refreshUnread()
let unreadTimer = null
function onUnreadVisibility() {
  if (!document.hidden) refreshUnread()
}
onMounted(() => {
  unreadTimer = setInterval(() => {
    if (!document.hidden) refreshUnread()
  }, 60000)
  document.addEventListener('visibilitychange', onUnreadVisibility)
})
onBeforeUnmount(() => {
  if (unreadTimer) clearInterval(unreadTimer)
  if (toastTimer) clearTimeout(toastTimer)
  if (confirmResolve) confirmResolve(false)
  document.removeEventListener('visibilitychange', onUnreadVisibility)
  window.removeEventListener('keydown', onGlobalKey)
  window.removeEventListener('error', onWindowError)
  window.removeEventListener('unhandledrejection', onUnhandledRejection)
  media.removeEventListener('change', onSystemDarkChange)
})

const paletteOpen = ref(false)
function openPalette() { paletteOpen.value = true }
function onGlobalKey(e) {
  if ((e.ctrlKey || e.metaKey) && (e.key === 'k' || e.key === 'K')) {
    e.preventDefault()
    paletteOpen.value = !paletteOpen.value
    return
  }
  if (e.key === '/' && !paletteOpen.value) {
    const el = e.target
    const typing = el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.isContentEditable)
    if (!typing) {
      e.preventDefault()
      paletteOpen.value = true
    }
  }
}
function onPaletteOpen(item) {
  if (!item) return
  if (item.target === 'pet-mode') { setMode('pet'); return }
  if (item.target && !isTargetEnabled(item.target, modules.value)) {
    notify('该模块已在设置中关闭', 'error')
    return
  }
  if (item.target === 'wechat' || item.target === 'qq') {
    chatImportTab.value = item.target
    tab.value = 'chat-import'
  } else if (item.target) {
    tab.value = item.target
  }
  if (item.kind === 'memory' && item.ref) {
    focusNode.value = Number(item.ref)
  }
  if (item.target === 'notifications') refreshUnread()
}

async function toggleMode() {
  await setMode(mode.value === 'center' ? 'pet' : 'center')
}
async function openCenter() {
  await setMode('center')
}
</script>

<template>
  <div v-if="mode === 'center'" class="layout">
    <aside class="sidebar" aria-label="主导航">
      <div class="brand">
        <div class="brand-mark"><AppIcon name="spark" :size="18" /></div>
        <div>
          <strong>记忆伙伴</strong>
          <small>MEMORY COMPANION</small>
        </div>
      </div>

      <nav class="nav-groups">
        <div v-for="group in visibleGroups" :key="group.key" class="nav-group">
          <div class="sidebar-label">{{ group.label }}</div>
          <button
            v-for="item in group.items"
            :key="item.key"
            class="nav-item"
            :class="{ active: tab === item.key }"
            :aria-current="tab === item.key ? 'page' : undefined"
            @click="tab = item.key"
          >
            <AppIcon :name="item.icon" :size="18" />
            <span class="nav-text">{{ item.label }}</span>
          </button>
        </div>
      </nav>

      <div class="sidebar-bottom">
        <button
          class="nav-item"
          :class="{ active: tab === 'notifications' }"
          :aria-current="tab === 'notifications' ? 'page' : undefined"
          @click="tab = 'notifications'"
        >
          <AppIcon name="bell" :size="18" />
          <span class="nav-text">通知</span>
          <span v-if="unreadBadge > 0" class="nav-badge">{{ unreadBadge > 99 ? '99+' : unreadBadge }}</span>
        </button>
        <button
          class="nav-item nav-settings"
          :class="{ active: tab === 'settings' }"
          :aria-current="tab === 'settings' ? 'page' : undefined"
          @click="tab = 'settings'"
        >
          <AppIcon name="settings" :size="18" />
          <span class="nav-text">设置</span>
        </button>
        <div class="profile">
          <span class="avatar">M</span>
          <div>我的记忆空间<small>数据保存在本机</small></div>
        </div>
      </div>
    </aside>

    <main class="main">
      <header class="topbar" :style="{ '--wails-draggable': 'drag' }">
        <div class="crumb">记忆伙伴 <span>/ {{ currentLabel }}</span></div>
        <button class="search-trigger" :style="{ '--wails-draggable': 'no-drag' }" title="全局搜索 (Ctrl+K)" aria-label="全局搜索" @click="openPalette">
          <AppIcon name="search" :size="14" />
          <span>搜索记忆、精选、页面…</span>
          <kbd>Ctrl K</kbd>
        </button>
        <div class="topbar-spacer"></div>
        <div class="themes" :style="{ '--wails-draggable': 'no-drag' }" aria-label="外观">
          <button
            class="mode-toggle"
            :title="resolvedDark ? '切换到浅色' : '切换到深色'"
            :aria-label="resolvedDark ? '切换到浅色' : '切换到深色'"
            @click="toggleColorMode"
          >
            <AppIcon :name="resolvedDark ? 'sun' : 'moon'" :size="15" />
          </button>
          <button class="appearance-trigger" title="外观设置" aria-label="外观设置" @click="openAppearance">
            <AppIcon name="spark" :size="15" />
            <span>外观</span>
          </button>
        </div>
        <div class="window-actions" :style="{ '--wails-draggable': 'no-drag' }">
          <button title="切换桌宠" aria-label="切换桌宠" @click="toggleMode">
            <AppIcon name="cards" :size="15" />
          </button>
          <button :title="glass ? '关闭液态玻璃' : '开启液态玻璃'" aria-label="切换液态玻璃" @click="toggleGlass">
            <AppIcon name="spark" :size="15" />
          </button>
          <button title="最小化" aria-label="最小化" @click="api.minimise()">
            <AppIcon name="minimize" :size="15" />
          </button>
          <button title="最大化 / 还原" aria-label="最大化或还原" @click="api.toggleMaximise()">
            <AppIcon name="maximize" :size="15" />
          </button>
          <button class="close" title="隐藏到托盘（托盘菜单可退出）" aria-label="隐藏到托盘" @click="api.hide()">
            <AppIcon name="close" :size="15" />
          </button>
        </div>
      </header>

      <div class="content" :class="{ 'content-fixed': tab === 'chat' }">
        <component :is="currentView" />
      </div>
    </main>
  </div>

  <div v-else class="pet-layout">
    <header class="titlebar" :style="{ '--wails-draggable': 'drag' }">
      <div class="brand">
        <span class="brand-mark"><AppIcon name="spark" :size="15" /></span>
        <span class="brand-copy">
          <span class="brand-name">记忆伙伴</span>
          <span class="brand-sub">复习模式</span>
        </span>
      </div>
      <div class="window-actions" :style="{ '--wails-draggable': 'no-drag' }">
        <button title="切换到控制中心" aria-label="切换到控制中心" @click="openCenter">
          <AppIcon name="cards" :size="15" />
        </button>
        <button title="最小化" aria-label="最小化" @click="api.minimise()">
          <AppIcon name="minimize" :size="15" />
        </button>
        <button class="close" title="隐藏到托盘（托盘菜单可退出）" aria-label="隐藏到托盘" @click="api.hide()">
          <AppIcon name="close" :size="15" />
        </button>
      </div>
    </header>
    <div class="pet-body">
      <Pet @open-center="openCenter" @notify="notify" />
    </div>
  </div>

  <ConfirmDialog
    v-if="confirmState"
    v-bind="confirmState"
    @resolve="resolveConfirm"
  />
  <CommandPalette v-if="paletteOpen" @close="paletteOpen = false" @open="onPaletteOpen" />
  <div v-if="toast" class="toast" :class="toast.kind" role="status" aria-live="polite">{{ toast.message }}</div>
  <div v-if="fatal" class="toast error" style="bottom:80px" role="alert">
    <span>{{ fatal }}</span>
    <button class="toast-close" aria-label="关闭错误提示" @click="fatal = ''">×</button>
  </div>
</template>