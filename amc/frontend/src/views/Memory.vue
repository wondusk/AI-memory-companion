<script setup>
import { computed, inject, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api, formatError } from '../api'
import { localDate } from '../date'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const confirm = inject('confirm')
const focusNode = inject('focusNode', null)
const nodes = ref([])
const query = ref('')
const typeFilter = ref('all')
const statusFilter = ref('active')
const selected = ref(null)
const detail = ref(null)
const loading = ref(false)
const busy = ref(false)
const pendingSegments = ref(0)
const aiInstruction = ref('')
const form = reactive({ title: '', content: '', summary: '', type: 'fact', importance: 0.5, status: 'active', due_at: '' })
let selectSeq = 0
let listSeq = 0

const typeLabel = { fact: '事实', event: '事件', person: '人物', concept: '概念', todo: '待办', day: '日程' }
const typeFilters = [
  { key: 'all', label: '全部' },
  { key: 'fact', label: '事实' },
  { key: 'event', label: '事件' },
  { key: 'person', label: '人物' },
  { key: 'concept', label: '概念' },
  { key: 'todo', label: '待办' },
]

const today = localDate()
const searched = ref(false)
const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  const wantArchived = statusFilter.value === 'archived'
  return (nodes.value || []).filter(n => {
    const archived = n.status === 'archived'
    if (wantArchived !== archived) return false
    if (typeFilter.value !== 'all' && n.type !== typeFilter.value) return false
    if (searched.value || !q) return true
    return n.title.toLowerCase().includes(q) || (n.summary || '').toLowerCase().includes(q) || n.type.includes(q)
  })
})

const activeCount = computed(() => nodes.value.filter(n => n.status !== 'archived').length)
const archivedCount = computed(() => nodes.value.filter(n => n.status === 'archived').length)
const pageSize = ref(300)
const ordered = computed(() => {
  if (searched.value) return filtered.value
  return [...filtered.value].sort((a, b) => b.id - a.id)
})
const visible = computed(() => ordered.value.slice(0, pageSize.value))
function showMore() { pageSize.value += 300 }

async function load() {
  const seq = ++listSeq
  loading.value = true
  try {
    const list = ((await api.listNodes()) || []).filter(n => n.type !== 'day')
    if (seq !== listSeq) return
    nodes.value = list
    searched.value = false
    pageSize.value = 300
    if (!selected.value && list.length) select(list[0])
    api.stats().then((s) => {
      if (seq === listSeq) pendingSegments.value = s?.pending_segments || 0
    }).catch(() => {})
  } catch (err) {
    if (seq === listSeq) notify(formatError(err), 'error')
  } finally {
    if (seq === listSeq) loading.value = false
  }
}

async function deepSearch(e) {
  if (e?.isComposing || e?.keyCode === 229) return
  const text = query.value.trim()
  if (!text) { await load(); return }
  const seq = ++listSeq
  loading.value = true
  try {
    const list = ((await api.searchNodes(text, 200)) || []).filter(n => n.type !== 'day')
    if (seq !== listSeq) return
    nodes.value = list
    searched.value = true
    pageSize.value = 300
    selected.value = null
    detail.value = null
    selectSeq += 1
  } catch (err) {
    if (seq === listSeq) notify(formatError(err), 'error')
  } finally {
    if (seq === listSeq) loading.value = false
  }
}

function clearSearch() {
  query.value = ''
  load()
}

async function select(node) {
  const seq = ++selectSeq
  selected.value = node.id
  try {
    const data = await api.node(node.id)
    if (seq !== selectSeq) return
    detail.value = data
    form.title = data.title
    form.content = data.content
    form.summary = data.summary
    form.type = data.type
    form.importance = data.importance
    form.status = data.status
    form.due_at = data.due_at || ''
    aiInstruction.value = ''
  } catch (err) {
    if (seq === selectSeq) notify(formatError(err), 'error')
  }
}

