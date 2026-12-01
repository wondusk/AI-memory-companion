<script setup>
import { inject, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { api, formatError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const exclusions = ref(null)
const exclKind = ref('process')
const exclValue = ref('')

async function loadExclusions() {
  try {
    exclusions.value = await api.screenExclusions()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function addExclusion() {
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
const config = ref(null)
const status = ref(null)
const busy = ref('')
const docDate = ref(new Date().toISOString().slice(0, 10))
const docPath = ref('')
const opts = reactive({ engine: 'auto', interval: 2, dry_run: false, no_mkldnn: false })
const audio = ref({ running: false, available: false, last_text: '', last_segment: 0, error: '' })
const model = ref({ available: false, embedded: false, dir: '' })
const audioSource = ref('microphone')
const devices = ref([])
const deviceError = ref('')
const deploy = reactive({ busy: false, engine: '', stage: '', percent: 0 })
let timer = null

async function deployEngine(engine) {
  if (deploy.busy) return
  deploy.busy = true
  deploy.engine = engine
  deploy.stage = 'download'
  deploy.percent = 0
  try {
    const report = await api.deployEngine(engine, '', '')
    notify(`引擎已部署：${report.engine}，${report.files} 个文件`, 'ok')
    config.value = await api.config()
    if (config.value?.ocr_ready) opts.engine = config.value.ocr.engine
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    deploy.busy = false
    deploy.stage = ''
  }
}

function onOCRProgress(p) {
  if (!deploy.busy) return
  deploy.stage = p.stage
  if (p.total > 0) deploy.percent = Math.round((p.done * 100) / p.total)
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
    config.value = await api.config()
    if (config.value?.ocr_ready) opts.engine = config.value.ocr.engine
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    deploy.busy = false
    deploy.stage = ''
  }
}

async function openEngineDir() {
  try {
    await api.openEngineDir()
  } catch (err) {
    notify(formatError(err), 'error')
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

async function refresh() {
  try {
    status.value = await api.captureState()
    audio.value = (await api.audioState()) || audio.value
    model.value = (await api.modelStatus()) || model.value
    if (!config.value) {
      config.value = await api.config()
      // 本地引擎未部署时自动改用 Windows 系统 OCR，避免一启动就失败
      if (!config.value.ocr_ready && config.value.windows_ready && opts.engine === 'auto') {
        opts.engine = 'windows'
      }
    }
  } catch (err) {
    // 轮询失败不打扰用户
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

async function startAudio() {
  busy.value = 'audio'
  try {
    audio.value = await api.startAudio('', audioSource.value)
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
    notify('录音已停止', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function start() {
  busy.value = 'start'
  try {
    status.value = await api.startCapture({ ...opts })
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
    const result = await api.manualScreenshot()
    notify(result.action === 'written' ? `已写入片段 #${result.segment_id}` : (result.reason || result.action),
      result.action === 'written' ? 'ok' : 'error')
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
  refresh()
  timer = setInterval(refresh, 2000)
  if (window.runtime?.EventsOn) window.runtime.EventsOn('ocr-progress', onOCRProgress)
})
onBeforeUnmount(() => { if (timer) clearInterval(timer) })
</script>

<template>
  <div class="page">
    <PageHeader title="采集" subtitle="屏幕、录音与文档都在本机处理；截图与音频不落盘">
      <span class="pill" :class="status?.running ? 'ok' : ''">
        <span class="badge-dot" :class="{ on: status?.running }"></span>
        {{ status?.running ? '屏幕读取中' : '屏幕读取已停止' }}
      </span>
    </PageHeader>

    <div class="capture-grid">
      <div class="panel">
        <div class="panel-head">
          <div>
            <h3><AppIcon name="monitor" :size="15" /> 屏幕读取</h3>
            <p class="panel-sub">只读当前前台窗口，画面变化时才 OCR。</p>
          </div>
          <span class="pill" :class="status?.running ? 'ok' : ''">{{ status?.running ? '运行中' : '已停止' }}</span>
        </div>
        <div class="status-line">
          <span v-if="status?.engine" class="pill">{{ status.engine }}</span>
          <span v-if="status?.last_captured" class="pill">最近 {{ status.last_captured }}</span>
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
        <p class="small muted" style="margin:12px 0 0">默认排除密码管理器 / 网银 / 登录页；敏感行整行丢弃。</p>
      </div>

      <div class="panel">
        <div class="panel-head">
          <div>
            <h3>窗口排除规则</h3>
            <p class="panel-sub">这些窗口不会被截图读取；内置默认规则之外还可以自己加。</p>
          </div>
          <button class="btn sm" @click="loadExclusions">刷新</button>
        </div>
        <div v-if="exclusions" class="col">
          <div v-if="exclusions.foreground" class="row wrap small muted">
            <span>当前前台：{{ exclusions.foreground.title || '（无标题）' }} · {{ exclusions.foreground.process || '未知进程' }}</span>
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
      </div>

      <div class="panel">
        <div class="panel-head">
          <div><h3>采集状态</h3><p class="panel-sub">最近一次识别的结果与脱敏文本。</p></div>
        </div>
        <div class="config-list">
          <div class="config-row"><span class="config-key">最后状态</span><span class="config-value mono">{{ status?.last_status || '—' }}</span></div>
          <div class="config-row"><span class="config-key">最后片段</span><span class="config-value mono">{{ status?.last_segment || '—' }}</span></div>
        </div>
        <div v-if="status?.error" class="small" style="color:var(--danger);margin-top:8px">{{ status.error }}</div>
        <div v-if="status?.last_text" class="transcript" style="margin-top:10px">{{ status.last_text }}</div>
        <div v-else class="empty" style="padding:24px 10px">
          <span class="empty-icon"><AppIcon name="scan" :size="20" /></span>
          <div class="small">采集到的脱敏文本会显示在这里。</div>
        </div>
      </div>

      <div class="panel">
        <div class="panel-head">
          <div>
            <h3><AppIcon name="mic" :size="15" /> 录音</h3>
            <p class="panel-sub">麦克风或系统回环，本地 Vosk 转写。</p>
          </div>
          <span class="pill" :class="audio.running ? 'ok' : ''">{{ audio.running ? '录音中' : '已停止' }}</span>
        </div>
        <div class="status-line">
          <span v-if="!audio.available" class="pill warn">当前构建未启用 ASR</span>
          <span v-if="audio.last_segment" class="pill">片段 #{{ audio.last_segment }}</span>
        </div>
        <div class="row wrap" style="align-items:flex-end">
          <div class="field grow">
            <label>声音来源</label>
            <select v-model="audioSource" :disabled="audio.running">
              <option value="microphone">麦克风</option>
              <option value="system">系统声音</option>
              <option value="both">麦克风 + 系统</option>
            </select>
          </div>
          <button class="btn primary" :disabled="!!busy || !audio.available || audio.running" @click="startAudio">启动录音</button>
          <button class="btn" :disabled="!!busy || !audio.running" @click="stopAudio">停止</button>
          <button class="btn ghost" :disabled="!!busy" @click="listDevices">设备</button>
        </div>
        <div v-if="devices.length" class="small muted" style="margin-top:8px">设备：{{ devices.join(' · ') }}</div>
        <div v-else-if="deviceError" class="small" style="color:var(--danger);margin-top:8px">{{ deviceError }}</div>
        <div v-if="audio.error" class="small" style="color:var(--danger);margin-top:8px">{{ audio.error }}</div>
        <div v-if="audio.last_text" class="transcript" style="margin-top:10px;max-height:130px">{{ audio.last_text }}</div>
        <div class="row small wrap" style="margin-top:10px">
          <span class="muted">模型：{{ model.state === 'extracting' ? '内嵌解压中…' : model.available ? '已就绪' : model.state === 'error' ? '不可用' : '未下载' }}</span>
          <button v-if="!model.available && model.state !== 'extracting'" class="btn sm" :disabled="busy === 'model'" @click="downloadModel">
            {{ busy === 'model' ? '下载中…' : '下载模型（约 42 MB）' }}
          </button>
        </div>
      </div>

      <div class="panel">
        <div class="panel-head">
          <div>
            <h3><AppIcon name="file" :size="15" /> 文档导入</h3>
            <p class="panel-sub">PDF / DOCX / TXT / Markdown，交给文档阅读 agent。</p>
          </div>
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
          <button class="btn primary" :disabled="!!busy" @click="importDoc(false, false)">立即导入并整合</button>
          <button class="btn" :disabled="!!busy" @click="importDoc(true, false)">留给夜间任务</button>
          <button class="btn ghost" :disabled="!!busy" @click="importDoc(false, true)">强制重跑</button>
        </div>
        <p class="small muted" style="margin:10px 0 0">按脱敏文本 sha256 去重；失败文档会由夜间任务自动重试。</p>
      </div>
    </div>

    <section class="section panel">
      <div class="panel-head">
        <div>
          <h3><AppIcon name="settings" :size="15" /> 当前配置</h3>
          <p class="panel-sub">数据库、LLM、语音模型与 OCR 引擎的就绪状态。</p>
        </div>
        <button class="btn ghost sm" @click="openEngineDir"><AppIcon name="folder" :size="13" /> 引擎目录</button>
      </div>
      <div class="config-list">
        <div class="config-row"><span class="config-key">数据库</span><span class="config-value mono">{{ config?.db_path }}</span></div>
        <div class="config-row">
          <span class="config-key">云端 LLM</span>
          <span class="config-value mono">{{ config?.has_key ? config.model : '未配置（在「概览 → 设置与数据」填写）' }}</span>
        </div>
        <div class="config-row">
          <span class="config-key">语音模型</span>
          <span class="config-value mono">{{ model.state === 'extracting' ? '解压中…' : model.available ? (model.embedded ? '已就绪（内嵌）' : '已就绪') : model.state === 'error' ? '不可用' : '未下载' }}</span>
        </div>
        <div class="config-row">
          <span class="config-key">OCR</span>
          <span class="config-value mono">{{ config?.ocr_ready ? (config.ocr.engine === 'windows' ? 'Windows 系统 OCR' : config.ocr.engine) : config?.windows_ready ? 'Windows 系统 OCR 可用' : '未就绪' }}</span>
        </div>
      </div>

      <div v-if="!config?.ocr_ready" class="deploy-box" style="margin-top:12px">
        <div class="small" style="color:#7d5a1f">
          <template v-if="config?.windows_ready">未部署本地引擎；已自动改用 Windows 系统 OCR，可直接采集。需要更高精度时，把引擎放入：</template>
          <template v-else>未部署本地引擎，系统 OCR 也不可用。请放入引擎目录，或运行 <span class="mono">amc ocr --install</span>：</template>
        </div>
        <div class="mono small" style="margin:6px 0;word-break:break-all">{{ config?.engines_dir }}</div>
        <div class="row wrap">
          <button class="btn primary sm" :disabled="deploy.busy" @click="deployEngine('rapid')">下载并部署 Rapid（约 70 MB）</button>
          <button class="btn sm" :disabled="deploy.busy" @click="deployEngine('paddle')">Paddle（约 88 MB）</button>
          <button class="btn sm" :disabled="deploy.busy" @click="deployFromFile('rapid')">从本地包安装</button>
          <button class="btn ghost sm" :disabled="!!busy || deploy.busy" @click="checkOCR">重新检查</button>
        </div>
        <div v-if="deploy.busy" class="small" style="margin-top:6px">
          部署 {{ deploy.engine }}：{{ deploy.stage === 'extract' ? '解压中…' : '下载 ' + deploy.percent + '%' }}
        </div>
        <p class="small muted" style="margin:6px 0 0">
          下载默认走 GitHub 加速镜像，失败自动回退官方源；直连慢时可用
          <span class="mono">amc ocr --install --rapid-from &lt;Umi-OCR 插件目录&gt;</span>。
        </p>
      </div>
    </section>
  </div>
</template>