<script setup>
import { computed, inject, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api, formatError } from '../api'
import { localDate } from '../date'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const navigate = inject('navigate')
const settingsSection = inject('settingsSection', null)

function gotoSettings(section) {
  if (settingsSection) settingsSection.value = section
  navigate('settings')
}

const tab = ref('screen')
const tabs = [
  { key: 'screen', label: '屏幕读取', icon: 'monitor' },
  { key: 'chat', label: '聊天读取', icon: 'chat' },
  { key: 'audio', label: '录音', icon: 'mic' },
  { key: 'docs', label: '文档导入', icon: 'file' },
  { key: 'exclusions', label: '排除规则', icon: 'lock' },
]

const config = ref(null)
const status = ref(null)
const busy = ref('')
const opts = reactive({ engine: 'auto', interval: 2, dry_run: false, no_mkldnn: false })

const audio = ref({ running: false, available: false, last_text: '', last_segment: 0, error: '' })
const model = ref({ available: false, embedded: false, dir: '', state: '' })
const audioSource = ref('microphone')
const devices = ref([])
const deviceError = ref('')

const docDate = ref(localDate())
const docPath = ref('')

const exclusions = ref(null)
const exclKind = ref('process')
const exclValue = ref('')

const chatPages = ref(30)
const chatMin = ref(0.3)
const chatResult = ref(null)
const chatSelected = ref([])
const chatWriteInfo = ref('')
const chatScanPage = ref(0)
let chatProgressTimer = null
let chatProgressSeq = 0
let chatPreviewSeq = 0

let timer = null
let polling = false
let active = false
let failures = 0
const POLL_RUNNING_MS = 2000
const POLL_IDLE_MS = 10000

const ocrLabel = computed(() => {
  if (!config.value) return '—'
  if (config.value.ocr_ready) return config.value.ocr.engine === 'windows' ? 'Windows 系统 OCR' : config.value.ocr.engine
  if (config.value.windows_ready) return 'Windows 系统 OCR（本地引擎未安装）'
  return '未就绪'
})

async function refresh() {
  if (polling) return
  polling = true
  try {
    status.value = await api.captureState()
    audio.value = (await api.audioState()) || audio.value
    model.value = (await api.modelStatus()) || model.value
    if (!config.value) {
      config.value = await api.config()
      if (!config.value.ocr_ready && config.value.windows_ready && opts.engine === 'auto') {
        opts.engine = 'windows'
      }
    }
    failures = 0
  } catch (err) {
    failures += 1
    if (failures === 3) notify('读取采集状态失败：' + formatError(err), 'error')
  } finally {
    polling = false
  }
}

function pollDelay() {
  return status.value?.running || audio.value?.running ? POLL_RUNNING_MS : POLL_IDLE_MS
}

function scheduleNext() {
  if (!active || document.hidden) return
  if (timer) clearTimeout(timer)
  timer = setTimeout(async () => {
    timer = null
    if (!active || document.hidden) return
    await refresh()
    scheduleNext()
  }, pollDelay())
}

function startPolling() {
  if (active) return
  active = true
  if (document.hidden) return
  if (timer) clearTimeout(timer)
  timer = setTimeout(async () => {
    timer = null
    if (!active || document.hidden) return
    await refresh()
    scheduleNext()
  }, 0)
}

function stopPolling() {
  active = false
  if (timer) {
    clearTimeout(timer)
    timer = null
  }
}

function restartPolling() {
  if (!active) return
  if (timer) {
    clearTimeout(timer)
    timer = null
  }
  scheduleNext()
}

function onVisibility() {
  if (document.hidden) stopPolling()
  else if (tab.value === 'screen' || tab.value === 'audio') startPolling()
}

watch(tab, (value) => {
  if (value === 'screen' || value === 'audio') startPolling()
  else stopPolling()
})

