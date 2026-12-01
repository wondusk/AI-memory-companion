<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { api, formatError } from '../api'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const navigate = inject('navigate', null)
const focusNode = inject('focusNode', null)

const loading = ref(true)
const raw = ref({ nodes: [], edges: [], truncated: false })
const nodes = ref([])
const edges = ref([])
const typeFilter = ref('all')
const selected = ref(null)
const W = 960
const H = 600

const typeLabel = { fact: '事实', event: '事件', person: '人物', concept: '概念', todo: '待办' }
const typeColor = { fact: '#c4633f', event: '#d19a43', person: '#4e8a6b', concept: '#5b7fa6', todo: '#b04c45' }
const typeFilters = [
  { key: 'all', label: '全部' },
  { key: 'fact', label: '事实' },
  { key: 'event', label: '事件' },
  { key: 'person', label: '人物' },
  { key: 'concept', label: '概念' },
  { key: 'todo', label: '待办' },
]

const selectedNode = computed(() => nodes.value.find(n => n.id === selected.value) || null)

async function load() {
  loading.value = true
  try {
    const data = await api.graphData(260)
    raw.value = data || { nodes: [], edges: [], truncated: false }
    buildLayout()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    loading.value = false
  }
}

function buildLayout() {
  const list = (raw.value.nodes || []).map(n => ({ ...n }))
  if (!list.length) {
    nodes.value = []
    edges.value = []
    return
  }
  const index = new Map(list.map((n, i) => [n.id, i]))
  const es = (raw.value.edges || []).filter(e => index.has(e.src) && index.has(e.dst))

  // 初始按圆周摆放
  const cx = W / 2
  const cy = H / 2
  const R = Math.min(W, H) * 0.34
  list.forEach((n, i) => {
    const a = (i / list.length) * Math.PI * 2
    n.x = cx + Math.cos(a) * R
    n.y = cy + Math.sin(a) * R
    n.vx = 0
    n.vy = 0
  })

  const links = es.map(e => ({ s: list[index.get(e.src)], t: list[index.get(e.dst)], w: e.weight || 1, r: e.relation || 'related' }))
  const iterations = list.length > 160 ? 90 : 150

  for (let it = 0; it < iterations; it++) {
    const cooling = 1 - it / iterations

    // 斥力
    for (let i = 0; i < list.length; i++) {
      const a = list[i]
      for (let j = i + 1; j < list.length; j++) {
        const b = list[j]
        let dx = a.x - b.x
        let dy = a.y - b.y
        let d2 = dx * dx + dy * dy
        if (d2 < 0.01) {
          dx = (Math.random() - 0.5) * 2
          dy = (Math.random() - 0.5) * 2
          d2 = dx * dx + dy * dy
        }
        const d = Math.sqrt(d2)
        const force = 2600 / d2
        const fx = (dx / d) * force
        const fy = (dy / d) * force
        a.vx += fx
        a.vy += fy
        b.vx -= fx
        b.vy -= fy
      }
    }

    // 弹簧
    for (const l of links) {
      const dx = l.t.x - l.s.x
      const dy = l.t.y - l.s.y
      const d = Math.sqrt(dx * dx + dy * dy) || 1
      const rest = 120
      const k = 0.012 * (d - rest)
      const fx = (dx / d) * k
      const fy = (dy / d) * k
      l.s.vx += fx
      l.s.vy += fy
      l.t.vx -= fx
      l.t.vy -= fy
    }

    // 向心 + 阻尼
    for (const n of list) {
      n.vx += (cx - n.x) * 0.002
      n.vy += (cy - n.y) * 0.002
      n.x += Math.max(-18, Math.min(18, n.vx)) * cooling
      n.y += Math.max(-18, Math.min(18, n.vy)) * cooling
      n.vx *= 0.55
      n.vy *= 0.55
      n.x = Math.max(36, Math.min(W - 36, n.x))
      n.y = Math.max(36, Math.min(H - 36, n.y))
    }
  }
  nodes.value = list
  edges.value = links
}

const hasSimilar = computed(() => (raw.value.edges || []).some(e => e.relation === 'similar'))

const visibleNodes = computed(() => {
  const q = ''
  return nodes.value.filter(n => typeFilter.value === 'all' || n.type === typeFilter.value)
})

