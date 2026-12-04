<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { api, formatError } from '../api'
import AppIcon from '../components/AppIcon.vue'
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
const hovered = ref(null)
const search = ref('')
const scale = ref(1)
const panX = ref(0)
const panY = ref(0)
const W = 960
const H = 600

const typeLabel = { fact: '事实', event: '事件', person: '人物', concept: '概念', todo: '待办' }
const typeColor = {
  fact: 'var(--graph-fact)', event: 'var(--graph-event)', person: 'var(--graph-person)',
  concept: 'var(--graph-concept)', todo: 'var(--graph-todo)',
}
const typeFilters = [
  { key: 'all', label: '全部' },
  { key: 'fact', label: '事实' },
  { key: 'event', label: '事件' },
  { key: 'person', label: '人物' },
  { key: 'concept', label: '概念' },
  { key: 'todo', label: '待办' },
]

const selectedNode = computed(() => nodes.value.find(n => n.id === selected.value) || null)

const legend = [
  { key: 'related', label: '关联' },
  { key: 'part_of', label: '从属' },
  { key: 'causes', label: '因果' },
  { key: 'similar', label: '语义相似' },
]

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

const visibleNodes = computed(() =>
  nodes.value.filter(n => typeFilter.value === 'all' || n.type === typeFilter.value),
)

const visibleEdges = computed(() => {
  const ids = new Set(visibleNodes.value.map(n => n.id))
  return edges.value.filter(l => ids.has(l.s.id) && ids.has(l.t.id))
})

const activeId = computed(() => hovered.value || selected.value)
const transform = computed(() => `translate(${panX.value} ${panY.value}) scale(${scale.value})`)
const searchMatches = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return new Set()
  return new Set(nodes.value.filter(n => n.title.toLowerCase().includes(q)).map(n => n.id))
})
const neighborIDs = computed(() => {
  const id = activeId.value
  if (!id) return null
  const set = new Set([id])
  for (const l of visibleEdges.value) {
    if (l.s.id === id) set.add(l.t.id)
    if (l.t.id === id) set.add(l.s.id)
  }
  return set
})

function nodeState(n) {
  const cls = { dim: false, match: false }
  if (search.value.trim() && searchMatches.value.has(n.id)) cls.match = true
  if (neighborIDs.value && !neighborIDs.value.has(n.id)) cls.dim = true
  return cls
}

function edgeState(l) {
  const id = activeId.value
  return { dim: !!id && l.s.id !== id && l.t.id !== id }
}

function resetView() {
  scale.value = 1
  panX.value = 0
  panY.value = 0
}

function focusMatch(e) {
  if (e?.isComposing || e?.keyCode === 229) return
  const q = search.value.trim().toLowerCase()
  if (!q) return
  const hit = nodes.value.find(n => n.title.toLowerCase().includes(q))
  if (!hit) return
  selected.value = hit.id
  scale.value = 1.8
  panX.value = W / 2 - hit.x * scale.value
  panY.value = H / 2 - hit.y * scale.value
}

let drag = null

function onWheel(e) {
  e.preventDefault()
  const rect = e.currentTarget.getBoundingClientRect()
  const mx = (e.clientX - rect.left) * (W / rect.width)
  const my = (e.clientY - rect.top) * (H / rect.height)
  const next = Math.min(4, Math.max(1, scale.value * (e.deltaY < 0 ? 1.15 : 0.87)))
  panX.value = mx - (mx - panX.value) * (next / scale.value)
  panY.value = my - (my - panY.value) * (next / scale.value)
  scale.value = next
}

function onPanStart(e) {
  if (e.target.closest('.graph-node')) return
  drag = { x: e.clientX, y: e.clientY, panX: panX.value, panY: panY.value }
  e.currentTarget.setPointerCapture?.(e.pointerId)
}

function onPanMove(e) {
  if (!drag) return
  const rect = e.currentTarget.getBoundingClientRect()
  panX.value = drag.panX + (e.clientX - drag.x) * (W / rect.width)
  panY.value = drag.panY + (e.clientY - drag.y) * (H / rect.height)
}

function onPanEnd(e) {
  if (!drag) return
  drag = null
  try {
    e.currentTarget.releasePointerCapture?.(e.pointerId)
  } catch (_) {}
}

function radius(n) {
  return 6 + Number(n.importance || 0) * 7 + Math.min(n.degree || 0, 8) * 0.7
}

function label(n) {
  const t = (n.title || '').trim()
  if (!t) return ''
  return t.length > 14 ? t.slice(0, 14) + '…' : t
}

function selectNode(n) {
  selected.value = n.id
}

function openNode(n) {
  selected.value = n.id
  if (focusNode) focusNode.value = n.id
  if (navigate) navigate('memory')
}

onMounted(load)
</script>

