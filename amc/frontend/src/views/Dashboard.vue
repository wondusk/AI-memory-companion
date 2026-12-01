<script setup>
import { computed, inject, nextTick, onMounted, reactive, ref } from 'vue'
import { api, formatError } from '../api'
import AppIcon from '../components/AppIcon.vue'

const notify = inject('notify')
const navigate = inject('navigate')
const setMode = inject('setMode')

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
const usage = ref(null)
const autostart = ref(false)
const keyStorage = ref(null)
const settings = reactive({ nightly_enabled: true, nightly_time: '22:00', todo_notify: true, update_check: true, semantic_search: true })
const appVer = ref('')
const installed = ref(false)
const updateInfo = ref(null)
const updateText = ref('')
const updating = ref(false)
const embedStatus = ref(null)
const embedBusy = ref(false)
const embedText = ref('')
const embedReady = computed(() => !!(embedStatus.value?.runtime_ready && embedStatus.value?.model_ready))
const settingsOpen = ref(false)
const keyInput = ref(null)
const captureInput = ref(null)
const captureBox = ref(null)
const setupDismissed = ref(localStorage.getItem('amc.setup.dismissed') === '1')

const now = new Date()
const greeting = computed(() => {
  const h = now.getHours()
  if (h < 5) return '夜深了'
  if (h < 11) return '早上好'
  if (h < 14) return '中午好'
  if (h < 18) return '下午好'
  return '晚上好'
})
const dateLabel = computed(() => now.toLocaleDateString('zh-CN', {
  month: 'long', day: 'numeric', weekday: 'long',
}))

const hasLLM = computed(() => !!(config.value?.has_key || stats.value?.has_llm))
const steps = computed(() => {
  const s = stats.value || {}
  return [
    { key: 'key', title: '配置 API Key', desc: '接入夜间整合与出题', done: hasLLM.value },
    { key: 'first', title: '记下第一条记忆', desc: '粘贴内容，本地脱敏后入库', done: (s.active || 0) > 0 },
    { key: 'nightly', title: '运行一次夜间整合', desc: '把当天片段整理成卡片', done: (s.cards_tomorrow || 0) > 0 },
    { key: 'review', title: '开始今日复习', desc: '按遗忘曲线回答问题', done: (s.cards_today || 0) > 0 },
  ]
})
const setupDone = computed(() => steps.value.filter(s => s.done).length)
const setupComplete = computed(() => setupDone.value === steps.value.length)
const setupPercent = computed(() => Math.round((setupDone.value / steps.value.length) * 100))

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
    usage.value = await api.usage().catch(() => null)
    keyStorage.value = await api.keyStorage().catch(() => null)
    const boot = await api.autostart().catch(() => null)
    if (boot) autostart.value = !!boot.enabled
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    loading.value = false
  }
}