const visibleEdges = computed(() => {
  const ids = new Set(visibleNodes.value.map(n => n.id))
  return edges.value.filter(l => ids.has(l.s.id) && ids.has(l.t.id))
})

function radius(n) {
  return 6 + Number(n.importance || 0) * 7 + Math.min(n.degree || 0, 8) * 0.7
}

function label(n) {
  if (n.degree >= 2 || n.importance >= 0.7) return n.title.length > 12 ? n.title.slice(0, 12) + '…' : n.title
  return ''
}

function openNode(n) {
  selected.value = n.id
  if (focusNode) focusNode.value = n.id
  if (navigate) navigate('memory')
}

onMounted(load)
</script>

<template>
  <section class="view">
    <PageHeader title="关系图" subtitle="节点越重要越大，连线是记忆之间的关联；点节点可直接打开" eyebrow="Graph" />

    <div class="panel">
      <div class="panel-head">
        <div>
          <h3>记忆图谱</h3>
          <p class="panel-sub">
            {{ raw.nodes.length }} 个节点 · {{ raw.edges.length }} 条边<template v-if="hasSimilar">（虚线为语义相似）</template><template v-if="raw.truncated">（只显示重要度最高的前 260 个）</template>
          </p>
        </div>
        <button class="btn sm" :disabled="loading" @click="load">
          <AppIcon name="refresh" :size="13" /> {{ loading ? '加载中…' : '重排' }}
        </button>
      </div>

      <div class="type-chips">
        <button
          v-for="t in typeFilters"
          :key="t.key"
          class="chip"
          :class="{ active: typeFilter === t.key }"
          @click="typeFilter = t.key"
        >{{ t.label }}</button>
      </div>

      <div v-if="!loading && !nodes.length" class="empty">
        <span class="empty-icon"><AppIcon name="library" :size="22" /></span>
        <div>还没有可以画的记忆</div>
        <div class="small">先在概览或采集页记录几条，跑一次夜间整合后再来看。</div>
      </div>

      <svg v-else class="graph-svg" :viewBox="`0 0 ${W} ${H}`" role="img" aria-label="记忆关系图">
        <line
          v-for="(l, i) in visibleEdges"
          :key="'e' + i"
          :x1="l.s.x" :y1="l.s.y" :x2="l.t.x" :y2="l.t.y"
          :class="['graph-edge', { similar: l.r === 'similar' }]"
          :stroke-width="Math.max(0.8, Math.min(3, l.w))"
        />
        <g
          v-for="n in visibleNodes"
          :key="n.id"
          class="graph-node"
          :class="{ active: selected === n.id }"
          @click="openNode(n)"
        >
          <circle :cx="n.x" :cy="n.y" :r="radius(n)" :fill="typeColor[n.type] || '#8e7b66'" :fill-opacity="selected === n.id ? 1 : 0.78" />
          <text v-if="label(n)" :x="n.x" :y="n.y - radius(n) - 6" text-anchor="middle">{{ label(n) }}</text>
          <title>{{ typeLabel[n.type] || n.type }} · {{ n.title }} · 重要度 {{ Number(n.importance).toFixed(2) }}</title>
        </g>
      </svg>

      <div v-if="selectedNode" class="row between small" style="margin-top:8px">
        <span>已选：{{ selectedNode.title }}（{{ typeLabel[selectedNode.type] || selectedNode.type }}，度数 {{ selectedNode.degree }}）</span>
        <button class="btn sm" @click="openNode(selectedNode)">在记忆库打开</button>
      </div>
    </div>
  </section>
</template>

<style scoped>
.graph-svg {
  width: 100%;
  height: auto;
  background: var(--surface-2);
  border: 1px solid var(--line);
  border-radius: var(--radius-lg, 14px);
}
.graph-edge {
  stroke: var(--line-strong);
  stroke-opacity: 0.55;
}
.graph-edge.similar {
  stroke: var(--accent);
  stroke-opacity: 0.32;
  stroke-dasharray: 4 4;
}
.graph-node circle {
  cursor: pointer;
  transition: fill-opacity 0.15s ease;
}
.graph-node text {
  font-size: 10px;
  fill: var(--text-soft);
  pointer-events: none;
}
.graph-node:hover circle {
  fill-opacity: 1;
}
</style>
