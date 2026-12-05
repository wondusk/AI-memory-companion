<script setup>
import { computed, inject, onBeforeUnmount, onMounted, ref } from 'vue'
import { api, formatError } from '../api'
import { getStored, setStored } from '../storage'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const platforms = ref([])
const active = ref('')
const items = ref([])
const loading = ref(false)
const refreshing = ref(false)
const picks = ref([])
const showPicks = ref(false)
const multiOnly = ref(false)
let itemsSeq = 0

const enabled = computed(() => platforms.value.filter((p) => p.enabled))
const current = computed(() => platforms.value.find((p) => p.key === active.value) || null)
const HOT_PLATFORM_KEY = 'amc-hot-platform'

async function loadPlatforms() {
  try {
    platforms.value = (await api.hotPlatforms()) || []
    if (!active.value && platforms.value.length) {
      const saved = getStored(HOT_PLATFORM_KEY)
      const hit = saved ? platforms.value.find((p) => p.key === saved) : null
      const first = platforms.value.find((p) => p.enabled) || platforms.value[0]
      active.value = hit ? hit.key : first.key
    }
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function loadItems() {
  const platform = active.value
  if (!platform) return
  const seq = ++itemsSeq
  loading.value = true
  try {
    const result = (await api.hotItems(platform)) || []
    // 慢请求可能在新平台之后返回，旧结果不能覆盖当前列表或加载状态。
    if (seq !== itemsSeq || platform !== active.value) return
    items.value = result
  } catch (err) {
    if (seq !== itemsSeq) return
    notify(formatError(err), 'error')
    items.value = []
  } finally {
    if (seq === itemsSeq) loading.value = false
  }
}

async function selectPlatform(key) {
  active.value = key
  setStored(HOT_PLATFORM_KEY, key)
  await loadItems()
}

async function refreshAll() {
  refreshing.value = true
  try {
    const report = await api.refreshHot('')
    const parts = []
    if (report?.items) parts.push(`抓到 ${report.items} 条`)
    else parts.push('没有新内容')
    if (report?.errors?.length) parts.push(`${report.errors.length} 个平台失败`)
    notify(parts.join('，'), report?.errors?.length ? 'error' : 'ok')
    await loadPlatforms()
    await loadItems()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    refreshing.value = false
  }
}

async function refreshOne() {
  if (!active.value) return
  refreshing.value = true
  try {
    const report = await api.refreshHot(active.value)
    if (report?.errors?.length) notify(report.errors[0], 'error')
    else notify('已刷新', 'ok')
    await loadPlatforms()
    await loadItems()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    refreshing.value = false
  }
}

async function togglePlatform(p) {
  try {
    await api.setHotPlatform(p.key, !p.enabled)
    await loadPlatforms()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function loadPicks() {
  try {
    picks.value = (await api.todayIntegrated()) || []
    showPicks.value = true
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

const visiblePicks = computed(() => {
  if (!multiOnly.value) return picks.value
  return picks.value.filter((p) => p.kind === 'hot' && (p.platform || '').includes(','))
})

function openItem(it) {
  if (!it.url) return
  api.openURL(it.url).catch((err) => notify(formatError(err), 'error'))
}

async function feedbackIt(it, useful) {
  const platform = it.platform || active.value
  try {
    await api.hotFeedback(platform, it.external_id, it.title, useful)
    if (!useful) {
      items.value = items.value.filter((x) => x.external_id !== it.external_id)
      notify('已静音，可在设置 → 推荐偏好里恢复', 'ok')
    } else {
      notify('已记录，类似主题会更靠前', 'ok')
    }
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

function statusPill(p) {
  if (p.last_status === 'error') return { cls: 'danger', text: '失败' }
  if (!p.last_fetch_at) return { cls: '', text: '未抓取' }
  return { cls: 'ok', text: `${p.item_count} 条` }
}

function heatText(h) {
  if (h === null || h === undefined) return ''
  const raw = String(h).trim()
  if (!raw) return ''
  const n = Number(raw)
  // 各平台既可能返回数值，也可能直接返回“120万”“热度飙升”等文本。
  if (Number.isNaN(n)) return raw
  if (n >= 100000000) return (n / 100000000).toFixed(1) + ' 亿'
  if (n >= 10000) return (n / 10000).toFixed(1) + ' 万'
  return String(n)
}

onMounted(async () => {
  await loadPlatforms()
  await loadItems()
})
onBeforeUnmount(() => { itemsSeq += 1 })
</script>

<template>
  <div class="page">
    <PageHeader title="热榜" subtitle="各平台实时榜单；可只显示你关心的平台" eyebrow="Hot">
      <button class="btn sm ghost" :disabled="refreshing" @click="refreshOne">
        <AppIcon name="refresh" :size="13" /> 刷新本榜
      </button>
      <button class="btn sm" :disabled="refreshing" @click="refreshAll">
        <AppIcon name="download" :size="13" /> {{ refreshing ? '抓取中…' : '刷新全部' }}
      </button>
    </PageHeader>

    <div class="stack">
      <div class="card">
        <div class="row between wrap" style="gap:10px">
          <div class="small muted">平台（点击切换；复选框控制是否抓取）</div>
          <button class="btn sm ghost" @click="loadPicks">看今日整合</button>
        </div>
        <div class="row wrap" style="gap:8px; margin-top:10px">
          <div v-for="p in platforms" :key="p.key" class="plat-chip" :class="{ active: active === p.key, off: !p.enabled }">
            <input
              type="checkbox" :checked="p.enabled"
              :aria-label="'启用 ' + p.name"
              @click.stop="togglePlatform(p)"
            />
            <button class="plat-name" @click="selectPlatform(p.key)">{{ p.name }}</button>
            <span class="pill tiny" :class="statusPill(p).cls">{{ statusPill(p).text }}</span>
          </div>
        </div>
        <div v-if="platforms.some(p => p.last_status === 'error')" class="small" style="color:var(--warn); margin-top:8px">
          <span v-for="p in platforms.filter(x => x.last_status === 'error')" :key="p.key">
            {{ p.name }} 抓取失败：{{ p.last_error }}
          </span>
        </div>
      </div>

      <div v-if="showPicks" class="card">
        <div class="row between wrap" style="margin-bottom:8px; gap:10px">
          <div class="row" style="gap:10px; align-items:baseline">
            <b>今日整合</b>
            <span class="small muted">同一事件多平台只出现一次，与订阅长文统一排序</span>
          </div>
          <div class="row" style="gap:10px">
            <label class="row small" style="gap:5px">
              <input v-model="multiOnly" type="checkbox" style="width:auto" /> 只看多平台热议
            </label>
            <button class="btn sm ghost" @click="showPicks = false">收起</button>
          </div>
        </div>
        <div v-if="!visiblePicks.length" class="small muted">还没有内容。先刷新热榜，或添加几个订阅源。</div>
        <div v-for="(p, i) in visiblePicks" :key="i" class="pick-row" @click="openItem(p)">
          <span class="pill tiny" :class="p.kind === 'hot' ? 'warn' : 'ok'">{{ p.kind === 'hot' ? '热榜' : '订阅' }}</span>
          <span class="pick-title">{{ p.title }}</span>
          <span class="small muted">{{ p.source }}</span>
          <span v-if="p.reason" class="small muted pick-reason">{{ p.reason }}</span>
          <span class="pill tiny">{{ (p.score || 0).toFixed(2) }}</span>
        </div>
      </div>

      <div v-if="loading" class="card"><div class="small muted">加载中…</div></div>

      <div v-else-if="!items.length" class="card">
        <div class="empty">
          <span class="empty-icon"><AppIcon name="spark" :size="22" /></span>
          <div>{{ current ? `「${current.name}」还没有数据` : '还没有热榜数据' }}</div>
          <div class="small">点右上「刷新全部」抓取一次。</div>
        </div>
      </div>

      <div v-else class="card list-card">
        <div v-for="it in items" :key="it.external_id" class="hot-row">
          <span class="rank" :class="{ top: it.rank <= 3 }">{{ it.rank }}</span>
          <div class="hot-main" @click="openItem(it)">
            <div class="hot-title">{{ it.title }}</div>
            <div v-if="it.summary" class="small muted hot-sum">{{ it.summary }}</div>
            <div v-if="it.reason" class="small hot-reason">「{{ it.reason }}」</div>
          </div>
          <span v-if="heatText(it.heat)" class="small muted heat">{{ heatText(it.heat) }}</span>
          <span class="hot-actions">
            <button class="btn xs ghost" title="有用：类似主题会更靠前" @click.stop="feedbackIt(it, true)">有用</button>
            <button class="btn xs ghost" title="静音：可在设置里恢复" @click.stop="feedbackIt(it, false)">没用</button>
          </span>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.plat-chip {
  display: inline-flex; align-items: center; gap: 6px;
  padding: 4px 8px; border: 1px solid var(--line); border-radius: 10px;
  background: var(--surface-2);
}
.plat-chip.active { border-color: var(--accent-line); background: var(--accent-soft); }
.plat-chip.off { opacity: 0.55; }
.plat-chip input[type="checkbox"] { width: auto; margin: 0; }
.plat-name { background: none; border: none; padding: 0; font: inherit; font-size: 13px; font-weight: 700; color: var(--text); cursor: pointer; }
.pill.tiny { font-size: 11px; padding: 1px 6px; }
.list-card { padding: 6px 0; }
.hot-row { display: flex; gap: 12px; align-items: flex-start; padding: 10px 16px; cursor: pointer; border-bottom: 1px dashed var(--line); }
.hot-row:last-child { border-bottom: none; }
.hot-row:hover { background: var(--surface-2); }
.rank { width: 26px; text-align: right; font-weight: 800; font-size: 13px; color: var(--muted); font-variant-numeric: tabular-nums; }
.rank.top { color: var(--accent-ink); }
.hot-main { min-width: 0; flex: 1; cursor: pointer; }
.hot-actions { display: flex; gap: 4px; opacity: 0.55; transition: opacity .15s; }
.hot-row:hover .hot-actions { opacity: 1; }
.btn.xs { padding: 1px 7px; font-size: 11px; }
.hot-title { font-size: 14px; font-weight: 600; line-height: 1.45; }
.hot-sum { margin-top: 2px; overflow: hidden; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; }
.hot-reason { margin-top: 4px; color: var(--accent-ink); }
.heat { white-space: nowrap; font-variant-numeric: tabular-nums; }
.pick-row { display: flex; align-items: center; gap: 8px; padding: 7px 0; border-bottom: 1px dashed var(--line); cursor: pointer; }
.pick-row:last-child { border-bottom: none; }
.pick-title { flex: 1; min-width: 0; font-size: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.pick-reason { max-width: 200px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
