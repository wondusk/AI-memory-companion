<script setup>
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, provide, ref, watch } from 'vue'
import { api, formatError } from './api'
import AppIcon from './components/AppIcon.vue'
import ConfirmDialog from './components/ConfirmDialog.vue'
import Dashboard from './views/Dashboard.vue'
import Pet from './views/Pet.vue'
import CommandPalette from './components/CommandPalette.vue'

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
try {
  if (localStorage.getItem('amc-theme') === 'night') {
    localStorage.setItem('amc-theme', 'sage')
    localStorage.setItem('amc-mode', 'dark')
  }
  if (!localStorage.getItem('amc-mode')) {
    const legacy = localStorage.getItem('amc-theme-pref')
    if (MODE_KEYS.includes(legacy)) localStorage.setItem('amc-mode', legacy)
  }
  if (localStorage.getItem('amc-ui-v') !== '2') {
    localStorage.setItem('amc-glass', '1')
    localStorage.setItem('amc-radius', '18')
    localStorage.setItem('amc-ui-v', '2')
  }
} catch (_) {}

const mode = ref('center')

const themeId = ref((() => {
  const saved = localStorage.getItem('amc-theme')
  return THEME_KEYS.includes(saved) ? saved : 'sage'
})())
const colorMode = ref((() => {
  const saved = localStorage.getItem('amc-mode')
  return MODE_KEYS.includes(saved) ? saved : 'system'
})())
const glass = ref(localStorage.getItem('amc-glass') !== '0')
const radius = ref((() => {
  const n = Number(localStorage.getItem('amc-radius'))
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
  localStorage.setItem('amc-theme', themeId.value)
  localStorage.setItem('amc-mode', colorMode.value)
  localStorage.setItem('amc-glass', glass.value ? '1' : '0')
  localStorage.setItem('amc-radius', String(radius.value))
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
  notifications: Notifications, calendar: Calendar,
}
const currentView = computed(() => views[tab.value] || Dashboard)

const navItems = [
  { key: 'dashboard', icon: 'home', label: '概览' },
  { key: 'memory', icon: 'library', label: '记忆库' },
  { key: 'chat', icon: 'chat', label: '记忆助手' },
  { key: 'doc', icon: 'pen', label: '写作' },
  { key: 'feed', icon: 'spark', label: '精选' },
  { key: 'hot', icon: 'clock', label: '热榜' },
  { key: 'capture', icon: 'scan', label: '采集' },
  { key: 'wechat', icon: 'chat', label: '微信直连', risky: true },
  { key: 'qq', icon: 'chat', label: 'QQ 直连', risky: true },
  { key: 'graph', icon: 'graph', label: '图谱' },
  { key: 'reports', icon: 'file', label: '报告' },
  { key: 'calendar', icon: 'calendar', label: '日历' },
  { key: 'notifications', icon: 'bell', label: '通知' },
  { key: 'guide', icon: 'book', label: '功能说明' },
]
const currentLabel = computed(() => {
  if (tab.value === 'settings') return '设置'
  if (tab.value === 'notifications') return '通知中心'
  const hit = navItems.find((i) => i.key === tab.value)
  return hit ? hit.label : '概览'
})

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
  if (item.target) tab.value = item.target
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
        <div class="nav-group">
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
            <span v-if="item.risky" class="nav-risk" title="高风险功能">险</span>
            <span v-if="item.key === 'notifications' && unreadBadge > 0" class="nav-badge">{{ unreadBadge > 99 ? '99+' : unreadBadge }}</span>
          </button>
        </div>
      </nav>

      <div class="sidebar-bottom">
        <div class="daily-note">
          <span class="eyebrow">本地优先</span>
          <p>记住的，留在本机。</p>
          <small>截图、音频与真实姓名留在本机；云端只接收脱敏文本。</small>
        </div>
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
        <div class="themes" :style="{ '--wails-draggable': 'no-drag' }" aria-label="切换配色">
          <button
            v-for="t in THEMES"
            :key="t.key"
            class="swatch"
            :class="{ active: themeId === t.key }"
            :style="{ background: t.color }"
            :title="t.key"
            :aria-label="t.key + ' 主题'"
            @click="setTheme(t.key)"
          ></button>
          <button
            class="mode-toggle"
            :title="resolvedDark ? '切换到浅色' : '切换到深色'"
            :aria-label="resolvedDark ? '切换到浅色' : '切换到深色'"
            @click="toggleColorMode"
          >
            <AppIcon :name="resolvedDark ? 'sun' : 'moon'" :size="15" />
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