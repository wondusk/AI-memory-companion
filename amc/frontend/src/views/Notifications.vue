<script setup>
import { computed, inject, onBeforeUnmount, onMounted, ref } from 'vue'
import { api, formatError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const navigate = inject('navigate', null)
const unreadBadge = inject('unreadBadge', null)

const items = ref([])
const loading = ref(true)
const filter = ref('all')
const busy = ref('')
let loadSeq = 0
const markingRead = new Set()

const kindMeta = {
  review: { label: '复习', icon: 'cards' },
  feed: { label: '精选', icon: 'spark' },
  hot: { label: '热榜', icon: 'clock' },
  nightly: { label: '夜间整合', icon: 'moon' },
  todo: { label: '待办', icon: 'check' },
  capture: { label: '采集', icon: 'scan' },
  audio: { label: '录音', icon: 'mic' },
  chat_auto: { label: '聊天日报', icon: 'chat' },
  update: { label: '更新', icon: 'download' },
}

const unreadCount = computed(() => items.value.filter((i) => !i.read_at).length)

function meta(kind) {
  return kindMeta[kind] || { label: '通知', icon: 'file' }
}

function fmtTime(iso) {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const now = Date.now()
  const diff = (now - d.getTime()) / 1000
  if (diff < 60) return '刚刚'
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getMonth() + 1}/${d.getDate()} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

async function load() {
  const seq = ++loadSeq
  const unreadOnly = filter.value === 'unread'
  loading.value = true
  try {
    const list = (await api.listNotifications(unreadOnly, 200)) || []
    if (seq !== loadSeq) return
    items.value = list
    if (unreadBadge) unreadBadge.value = unreadCount.value
  } catch (err) {
    if (seq === loadSeq) notify(formatError(err), 'error')
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

async function markOne(it) {
  if (it.read_at) {
    open(it)
    return
  }
  if (markingRead.has(it.id)) return
  markingRead.add(it.id)
  try {
    await api.markNotificationsRead([it.id])
    it.read_at = new Date().toISOString()
    if (unreadBadge) unreadBadge.value = unreadCount.value
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    markingRead.delete(it.id)
  }
  open(it)
}

function open(it) {
  if (it.link && navigate) navigate(it.link)
}

async function markAll() {
  if (busy.value) return
  busy.value = 'read'
  try {
    const n = await api.markNotificationsRead([])
    notify(n > 0 ? `已把 ${n} 条通知标为已读` : '没有未读通知', 'ok')
    await load()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function clearAll() {
  if (busy.value) return
  busy.value = 'clear'
  try {
    const n = await api.clearNotifications()
    notify(`已清空 ${n} 条通知`, 'ok')
    await load()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

function switchFilter(f) {
  filter.value = f
  load()
}

onMounted(load)
onBeforeUnmount(() => { loadSeq += 1 })
defineExpose({ reload: load })
</script>

<template>
  <div class="page">
    <PageHeader title="通知中心" subtitle="系统通知的历史记录：夜间整合、聊天日报、待办、精选、复习与更新。">
      <div class="row" style="gap:6px">
        <button class="btn sm ghost" :disabled="!!busy" @click="markAll"><AppIcon name="check" :size="13" /> 全部已读</button>
        <button class="btn sm ghost" :disabled="!!busy || !items.length" @click="clearAll"><AppIcon name="trash" :size="13" /> 清空</button>
        <button class="btn sm" :disabled="loading" @click="load"><AppIcon name="refresh" :size="13" /> 刷新</button>
      </div>
    </PageHeader>

    <div class="row wrap" style="gap:8px;margin-bottom:14px">
      <button class="btn sm" :class="{ 'is-on': filter === 'all' }" @click="switchFilter('all')">全部</button>
      <button class="btn sm" :class="{ 'is-on': filter === 'unread' }" @click="switchFilter('unread')">
        未读<span v-if="unreadCount" class="pill tiny accent" style="margin-left:6px">{{ unreadCount }}</span>
      </button>
    </div>

    <div v-if="loading" class="panel"><div class="small muted">加载中…</div></div>
    <div v-else-if="!items.length" class="panel">
      <div class="empty" style="padding:60px 20px">
        <span class="empty-icon"><AppIcon name="file" :size="22" /></span>
        <div>{{ filter === 'unread' ? '没有未读通知' : '还没有通知' }}</div>
        <div class="small">夜间整合、待办到期、精选推送等都会记在这里。</div>
      </div>
    </div>
    <div v-else class="col" style="gap:10px">
      <div
        v-for="it in items"
        :key="it.id"
        class="panel"
        :class="{ unread: !it.read_at }"
        style="cursor:pointer"
        @click="markOne(it)"
      >
        <div class="row between" style="align-items:flex-start;gap:12px">
          <div class="row" style="gap:10px;align-items:flex-start;min-width:0">
            <span class="notif-icon"><AppIcon :name="meta(it.kind).icon" :size="16" /></span>
            <div style="min-width:0">
              <div class="row" style="gap:8px;align-items:center">
                <span class="pill tiny">{{ meta(it.kind).label }}</span>
                <b class="notif-title">{{ it.title }}</b>
                <span v-if="!it.read_at" class="dot" aria-label="未读"></span>
              </div>
              <p class="notif-body">{{ it.body }}</p>
            </div>
          </div>
          <div class="col" style="align-items:flex-end;gap:6px;flex:none">
            <span class="small muted mono">{{ fmtTime(it.created_at) }}</span>
            <button v-if="it.link" class="btn ghost sm" @click.stop="open(it)">查看 <AppIcon name="arrow" :size="12" /></button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.panel.unread {
  border-color: color-mix(in srgb, var(--accent) 45%, var(--line));
  background: color-mix(in srgb, var(--surface) 88%, var(--accent) 6%);
}
.notif-icon {
  width: 30px;
  height: 30px;
  flex: none;
  border-radius: 9px;
  display: grid;
  place-items: center;
  background: color-mix(in srgb, var(--surface) 70%, var(--accent) 16%);
  color: var(--accent);
}
.notif-title { font-size: 14px; }
.notif-body {
  margin: 4px 0 0;
  font-size: 13px;
  color: var(--text-soft, var(--muted));
  white-space: pre-wrap;
  word-break: break-word;
}
.dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--accent);
  display: inline-block;
  flex: none;
}
</style>
