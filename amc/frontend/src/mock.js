// 浏览器预览 / E2E 用的内存 mock：没有 Wails 桥时，用 ?mock=1 打开。
// 不参与桌面运行；只用于 Playwright 与前端单独预览。
const DAY = 86400000

function iso(offset = 0) {
  return new Date(Date.now() + offset * DAY).toISOString().slice(0, 10)
}

function nodes() {
  return [
    { id: 1, type: 'concept', title: '混合检索：语义 + 关键词', summary: '0.6 语义 + 0.4 BM25', importance: 0.82, status: 'active', due_at: iso(1), updated_at: iso(-1) },
    { id: 2, type: 'fact', title: 'Wails 内嵌前端用 go:embed', summary: '构建时打包 dist', importance: 0.6, status: 'active', due_at: '', updated_at: iso(-2) },
    { id: 3, type: 'todo', title: '给聊天读取补持久去重', summary: '用 chat_meta 指纹', importance: 0.9, status: 'active', due_at: iso(0), updated_at: iso(0) },
    { id: 4, type: 'person', title: 'kiming', summary: '协作者', importance: 0.4, status: 'active', due_at: '', updated_at: iso(-3) },
    { id: 5, type: 'event', title: '夜间整合跑通', summary: '22:00 定时', importance: 0.55, status: 'active', due_at: '', updated_at: iso(-4) },
  ]
}

const notifications = [
  { id: 4, kind: 'feed', title: '今日精选', body: '3 条值得读的内容', link: 'feed', created_at: new Date().toISOString(), read_at: '' },
  { id: 3, kind: 'review', title: '今天有记忆要复习', body: '有 5 张卡片到期', link: 'pet', created_at: new Date(Date.now() - 3600e3).toISOString(), read_at: '' },
  { id: 2, kind: 'nightly', title: '夜间整合完成', body: '新建 4 · 合并 2 · 连线 3', link: 'reports', created_at: new Date(Date.now() - 10 * 3600e3).toISOString(), read_at: new Date().toISOString() },
  { id: 1, kind: 'todo', title: '待办提醒', body: '1 项待办已到期', link: 'dashboard', created_at: new Date(Date.now() - 26 * 3600e3).toISOString(), read_at: '' },
]

const settings = {
  nightly_enabled: true, nightly_time: '22:00', todo_notify: true, update_check: true,
  semantic_search: true, reminder_enabled: true, reminder_morning: '09:00', reminder_evening: '20:00',
  feed_enabled: false, feed_brief_time: '08:30', feed_daily_push: true, feed_use_interest: true,
  interest_topics: ['RAG', '记忆'], blocked_topics: [],
  hot_enabled: true, hot_interval_hours: 2,
  chat_auto_enabled: false, chat_auto_time: '09:00', chat_auto_targets: [], chat_auto_use_ai: true, chat_auto_write: false, speech_correct: true,
  cleanup_policy: 'off', cleanup_targets: ['logs', 'backups'],
  hotkey: 'Ctrl+Alt+E',
}

const models = [
  { kind: 'semantic', name: 'bge-small-zh-v1.5', detail: '语义检索（llama.cpp）', ready: true, installed: true, removable: true, embedded: false, bytes: 27 * 1024 * 1024, state: 'ready', path: 'D:/amc/models/bge', note: '本地向量检索' },
  { kind: 'speech', name: 'Vosk 小模型', detail: '语音转写', ready: true, installed: true, removable: true, embedded: true, bytes: 42 * 1024 * 1024, state: 'ready', path: 'D:/amc/models/vosk', note: '内嵌' },
  { kind: 'ocr:rapid', name: 'RapidOCR', detail: '屏幕 OCR', ready: false, installed: false, removable: false, embedded: false, bytes: 0, state: 'missing', path: 'D:/amc/third_party/ocr_engines/rapid', note: '未安装时回退系统 OCR' },
]

const storage = [
  { key: 'db', label: '记忆数据库', path: 'D:/amc/data/memory.db', bytes: 8 * 1024 * 1024, files: 3, cleanable: false, note: '核心数据' },
  { key: 'backups', label: '本地备份', path: 'D:/amc/data/backups', bytes: 12 * 1024 * 1024, files: 7, cleanable: true, note: '自动备份保留 7 份' },
  { key: 'logs', label: '运行日志', path: 'D:/amc/data/app.log', bytes: 300 * 1024, files: 2, cleanable: true, note: '仅排查问题' },
  { key: 'models', label: '模型文件', path: 'D:/amc/models', bytes: 69 * 1024 * 1024, files: 12, cleanable: false, note: '请在模型卡片卸载' },
  { key: 'legacy', label: '旧版本安装文件', path: 'D:/amc', bytes: 0, files: 0, cleanable: true, note: '升级前的 amc.exe 备份' },
]

