<script setup>
import { computed, inject, onBeforeUnmount, onMounted, ref } from 'vue'
import { api, formatError } from '../api'
import { localDate } from '../date'
import { getStored, setStored } from '../storage'
import AppIcon from '../components/AppIcon.vue'

const notify = inject('notify')
const navigate = inject('navigate')
const settingsSection = inject('settingsSection', null)
const setMode = inject('setMode')
const focusNode = inject('focusNode', null)

const stats = ref(null)
const config = ref(null)
const settings = ref({ nightly_enabled: true, nightly_time: '22:00' })
const reminders = ref([])
const recent = ref([])
const loading = ref(false)
const busy = ref('')
const text = ref('')
const date = ref(localDate())
const names = ref('')
const setupDismissed = ref(getStored('amc.setup.dismissed') === '1')

const now = ref(new Date())
let clockTimer = null
const greeting = computed(() => {
  const h = now.value.getHours()
  if (h < 5) return '夜深了'
  if (h < 11) return '早上好'
  if (h < 14) return '中午好'
  if (h < 18) return '下午好'
  return '晚上好'
})
const dateLabel = computed(() => now.value.toLocaleDateString('zh-CN', {
  month: 'long', day: 'numeric', weekday: 'long',
}))
const hasLLM = computed(() => !!(config.value?.has_key || stats.value?.has_llm))
const showSetup = computed(() => !setupDismissed.value && (!hasLLM.value || (stats.value?.active || 0) === 0))
const typeLabel = { fact: '事实', event: '事件', person: '人物', concept: '概念', todo: '待办', day: '日程' }

async function refresh() {
  loading.value = true
  try {
    const [st, cfg, s, rem, latest] = await Promise.all([
      api.stats(), api.config(), api.settings(), api.todoReminders(), api.recentNodes(6),
    ])
    stats.value = st
    config.value = cfg
    if (s) settings.value = s
    reminders.value = rem || []
    recent.value = latest || []
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    loading.value = false
  }
}

async function openPet() {
  try { await setMode('pet') } catch (err) { notify(formatError(err), 'error') }
}

