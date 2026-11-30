<script setup>
import { inject, onMounted, reactive, ref } from 'vue'
import { api, formatError } from '../api'

const notify = inject('notify')
const stats = ref(null)
const config = ref(null)
const loading = ref(false)
const busy = ref('')
const text = ref('')
const date = ref(new Date().toISOString().slice(0, 10))
const names = ref('')
const keyForm = reactive({ key: '', model: '', base_url: '' })
const keyTouched = reactive({ model: false, base_url: false })
const docs = ref([])
const reminders = ref([])
const logs = ref([])
const settings = reactive({ nightly_enabled: true, nightly_time: '22:00' })

async function refresh() {
  loading.value = true
  try {
    stats.value = await api.stats()
    config.value = await api.config()
    docs.value = (await api.documents()) || []
    reminders.value = (await api.todoReminders()) || []
    const current = await api.settings()
    if (current) Object.assign(settings, current)
    // 表单预填当前配置，避免保存 key 时把模型/网关覆盖成默认值
    if (config.value) {
      if (!keyTouched.model && !keyForm.model) keyForm.model = config.value.model || ''
      if (!keyTouched.base_url && !keyForm.base_url) keyForm.base_url = config.value.base_url || ''
    }
    logs.value = (await api.logs(80)) || []
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    loading.value = false
  }
}

