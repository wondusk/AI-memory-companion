<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { api, formatError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const navigate = inject('navigate', null)
const focusNode = inject('focusNode', null)

const loading = ref(true)
const rows = ref([])
const stats = ref(null)

const modeLabel = { agentic: 'agentic', legacy: 'legacy', '' : '未知' }

async function load() {
  loading.value = true
  try {
    const data = await api.reports(60)
    rows.value = data?.rows || []
    stats.value = data?.stats || null
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    loading.value = false
  }
}

function openNode(id) {
  if (focusNode) focusNode.value = id
  if (navigate) navigate('memory')
}

const hasRows = computed(() => rows.value.length > 0)

onMounted(load)
</script>

<template>
  <div class="page">
    <PageHeader title="整合报告" subtitle="每晚整合做了什么：新建 / 合并 / 连线 / 忽略，以及警告" eyebrow="Reports">
      <button class="btn sm" :disabled="loading" @click="load">
        <AppIcon name="refresh" :size="13" /> {{ loading ? '加载中…' : '刷新' }}
      </button>
    </PageHeader>

    <div class="stack">
      <div v-if="stats" class="grid cols-4">
        <div class="card stat"><div class="stat-label">覆盖天数</div><div class="stat-value">{{ stats.days }}</div></div>
        <div class="card stat"><div class="stat-label">处理片段</div><div class="stat-value">{{ stats.segments }}</div></div>
        <div class="card stat"><div class="stat-label">新建 / 合并</div><div class="stat-value">{{ stats.created }} / {{ stats.merged }}</div></div>
        <div class="card stat"><div class="stat-label">连线 / 忽略</div><div class="stat-value">{{ stats.linked }} / {{ stats.ignored }}</div></div>
      </div>

      <div v-if="loading" class="card"><div class="small muted">加载中…</div></div>
      <div v-else-if="!hasRows" class="card">
        <div class="empty">
          <span class="empty-icon"><AppIcon name="file" :size="22" /></span>
          <div>还没有整合报告</div>
          <div class="small">跑一次夜间整合（托盘或概览页）后，这里会出现每天的明细。</div>
        </div>
      </div>

      <div v-for="row in rows" :key="row.date" class="card">
        <div class="row between" style="align-items:flex-start">
          <div>
            <h3 style="margin:0">{{ row.date }}</h3>
            <div class="small muted">
              <span class="pill accent">{{ modeLabel[row.report.mode] || row.report.mode || '未知模式' }}</span>
              <span v-if="row.report.document_id" class="pill">文档 #{{ row.report.document_id }}</span>
              <span v-if="row.report.parts" class="pill">{{ row.report.parts }} 段</span>
              <span class="mono"> {{ row.created_at }}</span>
            </div>
          </div>
        </div>

        <div class="row wrap" style="margin-top:10px">
          <span class="pill">片段 {{ row.report.segments_processed }}</span>
          <span class="pill ok">新建 {{ row.report.created }}</span>
          <span class="pill">合并 {{ row.report.merged }}</span>
          <span class="pill">连线 {{ row.report.linked }}</span>
          <span class="pill">忽略 {{ row.report.ignored }}</span>
          <span v-if="row.report.superseded" class="pill warn">取代 {{ row.report.superseded }}</span>
          <span v-if="row.report.detail_rounds" class="pill">深挖 {{ row.report.detail_rounds }} 轮 / {{ row.report.detail_requests }} 次请求</span>
        </div>

        <div v-if="row.report.warnings && row.report.warnings.length" class="col" style="margin-top:10px">
          <div v-for="(w, i) in row.report.warnings" :key="i" class="small" style="color: var(--warn)">⚠ {{ w }}</div>
        </div>

        <div v-if="row.report.node_ids && row.report.node_ids.length" class="row wrap" style="margin-top:10px">
          <span class="small muted">涉及的节点：</span>
          <button v-for="id in row.report.node_ids.slice(0, 24)" :key="id" class="chip" @click="openNode(id)">#{{ id }}</button>
          <span v-if="row.report.node_ids.length > 24" class="small muted">…共 {{ row.report.node_ids.length }} 个</span>
        </div>
      </div>
    </div>
  </div>
</template>
