<script setup>
import { computed, inject, onBeforeUnmount, onMounted, ref } from 'vue'
import { api, formatError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const navigate = inject('navigate', null)
const settingsSection = inject('settingsSection', null)
const confirm = inject('confirm')

const items = ref([])
const feeds = ref([])
const status = ref([])
const loading = ref(false)
const running = ref(false)
const promoting = ref(false)
const search = ref('')
const day = ref(todayStr())
const activeFeed = ref(0)
const expanded = ref({})
const busyItem = ref(0)
let loadSeq = 0

function todayStr() {
  const d = new Date()
  const p = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

function shiftDay(delta) {
  const d = new Date(day.value + 'T00:00:00')
  d.setDate(d.getDate() + delta)
  day.value = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
  load()
}

const dayLabel = computed(() => (day.value === todayStr() ? '今天' : day.value))

const filtered = computed(() => {
  if (!activeFeed.value) return items.value
  return items.value.filter((it) => it.feed_id === activeFeed.value)
})

const hasUnhealthy = computed(() => status.value.some((s) => s.status === 'error' || s.stale))

async function load() {
  const seq = ++loadSeq
  const requestDay = day.value
  loading.value = true
  try {
    const [list, feedList, health] = await Promise.all([
      api.feedItems(requestDay, 0, 0),
      api.feeds(),
      api.feedStatus(),
    ])
    if (seq !== loadSeq) return
    items.value = list || []
    feeds.value = feedList || []
    status.value = health || []
    if (activeFeed.value && !feeds.value.some(f => f.id === activeFeed.value)) activeFeed.value = 0
  } catch (err) {
    if (seq === loadSeq) notify(formatError(err), 'error')
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

async function doSearch() {
  const text = search.value.trim()
  if (!text) {
    await load()
    return
  }
  const seq = ++loadSeq
  loading.value = true
  try {
    const list = (await api.searchFeedItems(text)) || []
    if (seq !== loadSeq) return
    items.value = list
  } catch (err) {
    if (seq === loadSeq) notify(formatError(err), 'error')
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

async function promoteToday() {
  const ok = await confirm({
    title: '批量存入记忆库',
    message: '把今天评分较高的精选一次性写入记忆，并立即整合。已存过的不会重复。',
    confirmText: '存入',
  })
  if (!ok) return
  promoting.value = true
  try {
    const r = await api.promoteToday(0.6)
    const parts = []
    if (r?.saved) parts.push(`写入 ${r.saved} 条`)
    if (r?.nodes) parts.push(`生成 ${r.nodes} 条记忆`)
    notify(parts.length ? parts.join('，') : '没有达到阈值的新条目', parts.length ? 'ok' : '')
    await load()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    promoting.value = false
  }
}

async function runNow() {
  running.value = true
  try {
    const report = await api.runFeed()
    const parts = []
    if (report?.inserted) parts.push(`新增 ${report.inserted} 条`)
    if (report?.shown) parts.push(`精选 ${report.shown} 条`)
    if (report?.skipped) parts.push(`过滤 ${report.skipped} 条`)
    notify(parts.length ? '抓取完成：' + parts.join('，') : '抓取完成，暂无新内容', 'ok')
    if (report?.errors?.length) notify(report.errors[0], 'error')
    await load()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    running.value = false
  }
}

async function feedback(item, useful) {
  busyItem.value = item.id
  try {
    await api.feedFeedback(item.id, useful)
    if (!useful) {
      items.value = items.value.filter((it) => it.id !== item.id)
      notify('已静音并调低相关主题，可在设置 → 推荐偏好里恢复', 'ok')
    } else {
      notify('已记录，类似主题会更靠前', 'ok')
    }
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busyItem.value = 0
  }
}

async function promote(item) {
  const ok = await confirm({
    title: '存入记忆库',
    message: `将「${item.title}」写入今天的记忆并立即整合，之后会参与复习。`,
    confirmText: '存入',
  })
  if (!ok) return
  busyItem.value = item.id
  try {
    const n = await api.promoteFeedItem(item.id)
    notify(n > 0 ? `已生成 ${n} 条记忆` : '已写入片段，等待整合', 'ok')
    await load()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busyItem.value = 0
  }
}

function openItem(item) {
  if (!item.url) return
  api.openURL(item.url).catch((err) => notify(formatError(err), 'error'))
}

function toggle(id) {
  expanded.value = { ...expanded.value, [id]: !expanded.value[id] }
}

function scoreClass(score) {
  if (score >= 0.75) return 'ok'
  if (score >= 0.55) return 'accent'
  return ''
}

function gotoAddFeed() {
  if (settingsSection) settingsSection.value = 'feeds'
  if (navigate) navigate('settings')
}

onMounted(load)
onBeforeUnmount(() => { loadSeq += 1 })
</script>

<template>
  <div class="page">
    <PageHeader title="精选" subtitle="外部信息源自动收集、打分；认可的内容再存入记忆库" eyebrow="Feed">
      <button class="btn sm" :disabled="running" @click="runNow">
        <AppIcon name="refresh" :size="13" /> {{ running ? '抓取中…' : '立即抓取' }}
      </button>
      <button class="btn sm ghost" :disabled="promoting" @click="promoteToday">
        <AppIcon name="library" :size="13" /> {{ promoting ? '存入中…' : '批量存入' }}
      </button>
      <button class="btn sm ghost" @click="gotoAddFeed">
        <AppIcon name="plus" :size="13" /> 添加源
      </button>
    </PageHeader>

    <div class="stack">
      <div v-if="hasUnhealthy" class="card notice">
        <div class="row between wrap">
          <span class="small">
            有信息源抓取失败或长时间未更新，建议到设置里检查。
          </span>
          <button class="btn sm ghost" @click="gotoAddFeed">去检查</button>
        </div>
      </div>

      <div class="card">
        <div class="row between wrap" style="gap:10px">
          <div class="row" style="gap:6px">
            <button class="btn sm ghost" @click="shiftDay(-1)">‹</button>
            <span class="pill accent">{{ dayLabel }}</span>
            <button class="btn sm ghost" :disabled="day === todayStr()" @click="shiftDay(1)">›</button>
          </div>
          <div class="row" style="gap:6px">
            <input
              v-model="search"
              class="input"
              style="width:220px"
              placeholder="搜索精选标题或正文"
              @keyup.enter="doSearch"
            />
            <button class="btn sm" @click="doSearch">搜索</button>
            <button v-if="search" class="btn sm ghost" @click="search = ''; load()">清除</button>
          </div>
        </div>

        <div v-if="feeds.length" class="row wrap" style="margin-top:10px; gap:6px">
          <button class="chip" :class="{ active: activeFeed === 0 }" @click="activeFeed = 0">全部</button>
          <button
            v-for="f in feeds"
            :key="f.id"
            class="chip"
            :class="{ active: activeFeed === f.id }"
            @click="activeFeed = f.id"
          >{{ f.name }}</button>
        </div>
      </div>

      <div v-if="loading" class="card"><div class="small muted">加载中…</div></div>

      <div v-else-if="!feeds.length" class="card">
        <div class="empty">
          <span class="empty-icon"><AppIcon name="spark" :size="22" /></span>
          <div>还没有配置信息源</div>
          <div class="small">先到「设置 → 信息源」添加一个 RSS 地址，或从内置源里挑几个。</div>
          <button class="btn sm" style="margin-top:12px" @click="gotoAddFeed">去添加</button>
        </div>
      </div>

      <div v-else-if="!filtered.length" class="card">
        <div class="empty">
          <span class="empty-icon"><AppIcon name="book" :size="22" /></span>
          <div>{{ search ? '没有匹配的条目' : `「${dayLabel}」没有达到阈值的精选` }}</div>
          <div class="small">可以点「立即抓取」，或在设置里调低该源的最低分阈值。</div>
        </div>
      </div>

      <div v-for="item in filtered" :key="item.id" class="card feed-card">
        <div class="row between" style="align-items:flex-start; gap:12px">
          <div style="min-width:0; flex:1">
            <div class="row" style="gap:8px; align-items:center">
              <span class="pill" :class="scoreClass(item.score)">{{ (item.score || 0).toFixed(2) }}</span>
              <span class="feed-source">{{ item.feed_name }}</span>
              <span v-if="item.author" class="small muted">{{ item.author }}</span>
              <span class="small muted mono">{{ (item.published_at || '').slice(0, 16).replace('T', ' ') }}</span>
            </div>
            <h3 class="feed-title" @click="toggle(item.id)">{{ item.title || '（无标题）' }}</h3>
            <div v-if="item.reason" class="feed-reason">「{{ item.reason }}」</div>
            <div v-if="expanded[item.id]" class="feed-body">{{ item.body_masked }}</div>
            <div v-if="item.tags && item.tags.length" class="row wrap" style="margin-top:8px; gap:6px">
              <span v-for="t in item.tags" :key="t" class="chip tiny">{{ t }}</span>
            </div>
          </div>
        </div>
        <div class="row wrap" style="margin-top:10px; gap:6px">
          <button v-if="item.url" class="btn sm ghost" @click="openItem(item)">
            <AppIcon name="arrow" :size="12" /> 打开原文
          </button>
          <button class="btn sm ghost" :disabled="busyItem === item.id" @click="feedback(item, true)">
            <AppIcon name="check" :size="12" /> 有用
          </button>
          <button class="btn sm ghost" :disabled="busyItem === item.id" @click="feedback(item, false)">
            <AppIcon name="trash" :size="12" /> 没用
          </button>
          <button
            v-if="item.status !== 'promoted'"
            class="btn sm"
            :disabled="busyItem === item.id"
            @click="promote(item)"
          >
            <AppIcon name="library" :size="12" /> 存入记忆库
          </button>
          <span v-else class="pill ok">已存入 {{ item.node_ids?.length || 0 }} 条记忆</span>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.feed-card { padding: 14px 16px; }
.feed-source { font-size: 12px; font-weight: 700; color: var(--accent-ink); }
.feed-title { margin: 6px 0 0; font-size: 15px; line-height: 1.45; cursor: pointer; }
.feed-title:hover { color: var(--accent-ink); }
.feed-reason { margin-top: 6px; font-size: 13px; color: var(--muted); }
.feed-body {
  margin-top: 10px; padding-top: 10px; border-top: 1px dashed var(--line);
  font-size: 13px; line-height: 1.65; white-space: pre-wrap; word-break: break-word;
}
.chip.tiny { font-size: 11px; padding: 2px 8px; }
.notice { border-left: 3px solid var(--warn); }
</style>
