<script setup>
import { computed, inject, onMounted, reactive, ref } from 'vue'
import { api, formatError } from '../api'

const notify = inject('notify')
const nodes = ref([])
const query = ref('')
const selected = ref(null)
const detail = ref(null)
const loading = ref(false)
const busy = ref(false)
const aiInstruction = ref('')
const form = reactive({ title: '', content: '', summary: '', type: 'fact', importance: 0.5, status: 'active', due_at: '' })

const typeLabel = { fact: '事实', event: '事件', person: '人物', concept: '概念', todo: '待办', day: '日期' }

const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return nodes.value || []
  return (nodes.value || []).filter(n =>
    n.title.toLowerCase().includes(q) || (n.summary || '').toLowerCase().includes(q) || n.type.includes(q))
})

const pageSize = 300
const visible = computed(() => filtered.value.slice(0, pageSize))

async function load() {
  loading.value = true
  try {
    nodes.value = (await api.listNodes()) || []
    if (!selected.value && nodes.value.length) select(nodes.value[0])
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    loading.value = false
  }
}

async function deepSearch() {
  loading.value = true
  try {
    nodes.value = (await api.searchNodes(query.value.trim(), 200)) || []
    selected.value = null
    detail.value = null
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    loading.value = false
  }
}

async function select(node) {
  selected.value = node.id
  try {
    detail.value = await api.node(node.id)
    form.title = detail.value.title
    form.content = detail.value.content
    form.summary = detail.value.summary
    form.type = detail.value.type
    form.importance = detail.value.importance
    form.status = detail.value.status
    form.due_at = detail.value.due_at || ''
    aiInstruction.value = ''
  } catch (err) {
    notify(formatError(err), 'error')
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
    await load()
    await select({ id: detail.value.id })
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = false
  }
}

async function aiRewrite() {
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

async function remove() {
  if (!detail.value) return
  if (!confirm(`删除节点「${detail.value.title}」？边、复习记录与卡片会级联删除。`)) return
  try {
    await api.deleteNode(detail.value.id)
    notify('已删除', 'ok')
    detail.value = null
    selected.value = null
    await load()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="page-title">
      <h1>记忆库</h1>
      <span class="sub">{{ nodes.length }} 个节点</span>
      <span v-if="loading" class="spin"></span>
      <span class="grow"></span>
      <input v-model="query" placeholder="搜索标题 / 正文 / 摘要" style="max-width:240px" />
            <button :disabled="loading" @click="deepSearch">搜索</button>
      <button @click="load">刷新</button>
    </div>

    <div class="grid cols-2" style="grid-template-columns: minmax(280px, 1fr) minmax(360px, 1.2fr); align-items: start">
      <div class="card" style="padding:0; overflow:hidden">
        <table class="table">
          <thead><tr><th>ID</th><th>类型</th><th>标题</th><th>重要度</th><th>到期</th></tr></thead>
          <tbody>
            <tr v-for="n in visible" :key="n.id" :class="{ active: selected === n.id }" @click="select(n)">
              <td class="mono">{{ n.id }}</td>
              <td><span class="pill">{{ typeLabel[n.type] || n.type }}</span></td>
              <td>{{ n.title }}</td>
              <td>{{ Number(n.importance).toFixed(2) }}</td>
              <td class="mono small">{{ n.due_at || '—' }}</td>
            </tr>
          </tbody>
        </table>
        <div v-if="!filtered.length" class="empty">没有匹配的节点</div>
        <div v-else-if="filtered.length > visible.length" class="small muted" style="padding:10px 12px">
          仅显示前 {{ visible.length }} 条，请用搜索缩小范围
        </div>
      </div>

      <div class="card">
        <template v-if="detail">
          <div class="row between">
            <h3 style="margin:0">节点 #{{ detail.id }} · {{ typeLabel[detail.type] || detail.type }}</h3>
            <span class="pill" :class="detail.status === 'active' ? 'ok' : 'warn'">{{ detail.status }}</span>
          </div>

          <div class="col" style="margin-top:12px">
            <div class="field"><label>标题</label><input v-model="form.title" /></div>
            <div class="field"><label>内容（已脱敏）</label><textarea v-model="form.content" style="min-height:180px"></textarea></div>
            <div class="field"><label>摘要（供管理 agent 索引）</label><input v-model="form.summary" placeholder="留空则由索引兜底" /></div>
            <div class="row">
              <div class="field grow">
                <label>类型</label>
                <select v-model="form.type">
                  <option value="fact">事实</option><option value="event">事件</option>
                  <option value="person">人物</option><option value="concept">概念</option>
                  <option value="todo">待办</option>
                </select>
              </div>
              <div class="field grow"><label>重要度</label><input v-model.number="form.importance" type="number" min="0" max="1" step="0.1" /></div>
              <div class="field grow">
                <label>状态</label>
                <select v-model="form.status">
                  <option value="active">active</option><option value="archived">archived</option><option value="superseded">superseded</option>
                </select>
              </div>
            </div>
            <div v-if="form.type === 'todo'" class="field">
              <label>截止日期（用于控制中心提醒）</label>
              <input v-model="form.due_at" type="date" />
            </div>
            <div class="field">
              <label>AI 改写要求</label>
              <div class="row">
                <input v-model="aiInstruction" class="grow" placeholder="例如：补上适用条件，删掉重复描述" />
                <button :disabled="busy || !aiInstruction.trim()" @click="aiRewrite">改写</button>
              </div>
            </div>
            <div class="row wrap">
              <button class="primary" :disabled="busy" @click="save">保存</button>
              <button class="ghost" @click="setImportance('very_high')">很重要</button>
              <button class="ghost" @click="setImportance('high')">重要</button>
              <button class="ghost" @click="setImportance('normal')">一般</button>
              <button class="ghost" @click="setImportance('low')">不重要</button>
              <span class="grow"></span>
              <button class="danger" @click="remove">删除</button>
            </div>
          </div>

          <div class="section">
            <div class="row small muted wrap">
              <span>step {{ detail.step }}</span><span>间隔 {{ detail.interval_days }} 天</span>
              <span>reps {{ detail.reps }}</span><span>lapses {{ detail.lapses }}</span>
              <span>到期 {{ detail.due_at || '—' }}</span>
            </div>
            <div class="row small muted wrap" style="margin-top:8px">
              <span>出边：{{ detail.edges_out?.length || 0 }}</span>
              <span>入边：{{ detail.edges_in?.length || 0 }}</span>
              <span class="mono">来源片段 {{ detail.source_segment_ids }}</span>
            </div>
          </div>
        </template>
        <div v-else class="empty">从左侧选择一条记忆</div>
      </div>
    </div>
  </div>
</template>