async function save() {
  if (!detail.value) return
  busy.value = true
  try {
    await api.updateNode({
      id: detail.value.id, title: form.title, content: form.content,
      summary: form.summary, type: form.type,
      importance: Number(form.importance), status: form.status,
      ...(form.type === 'todo' ? { due_at: form.due_at } : {}),
    })
    notify('已保存', 'ok')
    const keep = detail.value.id
    await load()
    const target = nodes.value.find(n => n.id === keep)
    if (target) await select(target)
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = false
  }
}

async function aiRewrite(e) {
  if (e?.isComposing || e?.keyCode === 229) return
  if (!detail.value || !aiInstruction.value.trim()) return
  busy.value = true
  try {
    const result = await api.editWithLLM(detail.value.id, aiInstruction.value)
    form.title = result.title
    form.content = result.content
    form.summary = result.summary
    form.type = result.node_type
    form.importance = result.importance
    notify(result.note || 'AI 已改写，确认后保存', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = false
  }
}

async function setImportance(level) {
  if (!detail.value) return
  try {
    const result = await api.setImportance(detail.value.id, level)
    form.importance = result.importance
    notify(`重要度 → ${result.importance}${result.reviewable ? '' : '（已移出复习）'}`, 'ok')
    await load()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function restoreNode() {
  if (!detail.value) return
  busy.value = true
  try {
    await api.restoreNode(detail.value.id)
    notify('已从回收站恢复，明天会重新进入复习', 'ok')
    selected.value = null
    detail.value = null
    await load()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = false
  }
}

async function purgeNode() {
  if (!detail.value) return
  if (!(await confirm({
    title: '永久删除记忆',
    message: `永久删除「${detail.value.title}」？

边、复习记录与卡片会一并删除，无法恢复。`,
    confirmText: '永久删除',
    danger: true,
  }))) return
  busy.value = true
  try {
    await api.deleteNode(detail.value.id)
    notify('已永久删除', 'ok')
    selected.value = null
    detail.value = null
    await load()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = false
  }
}

async function remove() {
  if (!detail.value) return
  if (!(await confirm({
    title: '移入回收站',
    message: `把「${detail.value.title}」移入回收站？可以稍后在「回收站」里恢复。`,
    confirmText: '移入回收站',
    danger: true,
  }))) return
  try {
    await api.archiveNode(detail.value.id)
    notify('已移入回收站', 'ok')
    detail.value = null
    selected.value = null
    await load()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function consumeFocus(id) {
  if (!id) return
  if (!nodes.value.length) await load()
  const target = nodes.value.find(n => n.id === id)
  if (target) await select(target)
  else notify(`没有找到节点 #${id}，可能已被删除`, 'error')
  if (focusNode) focusNode.value = null
}

onMounted(async () => {
  await load()
  if (focusNode?.value) await consumeFocus(focusNode.value)
})

watch(focusNode, consumeFocus)
onBeforeUnmount(() => {
  listSeq += 1
  selectSeq += 1
})
</script>

<template>
  <div class="page">
    <PageHeader title="记忆库" :subtitle="`${activeCount} 条活跃记忆 · 回收站 ${archivedCount} 条 · 全部保存在本机`">
      <span v-if="loading" class="spin"></span>
      <button class="btn sm" :disabled="loading" @click="load">
        <AppIcon name="refresh" :size="13" /> 刷新
      </button>
    </PageHeader>

    <div class="memory-layout">
      <div class="panel tight memory-list">
        <div class="memory-toolbar">
          <input
            v-model="query"
            placeholder="搜索标题 / 正文 / 摘要"
            @keyup.enter="deepSearch"
            @keyup.esc="clearSearch"
          />
          <button class="btn primary sm" :disabled="loading" @click="deepSearch">
            <AppIcon name="search" :size="14" /> 深搜
          </button>
        </div>

        <div class="filter-bar">
          <div class="row wrap" style="gap:5px">
            <button
              v-for="t in typeFilters"
              :key="t.key"
              class="chip"
              :class="{ active: typeFilter === t.key }"
              @click="typeFilter = t.key"
            >{{ t.label }}</button>
          </div>
          <div class="segmented">
            <button :class="{ active: statusFilter === 'active' }" @click="statusFilter = 'active'">活跃</button>
            <button :class="{ active: statusFilter === 'archived' }" @click="statusFilter = 'archived'">回收站</button>
          </div>
        </div>

        <div v-if="searched" class="search-hint">
          <AppIcon name="spark" :size="12" />
          <span class="grow">按相关度排序的深搜结果</span>
          <button class="btn ghost sm" @click="clearSearch">清除</button>
        </div>

        <div class="memory-scroll scroll">
          <button
            v-for="n in visible"
            :key="n.id"
            class="memory-item"
            :class="{ active: selected === n.id }"
            @click="select(n)"
          >
            <span class="memory-item-top">
              <span class="memory-item-title">{{ n.title }}</span>
              <span class="mono memory-item-id">#{{ n.id }}</span>
            </span>
            <span class="memory-item-summary">{{ n.summary || '暂无摘要' }}</span>
            <span class="memory-item-meta">
              <span class="pill">{{ typeLabel[n.type] || n.type }}</span>
              <span v-if="n.status === 'archived'" class="pill warn">回收站</span>
              <span v-if="n.due_at" class="pill" :class="n.due_at <= today ? 'danger' : 'gold'">{{ n.due_at }}</span>
              <span class="mono">重要度 {{ Number(n.importance).toFixed(2) }}</span>
            </span>
          </button>

          <div v-if="!filtered.length" class="empty">
            <span class="empty-icon"><AppIcon name="library" :size="22" /></span>
            <div>没有匹配的记忆</div>
            <div v-if="statusFilter === 'archived'" class="small">回收站是空的。</div>
            <div v-else-if="pendingSegments > 0" class="small">有 {{ pendingSegments }} 条待整合片段，配置 API Key 或运行夜间整合后会出现在这里。</div>
            <div v-else class="small">换个关键词，或先在概览页记录一条。</div>
          </div>
          <div v-else-if="ordered.length > visible.length" class="row small muted" style="padding:10px 12px;gap:8px;align-items:center">
            <span>已显示 {{ visible.length }} / {{ ordered.length }} 条</span>
            <button class="btn ghost sm" @click="showMore">再显示 300 条</button>
          </div>
        </div>
      </div>

      <div class="panel detail-panel scroll">
        <template v-if="detail">
          <div class="detail-sticky">
            <div class="detail-head">
              <div>
                <span class="eyebrow">节点 #{{ detail.id }} · {{ typeLabel[detail.type] || detail.type }}</span>
                <h2>{{ detail.title }}</h2>
              </div>
              <div class="row" style="gap:6px">
                <span class="pill" :class="detail.status === 'active' ? 'ok' : 'warn'">{{ detail.status }}</span>
                <button class="btn primary sm" :disabled="busy" @click="save">保存</button>
              </div>
            </div>
          </div>

          <div class="detail-body">
            <div class="detail-section" style="border-top:none;margin-top:12px;padding-top:0">
              <div class="detail-section-title">正文</div>
              <div class="col">
                <div class="field"><label>标题</label><input v-model="form.title" /></div>
                <div class="field"><label>内容（已脱敏）</label><textarea v-model="form.content" style="min-height:190px"></textarea></div>
                <div class="field"><label>摘要（供管理 agent 索引）</label><input v-model="form.summary" placeholder="留空则由索引兜底" /></div>
              </div>
            </div>

            <div class="detail-section">
              <div class="detail-section-title">分类与调度</div>
              <div class="row wrap" style="align-items:flex-start">
                <div class="field grow">
                  <label>类型</label>
                  <select v-model="form.type">
                    <option value="fact">事实</option><option value="event">事件</option>
                    <option value="person">人物</option><option value="concept">概念</option>
                    <option value="todo">待办</option>
                  </select>
                </div>
                <div class="field grow"><label>重要度（0–1）</label><input v-model.number="form.importance" type="number" min="0" max="1" step="0.1" /></div>
                <div class="field grow">
                  <label>状态</label>
                  <select v-model="form.status">
                    <option value="active">active</option><option value="archived">archived</option><option value="superseded">superseded</option>
                  </select>
                </div>
              </div>
              <div v-if="form.type === 'todo'" class="field" style="margin-top:10px">
                <label>截止日期（用于概览提醒）</label>
                <input v-model="form.due_at" type="date" />
              </div>
              <div class="row wrap" style="margin-top:10px">
                <span class="small muted" style="margin-right:2px">快捷重要度</span>
                <button class="btn ghost sm" @click="setImportance('very_high')">很重要</button>
                <button class="btn ghost sm" @click="setImportance('high')">重要</button>
                <button class="btn ghost sm" @click="setImportance('normal')">一般</button>
                <button class="btn ghost sm" @click="setImportance('low')">不重要</button>
                <span class="grow"></span>
                <template v-if="detail.status === 'archived'">
                  <button class="btn primary sm" :disabled="busy" @click="restoreNode">恢复</button>
                  <button class="btn danger sm" :disabled="busy" @click="purgeNode">永久删除</button>
                </template>
                <button v-else class="btn danger sm" :disabled="busy" @click="remove">移入回收站</button>
              </div>
            </div>

            <div class="detail-section">
              <div class="detail-section-title">AI 改写</div>
              <div class="row">
                <input v-model="aiInstruction" class="grow" placeholder="例如：补上适用条件，删掉重复描述" @keyup.enter="aiRewrite" />
                <button class="btn" :disabled="busy || !aiInstruction.trim()" @click="aiRewrite">改写</button>
              </div>
              <p class="small muted" style="margin:8px 0 0">改写结果会先填入上方表单，确认后再保存。</p>
            </div>

            <div class="detail-section">
              <div class="detail-section-title">复习与关系</div>
              <div class="meta-grid">
                <div class="meta-item"><div class="meta-label">复习步数</div><div class="meta-value">{{ detail.step }}</div></div>
                <div class="meta-item"><div class="meta-label">间隔</div><div class="meta-value">{{ detail.interval_days }} 天</div></div>
                <div class="meta-item"><div class="meta-label">到期</div><div class="meta-value">{{ detail.due_at || '—' }}</div></div>
                <div class="meta-item"><div class="meta-label">成功次数</div><div class="meta-value">{{ detail.reps }}</div></div>
                <div class="meta-item"><div class="meta-label">遗忘次数</div><div class="meta-value">{{ detail.lapses }}</div></div>
                <div class="meta-item"><div class="meta-label">来源片段</div><div class="meta-value mono">{{ detail.source_segment_ids }}</div></div>
              </div>
              <div v-if="detail.origins && detail.origins.length" class="row wrap" style="margin-top:10px;gap:6px">
                <span class="small muted">来源会话：</span>
                <span v-for="o in detail.origins" :key="o" class="pill">{{ o }}</span>
              </div>
              <div class="row small muted wrap" style="margin-top:10px;gap:14px">
                <span>出边 {{ detail.edges_out?.length || 0 }}</span>
                <span>入边 {{ detail.edges_in?.length || 0 }}</span>
              </div>
            </div>
          </div>
        </template>

        <div v-else class="empty" style="padding-top:90px">
          <span class="empty-icon"><AppIcon name="library" :size="22" /></span>
          <div>从左侧选择一条记忆</div>
          <div class="small">可以编辑内容、调整重要度，或让 AI 帮你改写。</div>
        </div>
      </div>
    </div>
  </div>
</template>