async function loadExclusions() {
  try {
    exclusions.value = await api.screenExclusions()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function start() {
  busy.value = 'start'
  try {
    status.value = await api.startCapture({ ...opts })
    restartPolling()
    notify('屏幕采集已启动', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function stop() {
  busy.value = 'stop'
  try {
    status.value = await api.stopCapture()
    restartPolling()
    notify('屏幕采集已停止', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function shot() {
  busy.value = 'shot'
  try {
    // 点击按钮会把本应用顶到最前；给 2 秒切回要读取的窗口，否则只会读到本应用界面（会被自动跳过）。
    notify('2 秒后读取前台窗口，请切到要记录的那个窗口', 'ok')
    await new Promise((resolve) => setTimeout(resolve, 2000))
    const result = await api.manualScreenshot()
    if (result.action === 'written') {
      notify(`已写入片段 #${result.segment_id}（${result.chars} 字）`, 'ok')
    } else if (result.action === 'dry_run') {
      notify(`已识别 ${result.chars} 字（未写库）`, 'ok')
    } else {
      notify(result.reason || result.action, result.action === 'unchanged' ? 'ok' : 'error')
    }
    await refresh()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function checkOCR() {
  busy.value = 'ocr'
  try {
    const info = await api.checkOCR()
    notify(`OCR 引擎：${info.engine}\n目录：${info.engine_dir}\nmkldnn：${info.mkldnn === null ? '不适用' : info.mkldnn ? '开' : '关'}`, 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

function chatIsSelected(fp) {
  return chatSelected.value.includes(fp)
}

function chatToggle(fp) {
  const arr = chatSelected.value
  const i = arr.indexOf(fp)
  if (i >= 0) arr.splice(i, 1)
  else arr.push(fp)
}

function chatSelectAll() {
  if (chatResult.value) chatSelected.value = (chatResult.value.candidates || []).map((c) => c.fingerprint)
}

function chatSelectNone() {
  chatSelected.value = []
}

function stopChatProgress() {
  chatProgressSeq += 1
  if (chatProgressTimer) {
    clearTimeout(chatProgressTimer)
    chatProgressTimer = null
  }
}

function startChatProgress() {
  stopChatProgress()
  const seq = chatProgressSeq
  chatScanPage.value = 0
  const poll = async () => {
    if (seq !== chatProgressSeq) return
    try {
      const page = await api.chatScanState()
      if (seq === chatProgressSeq) chatScanPage.value = page
    } catch {
      /* 单次轮询失败不打断扫描 */
    } finally {
      // 等上次请求结束再计时；序号同时阻止已重启或卸载的旧请求续跑。
      if (seq === chatProgressSeq) chatProgressTimer = setTimeout(poll, 900)
    }
  }
  chatProgressTimer = setTimeout(poll, 900)
}

async function previewChat() {
  const seq = ++chatPreviewSeq
  busy.value = 'chat'
  chatResult.value = null
  chatWriteInfo.value = ''
  try {
    notify('3 秒后开始滚动读取，请切到微信/QQ 的聊天窗口并保持可见、不要最小化', 'ok')
    await new Promise((resolve) => setTimeout(resolve, 3000))
    if (seq !== chatPreviewSeq) return
    startChatProgress()
    const res = await api.chatScanPreview(chatPages.value, chatMin.value)
    if (seq !== chatPreviewSeq) return
    chatResult.value = res
    chatSelected.value = (res.candidates || []).map((c) => c.fingerprint)
    const n = (res.candidates || []).length
    notify(n ? `已识别 ${res.pages} 页，筛出 ${n} 条候选，请勾选后写入` : '没有达到阈值的高价值消息', n ? 'ok' : 'error')
  } catch (err) {
    if (seq === chatPreviewSeq) notify(formatError(err), 'error')
  } finally {
    if (seq === chatPreviewSeq) {
      stopChatProgress()
      busy.value = ''
    }
  }
}

async function cancelChatPreview() {
  if (busy.value !== 'chat') return
  chatPreviewSeq += 1
  stopChatProgress()
  busy.value = ''
  try {
    await api.cancelChatScan()
    notify('已取消聊天读取', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function writeChat() {
  const res = chatResult.value
  if (!res) return
  const items = (res.candidates || [])
    .filter((c) => chatSelected.value.includes(c.fingerprint))
    .map((c) => ({ text: c.text, origin: res.origin || res.window || '' }))
  if (!items.length) {
    notify('请至少勾选一条', 'error')
    return
  }
  busy.value = 'chatwrite'
  try {
    const out = await api.chatWriteItems(items)
    const skip = out.skipped || 0
    chatWriteInfo.value = `新增 ${out.written} 条` + (skip ? `，跳过 ${skip} 条（与已有重复）` : '') + '；nightly 整合后可在记忆库查看'
    notify(`已写入 ${out.written} 条` + (skip ? `，跳过 ${skip} 条重复` : ''), 'ok')
    if (out.written > 0) {
      // 写入后清空勾选，避免重复点击
      chatSelected.value = []
    }
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function importChatFile() {
  busy.value = 'chatimport'
  try {
    const path = await api.pickChatFile()
    if (!path) { busy.value = ''; return }
    const res = await api.importChatFile(path, chatMin.value, false)
    chatResult.value = { window: res.title || '聊天记录文件', pages: 0, chars: 0, candidates: res.candidates || [], hint: `文件解析 ${res.parsed} 条消息` }
    chatSelected.value = (res.candidates || []).map((c) => c.fingerprint)
    const n = (res.candidates || []).length
    notify(n ? `解析 ${res.parsed} 条，筛出 ${n} 条候选，请勾选后写入` : '没有达到阈值的高价值消息', n ? 'ok' : 'error')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function startAudio() {
  busy.value = 'audio'
  try {
    audio.value = await api.startAudio('', audioSource.value)
    restartPolling()
    notify('录音已启动，音频只在内存中转写', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function stopAudio() {
  busy.value = 'audio'
  try {
    audio.value = await api.stopAudio()
    restartPolling()
    notify('录音已停止', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function listDevices() {
  busy.value = 'devices'
  deviceError.value = ''
  try {
    devices.value = (await api.audioDevices()) || []
    if (!devices.value.length) deviceError.value = '没有找到可用的录音设备'
  } catch (err) {
    devices.value = []
    deviceError.value = formatError(err)
  } finally {
    busy.value = ''
  }
}

async function downloadModel() {
  busy.value = 'model'
  try {
    await api.downloadModel()
    model.value = (await api.modelStatus()) || model.value
    notify('语音模型已就绪', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function addExclusion(e) {
  if (e?.isComposing || e?.keyCode === 229) return
  const value = exclValue.value.trim()
  if (!value) return
  try {
    exclusions.value = await api.addScreenExclusion(exclKind.value, value)
    exclValue.value = ''
    notify('已加入排除规则', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function addForeground(kind) {
  const info = exclusions.value?.foreground
  if (!info) return
  const value = kind === 'process' ? info.process : info.title
  if (!value) {
    notify('当前窗口没有可用的进程名/标题', 'error')
    return
  }
  try {
    exclusions.value = await api.addScreenExclusion(kind, value)
    notify('已忽略当前窗口', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function removeExclusion(kind, value) {
  try {
    exclusions.value = await api.removeScreenExclusion(kind, value)
    notify('已删除规则', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function pick() {
  try {
    const path = await api.pickDocument()
    if (path) docPath.value = path
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function importDoc(deferIt, force) {
  if (!docPath.value) { notify('请先选择文档', 'error'); return }
  busy.value = 'import'
  try {
    const report = await api.importDocument(docPath.value, docDate.value, deferIt, force)
    if (report.duplicated) {
      notify(report.warning || '已导入过', 'error')
    } else {
      notify(`文档 ${report.status}：${report.title}，${report.sections} 段，${report.chars} 字符` +
        (report.report ? `，新建 ${report.report.created}、合并 ${report.report.merged}` : ''), 'ok')
    }
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

onMounted(() => {
  startPolling()
  loadExclusions()
  document.addEventListener('visibilitychange', onVisibility)
})
onBeforeUnmount(() => {
  if (busy.value === 'chat') {
    chatPreviewSeq += 1
    api.cancelChatScan().catch(() => {})
  }
  stopPolling()
  stopChatProgress()
  document.removeEventListener('visibilitychange', onVisibility)
})
</script>

<template>
  <div class="page">
    <PageHeader title="采集" subtitle="屏幕、录音与文档都在本机处理；截图与音频不落盘。">
      <span class="pill" :class="status?.running ? 'ok' : ''">
        <span class="badge-dot" :class="{ on: status?.running }"></span>
        {{ status?.running ? '屏幕读取中' : '屏幕已停止' }}
      </span>
      <span class="pill" :class="audio.running ? 'ok' : ''">
        <span class="badge-dot" :class="{ on: audio.running }"></span>
        {{ audio.running ? '录音中' : '录音已停止' }}
      </span>
    </PageHeader>

    <div class="tabs" role="tablist">
      <button
        v-for="t in tabs"
        :key="t.key"
        class="tab"
        :class="{ active: tab === t.key }"
        role="tab"
        :aria-selected="tab === t.key"
        @click="tab = t.key; t.key === 'exclusions' && loadExclusions()"
      >
        <AppIcon :name="t.icon" :size="15" /> {{ t.label }}
      </button>
    </div>

    <template v-if="tab === 'screen'">
      <div class="capture-grid">
        <section class="panel">
          <div class="panel-head">
            <div><h3>屏幕读取</h3><p class="panel-sub">只读当前前台窗口，画面变化时才 OCR。</p></div>
            <span class="pill" :class="status?.running ? 'ok' : ''">{{ status?.running ? '运行中' : '已停止' }}</span>
          </div>
          <div class="status-line">
            <span v-if="status?.engine" class="pill">{{ status.engine }}</span>
            <span v-if="status?.last_captured" class="pill">最近 {{ status.last_captured }}</span>
            <span v-if="status?.hotkey" class="pill">热键 {{ status.hotkey }}</span>
            <span class="pill">OCR：{{ ocrLabel }}</span>
          </div>
          <div class="row" style="align-items:flex-end">
            <div class="field grow">
              <label>OCR 引擎</label>
              <select v-model="opts.engine">
                <option value="auto">自动</option>
                <option value="paddle">Paddle</option>
                <option value="rapid">Rapid</option>
                <option value="windows">Windows 系统 OCR</option>
                <option value="umi">Umi HTTP</option>
              </select>
            </div>
            <div class="field" style="width:110px"><label>间隔（秒）</label><input v-model.number="opts.interval" type="number" min="1" /></div>
          </div>
          <div class="row wrap small" style="margin:10px 0">
            <label class="row" style="gap:5px"><input type="checkbox" v-model="opts.dry_run" /> 只识别不写库</label>
            <label class="row" style="gap:5px"><input type="checkbox" v-model="opts.no_mkldnn" /> 禁用 mkldnn</label>
          </div>
          <div class="row wrap">
            <button class="btn primary" :disabled="!!busy || status?.running" @click="start">
              <AppIcon name="play" :size="14" /> 启动
            </button>
            <button class="btn" :disabled="!!busy || !status?.running" @click="stop">停止</button>
            <button class="btn" :disabled="!!busy" @click="shot">手动截图</button>
            <button class="btn ghost" :disabled="!!busy" @click="checkOCR">检查 OCR</button>
          </div>
          <div v-if="status?.hotkey_error" class="notice danger">
            <span class="grow">{{ status.hotkey_error }}。可保留手动截图，或更换全局热键。</span>
            <button class="btn sm" @click="gotoSettings('automation')">修改热键</button>
          </div>
          <div v-if="!config?.ocr_ready" class="notice warn">
            <AppIcon name="spark" :size="14" />
            <span class="grow">本地 OCR 引擎未安装，当前使用 {{ ocrLabel }}。需要更高精度可在设置里下载 Rapid / Paddle。</span>
            <button class="btn sm" @click="gotoSettings('models')">去设置</button>
          </div>
          <p class="small muted" style="margin:12px 0 0">默认排除密码管理器 / 网银 / 登录页；敏感行整行丢弃。</p>
        </section>

        <section class="panel">
          <div class="panel-head">
            <div><h3>最近一次识别</h3><p class="panel-sub">脱敏后的文本会显示在这里，截图不落盘。</p></div>
            <span v-if="status?.last_segment" class="pill">片段 #{{ status.last_segment }}</span>
          </div>
          <div class="config-list">
            <div class="config-row"><span class="config-key">最后状态</span><span class="config-value mono">{{ status?.last_status || '—' }}</span></div>
            <div class="config-row"><span class="config-key">处理方式</span><span class="config-value mono">{{ opts.dry_run ? '只识别不写库' : '识别后写入片段' }}</span></div>
          </div>
          <div v-if="status?.error" class="small" style="color:var(--danger);margin-top:8px">{{ status.error }}</div>
          <div v-if="status?.last_text" class="transcript" style="margin-top:10px">{{ status.last_text }}</div>
          <div v-else class="empty" style="padding:28px 10px">
            <span class="empty-icon"><AppIcon name="scan" :size="20" /></span>
            <div class="small">启动后，采集到的脱敏文本会显示在这里。</div>
          </div>
        </section>
      </div>
    </template>

    <template v-if="tab === 'chat'">
      <div class="capture-grid">
        <section class="panel">
          <div class="panel-head">
            <div><h3>读取当前聊天窗口</h3><p class="panel-sub">滚动 OCR 当前前台聊天窗口，本地按重要度筛选，确认后写入记忆。</p></div>
            <span class="pill">微信 / QQ</span>
          </div>
          <div class="row" style="align-items:flex-end">
            <div class="field" style="width:140px"><label>最大滚动页数</label><input v-model.number="chatPages" type="number" min="1" max="200" /></div>
            <div class="field" style="width:140px"><label>最低重要度</label><input v-model.number="chatMin" type="number" min="0" max="1" step="0.05" /></div>
          </div>
          <div class="row wrap" style="margin-top:12px">
            <button class="btn primary" :disabled="!!busy" @click="previewChat">
              <span v-if="busy === 'chat'" class="spin"></span>
              <AppIcon v-else name="scan" :size="14" />
              {{ busy === 'chat' ? `读取中… 第 ${chatScanPage} 页` : '预览当前聊天' }}
            </button>
            <button v-if="busy === 'chat'" class="btn danger" @click="cancelChatPreview">取消</button>
            <button class="btn" :disabled="!!busy || !chatResult || !(chatResult.candidates || []).length" @click="writeChat">
              写入已选（{{ chatSelected.length }}）
            </button>
            <button class="btn ghost" :disabled="!!busy" @click="importChatFile">
              {{ busy === 'chatimport' ? '解析中…' : '导入聊天记录文件' }}
            </button>
          </div>
          <p class="small muted" style="margin:6px 0 0">也可「导入聊天记录文件」：选择微信/QQ 导出的 txt/html/mht，一次导入完整历史（比滚动 OCR 更全）。</p>
          <div class="notice" style="margin-top:12px">
            <AppIcon name="lock" :size="14" />
            <span class="grow">本页「读取当前聊天窗口」只做输入模拟 + 截图 OCR，不读聊天进程内存；截图只在内存、入库统一脱敏。点击后会留 3 秒让你切到目标窗口。需要直接读取本地聊天库时，请到「微信直连」（高风险，会读进程内存）。</span>
          </div>
          <p class="small muted" style="margin:10px 0 0">默认写入前预览确认；被判定为闲聊/打卡/表情的消息会自动剔除。</p>
        </section>

        <section class="panel">
          <div class="panel-head">
            <div>
              <h3>候选消息</h3>
              <p class="panel-sub">
                {{ chatResult ? `窗口：${chatResult.window || '—'}，页数 ${chatResult.pages}，字符 ${chatResult.chars}` : '点击左侧「预览当前聊天」后，这里列出值得写入的记忆' }}
              </p>
            </div>
            <span v-if="chatResult" class="pill">{{ (chatResult.candidates || []).length }} 条</span>
          </div>
          <div v-if="chatResult" class="row wrap" style="margin-bottom:8px">
            <button class="btn ghost sm" @click="chatSelectAll">全选</button>
            <button class="btn ghost sm" @click="chatSelectNone">全不选</button>
          </div>
          <div v-if="chatResult?.hint" class="notice warn" style="margin-bottom:8px">
            <AppIcon name="spark" :size="14" />
            <span class="grow">{{ chatResult.hint }}</span>
          </div>
          <div v-if="chatResult && (chatResult.candidates || []).length" class="chat-cands" style="max-height:360px;overflow:auto;display:flex;flex-direction:column;gap:8px">
            <label v-for="c in chatResult.candidates" :key="c.fingerprint" class="row" style="align-items:flex-start;gap:8px;padding:8px;border:1px solid var(--line);border-radius:var(--control-radius)">
              <input type="checkbox" style="width:auto;margin-top:3px" :checked="chatIsSelected(c.fingerprint)" @change="chatToggle(c.fingerprint)" />
              <span class="grow" style="white-space:pre-wrap">{{ c.text }}</span>
              <span class="pill tiny">{{ (c.importance * 100).toFixed(0) }}</span>
            </label>
          </div>
          <div v-else-if="chatResult" class="empty" style="padding:28px 10px">
            <span class="empty-icon"><AppIcon name="chat" :size="20" /></span>
            <div class="small">没有达到重要度阈值的内容。可调低「最低重要度」或增大页数再试。</div>
          </div>
          <div v-if="chatWriteInfo" class="notice ok" style="margin-top:10px">{{ chatWriteInfo }}</div>
        </section>
      </div>
    </template>

    <template v-if="tab === 'audio'">
      <div class="capture-grid">
        <section class="panel">
          <div class="panel-head">
            <div><h3>录音转写</h3><p class="panel-sub">麦克风或系统回环，本地 Vosk 转写；音频只在内存中。</p></div>
            <span class="pill" :class="audio.running ? 'ok' : ''">{{ audio.running ? '录音中' : '已停止' }}</span>
          </div>
          <div class="status-line">
            <span v-if="!audio.available" class="pill warn">当前构建未启用 ASR</span>
            <span v-if="audio.last_segment" class="pill">片段 #{{ audio.last_segment }}</span>
          </div>
          <div class="field">
            <label>声音来源</label>
            <select v-model="audioSource" :disabled="audio.running">
              <option value="microphone">麦克风</option>
              <option value="system">系统声音</option>
              <option value="both">麦克风 + 系统</option>
            </select>
          </div>
          <div class="row wrap" style="margin-top:12px">
            <button class="btn primary" :disabled="!!busy || !audio.available || audio.running" @click="startAudio">
              <AppIcon name="play" :size="14" /> 启动录音
            </button>
            <button class="btn" :disabled="!!busy || !audio.running" @click="stopAudio">停止</button>
            <button class="btn ghost" :disabled="!!busy" @click="listDevices">检测设备</button>
          </div>
          <div v-if="devices.length" class="small muted" style="margin-top:8px">设备：{{ devices.join(' · ') }}</div>
          <div v-else-if="deviceError" class="small" style="color:var(--danger);margin-top:8px">{{ deviceError }}</div>
          <div v-if="audio.error" class="small" style="color:var(--danger);margin-top:8px">{{ audio.error }}</div>
          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">语音模型</div>
              <div class="small muted">{{ model.available ? (model.embedded ? '已就绪（内嵌）' : '已就绪') : model.state === 'extracting' ? '内嵌解压中…' : model.state === 'error' ? '不可用' : '未下载' }}</div>
            </div>
            <button v-if="!model.available && model.state !== 'extracting'" class="btn sm" :disabled="busy === 'model'" @click="downloadModel">
              {{ busy === 'model' ? '下载中…' : '下载模型（约 42 MB）' }}
            </button>
            <button class="btn ghost sm" @click="gotoSettings('models')">模型管理</button>
          </div>
        </section>

        <section class="panel">
          <div class="panel-head">
            <div><h3>转写结果</h3><p class="panel-sub">按片段追加，写入前同样经过脱敏。</p></div>
          </div>
          <div v-if="audio.last_text" class="transcript" style="max-height:340px">{{ audio.last_text }}</div>
          <div v-else class="empty" style="padding:54px 20px">
            <span class="empty-icon"><AppIcon name="mic" :size="22" /></span>
            <div>还没有转写内容</div>
            <div class="small">启动录音后，识别出的文本会出现在这里。</div>
          </div>
        </section>
      </div>
    </template>

    <template v-if="tab === 'docs'">
      <section class="panel">
        <div class="panel-head">
          <div><h3>文档导入</h3><p class="panel-sub">PDF / DOCX / TXT / Markdown，交给文档阅读 agent。</p></div>
          <button class="btn ghost sm" @click="gotoSettings('data')">管理已导入文档</button>
        </div>
        <div class="field">
          <label>文件路径</label>
          <div class="row">
            <input v-model="docPath" class="grow" placeholder="选择 PDF / DOCX / TXT / Markdown" />
            <button class="btn" @click="pick">选择文件</button>
          </div>
        </div>
        <div class="field" style="margin-top:10px;max-width:200px">
          <label>归入日期</label>
          <input v-model="docDate" type="date" />
        </div>
        <div class="row wrap" style="margin-top:12px">
          <button class="btn primary" :disabled="!!busy || !docPath" @click="importDoc(false, false)">立即导入并整合</button>
          <button class="btn" :disabled="!!busy || !docPath" @click="importDoc(true, false)">留给夜间任务</button>
          <button class="btn ghost" :disabled="!!busy || !docPath" @click="importDoc(false, true)">强制重跑</button>
        </div>
        <p class="small muted" style="margin:10px 0 0">按脱敏文本 sha256 去重；失败文档会由夜间任务自动重试。</p>
      </section>
    </template>

    <template v-if="tab === 'exclusions'">
      <section class="panel">
        <div class="panel-head">
          <div><h3>窗口排除规则</h3><p class="panel-sub">这些窗口不会被截图读取；内置默认规则之外还可以自己加。</p></div>
          <button class="btn sm" @click="loadExclusions">刷新</button>
        </div>
        <div v-if="exclusions" class="col">
          <div v-if="exclusions.foreground" class="notice">
            <AppIcon name="monitor" :size="14" />
            <span class="grow">当前前台：{{ exclusions.foreground.title || '（无标题）' }} · {{ exclusions.foreground.process || '未知进程' }}</span>
            <button class="btn sm" :disabled="!exclusions.foreground.process" @click="addForeground('process')">忽略此进程</button>
            <button class="btn sm" :disabled="!exclusions.foreground.title" @click="addForeground('title')">忽略此标题</button>
          </div>
          <div class="row wrap">
            <input v-model="exclValue" class="grow" placeholder="关键字或进程名，例如 chrome / 银行" @keyup.enter="addExclusion" />
            <select v-model="exclKind" style="width:104px">
              <option value="process">进程</option>
              <option value="title">标题</option>
            </select>
            <button class="btn primary" :disabled="!exclValue.trim()" @click="addExclusion">添加</button>
          </div>
          <div v-if="(exclusions.custom.processes || []).length" class="row wrap">
            <span class="small muted">进程：</span>
            <button v-for="p in (exclusions.custom.processes || [])" :key="p" class="chip" title="点击删除" @click="removeExclusion('process', p)">{{ p }} ×</button>
          </div>
          <div v-if="(exclusions.custom.title_keywords || []).length" class="row wrap">
            <span class="small muted">标题：</span>
            <button v-for="t in (exclusions.custom.title_keywords || [])" :key="t" class="chip" title="点击删除" @click="removeExclusion('title', t)">{{ t }} ×</button>
          </div>
          <p class="small muted">
            配置文件：{{ exclusions.path }}；内置默认 {{ exclusions.defaults.title_keywords.length + exclusions.defaults.processes.length }} 条。
          </p>
        </div>
        <div v-else class="empty"><span class="spin"></span><div class="small">正在读取规则…</div></div>
      </section>
    </template>
  </div>
</template>