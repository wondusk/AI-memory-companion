<script setup>
import { inject, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { api, formatError } from '../api'

const notify = inject('notify')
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
  <div>
    <div class="page-title">
      <h1>采集</h1>
      <span class="sub">本地 OCR · 截图只在内存</span>
    </div>

    <div class="grid cols-2">
      <div class="card">
        <h3>屏幕读取</h3>
        <div class="row wrap" style="margin-bottom:10px">
          <span class="pill" :class="status?.running ? 'ok' : ''">{{ status?.running ? '运行中' : '已停止' }}</span>
          <span v-if="status?.engine" class="pill">{{ status.engine }}</span>
          <span v-if="status?.last_captured" class="pill">最近 {{ status.last_captured }}</span>
        </div>
        <div class="row">
          <div class="field grow">
            <label>OCR 引擎</label>
            <select v-model="opts.engine">
              <option value="auto">自动</option><option value="paddle">Paddle</option><option value="rapid">Rapid</option><option value="windows">Windows 系统 OCR</option><option value="umi">Umi HTTP</option>
            </select>
          </div>
          <div class="field" style="width:100px"><label>间隔（秒）</label><input v-model.number="opts.interval" type="number" min="1" /></div>
        </div>
        <div class="row wrap small" style="margin:8px 0">
          <label class="row" style="gap:5px"><input type="checkbox" v-model="opts.dry_run" style="width:auto" /> 只识别不写库</label>
          <label class="row" style="gap:5px"><input type="checkbox" v-model="opts.no_mkldnn" style="width:auto" /> 禁用 mkldnn</label>
        </div>
        <div class="row wrap">
          <button class="primary" :disabled="!!busy || status?.running" @click="start">启动</button>
          <button :disabled="!!busy || !status?.running" @click="stop">停止</button>
          <button :disabled="!!busy" @click="shot">手动截图</button>
          <button class="ghost" :disabled="!!busy" @click="checkOCR">检查 OCR</button>
        </div>
        <p class="small muted" style="margin-bottom:0">默认只读当前前台窗口，排除密码管理器 / 网银 / 登录页；敏感行整行丢弃。</p>
      </div>

      <div class="card">
        <h3>采集状态</h3>
        <div class="col">
          <div class="row between small"><span class="muted">最后状态</span><span class="mono">{{ status?.last_status || '—' }}</span></div>
          <div class="row between small"><span class="muted">最后片段</span><span class="mono">{{ status?.last_segment || '—' }}</span></div>
          <div v-if="status?.error" class="small" style="color:var(--danger)">{{ status.error }}</div>
          <div v-if="status?.last_text" class="pet-answer" style="max-height:180px;overflow:auto">{{ status.last_text }}</div>
          <div v-else class="small muted">采集到的脱敏文本会显示在这里。</div>
        </div>
      </div>
    </div>

    <div class="section">
      <div class="card">
        <h3>录音（麦克风）</h3>
        <div class="row wrap">
          <span class="pill" :class="audio.running ? 'ok' : ''">{{ audio.running ? '录音中' : '已停止' }}</span>
          <span v-if="!audio.available" class="pill warn">当前构建未启用 ASR</span>
          <span v-if="audio.last_segment" class="pill">片段 #{{ audio.last_segment }}</span>
        </div>
        <div class="row wrap" style="margin-top:10px">
          <select v-model="audioSource" style="width:150px" :disabled="audio.running">
            <option value="microphone">麦克风</option>
            <option value="system">系统声音</option>
            <option value="both">麦克风 + 系统</option>
          </select>
          <button class="primary" :disabled="!!busy || !audio.available || audio.running" @click="startAudio">启动录音</button>
          <button :disabled="!!busy || !audio.running" @click="stopAudio">停止</button>
          <button class="ghost" :disabled="!!busy" @click="listDevices">查看音频设备</button>
        </div>
        <div v-if="devices.length" class="small muted" style="margin-top:8px">
          设备：{{ devices.join(' · ') }}
        </div>
        <div v-else-if="deviceError" class="small" style="color:var(--danger);margin-top:8px">{{ deviceError }}</div>
        <div v-if="audio.error" class="small" style="color:var(--danger);margin-top:8px">{{ audio.error }}</div>
        <div v-if="audio.last_text" class="pet-answer" style="max-height:140px;overflow:auto;margin-top:8px">{{ audio.last_text }}</div>
        <p class="small muted" style="margin-bottom:0">Vosk 本地转写，音频只在内存；需以 <span class="mono">-tags vosk</span> 构建并准备模型。</p>
        <div class="row small" style="margin-top:8px">
          <span class="muted">模型：{{ model.state === 'extracting' ? '内嵌解压中…' : model.available ? '已就绪' : model.state === 'error' ? '不可用' : '未下载' }}</span>
          <button v-if="!model.available && model.state !== 'extracting'" :disabled="busy === 'model'" @click="downloadModel">
            {{ busy === 'model' ? '下载中…' : '下载模型（约 42 MB）' }}
          </button>
        </div>
      </div>
    </div>

    <div class="section">
      <div class="card">
        <h3>文档导入</h3>
        <div class="row wrap">
          <input v-model="docPath" class="grow" placeholder="选择 PDF / DOCX / TXT / Markdown" />
          <button @click="pick">选择文件</button>
          <input v-model="docDate" type="date" style="width:150px" />
        </div>
        <div class="row wrap" style="margin-top:10px">
          <button class="primary" :disabled="!!busy" @click="importDoc(false, false)">立即导入并整合</button>
          <button :disabled="!!busy" @click="importDoc(true, false)">留给夜间任务</button>
          <button :disabled="!!busy" @click="importDoc(false, true)">强制重跑</button>
        </div>
        <p class="small muted" style="margin-bottom:0">文档按脱敏文本 sha256 去重；超过 3 次失败的文档可强制重跑。</p>
      </div>
    </div>

    <div class="section">
      <div class="card">
        <h3>当前配置</h3>
        <div class="col small">
          <div class="row between"><span class="muted">数据库</span><span class="mono">{{ config?.db_path }}</span></div>
          <div class="row between">
            <span class="muted">云端 LLM</span>
            <span class="mono">{{ config?.has_key ? config.model : '未配置（在「概览 → API Key」填写）' }}</span>
          </div>
          <div class="row between">
            <span class="muted">语音模型</span>
            <span class="mono">{{ model.state === 'extracting' ? '解压中…' : model.available ? (model.embedded ? '已就绪（内嵌）' : '已就绪') : model.state === 'error' ? '不可用' : '未下载' }}</span>
          </div>
          <div class="row between">
            <span class="muted">OCR</span>
            <span class="mono">{{ config?.ocr_ready ? (config.ocr.engine === 'windows' ? 'Windows 系统 OCR' : config.ocr.engine) : config?.windows_ready ? 'Windows 系统 OCR 可用' : '未就绪' }}</span>
          </div>
          <div v-if="!config?.ocr_ready" class="small" style="color:var(--warn)">
            <div v-if="config?.windows_ready">
              未部署本地引擎；已自动改用 Windows 系统 OCR，可直接采集。需要更高精度时，把 PaddleOCR-json / RapidOCR-json 放入：
            </div>
            <div v-else>未部署本地引擎，系统 OCR 也不可用。请放入引擎目录，或运行 amc ocr --install：</div>
            <div class="mono" style="margin:6px 0;word-break:break-all">{{ config?.engines_dir }}</div>
            <div class="row wrap">
              <button class="primary" :disabled="deploy.busy" @click="deployEngine('rapid')">下载并部署 Rapid（约 70 MB）</button>
              <button :disabled="deploy.busy" @click="deployEngine('paddle')">Paddle（约 88 MB）</button>
              <button class="ghost" :disabled="deploy.busy" @click="deployFromFile('rapid')">从本地包安装</button>
              <button class="ghost" @click="openEngineDir">打开引擎目录</button>
              <button class="ghost" :disabled="!!busy || deploy.busy" @click="checkOCR">重新检查</button>
            </div>
            <div v-if="deploy.busy" class="small" style="margin-top:4px">
              部署 {{ deploy.engine }}：{{ deploy.stage === 'extract' ? '解压中…' : '下载 ' + deploy.percent + '%' }}
            </div>
            <p class="small muted" style="margin:4px 0 0">
              下载默认走 GitHub 加速镜像（gh-proxy / ghfast），失败自动回退官方源；直连慢时也可用
              <span class="mono">amc ocr --install --rapid-from &lt;Umi-OCR 插件目录&gt;</span> 从本地复制。
            </p>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>