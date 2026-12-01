<script setup>
import { computed, inject, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { api, formatError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const confirm = inject('confirm')
const themePref = inject('themePref')
const setTheme = inject('setTheme')

const sections = [
  { key: 'appearance', label: '外观', icon: 'sun' },
  { key: 'models', label: '模型与存储', icon: 'chip' },
  { key: 'api', label: 'API 与连接', icon: 'key' },
  { key: 'automation', label: '自动化与提醒', icon: 'clock' },
  { key: 'data', label: '数据与备份', icon: 'folder' },
  { key: 'about', label: '关于与更新', icon: 'spark' },
]
const active = ref('appearance')

const models = ref([])
const modelsLoading = ref(false)
const modelBusy = ref('')
let modelTimer = null
const embedStatus = ref(null)
const deploy = reactive({ busy: false, engine: '', stage: '', percent: 0 })

const config = ref(null)
const settings = reactive({
  nightly_enabled: true, nightly_time: '22:00', todo_notify: true,
  update_check: true, semantic_search: true,
  reminder_enabled: true, reminder_morning: '09:00', reminder_evening: '20:00',
})
const keyForm = reactive({ key: '', model: '', base_url: '' })
const keyTouched = reactive({ model: false, base_url: false })
const keyStorage = ref(null)
const usage = ref(null)
const usageDays = ref([])
const dbHealth = ref({ ok: true, error: '' })
const autostart = ref(false)

const docs = ref([])
const logs = ref([])
const busy = ref('')

const appVer = ref('')
const installed = ref(false)
const updateInfo = ref(null)
const updateText = ref('')
const updating = ref(false)

const themes = [
  { key: 'light', label: '浅色', desc: '暖白纸感', icon: 'sun' },
  { key: 'dark', label: '深色', desc: '夜间护眼', icon: 'moon' },
  { key: 'system', label: '跟随系统', desc: '随 Windows 切换', icon: 'settings' },
]

const totalBytes = computed(() => models.value.reduce((sum, m) => sum + (m.bytes || 0), 0))
const semantic = computed(() => models.value.find(m => m.kind === 'semantic'))
const speech = computed(() => models.value.find(m => m.kind === 'speech'))
const ocrModels = computed(() => models.value.filter(m => m.kind.startsWith('ocr:')))
const embedReady = computed(() => !!(embedStatus.value?.runtime_ready && embedStatus.value?.model_ready))

function fmtTokens(n) {
  const v = Number(n) || 0
  if (v >= 1000000) return (v / 1000000).toFixed(2) + 'M'
  if (v >= 1000) return (v / 1000).toFixed(1) + 'k'
  return String(v)
}

async function exportUsage() {
  try {
    const path = await api.exportUsageCSV(7)
    if (path) notify('已导出：' + path, 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

function fmtBytes(n) {
  const v = Number(n) || 0
  if (v >= 1024 ** 3) return (v / 1024 ** 3).toFixed(2) + ' GB'
  if (v >= 1024 ** 2) return (v / 1024 ** 2).toFixed(1) + ' MB'
  if (v >= 1024) return (v / 1024).toFixed(0) + ' KB'
  return v + ' B'
}

async function refreshModels() {
  modelsLoading.value = true
  try {
    models.value = (await api.modelCenter()) || []
    if (modelTimer) { clearTimeout(modelTimer); modelTimer = null }
    if (models.value.some(m => m.state === 'extracting')) {
      modelTimer = setTimeout(refreshModels, 2500)
    }
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    modelsLoading.value = false
  }
}

async function loadEmbedStatus() {
  try {
    embedStatus.value = await api.embedStatus()
  } catch (_) {}
}

async function refreshAll() {
  try {
    config.value = await api.config()
    const s = await api.settings()
    if (s) Object.assign(settings, s)
    if (config.value) {
      if (!keyTouched.model && !keyForm.model) keyForm.model = config.value.model || ''
      if (!keyTouched.base_url && !keyForm.base_url) keyForm.base_url = config.value.base_url || ''
    }
    keyStorage.value = await api.keyStorage().catch(() => null)
    usage.value = await api.usage().catch(() => null)
    usageDays.value = (await api.usageHistory(7).catch(() => [])) || []
    dbHealth.value = (await api.dbHealth().catch(() => ({ ok: true, error: '' }))) || { ok: true, error: '' }
    const boot = await api.autostart().catch(() => null)
    if (boot) autostart.value = !!boot.enabled
    docs.value = (await api.documents()) || []
    logs.value = (await api.logs(120)) || []
    appVer.value = await api.appVersion().catch(() => '')
    installed.value = await api.isInstalled().catch(() => false)
  } catch (err) {
    notify(formatError(err), 'error')
  }
  await Promise.all([refreshModels(), loadEmbedStatus()])
}

function onOCRProgress(p) {
  if (!deploy.busy) return
  deploy.stage = p.stage
  if (p.total > 0) deploy.percent = Math.round((p.done * 100) / p.total)
}

async function uninstall(model) {
  const hint = model.kind === 'speech'
    ? '内嵌资源会在下次启动自动重新解压。'
    : (model.kind === 'semantic' ? '同时会清空已生成的记忆向量。' : '删除后自动回退 Windows 系统 OCR。')
  if (!(await confirm({
    title: `卸载「${model.name}」`,
    message: `${hint}\n\n将删除：\n${model.path}`,
    confirmText: '卸载',
    danger: true,
  }))) return
  modelBusy.value = model.kind
  try {
    models.value = (await api.uninstallModel(model.kind)) || []
    await loadEmbedStatus()
    notify(`已卸载 ${model.name}`, 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
    await refreshModels()
  } finally {
    modelBusy.value = ''
  }
}

async function installEmbed() {
  modelBusy.value = 'semantic'
  try {
    embedStatus.value = await api.installEmbedAssets()
    await refreshModels()
    notify('语义检索已就绪，后台会自动生成向量', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    modelBusy.value = ''
  }
}

async function backfill() {
  modelBusy.value = 'backfill'
  try {
    const count = await api.backfillEmbeddings(64)
    notify(count > 0 ? `已生成 ${count} 条向量` : '没有待处理的记忆', 'ok')
    await loadEmbedStatus()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    modelBusy.value = ''
  }
}

async function deployEngine(engine) {
  if (deploy.busy) return
  deploy.busy = true
  deploy.engine = engine
  deploy.stage = 'download'
  deploy.percent = 0
  try {
    const report = await api.deployEngine(engine, '', '')
    notify(`引擎已部署：${report.engine}，${report.files} 个文件`, 'ok')
    await refreshModels()
    config.value = await api.config()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    deploy.busy = false
    deploy.stage = ''
  }
}

async function deployFromFile(engine) {
  try {
    const path = await api.pickEnginePackage()
    if (!path) return
    deploy.busy = true
    deploy.engine = engine
    deploy.stage = 'extract'
    const report = await api.deployEngine(engine, '', path)
    notify(`已从本地包安装：${report.engine}，${report.files} 个文件`, 'ok')
    await refreshModels()
    config.value = await api.config()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    deploy.busy = false
    deploy.stage = ''
  }
}

async function downloadSpeech() {
  modelBusy.value = 'speech'
  try {
    await api.downloadModel()
    notify('语音模型已就绪', 'ok')
    await refreshModels()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    modelBusy.value = ''
  }
}

async function savePrefs(extra = {}) {
  try {
    await api.saveSettings({ ...settings, theme: themePref.value, ...extra })
    notify('设置已保存', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
    const current = await api.settings().catch(() => null)
    if (current) Object.assign(settings, current)
  }
}

async function saveSchedule() {
  await savePrefs()
}

async function saveKey() {
  if (!keyForm.key.trim() && !config.value?.has_key) { notify('请填写 API key', 'error'); return }
  busy.value = 'key'
  try {
    await api.saveKey({ key: keyForm.key.trim(), model: keyForm.model.trim(), base_url: keyForm.base_url.trim() })
    keyForm.key = ''
    notify('配置已保存', 'ok')
    config.value = await api.config()
    keyStorage.value = await api.keyStorage().catch(() => null)
    usage.value = await api.usage().catch(() => null)
    usageDays.value = (await api.usageHistory(7).catch(() => [])) || []
    dbHealth.value = (await api.dbHealth().catch(() => ({ ok: true, error: '' }))) || { ok: true, error: '' }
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

async function toggleAutostart(on) {
  try {
    const r = await api.setAutostart(!!on)
    autostart.value = !!(r && r.enabled)
    notify(autostart.value ? '已开启开机自启' : '已关闭开机自启', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function doBackup() {
  busy.value = 'backup'
  try {
    const res = await api.createBackup()
    if (res?.plaintext_key) {
      notify(`备份完成，但包含明文 API Key，请妥善保管：${res.path}`, 'error')
    } else {
      notify(`备份完成：${res?.path || res}`, 'ok')
    }
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function restoreBackup() {
  if (!(await confirm({
    title: '从备份恢复',
    message: '恢复会用备份里的数据库覆盖当前记忆库，当前库会先自动备份一份。恢复后页面会自动刷新。',
    confirmText: '选择备份并恢复',
    danger: true,
  }))) return
  busy.value = 'restore'
  try {
    const res = await api.restoreBackup()
    if (!res || !res.path) { busy.value = ''; return }
    if (res.warning) notify(res.warning, 'error')
    else notify(`已恢复 ${res.nodes} 条记忆，页面即将刷新`, 'ok')
    setTimeout(() => window.location.reload(), 900)
  } catch (err) {
    notify(formatError(err), 'error')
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

async function loadDemo() {
  if (!(await confirm({
    title: '载入演示数据',
    message: '载入演示数据会清空当前库的节点与卡片，确定继续？',
    confirmText: '清空并载入',
    danger: true,
  }))) return
  busy.value = 'demo'
  try {
    const count = await api.demo()
    notify(`已载入 ${count} 个演示节点`, 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function openDataDir() {
  try { await api.openDataDir() } catch (err) { notify(formatError(err), 'error') }
}

async function openLogFile() {
  try { await api.openLogFile() } catch (err) { notify(formatError(err), 'error') }
}

async function openEngineDir() {
  try { await api.openEngineDir() } catch (err) { notify(formatError(err), 'error') }
}

async function archiveDoc(doc) {
  try {
    await api.archiveDocument(doc.id, !doc.archived)
    notify(doc.archived ? '已恢复文档' : '已归档，夜间不再重试', 'ok')
    docs.value = (await api.documents()) || []
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function removeDoc(doc) {
  if (!(await confirm({
    title: '删除文档',
    message: `删除文档「${doc.title}」及其 part 节点？`,
    confirmText: '删除',
    danger: true,
  }))) return
  try {
    await api.deleteDocument(doc.id)
    notify('已删除', 'ok')
    docs.value = (await api.documents()) || []
  } catch (err) {
    notify(formatError(err), 'error')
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
  if (!(await confirm({
    title: '安装更新',
    message: '下载并安装新版本？程序会自动退出，安装完成后重新启动。',
    confirmText: '下载并安装',
  }))) return
  updating.value = true
  updateText.value = '正在下载安装包…'
  try {
    const v = await api.downloadAndInstallUpdate()
    updateText.value = `安装包已就绪（${v}），正在退出…`
    setTimeout(() => { api.quit() }, 600)
  } catch (err) {
    updateText.value = formatError(err)
    updating.value = false
  }
}

async function openReleases() {
  try { await api.openReleases() } catch (err) { notify(formatError(err), 'error') }
}

async function quitApp() {
  if (!(await confirm({
    title: '退出应用',
    message: '退出后屏幕采集、录音和定时整合都会停止。确定退出？',
    confirmText: '退出',
    danger: true,
  }))) return
  try { await api.quit() } catch (err) { notify(formatError(err), 'error') }
}

onMounted(() => {
  refreshAll()
  if (window.runtime?.EventsOn) window.runtime.EventsOn('ocr-progress', onOCRProgress)
})
onBeforeUnmount(() => {
  if (window.runtime?.EventsOff) window.runtime.EventsOff('ocr-progress')
  if (modelTimer) clearTimeout(modelTimer)
})
</script>

<template>
  <div class="page">
    <PageHeader title="设置" subtitle="外观、本地模型、云端连接、自动化与数据都集中在这里。">
      <span class="pill"><AppIcon name="chip" :size="12" /> 本地模型 {{ fmtBytes(totalBytes) }}</span>
    </PageHeader>

    <div class="settings-layout">
      <aside class="settings-nav" aria-label="设置分区">
        <button
          v-for="s in sections"
          :key="s.key"
          class="settings-nav-item"
          :class="{ active: active === s.key }"
          @click="active = s.key"
        >
          <AppIcon :name="s.icon" :size="16" />
          <span>{{ s.label }}</span>
        </button>
      </aside>

      <div class="settings-content">
        <!-- 外观 -->
        <section v-if="active === 'appearance'" class="panel">
          <div class="panel-head">
            <div>
              <h3>主题</h3>
              <p class="panel-sub">标题栏的月亮按钮可以随时快速切换；跟随系统会随 Windows 深浅色自动变化。</p>
            </div>
          </div>
          <div class="theme-grid">
            <button
              v-for="t in themes"
              :key="t.key"
              class="theme-card"
              :class="{ active: themePref === t.key }"
              @click="setTheme(t.key)"
            >
              <span class="theme-preview" :class="'theme-' + t.key">
                <span class="theme-preview-bar"></span>
                <span class="theme-preview-body">
                  <span></span><span></span><span></span>
                </span>
              </span>
              <span class="theme-copy">
                <b>{{ t.label }}</b>
                <small>{{ t.desc }}</small>
              </span>
              <AppIcon v-if="themePref === t.key" name="check" :size="15" />
            </button>
          </div>
          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">关闭窗口</div>
              <div class="small muted">关闭按钮只隐藏到托盘，采集与定时任务继续运行；退出请用托盘菜单或下方按钮。</div>
            </div>
            <button class="btn ghost sm" @click="quitApp">退出应用</button>
          </div>
        </section>

        <!-- 模型与存储 -->
        <section v-if="active === 'models'" class="panel">
          <div class="panel-head">
            <div>
              <h3>本地模型</h3>
              <p class="panel-sub">按需下载、随时卸载；卸载只删除本机文件，不影响记忆库正文。</p>
            </div>
            <span class="pill">{{ fmtBytes(totalBytes) }}</span>
          </div>

          <div v-if="modelsLoading" class="empty"><span class="spin"></span><div class="small">正在读取模型状态…</div></div>
          <div v-else class="model-list">
            <article v-for="m in models" :key="m.kind" class="model-card">
              <div class="model-head">
                <div class="model-title">
                  <span class="model-icon"><AppIcon :name="m.kind === 'semantic' ? 'spark' : (m.kind === 'speech' ? 'mic' : 'scan')" :size="18" /></span>
                  <div>
                    <div class="model-name">{{ m.name }}</div>
                    <div class="small muted">{{ m.detail }}</div>
                  </div>
                </div>
                <div class="row" style="gap:6px">
                  <span class="pill" :class="m.ready ? 'ok' : (m.state === 'extracting' ? 'warn' : (m.bytes ? 'warn' : ''))">{{ m.ready ? '已就绪' : (m.state === 'extracting' ? '解压中' : (m.bytes ? '未完成' : '未安装')) }}</span>
                  <span v-if="m.embedded" class="pill">内嵌</span>
                  <span class="pill mono">{{ fmtBytes(m.bytes) }}</span>
                </div>
              </div>
              <div class="model-path mono" :title="m.path">{{ m.path }}</div>
              <div class="row between wrap model-foot">
                <span class="small muted">{{ m.state === 'extracting' ? '正在解压内嵌语音模型，请稍候…' : m.note }}</span>
                <div class="row wrap" style="gap:6px">
                  <template v-if="m.kind === 'semantic'">
                    <button v-if="!m.ready" class="btn primary sm" :disabled="modelBusy === 'semantic'" @click="installEmbed">
                      {{ modelBusy === 'semantic' ? '下载中…' : '下载并启用' }}
                    </button>
                    <button v-else class="btn sm" :disabled="modelBusy === 'backfill' || !embedStatus?.pending" @click="backfill">
                      {{ modelBusy === 'backfill' ? '处理中…' : `回填向量（${embedStatus?.pending || 0}）` }}
                    </button>
                    <button v-if="m.removable" class="btn danger sm" :disabled="!!modelBusy" @click="uninstall(m)">卸载</button>
                  </template>
                  <template v-else-if="m.kind === 'speech'">
                    <button v-if="!m.ready && m.state !== 'extracting'" class="btn primary sm" :disabled="modelBusy === 'speech'" @click="downloadSpeech">
                      {{ modelBusy === 'speech' ? '下载中…' : '下载模型' }}
                    </button>
                    <button v-if="m.removable && m.state !== 'extracting'" class="btn danger sm" :disabled="!!modelBusy" @click="uninstall(m)">释放空间</button>
                  </template>
                  <template v-else>
                    <button v-if="!m.installed" class="btn primary sm" :disabled="deploy.busy" @click="deployEngine(m.kind === 'ocr:paddle' ? 'paddle' : 'rapid')">下载并部署</button>
                    <button v-if="!m.installed" class="btn sm" :disabled="deploy.busy" @click="deployFromFile(m.kind === 'ocr:paddle' ? 'paddle' : 'rapid')">从本地包安装</button>
                    <button v-else class="btn danger sm" :disabled="!!modelBusy" @click="uninstall(m)">卸载</button>
                  </template>
                </div>
              </div>
            </article>
          </div>

          <div v-if="deploy.busy" class="small muted" style="margin-top:10px">
            部署 {{ deploy.engine }}：{{ deploy.stage === 'extract' ? '解压中…' : '下载 ' + deploy.percent + '%' }}
          </div>

          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">语义检索</div>
              <div class="small muted">安装后搜索与助手使用「0.6 语义 + 0.4 关键词」混合排序；未安装自动回退关键词。</div>
            </div>
            <label class="row small" style="gap:6px">
              <input v-model="settings.semantic_search" type="checkbox" @change="savePrefs()" /> 启用语义检索
            </label>
          </div>
          <div class="row wrap" style="margin-top:10px">
            <button class="btn ghost sm" @click="openEngineDir"><AppIcon name="folder" :size="13" /> 引擎目录</button>
            <button class="btn ghost sm" @click="refreshModels"><AppIcon name="refresh" :size="13" /> 刷新状态</button>
            <span v-if="embedStatus?.error" class="small" style="color:var(--danger)">{{ embedStatus.error }}</span>
          </div>
        </section>

        <!-- API -->
        <section v-if="active === 'api'" class="panel">
          <div class="panel-head">
            <div>
              <h3>云端模型</h3>
              <p class="panel-sub">用于夜间整合、出题与写作；只发送脱敏后的文本。</p>
            </div>
            <span class="pill" :class="config?.has_key ? 'ok' : 'warn'">{{ config?.has_key ? '已配置' : '未配置' }}</span>
          </div>
          <div class="grid cols-2">
            <div class="field">
              <label>API Key</label>
              <input v-model="keyForm.key" type="password" :placeholder="config?.has_key ? '已配置，留空则不修改' : 'sk-…'" />
            </div>
            <div class="field">
              <label>模型</label>
              <input v-model="keyForm.model" :placeholder="config?.model || 'deepseek-chat'" @input="keyTouched.model = true" />
            </div>
            <div class="field" style="grid-column:1/-1">
              <label>Base URL</label>
              <input v-model="keyForm.base_url" :placeholder="config?.base_url || 'https://api.deepseek.com/anthropic'" @input="keyTouched.base_url = true" />
            </div>
          </div>
          <div class="row wrap" style="margin-top:12px">
            <button class="btn primary" :disabled="busy === 'key'" @click="saveKey">保存</button>
            <button class="btn" :disabled="!!busy || !config?.has_key" @click="testLLM">{{ busy === 'test' ? '测试中…' : '测试连接' }}</button>
            <span class="pill" :class="keyStorage?.encrypted ? 'ok' : 'warn'">
              {{ keyStorage?.encrypted ? 'DPAPI 加密存储' : (keyStorage?.env_has_token ? '.env 明文' : '未保存') }}
            </span>
            <button v-if="!keyStorage?.encrypted && keyStorage?.env_has_token" class="btn sm" @click="protectKey">加密存储</button>
            <button v-if="keyStorage?.encrypted" class="btn ghost sm" @click="removeEncryptedKey">移除加密</button>
          </div>
          <p class="small muted" style="margin:10px 0 0">当前：{{ config?.model || '未配置模型' }}<span v-if="config?.base_url"> @ {{ config.base_url }}</span></p>
          <p v-if="usage" class="small muted" style="margin:4px 0 0">本次运行：{{ usage.calls }} 次调用 / {{ usage.total_tokens }} tokens</p>

          <div class="divider"></div>
          <div class="row between wrap">
            <div class="small" style="font-weight:700">近 7 天用量</div>
            <button class="btn ghost sm" :disabled="!usageDays.length" @click="exportUsage">导出 CSV</button>
          </div>
          <div v-if="!usageDays.length" class="small muted" style="margin-top:6px">还没有调用记录。</div>
          <div v-for="d in usageDays" :key="d.date" class="usage-row">
            <span class="mono">{{ d.date }}</span>
            <span class="small muted">{{ d.tasks.map(t => t.task).join(' / ') }}</span>
            <span class="small mono">{{ d.calls }} 次 · {{ fmtTokens(d.input) }} in / {{ fmtTokens(d.output) }} out</span>
          </div>

          <div class="divider"></div>
          <div class="small" style="font-weight:700;margin-bottom:4px">隐私与外部连接</div>
          <ul class="small muted privacy-list">
            <li>云端只接收脱敏文本；截图、音频与姓名映射留在本机。</li>
            <li>语音模型：alphacephei.com（内嵌版缺失时）</li>
            <li>OCR 引擎：github.com 或加速镜像（仅在点「下载并部署」时）</li>
            <li>语义模型：hf-mirror.com / huggingface.co；运行时：github.com</li>
            <li>本机数据：data/memory.db、.env、data/backups/</li>
          </ul>
        </section>

        <!-- 自动化 -->
        <section v-if="active === 'automation'" class="panel">
          <div class="panel-head">
            <div><h3>夜间整合</h3><p class="panel-sub">每天固定时间处理文档与片段，并预生成次日卡片。</p></div>
            <span class="pill" :class="settings.nightly_enabled ? 'ok' : ''">{{ settings.nightly_enabled ? '已开启' : '已关闭' }}</span>
          </div>
          <div class="row wrap">
            <label class="row small" style="gap:6px"><input v-model="settings.nightly_enabled" type="checkbox" /> 每天自动运行</label>
            <input v-model="settings.nightly_time" type="time" style="width:130px" />
            <button class="btn sm" @click="saveSchedule">保存</button>
          </div>
          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">待办提醒</div>
              <div class="small muted">待办到期或明天到期时发送系统通知，同一项每天只提醒一次。</div>
            </div>
            <input type="checkbox" style="width:auto" aria-label="待办提醒" v-model="settings.todo_notify" @change="savePrefs()" />
          </div>
          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">开机自启</div>
              <div class="small muted">登录 Windows 后静默启动到托盘（写 HKCU，不需要管理员）。</div>
            </div>
            <input type="checkbox" style="width:auto" aria-label="开机自启" :checked="autostart" @change="toggleAutostart($event.target.checked)" />
          </div>
          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">自动检查更新</div>
              <div class="small muted">每天检查一次 GitHub Release；安装版可一键下载安装。</div>
            </div>
            <input type="checkbox" style="width:auto" aria-label="自动检查更新" v-model="settings.update_check" @change="savePrefs()" />
          </div>
          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">复习提醒</div>
              <div class="small muted">每天 09:00 / 20:00 检查到期卡片并通知。</div>
            </div>
            <span class="pill">{{ settings.reminder_enabled === false ? '已关闭' : '已开启' }}</span>
          </div>
        </section>

        <!-- 数据 -->
        <section v-if="active === 'data'" class="panel">
          <div class="panel-head">
            <div><h3>备份与导出</h3><p class="panel-sub">备份包含数据库、.env、设置与采集排除规则。</p></div>
          </div>
          <div v-if="!dbHealth.ok" class="notice error" style="margin-bottom:10px">
            <b>数据库自检失败</b>
            <div class="small">{{ dbHealth.error }}</div>
          </div>
          <div class="row wrap">
            <button class="btn primary sm" :disabled="!!busy" @click="doBackup">{{ busy === 'backup' ? '备份中…' : '生成 zip 备份' }}</button>
            <button class="btn danger sm" :disabled="!!busy" @click="restoreBackup">{{ busy === 'restore' ? '恢复中…' : '从备份恢复…' }}</button>
            <button class="btn sm" :disabled="!!busy" @click="doExportMarkdown">{{ busy === 'export' ? '导出中…' : '导出全部 Markdown' }}</button>
            <button class="btn sm" @click="openDataDir"><AppIcon name="folder" :size="13" /> 数据目录</button>
            <button class="btn sm" @click="openLogFile"><AppIcon name="file" :size="13" /> 打开日志</button>
          </div>
          <p class="small muted" style="margin:10px 0 0">每天自动备份一次，保留最近 7 份；Key 已用 DPAPI 加密时备份不含 .env。</p>
          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">演示数据</div>
              <div class="small muted">清空当前库并载入 3 条示例记忆，仅用于体验。</div>
            </div>
            <button class="btn danger sm" :disabled="!!busy" @click="loadDemo">{{ busy === 'demo' ? '载入中…' : '载入演示数据' }}</button>
          </div>

          <div class="divider"></div>
          <div class="panel-head" style="margin-bottom:8px">
            <div><h3>已导入文档</h3><p class="panel-sub">失败文档会在夜间任务重试；归档后不再重试。</p></div>
          </div>
          <div v-if="!docs.length" class="empty" style="padding:24px">
            <span class="empty-icon"><AppIcon name="file" :size="18" /></span>
            <div class="small">还没有导入文档。去「采集 → 文档」添加。</div>
          </div>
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

          <div class="divider"></div>
          <div class="panel-head" style="margin-bottom:8px">
            <div><h3>运行日志</h3><p class="panel-sub">最近 120 行，仅供排查问题。</p></div>
          </div>
          <pre v-if="logs.length" class="log-box mono">{{ logs.join('\n') }}</pre>
          <p v-else class="small muted" style="margin:0">暂无日志。</p>
        </section>

        <!-- 关于 -->
        <section v-if="active === 'about'" class="panel">
          <div class="panel-head">
            <div><h3>AI 记忆增强伙伴</h3><p class="panel-sub">本地优先的记忆采集、整合与复习工具。</p></div>
            <span class="pill">{{ appVer || '—' }} · {{ installed ? '安装版' : '便携版' }}</span>
          </div>
          <div class="about-grid">
            <div class="about-item">
              <span class="small muted">版本</span>
              <b>{{ appVer || '—' }}</b>
            </div>
            <div class="about-item">
              <span class="small muted">发布</span>
              <b>{{ installed ? 'NSIS 安装版' : '便携版' }}</b>
            </div>
            <div class="about-item">
              <span class="small muted">许可</span>
              <b>MIT License</b>
            </div>
          </div>
          <div class="row wrap" style="margin-top:14px">
            <button class="btn sm" :disabled="updating" @click="checkUpdate">检查更新</button>
            <button v-if="updateInfo && installed" class="btn primary sm" :disabled="updating" @click="installUpdate">
              {{ updating ? '处理中…' : `下载并安装 ${updateInfo.version}` }}
            </button>
            <button v-if="updateInfo && !installed" class="btn sm" @click="openReleases">打开下载页</button>
            <button class="btn ghost sm" @click="openReleases">Releases</button>
          </div>
          <p v-if="updateText" class="small muted" style="margin:10px 0 0">{{ updateText }}</p>
          <div class="divider"></div>
          <p class="small muted" style="margin:0">第三方组件许可见仓库 <span class="mono">THIRD_PARTY_NOTICES.md</span>。</p>
        </section>
      </div>
    </div>
  </div>
</template>