async function ingest() {
  if (!text.value.trim()) return
  busy.value = 'ingest'
  try {
    const result = await api.ingest(text.value, date.value, names.value ? names.value.split(/[,，\s]+/).filter(Boolean) : [])
    if (result.report) {
      notify(`已整合：新建 ${result.report.created}、合并 ${result.report.merged}、连线 ${result.report.linked}`, 'ok')
    } else {
      notify(result.warning || '已入库', result.warning ? 'error' : 'ok')
    }
    text.value = ''
    await refresh()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function runNightly(offline) {
  busy.value = 'nightly'
  try {
    const report = await api.nightly(date.value, offline)
    const errors = report.errors?.length ? '\n' + report.errors.join('\n') : ''
    const prep = report.preparation ? `，次日卡片 ${report.preparation.total} 张` : ''
    notify(`夜间任务完成：整合 ${report.consolidations?.length || 0} 天、文档 ${report.documents?.length || 0} 个${prep}${errors}`,
      report.errors?.length ? 'error' : 'ok')
    await refresh()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

function gotoSettings(section) {
  if (settingsSection) settingsSection.value = section
  navigate('settings')
}

function openNode(id) {
  if (focusNode) focusNode.value = id
  navigate('memory')
}

function dismissSetup() {
  setupDismissed.value = true
  setStored('amc.setup.dismissed', '1')
}

onMounted(() => {
  refresh()
  clockTimer = setInterval(() => { now.value = new Date() }, 60 * 1000)
})
onBeforeUnmount(() => { if (clockTimer) clearInterval(clockTimer) })
</script>

<template>
  <div class="page">
    <section class="hero">
      <div>
        <h1>{{ greeting }}，<span>今天也记一点</span></h1>
        <p>{{ dateLabel }} · 把值得记住的事交给记忆伙伴，晚上整理，明天复习。</p>
      </div>
      <div class="hero-side">
        <span class="pill" :class="hasLLM ? 'ok' : 'warn'">
          <span class="badge-dot" :class="{ on: hasLLM }"></span>
          {{ hasLLM ? '云端已配置' : '未配置 API Key' }}
        </span>
        <span class="pill">
          <AppIcon name="clock" :size="12" />
          {{ settings.nightly_enabled ? `每天 ${settings.nightly_time} 整合` : '自动整合已关闭' }}
        </span>
        <span v-if="loading" class="spin"></span>
      </div>
    </section>

    <div v-if="stats?.init_error" class="banner danger">数据库初始化失败：{{ stats.init_error }}</div>

    <section v-if="showSetup" class="banner accent setup-banner">
      <span class="banner-icon"><AppIcon name="spark" :size="18" /></span>
      <div class="grow">
        <b>{{ hasLLM ? '先记下第一条记忆' : '连接云端模型后就可以开始' }}</b>
        <div class="small muted">{{ hasLLM ? '在下方输入今天学到或发生的事，提交后会本地脱敏并整合。' : '去设置页填写 API Key；没有 Key 时仍然可以本地记录。' }}</div>
      </div>
      <button v-if="!hasLLM" class="btn primary sm" @click="gotoSettings('api')">去设置</button>
      <button class="btn ghost sm" @click="dismissSetup">收起</button>
    </section>

    <section class="stat-grid">
      <div class="stat">
        <span class="stat-icon"><AppIcon name="library" :size="20" /></span>
        <div><div class="stat-value">{{ stats?.active ?? '—' }}</div><div class="stat-label">活跃记忆</div></div>
      </div>
      <div class="stat">
        <span class="stat-icon gold"><AppIcon name="spark" :size="20" /></span>
        <div><div class="stat-value">{{ stats?.due ?? '—' }}</div><div class="stat-label">今日到期</div></div>
      </div>
      <div class="stat">
        <span class="stat-icon warn"><AppIcon name="file" :size="20" /></span>
        <div><div class="stat-value">{{ stats?.pending_segments ?? '—' }}</div><div class="stat-label">待整合片段</div></div>
      </div>
      <div class="stat">
        <span class="stat-icon ok"><AppIcon name="cards" :size="20" /></span>
        <div><div class="stat-value">{{ stats?.cards_today ?? '—' }}</div><div class="stat-label">今日卡片</div></div>
      </div>
    </section>

    <section class="dash-grid">
      <div class="panel capture-box">
        <div class="panel-head">
          <div>
            <h3>快速记录</h3>
            <p class="panel-sub">粘贴今天学到或发生的内容，本地脱敏后再交给云端整合。</p>
          </div>
          <span class="pill accent"><AppIcon name="pen" :size="12" /> 本地脱敏</span>
        </div>
        <textarea
          v-model="text"
          placeholder="例如：今天高数课学了洛必达法则，适用 0/0 型极限，分子分母分别求导…"
        ></textarea>
        <div class="capture-meta">
          <div class="field"><label>归入日期</label><input v-model="date" type="date" /></div>
          <div class="field"><label>需脱敏姓名（逗号分隔）</label><input v-model="names" placeholder="张三, 李四" /></div>
        </div>
        <div class="row between" style="margin-top:14px">
          <span class="small muted">提交后立即整合；未配置 Key 时只入库。</span>
          <button class="btn primary" :disabled="busy === 'ingest' || !text.trim()" @click="ingest">
            <AppIcon name="spark" :size="15" />
            {{ busy === 'ingest' ? '整合中…' : '脱敏并整合' }}
          </button>
        </div>
      </div>

      <div class="dash-side">
        <div class="review-card">
          <span class="pill gold">今日复习</span>
          <div class="review-count"><b>{{ stats?.due ?? 0 }}</b><span>条到期记忆</span></div>
          <p class="small muted">先回忆，再揭晓答案；记得 / 模糊 / 不记得会决定下次出现时间。</p>
          <div class="review-actions">
            <button class="btn primary" @click="openPet"><AppIcon name="play" :size="14" /> 开始复习</button>
            <button class="btn ghost" @click="navigate('memory')">看记忆库</button>
          </div>
        </div>

        <div class="panel">
          <div class="panel-head">
            <div>
              <h3>夜间整合</h3>
              <p class="panel-sub">处理文档、整合未处理片段，并预生成明日卡片。</p>
            </div>
            <span class="pill" :class="settings.nightly_enabled ? 'ok' : ''">{{ settings.nightly_enabled ? '定时开' : '定时关' }}</span>
          </div>
          <div class="action-list">
            <div class="action-row">
              <div class="action-copy">
                <div class="action-title">立即运行</div>
                <div class="action-desc">完整的夜间任务</div>
              </div>
              <button class="btn primary sm" :disabled="!!busy" @click="runNightly(false)">
                {{ busy === 'nightly' ? '运行中…' : '运行' }}
              </button>
            </div>
            <div class="action-row">
              <div class="action-copy">
                <div class="action-title">离线出题</div>
                <div class="action-desc">只用本地模板，不调用云端</div>
              </div>
              <button class="btn sm" :disabled="!!busy" @click="runNightly(true)">离线</button>
            </div>
          </div>
          <div class="row small muted wrap" style="margin-top:12px;gap:12px">
            <span>待处理文档 {{ stats?.pending_documents ?? 0 }}</span>
            <span>明日卡片 {{ stats?.cards_tomorrow ?? 0 }}</span>
            <button class="btn ghost sm" style="margin-left:auto" @click="gotoSettings('automation')">定时设置</button>
          </div>
        </div>
      </div>
    </section>

    <section v-if="recent.length" class="section panel flat">
      <div class="panel-head">
        <div><h3>最近记忆</h3><p class="panel-sub">点一条直接进入记忆库查看与编辑。</p></div>
        <button class="btn ghost sm" @click="navigate('memory')">全部记忆 <AppIcon name="arrow" :size="13" /></button>
      </div>
      <div class="recent-list">
        <button v-for="n in recent" :key="n.id" class="recent-item" @click="openNode(n.id)">
          <span class="recent-type">{{ typeLabel[n.type] || n.type }}</span>
          <span class="recent-title">{{ n.title }}</span>
          <span class="recent-sum small muted">{{ n.summary || '（暂无摘要）' }}</span>
          <span class="recent-meta mono">#{{ n.id }}</span>
        </button>
      </div>
    </section>

    <section v-if="reminders.length" class="section panel">
      <div class="panel-head">
        <div><h3>待办提醒</h3><p class="panel-sub">按截止日期排序，逾期标红。</p></div>
      </div>
      <table class="table">
        <thead><tr><th>截止</th><th>待办</th><th>重要度</th></tr></thead>
        <tbody>
          <tr v-for="item in reminders" :key="item.id">
            <td class="mono" :style="item.due_at <= date ? 'color:var(--danger)' : 'color:var(--warn)'">{{ item.due_at }}</td>
            <td>{{ item.title }}</td>
            <td>{{ Number(item.importance).toFixed(2) }}</td>
          </tr>
        </tbody>
      </table>
    </section>
  </div>
</template>