<template>
  <div class="page">
    <PageHeader title="关系图" subtitle="节点越重要越大，连线是记忆之间的关联；单击选中，双击在记忆库打开" eyebrow="Graph" />

    <div class="panel">
      <div class="panel-head">
        <div>
          <h3>记忆图谱</h3>
          <p class="panel-sub">
            {{ raw.nodes.length }} 个节点 · {{ (raw.edges || []).length }} 条边<template v-if="hasSimilar">（虚线为语义相似）</template><template v-if="raw.truncated">（只显示重要度最高的前 260 个）</template>
          </p>
        </div>
        <button class="btn sm" :disabled="loading" @click="load">
          <AppIcon name="refresh" :size="13" /> {{ loading ? '加载中…' : '重排' }}
        </button>
      </div>

      <div class="graph-tools">
        <input v-model="search" placeholder="搜索节点标题，回车定位" @keyup.enter="focusMatch" />
        <button class="btn sm" :disabled="!search.trim()" @click="focusMatch">定位</button>
        <span class="spacer"></span>
        <button class="btn ghost sm" @click="resetView">重置视图</button>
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

      <svg
        v-else
        class="graph-svg"
        :viewBox="`0 0 ${W} ${H}`"
        role="img"
        aria-label="记忆关系图"
        @wheel="onWheel"
        @pointerdown="onPanStart"
        @pointermove="onPanMove"
        @pointerup="onPanEnd"
        @pointerleave="onPanEnd"
      >
        <g :transform="transform">
          <line
            v-for="(l, i) in visibleEdges"
            :key="'e' + i"
            :x1="l.s.x" :y1="l.s.y" :x2="l.t.x" :y2="l.t.y"
            :class="['graph-edge', 'rel-' + (l.r || 'related'), edgeState(l)]"
            :stroke-width="Math.max(0.8, Math.min(3, l.w))"
          />
          <g
            v-for="n in visibleNodes"
            :key="n.id"
            class="graph-node"
            :class="[{ active: selected === n.id }, nodeState(n)]"
            @click="selectNode(n)"
            @dblclick="openNode(n)"
            @mouseenter="hovered = n.id"
            @mouseleave="hovered = null"
          >
            <circle :cx="n.x" :cy="n.y" :r="radius(n)" :fill="typeColor[n.type] || 'var(--graph-other)'" :fill-opacity="selected === n.id ? 1 : 0.78" />
            <text v-if="label(n)" :x="n.x" :y="n.y - radius(n) - 6" text-anchor="middle">{{ label(n) }}</text>
            <title>{{ typeLabel[n.type] || n.type }} · {{ n.title }} · 重要度 {{ Number(n.importance).toFixed(2) }}</title>
          </g>
        </g>
      </svg>

      <div class="edge-legend">
        <span v-for="l in legend" :key="l.key">
          <i :class="'rel-' + l.key"></i>{{ l.label }}
        </span>
        <span v-if="search.trim()" class="small muted">匹配 {{ searchMatches.size }} 个节点</span>
      </div>

      <div v-if="selectedNode" class="row between small" style="margin-top:8px">
        <span>已选：{{ selectedNode.title }}（{{ typeLabel[selectedNode.type] || selectedNode.type }}，度数 {{ selectedNode.degree }}）</span>
        <button class="btn sm" @click="openNode(selectedNode)">在记忆库打开</button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.graph-tools {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
  margin: 8px 0 4px;
}
.graph-tools input {
  flex: 1 1 220px;
  max-width: 320px;
}
.graph-svg {
  width: 100%;
  height: auto;
  background: var(--surface-2);
  border: 1px solid var(--line);
  border-radius: var(--radius-lg, 14px);
  cursor: grab;
  touch-action: none;
}
.graph-svg:active {
  cursor: grabbing;
}
.graph-edge {
  stroke: var(--line-strong);
  stroke-opacity: 0.55;
  transition: opacity 0.15s ease;
}
.graph-edge.rel-similar {
  stroke: var(--accent);
  stroke-opacity: 0.42;
  stroke-dasharray: 4 4;
}
.graph-edge.rel-causes {
  stroke: #b04c45;
}
.graph-edge.rel-part_of {
  stroke: #4e8a6b;
}
.graph-edge.dim {
  opacity: 0.08;
}
.graph-node.dim {
  opacity: 0.12;
}
.graph-node.match circle {
  stroke: var(--accent);
  stroke-width: 2.5;
}
.edge-legend {
  display: flex;
  gap: 14px;
  flex-wrap: wrap;
  align-items: center;
  margin-top: 8px;
  font-size: 12px;
  color: var(--text-soft);
}
.edge-legend i {
  display: inline-block;
  width: 22px;
  height: 0;
  border-top: 2px solid var(--line-strong);
  margin-right: 6px;
  vertical-align: middle;
}
.edge-legend i.rel-similar {
  border-top-color: var(--accent);
  border-top-style: dashed;
}
.edge-legend i.rel-causes {
  border-top-color: #b04c45;
}
.edge-legend i.rel-part_of {
  border-top-color: #4e8a6b;
}
.graph-node circle {
  cursor: pointer;
  transition: fill-opacity 0.15s ease;
}
.graph-node text {
  font-size: 10px;
  fill: var(--text-soft);
  paint-order: stroke;
  stroke: var(--surface);
  stroke-width: 3px;
  stroke-linejoin: round;
  pointer-events: none;
}
.graph-node:hover circle {
  fill-opacity: 1;
}
</style>
