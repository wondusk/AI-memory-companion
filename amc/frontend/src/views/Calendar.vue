<script setup>
import { computed, inject, onBeforeUnmount, onMounted, ref } from 'vue'
import { api, formatError } from '../api'
import { localDate } from '../date'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const navigate = inject('navigate', null)
const focusNode = inject('focusNode', null)

const today = new Date()
const cursor = ref(new Date(today.getFullYear(), today.getMonth(), 1))
const days = ref({})
const selected = ref(localDate(today))
const dayNodes = ref([])
const reminders = ref([])
const loading = ref(true)
const nodeLoading = ref(false)
let monthSeq = 0
let daySeq = 0

const weekdays = ['一', '二', '三', '四', '五', '六', '日']

const monthLabel = computed(() => `${cursor.value.getFullYear()} 年 ${cursor.value.getMonth() + 1} 月`)

const monthKey = computed(() => {
  const y = cursor.value.getFullYear()
  const m = String(cursor.value.getMonth() + 1).padStart(2, '0')
  return `${y}-${m}`
})

// 生成 6×7 的格子（周一起始）。
const grid = computed(() => {
  const first = new Date(cursor.value.getFullYear(), cursor.value.getMonth(), 1)
  const startOffset = (first.getDay() + 6) % 7
  const start = new Date(first)
  start.setDate(first.getDate() - startOffset)
  const cells = []
  for (let i = 0; i < 42; i++) {
    const d = new Date(start)
    d.setDate(start.getDate() + i)
    const iso = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
    cells.push({
      iso,
      day: d.getDate(),
      inMonth: d.getMonth() === cursor.value.getMonth(),
      isToday: iso === localDate(today),
      info: days.value[iso] || null,
    })
  }
  return cells
})

function level(n) {
  if (!n) return 0
  if (n >= 8) return 4
  if (n >= 4) return 3
  if (n >= 2) return 2
  return 1
}

async function loadMonth() {
  const seq = ++monthSeq
  const month = monthKey.value
  loading.value = true
  try {
    const list = (await api.calendarMonths(month)) || []
    if (seq !== monthSeq) return
    const map = {}
    for (const d of list) map[d.date] = d
    days.value = map
  } catch (err) {
    if (seq !== monthSeq) return
    notify(formatError(err), 'error')
    days.value = {}
  } finally {
    if (seq === monthSeq) loading.value = false
  }
}

async function loadDay(iso) {
  const seq = ++daySeq
  selected.value = iso
  nodeLoading.value = true
  try {
    const list = (await api.calendarDayNodes(iso)) || []
    if (seq !== daySeq) return
    dayNodes.value = list
  } catch (err) {
    if (seq !== daySeq) return
    notify(formatError(err), 'error')
    dayNodes.value = []
  } finally {
    if (seq === daySeq) nodeLoading.value = false
  }
}

function pick(cell) {
  loadDay(cell.iso)
}

function prevMonth() {
  cursor.value = new Date(cursor.value.getFullYear(), cursor.value.getMonth() - 1, 1)
  loadMonth()
}
function nextMonth() {
  cursor.value = new Date(cursor.value.getFullYear(), cursor.value.getMonth() + 1, 1)
  loadMonth()
}
function goToday() {
  cursor.value = new Date(today.getFullYear(), today.getMonth(), 1)
  loadMonth()
  loadDay(localDate(today))
}

function openNode(n) {
  if (focusNode) focusNode.value = n.id
  if (navigate) navigate('memory')
}

async function refreshTodos() {
  try {
    reminders.value = (await api.todoReminders()) || []
  } catch {
    reminders.value = []
  }
}

const typeLabel = { fact: '事实', event: '事件', person: '人物', concept: '概念', todo: '待办', day: '日程' }

onMounted(() => {
  loadMonth()
  loadDay(selected.value)
  refreshTodos()
})
onBeforeUnmount(() => {
  monthSeq += 1
  daySeq += 1
})
</script>