async function openPet() {
  try {
    await setMode('pet')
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

async function focusKey() {
  settingsOpen.value = true
  await nextTick()
  keyInput.value?.focus()
}

async function focusCapture() {
  captureBox.value?.scrollIntoView({ behavior: 'smooth', block: 'center' })
  await nextTick()
  captureInput.value?.focus()
}

function handleStep(step) {
  if (step.key === 'key') return focusKey()
  if (step.key === 'first') return focusCapture()
  if (step.key === 'nightly') return runNightly(false)
  if (step.key === 'review') return openPet()
}

function dismissSetup() {
  setupDismissed.value = true
  localStorage.setItem('amc.setup.dismissed', '1')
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
    await handleNightlyReport(report)
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function runNightlyLegacy(offline) {
  busy.value = 'nightly'
  try {
    const report = await api.nightlyLegacy(date.value, offline)
    await handleNightlyReport(report)
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function handleNightlyReport(report) {
  const errors = report.errors?.length ? '\n' + report.errors.join('\n') : ''
  const prep = report.preparation ? `，次日卡片 ${report.preparation.total} 张` : ''
  notify(`夜间任务完成：整合 ${report.consolidations?.length || 0} 天、文档 ${report.documents?.length || 0} 个${prep}${errors}`,
    report.errors?.length ? 'error' : 'ok')
  await refresh()
}

async function doBackup() {
  busy.value = 'backup'
  try {
    const path = await api.createBackup()
    notify(`备份完成：${path}`, 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function doExportMarkdown() {
  busy.value = 'export'
  try {
    const path = await api.exportAllMarkdown()
    if (path) notify(`已导出：${path}`, 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function toggleAutostart(on) {
  try {
    const r = await api.setAutostart(!!on)
    autostart.value = !!(r && r.enabled)
    notify(autostart.value ? '已开启开机自启' : '已关闭开机自启', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function protectKey() {
  try {
    keyStorage.value = await api.protectKey()
    notify('已用 Windows DPAPI 加密保存 key', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function removeEncryptedKey() {
  try {
    keyStorage.value = await api.removeEncryptedKey()
    notify('已删除加密文件（.env 里的 key 不受影响）', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function loadDemo() {
  if (!confirm('载入演示数据会清空当前库的节点与卡片，确定继续？')) return
  busy.value = 'demo'
  try {
    const count = await api.demo()
    notify(`已载入 ${count} 个演示节点，可以开始复习了`, 'ok')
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

async function archiveDoc(doc) {
  try {
    await api.archiveDocument(doc.id, !doc.archived)
    notify(doc.archived ? '已恢复文档' : '已归档，夜间不再重试', 'ok')
    await refresh()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function savePrefs() {
  try {
    await api.saveSettings({ ...settings })
    notify('设置已保存', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
    try {
      const current = await api.settings()
      if (current) Object.assign(settings, current)
    } catch (_) {}
  }
}

async function quitApp() {
  if (!confirm('退出后屏幕采集、录音和定时整合都会停止。确定退出？')) return
  try {
    await api.quit()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function loadAppInfo() {
  try {
    appVer.value = await api.appVersion()
    installed.value = await api.isInstalled()
  } catch (_) {
    // 旧绑定或浏览器预览时忽略
  }
  await loadEmbedStatus()
}

async function loadEmbedStatus() {
  try {
    embedStatus.value = await api.embedStatus()
  } catch (_) {}
}

async function installEmbedAssets() {
  embedBusy.value = true
  embedText.value = '正在下载运行时与模型…'
  try {
    embedStatus.value = await api.installEmbedAssets()
    embedText.value = '已就绪，后台会自动生成向量'
    notify('语义检索已就绪', 'ok')
  } catch (err) {
    embedText.value = formatError(err)
    notify(embedText.value, 'error')
  } finally {
    embedBusy.value = false
  }
}

async function backfillEmbeddings() {
  embedBusy.value = true
  try {
    const count = await api.backfillEmbeddings(32)
    embedText.value = count > 0 ? `已生成 ${count} 条向量` : '没有待处理的记忆'
    await loadEmbedStatus()
  } catch (err) {
    embedText.value = formatError(err)
  } finally {
    embedBusy.value = false
  }
}

async function checkUpdate() {
  updateText.value = ''
  updateInfo.value = null
  try {
    const release = await api.checkUpdate()
    updateInfo.value = release || null
    updateText.value = release ? `发现新版本 ${release.version}` : '已经是最新版本'
  } catch (err) {
    updateText.value = formatError(err)
  }
}

async function installUpdate() {
  if (!confirm('下载并安装新版本？程序会自动退出，安装完成后重新启动。')) return
  updating.value = true
  updateText.value = '正在下载安装包…'
  try {
    const releaseVersion = await api.downloadAndInstallUpdate()
    updateText.value = `安装包已就绪（${releaseVersion}），正在退出…`
    setTimeout(() => { api.quit() }, 600)
  } catch (err) {
    updateText.value = formatError(err)
    updating.value = false
  }
}

async function openReleases() {
  try {
    await api.openReleases()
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

onMounted(() => {
  refresh()
  loadAppInfo()
})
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
          {{ hasLLM ? '云端已连接' : '未配置 API Key' }}
        </span>
        <span class="pill">
          <AppIcon name="clock" :size="12" />
          {{ settings.nightly_enabled ? `每天 ${settings.nightly_time} 自动整合` : '自动整合已关闭' }}
        </span>
        <span v-if="loading" class="spin"></span>
      </div>
    </section>

    <div v-if="stats?.init_error" class="toast error" style="position:static;margin-bottom:14px;max-width:none">
      数据库初始化失败：{{ stats.init_error }}
    </div>

    <section v-if="!setupDismissed && !setupComplete" class="setup-card">
      <div class="setup-head">
        <div>
          <h2>开始使用</h2>
          <p>完成这几步，记忆伙伴就能开始工作。</p>
        </div>
        <div class="setup-progress-wrap">
          <div class="setup-progress-label"><span>进度</span><span>{{ setupDone }} / {{ steps.length }}</span></div>
          <div class="setup-progress"><span :style="{ width: setupPercent + '%' }"></span></div>
        </div>
      </div>
      <div class="setup-grid">
        <button
          v-for="(step, i) in steps"
          :key="step.key"
          class="setup-step"
          :class="{ done: step.done }"
          @click="handleStep(step)"
        >
          <span class="step-num">
            <AppIcon v-if="step.done" name="check" :size="12" />
            <template v-else>{{ i + 1 }}</template>
          </span>
          <span>
            <span class="step-title">{{ step.title }}</span>
            <span class="step-desc">{{ step.desc }}</span>
          </span>
        </button>
      </div>
    </section>

    <section v-else-if="!setupDismissed && setupComplete" class="setup-done">
      <AppIcon name="check" :size="18" />
      <span class="grow">全部就绪。今天可以记录新内容，或直接开始复习。</span>
      <button class="btn primary sm" @click="openPet">开始复习</button>
      <button class="btn ghost sm" title="不再显示" @click="dismissSetup">收起</button>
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
      <div ref="captureBox" class="panel capture-box">
        <div class="panel-head">
          <div>
            <h3>快速记录</h3>
            <p class="panel-sub">粘贴今天学到或发生的内容，本地脱敏后再交给云端整合。</p>
          </div>
          <span class="pill accent"><AppIcon name="pen" :size="12" /> 本地脱敏</span>
        </div>
        <textarea
          ref="captureInput"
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
            <div class="action-row">
              <div class="action-copy">
                <div class="action-title">旧版整合</div>
                <div class="action-desc">两步整合路径，兼容旧数据</div>
              </div>
              <button class="btn ghost sm" :disabled="!!busy" @click="runNightlyLegacy(false)">旧整合</button>
            </div>
          </div>
          <div class="schedule-row">
            <label class="row small" style="gap:6px">
              <input v-model="settings.nightly_enabled" type="checkbox" /> 每天自动运行
            </label>
            <input v-model="settings.nightly_time" type="time" />
            <button class="btn sm" :disabled="busy === 'schedule'" @click="saveSchedule">保存定时</button>
          </div>
          <div class="row small muted wrap" style="margin-top:10px;gap:12px">
            <span>待处理文档 {{ stats?.pending_documents ?? 0 }}</span>
            <span>明日卡片 {{ stats?.cards_tomorrow ?? 0 }}</span>
            <span>LLM {{ stats?.has_llm ? stats?.model : '未配置' }}</span>
          </div>
        </div>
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

    <section class="section">
      <div class="panel accordion" :class="{ open: settingsOpen }">
        <button class="accordion-head" :aria-expanded="settingsOpen" @click="settingsOpen = !settingsOpen">
          <span class="acc-icon"><AppIcon name="settings" :size="17" /></span>
          <span>
            <span class="acc-title">设置与数据</span>
            <span class="acc-desc">API Key、定时任务、语义检索、演示数据、日志与已导入文档</span>
          </span>
          <span class="acc-arrow"><AppIcon name="chevron" :size="16" /></span>
        </button>
        <div v-if="settingsOpen" class="accordion-body">
          <div class="settings-grid">
            <div class="subpanel">
              <div class="panel-head" style="margin-bottom:10px">
                <h3>API Key</h3>
                <span class="pill" :class="hasLLM ? 'ok' : 'warn'">{{ hasLLM ? '已配置' : '未配置' }}</span>
              </div>
              <div class="col">
                <div class="field">
                  <label>DeepSeek Key</label>
                  <input ref="keyInput" v-model="keyForm.key" type="password" :placeholder="config?.has_key ? '已配置，留空则不修改' : 'sk-…'" />
                </div>
                <div class="field">
                  <label>模型</label>
                  <input v-model="keyForm.model" :placeholder="config?.model || 'deepseek-chat'" @input="keyTouched.model = true" />
                </div>
                <div class="field">
                  <label>Base URL</label>
                  <input v-model="keyForm.base_url" :placeholder="config?.base_url || 'https://api.deepseek.com/anthropic'" @input="keyTouched.base_url = true" />
                </div>
                <div class="row wrap">
                  <button class="btn primary" :disabled="busy === 'key'" @click="saveKey">保存</button>
                  <button class="btn" :disabled="!!busy || !config?.has_key" @click="testLLM">
                    {{ busy === 'test' ? '测试中…' : '测试连接' }}
                  </button>
                </div>
                <p class="small muted">当前：{{ config?.model || '未配置模型' }}<span v-if="config?.base_url"> @ {{ config.base_url }}</span>；Key 只写入本机 .env。</p>
                <p v-if="usage" class="small muted">本次运行已用：{{ usage.calls }} 次调用 / 输入 {{ usage.input_tokens }} + 输出 {{ usage.output_tokens }} = {{ usage.total_tokens }} tokens</p>
                  <div class="row wrap small">
                    <span class="pill" :class="keyStorage?.encrypted ? 'ok' : 'warn'">
                      {{ keyStorage?.encrypted ? 'DPAPI 加密存储' : (keyStorage?.env_has_token ? '.env 明文' : '未保存') }}
                    </span>
                    <button v-if="!keyStorage?.encrypted && keyStorage?.env_has_token" class="btn sm" @click="protectKey">把 Key 加密存储</button>
                    <button v-if="keyStorage?.encrypted" class="btn sm ghost" @click="removeEncryptedKey">移除加密</button>
                  </div>
              </div>
            </div>

            <div class="subpanel">
              <div class="panel-head" style="margin-bottom:10px">
                <h3>数据与工具</h3>
              </div>
              <div class="col">
                <div class="row wrap">
                  <button class="btn sm" @click="refresh"><AppIcon name="refresh" :size="13" /> 刷新</button>
                  <button class="btn sm" @click="openDataDir"><AppIcon name="folder" :size="13" /> 数据目录</button>
                  <button class="btn sm" @click="openLogFile"><AppIcon name="file" :size="13" /> 打开日志</button>
                  <button class="btn sm" :disabled="!!busy" @click="doBackup">
                    {{ busy === 'backup' ? '备份中…' : '备份数据' }}
                  </button>
                  <button class="btn sm" :disabled="!!busy" @click="doExportMarkdown">
                    {{ busy === 'export' ? '导出中…' : '导出 Markdown' }}
                  </button>
                </div>
                <div class="row between" style="margin-top:8px">
                  <div>
                    <div class="small" style="font-weight:700">开机自启</div>
                    <div class="small muted">登录 Windows 后自动启动（写 HKCU，不需要管理员）</div>
                  </div>
                  <input type="checkbox" style="width:auto" :checked="autostart" @change="toggleAutostart($event.target.checked)" />
                </div>
                <div class="divider"></div>
                <div class="small">
                  <div style="font-weight:700;margin-bottom:4px">隐私与外部连接</div>
                  <div class="muted">
                    云端只接收脱敏文本。当前接口：{{ config?.base_url || 'https://api.deepseek.com/anthropic' }}
                    （模型 {{ config?.model || '未配置' }}）。
                  </div>
                  <ul class="small muted" style="margin:6px 0 0 18px;padding:0">
                    <li>语音模型下载：alphacephei.com（内嵌版缺失时才需要）</li>
                    <li>OCR 引擎下载：github.com 或加速镜像（只在你点「下载并部署」时）</li>
                    <li>WebView2：go.microsoft.com（系统没有时）</li>
                    <li>本机数据：data/memory.db、.env、data/backups/</li>
                  </ul>
                </div>
                <div class="divider"></div>
                <div class="row between">
                  <div>
                    <div class="small" style="font-weight:700">演示数据</div>
                    <div class="small muted">会清空当前库，载入 3 条示例记忆</div>
                  </div>
                  <button class="btn danger sm" :disabled="!!busy" @click="loadDemo">
                    {{ busy === 'demo' ? '载入中…' : '载入' }}
                  </button>
                </div>
                <div class="divider"></div>
                <div class="col" style="gap:8px">
                  <div class="small" style="font-weight:700">常驻与提醒</div>
                  <label class="row small" style="gap:6px">
                    <input v-model="settings.todo_notify" type="checkbox" @change="savePrefs" /> 待办到期时发送系统通知
                  </label>
                  <p class="small muted" style="margin:0">关闭窗口只会隐藏到托盘，后台采集与定时整合继续运行。</p>
                  <div class="row wrap">
                    <button class="btn ghost sm" @click="quitApp">退出应用</button>
                  </div>
                </div>
                <div class="divider"></div>
                <div class="col" style="gap:8px">
                  <div class="small" style="font-weight:700">语义检索</div>
                  <div class="row small wrap" style="gap:8px;align-items:center">
                    <span class="pill" :class="embedStatus?.running ? 'ok' : (embedReady ? '' : 'warn')">
                      {{ embedStatus?.running ? '运行中' : (embedReady ? '已就绪' : '未安装') }}
                    </span>
                    <span class="muted">已生成 {{ embedStatus?.embedded ?? 0 }} 条 / 待生成 {{ embedStatus?.pending ?? 0 }} 条</span>
                  </div>
                  <p class="small muted" style="margin:0">本地向量模型（约 26 MB）按意思找回记忆；未安装时自动使用关键词检索。</p>
                  <div class="row wrap">
                    <button v-if="!(embedStatus?.runtime_ready && embedStatus?.model_ready)" class="btn primary sm" :disabled="embedBusy" @click="installEmbedAssets">
                      {{ embedBusy ? '下载中…' : '下载并启用' }}
                    </button>
                    <button v-else class="btn sm" :disabled="embedBusy || !embedStatus?.pending" @click="backfillEmbeddings">
                      {{ embedBusy ? '处理中…' : `立即回填（${embedStatus?.pending || 0}）` }}
                    </button>
                  </div>
                  <p v-if="embedText" class="small" style="margin:0">{{ embedText }}</p>
                  <label class="row small" style="gap:6px">
                    <input v-model="settings.semantic_search" type="checkbox" @change="savePrefs" /> 启用语义检索
                  </label>
                </div>
                <div class="divider"></div>
                <div class="col" style="gap:8px">
                  <div class="small" style="font-weight:700">关于与更新</div>
                  <div class="small muted">当前版本 {{ appVer || '—' }} · {{ installed ? '安装版' : '便携版' }}</div>
                  <div class="row wrap">
                    <button class="btn sm" :disabled="updating" @click="checkUpdate">检查更新</button>
                    <button v-if="updateInfo && installed" class="btn primary sm" :disabled="updating" @click="installUpdate">
                      {{ updating ? '处理中…' : `下载并安装 ${updateInfo.version}` }}
                    </button>
                    <button v-if="updateInfo && !installed" class="btn sm" @click="openReleases">打开下载页</button>
                  </div>
                  <p v-if="updateText" class="small" style="margin:0">{{ updateText }}</p>
                  <label class="row small" style="gap:6px">
                    <input v-model="settings.update_check" type="checkbox" @change="savePrefs" /> 每天自动检查更新
                  </label>
                </div>
              </div>
            </div>
          </div>

          <div class="settings-sub">
            <div class="panel-head">
              <div><h3>已导入文档</h3><p class="panel-sub">按脱敏文本去重；失败文档会在夜间任务重试。</p></div>
            </div>
            <div v-if="!docs?.length" class="small muted">还没有导入文档。去「采集 → 文档导入」添加。</div>
            <table v-else class="table">
              <thead><tr><th>标题</th><th>日期</th><th>字符</th><th>parts</th><th>状态</th><th></th></tr></thead>
              <tbody>
                <tr v-for="doc in docs" :key="doc.id">
                  <td>{{ doc.title }}</td>
                  <td class="mono">{{ doc.date }}</td>
                  <td>{{ doc.chars }}</td>
                  <td>{{ doc.part_count }}</td>
                  <td>
                    <span v-if="doc.archived" class="pill">已归档</span>
                    <span v-else class="pill" :class="doc.status === 'processed' ? 'ok' : 'warn'">{{ doc.status }}</span>
                    <div v-if="doc.last_error" class="small" style="color:var(--danger)">{{ doc.last_error }}</div>
                  </td>
                  <td>
                    <div class="row wrap" style="gap:6px">
                      <button class="btn ghost sm" @click="archiveDoc(doc)">{{ doc.archived ? '恢复' : '归档' }}</button>
                      <button class="btn ghost danger sm" @click="removeDoc(doc)">删除</button>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>

          <div class="settings-sub">
            <div class="panel-head">
              <div><h3>运行日志</h3><p class="panel-sub">最近 80 行，仅供排查问题。</p></div>
            </div>
            <pre v-if="logs.length" class="log-box mono">{{ logs.join('\n') }}</pre>
            <p v-else class="small muted" style="margin:0">暂无日志。</p>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>