async function openPet() {
  try {
    await api.setMode('pet')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function openDataDir() {
  try {
    await api.openDataDir()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function openLogFile() {
  try {
    await api.openLogFile()
  } catch (err) {
    notify(formatError(err), 'error')
  }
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
    handleNightlyReport(report)
  } finally {
    busy.value = ''
  }
}

async function runNightlyLegacy(offline) {
  busy.value = 'nightly'
  try {
    const report = await api.nightlyLegacy(date.value, offline)
    handleNightlyReport(report)
  } finally {
    busy.value = ''
  }
}

async function handleNightlyReport(report) {
  try {
    const errors = report.errors?.length ? '\n' + report.errors.join('\n') : ''
    const prep = report.preparation ? `，次日卡片 ${report.preparation.total} 张` : ''
    notify(`夜间任务完成：整合 ${report.consolidations?.length || 0} 天、文档 ${report.documents?.length || 0} 个${prep}${errors}`,
      report.errors?.length ? 'error' : 'ok')
    await refresh()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function loadDemo() {
  if (!confirm('载入演示数据会清空当前库的节点与卡片，确定继续？')) return
  busy.value = 'demo'
  try {
    const count = await api.demo()
    notify(`已载入 ${count} 个演示节点，切到桌宠模式即可复习`, 'ok')
    await refresh()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function saveKey() {
  if (!keyForm.key.trim() && !config.value?.has_key) { notify('请填写 API key', 'error'); return }
  busy.value = 'key'
  try {
    await api.saveKey({ key: keyForm.key.trim(), model: keyForm.model.trim(), base_url: keyForm.base_url.trim() })
    keyForm.key = ''
    notify('配置已保存', 'ok')
    await refresh()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function testLLM() {
  busy.value = 'test'
  try {
    const r = await api.testLLM()
    notify(`连接正常：${r.model}（${r.elapsed_ms} ms）`, 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function removeDoc(doc) {
  if (!confirm(`删除文档「${doc.title}」及其 part 节点？`)) return
  try {
    await api.deleteDocument(doc.id)
    notify('已删除', 'ok')
    await refresh()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function saveSchedule() {
  busy.value = 'schedule'
  try {
    await api.saveSettings({ ...settings })
    notify(settings.nightly_enabled ? `已开启每日 ${settings.nightly_time} 自动整合` : '已关闭自动整合', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

onMounted(refresh)
</script>

<template>
  <div>
    <div class="page-title">
      <h1>概览</h1>
      <span class="sub">{{ stats?.db_path }}</span>
      <span v-if="loading" class="spin"></span>
    </div>

    <div v-if="stats?.init_error" class="toast error" style="position:static;margin-bottom:12px;max-width:none">
      数据库初始化失败：{{ stats.init_error }}
    </div>

    <div class="grid cols-4">
      <div class="card"><h3>活跃记忆</h3><div class="big">{{ stats?.active ?? '—' }}</div></div>
      <div class="card"><h3>今日到期</h3><div class="big accent">{{ stats?.due ?? '—' }}</div></div>
      <div class="card"><h3>待整合片段</h3><div class="big warn">{{ stats?.pending_segments ?? '—' }}</div></div>
      <div class="card"><h3>今日卡片</h3><div class="big ok">{{ stats?.cards_today ?? '—' }}</div></div>
    </div>

    <div class="grid cols-2 section">
      <div class="card">
        <h3>手动记一条</h3>
        <div class="col">
          <textarea v-model="text" placeholder="粘贴今天学到/发生的内容，本地脱敏后交给云端整合…"></textarea>
          <div class="row">
            <div class="field grow"><label>归入日期</label><input v-model="date" type="date" /></div>
            <div class="field grow"><label>需脱敏姓名（逗号分隔）</label><input v-model="names" placeholder="张三, 李四" /></div>
          </div>
          <div class="row between">
            <span class="small muted">提交后立即整合；未配置 key 时只入库</span>
            <button class="primary" :disabled="busy === 'ingest' || !text.trim()" @click="ingest">
              {{ busy === 'ingest' ? '整合中…' : '脱敏并整合' }}
            </button>
          </div>
        </div>
      </div>

      <div class="card">
        <h3>夜间任务</h3>
        <p class="small muted" style="margin-top:0">处理待处理文档、整合未处理片段，并预生成次日卡片。</p>
        <div class="row wrap">
          <button class="primary" :disabled="!!busy" @click="runNightly(false)">{{ busy === 'nightly' ? '运行中…' : '运行 nightly' }}</button>
          <button :disabled="!!busy" @click="runNightly(true)">离线出题</button>
          <button :disabled="!!busy" @click="runNightlyLegacy(false)">旧整合</button>
          <button :disabled="!!busy" @click="loadDemo">载入演示数据</button>
          <button class="ghost" @click="openPet">桌宠复习</button>
        </div>
        <div class="row small muted" style="margin-top:10px">
          <span>LLM：{{ stats?.has_llm ? stats?.model : '未配置' }}</span>
          <span>待处理文档：{{ stats?.pending_documents ?? 0 }}</span>
          <span>明日卡片：{{ stats?.cards_tomorrow ?? 0 }}</span>
        </div>
        <div class="row wrap" style="margin-top:12px;border-top:1px solid var(--line);padding-top:10px">
          <label class="row small" style="gap:6px">
            <input v-model="settings.nightly_enabled" type="checkbox" style="width:auto" /> 每天自动运行
          </label>
          <input v-model="settings.nightly_time" type="time" style="width:120px" />
          <button :disabled="busy === 'schedule'" @click="saveSchedule">保存定时</button>
        </div>
      </div>
    </div>

    <div class="section">
      <div class="card">
        <h3>API Key</h3>
        <div class="row wrap">
          <div class="field grow"><label>DeepSeek Key</label><input v-model="keyForm.key" type="password" :placeholder="config?.has_key ? '已配置，留空则不修改' : 'sk-…'" /></div>
          <div class="field grow"><label>模型</label><input v-model="keyForm.model" :placeholder="config?.model || 'deepseek-chat'" @input="keyTouched.model = true" /></div>
          <div class="field grow"><label>Base URL</label><input v-model="keyForm.base_url" :placeholder="config?.base_url || 'https://api.deepseek.com/anthropic'" @input="keyTouched.base_url = true" /></div>
          <button class="primary" :disabled="busy === 'key'" @click="saveKey">保存</button>
          <button :disabled="!!busy || !config?.has_key" @click="testLLM">{{ busy === 'test' ? '测试中…' : '测试连接' }}</button>
        </div>
        <p class="small muted">
          当前：{{ config?.model || '未配置模型' }}<span v-if="config?.base_url"> @ {{ config.base_url }}</span>；
          Key 只写入本机 .env，留空保存不会改动已保存的值。
        </p>
      </div>
    </div>

    <div v-if="reminders.length" class="section">
      <div class="card">
        <h3>待办提醒</h3>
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
      </div>
    </div>

    <div class="section">
      <div class="card">
        <div class="row between">
          <h3 style="margin:0">运行日志</h3>
          <div class="row">
            <button class="ghost" @click="refresh">刷新概览</button>
            <button class="ghost" @click="openDataDir">数据目录</button>
            <button class="ghost" @click="openLogFile">打开日志</button>
          </div>
        </div>
        <pre v-if="logs.length" class="mono" style="max-height:220px;overflow:auto;white-space:pre-wrap;margin:8px 0 0;font-size:12px">{{ logs.join('\n') }}</pre>
        <p v-else class="small muted" style="margin:8px 0 0">暂无日志。</p>
      </div>
    </div>

    <div class="section">
      <div class="card">
        <h3>已导入文档</h3>
        <div v-if="!docs?.length" class="small muted">还没有导入文档。</div>
        <table v-else class="table">
          <thead><tr><th>标题</th><th>日期</th><th>字符</th><th>parts</th><th>状态</th><th></th></tr></thead>
          <tbody>
            <tr v-for="doc in docs" :key="doc.id">
              <td>{{ doc.title }}</td>
              <td class="mono">{{ doc.date }}</td>
              <td>{{ doc.chars }}</td>
              <td>{{ doc.part_count }}</td>
              <td>
                <span class="pill" :class="doc.status === 'processed' ? 'ok' : 'warn'">{{ doc.status }}</span>
                <div v-if="doc.last_error" class="small" style="color:var(--danger)">{{ doc.last_error }}</div>
              </td>
              <td><button class="ghost danger" @click="removeDoc(doc)">删除</button></td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>