<template>
  <div class="page">
    <PageHeader title="记忆日历" subtitle="每一天新增了什么、有哪些待办到期、复习了多少张卡片。">
      <div class="row" style="gap:6px">
        <button class="btn sm ghost" @click="prevMonth" aria-label="上个月">‹</button>
        <button class="btn sm" @click="goToday">今天</button>
        <button class="btn sm ghost" @click="nextMonth" aria-label="下个月">›</button>
      </div>
    </PageHeader>

    <div class="calendar-layout">
      <section class="panel cal-panel">
        <div class="panel-head">
          <h3>{{ monthLabel }}</h3>
          <span v-if="loading" class="small muted">加载中…</span>
        </div>
        <div class="cal-weekdays">
          <span v-for="w in weekdays" :key="w">{{ w }}</span>
        </div>
        <div class="cal-grid">
          <button
            v-for="cell in grid"
            :key="cell.iso"
            class="cal-cell"
            :class="{ 'out': !cell.inMonth, 'today': cell.isToday, 'selected': cell.iso === selected }"
            @click="pick(cell)"
          >
            <span class="cal-day">{{ cell.day }}</span>
            <span v-if="cell.info" class="cal-dots" :data-level="level(cell.info.total)">
              <i v-for="i in Math.min(cell.info.total, 4)" :key="i"></i>
            </span>
          </button>
        </div>
        <div class="cal-legend">
          <span class="small muted">记录密度</span>
          <span class="cal-dots" data-level="1"><i></i></span>
          <span class="cal-dots" data-level="2"><i></i><i></i></span>
          <span class="cal-dots" data-level="3"><i></i><i></i><i></i></span>
          <span class="cal-dots" data-level="4"><i></i><i></i><i></i><i></i></span>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head">
          <div>
            <h3>{{ selected }}</h3>
            <p class="panel-sub">当天新增 / 到期的记忆节点</p>
          </div>
          <span class="pill">{{ dayNodes.length }} 条</span>
        </div>
        <div v-if="nodeLoading" class="small muted">加载中…</div>
        <div v-else-if="!dayNodes.length" class="empty" style="padding:36px 12px">
          <span class="empty-icon"><AppIcon name="calendar" :size="20" /></span>
          <div class="small">这一天还没有记录</div>
        </div>
        <div v-else class="col" style="gap:8px">
          <button v-for="n in dayNodes" :key="n.id" class="day-node" @click="openNode(n)">
            <span class="pill tiny">{{ typeLabel[n.type] || n.type }}</span>
            <span class="grow" style="text-align:left;min-width:0">
              <span class="day-node-title">{{ n.title }}</span>
              <span v-if="n.summary" class="small muted day-node-sum">{{ n.summary }}</span>
            </span>
            <span v-if="n.due_at" class="small muted mono">{{ n.due_at }}</span>
          </button>
        </div>
      </section>
    </div>

    <section v-if="reminders.length" class="section panel">
      <div class="panel-head">
        <div><h3>待办提醒</h3><p class="panel-sub">按截止日期排序，逾期标红；来自概览迁入的待办。</p></div>
        <span class="pill">{{ reminders.length }} 项</span>
      </div>
      <table class="table">
        <thead><tr><th>截止</th><th>待办</th><th>重要度</th></tr></thead>
        <tbody>
          <tr v-for="item in reminders" :key="item.id">
            <td class="mono" :style="item.due_at <= selected ? 'color:var(--danger)' : 'color:var(--warn)'">{{ item.due_at }}</td>
            <td>{{ item.title }}</td>
            <td>{{ Number(item.importance).toFixed(2) }}</td>
          </tr>
        </tbody>
      </table>
    </section>
  </div>
</template>

<style scoped>
.calendar-layout {
  display: grid;
  grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
  gap: 18px;
  align-items: start;
}
@media (max-width: 980px) {
  .calendar-layout { grid-template-columns: 1fr; }
}
.cal-weekdays {
  display: grid;
  grid-template-columns: repeat(7, 1fr);
  gap: 6px;
  margin-bottom: 6px;
}
.cal-weekdays span {
  text-align: center;
  font-size: 11px;
  color: var(--muted);
  letter-spacing: 0.06em;
}
.cal-grid {
  display: grid;
  grid-template-columns: repeat(7, 1fr);
  gap: 6px;
}
.cal-cell {
  aspect-ratio: 1 / 0.86;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: color-mix(in srgb, var(--surface) 92%, transparent);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: flex-start;
  gap: 5px;
  padding: 6px 4px;
  cursor: pointer;
  color: var(--text);
}
.cal-cell:hover { border-color: var(--accent-line); }
.cal-cell.out { opacity: 0.38; }
.cal-cell.today { border-color: var(--accent); box-shadow: inset 0 0 0 1px var(--accent); }
.cal-cell.selected { background: color-mix(in srgb, var(--surface) 78%, var(--accent) 14%); border-color: var(--accent); }
.cal-day { font-size: 12.5px; font-weight: 650; }
.cal-dots { display: inline-flex; gap: 3px; align-items: center; }
.cal-dots i { width: 5px; height: 5px; border-radius: 50%; background: var(--accent); opacity: 0.35; }
.cal-dots[data-level="1"] i { opacity: 0.35; }
.cal-dots[data-level="2"] i { opacity: 0.55; }
.cal-dots[data-level="3"] i { opacity: 0.78; }
.cal-dots[data-level="4"] i { opacity: 1; }
.cal-legend { display: flex; align-items: center; gap: 8px; margin-top: 12px; }
.day-node {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 9px 10px;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: transparent;
  color: var(--text);
  cursor: pointer;
}
.day-node:hover { border-color: var(--accent-line); background: var(--surface-2); }
.day-node-title { display: block; font-size: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.day-node-sum { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; margin-top: 2px; }
</style>