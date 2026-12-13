// 页面清单的唯一数据源：侧边栏分组、面包屑、命令面板过滤都引用这里。
// 新增页面只改这一处，避免 App / Settings / CommandPalette / Guide 各抄一份。
export const navGroups = [
  {
    key: 'memory',
    label: '记忆',
    items: [
      { key: 'dashboard', icon: 'home', label: '概览' },
      { key: 'memory', icon: 'library', label: '记忆库' },
      { key: 'graph', icon: 'graph', label: '图谱' },
      { key: 'calendar', icon: 'calendar', label: '日历' },
    ],
  },
  {
    key: 'create',
    label: '创作',
    items: [
      { key: 'chat', icon: 'chat', label: '记忆助手' },
      { key: 'doc', icon: 'pen', label: '写作' },
    ],
  },
  {
    key: 'discover',
    label: '发现',
    items: [
      { key: 'feed', icon: 'spark', label: '精选', module: 'feed' },
      { key: 'hot', icon: 'clock', label: '热榜', module: 'hot' },
    ],
  },
  {
    key: 'capture',
    label: '采集',
    items: [
      { key: 'capture', icon: 'scan', label: '采集' },
      { key: 'chat-import', icon: 'chat', label: '聊天导入', module: 'chatdirect' },
    ],
  },
]

// 不在侧边栏出现、但仍可从命令面板或页面内跳转的「隐藏路由」。
export const hiddenLabels = {
  'chat-import': '聊天导入',
  wechat: '微信直连',
  qq: 'QQ 直连',
  reports: '整合报告',
  guide: '功能说明',
  notifications: '通知中心',
  settings: '设置',
}

export function labelOf(key) {
  for (const g of navGroups) {
    const hit = g.items.find((i) => i.key === key)
    if (hit) return hit.label
  }
  return hiddenLabels[key] || '概览'
}

// 命令面板返回的导航目标能否跳转：被关闭的模块隐藏对应目标。
export function isTargetEnabled(key, modules) {
  for (const g of navGroups) {
    const hit = g.items.find((i) => i.key === key)
    if (hit) return !hit.module || !!(modules && modules[hit.module])
  }
  return true
}