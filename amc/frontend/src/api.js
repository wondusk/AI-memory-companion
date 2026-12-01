// 通过 Wails 注入的 window.go 调用 Go 绑定。
const bridge = () => (window.go && window.go.main && window.go.main.App) || null

async function call(name, ...args) {
  const target = bridge()
  if (!target || typeof target[name] !== 'function') {
    throw new Error('Wails 绑定尚未就绪，请通过桌面程序运行')
  }
  return await target[name](...args)
}

export const api = {
  stats: () => call('GetStats'),
  config: () => call('GetConfig'),
  saveKey: (req) => call('SaveAPIKey', req),
  testLLM: () => call('TestLLM'),
  usage: () => call('GetUsage'),
  keyStorage: () => call('GetKeyStorage'),
  protectKey: () => call('ProtectKeyStorage'),
  removeEncryptedKey: () => call('RemoveEncryptedKey'),
  generateDoc: (req) => call('GenerateDocument', req),
  saveDocument: (name, content) => call('SaveDocument', name, content),
  exportHandwriting: (opt) => call('ExportHandwriting', opt),
  createBackup: () => call('CreateBackup'),
  exportAllMarkdown: () => call('ExportAllMarkdown'),
  autostart: () => call('GetAutostart'),
  setAutostart: (on) => call('SetAutostart', on),
  listNodes: () => call('ListNodes'),
  searchNodes: (query, limit) => call('SearchNodes', query, limit || 200),
  node: (id) => call('GetNode', id),
  updateNode: (req) => call('UpdateNode', req),
  editWithLLM: (id, instruction) => call('EditNodeWithLLM', id, instruction),
  deleteNode: (id) => call('DeleteNode', id),
  archiveNode: (id) => call('ArchiveNode', id),
  restoreNode: (id) => call('RestoreNode', id),
  listArchived: () => call('ListArchivedNodes'),
  graphData: (limit) => call('GraphData', limit || 260),
  reports: (limit) => call('ConsolidationReports', limit || 60),
  screenExclusions: () => call('GetScreenExclusions'),
  addScreenExclusion: (kind, value) => call('AddScreenExclusion', kind, value),
  removeScreenExclusion: (kind, value) => call('RemoveScreenExclusion', kind, value),
  setImportance: (id, level) => call('SetImportance', id, level),
  todayQueue: () => call('TodayQueue'),
  feedback: (id, cardType, feedback) => call('SubmitFeedback', id, cardType, feedback),
  flagCard: (id, reason) => call('FlagCard', id, reason),
  ingest: (text, date, names) => call('IngestText', text, date, names),
  pickDocument: () => call('PickDocument'),
  importDocument: (path, date, deferIt, force) => call('ImportDocument', path, date, deferIt, force),
  nightly: (date, offline) => call('RunNightly', date, offline),
  nightlyLegacy: (date, offline) => call('RunNightlyLegacy', date, offline),
  settings: () => call('GetSettings'),
  saveSettings: (s) => call('SaveSettings', s),
  todoReminders: () => call('TodoReminders'),
  chat: (question) => call('Chat', question),
  resetChat: () => call('ResetChat'),
  applyProposal: (p) => call('ApplyProposal', p),
  startCapture: (opts) => call('StartCapture', opts),
  stopCapture: () => call('StopCapture'),
  captureState: () => call('CaptureState'),
  audioState: () => call('AudioState'),
  modelStatus: () => call('ModelStatus'),
  downloadModel: () => call('DownloadModel'),
  startAudio: (model, source) => call('StartAudio', model || '', source || 'microphone'),
  stopAudio: () => call('StopAudio'),
  manualScreenshot: () => call('ManualScreenshot'),
  checkOCR: () => call('CheckOCR', 'auto', ''),
  documents: () => call('ListDocuments'),
  deleteDocument: (id) => call('DeleteDocument', id),
  archiveDocument: (id, archived) => call('ArchiveDocument', id, archived),
  setMode: (mode) => call('SetWindowMode', mode),
  minimise: () => call('Minimise'),
  hide: () => call('HideWindow'),
  quit: () => call('Quit'),
  appVersion: () => call('AppVersion'),
  isInstalled: () => call('IsInstalled'),
  checkUpdate: () => call('CheckUpdate'),
  downloadAndInstallUpdate: () => call('DownloadAndInstallUpdate'),
  openReleases: () => call('OpenReleases'),
  embedStatus: () => call('EmbedStatus'),
  modelCenter: () => call('ModelCenter'),
  uninstallModel: (kind) => call('UninstallModel', kind),
  installEmbedAssets: () => call('InstallEmbedAssets'),
  backfillEmbeddings: (limit) => call('BackfillEmbeddings', limit || 32),
  demo: () => call('LoadDemo'),
  backfill: (limit, force) => call('BackfillSummaries', limit, force),
  logs: (lines) => call('GetLogs', lines || 80),
  audioDevices: () => call('ListAudioDevices'),
  openDataDir: () => call('OpenDataDir'),
  openEngineDir: () => call('OpenEngineDir'),
  deployEngine: (engine, url, dir) => call('DeployOCREngine', engine, url || '', dir || ''),
  pickEnginePackage: () => call('PickEnginePackage'),
  openLogFile: () => call('OpenLogFile'),
}

export function formatError(err) {
  if (!err) return '未知错误'
  if (typeof err === 'string') return err
  return err.message || String(err)
}