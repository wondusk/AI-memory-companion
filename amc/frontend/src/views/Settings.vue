<script setup>
import { computed, inject, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api, formatError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'
import { MODULE_DEFS } from '../modules'

const notify = inject('notify')
const confirm = inject('confirm')
const navigate = inject('navigate', null)
const themePref = inject('themePref')
const setTheme = inject('setTheme')
const colorMode = inject('colorMode')
const setColorMode = inject('setColorMode')
const glass = inject('glass')
const setGlass = inject('setGlass')
const radius = inject('radius')
const setRadius = inject('setRadius')
const modules = inject('modules', null)
const setModule = inject('setModule', null)

const moduleDefs = MODULE_DEFS

// 分区收敛为 6 个；旧深链（api / preferences）自动映射到合并后的分区。
const sections = [
  { key: 'appearance', label: '外观', icon: 'sun' },
  { key: 'models', label: '模型与连接', icon: 'chip' },
  { key: 'automation', label: '自动化与提醒', icon: 'clock' },
  { key: 'feeds', label: '信息源与偏好', icon: 'spark' },
  { key: 'data', label: '数据与备份', icon: 'folder' },
  { key: 'about', label: '关于与更新', icon: 'spark' },
]
const SECTION_ALIAS = { api: 'models', preferences: 'feeds' }
const active = ref('appearance')
const settingsSection = inject('settingsSection', null)
watch(settingsSection, (v) => {
  const key = SECTION_ALIAS[v] || v
  if (key && sections.some((s) => s.key === key)) {
    active.value = key
    settingsSection.value = ''
  }
}, { immediate: true })

const models = ref([])
const modelsLoading = ref(false)
const modelBusy = ref('')
let modelTimer = null
let viewActive = true
const embedStatus = ref(null)
const deploy = reactive({ busy: false, engine: '', stage: '', percent: 0 })

const config = ref(null)
const settings = reactive({
  nightly_enabled: true, nightly_time: '22:00', todo_notify: true,
  update_check: true, semantic_search: true,
  reminder_enabled: true, reminder_morning: '09:00', reminder_evening: '20:00',
  feed_enabled: false, feed_brief_time: '08:30', feed_daily_push: true, feed_use_interest: true,
  interest_topics: [], blocked_topics: [],
  hot_enabled: true, hot_interval_hours: 2,
  chat_auto_enabled: false, chat_auto_time: '09:00', chat_auto_targets: [], chat_auto_use_ai: true, chat_auto_write: false, speech_correct: true,
  cleanup_policy: 'off', cleanup_targets: ['logs', 'backups'],
  disable_gpu: false, hotkey: 'Ctrl+Alt+E',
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
const webdav = reactive({ url: '', username: '', password: '', hasPassword: false })
const webdavBusy = ref('')
const webdavTested = ref('')
const webdavFiles = ref([])
const backupPass = ref('')
const backupUsePass = ref(false)
const autoBackupStatus = ref({ configured: false })
const autoBackupStatusText = computed(() => {
  const s = autoBackupStatus.value || {}
  if (s.error) return `已保存的口令无法解密，自动备份已停止：${s.error}（请重新保存口令）`
  return s.configured ? '已配置：每日自动备份输出加密 .amcbackup' : '未配置：每日自动备份为明文 zip'
})

const appVer = ref('')
const installed = ref(false)
const updateInfo = ref(null)
const updateText = ref('')
const updating = ref(false)

const themes = [
  { key: 'sage', label: '鼠尾草', desc: '沉静的绿' },
  { key: 'sky', label: '晴空蓝', desc: '清透的蓝' },
  { key: 'rose', label: '浅蔷薇', desc: '柔和的粉' },
  { key: 'sand', label: '暖麦色', desc: '温暖的土' },
  { key: 'lavender', label: '浅薰衣草', desc: '淡雅的紫' },
  { key: 'mint', label: '清薄荷', desc: '清爽的绿' },
  { key: 'apricot', label: '杏子橙', desc: '明快的橙' },
  { key: 'ice', label: '冰川蓝', desc: '冷静的蓝' },
  { key: 'pearl', label: '珍珠灰', desc: '中性的灰' },
  { key: 'peach', label: '蜜桃粉', desc: '温润的粉' },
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
  if (!viewActive) return
  const wasExtracting = models.value.some(m => m.state === 'extracting')
  modelsLoading.value = true
  try {
    const next = (await api.modelCenter()) || []
    if (!viewActive) return
    models.value = next
    if (modelTimer) { clearTimeout(modelTimer); modelTimer = null }
    const extracting = next.some(m => m.state === 'extracting')
    if (extracting) {
      modelTimer = setTimeout(refreshModels, 2500)
    } else if (wasExtracting && viewActive) {
      // 解压期间不反复扫盘，只在完成时统计一次。
      await loadStorage()
    }
  } catch (err) {
    if (viewActive) notify(formatError(err), 'error')
  } finally {
    if (viewActive) modelsLoading.value = false
  }
}

async function refreshModelsAndStorage() {
  await refreshModels()
  await loadStorage()
}

const storage = ref([])
const storageBusy = ref('')
const storageTotal = computed(() => storage.value.reduce((sum, s) => sum + (s.bytes || 0), 0))
const visibleStorage = computed(() => storage.value.filter((s) => !(s.key === 'legacy' && !s.bytes)))
const legacyEntry = computed(() => storage.value.find((s) => s.key === 'legacy'))

async function loadStorage() {
  try {
    storage.value = (await api.storageAudit()) || []
  } catch (_) {}
}

async function cleanLegacy() {
  const e = legacyEntry.value
  if (!e || !e.bytes) return
  if (!(await confirm({
    title: '清理旧版本安装文件',
    message: `将删除 ${e.files} 个升级前的 amc.exe 备份（${fmtBytes(e.bytes)}）。当前版本、数据与设置不受影响。`,
    confirmText: '删除',
    danger: true,
  }))) return
  storageBusy.value = 'legacy'
  try {
    const freed = await api.cleanStorage(['legacy'])
    notify(freed > 0 ? `已释放 ${fmtBytes(freed)}` : '没有可清理的旧版本文件', 'ok')
    await loadStorage()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    storageBusy.value = ''
  }
}

async function cleanStorage() {
  storageBusy.value = 'clean'
  try {
    const freed = await api.cleanStorage(['logs', 'backups'])
    notify(freed > 0 ? `已释放 ${fmtBytes(freed)}` : '没有可清理的旧文件', 'ok')
    await refreshModelsAndStorage()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    storageBusy.value = ''
  }
}

async function loadEmbedStatus() {
  try {
    embedStatus.value = await api.embedStatus()
  } catch (_) {}
}

async function refreshAll() {
  try {
    const [cfg, s] = await Promise.all([api.config(), api.settings()])
    config.value = cfg
    if (s) Object.assign(settings, s)
    syncPrefForm()
    syncChatAutoForm()
    if (config.value) {
      if (!keyTouched.model && !keyForm.model) keyForm.model = config.value.model || ''
      if (!keyTouched.base_url && !keyForm.base_url) keyForm.base_url = config.value.base_url || ''
    }
    const [ks, usg, hist, health, boot, docsR, logsR, ver, inst] = await Promise.all([
      api.keyStorage().catch(() => null),
      api.usage().catch(() => null),
      api.usageHistory(7).catch(() => []),
      api.dbHealth().catch(() => ({ ok: true, error: '' })),
      api.autostart().catch(() => null),
      api.documents(),
      api.logs(120),
      api.appVersion().catch(() => ''),
      api.isInstalled().catch(() => false),
    ])
    keyStorage.value = ks
    usage.value = usg
    usageDays.value = hist || []
    dbHealth.value = health || { ok: true, error: '' }
    if (boot) autostart.value = !!boot.enabled
    docs.value = docsR || []
    logs.value = logsR || []
    appVer.value = ver
    installed.value = !!inst
  } catch (err) {
    notify(formatError(err), 'error')
  }
  await Promise.all([refreshModels(), loadEmbedStatus()])
  await loadStorage()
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
    await loadStorage()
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
    await refreshModelsAndStorage()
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
    await refreshModelsAndStorage()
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
    await refreshModelsAndStorage()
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
    await refreshModelsAndStorage()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    modelBusy.value = ''
  }
}

async function savePrefs(extra = {}) {
  try {
    const saved = await api.saveSettings({ ...settings, ...extra })
    if (saved) Object.assign(settings, saved)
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

// ===== 聊天日报（微信/QQ 定时分析）=====
const chatAutoTargets = ref('')
const chatAutoRunning = ref(false)

function syncChatAutoForm() {
  chatAutoTargets.value = (settings.chat_auto_targets || []).join('\n')
}

async function saveChatAuto() {
  settings.chat_auto_targets = String(chatAutoTargets.value || '')
    .split('\n')
    .map((x) => x.trim())
    .filter(Boolean)
  await savePrefs()
}

async function runChatAutoNow() {
  chatAutoRunning.value = true
  try {
    const r = await api.chatAutoRun()
    const n = (r?.sessions || []).reduce((sum, x) => sum + (x.new_items || 0), 0)
    const warnings = (r?.warnings || []).concat((r?.sessions || []).filter((x) => x.warning).map((x) => `${x.session}：${x.warning}`))
    if (n > 0) notify(`分析完成：发现 ${n} 条新内容`, 'ok')
    else notify('分析完成：没有新的高价值内容', 'error')
    if (warnings.length) notify(warnings[0], 'error')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    chatAutoRunning.value = false
  }
}

// ===== 信息源 =====
const feeds = ref([])
const feedHealth = ref([])
const feedForm = reactive({ kind: 'rss', name: '', url: '', min_score: 0.6, daily_cap: 30 })
const feedTesting = ref(false)
const feedTestResult = ref(null)
const feedBusy = ref('')
const feedRunning = ref(false)
const catalog = ref({ presets: [], routes: [] })
const catalogCategory = ref('')
const presetBusy = ref('')
const rsshub = reactive({ instance: '', route: '', params: {} })
const rsshubResult = ref(null)
const rsshubTesting = ref(false)
const rsshubOpen = ref(false)
const filters = ref({})
const filterOpen = ref({})

// 推荐偏好：关心/不关心主题用逗号或换行分隔
const prefForm = reactive({ interest: '', blocked: '' })
const mutedFeed = ref([])
const mutedHot = ref([])

function topicsToText(list) {
  return (Array.isArray(list) ? list : []).join('\n')
}
function textToTopics(text) {
  return String(text || '')
    .split(/[,，、\n]/)
    .map((s) => s.trim())
    .filter(Boolean)
}
function syncPrefForm() {
  prefForm.interest = topicsToText(settings.interest_topics)
  prefForm.blocked = topicsToText(settings.blocked_topics)
}
async function savePreference() {
  settings.interest_topics = textToTopics(prefForm.interest)
  settings.blocked_topics = textToTopics(prefForm.blocked)
  try {
    const saved = await api.saveSettings({ ...settings })
    if (saved) Object.assign(settings, saved)
    syncPrefForm()
    notify('推荐偏好已保存，下次打分生效', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}
async function loadMuted() {
  mutedFeed.value = (await api.mutedList('feed').catch(() => [])) || []
  mutedHot.value = (await api.mutedList('hot').catch(() => [])) || []
}
async function restoreMuted(kind, ref) {
  try {
    await api.restoreMuted(kind, ref)
    notify('已恢复', 'ok')
    await loadMuted()
    if (kind === 'feed') await loadFeeds()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

const rsshubTemplates = computed(() => catalog.value.routes || [])
const currentRoute = computed(() => rsshubTemplates.value.find((r) => r.route === rsshub.route))
const routeParams = computed(() => currentRoute.value?.params || [])

function keyPlaceholder(name) {
  return name === 'uid' ? '账号 / 用户 UID' : name
}

const routePath = computed(() => {
  if (!rsshub.route) return ''
  return rsshub.route.replace(/:([A-Za-z_]+)/g, (m, name) => {
    const v = (rsshub.params?.[name] || '').trim()
    return v || m
  })
})

const missingParams = computed(() => {
  if (!rsshub.route) return []
  return routeParams.value.filter((n) => !(rsshub.params?.[n] || '').trim())
})

const builtURL = computed(() => {
  const inst = rsshub.instance.trim().replace(/\/+$/, '')
  if (!inst || !routePath.value) return ''
  return inst + (routePath.value.startsWith('/') ? routePath.value : '/' + routePath.value)
})

const presetCategories = computed(() => [...new Set((catalog.value.presets || []).map((p) => p.category))])

const presetGroups = computed(() => {
  const groups = []
  for (const p of catalog.value.presets || []) {
    let g = groups.find((x) => x.name === p.category)
    if (!g) { g = { name: p.category, items: [] }; groups.push(g) }
    g.items.push(p)
  }
  if (catalogCategory.value) return groups.filter((g) => g.name === catalogCategory.value)
  return groups
})

const addedURLs = computed(() => new Set(feeds.value.map((f) => f.url)))

function goHot() {
  if (navigate) navigate('hot')
}

async function loadFeeds() {
  try {
    const [list, health, cat] = await Promise.all([
      api.feeds().catch(() => []),
      api.feedStatus().catch(() => []),
      api.feedCatalog().catch(() => null),
    ])
    feeds.value = list || []
    feedHealth.value = health || []
    if (cat) catalog.value = cat
    const f = await api.feedFilters().catch(() => [])
    const map = {}
    for (const x of f || []) map[x.feed_id] = x
    filters.value = map
  } catch (_) { /* 绑定未就绪时静默 */ }
}

async function addPreset(preset) {
  presetBusy.value = preset.url
  try {
    const res = await api.addPresetFeed(preset)
    if (res && res.ok === false) {
      notify(`「${preset.name}」暂时抓不到：${res.error}`, 'error')
    } else {
      notify(`已添加「${preset.name}」`, 'ok')
    }
    await loadFeeds()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    presetBusy.value = ''
  }
}

async function testRSSHub() {
  if (!rsshub.instance.trim()) { notify('请先填写 RSSHub 实例地址', 'error'); return }
  if (!rsshub.route) { notify('请选择要订阅的平台路由', 'error'); return }
  if (missingParams.value.length) {
    notify(`请先填写：${missingParams.value.map(keyPlaceholder).join('、')}`, 'error')
    return
  }
  rsshubTesting.value = true
  rsshubResult.value = null
  try {
    rsshubResult.value = await api.testFeed('rss', builtURL.value, '')
    if (rsshubResult.value && rsshubResult.value.ok === false) {
      rsshubResult.value.error = friendlyFeedError(rsshubResult.value.error, rsshub.instance.trim())
    }
  } catch (err) {
    rsshubResult.value = { ok: false, error: formatError(err) }
  } finally {
    rsshubTesting.value = false
  }
}

function friendlyFeedError(msg, instance) {
  const text = String(msg || '')
  if (/connection refused|actively refused|ECONNREFUSED|dial tcp/i.test(text) && /127\.0\.0\.1|localhost/i.test(instance)) {
    return `连不上本地实例 ${instance}。请确认 RSSHub 已经启动（docker run -d -p 1200:1200 diygod/rsshub），或者换一个可用实例地址。`
  }
  if (/context deadline exceeded|timeout|Client\.Timeout/i.test(text)) {
    return '实例响应超时：可能网络不通或实例负载过高，可换一个实例或稍后重试。'
  }
  if (/HTTP 503/.test(text)) {
    return '实例返回 503：这个路由需要完整浏览器或登录态，建议自建 RSSHub 实例。'
  }
  if (/HTTP 404/.test(text)) {
    return '实例返回 404：路由不存在或该实例不支持这个平台。'
  }
  return text
}

async function addRSSHub() {
  if (!rsshubResult.value?.ok) { notify('请先检测通过再添加', 'error'); return }
  const label = currentRoute.value?.label || 'RSSHub'
  const suffix = routeParams.value.map((n) => (rsshub.params?.[n] || '').trim()).filter(Boolean).join(' ')
  const name = suffix ? `${label} ${suffix}` : label
  rsshubTesting.value = true
  try {
    const res = await api.addPresetFeed({ name, url: builtURL.value, kind: 'rss' })
    if (res && res.ok === false) notify(`添加失败：${res.error}`, 'error')
    else notify(`已添加「${name}」`, 'ok')
    rsshubResult.value = null
    rsshub.params = {}
    await loadFeeds()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    rsshubTesting.value = false
  }
}

function healthOf(id) {
  return feedHealth.value.find((h) => h.feed_id === id) || null
}

async function testFeed() {
  if (!feedForm.url.trim()) { notify('请填写源地址', 'error'); return }
  feedTesting.value = true
  feedTestResult.value = null
  try {
    feedTestResult.value = await api.testFeed('rss', feedForm.url.trim(), '')
  } catch (err) {
    feedTestResult.value = { ok: false, error: formatError(err) }
  } finally {
    feedTesting.value = false
  }
}

async function addFeed() {
  if (!feedTestResult.value?.ok) { notify('请先检测通过再添加', 'error'); return }
  feedBusy.value = 'add'
  try {
    await api.createFeed({ ...feedForm, kind: 'rss', enabled: true })
    notify('已添加订阅源', 'ok')
    feedForm.name = ''
    feedForm.url = ''
    feedTestResult.value = null
    await loadFeeds()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    feedBusy.value = ''
  }
}

async function toggleFeed(f) {
  feedBusy.value = 'toggle-' + f.id
  try {
    await api.updateFeed({ ...f, enabled: !f.enabled })
    await loadFeeds()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    feedBusy.value = ''
  }
}

async function setFeedThreshold(f, value) {
  const v = Number(value)
  if (Number.isNaN(v)) return
  try {
    await api.updateFeed({ ...f, min_score: v })
    await loadFeeds()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function saveFilter(f, kind, value) {
  const cur = filters.value[f.id] || { keywords: [], blocked: [] }
  const list = String(value || '').split(/[,，\n]/).map((x) => x.trim()).filter(Boolean)
  const keywords = kind === 'keywords' ? list : (cur.keywords || [])
  const blocked = kind === 'blocked' ? list : (cur.blocked || [])
  try {
    await api.setFeedFilter(f.id, keywords, blocked)
    filters.value = { ...filters.value, [f.id]: { ...cur, feed_id: f.id, keywords, blocked } }
    notify('过滤规则已保存', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function removeFeed(f) {
  const ok = await confirm({
    title: '删除订阅源',
    message: `删除「${f.name}」及其已抓取的条目？已存入记忆库的内容不受影响。`,
    confirmText: '删除',
    danger: true,
  })
  if (!ok) return
  try {
    await api.deleteFeed(f.id)
    notify('已删除', 'ok')
    await loadFeeds()
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function runFeedNow() {
  feedRunning.value = true
  try {
    const r = await api.runFeed()
    const parts = []
    if (r?.inserted) parts.push(`新增 ${r.inserted} 条`)
    if (r?.shown) parts.push(`精选 ${r.shown} 条`)
    notify(parts.length ? '抓取完成：' + parts.join('，') : '抓取完成，暂无新内容', 'ok')
    if (r?.errors?.length) notify(r.errors[0], 'error')
    await loadFeeds()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    feedRunning.value = false
  }
}

async function saveFeedPrefs() {
  await savePrefs()
  await loadFeeds()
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

async function loadWebDAV() {
  try {
    const w = await api.getWebDAV()
    webdav.url = w?.url || ''
    webdav.username = w?.username || ''
    webdav.password = ''
    webdav.hasPassword = !!w?.has_password
  } catch { /* 忽略 */ }
}

async function saveWebDAV() {
  webdavBusy.value = 'save'
  try {
    const w = await api.saveWebDAV(webdav.url, webdav.username, webdav.password)
    webdav.hasPassword = !!w?.has_password
    webdav.password = ''
    notify('WebDAV 配置已保存', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    webdavBusy.value = ''
  }
}

async function clearWebDAVPassword() {
  try {
    const w = await api.clearWebDAVPassword()
    webdav.hasPassword = !!w?.has_password
    notify('已清除 WebDAV 密码', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  }
}

async function testWebDAV() {
  webdavBusy.value = 'test'
  webdavTested.value = ''
  try {
    const ok = await api.testWebDAV()
    webdavTested.value = ok ? '连接成功' : '连接失败'
    notify(ok ? 'WebDAV 连接成功' : 'WebDAV 连接失败', ok ? 'ok' : 'error')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    webdavBusy.value = ''
  }
}

async function uploadWebDAV() {
  // 隐私保护（与后端 UploadBackupWebDAV 双重校验）：未加密备份含整库明文记忆，不允许上传云端。
  if (!backupUsePass.value) {
    notify('出于隐私保护，未加密备份不允许上传云端：请先勾选「口令加密」并填写口令后再上传', 'error')
    return
  }
  webdavBusy.value = 'upload'
  try {
    const res = await api.uploadBackupWebDAV(backupUsePass.value ? backupPass.value : '')
    notify(`已上传到 WebDAV：${res.remote || res.url}（${fmtBytes(res.bytes)}）`, 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    webdavBusy.value = ''
  }
}

async function listWebDAV() {
  webdavBusy.value = 'list'
  try {
    webdavFiles.value = (await api.listWebDAVBackups()) || []
    if (!webdavFiles.value.length) notify('WebDAV 目录里没有备份 zip', 'error')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    webdavBusy.value = ''
  }
}

async function restoreWebDAV(file) {
  if (!(await confirm({
    title: '从 WebDAV 恢复',
    message: `将下载并恢复备份「${file.name}」，覆盖当前记忆库；当前库会先自动备份一份。`,
    confirmText: '下载并恢复',
    danger: true,
  }))) return
  webdavBusy.value = 'restore'
  try {
    const res = await api.restoreFromWebDAV(file.url, file.encrypted ? backupPass.value : '')
    if (res?.warning) notify(res.warning, 'error')
    else notify(`已从 WebDAV 恢复 ${res?.nodes ?? ''} 条记忆，页面即将刷新`, 'ok')
    setTimeout(() => window.location.reload(), 900)
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    webdavBusy.value = ''
  }
}

async function loadBackupPassphraseStatus() {
  try {
    autoBackupStatus.value = (await api.backupPassphraseStatus()) || { configured: false }
  } catch (err) {
    autoBackupStatus.value = { configured: false, error: formatError(err) }
  }
}

async function saveAutoBackupPass() {
  if (!backupPass.value.trim()) {
    notify('请先在上面的输入框填写备份口令', 'error')
    return
  }
  busy.value = 'autopass'
  try {
    await api.setBackupPassphrase(backupPass.value)
    notify('已保存：每日自动备份将生成加密 .amcbackup（口令丢失将无法恢复）', 'ok')
    await loadBackupPassphraseStatus()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function clearAutoBackupPass() {
  if (!(await confirm({
    title: '删除备份口令',
    message: '删除后每日自动备份将回到明文 zip（仍不含 DPAPI 保护下的 API Key）。已生成的加密备份必须用原口令才能恢复。',
    confirmText: '删除口令',
    danger: true,
  }))) return
  busy.value = 'autopass'
  try {
    await api.clearBackupPassphrase()
    notify('已删除备份口令：自动备份恢复为明文 zip', 'ok')
    await loadBackupPassphraseStatus()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function doBackup() {
  if (backupUsePass.value && !backupPass.value.trim()) {
    notify('已勾选加密，请先填写备份口令', 'error')
    return
  }
  busy.value = 'backup'
  try {
    const res = await api.createBackup(backupUsePass.value ? backupPass.value : '')
    if (res?.encrypted) {
      notify(`加密备份完成：${res.path}（口令丢失将无法恢复）`, 'ok')
    } else if (res?.plaintext_key) {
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
    message: '恢复会用备份里的数据库覆盖当前记忆库，当前库会先自动备份一份。若备份是加密的，请在下方填写口令。恢复后页面会自动刷新。',
    confirmText: '选择备份并恢复',
    danger: true,
  }))) return
  busy.value = 'restore'
  try {
    const res = await api.restoreBackup(backupPass.value)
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
  viewActive = true
  refreshAll()
  loadFeeds()
  loadMuted()
  loadWebDAV()
  loadBackupPassphraseStatus()
  if (window.runtime?.EventsOn) window.runtime.EventsOn('ocr-progress', onOCRProgress)
})
onBeforeUnmount(() => {
  viewActive = false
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
              <p class="panel-sub">顶栏的色点或这里的卡片都能即时切换；主题保存在本机。</p>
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
              <div class="small" style="font-weight:700">深浅模式</div>
              <div class="small muted">保留当前配色的色相，只切换浅色/深色。</div>
            </div>
            <div class="tabs" style="margin:0">
              <button class="chip" :class="{ active: colorMode === 'light' }" @click="setColorMode('light')">浅色</button>
              <button class="chip" :class="{ active: colorMode === 'dark' }" @click="setColorMode('dark')">深色</button>
              <button class="chip" :class="{ active: colorMode === 'system' }" @click="setColorMode('system')">跟随系统</button>
            </div>
          </div>
          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">液态玻璃质感</div>
              <div class="small muted">面板半透明并折射背后的壁纸，与 Lumen 一致；关闭回到实心纸面。</div>
            </div>
            <label class="row" style="gap:8px;cursor:pointer">
              <input type="checkbox" :checked="glass" @change="setGlass($event.target.checked)" />
              <span class="small">{{ glass ? '已开启' : '已关闭' }}</span>
            </label>
          </div>
          <div class="field" style="margin-top:14px">
            <label>卡片与按钮圆角 · {{ radius }}px</label>
            <input type="range" min="0" max="28" step="1" :value="radius" @input="setRadius($event.target.value)" />
          </div>
          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">禁用硬件加速</div>
              <div class="small muted">低配或远程桌面可开启：省显存与 GPU 进程内存，动画会略慢；重启应用后生效。</div>
            </div>
            <label class="row" style="gap:8px;cursor:pointer">
              <input v-model="settings.disable_gpu" type="checkbox" @change="savePrefs()" />
              <span class="small">{{ settings.disable_gpu ? '已开启' : '已关闭' }}</span>
            </label>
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

          <div class="divider"></div>
          <div class="panel-head" style="margin-bottom:8px">
            <div>
              <h3>存储占用与清理</h3>
              <p class="panel-sub">数据库、备份、日志与模型的磁盘占用，不含程序本体与卸载器；清理只删除可再生的文件。</p>
            </div>
            <span class="pill mono">{{ fmtBytes(storageTotal) }}</span>
          </div>
          <div v-if="!visibleStorage.length" class="small muted">统计中…</div>
          <table v-else class="table">
            <thead><tr><th>类别</th><th>占用</th><th>文件</th><th>路径</th></tr></thead>
            <tbody>
              <tr v-for="s in visibleStorage" :key="s.key">
                <td>
                  <b>{{ s.label }}</b>
                  <span v-if="s.cleanable" class="pill tiny ok" style="margin-left:6px">可清理</span>
                  <div class="small muted">{{ s.note }}</div>
                </td>
                <td class="mono">{{ fmtBytes(s.bytes) }}</td>
                <td class="mono">{{ s.files }}</td>
                <td class="mono small" :title="s.path" style="max-width:260px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">{{ s.path }}</td>
              </tr>
            </tbody>
          </table>
          <div class="row wrap" style="margin-top:12px;align-items:center">
            <button class="btn primary sm" :disabled="!!storageBusy" @click="cleanStorage">{{ storageBusy ? '清理中…' : '立即清理（日志归档 + 旧自动备份）' }}</button>
            <button v-if="legacyEntry?.bytes" class="btn danger sm" :disabled="!!storageBusy" @click="cleanLegacy">
              {{ storageBusy === 'legacy' ? '清理中…' : '清理旧版本备份（' + fmtBytes(legacyEntry.bytes) + '）' }}
            </button>
            <button class="btn ghost sm" @click="loadStorage"><AppIcon name="refresh" :size="13" /> 重新统计</button>
            <label class="row small" style="gap:6px;margin-left:8px">自动清理
              <select v-model="settings.cleanup_policy" style="width:120px" @change="savePrefs()" aria-label="自动清理策略">
                <option value="off">关闭</option>
                <option value="startup">每次启动</option>
                <option value="daily">每天</option>
                <option value="weekly">每周</option>
              </select>
            </label>
            <span class="small muted">只清理日志归档与超出 7 份的自动备份；手动备份与数据库永不自动删除。</span>
          </div>
        </section>

        <!-- 云端模型（并入「模型与连接」分区） -->
        <section v-if="active === 'models'" class="panel">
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
              <div class="small" style="font-weight:700">全局截图热键</div>
              <div class="small muted">默认 Ctrl+Alt+E；支持 Ctrl / Alt / Shift 与字母、数字、F1–F24。保存后立即生效。</div>
            </div>
            <div class="row" style="gap:8px">
              <input v-model="settings.hotkey" style="width:170px" aria-label="全局截图热键" placeholder="Ctrl+Alt+E" @keyup.enter="savePrefs()" />
              <button class="btn sm" @click="savePrefs()">保存</button>
            </div>
          </div>
          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">聊天日报（微信/QQ）</div>
              <div class="small muted">每天定时分析指定会话并推送汇报；保留「立即分析」手动触发。默认只汇报不写库。</div>
            </div>
            <span class="pill" :class="settings.chat_auto_enabled ? 'ok' : ''">{{ settings.chat_auto_enabled ? '已开启' : '已关闭' }}</span>
          </div>
          <div class="row wrap" style="margin-top:10px">
            <label class="row small" style="gap:6px"><input v-model="settings.chat_auto_enabled" type="checkbox" /> 每天自动分析</label>
            <input v-model="settings.chat_auto_time" type="time" style="width:120px" aria-label="聊天日报时间" />
            <label class="row small" style="gap:6px"><input v-model="settings.chat_auto_use_ai" type="checkbox" /> AI 摘要</label>
            <label class="row small" style="gap:6px"><input v-model="settings.chat_auto_write" type="checkbox" /> 自动入库</label>
            <button class="btn sm" @click="saveChatAuto">保存</button>
            <button class="btn sm ghost" :disabled="chatAutoRunning" @click="runChatAutoNow">
              {{ chatAutoRunning ? '分析中…' : '立即分析' }}
            </button>
          </div>
          <div class="field" style="margin-top:10px">
            <label>要分析的会话（每行一个；可写「微信:群名」「QQ:群号」，不写前缀则两边都找）</label>
            <textarea
              v-model="chatAutoTargets"
              rows="4"
              style="width:100%"
              placeholder="微信:AI 研发群&#10;QQ:123456&#10;家人群"
              aria-label="聊天日报会话列表"
            ></textarea>
          </div>
          <div class="small muted" style="margin-top:6px">
            注意：到点后会自动读取微信/QQ 本地库（与「微信直连 / QQ 直连」同一风险口径；读取不联网，AI 摘要会把所选文本发给模型服务商）。会话名以应用内会话列表显示名为准。
          </div>
          <div class="divider"></div>
          <div class="row between wrap">
            <div>
              <div class="small" style="font-weight:700">语音转写纠错</div>
              <div class="small muted">录音转写时携带最近几句上下文，修正同音字、专业术语与标点。只做保守修改：数字与英文术语必须保留，长度异常即放弃。需已配置云端模型，未配置时自动跳过。</div>
            </div>
            <span class="pill" :class="settings.speech_correct ? 'ok' : ''">{{ settings.speech_correct ? '已开启' : '已关闭' }}</span>
          </div>
          <div class="row wrap" style="margin-top:10px">
            <label class="row small" style="gap:6px"><input v-model="settings.speech_correct" type="checkbox" :disabled="!config?.has_key" /> 转写后成句纠错</label>
            <span v-if="!config?.has_key" class="small muted">未配置 API Key，纠错不可用</span>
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
              <div class="small" style="font-weight:700">热榜自动刷新</div>
              <div class="small muted">定期抓取各平台热榜；具体抓哪些平台在「热榜」页勾选。</div>
            </div>
            <div class="row" style="gap:8px">
              <input v-model="settings.hot_enabled" type="checkbox" style="width:auto" aria-label="热榜自动刷新" />
              <select v-model.number="settings.hot_interval_hours" style="width:100px" aria-label="刷新间隔">
                <option :value="1">每 1 小时</option>
                <option :value="2">每 2 小时</option>
                <option :value="4">每 4 小时</option>
                <option :value="8">每 8 小时</option>
              </select>
              <button class="btn sm" @click="savePrefs()">保存</button>
            </div>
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

        <!-- 信息源 -->
        <section v-if="active === 'feeds'" class="panel">
          <div class="panel-head">
            <div>
              <h3>订阅源</h3>
              <p class="panel-sub">定时的长文来源：抓取后本地脱敏、按重要性打分，认可的内容可存进记忆库。</p>
            </div>
            <span class="pill" :class="settings.feed_enabled ? 'ok' : ''">{{ settings.feed_enabled ? '已开启' : '已关闭' }}</span>
          </div>

          <div class="row between wrap" style="margin-bottom:8px">
            <div>
              <div class="small" style="font-weight:700">模块显示</div>
              <div class="small muted">关闭后侧边栏隐藏对应入口；已存数据与抓取开关不受影响。</div>
            </div>
          </div>
          <div class="row wrap" style="gap:16px;margin-bottom:12px">
            <label v-for="m in moduleDefs" :key="m.key" class="row small" style="gap:6px">
              <input type="checkbox" :checked="modules && modules[m.key] !== false" @change="setModule && setModule(m.key, $event.target.checked)" />
              {{ m.label }}
            </label>
          </div>
          <div class="divider"></div>

          <div class="row wrap" style="gap:10px">
            <label class="row small" style="gap:6px"><input v-model="settings.feed_enabled" type="checkbox" /> 每天自动抓取</label>
            <input v-model="settings.feed_brief_time" type="time" style="width:130px" aria-label="每日精选时间" />
            <label class="row small" style="gap:6px"><input v-model="settings.feed_daily_push" type="checkbox" /> 发送精选通知</label>
            <label class="row small" style="gap:6px"><input v-model="settings.feed_use_interest" type="checkbox" /> 参考兴趣画像</label>
            <button class="btn sm" @click="saveFeedPrefs">保存</button>
            <button class="btn sm ghost" :disabled="feedRunning" @click="runFeedNow">
              {{ feedRunning ? '抓取中…' : '立即抓取' }}
            </button>
          </div>

          <div class="divider"></div>

          <h3 style="margin:0 0 8px">已订阅</h3>
          <div v-if="!feeds.length" class="small muted">还没有订阅源。从下面的「内置源」挑几个，或自己填一个 RSS 地址。</div>
          <div v-for="f in feeds" :key="f.id" class="feed-row">
            <div class="row between wrap" style="gap:10px">
              <div style="min-width:0">
                <div class="row" style="gap:8px">
                  <b class="feed-name">{{ f.name }}</b>
                  <span v-if="healthOf(f.id)" class="pill tiny" :class="healthOf(f.id).status === 'error' ? 'danger' : (healthOf(f.id).stale ? 'warn' : 'ok')">
                    {{ healthOf(f.id).status === 'error' ? '失败' : (healthOf(f.id).stale ? '久未更新' : '正常') }}
                  </span>
                  <span v-if="f.today" class="pill tiny">{{ f.today }} 条今日</span>
                </div>
                <div class="small muted mono" style="word-break:break-all">{{ f.url }}</div>
                <div v-if="f.last_error" class="small" style="color:var(--warn)">⚠ {{ f.last_error }}</div>
              </div>
              <div class="row" style="gap:6px">
                <input type="checkbox" style="width:auto" :aria-label="'启用 ' + f.name" :checked="f.enabled" @change="toggleFeed(f)" />
                <button class="btn sm ghost danger" @click="removeFeed(f)">删除</button>
              </div>
            </div>
            <div class="row wrap" style="gap:10px; margin-top:8px">
              <label class="small muted">阈值 {{ Number(f.min_score).toFixed(2) }}</label>
              <input
                type="range" min="0.3" max="0.95" step="0.05"
                :value="f.min_score" style="width:160px"
                :aria-label="'最低分阈值 ' + f.name"
                @change="setFeedThreshold(f, $event.target.value)"
              />
              <span class="small muted">每日上限 {{ f.daily_cap }}</span>
              <span class="small muted">权重 {{ Number(f.weight).toFixed(2) }}</span>
              <button class="btn sm ghost" @click="filterOpen = { ...filterOpen, [f.id]: !filterOpen[f.id] }">
                {{ filterOpen[f.id] ? '收起过滤' : '关键词过滤' }}
              </button>
            </div>
            <div v-if="filterOpen[f.id]" class="row wrap" style="gap:10px; margin-top:8px">
              <input
                class="input" style="flex:1; min-width:200px"
                :value="(filters[f.id]?.keywords || []).join('，')"
                placeholder="只保留包含这些词的条目（逗号分隔，留空=不过滤）"
                :aria-label="'关键词 ' + f.name"
                @change="saveFilter(f, 'keywords', $event.target.value)"
              />
              <input
                class="input" style="flex:1; min-width:160px"
                :value="(filters[f.id]?.blocked || []).join('，')"
                placeholder="屏蔽词（逗号分隔）"
                :aria-label="'屏蔽词 ' + f.name"
                @change="saveFilter(f, 'blocked', $event.target.value)"
              />
            </div>
          </div>

          <div class="divider"></div>

          <div class="row between wrap" style="gap:10px">
            <div>
              <h3 style="margin:0">内置源</h3>
              <p class="panel-sub" style="margin:4px 0 0">已实测可直接抓取的长文来源，点「添加」即可。</p>
            </div>
            <button class="btn sm ghost" @click="goHot">各平台实时热榜在「热榜」页 →</button>
          </div>
          <div v-if="catalog.presets && catalog.presets.length" class="row wrap" style="gap:6px; margin:10px 0">
            <button class="chip" :class="{ active: !catalogCategory }" @click="catalogCategory = ''">全部</button>
            <button
              v-for="g in presetCategories"
              :key="g"
              class="chip"
              :class="{ active: catalogCategory === g }"
              @click="catalogCategory = g"
            >{{ g }}</button>
          </div>
          <div v-for="group in presetGroups" :key="group.name" class="preset-group">
            <div class="preset-cat">{{ group.name }}</div>
            <div class="preset-list">
              <div v-for="p in group.items" :key="p.url" class="preset-item">
                <div style="min-width:0">
                  <div class="preset-name">{{ p.name }}</div>
                  <div class="small muted">{{ p.desc }}</div>
                </div>
                <button
                  v-if="addedURLs.has(p.url)"
                  class="btn sm ghost" disabled
                >已添加</button>
                <button
                  v-else
                  class="btn sm"
                  :disabled="presetBusy === p.url"
                  @click="addPreset(p)"
                >{{ presetBusy === p.url ? '检测中…' : '添加' }}</button>
              </div>
            </div>
          </div>

          <div class="divider"></div>

          <h3 style="margin:0 0 4px">添加自己的源</h3>
          <p class="panel-sub" style="margin:0 0 10px">填 RSS / Atom 地址，可以是博客、播客或任何支持订阅的站点。</p>
          <div class="col" style="gap:10px">
            <div class="row wrap" style="gap:10px">
              <input v-model="feedForm.name" class="input" style="width:160px" placeholder="显示名（可选）" aria-label="显示名" />
              <input
                v-model="feedForm.url" class="input" style="flex:1; min-width:220px"
                placeholder="https://example.com/feed.xml"
                aria-label="源地址"
              />
              <button class="btn sm ghost" :disabled="feedTesting" @click="testFeed">{{ feedTesting ? '检测中…' : '检测' }}</button>
              <button class="btn sm" :disabled="!feedTestResult?.ok || feedBusy === 'add'" @click="addFeed">添加</button>
            </div>
            <div v-if="feedTestResult" class="small" :style="{ color: feedTestResult.ok ? 'var(--ok-ink)' : 'var(--danger)' }">
              <template v-if="feedTestResult.ok">
                检测通过，找到 {{ feedTestResult.count }} 条<template v-if="feedTestResult.samples?.length">：{{ feedTestResult.samples.join(' / ') }}</template>
              </template>
              <template v-else>检测失败：{{ feedTestResult.error }}</template>
            </div>
          </div>

          <div class="divider"></div>

          <details class="advanced" :open="rsshubOpen" @toggle="rsshubOpen = $event.target.open">
            <summary>
              <span>高级：订阅特定个人账号</span>
              <span class="small muted">需要自建 RSSHub，默认收起</span>
            </summary>
            <p class="panel-sub" style="margin:10px 0">
              B站 UP 主、微博、小红书等个人主页没有原生 RSS。热榜页已经能直接看各平台热门，这里只解决「只想看某一个人的更新」。
              在自己的电脑或 NAS 上跑一个：<span class="mono">docker run -d -p 1200:1200 diygod/rsshub</span>，实例地址填 <span class="mono">http://127.0.0.1:1200</span>。
            </p>
            <div class="col" style="gap:10px">
              <div class="row wrap" style="gap:10px">
                <input
                  v-model="rsshub.instance" class="input" style="flex:1; min-width:240px"
                  placeholder="RSSHub 实例地址，如 http://127.0.0.1:1200" aria-label="RSSHub 实例地址"
                />
                <button class="btn sm ghost" @click="rsshub.instance = 'https://rsshub.liumingye.cn'">填入公共实例</button>
              </div>
              <div class="row wrap" style="gap:10px">
                <select v-model="rsshub.route" style="min-width:200px" aria-label="平台路由">
                  <option value="">选择平台</option>
                  <option v-for="r in rsshubTemplates" :key="r.label" :value="r.route">
                    {{ r.label }}{{ r.needsJS ? '（可能需要浏览器实例）' : '' }}
                  </option>
                </select>
                <template v-for="p in routeParams" :key="p">
                  <input
                    v-model="rsshub.params[p]"
                    class="input" style="width:170px"
                    :placeholder="keyPlaceholder(p)" :aria-label="keyPlaceholder(p)"
                  />
                </template>
                <button class="btn sm ghost" :disabled="rsshubTesting || !builtURL" @click="testRSSHub">
                  {{ rsshubTesting ? '检测中…' : '检测' }}
                </button>
                <button class="btn sm" :disabled="!rsshubResult?.ok" @click="addRSSHub">添加</button>
              </div>
              <div v-if="builtURL" class="small mono muted" style="word-break:break-all">将订阅：{{ builtURL }}</div>
              <div v-if="missingParams.length" class="small" style="color:var(--warn)">
                还需要填写：{{ missingParams.map(keyPlaceholder).join('、') }}
              </div>
              <div v-if="currentRoute" class="small muted">
                {{ currentRoute.hint }}
                <span v-if="currentRoute.needsJS">；该路由在多数公共实例上需要完整浏览器，自建实例更稳。</span>
                <span v-if="currentRoute.needsCookie">；可能需要实例配置登录 Cookie。</span>
              </div>
              <div v-if="rsshubResult" class="small" :style="{ color: rsshubResult.ok ? 'var(--ok-ink)' : 'var(--danger)' }">
                <template v-if="rsshubResult.ok">
                  检测通过，找到 {{ rsshubResult.count }} 条<template v-if="rsshubResult.samples?.length">：{{ rsshubResult.samples.join(' / ') }}</template>
                </template>
                <template v-else>检测失败：{{ rsshubResult.error }}</template>
              </div>
            </div>
          </details>

          <div class="divider"></div>
          <ul class="small muted" style="margin:0; padding-left:18px; line-height:1.8">
            <li>抓取到的正文先在本机脱敏，云端只接收脱敏文本。</li>
            <li>精选默认不进记忆库，只有点「存入记忆库」才会参与复习。</li>
            <li>平台热榜（必应/百度/知乎/B站/头条/抖音/豆瓣）在「热榜」页单独开关，不占用这里的订阅。</li>
          </ul>
        </section>

        <!-- 推荐偏好（并入「信息源与偏好」分区） -->
        <section v-if="active === 'feeds'" class="panel">
          <div class="panel-head">
            <div>
              <h3>推荐偏好</h3>
              <p class="panel-sub">告诉程序你关心什么、不关心什么。热榜与订阅都会按这里的偏好加权排序。</p>
            </div>
          </div>

          <div class="field">
            <label>我关心（每行一个，或逗号分隔）</label>
            <textarea v-model="prefForm.interest" class="input" rows="4"
              placeholder="例如：大模型、SQLite、前端性能（一行一个或逗号分隔）"></textarea>
            <div class="small muted" style="margin-top:4px">命中的内容会加分，排在前面。</div>
          </div>

          <div class="field" style="margin-top:12px">
            <label>我不关心（命中会明显降分）</label>
            <textarea v-model="prefForm.blocked" class="input" rows="4"
              placeholder="例如：明星八卦、彩票、营销号（一行一个或逗号分隔）"></textarea>
          </div>

          <div class="row wrap" style="gap:10px; margin-top:12px">
            <button class="btn primary" @click="savePreference">保存偏好</button>
            <label class="row small" style="gap:6px">
              <input v-model="settings.feed_use_interest" type="checkbox" /> 也参考记忆库兴趣画像
            </label>
          </div>

          <div class="divider"></div>
          <p class="small muted" style="margin:0 0 8px">
            点「有用 / 没用」时，程序会自动学习相关主题：点「没用」的内容可以在下面恢复，不会永久消失。
          </p>
          <div class="row between wrap">
            <b class="small">已静音的订阅条目（{{ mutedFeed.length }}）</b>
          </div>
          <div v-if="!mutedFeed.length" class="small muted">暂无</div>
          <div v-for="m in mutedFeed" :key="m.ref" class="muted-row">
            <span class="muted-title">{{ m.title || ('条目 #' + m.ref) }}</span>
            <button class="btn sm ghost" @click="restoreMuted('feed', m.ref)">恢复</button>
          </div>

          <div class="divider"></div>
          <div class="row between wrap">
            <b class="small">已静音的热榜（{{ mutedHot.length }}）</b>
          </div>
          <div v-if="!mutedHot.length" class="small muted">暂无</div>
          <div v-for="m in mutedHot" :key="m.ref" class="muted-row">
            <span class="muted-title">{{ m.title || m.ref }}</span>
            <button class="btn sm ghost" @click="restoreMuted('hot', m.ref)">恢复</button>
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
            <button class="btn primary sm" :disabled="!!busy" @click="doBackup">{{ busy === 'backup' ? '备份中…' : '生成备份' }}</button>
            <button class="btn danger sm" :disabled="!!busy" @click="restoreBackup">{{ busy === 'restore' ? '恢复中…' : '从备份恢复…' }}</button>
            <button class="btn sm" :disabled="!!busy" @click="doExportMarkdown">{{ busy === 'export' ? '导出中…' : '导出全部 Markdown' }}</button>
            <button class="btn sm" @click="openDataDir"><AppIcon name="folder" :size="13" /> 数据目录</button>
            <button class="btn sm" @click="openLogFile"><AppIcon name="file" :size="13" /> 打开日志</button>
          </div>
          <div class="row wrap" style="margin-top:10px;align-items:center">
            <label class="row small" style="gap:6px">
              <input v-model="backupUsePass" type="checkbox" style="width:auto" aria-label="加密备份" /> 口令加密备份
            </label>
            <input
              v-model="backupPass"
              type="password"
              placeholder="备份口令（Argon2id + AES-256-GCM）"
              autocomplete="new-password"
              :disabled="!backupUsePass"
              style="width:280px"
              aria-label="备份口令"
            />
            <span class="small muted">恢复加密备份、或从 WebDAV 恢复加密包时，用这里的口令。</span>
          </div>
          <div class="row wrap" style="margin-top:10px;align-items:center">
            <button class="btn sm" :disabled="!!busy" @click="saveAutoBackupPass">{{ busy === 'autopass' ? '处理中…' : '让每日自动备份也加密' }}</button>
            <button class="btn sm" :disabled="!!busy || !autoBackupStatus.configured" @click="clearAutoBackupPass">删除已保存的口令</button>
            <span class="small muted">{{ autoBackupStatusText }}</span>
          </div>
          <p class="small muted" style="margin:10px 0 0">每天自动备份一次，保留最近 7 份；Key 已用 DPAPI 加密时备份不含 .env。勾选加密后备份为 .amcbackup，云端副本不含明文记忆，口令丢失将无法恢复。点「让每日自动备份也加密」会把上面的口令用 DPAPI 保护后存在本机（data/backup_key.bin），自动备份即输出 .amcbackup；口令丢失将无法恢复这些备份。</p>
          <div class="divider"></div>
          <div class="panel-head" style="margin-bottom:8px">
            <div><h3>WebDAV 备份上传</h3><p class="panel-sub">填写 WebDAV 地址后，可手动把备份 zip 上传到网盘（坚果云 / Nextcloud / ownCloud 等）。</p></div>
          </div>
          <div class="row wrap" style="align-items:flex-end">
            <div class="field grow" style="min-width:240px">
              <label>WebDAV 地址</label>
              <input v-model="webdav.url" placeholder="https://dav.example.com/remote.php/dav/files/用户名/amc" />
            </div>
            <div class="field" style="width:160px">
              <label>用户名</label>
              <input v-model="webdav.username" placeholder="账号或邮箱" autocomplete="username" />
            </div>
          </div>
          <div class="field" style="margin-top:8px;max-width:320px">
            <label>密码{{ webdav.hasPassword ? '（已保存，留空则不修改）' : '' }}</label>
            <input v-model="webdav.password" type="password" placeholder="应用密码 / 授权码" autocomplete="current-password" />
          </div>
          <div class="row wrap" style="margin-top:12px">
            <button class="btn primary sm" :disabled="!!webdavBusy" @click="saveWebDAV">{{ webdavBusy === 'save' ? '保存中…' : '保存配置' }}</button>
            <button class="btn sm" :disabled="!!webdavBusy || !webdav.url" @click="testWebDAV">{{ webdavBusy === 'test' ? '测试中…' : '测试连接' }}</button>
            <button class="btn sm" :disabled="!!webdavBusy || !webdav.url" @click="uploadWebDAV">{{ webdavBusy === 'upload' ? '上传中…' : '备份并上传' }}</button>
            <button class="btn sm" :disabled="!!webdavBusy || !webdav.url" @click="listWebDAV">{{ webdavBusy === 'list' ? '读取中…' : '从 WebDAV 恢复' }}</button>
            <button v-if="webdav.hasPassword" class="btn ghost sm" @click="clearWebDAVPassword">清除密码</button>
            <span v-if="webdavTested" class="small" :style="{ color: webdavTested === '连接成功' ? 'var(--ok, #3a7)' : 'var(--danger)' }">{{ webdavTested }}</span>
          </div>
          <div v-if="webdavFiles.length" class="col" style="margin-top:10px;gap:6px">
            <div v-for="f in webdavFiles" :key="f.url" class="row between" style="padding:6px 8px;border:1px solid var(--line);border-radius:var(--control-radius)">
              <span class="small grow mono" style="overflow:hidden;text-overflow:ellipsis">{{ f.name }}</span>
              <span v-if="f.encrypted" class="pill tiny">加密</span>
              <span class="small muted" style="margin:0 8px">{{ f.size ? fmtBytes(f.size) : '—' }}</span>
              <button class="btn danger sm" :disabled="!!webdavBusy" @click="restoreWebDAV(f)">{{ webdavBusy === 'restore' ? '恢复中…' : '恢复' }}</button>
            </div>
          </div>
          <p class="small muted" style="margin:8px 0 0">密码用 Windows DPAPI 加密，仅本机当前用户可解；上传走你填写的服务器，不经过第三方。</p>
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
          <div class="row between wrap">
            <div><div class="small" style="font-weight:700">夜间整合报告</div><div class="small muted">每晚整合的明细（新建 / 合并 / 连线 / 警告）。</div></div>
            <button class="btn ghost sm" @click="navigate('reports')"><AppIcon name="file" :size="13" /> 查看报告</button>
          </div>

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
            <button class="btn sm" @click="navigate('guide')"><AppIcon name="book" :size="13" /> 功能说明</button>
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

<style scoped>
.feed-row {
  padding: 10px 0;
  border-bottom: 1px dashed var(--line);
}
.feed-row:last-of-type { border-bottom: none; }
.feed-name { font-size: 13px; }
.pill.tiny { font-size: 11px; padding: 1px 7px; }
.preset-group { margin-bottom: 12px; }
.preset-cat { font-size: 12px; font-weight: 700; color: var(--muted); margin: 8px 0 6px; }
.preset-list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
  gap: 8px;
}
.preset-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 10px;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: var(--surface-2);
}
.preset-name { font-size: 13px; font-weight: 700; }
.notice-box { border: 1px solid var(--line); border-radius: 10px; padding: 10px 12px; background: var(--surface-2); }
.muted-row { display: flex; align-items: center; gap: 8px; padding: 6px 0; border-bottom: 1px dashed var(--line); }
.muted-row:last-child { border-bottom: none; }
.muted-title { flex: 1; min-width: 0; font-size: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.inline-input { width: 240px; display: inline-block; margin-left: 6px; padding: 2px 8px; font-size: 12px; }
.advanced { border: 1px dashed var(--line); border-radius: 10px; padding: 10px 12px; }
.advanced summary { display: flex; align-items: center; gap: 10px; cursor: pointer; font-size: 13px; font-weight: 700; list-style: none; }
.advanced summary::-webkit-details-marker { display: none; }
.advanced summary::before { content: "▸"; color: var(--muted); font-size: 11px; }
.advanced[open] summary::before { content: "▾"; }
</style>