const fixtures = {
  GetStats: () => ({ nodes: 5, active: 5, due: 1, pending_segments: 0, pending_documents: 0, cards_today: 5, cards_tomorrow: 3, has_llm: true, model: 'deepseek-chat', db_path: 'D:/amc/data/memory.db' }),
  GetConfig: () => ({ has_key: true, model: 'deepseek-chat', base_url: 'https://api.deepseek.com/anthropic', db_path: 'D:/amc/data/memory.db' }),
  GetSettings: () => settings,
  SaveSettings: (s) => Object.assign(settings, s),
  GetUsage: () => ({ calls: 12, input_tokens: 8000, output_tokens: 2000, total_tokens: 10000 }),
  UsageHistory: () => [],
  GetKeyStorage: () => ({ encrypted: true, env_has_token: false }),
  DbHealth: () => ({ ok: true, error: '' }),
  GetWebDAV: () => ({ url: '', username: '', has_password: false }),
  GetAutostart: () => ({ enabled: false }),
  ListNodes: () => nodes(),
  RecentNodes: (limit) => nodes().slice(-((limit || 6))).reverse(),
  SearchNodes: (q) => nodes().filter((n) => n.title.includes(q || '')),
  GetNode: (id) => ({ node: nodes().find((n) => n.id === Number(id)) || nodes()[0], edges: [], segments: [] }),
  GraphData: () => ({ nodes: nodes(), edges: [], total: 5 }),
  ConsolidationReports: () => ({
    rows: [{ date: iso(0), created_at: new Date().toISOString(), report: { mode: 'agentic', segments_processed: 8, created: 4, merged: 2, linked: 3, ignored: 1, warnings: [], node_ids: [1, 2, 3] } }],
    stats: { days: 1, segments: 8, created: 4, merged: 2, linked: 3, ignored: 1 },
  }),
  ListNotifications: (unreadOnly) => (unreadOnly ? notifications.filter((n) => !n.read_at) : notifications),
  NotificationUnread: () => notifications.filter((n) => !n.read_at).length,
  MarkNotificationsRead: () => 1,
  ClearNotifications: () => notifications.length,
  PaletteSearch: (q) => {
    const nav = [
      { kind: 'nav', title: '记忆库', sub: '全部记忆节点', ref: 'memory', target: 'memory' },
      { kind: 'nav', title: '精选', sub: '订阅源精选', ref: 'feed', target: 'feed' },
      { kind: 'nav', title: '通知中心', sub: '系统通知历史', ref: 'notifications', target: 'notifications' },
    ]
    if (!q) return nav
    const hits = nodes().filter((n) => n.title.includes(q)).map((n) => ({ kind: 'memory', title: n.title, sub: n.type, ref: String(n.id), target: 'memory' }))
    return [...hits, ...nav.filter((n) => n.title.includes(q))]
  },
  CalendarMonths: () => [
    { date: iso(0), created: 4, due: 1, cards: 5, total: 10 },
    { date: iso(-1), created: 2, due: 0, cards: 3, total: 5 },
    { date: iso(-3), created: 6, due: 2, cards: 6, total: 14 },
  ],
  CalendarDayNodes: () => nodes(),
  StorageAudit: () => storage,
  CleanStorage: () => 0,
  ListDocuments: () => [],
  GenerateDocument: () => ({
    title: '学习总结',
    markdown: [
      '# 学习总结',
      '',
      '**混合检索** 使用 $0.6$ 语义 + $0.4$ 关键词。',
      '',
      '| 模块 | 占比 |',
      '| --- | --- |',
      '| 语义 | 0.6 |',
      '| 关键词 | 0.4 |',
      '',
      '$$E = mc^2$$',
    ].join('\n'),
    node_ids: [1, 2],
    context_chars: 120,
  }),
  GetLogs: () => ['2026-12-03 10:00:00 [INFO] mock 日志'],
  ModelCenter: () => models,
  EmbedStatus: () => ({ ready: true, pending: 0, error: '' }),
  AppVersion: () => '0.2.2',
  IsInstalled: () => false,
  CheckUpdate: () => null,
  TodayQueue: () => [
    { node_id: 3, type: 'todo', title: '给聊天读取补持久去重', card_type: 'recall', question: '聊天去重用什么做指纹？', answer: 'chat_meta 里的消息指纹', step: 1, due_at: iso(0), importance: 0.9, source: 'llm' },
  ],
  TodoReminders: () => [{ id: 3, title: '给聊天读取补持久去重', due_at: iso(0) }],
  ChatWriteCandidates: () => ({ written: 0, skipped: 0, segment_ids: [] }),
  ChatWriteItems: () => ({ written: 0, skipped: 0, segment_ids: [] }),
  RunChatAuto: () => ({ run_at: new Date().toISOString(), sessions: [], warnings: [] }),
  ListFeeds: () => [{ id: 1, name: '示例订阅', kind: 'rss', enabled: true, url: 'https://example.com/rss', min_score: 0.6 }],
  FeedStatus: () => [{ id: 1, name: '示例订阅', kind: 'rss', status: 'ok', stale: false, last_run: new Date().toISOString(), shown: 3, error: '' }],
  FeedItems: () => [
    { id: 1, title: '示例精选条目', feed_name: '示例订阅', url: 'https://example.com/1', body_masked: '演示正文', score: 0.8, reason: '与记忆相关', published_at: iso(0), fetched_at: iso(0), status: 'shown', tags: [], node_ids: [] },
  ],
  SearchFeedItems: () => [],
  FeedFilters: () => [],
  FeedCatalogInfo: () => ({ presets: [], routes: [] }),
  MutedList: () => [],
  HotPlatforms: () => [
    { key: 'weibo', name: '微博', enabled: true, last_run: new Date().toISOString(), error: '' },
    { key: 'zhihu', name: '知乎', enabled: true, last_run: '', error: '' },
  ],
  HotItems: () => [{ platform: 'weibo', name: '微博', rank: 1, external_id: '1', title: '示例热榜条目', url: 'https://example.com/hot', summary: '', heat: '120万', fetched_at: iso(0), score: 0.7, reason: '' }],
  HotAll: () => [],
  TodayIntegrated: () => [],
  HotClusters: () => [],
  WeChatDetect: () => ({
    available: false,
    db_dir: 'D:/xwechat_files/wxid_demo/db_storage',
    found: true,
    sessions: 0,
    messages: 0,
    detail: '已找到 message*.db（mock）',
    risk: '高风险：读取微信进程内存并解密本地聊天库',
    risk_short: '高风险：读取微信进程内存并解密本地聊天库',
    last_open_at: '',
    log: ['发现 3 个库、2 个不同 salt', '扫描 PID=1234'],
  }),
  WeChatOpen: () => ({
    available: true,
    db_dir: 'D:/xwechat_files/wxid_demo/db_storage',
    found: true,
    sessions: 2,
    messages: 0,
    detail: '已连接微信本地库（mock）',
    risk: '高风险：读取微信进程内存并解密本地聊天库',
    risk_short: '高风险：读取微信进程内存并解密本地聊天库',
    last_open_at: '2026-12-04 12:00:00',
    log: ['已解密 3 个库'],
  }),
  WeChatClose: () => ({ available: false, db_dir: 'D:/xwechat_files/wxid_demo/db_storage', found: true, sessions: 0, messages: 0, detail: '已断开；解密副本已删除', risk: '', risk_short: '', last_open_at: '', log: [] }),
  WeChatSessions: () => [
    { username: 'wxid_alice', name: 'Alice', last_message: '明天下午三点评审', last_time: '2026-12-04 11:20:00', unread: 0, is_group: false },
    { username: '12345678@chatroom', name: '项目群', last_message: '融资 8000 万到账', last_time: '2026-12-04 09:05:00', unread: 3, is_group: true },
    { username: '87654321@chatroom', name: '产品研发群', last_message: '周五上线，大家自测完成了吗', last_time: '2026-12-03 18:40:00', unread: 1, is_group: true },
  ],
  WeChatMessages: () => [
    { seq: 1, time: '2026-12-04 11:10:00', sender: 'Alice', is_self: false, type: 1, content: '明天下午三点开产品评审会 记得带 Q3 报告 https://example.com/plan' },
    { seq: 2, time: '2026-12-04 11:20:00', sender: '我', is_self: true, type: 1, content: '好的，本周五上线新版本的计划不变吧？' },
  ],
  WeChatAnalyze: () => ({
    session: 'Alice',
    total: 2,
    candidates: [
      { text: '明天下午三点开产品评审会 记得带 Q3 报告 https://example.com/plan', importance: 0.82, fingerprint: 'fp1' },
      { text: '融资 8000 万，本周五上线新版本', importance: 0.71, fingerprint: 'fp2' },
    ],
    summary: '讨论主题：产品评审与版本上线。决定：本周五上线新版本。待办：明天 15:00 产品评审，需带 Q3 报告。',
    warning: '',
    risk: '高风险：读取微信进程内存并解密本地聊天库',
    risk_short: '高风险：读取微信进程内存并解密本地聊天库',
  }),
  QQDetect: () => ({
    available: false,
    db_dir: 'C:/Users/demo/Documents/Tencent Files/728519549/nt_qq/nt_db',
    account: '728519549',
    found: true,
    sessions: 0,
    detail: '已找到 nt_msg.db（mock）',
    risk: '高风险：读取 QQ 进程内存并解密本地聊天库',
    risk_short: '高风险：读取 QQ 进程内存并解密本地聊天库',
    last_open_at: '',
    log: ['发现 1 个 QQ 进程', 'page1 salt=bc10c608928d0927758b667e21864ea8'],
  }),
  QQOpen: () => ({
    available: true,
    db_dir: 'C:/Users/demo/Documents/Tencent Files/728519549/nt_qq/nt_db',
    account: '728519549',
    found: true,
    sessions: 2,
    detail: '已连接 QQ 本地库（mock）',
    risk: '高风险：读取 QQ 进程内存并解密本地聊天库',
    risk_short: '高风险：读取 QQ 进程内存并解密本地聊天库',
    last_open_at: '2026-12-04 12:00:00',
    log: ['已获得密钥', '已解密并可查询'],
  }),
  QQClose: () => ({ available: false, db_dir: '', account: '', found: false, sessions: 0, detail: '已断开；解密副本已删除', risk: '', risk_short: '', last_open_at: '', log: [] }),
  QQSessions: () => [
    { talker: 'u_friend', name: 'u_friend', last_message: '明天下午三点评审', last_time: '2026-12-04 11:20:00', is_group: false },
    { talker: '123456789', name: '123456789', last_message: '融资 8000 万到账', last_time: '2026-12-04 09:05:00', is_group: true },
    { talker: '987654321', name: '产品研发群', last_message: '周五上线，大家自测完成了吗', last_time: '2026-12-03 18:40:00', is_group: true },
  ],
  QQMessages: () => [
    { seq: 1, time: '2026-12-04 11:10:00', sender: 'u_friend', is_self: false, content: '明天下午三点开产品评审会 记得带 Q3 报告 https://example.com/plan' },
    { seq: 2, time: '2026-12-04 11:20:00', sender: '我', is_self: true, content: '好的，本周五上线新版本的计划不变吧？' },
  ],
  QQAnalyze: () => ({
    session: 'u_friend',
    total: 2,
    candidates: [
      { text: '明天下午三点开产品评审会 记得带 Q3 报告 https://example.com/plan', importance: 0.82, fingerprint: 'qfp1' },
      { text: '融资 8000 万，本周五上线新版本', importance: 0.71, fingerprint: 'qfp2' },
    ],
    summary: '讨论主题：产品评审与版本上线。决定：本周五上线新版本。待办：明天 15:00 产品评审，需带 Q3 报告。',
    warning: '',
    risk: '高风险：读取 QQ 进程内存并解密本地聊天库',
    risk_short: '高风险：读取 QQ 进程内存并解密本地聊天库',
  }),
}

export function installMock() {
  if (window.go && window.go.main && window.go.main.App) return
  const App = {}
  for (const [name, fn] of Object.entries(fixtures)) {
    App[name] = async (...args) => fn(...args)
  }
  const fallback = async () => null
  const proxy = new Proxy(App, {
    get(target, prop) {
      if (prop in target) return target[prop]
      if (typeof prop === 'string') return fallback
      return undefined
    },
  })
  window.go = { main: { App: proxy } }
  window.runtime = window.runtime || {
    EventsOn: () => {},
    EventsOff: () => {},
    BrowserOpenURL: (u) => window.open(u, '_blank'),
  }
}